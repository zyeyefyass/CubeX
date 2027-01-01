package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"golang.org/x/crypto/pbkdf2"
)

const (
	// PortableBackupFormat identifies the v1 single-file JSON migration/sharing schema.
	PortableBackupFormat = "cubex-backup-v1"
	// MaxPortableBackupBytes caps .cubex-backup.json import bodies at 8 MiB to prevent OOM DoS.
	MaxPortableBackupBytes = 8 << 20
	// DefaultPBKDF2Iterations defines the PBKDF2-HMAC-SHA256 work factor for encrypted migration bundles.
	DefaultPBKDF2Iterations = 100000
	// MinPBKDF2Iterations and MaxPBKDF2Iterations bound KDF parameters on import to stop CPU exhaustion attacks.
	MinPBKDF2Iterations = 10000
	MaxPBKDF2Iterations = 600000
)

var hostCredConfigFiles = map[string]bool{
	"host-config.json": true,
	"ros-config.json":  true,
}

// BackupKDFParams records PBKDF2 key-derivation parameters for encrypted bundles.
type BackupKDFParams struct {
	Algorithm  string `json:"algorithm"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
}

// CubexPortableBackup represents a unified .cubex-backup.json bundle supporting both
// AEAD-encrypted lossless migration and passwordless desensitized sharing.
type CubexPortableBackup struct {
	Format           string                     `json:"format"`
	Version          string                     `json:"version,omitempty"`
	Arch             string                     `json:"arch,omitempty"`
	CreatedAt        string                     `json:"created_at"`
	Encrypted        bool                       `json:"encrypted"`
	Desensitized     bool                       `json:"desensitized"`
	IncludeHostCreds bool                       `json:"include_host_creds"`
	KDF              *BackupKDFParams           `json:"kdf,omitempty"`
	Nonce            string                     `json:"nonce,omitempty"`
	Ciphertext       string                     `json:"ciphertext,omitempty"`
	Payload          map[string]json.RawMessage `json:"payload,omitempty"`
}

// ImportPortableResult summarizes a verified .cubex-backup.json restore operation.
type ImportPortableResult struct {
	RestoredItems    []string `json:"restored_items"`
	SourceVersion    string   `json:"source_version,omitempty"`
	SourceArch       string   `json:"source_arch,omitempty"`
	TargetArch       string   `json:"target_arch"`
	Encrypted        bool     `json:"encrypted"`
	Desensitized     bool     `json:"desensitized"`
	IncludeHostCreds bool     `json:"include_host_creds"`
	ArchNormalized   bool     `json:"arch_normalized"`
}

func buildPortableBackupAAD(kdf *BackupKDFParams, includeHostCreds bool) []byte {
	alg := ""
	iter := 0
	salt := ""
	if kdf != nil {
		alg = kdf.Algorithm
		iter = kdf.Iterations
		salt = kdf.Salt
	}
	return []byte(fmt.Sprintf("%s|%s|%d|%s|%t", PortableBackupFormat, alg, iter, salt, includeHostCreds))
}

func collectBackupConfigMap(dataDir string, includeHostCreds bool, desensitize bool) (map[string]json.RawMessage, error) {
	files := make(map[string]json.RawMessage, len(allowlistedConfigFiles))
	for _, name := range allowlistedConfigFiles {
		if !includeHostCreds && hostCredConfigFiles[name] {
			continue
		}
		srcPath := filepath.Join(dataDir, name)
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("读取配置 %s 失败: %w", name, err)
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || !json.Valid(trimmed) {
			continue
		}
		payload := trimmed
		if desensitize {
			payload = desensitizeConfigFile(name, trimmed)
		}
		var comp bytes.Buffer
		if err := json.Compact(&comp, payload); err == nil {
			files[name] = json.RawMessage(comp.Bytes())
		} else {
			files[name] = json.RawMessage(payload)
		}
	}
	return files, nil
}

// ExportPortableBackup creates a .cubex-backup.json bundle from dataDir.
// If passphrase is non-empty (>= 6 chars), payloads are encrypted losslessly via PBKDF2 + AES-256-GCM.
// If passphrase is empty, payloads are strictly desensitized and host/ROS files are never included unmasked.
func ExportPortableBackup(dataDir, version, passphrase string, includeHostCreds bool) (*CubexPortableBackup, error) {
	pass := strings.TrimSpace(passphrase)
	if pass != "" && len([]rune(pass)) < 6 {
		return nil, fmt.Errorf("加密口令长度至少需要 6 位字符")
	}

	encrypted := pass != ""
	effectiveIncludeHost := includeHostCreds && encrypted
	files, err := collectBackupConfigMap(dataDir, effectiveIncludeHost, !encrypted)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("当前无可导出的有效配置文件")
	}

	bundle := &CubexPortableBackup{
		Format:           PortableBackupFormat,
		Version:          strings.TrimSpace(version),
		Arch:             runtime.GOARCH,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		Encrypted:        encrypted,
		Desensitized:     !encrypted,
		IncludeHostCreds: effectiveIncludeHost,
	}

	if !encrypted {
		bundle.Payload = files
		return bundle, nil
	}

	plainBytes, err := json.Marshal(files)
	if err != nil {
		return nil, fmt.Errorf("序列化加密载荷失败: %w", err)
	}

	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, fmt.Errorf("生成随机盐值失败: %w", err)
	}
	nonce := make([]byte, 12)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("生成随机 GCM Nonce 失败: %w", err)
	}

	kdf := &BackupKDFParams{
		Algorithm:  "pbkdf2-hmac-sha256",
		Iterations: DefaultPBKDF2Iterations,
		Salt:       base64.StdEncoding.EncodeToString(salt),
	}
	key := pbkdf2.Key([]byte(pass), salt, kdf.Iterations, 32, sha256.New)

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("初始化 AES-256 失败: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("初始化 GCM 失败: %w", err)
	}

	aad := buildPortableBackupAAD(kdf, effectiveIncludeHost)
	ct := gcm.Seal(nil, nonce, plainBytes, aad)

	bundle.KDF = kdf
	bundle.Nonce = base64.StdEncoding.EncodeToString(nonce)
	bundle.Ciphertext = base64.StdEncoding.EncodeToString(ct)
	return bundle, nil
}

func isMaskedSecretValue(val string) bool {
	s := strings.TrimSpace(val)
	return s == "******" || strings.Contains(s, "****************")
}

// mergeDesensitizedIRSecrets prevents a desensitized share backup from clobbering existing
// local subscription URLs, node credentials, or Clash API secrets with placeholder asterisks.
func mergeDesensitizedIRSecrets(existingRaw, incomingRaw []byte) ([]byte, error) {
	if len(bytes.TrimSpace(existingRaw)) == 0 {
		return incomingRaw, nil
	}
	var curMap map[string]any
	var incMap map[string]any
	if err := json.Unmarshal(existingRaw, &curMap); err != nil {
		return incomingRaw, nil
	}
	if err := json.Unmarshal(incomingRaw, &incMap); err != nil {
		return nil, fmt.Errorf("invalid incoming config.ir.json")
	}

	if curNet, ok := curMap["network"].(map[string]any); ok {
		if incNet, ok2 := incMap["network"].(map[string]any); ok2 {
			if sec, _ := incNet["clash_secret"].(string); isMaskedSecretValue(sec) {
				if curSec, ok3 := curNet["clash_secret"].(string); ok3 && curSec != "" {
					incNet["clash_secret"] = curSec
				}
			}
		}
	}

	curSubURLByID := make(map[string]string)
	curSubURLByName := make(map[string]string)
	if curSubs, ok := curMap["subscriptions"].([]any); ok {
		for _, item := range curSubs {
			if sm, ok2 := item.(map[string]any); ok2 {
				u, _ := sm["url"].(string)
				if u == "" || isMaskedSecretValue(u) {
					continue
				}
				if id, _ := sm["id"].(string); id != "" {
					curSubURLByID[id] = u
				}
				if name, _ := sm["name"].(string); name != "" {
					curSubURLByName[name] = u
				}
			}
		}
	}
	if incSubs, ok := incMap["subscriptions"].([]any); ok {
		for _, item := range incSubs {
			sm, ok2 := item.(map[string]any)
			if !ok2 {
				continue
			}
			u, _ := sm["url"].(string)
			if !isMaskedSecretValue(u) {
				continue
			}
			id, _ := sm["id"].(string)
			name, _ := sm["name"].(string)
			if realURL := curSubURLByID[id]; realURL != "" {
				sm["url"] = realURL
			} else if realURL := curSubURLByName[name]; realURL != "" {
				sm["url"] = realURL
			} else {
				sm["url"] = ""
			}
		}
	}

	curProxyByKey := make(map[string]map[string]any)
	if curProxies, ok := curMap["proxies"].([]any); ok {
		for _, item := range curProxies {
			if pm, ok2 := item.(map[string]any); ok2 {
				name, _ := pm["name"].(string)
				subID, _ := pm["sub_id"].(string)
				if name != "" {
					curProxyByKey[subID+"\x00"+name] = pm
					if _, exists := curProxyByKey["\x00"+name]; !exists {
						curProxyByKey["\x00"+name] = pm
					}
				}
			}
		}
	}
	if incProxies, ok := incMap["proxies"].([]any); ok {
		for _, item := range incProxies {
			pm, ok2 := item.(map[string]any)
			if !ok2 {
				continue
			}
			name, _ := pm["name"].(string)
			subID, _ := pm["sub_id"].(string)
			curPM := curProxyByKey[subID+"\x00"+name]
			if curPM == nil {
				curPM = curProxyByKey["\x00"+name]
			}
			for _, k := range []string{"password", "uuid", "private_key", "psk", "token"} {
				if val, _ := pm[k].(string); isMaskedSecretValue(val) {
					if curPM != nil {
						if curVal, ok3 := curPM[k].(string); ok3 && !isMaskedSecretValue(curVal) {
							pm[k] = curVal
							continue
						}
					}
					delete(pm, k)
				}
			}
			if rawCfg, ok3 := pm["raw_config"].(map[string]any); ok3 {
				var curRaw map[string]any
				if curPM != nil {
					curRaw, _ = curPM["raw_config"].(map[string]any)
				}
				for _, k := range []string{"password", "uuid", "private_key", "private-key", "psk", "token", "auth"} {
					if val, _ := rawCfg[k].(string); isMaskedSecretValue(val) {
						if curRaw != nil {
							if curVal, ok4 := curRaw[k].(string); ok4 && !isMaskedSecretValue(curVal) {
								rawCfg[k] = curVal
								continue
							}
						}
						delete(rawCfg, k)
					}
				}
			}
		}
	}

	out, err := json.MarshalIndent(incMap, "", "  ")
	if err != nil {
		return incomingRaw, nil
	}
	return out, nil
}

func mergeDesensitizedGenericCreds(existingRaw, incomingRaw []byte) []byte {
	if len(bytes.TrimSpace(existingRaw)) == 0 {
		return incomingRaw
	}
	var curMap map[string]any
	var incMap map[string]any
	if json.Unmarshal(existingRaw, &curMap) != nil || json.Unmarshal(incomingRaw, &incMap) != nil {
		return incomingRaw
	}
	for _, k := range []string{"password", "private_key", "private-key", "token", "secret", "api_key", "apiKey"} {
		if val, _ := incMap[k].(string); isMaskedSecretValue(val) {
			if curVal, ok := curMap[k].(string); ok && curVal != "" && !isMaskedSecretValue(curVal) {
				incMap[k] = curVal
			} else {
				delete(incMap, k)
			}
		}
	}
	if out, err := json.MarshalIndent(incMap, "", "  "); err == nil {
		return out
	}
	return incomingRaw
}

type configSnapshotEntry struct {
	existed bool
	data    []byte
}

func snapshotAllowlistedDataFiles(dataDir string) map[string]configSnapshotEntry {
	snaps := make(map[string]configSnapshotEntry, len(allowlistedConfigFiles))
	for _, name := range allowlistedConfigFiles {
		p := filepath.Join(dataDir, name)
		data, err := os.ReadFile(p)
		if err == nil {
			snaps[name] = configSnapshotEntry{existed: true, data: data}
		} else if os.IsNotExist(err) {
			snaps[name] = configSnapshotEntry{existed: false}
		}
	}
	return snaps
}

func rollbackDataFilesSnapshot(dataDir string, snaps map[string]configSnapshotEntry) {
	for name, st := range snaps {
		p := filepath.Join(dataDir, name)
		if st.existed {
			_ = schema.WriteFileAtomicSecure(p, st.data)
		} else {
			_ = os.Remove(p)
		}
	}
}

// ImportPortableBackup validates, decrypts (when encrypted), prevents desensitized secret overwrite,
// executes post-stage validation (such as dual-core dry-run checks), and atomically rolls back on any failure.
func ImportPortableBackup(dataDir string, raw []byte, passphrase string, validateAndReload func(restoredIR *schema.ConfigIR) error) (ImportPortableResult, error) {
	var res ImportPortableResult
	if len(bytes.TrimSpace(raw)) == 0 {
		return res, fmt.Errorf("备份文件内容为空")
	}
	if len(raw) > MaxPortableBackupBytes {
		return res, fmt.Errorf("备份文件超过 8 MiB 安全上限")
	}
	if IsPrivacyDiagnosticBundle(raw) {
		return res, fmt.Errorf("该文件为零隐私社区诊断包（restorable=false），仅用于排障反馈，禁止作为配置备份恢复")
	}

	var bundle CubexPortableBackup
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return res, fmt.Errorf("无效的 .cubex-backup.json 格式: %w", err)
	}
	if bundle.Format != PortableBackupFormat {
		return res, fmt.Errorf("不支持的备份协议格式 %q（期望 %s）", bundle.Format, PortableBackupFormat)
	}

	var rawFiles map[string]json.RawMessage
	if bundle.Encrypted {
		pass := strings.TrimSpace(passphrase)
		if pass == "" {
			return res, fmt.Errorf("该备份包已加密，请输入导出时设置的恢复口令")
		}
		if bundle.KDF == nil || !strings.EqualFold(bundle.KDF.Algorithm, "pbkdf2-hmac-sha256") {
			return res, fmt.Errorf("备份 KDF 算法无效或不受支持")
		}
		if bundle.KDF.Iterations < MinPBKDF2Iterations || bundle.KDF.Iterations > MaxPBKDF2Iterations {
			return res, fmt.Errorf("备份 KDF 迭代次数 %d 超出安全区间 [%d, %d]", bundle.KDF.Iterations, MinPBKDF2Iterations, MaxPBKDF2Iterations)
		}
		salt, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.KDF.Salt))
		if err != nil || len(salt) < 16 {
			return res, fmt.Errorf("备份 KDF 盐值损坏或长度不足")
		}
		nonce, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Nonce))
		if err != nil || len(nonce) != 12 {
			return res, fmt.Errorf("备份 GCM Nonce 损坏或长度不是 12 字节")
		}
		ct, err := base64.StdEncoding.DecodeString(strings.TrimSpace(bundle.Ciphertext))
		if err != nil || len(ct) < 16 {
			return res, fmt.Errorf("备份密文载荷格式无效")
		}

		key := pbkdf2.Key([]byte(pass), salt, bundle.KDF.Iterations, 32, sha256.New)
		block, err := aes.NewCipher(key)
		if err != nil {
			return res, fmt.Errorf("初始化 AES-256 失败: %w", err)
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return res, fmt.Errorf("初始化 GCM 失败: %w", err)
		}
		aad := buildPortableBackupAAD(bundle.KDF, bundle.IncludeHostCreds)
		plain, err := gcm.Open(nil, nonce, ct, aad)
		if err != nil {
			return res, fmt.Errorf("备份口令错误或文件已篡改（AEAD 解密失败）")
		}
		if err := json.Unmarshal(plain, &rawFiles); err != nil {
			return res, fmt.Errorf("解密后载荷格式损坏: %w", err)
		}
	} else {
		rawFiles = bundle.Payload
	}

	if len(rawFiles) == 0 {
		return res, fmt.Errorf("备份包中未包含可恢复的配置内容")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return res, fmt.Errorf("创建数据目录失败: %w", err)
	}

	snapshots := snapshotAllowlistedDataFiles(dataDir)
	staged := make(map[string][]byte, len(rawFiles))
	var parsedIR *schema.ConfigIR

	for name, payload := range rawFiles {
		if !allowlistedConfigSet[name] {
			return res, fmt.Errorf("备份包包含未授权的文件项 %q", name)
		}
		if len(payload) > maxBackupEntryBytes || !json.Valid(payload) {
			return res, fmt.Errorf("备份配置项 %q 内容无效或超出大小限制", name)
		}

		finalBytes := []byte(payload)
		if bundle.Desensitized {
			// Desensitized share imports must never overwrite local webhook configuration or secret.
			if name == "webhook.json" {
				continue
			}
			curSnap := snapshots[name]
			if name == "config.ir.json" {
				merged, mErr := mergeDesensitizedIRSecrets(curSnap.data, finalBytes)
				if mErr != nil {
					return res, mErr
				}
				finalBytes = merged
			} else if name == "host-config.json" || name == "ros-config.json" || name == "ai-config.json" {
				finalBytes = mergeDesensitizedGenericCreds(curSnap.data, finalBytes)
			}
		}

		if name == "config.ir.json" {
			var ir schema.ConfigIR
			if err := json.Unmarshal(finalBytes, &ir); err != nil {
				return res, fmt.Errorf("config.ir.json 结构解析失败: %w", err)
			}
			ir.NormalizeDefaults()
			schema.SyncAllStrategyGroups(&ir)
			if normBytes, mErr := json.MarshalIndent(&ir, "", "  "); mErr == nil {
				finalBytes = normBytes
			}
			irCopy := ir
			parsedIR = &irCopy
		}

		staged[name] = finalBytes
	}

	restoredNames := make([]string, 0, len(staged))
	for name := range staged {
		restoredNames = append(restoredNames, name)
	}
	sort.Strings(restoredNames)

	for _, name := range restoredNames {
		dest := filepath.Join(dataDir, name)
		if err := schema.WriteFileAtomicSecure(dest, staged[name]); err != nil {
			rollbackDataFilesSnapshot(dataDir, snapshots)
			return res, fmt.Errorf("写入配置 %s 失败（已回滚）: %w", name, err)
		}
	}

	if validateAndReload != nil {
		if err := validateAndReload(parsedIR); err != nil {
			rollbackDataFilesSnapshot(dataDir, snapshots)
			return res, fmt.Errorf("配置预检或重载失败，已原子回滚原配置: %w", err)
		}
	}

	res = ImportPortableResult{
		RestoredItems:    restoredNames,
		SourceVersion:    bundle.Version,
		SourceArch:       bundle.Arch,
		TargetArch:       runtime.GOARCH,
		Encrypted:        bundle.Encrypted,
		Desensitized:     bundle.Desensitized,
		IncludeHostCreds: bundle.IncludeHostCreds,
		ArchNormalized:   bundle.Arch != "" && bundle.Arch != runtime.GOARCH,
	}
	return res, nil
}
