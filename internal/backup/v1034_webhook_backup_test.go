package backup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV1034_WebhookPortableBackupIsolation(t *testing.T) {
	srcDir := t.TempDir()
	origWebhook := `{"enabled":true,"url":"http://192.0.2.50:8080/hook","secret":"super-secret","cooldown_minutes":15,"events":{"sub_update_failed":true,"region_failover":true,"disk_cleanup":true,"core_crash_recovered":true}}`
	if err := os.WriteFile(filepath.Join(srcDir, "webhook.json"), []byte(origWebhook), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "config.ir.json"), []byte(`{"network":{"mixed_port":7890}}`), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Desensitized export must wipe webhook secret and import must NOT overwrite local webhook.json.
	shareBundle, err := ExportPortableBackup(srcDir, "v10.3.4", "", false)
	if err != nil {
		t.Fatalf("ExportPortableBackup share failed: %v", err)
	}
	if strings.Contains(string(shareBundle.Payload["webhook.json"]), "super-secret") {
		t.Fatalf("desensitized export leaked webhook secret: %s", string(shareBundle.Payload["webhook.json"]))
	}
	if strings.Contains(string(shareBundle.Payload["webhook.json"]), `"secret"`) {
		t.Fatalf("expected secret key stripped from desensitized webhook.json: %s", string(shareBundle.Payload["webhook.json"]))
	}

	dstDir := t.TempDir()
	localWebhook := `{"enabled":true,"url":"http://192.0.2.99:9000/local","secret":"local-keep","cooldown_minutes":10}`
	if err := os.WriteFile(filepath.Join(dstDir, "webhook.json"), []byte(localWebhook), 0600); err != nil {
		t.Fatal(err)
	}
	shareRaw, _ := json.Marshal(shareBundle)
	if _, err := ImportPortableBackup(dstDir, shareRaw, "", nil); err != nil {
		t.Fatalf("ImportPortableBackup share failed: %v", err)
	}
	afterShare, _ := os.ReadFile(filepath.Join(dstDir, "webhook.json"))
	if string(afterShare) != localWebhook {
		t.Fatalf("desensitized import clobbered local webhook.json: got=%s want=%s", string(afterShare), localWebhook)
	}

	// 2. Encrypted export/import must losslessly preserve webhook.json including secret.
	encBundle, err := ExportPortableBackup(srcDir, "v10.3.4", "passphrase123", false)
	if err != nil {
		t.Fatalf("ExportPortableBackup enc failed: %v", err)
	}
	encRaw, _ := json.Marshal(encBundle)
	encDst := t.TempDir()
	if _, err := ImportPortableBackup(encDst, encRaw, "passphrase123", nil); err != nil {
		t.Fatalf("ImportPortableBackup enc failed: %v", err)
	}
	afterEnc, err := os.ReadFile(filepath.Join(encDst, "webhook.json"))
	if err != nil || !strings.Contains(string(afterEnc), "super-secret") {
		t.Fatalf("encrypted import did not restore webhook secret: err=%v body=%s", err, string(afterEnc))
	}
}
