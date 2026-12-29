package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/webhook"
)

func TestV1034_WebhookHTTPRoutes(t *testing.T) {
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer recv.Close()

	srv := &Server{
		workDir: t.TempDir(),
		logBuffer: NewRingLogBuffer(32),
	}
	defer func() {
		if srv.webhookMgr != nil {
			srv.webhookMgr.Stop()
		}
	}()

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 1. GET initial config
	recGet := httptest.NewRecorder()
	mux.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/v1/system/webhook", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/system/webhook status=%d body=%s", recGet.Code, recGet.Body.String())
	}

	// 2. POST blocked metadata IP must fail with 400
	badBody := `{"enabled":true,"url":"http://169.254.169.254/latest/meta-data/","cooldown_minutes":15,"events":{"sub_update_failed":true,"region_failover":true,"disk_cleanup":true,"core_crash_recovered":true}}`
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/api/v1/system/webhook", strings.NewReader(badBody)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for metadata IP, got %d body=%s", recBad.Code, recBad.Body.String())
	}

	// 3. POST valid config with secret returns masked secret
	goodPayload, _ := json.Marshal(webhook.SaveRequest{
		Enabled:         true,
		URL:             recv.URL,
		Secret:          "route-secret-123",
		CooldownMinutes: 10,
		Events:          webhook.DefaultEventFlags(),
	})
	recSave := httptest.NewRecorder()
	mux.ServeHTTP(recSave, httptest.NewRequest(http.MethodPost, "/api/v1/system/webhook", bytes.NewReader(goodPayload)))
	if recSave.Code != http.StatusOK {
		t.Fatalf("POST save failed status=%d body=%s", recSave.Code, recSave.Body.String())
	}
	if strings.Contains(recSave.Body.String(), "route-secret-123") || !strings.Contains(recSave.Body.String(), webhook.MaskedSecret) {
		t.Fatalf("expected masked secret in response, got %s", recSave.Body.String())
	}

	// 4. POST test delivers successfully
	recTest := httptest.NewRecorder()
	mux.ServeHTTP(recTest, httptest.NewRequest(http.MethodPost, "/api/v1/system/webhook/test", nil))
	if recTest.Code != http.StatusOK {
		t.Fatalf("POST test failed status=%d body=%s", recTest.Code, recTest.Body.String())
	}
	if !strings.Contains(recTest.Body.String(), `"success":true`) {
		t.Fatalf("expected success=true in test response, got %s", recTest.Body.String())
	}
}
