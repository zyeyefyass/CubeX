//go:build !windows

package perf

import "syscall"

// DetectDiskFreeMB 返回目标目录所在文件系统的剩余可用空间（MiB）；探测失败返回 -1。
func DetectDiskFreeMB(path string) int64 {
	totalMB, availMB, _ := DetectDiskStatsMB(path)
	if totalMB < 0 {
		return -1
	}
	return availMB
}

// DetectDiskStatsMB 返回目标目录所在文件系统的 (totalMB, availMB, usedPercent)；失败返回 (-1, -1, 0)。
func DetectDiskStatsMB(path string) (int64, int64, float64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return -1, -1, 0
	}
	bsize := uint64(st.Bsize)
	totalBytes := uint64(st.Blocks) * bsize
	availBytes := uint64(st.Bavail) * bsize
	freeBytes := uint64(st.Bfree) * bsize
	if totalBytes == 0 {
		return 0, 0, 0
	}
	usedBytes := uint64(0)
	if totalBytes > freeBytes {
		usedBytes = totalBytes - freeBytes
	}
	usedPct := (float64(usedBytes) / float64(totalBytes)) * 100.0
	return int64(totalBytes / (1024 * 1024)), int64(availBytes / (1024 * 1024)), usedPct
}
