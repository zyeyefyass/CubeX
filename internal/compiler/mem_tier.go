package compiler

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/perf"
)

// MemoryTierProfile defines tiered kernel memory parameters calibrated by host RAM.
type MemoryTierProfile struct {
	TierName            string
	HostRAMMiB          int64
	MihomoDNSCacheSize  int
	SingboxDNSCacheCap  int
	MihomoGeodataLoader string
	StoreFakeIPPersist  bool
	SingboxCacheDBPath  string
}

// ResolveMemoryTierProfile detects host/container RAM (with optional CUBEX_HOST_RAM_MB override for tests)
// and returns memory-calibrated cache sizes for both Mihomo and sing-box.
func ResolveMemoryTierProfile() MemoryTierProfile {
	ramMB := perf.DetectTotalRAMMb()
	if raw := strings.TrimSpace(os.Getenv("CUBEX_HOST_RAM_MB")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			ramMB = parsed
		}
	}

	cacheDir, useTmpfs, disableFakeIPPersist := config.ResolveCacheDBPolicy("", ramMB)
	sbCachePath := "singbox_cache.db"
	if useTmpfs && cacheDir != "" {
		sbCachePath = filepath.Join(cacheDir, "singbox_cache.db")
	}
	storeFakeIP := !disableFakeIPPersist

	switch {
	case ramMB < 512:
		return MemoryTierProfile{
			TierName:            "ultra-low",
			HostRAMMiB:          ramMB,
			MihomoDNSCacheSize:  512,
			SingboxDNSCacheCap:  512,
			MihomoGeodataLoader: "memconservative",
			StoreFakeIPPersist:  storeFakeIP,
			SingboxCacheDBPath:  sbCachePath,
		}
	case ramMB < 1024:
		return MemoryTierProfile{
			TierName:            "low",
			HostRAMMiB:          ramMB,
			MihomoDNSCacheSize:  1024,
			SingboxDNSCacheCap:  1024,
			MihomoGeodataLoader: "memconservative",
			StoreFakeIPPersist:  storeFakeIP,
			SingboxCacheDBPath:  sbCachePath,
		}
	case ramMB < 2048:
		return MemoryTierProfile{
			TierName:            "standard",
			HostRAMMiB:          ramMB,
			MihomoDNSCacheSize:  1536,
			SingboxDNSCacheCap:  1536,
			MihomoGeodataLoader: "memconservative",
			StoreFakeIPPersist:  storeFakeIP,
			SingboxCacheDBPath:  sbCachePath,
		}
	default:
		return MemoryTierProfile{
			TierName:            "high",
			HostRAMMiB:          ramMB,
			MihomoDNSCacheSize:  2048,
			SingboxDNSCacheCap:  2048,
			MihomoGeodataLoader: "memconservative",
			StoreFakeIPPersist:  storeFakeIP,
			SingboxCacheDBPath:  sbCachePath,
		}
	}
}
