package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveStorageLayout_SingleStoreMount(t *testing.T) {
	root := t.TempDir()
	storeDir := filepath.Join(root, "store")
	if err := os.MkdirAll(storeDir, 0755); err != nil {
		t.Fatal(err)
	}

	mounts := "/dev/sda1 " + filepath.ToSlash(storeDir) + " ext4 rw,relatime 0 0\n"
	layout := resolveStorageLayoutWithEnv(root, "", "", mounts)
	if layout.Mode != StorageModeSingleStore {
		t.Fatalf("expected mode %q, got %q", StorageModeSingleStore, layout.Mode)
	}
	if layout.DataDir != filepath.Join(storeDir, "data") {
		t.Fatalf("unexpected DataDir: %s", layout.DataDir)
	}
	if layout.EtcDir != filepath.Join(storeDir, "etc") {
		t.Fatalf("unexpected EtcDir: %s", layout.EtcDir)
	}
	if layout.ManifestPath != filepath.Join(storeDir, ManifestFileName) {
		t.Fatalf("unexpected ManifestPath: %s", layout.ManifestPath)
	}
}

func TestResolveStorageLayout_LegacyDualPreserved(t *testing.T) {
	root := t.TempDir()
	// Simulate image layer having an empty /app/store directory while user bind-mounted /app/data & /app/etc
	if err := os.MkdirAll(filepath.Join(root, "store"), 0755); err != nil {
		t.Fatal(err)
	}
	legacyData := filepath.Join(root, "data")
	legacyEtc := filepath.Join(root, "etc")
	if err := os.MkdirAll(legacyData, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(legacyEtc, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyData, "config.ir.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}

	mounts := "/dev/sda1 " + filepath.ToSlash(legacyData) + " ext4 rw 0 0\n"
	layout := resolveStorageLayoutWithEnv(root, "", "", mounts)
	if layout.Mode != StorageModeLegacyDual {
		t.Fatalf("expected legacy_dual when /app/data has data and /app/store is unmounted, got %q", layout.Mode)
	}
	if layout.DataDir != legacyData || layout.EtcDir != legacyEtc {
		t.Fatalf("unexpected legacy dirs: data=%s etc=%s", layout.DataDir, layout.EtcDir)
	}
}

func TestEnsureStoreLayout_MigratesSeedFilesNonDestructively(t *testing.T) {
	root := t.TempDir()
	legacyData := filepath.Join(root, "data")
	storeDir := filepath.Join(root, "store")
	if err := os.MkdirAll(legacyData, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyData, "config.ir.json"), []byte(`{"migrated":true}`), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CUBEX_STORE_DIR", storeDir)
	layout, err := EnsureStoreLayout(root)
	if err != nil {
		t.Fatalf("EnsureStoreLayout error: %v", err)
	}
	if layout.Mode != StorageModeSingleStore {
		t.Fatalf("expected single_store, got %s", layout.Mode)
	}
	migratedBytes, err := os.ReadFile(filepath.Join(storeDir, "data", "config.ir.json"))
	if err != nil {
		t.Fatalf("expected migrated config.ir.json in store/data: %v", err)
	}
	if string(migratedBytes) != `{"migrated":true}` {
		t.Fatalf("unexpected migrated content: %s", string(migratedBytes))
	}

	// Ensure existing store file is NOT overwritten on subsequent EnsureStoreLayout runs
	if err := os.WriteFile(filepath.Join(legacyData, "config.ir.json"), []byte(`{"stale":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureStoreLayout(root); err != nil {
		t.Fatal(err)
	}
	afterBytes, _ := os.ReadFile(filepath.Join(storeDir, "data", "config.ir.json"))
	if string(afterBytes) != `{"migrated":true}` {
		t.Fatalf("existing store file was overwritten: %s", string(afterBytes))
	}
}

func TestInstallManifest_AtomicSaveAndReload(t *testing.T) {
	dir := t.TempDir()
	mPath := filepath.Join(dir, ManifestFileName)

	initial := &InstallManifest{
		Version:      "v9.998",
		PlatformID:   "fnos",
		DeployMethod: "deployer",
		InstallDir:   "/app",
		StorageMode:  StorageModeSingleStore,
		StoreDir:     "/app/store",
		DataDir:      "/app/store/data",
		EtcDir:       "/app/store/etc",
		ListenPort:   2026,
		NetworkMode:  "host",
	}
	if err := SaveInstallManifest(mPath, initial); err != nil {
		t.Fatalf("SaveInstallManifest failed: %v", err)
	}

	loaded, err := LoadInstallManifest(mPath)
	if err != nil {
		t.Fatalf("LoadInstallManifest failed: %v", err)
	}
	if loaded.SchemaVersion != ManifestSchemaVersion {
		t.Fatalf("expected schema %s, got %s", ManifestSchemaVersion, loaded.SchemaVersion)
	}
	if loaded.InstalledAt == "" || loaded.UpdatedAt == "" {
		t.Fatalf("timestamps not populated: %+v", loaded)
	}

	origInstalledAt := loaded.InstalledAt
	updated := *loaded
	updated.Version = "v10.0"
	updated.InstalledAt = ""
	if err := SaveInstallManifest(mPath, &updated); err != nil {
		t.Fatalf("second SaveInstallManifest failed: %v", err)
	}
	reloaded, err := LoadInstallManifest(mPath)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.InstalledAt != origInstalledAt {
		t.Fatalf("InstalledAt was not preserved: want %s, got %s", origInstalledAt, reloaded.InstalledAt)
	}
	if reloaded.Version != "v10.0" {
		t.Fatalf("Version not updated: got %s", reloaded.Version)
	}
}

func TestIsMountPointFromMounts_EscapedSpaces(t *testing.T) {
	mounts := "overlay / rw 0 0\n/dev/nvme0n1p2 /vol1/my\\040store/cubex ext4 rw 0 0\n"
	if !isMountPointFromMounts("/vol1/my store/cubex/", mounts) {
		t.Fatal("expected escaped-space mountpoint to match")
	}
	if isMountPointFromMounts("/app/data", mounts) {
		t.Fatal("unexpected match for unmounted /app/data")
	}
}

func TestResolveStorageLayout_InstallerManifestTopologies(t *testing.T) {
	// 1. Bare-metal / PVE LXC / iStoreOS .run (/opt/cubex/{install.manifest.json,data,etc})
	bareRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bareRoot, "data"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(bareRoot, "etc"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bareRoot, "data", "config.ir.json"), []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	bareManifest := `{
  "schema_version": "10.0",
  "version": "v9.998",
  "platform_id": "pve_lxc",
  "deploy_method": "lxc",
  "install_dir": "` + filepath.ToSlash(bareRoot) + `",
  "storage_mode": "legacy_dual",
  "data_dir": "` + filepath.ToSlash(filepath.Join(bareRoot, "data")) + `",
  "etc_dir": "` + filepath.ToSlash(filepath.Join(bareRoot, "etc")) + `",
  "listen_port": 2026,
  "network_mode": "lxc",
  "installed_at": "2026-11-30T06:00:00Z",
  "updated_at": "2026-11-30T06:00:00Z"
}
`
	if err := os.WriteFile(filepath.Join(bareRoot, ManifestFileName), []byte(bareManifest), 0644); err != nil {
		t.Fatal(err)
	}
	bareLayout := resolveStorageLayoutWithEnv(bareRoot, "", "", "")
	if bareLayout.Mode != StorageModeLegacyDual {
		t.Fatalf("expected legacy_dual for bare-metal /opt/cubex topology, got %s", bareLayout.Mode)
	}
	if bareLayout.ManifestPath != filepath.Join(bareRoot, ManifestFileName) {
		t.Fatalf("unexpected bare-metal ManifestPath: %s", bareLayout.ManifestPath)
	}
	loadedBare, err := LoadInstallManifest(bareLayout.ManifestPath)
	if err != nil {
		t.Fatalf("LoadInstallManifest(bare) failed: %v", err)
	}
	if loadedBare.PlatformID != "pve_lxc" || loadedBare.ListenPort != 2026 || loadedBare.StorageMode != StorageModeLegacyDual {
		t.Fatalf("unexpected bare manifest fields: %+v", loadedBare)
	}

	// 2. Linux Docker host dir (/opt/cubex/store/{install.manifest.json,data,etc})
	dockerHostRoot := t.TempDir()
	storeDir := filepath.Join(dockerHostRoot, "store")
	if err := os.MkdirAll(filepath.Join(storeDir, "data"), 0755); err != nil {
		t.Fatal(err)
	}
	dockerManifest := `{
  "schema_version": "10.0",
  "version": "v9.998",
  "platform_id": "linux",
  "deploy_method": "docker",
  "install_dir": "` + filepath.ToSlash(dockerHostRoot) + `",
  "storage_mode": "single_store",
  "store_dir": "/app/store",
  "data_dir": "/app/store/data",
  "etc_dir": "/app/store/etc",
  "listen_port": 2026,
  "network_mode": "host",
  "installed_at": "2026-11-30T06:00:00Z",
  "updated_at": "2026-11-30T06:00:00Z"
}
`
	if err := os.WriteFile(filepath.Join(storeDir, ManifestFileName), []byte(dockerManifest), 0644); err != nil {
		t.Fatal(err)
	}
	dockerLayout := resolveStorageLayoutWithEnv(dockerHostRoot, "", "", "")
	if dockerLayout.Mode != StorageModeSingleStore {
		t.Fatalf("expected single_store for docker store topology, got %s", dockerLayout.Mode)
	}
	if dockerLayout.ManifestPath != filepath.Join(storeDir, ManifestFileName) {
		t.Fatalf("unexpected docker ManifestPath: %s", dockerLayout.ManifestPath)
	}
	loadedDocker, err := LoadInstallManifest(dockerLayout.ManifestPath)
	if err != nil {
		t.Fatalf("LoadInstallManifest(docker) failed: %v", err)
	}
	if loadedDocker.PlatformID != "linux" || loadedDocker.StoreDir != "/app/store" || loadedDocker.DeployMethod != "docker" {
		t.Fatalf("unexpected docker manifest fields: %+v", loadedDocker)
	}
}

func TestV10_MigrationSnapshotDualPathConflictAndRollback(t *testing.T) {
	root := t.TempDir()
	storeDir := filepath.Join(root, "store")
	legacyData := filepath.Join(root, "data")
	legacyEtc := filepath.Join(root, "etc")
	if err := os.MkdirAll(legacyData, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(legacyEtc, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyData, "config.ir.json"), []byte(`{"version":"v9.999"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyEtc, "config.yaml"), []byte("mixed-port: 7890\n"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("CUBEX_STORE_DIR", storeDir)
	layout, err := EnsureStoreLayout(root)
	if err != nil {
		t.Fatalf("EnsureStoreLayout failed: %v", err)
	}
	if layout.MigrationSnapshotPath == "" {
		t.Fatalf("expected non-empty MigrationSnapshotPath before migration")
	}
	if !fileExists(filepath.Join(layout.MigrationSnapshotPath, "snapshot.manifest.json")) {
		t.Fatalf("expected snapshot.manifest.json inside %s", layout.MigrationSnapshotPath)
	}
	if layout.Conflict == nil || !layout.Conflict.HasConflict || len(layout.Conflict.ConflictingFiles) < 2 {
		t.Fatalf("expected dual-path conflict detected when legacy and store both hold configs, got %+v", layout.Conflict)
	}

	// Simulate first-boot corruption of legacy config and verify atomic rollback from snapshot
	if err := os.WriteFile(filepath.Join(legacyData, "config.ir.json"), []byte(`{"corrupted":true}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RollbackMigrationSnapshot(layout.MigrationSnapshotPath, root); err != nil {
		t.Fatalf("RollbackMigrationSnapshot failed: %v", err)
	}
	restored, err := os.ReadFile(filepath.Join(legacyData, "config.ir.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != `{"version":"v9.999"}` {
		t.Fatalf("expected original v9.999 config restored, got %s", string(restored))
	}

	// Verify symlinked legacy dir rollback cleanly unlinks symlink and restores standalone directory
	_ = os.RemoveAll(legacyData)
	if err := os.Symlink(filepath.Join(storeDir, "data"), legacyData); err == nil {
		if err := os.WriteFile(filepath.Join(storeDir, "data", "config.ir.json"), []byte(`{"broken":"store"}`), 0644); err != nil {
			t.Fatal(err)
		}
		if err := RollbackMigrationSnapshot(layout.MigrationSnapshotPath, root); err != nil {
			t.Fatalf("RollbackMigrationSnapshot over symlink failed: %v", err)
		}
		if isSymlink(legacyData) {
			t.Fatalf("expected rollback to replace symlink with standalone legacy data directory")
		}
		restoredAfterSym, _ := os.ReadFile(filepath.Join(legacyData, "config.ir.json"))
		if string(restoredAfterSym) != `{"version":"v9.999"}` {
			t.Fatalf("expected v9.999 config restored after symlink rollback, got %s", string(restoredAfterSym))
		}
	}
}
