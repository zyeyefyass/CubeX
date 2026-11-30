package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// StorageMode 标识 CubeX 持久化目录拓扑模式
type StorageMode string

const (
	// StorageModeSingleStore 为 v10.0 统一单卷模式（例如容器内 /app/store/{data,etc,install.manifest.json}）
	StorageModeSingleStore StorageMode = "single_store"
	// StorageModeLegacyDual 为兼容历史双卷或裸机平铺模式（例如 /app/data + /app/etc 或 /opt/cubex/{data,etc}）
	StorageModeLegacyDual StorageMode = "legacy_dual"

	ManifestSchemaVersion = "10.0"
	ManifestFileName      = "install.manifest.json"
)

// StoreLayout 描述解析后的运行时持久化路径布局
type StoreLayout struct {
	WorkDir      string      `json:"work_dir"`
	Mode         StorageMode `json:"mode"`
	StoreDir     string      `json:"store_dir,omitempty"`
	DataDir      string      `json:"data_dir"`
	EtcDir       string      `json:"etc_dir"`
	ManifestPath string      `json:"manifest_path"`
}

// InstallManifest 为跨 6 大底座统一的机器可读安装事实源（install.manifest.json）
type InstallManifest struct {
	SchemaVersion string      `json:"schema_version"`
	Version       string      `json:"version"`
	PlatformID    string      `json:"platform_id"`
	DeployMethod  string      `json:"deploy_method"`
	InstallDir    string      `json:"install_dir"`
	StorageMode   StorageMode `json:"storage_mode"`
	StoreDir      string      `json:"store_dir,omitempty"`
	DataDir       string      `json:"data_dir"`
	EtcDir        string      `json:"etc_dir"`
	ListenPort    int         `json:"listen_port"`
	NetworkMode   string      `json:"network_mode,omitempty"`
	InstalledAt   string      `json:"installed_at"`
	UpdatedAt     string      `json:"updated_at"`
}

// WriteFileAtomic 通过临时文件 + fsync + 原子 Rename 落盘，杜绝掉电产生 0 字节损坏文件
func WriteFileAtomic(filename string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(filename)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(filename)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpName, perm)
	return os.Rename(tmpName, filename)
}

// ResolveStorageLayout 自动探测当前工作目录应采用 single_store 还是 legacy_dual，确保老双卷升级 0 损兼容
func ResolveStorageLayout(workDir string) StoreLayout {
	if strings.TrimSpace(workDir) == "" {
		workDir = ResolveDefaultWorkDir()
	}
	workDir = filepath.Clean(workDir)
	mountsRaw := readProcMounts()
	return resolveStorageLayoutWithEnv(
		workDir,
		strings.TrimSpace(os.Getenv("CUBEX_STORE_DIR")),
		strings.TrimSpace(os.Getenv("CUBEX_STORAGE_MODE")),
		mountsRaw,
	)
}

func resolveStorageLayoutWithEnv(workDir, envStoreDir, envMode, mountsRaw string) StoreLayout {
	if envStoreDir != "" {
		storeDir := filepath.Clean(envStoreDir)
		return StoreLayout{
			WorkDir:      workDir,
			Mode:         StorageModeSingleStore,
			StoreDir:     storeDir,
			DataDir:      filepath.Join(storeDir, "data"),
			EtcDir:       filepath.Join(storeDir, "etc"),
			ManifestPath: filepath.Join(storeDir, ManifestFileName),
		}
	}

	storeCandidate := filepath.Join(workDir, "store")
	dataCandidate := filepath.Join(workDir, "data")
	etcCandidate := filepath.Join(workDir, "etc")

	if envMode == string(StorageModeLegacyDual) {
		return buildLegacyLayout(workDir, dataCandidate, etcCandidate)
	}

	if isSymlinkInto(dataCandidate, storeCandidate) || isSymlinkInto(etcCandidate, storeCandidate) {
		return buildSingleStoreLayout(workDir, storeCandidate)
	}

	storeMounted := isMountPointFromMounts(storeCandidate, mountsRaw)
	dataMounted := isMountPointFromMounts(dataCandidate, mountsRaw)
	etcMounted := isMountPointFromMounts(etcCandidate, mountsRaw)

	if envMode == string(StorageModeSingleStore) || storeMounted || hasStoreArtifacts(storeCandidate) {
		return buildSingleStoreLayout(workDir, storeCandidate)
	}

	if dataMounted || etcMounted || hasLegacyArtifacts(dataCandidate, etcCandidate) {
		return buildLegacyLayout(workDir, dataCandidate, etcCandidate)
	}

	if dirExists(storeCandidate) {
		return buildSingleStoreLayout(workDir, storeCandidate)
	}

	return buildLegacyLayout(workDir, dataCandidate, etcCandidate)
}

func buildSingleStoreLayout(workDir, storeDir string) StoreLayout {
	return StoreLayout{
		WorkDir:      workDir,
		Mode:         StorageModeSingleStore,
		StoreDir:     storeDir,
		DataDir:      filepath.Join(storeDir, "data"),
		EtcDir:       filepath.Join(storeDir, "etc"),
		ManifestPath: filepath.Join(storeDir, ManifestFileName),
	}
}

func buildLegacyLayout(workDir, dataDir, etcDir string) StoreLayout {
	manifestPath := filepath.Join(workDir, ManifestFileName)
	if filepath.ToSlash(workDir) == "/app" {
		manifestPath = filepath.Join(dataDir, ManifestFileName)
	}
	return StoreLayout{
		WorkDir:      workDir,
		Mode:         StorageModeLegacyDual,
		DataDir:      dataDir,
		EtcDir:       etcDir,
		ManifestPath: manifestPath,
	}
}

// EnsureStoreLayout 创建解析后的持久化目录结构；在单卷模式下无损迁移存量种子文件
func EnsureStoreLayout(workDir string) (StoreLayout, error) {
	layout := ResolveStorageLayout(workDir)
	if err := os.MkdirAll(layout.DataDir, 0755); err != nil {
		return layout, err
	}
	if err := os.MkdirAll(filepath.Join(layout.EtcDir, "rules"), 0755); err != nil {
		return layout, err
	}

	if layout.Mode == StorageModeSingleStore {
		legacyData := filepath.Join(layout.WorkDir, "data")
		legacyEtc := filepath.Join(layout.WorkDir, "etc")
		if filepath.Clean(legacyData) != filepath.Clean(layout.DataDir) && !isSymlink(legacyData) {
			_ = copyMissingFiles(legacyData, layout.DataDir)
		}
		if filepath.Clean(legacyEtc) != filepath.Clean(layout.EtcDir) && !isSymlink(legacyEtc) {
			_ = copyMissingFiles(legacyEtc, layout.EtcDir)
		}
	}
	return layout, nil
}

// LoadInstallManifest 读取并解析跨平台安装清单文件
func LoadInstallManifest(manifestPath string) (*InstallManifest, error) {
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var m InstallManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// SaveInstallManifest 原子写入安装清单，自动填充 SchemaVersion 与 InstalledAt/UpdatedAt 时间戳
func SaveInstallManifest(manifestPath string, m *InstallManifest) error {
	if m == nil {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(m.SchemaVersion) == "" {
		m.SchemaVersion = ManifestSchemaVersion
	}
	if strings.TrimSpace(m.InstalledAt) == "" {
		if existing, err := LoadInstallManifest(manifestPath); err == nil && strings.TrimSpace(existing.InstalledAt) != "" {
			m.InstalledAt = existing.InstalledAt
		} else {
			m.InstalledAt = now
		}
	}
	m.UpdatedAt = now
	if m.ListenPort <= 0 {
		m.ListenPort = DefaultPort
	}

	payload, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return WriteFileAtomic(manifestPath, payload, 0644)
}

func readProcMounts() string {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return ""
	}
	return string(data)
}

// isMountPointFromMounts 解析 Linux /proc/mounts 内容判断目标目录是否为独立挂载点
func isMountPointFromMounts(targetPath, mountsContent string) bool {
	if strings.TrimSpace(targetPath) == "" || strings.TrimSpace(mountsContent) == "" {
		return false
	}
	normTarget := strings.TrimRight(filepath.ToSlash(filepath.Clean(targetPath)), "/")
	if normTarget == "" {
		normTarget = "/"
	}
	for _, line := range strings.Split(mountsContent, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		mp := strings.ReplaceAll(fields[1], `\040`, " ")
		mp = strings.TrimRight(mp, "/")
		if mp == "" {
			mp = "/"
		}
		if mp == normTarget {
			return true
		}
	}
	return false
}

func hasStoreArtifacts(storeDir string) bool {
	for _, sub := range []string{
		ManifestFileName,
		filepath.Join("data", "config.ir.json"),
		filepath.Join("etc", "config.yaml"),
		filepath.Join("etc", "config.json"),
	} {
		if fileExists(filepath.Join(storeDir, sub)) {
			return true
		}
	}
	return dirHasEntries(filepath.Join(storeDir, "data")) || dirHasEntries(filepath.Join(storeDir, "etc"))
}

func hasLegacyArtifacts(dataDir, etcDir string) bool {
	for _, p := range []string{
		filepath.Join(dataDir, "config.ir.json"),
		filepath.Join(dataDir, "cubex-state.json"),
		filepath.Join(dataDir, "host-config.json"),
		filepath.Join(etcDir, "config.yaml"),
		filepath.Join(etcDir, "config.json"),
	} {
		if fileExists(p) {
			return true
		}
	}
	return false
}

func isSymlink(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

func isSymlinkInto(linkPath, parentDir string) bool {
	if !isSymlink(linkPath) {
		return false
	}
	dest, err := os.Readlink(linkPath)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(linkPath), dest)
	}
	cleanDest := filepath.ToSlash(filepath.Clean(dest))
	cleanParent := strings.TrimRight(filepath.ToSlash(filepath.Clean(parentDir)), "/")
	return cleanDest == cleanParent || strings.HasPrefix(cleanDest, cleanParent+"/")
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func dirHasEntries(p string) bool {
	entries, err := os.ReadDir(p)
	return err == nil && len(entries) > 0
}

func copyMissingFiles(srcDir, dstDir string) error {
	if !dirExists(srcDir) {
		return nil
	}
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, relErr := filepath.Rel(srcDir, path)
		if relErr != nil || rel == "." {
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if fileExists(target) {
			return nil
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		info, statErr := d.Info()
		perm := os.FileMode(0644)
		if statErr == nil {
			perm = info.Mode().Perm()
		}
		return WriteFileAtomic(target, raw, perm)
	})
}
