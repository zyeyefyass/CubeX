package main

import (
	"testing"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1022_UpgradeCoreActiveVsStandby(t *testing.T) {
	dir := t.TempDir()
	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	engMgr := engine.NewManager(dir, ir)
	rosMgr := ros.NewManager(dir)
	defer rosMgr.Close()
	rosMgr.SetLatestVersionProvidersForTest(
		func() (string, error) { return "v1.19.34", nil },
		func() (string, error) { return "v1.14.8", nil },
	)

	srv := &Server{
		workDir: dir,
		engMgr:  engMgr,
		rosMgr:  rosMgr,
	}

	// Verify standby detection logic when active engine != target
	if active := srv.engMgr.GetActiveEngine(); active != schema.EngineMihomo {
		t.Fatalf("expected initial active engine mihomo, got %s", active)
	}
	if _, standby, _, isLatest, err := srv.upgradeCoreSafely(schema.EngineSingbox); err == nil {
		if !standby {
			t.Fatalf("expected upgrading singbox while mihomo active to report standby=true")
		}
	} else {
		// Even on offline / mock without URL optimizer, standby classification must still be true
		if !standby {
			t.Fatalf("expected standby=true when active is mihomo and target is singbox (isLatest=%v, err=%v)", isLatest, err)
		}
	}

	if _, standby, _, _, _ := srv.upgradeCoreSafely(schema.EngineMihomo); standby {
		t.Fatalf("expected upgrading mihomo while mihomo active to report standby=false")
	}
}
