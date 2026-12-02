package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
	WorkDir               string            `json:"work_dir"`
	Mode                  StorageMode       `json:"mode"`
	StoreDir              string            `json:"store_dir,omitempty"`
	DataDir               string            `json:"data_dir"`
	EtcDir                string            `json:"etc_dir"`
	ManifestPath          string            `json:"manifest_path"`
	MigrationSnapshotPath string            `json:"migration_snapshot_path,omitempty"`
	Conflict              *DualPathConflict `json:"conflict,omitempty"`
}

// DualPathConflict 描述旧双路径 (data/ + etc/) 与单卷路径 (store/{data,etc}) 并存导致的潜在读写分裂风险
type DualPathConflict struct {
	HasConflict      bool     `json:"has_conflict"`
	LegacyPaths      []string `json:"legacy_paths,omitempty"`
	StorePaths       []string `json:"store_paths,omitempty"`
	ConflictingFiles []string `json:"conflicting_files,omitempty"`
	Warning          string   `json:"warning,omitempty"`
	Remediation      string   `json:"remediation,omitempty"`
}

// MigrationSnapshot 记录从旧布局迁入单卷目录前的原子回滚快照清单
type MigrationSnapshot struct {
	SnapshotDir   string   `json:"snapshot_dir"`
	CreatedAt     string   `json:"created_at"`
	SourceDataDir string   `json:"source_data_dir"`
	SourceEtcDir  string   `json:"source_etc_dir"`
	Files         []string `json:"files"`
	Status        string   `json:"status"`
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
	if err := os.Rename(tmpName, filename); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if d, err := os.Open(dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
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

// EnsureStoreLayout 创建解析后的持久化目录结构；在单卷模式下先创建带时间戳的原子回滚快照再无损迁移，并检测双路径分裂风险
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
		if snap, sErr := CreateMigrationSnapshot(layout.WorkDir); sErr == nil && snap != nil && len(snap.Files) > 0 {
			layout.MigrationSnapshotPath = snap.SnapshotDir
		}
		if filepath.Clean(legacyData) != filepath.Clean(layout.DataDir) && !isSymlink(legacyData) {
			_ = copyMissingFiles(legacyData, layout.DataDir)
		}
		if filepath.Clean(legacyEtc) != filepath.Clean(layout.EtcDir) && !isSymlink(legacyEtc) {
			_ = copyMissingFiles(legacyEtc, layout.EtcDir)
		}
		if conflict := DetectDualPathConflict(layout.WorkDir); conflict != nil && conflict.HasConflict {
			layout.Conflict = conflict
		}
	}
	return layout, nil
}

// DetectDualPathConflict 检测非符号链接的旧 data/etc 目录与 store/{data,etc} 是否同时包含独立配置，防止读写分裂
func DetectDualPathConflict(workDir string) *DualPathConflict {
	cleanWork := filepath.Clean(workDir)
	layout := ResolveStorageLayout(cleanWork)
	storeDir := layout.StoreDir
	if storeDir == "" {
		storeDir = filepath.Join(cleanWork, "store")
	}

	legacyData := filepath.Join(cleanWork, "data")
	legacyEtc := filepath.Join(cleanWork, "etc")
	storeData := filepath.Join(storeDir, "data")
	storeEtc := filepath.Join(storeDir, "etc")

	conflict := &DualPathConflict{}
	if filepath.Clean(legacyData) == filepath.Clean(storeData) && filepath.Clean(legacyEtc) == filepath.Clean(storeEtc) {
		return conflict
	}

	type checkPair struct {
		rel      string
		legacy   string
		store    string
	}
	pairs := []checkPair{
		{"data/config.ir.json", filepath.Join(legacyData, "config.ir.json"), filepath.Join(storeData, "config.ir.json")},
		{"data/cubex-state.json", filepath.Join(legacyData, "cubex-state.json"), filepath.Join(storeData, "cubex-state.json")},
		{"data/host-config.json", filepath.Join(legacyData, "host-config.json"), filepath.Join(storeData, "host-config.json")},
		{"etc/config.yaml", filepath.Join(legacyEtc, "config.yaml"), filepath.Join(storeEtc, "config.yaml")},
		{"etc/config.json", filepath.Join(legacyEtc, "config.json"), filepath.Join(storeEtc, "config.json")},
	}

	for _, p := range pairs {
		lExists := !isSymlink(filepath.Dir(p.legacy)) && fileExists(p.legacy)
		sExists := fileExists(p.store)
		if lExists && sExists {
			conflict.HasConflict = true
			conflict.ConflictingFiles = append(conflict.ConflictingFiles, p.rel)
			conflict.LegacyPaths = append(conflict.LegacyPaths, p.legacy)
			conflict.StorePaths = append(conflict.StorePaths, p.store)
		}
	}

	if conflict.HasConflict {
		conflict.Warning = "检测到旧版双路径 (data/etc) 与单卷路径 (store/) 同时存在独立配置文件，继续并行写入可能导致配置分裂"
		conflict.Remediation = "建议确认 store/ 目录数据最新后，将旧 data/ 与 etc/ 归档备份并移除（或建立软链接指向 store/{data,etc}）。"
	}
	return conflict
}

// CreateMigrationSnapshot 在单卷迁移前为旧 data/ 与 etc/ 创建带时间戳的原子回滚快照
func CreateMigrationSnapshot(workDir string) (*MigrationSnapshot, error) {
	layout := ResolveStorageLayout(workDir)
	storeDir := layout.StoreDir
	if storeDir == "" {
		storeDir = filepath.Join(filepath.Clean(workDir), "store")
	}
	legacyData := filepath.Join(layout.WorkDir, "data")
	legacyEtc := filepath.Join(layout.WorkDir, "etc")
	if isSymlink(legacyData) && isSymlink(legacyEtc) {
		return nil, nil
	}

	var candidateFiles []string
	collect := func(base, prefix string) {
		if !dirExists(base) || isSymlink(base) {
			return
		}
		_ = filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, relErr := filepath.Rel(base, path)
			if relErr == nil && rel != "." {
				candidateFiles = append(candidateFiles, filepath.ToSlash(filepath.Join(prefix, rel)))
			}
			return nil
		})
	}
	collect(legacyData, "data")
	collect(legacyEtc, "etc")
	if len(candidateFiles) == 0 {
		return nil, nil
	}

	ts := time.Now().UTC().Format("20060102-150405.000000000")
	snapDir := filepath.Join(storeDir, "migrations", "pre-v10-"+ts)
	if err := os.MkdirAll(snapDir, 0755); err != nil {
		return nil, err
	}
	if dirExists(legacyData) && !isSymlink(legacyData) {
		_ = copyMissingFiles(legacyData, filepath.Join(snapDir, "data"))
	}
	if dirExists(legacyEtc) && !isSymlink(legacyEtc) {
		_ = copyMissingFiles(legacyEtc, filepath.Join(snapDir, "etc"))
	}
	legacyManifest := filepath.Join(layout.WorkDir, ManifestFileName)
	if fileExists(legacyManifest) {
		if rawMf, rErr := os.ReadFile(legacyManifest); rErr == nil {
			_ = WriteFileAtomic(filepath.Join(snapDir, ManifestFileName), rawMf, 0644)
			candidateFiles = append(candidateFiles, ManifestFileName)
		}
	}

	snap := &MigrationSnapshot{
		SnapshotDir:   snapDir,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		SourceDataDir: legacyData,
		SourceEtcDir:  legacyEtc,
		Files:         candidateFiles,
		Status:        "created",
	}
	raw, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	raw = append(raw, '\n')
	if err := WriteFileAtomic(filepath.Join(snapDir, "snapshot.manifest.json"), raw, 0644); err != nil {
		return nil, err
	}
	return snap, nil
}

// RollbackMigrationSnapshot 在首次启动健康检查失败时从快照原子恢复旧 data/ 与 etc/ 配置
func RollbackMigrationSnapshot(snapshotDir, workDir string) error {
	cleanSnap := filepath.Clean(snapshotDir)
	cleanWork := filepath.Clean(workDir)
	snapData := filepath.Join(cleanSnap, "data")
	snapEtc := filepath.Join(cleanSnap, "etc")
	dstData := filepath.Join(cleanWork, "data")
	dstEtc := filepath.Join(cleanWork, "etc")

	restoreTree := func(srcDir, dstDir string) error {
		if !dirExists(srcDir) {
			return nil
		}
		if isSymlink(dstDir) {
			_ = os.Remove(dstDir)
		}
		return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, relErr := filepath.Rel(srcDir, path)
			if relErr != nil || rel == "." {
				return nil
			}
			target := filepath.Join(dstDir, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0755)
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			return WriteFileAtomic(target, raw, 0644)
		})
	}

	if err := restoreTree(snapData, dstData); err != nil {
		return err
	}
	if err := restoreTree(snapEtc, dstEtc); err != nil {
		return err
	}
	snapManifest := filepath.Join(cleanSnap, ManifestFileName)
	if fileExists(snapManifest) {
		if rawMf, rErr := os.ReadFile(snapManifest); rErr == nil {
			_ = WriteFileAtomic(filepath.Join(cleanWork, ManifestFileName), rawMf, 0644)
		}
	}
	return nil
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
