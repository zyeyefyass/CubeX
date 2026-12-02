//go:build linux

package config

import (
	"syscall"
)

func statfsAvailableMiB(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0
	}
	availBytes := st.Bavail * uint64(st.Bsize)
	return int64(availBytes / (1024 * 1024))
}
