package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/dataplane"
	"github.com/zyeyefyass/CubeX/internal/telemetry"
)

func TestV1019_FastPathDegradeChineseAndIdempotent(t *testing.T) {
	rec := telemetry.NewFlightRecorderWithCapacity(64, 256)
	sup := NewLTSDaemonSupervisor(nil, rec, nil, 50*time.Millisecond)

	// 1. Mock missing nft binary under container env -> pure Chinese, CatSystemAdapt, INFO level, no $PATH leak
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CUBEX_SUPERVISED", "1")
	spec := dataplane.FastPathSpec{TunInterface: "cubex-tun", DNSListenPort: 53}

	sup.EnableKernelFastPathSafely(context.Background(), spec)
	sup.EnableKernelFastPathSafely(context.Background(), spec) // 重复调用应幂等去重

	snap := rec.Timeline24H(24, "all", 50)
	if snap.Total24h != 1 {
		t.Fatalf("expected exactly 1 deduplicated event across repeated calls, got %d (%+v)", snap.Total24h, snap.Events)
	}
	if snap.Warn24h != 0 || snap.Crit24h != 0 {
		t.Fatalf("missing nft should be INFO (not WARN/CRIT), got warn=%d crit=%d", snap.Warn24h, snap.Crit24h)
	}
	ev := snap.Events[0]
	if ev.Category != telemetry.CatSystemAdapt || ev.Group != "doctor_fix" || ev.Level != "INFO" {
		t.Fatalf("unexpected category/group/level: %+v", ev)
	}
	if !strings.Contains(ev.Summary, "当前容器未安装 nftables 加速组件") ||
		strings.Contains(ev.Summary, "$PATH") ||
		strings.Contains(ev.Summary, "Kernel nftables") ||
		strings.Contains(ev.Summary, "exec:") {
		t.Fatalf("unexpected summary text: %q", ev.Summary)
	}
	if strings.Contains(snap.Headline, "拦截并自愈") {
		t.Fatalf("expected calm headline rather than network wave warning: %q", snap.Headline)
	}

	// 2. Non-container format message
	hostMsg := formatFastPathDegradeSummary(dataplane.ErrNftBinaryNotFound, false)
	if !strings.Contains(hostMsg, "当前系统未安装 nftables 加速组件") {
		t.Fatalf("unexpected non-container message: %q", hostMsg)
	}
	permMsg := formatFastPathDegradeSummary(errors.New("apply atomic nft fastpath failed: exit status 1 (out: Operation not permitted)"), true)
	if !strings.Contains(permMsg, "权限受限") || strings.Contains(permMsg, "Operation not permitted") {
		t.Fatalf("unexpected permission message: %q", permMsg)
	}

	// 3. Boot failure LKG record must also remain Chinese
	tmpDir := t.TempDir()
	guard := telemetry.NewLKGConfigGuard(filepath.Join(tmpDir, "a.json"), filepath.Join(tmpDir, "lkg.json"), rec)
	_ = os.WriteFile(filepath.Join(tmpDir, "lkg.json"), []byte(`{"ok":true}`), 0644)
	_ = sup.BootOrReloadConfig(context.Background(), []byte(`{"bad":true}`), func(_ context.Context, raw []byte) error {
		if strings.Contains(string(raw), `"bad":true`) {
			return errors.New("simulated boot fail")
		}
		return nil
	})
	_ = guard
	sup2 := NewLTSDaemonSupervisor(guard, rec, nil, 50*time.Millisecond)
	if err := sup2.BootOrReloadConfig(context.Background(), []byte(`{"bad":true}`), func(_ context.Context, raw []byte) error {
		if strings.Contains(string(raw), `"bad":true`) {
			return errors.New("simulated boot fail")
		}
		return nil
	}); err != nil {
		t.Fatalf("unexpected fallback err: %v", err)
	}
	for _, item := range rec.Snapshot(10) {
		if strings.Contains(item.Summary, "Active config") || strings.Contains(item.Summary, "Last-Known-Good") || strings.Contains(item.Summary, "Corrupted active config") {
			t.Fatalf("raw English found in timeline event: %+v", item)
		}
	}
}
