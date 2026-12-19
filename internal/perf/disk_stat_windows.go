//go:build windows

package perf

// DetectDiskFreeMB 在 Windows 宿主开发与单测环境返回安全余量，实际容器校验运行于 Linux。
func DetectDiskFreeMB(path string) int64 {
	return 10240
}

// DetectDiskStatsMB 在 Windows 宿主环境返回安全占位盘容统计。
func DetectDiskStatsMB(path string) (int64, int64, float64) {
	return 20480, 10240, 50.0
}
