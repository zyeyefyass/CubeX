package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1032_TimedDirectPassthroughAndManualCancelRace(t *testing.T) {
	srv := newTestServerWithDir(t)
	ir := srv.engMgr.GetIR()
	ir.Meta.ProxyMode = schema.ModeRule
	srv.engMgr.UpdateIR(ir)

	// 1. Switch to timed direct mode (15 min)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/engine/mode", bytes.NewBufferString(`{"mode":"direct","duration_minutes":15}`))
	rec := httptest.NewRecorder()
	srv.handleEngineMode(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleEngineMode direct 15m status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	until, _ := resp["direct_until_unix"].(float64)
	if until <= float64(time.Now().Unix()) {
		t.Fatalf("expected positive future direct_until_unix, got %v", resp["direct_until_unix"])
	}

	// Capture old timer epoch & target, then manually switch back to rule -> must cancel timer & clear DirectUntilUnix
	srv.directTimerMu.Lock()
	staleEpoch := srv.directTimerEpoch
	srv.directTimerMu.Unlock()

	reqRule := httptest.NewRequest(http.MethodPost, "/api/v1/engine/mode", bytes.NewBufferString(`{"mode":"rule"}`))
	recRule := httptest.NewRecorder()
	srv.handleEngineMode(recRule, reqRule)
	if recRule.Code != http.StatusOK {
		t.Fatalf("handleEngineMode rule status=%d body=%s", recRule.Code, recRule.Body.String())
	}
	if gotUntil := srv.engMgr.GetIR().Meta.DirectUntilUnix; gotUntil != 0 {
		t.Fatalf("expected DirectUntilUnix=0 after manual restore, got %d", gotUntil)
	}

	// 2. Race guard: firing stale timer epoch must NOT touch current mode
	srv.executeTimedDirectAutoRestore(staleEpoch, int64(until))
	if srv.engMgr.GetIR().Meta.ProxyMode != schema.ModeRule {
		t.Fatalf("stale timer callback mutated current mode to %s", srv.engMgr.GetIR().Meta.ProxyMode)
	}

	// 3. No-RTC / expired resume test: set expired DirectUntilUnix while paused -> auto-restores with Chinese log
	curIR := srv.engMgr.GetIR()
	curIR.Meta.ProxyMode = schema.ModeDirect
	curIR.Meta.ProxyPaused = true
	curIR.Meta.PrePauseMode = schema.ModeGlobal
	curIR.Meta.DirectUntilUnix = time.Now().Unix() - 30
	srv.engMgr.UpdateIR(curIR)

	srv.reconcileDirectPassthroughState()

	restoredIR := srv.engMgr.GetIR()
	if restoredIR.Meta.ProxyMode != schema.ModeGlobal || restoredIR.Meta.ProxyPaused || restoredIR.Meta.DirectUntilUnix != 0 {
		t.Fatalf("expected auto-restore to global mode, got meta=%+v", restoredIR.Meta)
	}
	foundLog := false
	for _, e := range srv.logBuffer.GetLogs(20) {
		if strings.Contains(e.Message, "定时临时直通已到期") {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatalf("expected Chinese auto-restore system log entry")
	}
}

func TestV1032_DeviceSceneTagsAndInvalidLastIPGuard(t *testing.T) {
	srv := newTestServerWithDir(t)
	srv.hostMgr = host.NewManager(srv.workDir)
	srv.rosMgr = ros.NewManager(srv.workDir)
	defer srv.rosMgr.Close()
	srv.devMgr = device.NewManager(srv.workDir, srv.rosMgr, "http://127.0.0.1:9090")

	// Inject bad MAC-keyed policy with empty/invalid LastIP directly into store
	if err := srv.devMgr.SetPolicyWithScene("", "AA:BB:CC:DD:EE:FF", "bypass", "", "office", true); err != nil {
		t.Fatal(err)
	}
	srv.syncDevicePoliciesToIR(srv.engMgr.GetIR())
	for _, dp := range srv.engMgr.GetIR().DevicePolicies {
		if dp.IP == "" || dp.IP == "-" {
			t.Fatalf("invalid/empty DevicePolicy leaked into IR: %+v", dp)
		}
	}

	// Switch real devices via handleDeviceToggle across all 4 scene presets
	for _, tc := range []struct {
		ip         string
		body       string
		wantMode   string
		wantScene  string
		wantBypass bool
	}{
		{"192.168.50.10", `{"ip":"192.168.50.10","mac":"11:22:33:44:55:01","scene_tag":"gaming"}`, "proxy", "gaming", false},
		{"192.168.50.20", `{"ip":"192.168.50.20","mac":"11:22:33:44:55:02","scene_tag":"nas"}`, "bypass", "nas", false},
		{"192.168.50.21", `{"ip":"192.168.50.21","mac":"11:22:33:44:55:03","scene_tag":"nas_media"}`, "media", "nas_media", false},
		{"192.168.50.30", `{"ip":"192.168.50.30","mac":"11:22:33:44:55:04","scene_tag":"office"}`, "bypass", "office", true},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/host/router/clients/toggle", strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		srv.handleDeviceToggle(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("toggle %s HTTP %d: %s", tc.body, rec.Code, rec.Body.String())
		}
		pols := srv.devMgr.GetPolicies()
		gotPol, ok := pols[tc.ip]
		if !ok {
			t.Fatalf("policy not persisted for %s", tc.ip)
		}
		if gotPol.Mode != tc.wantMode || gotPol.SceneTag != tc.wantScene || gotPol.BypassAdblock != tc.wantBypass {
			t.Fatalf("toggle %s persisted=%+v want mode=%s scene=%s bypass=%v", tc.body, gotPol, tc.wantMode, tc.wantScene, tc.wantBypass)
		}
	}

	ir := srv.engMgr.GetIR()
	if ir.FamilyScenes == nil || !ir.FamilyScenes.GamingLowLatency {
		t.Fatalf("expected gaming scene tag to enable FamilyScenes.GamingLowLatency")
	}
	foundGamingIP := false
	for _, gip := range ir.FamilyScenes.GamingDeviceIPs {
		if gip == "192.168.50.10" {
			foundGamingIP = true
		}
	}
	if !foundGamingIP {
		t.Fatalf("expected 192.168.50.10 synced into FamilyScenes.GamingDeviceIPs, got %v", ir.FamilyScenes.GamingDeviceIPs)
	}
}

func TestV1032_FakeIPConfigECSNoAAAAValidationAndTrace(t *testing.T) {
	srv := newTestServerWithDir(t)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 1. Reject private CIDR on ECS
	badECS := httptest.NewRequest(http.MethodPost, "/api/v1/config/fakeip-filter", strings.NewReader(`{"ecs_enabled":true,"ecs_subnet":"192.168.1.0/24"}`))
	badRec := httptest.NewRecorder()
	mux.ServeHTTP(badRec, badECS)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting private ECS CIDR, got %d (%s)", badRec.Code, badRec.Body.String())
	}

	// 2. Reject invalid injection in NoAAAA domain
	badNoAAAA := httptest.NewRequest(http.MethodPost, "/api/v1/config/fakeip-filter", strings.NewReader(`{"no_aaaa_domains":["bad.example.com#ecs=1.1.1.1"]}`))
	badNoAAAARec := httptest.NewRecorder()
	mux.ServeHTTP(badNoAAAARec, badNoAAAA)
	if badNoAAAARec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting dirty NoAAAA domain, got %d (%s)", badNoAAAARec.Code, badNoAAAARec.Body.String())
	}

	// 3. Accept valid public IPv4 ECS (normalized to /24) + NoAAAA domains
	okReq := httptest.NewRequest(http.MethodPost, "/api/v1/config/fakeip-filter", strings.NewReader(`{"ecs_enabled":true,"ecs_subnet":"198.51.100.77","no_aaaa_domains":["dualstack.example.org"]}`))
	okRec := httptest.NewRecorder()
	mux.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("expected 200 saving valid ECS/NoAAAA, got %d (%s)", okRec.Code, okRec.Body.String())
	}
	var saveResp struct {
		ECSEnabled    bool     `json:"ecs_enabled"`
		ECSSubnet     string   `json:"ecs_subnet"`
		NoAAAADomains []string `json:"no_aaaa_domains"`
	}
	if err := json.Unmarshal(okRec.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if !saveResp.ECSEnabled || saveResp.ECSSubnet != "198.51.100.0/24" || len(saveResp.NoAAAADomains) != 1 || saveResp.NoAAAADomains[0] != "dualstack.example.org" {
		t.Fatalf("unexpected saved DNS policy response: %+v", saveResp)
	}

	// 4. Trace must highlight no_aaaa_active=true
	traceReq := httptest.NewRequest(http.MethodPost, "/api/v1/rules/trace", strings.NewReader(`{"target":"sub.dualstack.example.org"}`))
	traceRec := httptest.NewRecorder()
	mux.ServeHTTP(traceRec, traceReq)
	if traceRec.Code != http.StatusOK {
		t.Fatalf("trace status=%d body=%s", traceRec.Code, traceRec.Body.String())
	}
	if !strings.Contains(traceRec.Body.String(), `"no_aaaa_active":true`) {
		t.Fatalf("expected trace response to surface no_aaaa_active=true, got %s", traceRec.Body.String())
	}
}
