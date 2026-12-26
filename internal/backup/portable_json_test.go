package backup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestPortableBackup_EncryptedRoundTripAADAndAntiDoS(t *testing.T) {
	srcDataDir := t.TempDir()
	ir := schema.NewDefaultIR()
	ir.Network.ClashSecret = "super-secret-clash-token"
	ir.DNS.NoAAAADomains = []string{"dualstack-broken.example.com"}
	ir.DNS.ECSEnabled = true
	ir.DNS.ECSSubnet = "203.0.113.0/24"
	ir.Subscriptions = []schema.Subscription{
		{ID: "s1", Name: "AirportA", URL: "https://provider.example.com/sub?token=REAL_SECRET_999", Enabled: true},
	}
	ir.Proxies = []schema.ProxyNode{
		{SubID: "custom", Name: "[自建] PureExit", Type: "trojan", Server: "exit.example.com", Port: 443, Password: "my-real-node-password", DialerProxy: "🇭🇰 香港自动"},
	}
	irBytes, _ := json.MarshalIndent(ir, "", "  ")
	_ = os.WriteFile(filepath.Join(srcDataDir, "config.ir.json"), irBytes, 0600)
	_ = os.WriteFile(filepath.Join(srcDataDir, "host-config.json"), []byte(`{"host":"192.168.50.1","password":"router-secret-password"}`), 0600)

	// Reject short passphrase
	if _, err := ExportPortableBackup(srcDataDir, "v10.3.3", "12345", false); err == nil {
		t.Fatalf("expected < 6 chars passphrase to fail")
	}

	// Default encrypted export without host creds
	bundleNoHost, err := ExportPortableBackup(srcDataDir, "v10.3.3", "cubex-pass-2026", false)
	if err != nil {
		t.Fatalf("ExportPortableBackup failed: %v", err)
	}
	if !bundleNoHost.Encrypted || bundleNoHost.Desensitized || bundleNoHost.IncludeHostCreds {
		t.Fatalf("unexpected bundle flags: %+v", bundleNoHost)
	}
	// Nonce uniqueness check
	bundleNoHost2, _ := ExportPortableBackup(srcDataDir, "v10.3.3", "cubex-pass-2026", false)
	if bundleNoHost.Nonce == bundleNoHost2.Nonce {
		t.Fatalf("GCM nonces must be randomly generated per export")
	}

	// Export with host creds included
	bundleWithHost, err := ExportPortableBackup(srcDataDir, "v10.3.3", "cubex-pass-2026", true)
	if err != nil {
		t.Fatalf("ExportPortableBackup(withHost) failed: %v", err)
	}
	bundleWithHost.Arch = "arm64"
	if runtime.GOARCH == "arm64" {
		bundleWithHost.Arch = "amd64"
	}
	rawEnc, _ := json.Marshal(bundleWithHost)

	dstDataDir := t.TempDir()
	// Wrong passphrase fails
	if _, err := ImportPortableBackup(dstDataDir, rawEnc, "wrong-pass", nil); err == nil {
		t.Fatalf("expected wrong passphrase to fail AEAD decryption")
	}
	// Header tampering (flip include_host_creds -> AAD mismatch) fails
	tampered := *bundleWithHost
	tampered.IncludeHostCreds = false
	rawTampered, _ := json.Marshal(tampered)
	if _, err := ImportPortableBackup(dstDataDir, rawTampered, "cubex-pass-2026", nil); err == nil {
		t.Fatalf("expected AAD mismatch when header include_host_creds is tampered")
	}
	// Out-of-bounds KDF iterations fails anti-DoS check
	dosBundle := *bundleWithHost
	kdfCopy := *bundleWithHost.KDF
	kdfCopy.Iterations = MaxPBKDF2Iterations + 1
	dosBundle.KDF = &kdfCopy
	rawDos, _ := json.Marshal(dosBundle)
	if _, err := ImportPortableBackup(dstDataDir, rawDos, "cubex-pass-2026", nil); err == nil {
		t.Fatalf("expected excessive KDF iterations to be rejected")
	}

	// Valid encrypted restore
	res, err := ImportPortableBackup(dstDataDir, rawEnc, "cubex-pass-2026", func(restoredIR *schema.ConfigIR) error {
		if restoredIR == nil || len(restoredIR.Subscriptions) != 1 {
			return fmt.Errorf("missing restored subscriptions")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("ImportPortableBackup valid failed: %v", err)
	}
	if !res.ArchNormalized {
		t.Fatalf("expected ArchNormalized=true for cross-arch restore")
	}
	restoredIRBytes, _ := os.ReadFile(filepath.Join(dstDataDir, "config.ir.json"))
	restoredStr := string(restoredIRBytes)
	if !strings.Contains(restoredStr, "REAL_SECRET_999") || !strings.Contains(restoredStr, "my-real-node-password") || !strings.Contains(restoredStr, `"dialer_proxy": "🇭🇰 香港自动"`) {
		t.Fatalf("encrypted restore lost credentials or dialer_proxy:\n%s", restoredStr)
	}
	restoredHostBytes, _ := os.ReadFile(filepath.Join(dstDataDir, "host-config.json"))
	if !strings.Contains(string(restoredHostBytes), "router-secret-password") {
		t.Fatalf("expected host password restored when include_host_creds=true")
	}
}

func TestPortableBackup_DesensitizedShareNeverClobbersLocalSecretsAndRollback(t *testing.T) {
	srcDir := t.TempDir()
	srcIR := schema.NewDefaultIR()
	srcIR.Network.ClashSecret = "source-secret"
	srcIR.Subscriptions = []schema.Subscription{{ID: "s1", Name: "AirportA", URL: "https://provider.example.com/sub?token=SRC_TOKEN_111", Enabled: true}}
	srcIR.Proxies = []schema.ProxyNode{{SubID: "custom", Name: "[自建] N1", Type: "trojan", Server: "n1.example.com", Port: 443, Password: "src-password"}}
	srcRaw, _ := json.Marshal(srcIR)
	_ = os.WriteFile(filepath.Join(srcDir, "config.ir.json"), srcRaw, 0600)
	_ = os.WriteFile(filepath.Join(srcDir, "host-config.json"), []byte(`{"host":"192.168.1.1","password":"src-host-password"}`), 0600)

	// Export passwordless desensitized bundle (must mask secrets & exclude host creds)
	shareBundle, err := ExportPortableBackup(srcDir, "v10.3.3", "", true)
	if err != nil {
		t.Fatalf("ExportPortableBackup share failed: %v", err)
	}
	if shareBundle.Encrypted || !shareBundle.Desensitized || shareBundle.IncludeHostCreds {
		t.Fatalf("passwordless export must force encrypted=false, desensitized=true, include_host_creds=false: %+v", shareBundle)
	}
	shareRaw, _ := json.Marshal(shareBundle)
	if strings.Contains(string(shareRaw), "SRC_TOKEN_111") || strings.Contains(string(shareRaw), "src-password") || strings.Contains(string(shareRaw), "src-host-password") {
		t.Fatalf("desensitized share bundle leaked plaintext secrets")
	}

	// Prepare destination device with existing real secrets
	dstDir := t.TempDir()
	dstIR := schema.NewDefaultIR()
	dstIR.Network.ClashSecret = "local-real-clash-secret"
	dstIR.Subscriptions = []schema.Subscription{{ID: "s1", Name: "AirportA", URL: "https://local.example.com/sub?token=LOCAL_REAL_SECRET", Enabled: true}}
	dstIR.Proxies = []schema.ProxyNode{{SubID: "custom", Name: "[自建] N1", Type: "trojan", Server: "n1.example.com", Port: 443, Password: "local-real-node-password"}}
	dstOrigIRRaw, _ := json.MarshalIndent(dstIR, "", "  ")
	_ = os.WriteFile(filepath.Join(dstDir, "config.ir.json"), dstOrigIRRaw, 0600)
	origHostRaw := []byte(`{"host":"192.168.2.1","password":"local-real-host-password"}`)
	_ = os.WriteFile(filepath.Join(dstDir, "host-config.json"), origHostRaw, 0600)

	// 1. Validation failure triggers atomic rollback leaving dstDir byte-for-byte intact
	if _, err := ImportPortableBackup(dstDir, shareRaw, "", func(restoredIR *schema.ConfigIR) error {
		return fmt.Errorf("simulated dry-run error")
	}); err == nil {
		t.Fatalf("expected dry-run failure error")
	}
	if afterFail, _ := os.ReadFile(filepath.Join(dstDir, "config.ir.json")); !bytes.Equal(afterFail, dstOrigIRRaw) {
		t.Fatalf("failed import did not atomically roll back config.ir.json")
	}

	// 2. Valid desensitized import must preserve local real URLs and passwords instead of clobbering with ******
	if _, err := ImportPortableBackup(dstDir, shareRaw, "", nil); err != nil {
		t.Fatalf("ImportPortableBackup share failed: %v", err)
	}
	mergedIRBytes, _ := os.ReadFile(filepath.Join(dstDir, "config.ir.json"))
	mergedStr := string(mergedIRBytes)
	if !strings.Contains(mergedStr, "LOCAL_REAL_SECRET") || !strings.Contains(mergedStr, "local-real-node-password") || !strings.Contains(mergedStr, "local-real-clash-secret") {
		t.Fatalf("desensitized import clobbered local real secrets with asterisks:\n%s", mergedStr)
	}
	if strings.Contains(mergedStr, "******") || strings.Contains(mergedStr, "****************") {
		t.Fatalf("desensitized import left mask placeholders over local secrets:\n%s", mergedStr)
	}
	afterHostRaw, _ := os.ReadFile(filepath.Join(dstDir, "host-config.json"))
	if !bytes.Equal(afterHostRaw, origHostRaw) {
		t.Fatalf("host-config.json was unexpectedly modified by desensitized share import")
	}
}
