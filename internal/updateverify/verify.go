package updateverify

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// SigCommentPrefix 为 SHA256SUMS 尾部内嵌 Ed25519 签章的固定注释前缀（保持 17 项资产契约零改动）。
const SigCommentPrefix = "# cubex-ed25519-sig:"

// ReleaseEd25519PublicKeyBase64 为正式发布内置 Ed25519 公钥锚点（32 字节 raw key 的标准 Base64）。
// 安全规范：严禁将任何私钥写入代码仓库；正式发版前通过替换此常量并同步 GitHub Secret
// CUBEX_RELEASE_ED25519_PRIVKEY 完成生产签名固化。
const ReleaseEd25519PublicKeyBase64 = "AzDgjRV09+ogh/1DshSGwrCIB2190+qj4mivNVdMs0U="

var (
	ErrMissingSignature   = errors.New("SHA256SUMS 缺少 Ed25519 签章行")
	ErrInvalidSignature   = errors.New("SHA256SUMS Ed25519 签章校验未通过（文件可能已被篡改或密钥不匹配）")
	ErrPublicKeyUnset     = errors.New("未配置发布验证公钥（ReleaseEd25519PublicKeyBase64）")
	ErrAssetDigestMissing = errors.New("SHA256SUMS 未包含目标资产的摘要条目")
	ErrAssetDigestInvalid = errors.New("目标资产 SHA-256 摘要不匹配")
)

type sumEntry struct {
	hash string
	name string
}

// CanonicalizeSHA256SUMS 对 SHA256SUMS 内容执行严格规范化：
// 剔除 UTF-8 BOM、统一 LF 换行、忽略空行与 # 注释行、按文件名升序排列，并提取内嵌 Ed25519 签章。
func CanonicalizeSHA256SUMS(raw []byte) (canonical []byte, entries map[string]string, sigB64 string, err error) {
	text := strings.TrimPrefix(string(raw), "\xef\xbb\xbf")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	parsed := make([]sumEntry, 0, len(lines))
	entries = make(map[string]string, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if strings.HasPrefix(trimmed, SigCommentPrefix) {
				sigB64 = strings.TrimSpace(strings.TrimPrefix(trimmed, SigCommentPrefix))
			}
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		h := strings.ToLower(fields[0])
		if len(h) != 64 {
			return nil, nil, "", fmt.Errorf("SHA256SUMS 含非法摘要长度: %q", h)
		}
		if _, decErr := hex.DecodeString(h); decErr != nil {
			return nil, nil, "", fmt.Errorf("SHA256SUMS 含非十六进制摘要: %q", h)
		}
		name := strings.TrimPrefix(strings.Join(fields[1:], " "), "*")
		name = strings.TrimPrefix(name, "./")
		if name == "" {
			continue
		}
		parsed = append(parsed, sumEntry{hash: h, name: name})
		entries[name] = h
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].name != parsed[j].name {
			return parsed[i].name < parsed[j].name
		}
		return parsed[i].hash < parsed[j].hash
	})
	var sb strings.Builder
	for _, e := range parsed {
		sb.WriteString(e.hash)
		sb.WriteString("  ")
		sb.WriteString(e.name)
		sb.WriteByte('\n')
	}
	return []byte(sb.String()), entries, sigB64, nil
}

// ParsePublicKeyBase64 解析标准 Base64 编码的 32 字节 Ed25519 公钥。
func ParsePublicKeyBase64(pubB64 string) (ed25519.PublicKey, error) {
	s := strings.TrimSpace(pubB64)
	if s == "" {
		return nil, ErrPublicKeyUnset
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("解析 Ed25519 公钥 Base64 失败: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("Ed25519 公钥长度非法: %d (应为 %d)", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// VerifySHA256SUMS 使用给定 Ed25519 公钥校验 SHA256SUMS 签章并返回资产摘要映射。
func VerifySHA256SUMS(raw []byte, pubKey ed25519.PublicKey) (map[string]string, error) {
	if len(pubKey) != ed25519.PublicKeySize {
		return nil, ErrPublicKeyUnset
	}
	canonical, entries, sigB64, err := CanonicalizeSHA256SUMS(raw)
	if err != nil {
		return nil, err
	}
	if sigB64 == "" {
		return nil, ErrMissingSignature
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, ErrInvalidSignature
	}
	if !ed25519.Verify(pubKey, canonical, sig) {
		return nil, ErrInvalidSignature
	}
	return entries, nil
}

// VerifyFileDigest 核对本地文件的 SHA-256 与 SHA256SUMS 期望条目是否完全一致。
func VerifyFileDigest(filePath, assetName string, entries map[string]string) error {
	expected, ok := entries[strings.TrimPrefix(strings.TrimSpace(assetName), "./")]
	if !ok || expected == "" {
		return fmt.Errorf("%w: %s", ErrAssetDigestMissing, assetName)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("打开待校验文件失败: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("计算文件 SHA-256 失败: %w", err)
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if actual != strings.ToLower(expected) {
		return fmt.Errorf("%w: %s (expected=%s actual=%s)", ErrAssetDigestInvalid, assetName, expected, actual)
	}
	return nil
}

// ResolveEffectivePublicKey 优先读取测试注入环境变量，否则使用内置正式公钥锚点。
func ResolveEffectivePublicKey() (ed25519.PublicKey, error) {
	if envPub := strings.TrimSpace(os.Getenv("CUBEX_RELEASE_ED25519_PUBKEY")); envPub != "" {
		return ParsePublicKeyBase64(envPub)
	}
	return ParsePublicKeyBase64(ReleaseEd25519PublicKeyBase64)
}
