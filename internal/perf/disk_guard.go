package perf

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultLogTruncateBytes 控制面托管日志文件原地截断触发阈值（15 MiB）
	DefaultLogTruncateBytes int64 = 15 * 1024 * 1024
	// DefaultMinDiskFreeMB 触发低磁盘空间紧急日志截断阈值（100 MiB）
	DefaultMinDiskFreeMB int64 = 100
	// DefaultLowDiskCleanFreeMB 触发自动深度瘦身可用空间红线（120 MiB）
	DefaultLowDiskCleanFreeMB int64 = 120
	// DefaultKeepRecentBackups 默认在备份目录中保留的最新历史快照数
	DefaultKeepRecentBackups = 3
)

// StorageReport 描述控制面及宿主机分区的存储水位与可安全回收字节明细。
type StorageReport struct {
	TotalMB          int64   `json:"total_mb"`
	AvailMB          int64   `json:"avail_mb"`
	UsedPercent      float64 `json:"used_percent"`
	LowDiskWarning   bool    `json:"low_disk_warning"`
	ReclaimableBytes int64   `json:"reclaimable_bytes"`
	ReclaimableMB    float64 `json:"reclaimable_mb"`
	LogsBytes        int64   `json:"logs_bytes"`
	OldBackupsBytes  int64   `json:"old_backups_bytes"`
	StaleCoreBytes   int64   `json:"stale_core_bytes"`
	ArchiveCacheBytes int64  `json:"archive_cache_bytes"`
	ApkCacheBytes    int64   `json:"apk_cache_bytes"`
	TmpFilesBytes    int64   `json:"tmp_files_bytes"`
	ItemsCount       int     `json:"items_count"`
}

// StorageCleanResult 记录安全瘦身清理结果（严守白名单，绝不删除配置/活跃规则/数据库或 WAL）。
type StorageCleanResult struct {
	FreedBytes     int64         `json:"freed_bytes"`
	FreedMB        float64       `json:"freed_mb"`
	TruncatedLogs  int           `json:"truncated_logs"`
	RemovedFiles   int           `json:"removed_files"`
	CleanedDetails []string      `json:"cleaned_details"`
	ReportAfter    StorageReport `json:"report_after"`
}

var (
	autoCleanMu     sync.Mutex
	lastAutoCleanAt time.Time
	autoCleanHook   func(res StorageCleanResult)
)

// SetAutoCleanHook registers a non-blocking callback invoked when automatic low-disk cleanup frees space.
func SetAutoCleanHook(fn func(res StorageCleanResult)) {
	autoCleanMu.Lock()
	autoCleanHook = fn
	autoCleanMu.Unlock()
}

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

// MaybeAutoCleanOnLowDisk 在检测到低磁盘水位（可用 < 120 MiB 或使用率 >= 90%）时自动触发一次安全瘦身（15 分钟防抖）。
func MaybeAutoCleanOnLowDisk(workDir, dataDir string, logPaths []string) *StorageCleanResult {
	checkDir := strings.TrimSpace(dataDir)
	if checkDir == "" {
		checkDir = strings.TrimSpace(workDir)
	}
	if checkDir == "" {
		return nil
	}
	totalMB, availMB, usedPct := DetectDiskStatsMB(checkDir)
	if totalMB <= 0 {
		return nil
	}
	if availMB >= DefaultLowDiskCleanFreeMB && usedPct < 90.0 {
		return nil
	}

	autoCleanMu.Lock()
	if !lastAutoCleanAt.IsZero() && time.Since(lastAutoCleanAt) < 15*time.Minute {
		autoCleanMu.Unlock()
		return nil
	}
	lastAutoCleanAt = time.Now()
	autoCleanMu.Unlock()

	res := CleanSafeStorageFootprint(workDir, dataDir, logPaths)
	if res.FreedBytes > 0 {
		log.Printf("🧹 [DiskGuard] 低盘自动瘦身完成: 释放 %.2f MiB (当前可用 %d MiB, 占用 %.1f%%)",
			res.FreedMB, res.ReportAfter.AvailMB, res.ReportAfter.UsedPercent)
		autoCleanMu.Lock()
		hook := autoCleanHook
		autoCleanMu.Unlock()
		if hook != nil {
			hook(res)
		}
	}
	return &res
}

type safeCandidateKind int

const (
	kindOldBackup safeCandidateKind = iota
	kindStaleCore
	kindArchiveCache
	kindApkCache
	kindTmpFile
	kindOversizedLog
)

type safeCleanCandidate struct {
	path string
	size int64
	kind safeCandidateKind
}

func collectSafeCleanCandidates(workDir, dataDir string, logPaths []string) []safeCleanCandidate {
	var out []safeCleanCandidate
	seen := make(map[string]struct{})
	addCand := func(p string, sz int64, k safeCandidateKind) {
		if p == "" || sz <= 0 {
			return
		}
		abs := filepath.Clean(p)
		if _, dup := seen[abs]; dup {
			return
		}
		seen[abs] = struct{}{}
		out = append(out, safeCleanCandidate{path: abs, size: sz, kind: k})
	}

	// 1. 托管日志（仅统计/清理 > 1 MiB 部分，清理时采用 os.Truncate 原地置空）
	for _, rawLog := range logPaths {
		p := strings.TrimSpace(rawLog)
		if p == "" {
			continue
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 1024*1024 {
			addCand(p, fi.Size(), kindOversizedLog)
		}
	}

	// 2. 历史备份目录（保留最新 DefaultKeepRecentBackups 份，其余旧快照可清理）
	type backupItem struct {
		path string
		size int64
		mod  time.Time
	}
	for _, bDir := range uniqueNonEmptyDirs(
		filepath.Join(dataDir, "backups"),
		filepath.Join(workDir, "backups"),
		filepath.Join(workDir, "store", "data", "backups"),
	) {
		entries, err := os.ReadDir(bDir)
		if err != nil {
			continue
		}
		var bList []backupItem
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			low := strings.ToLower(e.Name())
			if strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".zip") || strings.HasSuffix(low, ".json") || strings.HasSuffix(low, ".bak") {
				if fi, err := e.Info(); err == nil {
					bList = append(bList, backupItem{
						path: filepath.Join(bDir, e.Name()),
						size: fi.Size(),
						mod:  fi.ModTime(),
					})
				}
			}
		}
		sort.Slice(bList, func(i, j int) bool {
			return bList[i].mod.After(bList[j].mod)
		})
		for i := DefaultKeepRecentBackups; i < len(bList); i++ {
			addCand(bList[i].path, bList[i].size, kindOldBackup)
		}
	}

	// 3. 升级遗留旧内核与旧二进制 (.old / .bak，绝不触碰活跃内核及配置/宿主 .cubex.bak)
	isStaleCoreArtifact := func(name string) bool {
		low := strings.ToLower(name)
		if strings.HasSuffix(low, ".cubex.bak") || strings.HasSuffix(low, ".db") || strings.HasSuffix(low, ".db-wal") || strings.HasSuffix(low, ".db-shm") {
			return false
		}
		if !(strings.HasSuffix(low, ".old") || strings.HasSuffix(low, ".bak")) {
			return false
		}
		return strings.Contains(low, "mihomo") || strings.Contains(low, "sing-box") || strings.Contains(low, "cubex")
	}
	for _, dir := range uniqueNonEmptyDirs(
		workDir,
		dataDir,
		filepath.Join(workDir, "bin"),
		filepath.Join(workDir, "store"),
		filepath.Join(workDir, "store", "bin"),
	) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, "cubex-tmp-") {
				if fi, err := e.Info(); err == nil {
					addCand(filepath.Join(dir, name), fi.Size(), kindTmpFile)
				}
				continue
			}
			if isStaleCoreArtifact(name) {
				if fi, err := e.Info(); err == nil {
					addCand(filepath.Join(dir, name), fi.Size(), kindStaleCore)
				}
				continue
			}
			// 下载归档安装包残余 (.tar.gz / .zip / .tgz 升级临时压缩包)
			low := strings.ToLower(name)
			if strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz") || strings.HasSuffix(low, ".zip") {
				if strings.Contains(low, "cubex") || strings.Contains(low, "mihomo") || strings.Contains(low, "sing-box") || strings.Contains(low, "geo") {
					if fi, err := e.Info(); err == nil {
						addCand(filepath.Join(dir, name), fi.Size(), kindArchiveCache)
					}
				}
			}
		}
	}

	// 4. tmp 目录中残余临时包
	for _, tDir := range uniqueNonEmptyDirs(filepath.Join(workDir, "tmp"), filepath.Join(dataDir, "tmp")) {
		entries, err := os.ReadDir(tDir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			low := strings.ToLower(e.Name())
			if strings.HasPrefix(e.Name(), "cubex-tmp-") || strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".zip") || strings.HasSuffix(low, ".tmp") {
				if fi, err := e.Info(); err == nil {
					addCand(filepath.Join(tDir, e.Name()), fi.Size(), kindArchiveCache)
				}
			}
		}
	}

	// 5. Linux 容器 /var/cache/apk 残余包缓存
	if runtime.GOOS == "linux" {
		if entries, err := os.ReadDir("/var/cache/apk"); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				low := strings.ToLower(e.Name())
				if strings.HasSuffix(low, ".apk") || strings.HasSuffix(low, ".tar.gz") {
					if fi, err := e.Info(); err == nil {
						addCand(filepath.Join("/var/cache/apk", e.Name()), fi.Size(), kindApkCache)
					}
				}
			}
		}
	}

	return out
}

func uniqueNonEmptyDirs(dirs ...string) []string {
	out := make([]string, 0, len(dirs))
	seen := make(map[string]struct{}, len(dirs))
	for _, raw := range dirs {
		d := strings.TrimSpace(raw)
		if d == "" {
			continue
		}
		c := filepath.Clean(d)
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out
}

// InspectStorageFootprint 纯只读巡检分区容量水位及白名单安全可回收空间明细。
func InspectStorageFootprint(workDir, dataDir string, logPaths []string) StorageReport {
	checkDir := strings.TrimSpace(dataDir)
	if checkDir == "" {
		checkDir = strings.TrimSpace(workDir)
	}
	totalMB, availMB, usedPct := DetectDiskStatsMB(checkDir)
	rep := StorageReport{
		TotalMB:     totalMB,
		AvailMB:     availMB,
		UsedPercent: usedPct,
	}
	if totalMB > 0 && ((availMB >= 0 && availMB < 150) || usedPct >= 85.0) {
		rep.LowDiskWarning = true
	}

	cands := collectSafeCleanCandidates(workDir, dataDir, logPaths)
	for _, c := range cands {
		rep.ReclaimableBytes += c.size
		rep.ItemsCount++
		switch c.kind {
		case kindOversizedLog:
			rep.LogsBytes += c.size
		case kindOldBackup:
			rep.OldBackupsBytes += c.size
		case kindStaleCore:
			rep.StaleCoreBytes += c.size
		case kindArchiveCache:
			rep.ArchiveCacheBytes += c.size
		case kindApkCache:
			rep.ApkCacheBytes += c.size
		case kindTmpFile:
			rep.TmpFilesBytes += c.size
		}
	}
	rep.ReclaimableMB = float64(rep.ReclaimableBytes) / (1024 * 1024)
	return rep
}

// CleanSafeStorageFootprint 按严格白名单执行无损瘦身（严禁删除活跃配置、活跃规则及数据库/-wal）。
func CleanSafeStorageFootprint(workDir, dataDir string, logPaths []string) StorageCleanResult {
	cands := collectSafeCleanCandidates(workDir, dataDir, logPaths)
	res := StorageCleanResult{
		CleanedDetails: make([]string, 0, len(cands)),
	}
	for _, c := range cands {
		if c.kind == kindOversizedLog {
			if err := os.Truncate(c.path, 0); err == nil {
				res.FreedBytes += c.size
				res.TruncatedLogs++
				res.CleanedDetails = append(res.CleanedDetails, "原地截断日志: "+filepath.Base(c.path))
			}
			continue
		}
		if err := os.Remove(c.path); err == nil {
			res.FreedBytes += c.size
			res.RemovedFiles++
			res.CleanedDetails = append(res.CleanedDetails, "清理缓存/旧副本: "+filepath.Base(c.path))
		}
	}
	res.FreedMB = float64(res.FreedBytes) / (1024 * 1024)
	res.ReportAfter = InspectStorageFootprint(workDir, dataDir, logPaths)
	return res
}
