package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/backup"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestPrivacyDiagnosticBundleEndpointAndRestoreRejection(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dataDir, "config.ir.json"), []byte(`{
		"meta":{"active_engine":"mihomo","proxy_mode":"rule"},
		"network":{"clash_secret":"super-secret-clash-123"},
		"subscriptions":[{"id":"s1","name":"机场A","url":"https://sub.secret-host.test/feed?k=999"}],
		"proxies":[{"name":"P1","server":"203.0.113.9","password":"node-password-xyz"}],
		"device_policies":[{"ip":"192.0.2.44","mac":"11:22:33:44:55:66","name":"张三手机","mode":"proxy"}]
	}`), 0600)
	_ = os.WriteFile(filepath.Join(dataDir, "webhook.json"), []byte(`{"enabled":true,"url":"https://hook.secret.test/x","secret":"hook-sec-888"}`), 0600)

	srv := &Server{
		workDir:   dir,
		engMgr:    engine.NewManager(dir, schema.NewDefaultIR()),
		logBuffer: NewRingLogBuffer(50),
	}
	defer srv.engMgr.Stop()
	srv.logBuffer.Add("WARN", "TEST", "failed https://sub.secret-host.test/feed?k=999 192.0.2.44 11:22:33:44:55:66 张三手机 node-password-xyz hook-sec-888")

	mux := http.NewServeMux()
	srv.registerV994Routes(mux)
	mux.HandleFunc("/api/v1/backup/import", srv.handleBackupImport)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/privacy-bundle", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.Bytes()
	if len(raw) > backup.MaxPrivacyBundleBytes {
		t.Fatalf("bundle too large: %d", len(raw))
	}
	body := string(raw)
	for _, secret := range []string{"super-secret-clash-123", "sub.secret-host.test", "203.0.113.9", "node-password-xyz", "192.0.2.44", "11:22:33:44:55:66", "张三手机", "hook.secret.test", "hook-sec-888"} {
		if strings.Contains(body, secret) {
			t.Fatalf("privacy bundle endpoint leaked %q", secret)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if parsed["bundle_type"] != backup.PrivacyBundleType || parsed["restorable"] != false {
		t.Fatalf("bad metadata: %v %v", parsed["bundle_type"], parsed["restorable"])
	}

	// Reject in /api/v1/system/backup/v2/import
	recV2 := httptest.NewRecorder()
	mux.ServeHTTP(recV2, httptest.NewRequest(http.MethodPost, "/api/v1/system/backup/v2/import", bytes.NewReader(raw)))
	if recV2.Code != http.StatusBadRequest || !strings.Contains(recV2.Body.String(), "诊断包") {
		t.Fatalf("expected v2 import rejection, got %d: %s", recV2.Code, recV2.Body.String())
	}

	// Reject in legacy /api/v1/backup/import
	recLeg := httptest.NewRecorder()
	mux.ServeHTTP(recLeg, httptest.NewRequest(http.MethodPost, "/api/v1/backup/import", bytes.NewReader(raw)))
	if recLeg.Code != http.StatusBadRequest || !strings.Contains(recLeg.Body.String(), "诊断包") {
		t.Fatalf("expected legacy import rejection, got %d: %s", recLeg.Code, recLeg.Body.String())
	}
}

func TestSubSyncRollbackRestoresPreviousNodesOnSwitchFailure(t *testing.T) {
	dir := t.TempDir()
	oldIR := schema.NewDefaultIR()
	oldIR.Meta.ActiveEngine = schema.EngineMihomo
	oldIR.Subscriptions = []schema.Subscription{{ID: "s1", Name: "Sub1", Enabled: true, URL: ""}}
	oldIR.Proxies = []schema.ProxyNode{{Name: "[Sub1] OldNode", SubID: "s1", Type: "ss", Server: "198.51.100.1", Port: 443}}
	engMgr := engine.NewManager(dir, oldIR)
	defer engMgr.Stop()

	// Start a mock subscription HTTP server returning a valid SS node
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ss://YWVzLTEyOC1nY206cGFzc3dvcmQ=@203.0.113.5:8388#NewNode\n"))
	}))
	defer ts.Close()

	oldIR.Subscriptions[0].URL = ts.URL
	engMgr.UpdateIR(oldIR)
	// Stop engMgr so SwitchEngine is guaranteed to fail cleanly
	engMgr.Stop()

	srv := &Server{
		workDir:   dir,
		engMgr:    engMgr,
		logBuffer: NewRingLogBuffer(50),
	}
	subsUpdated, totalNodes, _, err := srv.updateAllSubscriptionsWithOptions(false)
	if err == nil {
		t.Fatalf("expected error when SwitchEngine fails, got subsUpdated=%d totalNodes=%d", subsUpdated, totalNodes)
	}
	afterIR := engMgr.GetIR()
	if len(afterIR.Proxies) != 1 || afterIR.Proxies[0].Name != "[Sub1] OldNode" {
		t.Fatalf("expected atomic rollback to OldNode, got proxies=%+v", afterIR.Proxies)
	}
}
