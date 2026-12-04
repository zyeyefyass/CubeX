package telemetry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV1019_TimelineChineseComplianceAndSystemAdaptGroup(t *testing.T) {
	if grp := NormalizeTimelineGroup(CatSystemAdapt); grp != "doctor_fix" {
		t.Fatalf("expected CatSystemAdapt to map to doctor_fix, got %q", grp)
	}

	rec := NewFlightRecorderWithCapacity(64, 256)
	rec.Record(CatSystemAdapt, "INFO", "当前容器未安装 nftables 加速组件，已自动采用标准用户态分流模式，上网不受影响", 2)

	dir := t.TempDir()
	activePath := filepath.Join(dir, "active.json")
	lkgPath := filepath.Join(dir, "lkg.json")
	guard := NewLKGConfigGuard(activePath, lkgPath, rec)
	if err := guard.PromoteAfterStable([]byte(`{"ok":1}`)); err != nil {
		t.Fatalf("PromoteAfterStable failed: %v", err)
	}
	_ = os.WriteFile(activePath, []byte(`bad`), 0644)
	if _, err := guard.FallbackToLKG(); err != nil {
		t.Fatalf("FallbackToLKG failed: %v", err)
	}

	snap := rec.Timeline24H(24, "all", 50)
	if snap.Warn24h != 0 {
		t.Fatalf("expected warn_24h=0 for INFO CatSystemAdapt + LKG events, got %d", snap.Warn24h)
	}
	for _, ev := range snap.Events {
		for _, forbidden := range []string{"Active ConfigIR", "Last-Known-Good", "Corrupted", "Kernel nftables", "$PATH"} {
			if strings.Contains(ev.Summary, forbidden) {
				t.Fatalf("forbidden English phrase %q in event summary: %q", forbidden, ev.Summary)
			}
		}
	}
}
