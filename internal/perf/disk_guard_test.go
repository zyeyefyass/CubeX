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

func TestInspectAndCleanSafeStorageFootprint_PreservesDBAndWAL(t *testing.T) {
	workDir := t.TempDir()
	dataDir := filepath.Join(workDir, "data")
	binDir := filepath.Join(workDir, "bin")
	backupsDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backupsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Protected files (MUST NEVER BE DELETED)
	irFile := filepath.Join(dataDir, "config.ir.json")
	dbFile := filepath.Join(dataDir, "singbox_cache.db")
	walFile := filepath.Join(dataDir, "singbox_cache.db-wal")
	hostBakFile := filepath.Join(workDir, "firewall.cubex.bak")
	activeCore := filepath.Join(binDir, "mihomo")
	for _, f := range []string{irFile, dbFile, walFile, hostBakFile, activeCore} {
		if err := os.WriteFile(f, []byte("protected-data"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	// Safe reclaimable candidates: stale .old core, archive cache, oversized log, >3 old backups
	staleCore := filepath.Join(binDir, "mihomo.old")
	archivePkg := filepath.Join(workDir, "cubex-upgrade.tar.gz")
	bigLog := filepath.Join(dataDir, "cubexd.log")
	_ = os.WriteFile(staleCore, make([]byte, 4096), 0644)
	_ = os.WriteFile(archivePkg, make([]byte, 8192), 0644)
	_ = os.WriteFile(bigLog, make([]byte, 2*1024*1024), 0644)

	now := time.Now()
	var backupFiles []string
	for i := 0; i < 5; i++ {
		bp := filepath.Join(backupsDir, "backup-"+string(rune('a'+i))+".json")
		_ = os.WriteFile(bp, make([]byte, 1024), 0644)
		mod := now.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(bp, mod, mod)
		backupFiles = append(backupFiles, bp)
	}

	rep := InspectStorageFootprint(workDir, dataDir, []string{bigLog})
	if rep.StaleCoreBytes != 4096 || rep.ArchiveCacheBytes != 8192 || rep.OldBackupsBytes != 2048 || rep.LogsBytes != 2*1024*1024 {
		t.Fatalf("unexpected footprint breakdown: %+v", rep)
	}

	res := CleanSafeStorageFootprint(workDir, dataDir, []string{bigLog})
	if res.TruncatedLogs != 1 || res.RemovedFiles != 4 {
		t.Fatalf("expected 1 truncated log and 4 removed files, got %+v", res)
	}
	if _, err := os.Stat(staleCore); !os.IsNotExist(err) {
		t.Fatalf("expected staleCore removed")
	}
	if _, err := os.Stat(archivePkg); !os.IsNotExist(err) {
		t.Fatalf("expected archivePkg removed")
	}
	if st, err := os.Stat(bigLog); err != nil || st.Size() != 0 {
		t.Fatalf("expected bigLog truncated in place to 0, got stat=%v err=%v", st, err)
	}
	// Protected files MUST all remain untouched!
	for _, f := range []string{irFile, dbFile, walFile, hostBakFile, activeCore, backupFiles[2], backupFiles[3], backupFiles[4]} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("protected file %s must NOT be deleted: %v", f, err)
		}
	}
}
