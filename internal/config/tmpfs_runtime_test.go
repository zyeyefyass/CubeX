package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveCacheDBPolicy_Tiers(t *testing.T) {
	rtDir := t.TempDir()
	fallback := t.TempDir()
	t.Setenv("CUBEX_RUNTIME_DIR", rtDir)

	// 1. <=256MB 设备必须关闭 Fake-IP 磁盘持久化且不迁入 tmpfs
	dir256, useTmpfs256, disablePersist256 := ResolveCacheDBPolicy(fallback, 256)
	if !disablePersist256 || useTmpfs256 || dir256 != fallback {
		t.Fatalf("256MB tier mismatch: dir=%s useTmpfs=%v disablePersist=%v", dir256, useTmpfs256, disablePersist256)
	}

	// 2. >256MB 且 tmpfs 可用 >=32MiB 应迁入 <rtDir>/cache
	dir512, useTmpfs512, disablePersist512 := ResolveCacheDBPolicy(fallback, 512)
	wantCache := filepath.Join(rtDir, "cache")
	if disablePersist512 || !useTmpfs512 || dir512 != wantCache {
		t.Fatalf("512MB tier mismatch: dir=%s (want %s) useTmpfs=%v disablePersist=%v", dir512, wantCache, useTmpfs512, disablePersist512)
	}
}

func TestEnforceRuntimeTmpfsQuota(t *testing.T) {
	dir := t.TempDir()
	oldLog := filepath.Join(dir, "core-diag.log.1")
	activeLog := filepath.Join(dir, "core-diag.log")
	if err := os.WriteFile(oldLog, make([]byte, 5*1024), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activeLog, make([]byte, 5*1024), 0600); err != nil {
		t.Fatal(err)
	}
	after := EnforceRuntimeTmpfsQuota(dir, 6*1024)
	if after > 6*1024 {
		t.Fatalf("expected quota enforced <=6KiB, got %d", after)
	}
	if _, err := os.Stat(oldLog); !os.IsNotExist(err) {
		t.Fatalf("expected rotated .1 log pruned first")
	}
}

func TestWriteFileAtomic_SyncsAndPersists(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "nested", "state.json")
	payload := []byte(`{"ok":true}`)
	if err := WriteFileAtomic(dest, payload, 0600); err != nil {
		t.Fatalf("WriteFileAtomic failed: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("unexpected content: %q err=%v", string(got), err)
	}
}
