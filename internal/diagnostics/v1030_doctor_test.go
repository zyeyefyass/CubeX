package diagnostics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV1030_AutoFixPort53RollsBackOnRestartFailure(t *testing.T) {
	tmp := t.TempDir()
	resolvPath := filepath.Join(tmp, "resolv.conf")
	dropInPath := filepath.Join(tmp, "resolved.conf.d", "99-cubex.conf")
	backupDir := filepath.Join(tmp, "backups")
	origResolv := "nameserver 127.0.0.53\nsearch lan\n"
	if err := os.WriteFile(resolvPath, []byte(origResolv), 0644); err != nil {
		t.Fatal(err)
	}

	deps := autoFixDeps{
		goos:              "linux",
		resolvConfPath:    resolvPath,
		resolvedDropIn:    dropInPath,
		systemdResolvReal: filepath.Join(tmp, "missing-real-resolv.conf"),
		listPort53: func(context.Context) (string, error) {
			return `LISTEN 0 4096 127.0.0.53:53 0.0.0.0:* users:(("systemd-resolve",pid=321,fd=12))`, nil
		},
		detectDefaultGw: func() (string, string) { return "192.0.2.1", "eth0" },
		runCmd: func(context.Context, string, ...string) (string, error) {
			return "Failed to restart", errors.New("exit status 1")
		},
	}

	res := autoFixPort53Listener(context.Background(), deps, "192.0.2.2", backupDir, DoctorAutoFixItemResult{ID: "port_53_listener"})
	if res.Status != "manual_required" {
		t.Fatalf("expected manual_required, got %s (%s)", res.Status, res.Message)
	}
	if !strings.Contains(res.Message, "回滚") {
		t.Fatalf("expected rollback message, got %q", res.Message)
	}
	// drop-in did not exist before -> must be removed on rollback
	if _, err := os.Stat(dropInPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s removed after rollback, err=%v", dropInPath, err)
	}
	// resolv.conf must be restored to original content
	gotResolv, err := os.ReadFile(resolvPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotResolv) != origResolv {
		t.Fatalf("resolv.conf not rolled back: got %q want %q", string(gotResolv), origResolv)
	}

	// RestoreDoctorBackup sanity check
	restoredPath := filepath.Join(tmp, "restored.conf")
	if err := RestoreDoctorBackup(res.BackupPath, restoredPath); err != nil {
		t.Fatalf("RestoreDoctorBackup failed: %v", err)
	}
	if raw, err := os.ReadFile(restoredPath); err != nil || string(raw) != origResolv {
		t.Fatalf("RestoreDoctorBackup content mismatch: %q err=%v", string(raw), err)
	}
}

func TestV1030_DoctorReportFiveStagesAndCachedSpeed(t *testing.T) {
	rep := RunDoctorCardWithOptions(context.Background(), "192.0.2.10", 2026, "198.18.0.0/15", t.TempDir(), DoctorOptions{
		ActiveCoreAlive: true,
		ActiveCoreName:  "sing-box",
		CachedMbps:      128.4,
		CachedNode:      "HK-Test-01",
		HasCachedSpeed:  true,
	})
	if len(rep.SummaryStages) != 5 {
		t.Fatalf("expected 5 summary stages, got %d", len(rep.SummaryStages))
	}
	if !strings.Contains(rep.SummaryStages[4].Summary, "128.4 Mbps") {
		t.Fatalf("stage 5 should include cached throughput, got %q", rep.SummaryStages[4].Summary)
	}
	md := rep.GenerateDesensitizedCard("v10.3.0", "sing-box")
	if !strings.Contains(md, "五段式极简体检摘要") {
		t.Fatalf("markdown report missing 5-stage summary section")
	}
}
