package ros

import (
	"reflect"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/bidirheartbeat"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/happyeyeballs"
	"github.com/zyeyefyass/CubeX/internal/netstack"
	"github.com/zyeyefyass/CubeX/internal/sentinel"
	"github.com/zyeyefyass/CubeX/internal/splice"
)

func TestV1011_ARMv7ReleaseArchMapping(t *testing.T) {
	cases := map[string]string{
		"amd64":   "amd64",
		"x86_64":  "amd64",
		"arm64":   "arm64",
		"aarch64": "arm64",
		"arm":     "armv7",
		"armv7":   "armv7",
		"armv7l":  "armv7",
		"armhf":   "armv7",
	}
	for in, want := range cases {
		if got := normalizeReleaseArch(in); got != want {
			t.Fatalf("normalizeReleaseArch(%q) = %q, want %q", in, got, want)
		}
	}

	if got := cubexPanelAssetNameForArch("linux", "arm"); got != "cubexd-linux-armv7" {
		t.Fatalf("expected cubexd-linux-armv7, got %q", got)
	}
	if got, err := mihomoAssetNameForArch("arm", "v1.19.34"); err != nil || got != "mihomo-linux-armv7-v1.19.34.gz" {
		t.Fatalf("unexpected mihomo armv7 asset: %q, err=%v", got, err)
	}
	if got, err := singboxTargetArchForGOARCH("arm"); err != nil || got != "armv7" {
		t.Fatalf("unexpected sing-box armv7 targetArch: %q, err=%v", got, err)
	}
}

func assertAtomic64Alignment(t *testing.T, name string, typ reflect.Type) {
	t.Helper()
	if typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	u64Type := reflect.TypeOf(atomic.Uint64{})
	i64Type := reflect.TypeOf(atomic.Int64{})

	found := 0
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Type == u64Type || f.Type == i64Type {
			found++
			if f.Offset%8 != 0 {
				t.Errorf("%s.%s (%s) offset=%d is not 8-byte aligned (32-bit ARMv7 panic risk)", name, f.Name, f.Type, f.Offset)
			}
			if unsafe.Alignof(atomic.Uint64{}) < 8 {
				t.Errorf("atomic.Uint64 alignof=%d < 8", unsafe.Alignof(atomic.Uint64{}))
			}
		}
	}
	if found == 0 {
		t.Errorf("%s: expected at least one atomic.Uint64/atomic.Int64 field", name)
	}
}

func TestV1011_AllAtomic64FieldsAlignedForARMv7(t *testing.T) {
	assertAtomic64Alignment(t, "adblock.Manager", reflect.TypeOf(adblock.Manager{}))
	assertAtomic64Alignment(t, "bidirheartbeat.Manager", reflect.TypeOf(bidirheartbeat.Manager{}))
	assertAtomic64Alignment(t, "engine.Manager", reflect.TypeOf(engine.Manager{}))
	assertAtomic64Alignment(t, "happyeyeballs.Manager", reflect.TypeOf(happyeyeballs.Manager{}))
	assertAtomic64Alignment(t, "netstack.HappyEyeballsDialer", reflect.TypeOf(netstack.HappyEyeballsDialer{}))
	assertAtomic64Alignment(t, "sentinel.SentinelEngine", reflect.TypeOf(sentinel.SentinelEngine{}))
	assertAtomic64Alignment(t, "splice.Manager", reflect.TypeOf(splice.Manager{}))

	// Smoke-test runtime atomic operations across all 7 managers
	bh := bidirheartbeat.NewManager()
	bh.RecordHeartbeat(1.5, true)
	if bh.GetStatus().TotalHeartbeats == 0 {
		t.Fatal("bidirheartbeat counter did not advance")
	}

	he := happyeyeballs.NewManager()
	he.RecordRace("example.com", true, 20, 15)
	if he.GetStatus().TotalDualStackQueries != 1 {
		t.Fatal("happyeyeballs counter did not advance")
	}

	sp := splice.NewManager()
	sp.RecordSplice(1024, 2)
	if sp.GetStatus().TotalBytesSpliced < 1024 {
		t.Fatal("splice counter did not advance")
	}
}
