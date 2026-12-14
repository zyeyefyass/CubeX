package perf

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupOrphanTempFilesAndGuardManagedLogs(t *testing.T) {
	tmpDir := t.TempDir()
	etcDir := filepath.Join(tmpDir, "etc")
	if err := os.MkdirAll(etcDir, 0755); err != nil {
		t.Fatal(err)
	}

	orphan1 := filepath.Join(etcDir, "cubex-tmp-12345")
	keepFile := filepath.Join(etcDir, "config.yaml")
	if err := os.WriteFile(orphan1, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepFile, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	// With maxAge = 5m, brand-new orphan file is preserved; with maxAge = 0 (cold boot), it is removed.
	if n := CleanupOrphanTempFiles(5*time.Minute, etcDir); n != 0 {
		t.Fatalf("expected 0 removed for fresh file with maxAge=5m, got %d", n)
	}
	if n := CleanupOrphanTempFiles(0, etcDir); n != 1 {
		t.Fatalf("expected 1 removed with maxAge=0, got %d", n)
	}
	if _, err := os.Stat(orphan1); !os.IsNotExist(err) {
		t.Fatalf("expected orphan temp file removed, got err=%v", err)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("normal config file must remain intact: %v", err)
	}

	// GuardManagedLogsAndDisk must truncate oversized log in-place without deleting file
	bigLog := filepath.Join(tmpDir, "cubexd.err")
	smallLog := filepath.Join(tmpDir, "cubexd.log")
	payload := make([]byte, 2048)
	if err := os.WriteFile(bigLog, payload, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(smallLog, []byte("ok\n"), 0644); err != nil {
		t.Fatal(err)
	}

	truncated := GuardManagedLogsAndDisk(tmpDir, []string{bigLog, smallLog}, 1024, 1)
	if len(truncated) != 1 || truncated[0] != bigLog {
		t.Fatalf("expected only bigLog truncated, got %+v", truncated)
	}
	info, err := os.Stat(bigLog)
	if err != nil {
		t.Fatalf("truncated log file must still exist in-place: %v", err)
	}
	if info.Size() != 0 {
		t.Fatalf("expected truncated log size 0, got %d", info.Size())
	}
	smallInfo, err := os.Stat(smallLog)
	if err != nil || smallInfo.Size() != 3 {
		t.Fatalf("small log should be untouched, got size=%v err=%v", smallInfo, err)
	}
}
