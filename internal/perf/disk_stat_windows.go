//go:build windows

package perf

// DetectDiskFreeMB 在 Windows 宿主开发与单测环境返回安全余量，实际容器校验运行于 Linux。
func DetectDiskFreeMB(path string) int64 {
	return 10240
}
