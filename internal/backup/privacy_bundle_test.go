package backup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPrivacyDiagnosticBundle_ZeroRawLeaksAndNonRestorable(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}

	dirtySecrets := []string{
		"s3cr3t-clash-api-token-99",
		"https://sub.example-dirty.test/api/v1/client/subscribe?token=abc987xyz654",
		"12345678-1234-5678-9abc-def012345678",
		"ultra-secret-node-pwd",
		"BEGIN RSA PRIVATE KEY",
		"MIIEowIBAAKCAQEAdirtyPrivateKeyPayload0123456789ABCDEF",
		"203.0.113.77",
		"192.0.2.55",
		"198.51.100.88",
		"AA:BB:CC:DD:EE:FF",
		"客厅老王手机",
		"https://hooks.internal.example/alert/secret-path",
		"webhook-hmac-signing-key-42",
		"ros-admin-pass-777",
		"sk-dirty-ai-api-key-999999",
	}

	_ = os.WriteFile(filepath.Join(dataDir, "config.ir.json"), []byte(`{
		"meta": {"active_engine": "singbox", "proxy_mode": "rule"},
		"network": {"clash_secret": "s3cr3t-clash-api-token-99"},
		"dns": {"enhanced_mode": "fake-ip", "ecs_enabled": false},
		"family_scenes": {"new_devices_default_direct": true},
		"subscriptions": [{"id": "s1", "name": "主力机场", "url": "https://sub.example-dirty.test/api/v1/client/subscribe?token=abc987xyz654"}],
		"proxies": [{"name": "Node-A", "server": "203.0.113.77", "password": "ultra-secret-node-pwd", "uuid": "12345678-1234-5678-9abc-def012345678", "private_key": "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAdirtyPrivateKeyPayload0123456789ABCDEF\n-----END RSA PRIVATE KEY-----"}],
		"strategy_groups": [],
		"device_policies": [{"ip": "192.0.2.55", "mac": "AA:BB:CC:DD:EE:FF", "name": "客厅老王手机", "mode": "proxy"}],
		"rules": []
	}`), 0600)
	_ = os.WriteFile(filepath.Join(dataDir, "devices.json"), []byte(`[{"name":"客厅老王手机","ip":"192.0.2.55","mac":"AA:BB:CC:DD:EE:FF"}]`), 0600)
	_ = os.WriteFile(filepath.Join(dataDir, "webhook.json"), []byte(`{"enabled":true,"url":"https://hooks.internal.example/alert/secret-path","secret":"webhook-hmac-signing-key-42"}`), 0600)
	_ = os.WriteFile(filepath.Join(dataDir, "ros-config.json"), []byte(`{"host":"198.51.100.88","password":"ros-admin-pass-777"}`), 0600)
	_ = os.WriteFile(filepath.Join(dataDir, "ai-config.json"), []byte(`{"api_key":"sk-dirty-ai-api-key-999999"}`), 0600)

	raw, parsed, err := BuildPrivacyDiagnosticBundle(PrivacyBundleInput{
		DataDir:         dataDir,
		Version:         "v10.3.8-test",
		CoreVersions:    map[string]string{"mihomo": "v1.19.36", "sing_box": "v1.14.13"},
		AppVmRSSMB:      12.4,
		CoreVmRSSMB:     21.8,
		TotalRAMMB:      256,
		WebhookEnabled:  true,
		WebhookHasSec:   true,
		WebhookCooldown: 15,
		WebhookRecords:  2,
		RecentLogs: []PrivacyLogEntry{
			{
				Time:    "2027-01-01T00:00:00Z",
				Level:   "WARN",
				Source:  "SUB",
				Message: "fetch failed https://sub.example-dirty.test/api/v1/client/subscribe?token=abc987xyz654 from 192.0.2.55 AA:BB:CC:DD:EE:FF device=客厅老王手机 password=ultra-secret-node-pwd uuid=12345678-1234-5678-9abc-def012345678 key=-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAdirtyPrivateKeyPayload0123456789ABCDEF\n-----END RSA PRIVATE KEY-----",
			},
			{
				Time:    "2027-01-01T00:01:00Z",
				Level:   "WARN",
				Source:  "WEBHOOK",
				Message: "post https://hooks.internal.example/alert/secret-path failed secret=webhook-hmac-signing-key-42 host=198.51.100.88 api_key=sk-dirty-ai-api-key-999999",
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildPrivacyDiagnosticBundle failed: %v", err)
	}
	if len(raw) > MaxPrivacyBundleBytes {
		t.Fatalf("bundle exceeded 512 KiB: %d", len(raw))
	}
	if parsed.BundleType != PrivacyBundleType || parsed.Restorable {
		t.Fatalf("expected non-restorable privacy bundle metadata, got type=%q restorable=%v", parsed.BundleType, parsed.Restorable)
	}
	if !IsPrivacyDiagnosticBundle(raw) {
		t.Fatal("IsPrivacyDiagnosticBundle failed to detect bundle")
	}

	out := string(raw)
	for _, secret := range dirtySecrets {
		if strings.Contains(out, secret) {
			t.Fatalf("privacy bundle leaked raw secret %q\noutput:\n%s", secret, out)
		}
	}

	// Ensure oversized logs are truncated to stay <= 512 KiB
	hugeLogs := make([]PrivacyLogEntry, 0, 120)
	for i := 0; i < 120; i++ {
		hugeLogs = append(hugeLogs, PrivacyLogEntry{Level: "INFO", Source: "TEST", Message: strings.Repeat("x", 2000)})
	}
	rawHuge, _, err := BuildPrivacyDiagnosticBundle(PrivacyBundleInput{DataDir: dataDir, Version: "v10.3.8", RecentLogs: hugeLogs})
	if err != nil || len(rawHuge) > MaxPrivacyBundleBytes {
		t.Fatalf("huge log truncation failed: size=%d err=%v", len(rawHuge), err)
	}

	// Ensure portable JSON restore explicitly refuses privacy diagnostic bundles
	if _, err := ImportPortableBackup(t.TempDir(), raw, "", nil); err == nil || !strings.Contains(err.Error(), "诊断包") {
		t.Fatalf("expected ImportPortableBackup to reject privacy diagnostic bundle, got err=%v", err)
	}
	if _, err := ImportConfigTarGz(t.TempDir(), bytes.NewReader(raw), MaxBackupUploadBytes); err == nil || !strings.Contains(err.Error(), "诊断包") {
		t.Fatalf("expected ImportConfigTarGz to reject privacy diagnostic bundle, got err=%v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("invalid json output: %v", err)
	}
	if decoded["bundle_type"] != PrivacyBundleType || decoded["restorable"] != false {
		t.Fatalf("unexpected decoded top-level keys: %v %v", decoded["bundle_type"], decoded["restorable"])
	}
}
