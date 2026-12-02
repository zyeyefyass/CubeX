//go:build !linux

package config

import (
	"os"
	"strings"
)

func statfsAvailableMiB(dir string) int64 {
	if strings.TrimSpace(os.Getenv("CUBEX_RUNTIME_DIR")) != "" {
		return 64
	}
	return 0
}
