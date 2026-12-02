package config

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const (
	// DefaultRuntimeTmpfsDir Linux 下优先隔离高频运行态文件到 /run/cubex (tmpfs) 以延长路由器/NAS 闪存寿命
	DefaultRuntimeTmpfsDir = "/run/cubex"
	// LowMemTmpfsHardLimitBytes <=256MB 设备对 /run/cubex 施加 8MiB 硬上限，防挤爆物理内存
	LowMemTmpfsHardLimitBytes int64 = 8 * 1024 * 1024
	// CacheDBMinTmpfsFreeMiB 将 cache.db / singbox_cache.db 迁入 tmpfs 所需的最小可用空间阈值
	CacheDBMinTmpfsFreeMiB int64 = 32
)

// isUnderTempDir 检测路径是否位于系统临时目录（如 go test 的 t.TempDir()），避免单元测试污染宿主机 /run/cubex
func isUnderTempDir(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	tmp := filepath.Clean(os.TempDir())
	clean := filepath.Clean(p)
	if tmp == "" || tmp == "/" || tmp == "." {
		return false
	}
	rel, err := filepath.Rel(tmp, clean)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func probeDirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".cubex-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// ResolveRuntimeTmpfsDir 返回运行态高频写入目录（优先 /run/cubex，无权限/只读容器或非 Linux 自动降级回 fallbackDir）
func ResolveRuntimeTmpfsDir(fallbackDir string) (string, bool) {
	if envDir := strings.TrimSpace(os.Getenv("CUBEX_RUNTIME_DIR")); envDir != "" {
		if probeDirWritable(envDir) {
			return filepath.Clean(envDir), true
		}
		return fallbackDir, false
	}
	if runtime.GOOS != "linux" {
		return fallbackDir, false
	}
	if isUnderTempDir(fallbackDir) {
		return fallbackDir, false
	}
	if probeDirWritable(DefaultRuntimeTmpfsDir) {
		return DefaultRuntimeTmpfsDir, true
	}
	return fallbackDir, false
}

// RuntimeTmpfsAvailableMiB 返回目录所在文件系统可用空间 (MiB)
func RuntimeTmpfsAvailableMiB(dir string) int64 {
	if strings.TrimSpace(dir) == "" {
		return 0
	}
	return statfsAvailableMiB(dir)
}

// ResolveCacheDBPolicy 根据宿主机内存档位与 /run/cubex 可用空间决定内核 Fake-IP/DNS 缓存库策略：
//   - <=256MB: 关闭内核 Fake-IP 磁盘持久化 (store-fake-ip: false / store_fakeip: false)，不迁入 tmpfs 防双倍占物理内存；
//   - >256MB 且 /run/cubex 可用空间 >=32MiB: 迁入 /run/cubex/cache 保护闪存；
//   - 其余情况: 回退至 fallbackDir 并保留持久化。
func ResolveCacheDBPolicy(fallbackDir string, hostRAMMiB int64) (cacheDir string, useTmpfs bool, disableFakeIPPersist bool) {
	if hostRAMMiB > 0 && hostRAMMiB <= 256 {
		return fallbackDir, false, true
	}
	rtDir, ok := ResolveRuntimeTmpfsDir(fallbackDir)
	if ok && RuntimeTmpfsAvailableMiB(rtDir) >= CacheDBMinTmpfsFreeMiB {
		target := filepath.Join(rtDir, "cache")
		if probeDirWritable(target) {
			return target, true, false
		}
	}
	return fallbackDir, false, false
}

// EnforceRuntimeTmpfsQuota 对运行态 tmpfs 目录施加硬容量上限（如 <=256MB 设备的 8MiB 封顶），超限时按最旧文件优先裁剪
func EnforceRuntimeTmpfsQuota(dir string, maxBytes int64) int64 {
	if strings.TrimSpace(dir) == "" || maxBytes <= 0 {
		return 0
	}
	type fileEntry struct {
		path    string
		size    int64
		modTime int64
	}
	var files []fileEntry
	var total int64
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		total += info.Size()
		files = append(files, fileEntry{
			path:    p,
			size:    info.Size(),
			modTime: info.ModTime().UnixNano(),
		})
		return nil
	})
	if total <= maxBytes {
		return total
	}
	// 优先清理最旧的 .1 轮转日志与 .tmp 文件，再按修改时间从旧到新裁剪
	sort.Slice(files, func(i, j int) bool {
		iRot := strings.HasSuffix(files[i].path, ".1") || strings.HasSuffix(files[i].path, ".tmp")
		jRot := strings.HasSuffix(files[j].path, ".1") || strings.HasSuffix(files[j].path, ".tmp")
		if iRot != jRot {
			return iRot
		}
		return files[i].modTime < files[j].modTime
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
	return total
}
