package perf

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultLogTruncateBytes 控制面托管日志文件原地截断触发阈值（15 MiB）
	DefaultLogTruncateBytes int64 = 15 * 1024 * 1024
	// DefaultMinDiskFreeMB 触发低磁盘空间紧急日志截断阈值（100 MiB）
	DefaultMinDiskFreeMB int64 = 100
)

// CleanupOrphanTempFiles 清理指定目录下因中断或满盘残留的 cubex-tmp-* 临时文件。
// maxAge <= 0 时用于服务冷启，直接清理所有遗留临时文件；否则仅清理超过指定年龄的孤立文件。
func CleanupOrphanTempFiles(maxAge time.Duration, dirs ...string) int {
	cleaned := 0
	now := time.Now()
	seen := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		d := strings.TrimSpace(dir)
		if d == "" {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}

		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if !strings.HasPrefix(name, "cubex-tmp-") {
				continue
			}
			if maxAge > 0 {
				info, err := entry.Info()
				if err != nil || now.Sub(info.ModTime()) < maxAge {
					continue
				}
			}
			fullPath := filepath.Join(d, name)
			if err := os.Remove(fullPath); err == nil {
				cleaned++
			}
		}
	}
	return cleaned
}

// GuardManagedLogsAndDisk 巡检磁盘可用空间与托管日志文件体积。
// 严禁 os.Remove 或 os.Rename 已被父进程/OpenRC 打开的日志文件，必须使用 os.Truncate(path, 0) 原地截断保持 inode 不变。
func GuardManagedLogsAndDisk(diskCheckDir string, logPaths []string, maxFileBytes int64, minFreeMB int64) []string {
	if maxFileBytes <= 0 {
		maxFileBytes = DefaultLogTruncateBytes
	}
	if minFreeMB <= 0 {
		minFreeMB = DefaultMinDiskFreeMB
	}

	availMB := int64(-1)
	if strings.TrimSpace(diskCheckDir) != "" {
		availMB = DetectDiskFreeMB(diskCheckDir)
	}
	lowDisk := availMB >= 0 && availMB < minFreeMB

	var truncated []string
	seen := make(map[string]struct{}, len(logPaths))
	for _, rawPath := range logPaths {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}

		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		sz := info.Size()
		shouldTruncate := sz > maxFileBytes || (lowDisk && sz > 512*1024)
		if !shouldTruncate {
			continue
		}
		if err := os.Truncate(p, 0); err == nil {
			truncated = append(truncated, p)
			log.Printf("🧹 [DiskGuard] 原地截断过大日志文件 %s (原大小 %.2f MiB, 磁盘可用 %d MiB)",
				p, float64(sz)/(1024*1024), availMB)
		}
	}
	return truncated
}
