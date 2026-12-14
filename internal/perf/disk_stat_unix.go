//go:build !windows

package perf

import "syscall"

// DetectDiskFreeMB 返回目标目录所在文件系统的剩余可用空间（MiB）；探测失败返回 -1。
func DetectDiskFreeMB(path string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return -1
	}
	avail := uint64(st.Bavail) * uint64(st.Bsize)
	return int64(avail / (1024 * 1024))
}
