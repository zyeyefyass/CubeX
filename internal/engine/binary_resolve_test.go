package engine

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestResolveCoreBinaryPath_WorkDirAndNormalization(t *testing.T) {
	tmpDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	archDir := filepath.Join(tmpDir, "bin", runtime.GOARCH)
	if err := os.MkdirAll(archDir, 0755); err != nil {
		t.Fatal(err)
	}
	sbPath := filepath.Join(archDir, "sing-box"+ext)
	if err := os.WriteFile(sbPath, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	resolved, err := ResolveCoreBinaryPath(tmpDir, "singbox")
	if err != nil {
		t.Fatalf("expected ResolveCoreBinaryPath to find sing-box under bin/%s, got err=%v", runtime.GOARCH, err)
	}
	if filepath.Clean(resolved) != filepath.Clean(sbPath) {
		t.Fatalf("resolved=%q, want %q", resolved, sbPath)
	}

	missingPath, mErr := ResolveCoreBinaryPath(t.TempDir(), "mihomo-nonexistent-test")
	if mErr == nil || missingPath != "" {
		t.Fatalf("expected missing binary error, got path=%q err=%v", missingPath, mErr)
	}
	var cErr *CoreBinaryError
	if !errors.As(mErr, &cErr) || !cErr.Missing {
		t.Fatalf("expected *CoreBinaryError with Missing=true, got %T (%v)", mErr, mErr)
	}
}

func TestSwitchEngine_AbortsZeroDowntimeWhenTargetBinaryMissing(t *testing.T) {
	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "mock tun ok" }

	workDir := t.TempDir()
	setupFakeCoreBinaries(t, workDir)
	clashAddr, clashPort := reserveFreeTCPAddr(t)

	t.Setenv("CUBEX_ENGINE_TEST_HELPER", "1")
	t.Setenv("CUBEX_FAKE_CLASH_ADDR", clashAddr)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = 0

	mgr := &Manager{
		ir:                ir,
		lastKnownGoodIR:   ir.Clone(),
		workDir:           workDir,
		activeEngine:      schema.EngineMihomo,
		clashAPI:          "http://" + clashAddr,
		httpClient:        &http.Client{Timeout: time.Second},
		statusCh:          make(chan schema.EngineType, 4),
		precompiledConfig: make(map[schema.EngineType][]byte),
		stopCh:            make(chan struct{}),
	}
	defer mgr.Stop()

	if res, err := mgr.SwitchEngine(schema.EngineMihomo); err != nil || !res.Success {
		t.Fatalf("initial SwitchEngine(mihomo) failed: err=%v res=%+v", err, res)
	}
	origPID := mgr.GetCurrentProcPID()
	if origPID <= 0 {
		t.Fatalf("expected running mihomo PID > 0")
	}

	// Remove sing-box binary and override PATH so fallback LookPath cannot satisfy it either
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	sbBin := filepath.Join(workDir, "bin", "sing-box"+ext)
	if err := os.Remove(sbBin); err != nil {
		t.Fatalf("remove sing-box binary: %v", err)
	}
	t.Setenv("PATH", t.TempDir())

	res, err := mgr.SwitchEngine(schema.EngineSingbox)
	if err == nil || res == nil || res.Success {
		t.Fatalf("expected SwitchEngine(singbox) to abort when binary missing, got res=%+v err=%v", res, err)
	}
	var cErr *CoreBinaryError
	if !errors.As(err, &cErr) || !cErr.Missing {
		t.Fatalf("expected *CoreBinaryError Missing=true, got %T: %v", err, err)
	}
	if !strings.Contains(res.ErrorMessage, "缺失") {
		t.Fatalf("expected Chinese binary missing message, got %q", res.ErrorMessage)
	}
	if mgr.GetCurrentProcPID() != origPID || mgr.GetActiveEngine() != schema.EngineMihomo || !mgr.IsCoreReady() {
		t.Fatalf("expected active mihomo PID=%d to stay healthy without interruption, got PID=%d eng=%s ready=%v",
			origPID, mgr.GetCurrentProcPID(), mgr.GetActiveEngine(), mgr.IsCoreReady())
	}
}
