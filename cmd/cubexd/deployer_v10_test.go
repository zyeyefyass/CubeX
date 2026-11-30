package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestV10_IntegratedDeployerRoutesAndSingleTruthRadar(t *testing.T) {
	srv := newTestServerWithDir(t)

	mux := http.NewServeMux()
	srv.registerDeployerRoutes(mux)
	mux.HandleFunc("/api/v1/health/radar", srv.handleHealthRadar)
	mux.HandleFunc("/api/v1/system/status", srv.handleSystemStatus)

	// 1. 验证集成态 /api/v1/deployer/bootstrap 返回全部 6 大注册驱动
	bootReq := httptest.NewRequest(http.MethodGet, "/api/v1/deployer/bootstrap", nil)
	bootRec := httptest.NewRecorder()
	mux.ServeHTTP(bootRec, bootReq)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/v1/deployer/bootstrap, got %d: %s", bootRec.Code, bootRec.Body.String())
	}
	var bootPayload struct {
		OK   bool `json:"ok"`
		Data struct {
			RegisteredDrivers []string `json:"registered_drivers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(bootRec.Body.Bytes(), &bootPayload); err != nil {
		t.Fatal(err)
	}
	if !bootPayload.OK || len(bootPayload.Data.RegisteredDrivers) != 6 {
		t.Fatalf("expected 6 registered deployer drivers, got %+v", bootPayload)
	}

	// 2. 验证 DoD #1 单一状态真源：核心离线/未初始化时，/api/v1/health/radar 绝不返回满血分或“稳定畅通”互斥状态
	radarReq := httptest.NewRequest(http.MethodGet, "/api/v1/health/radar", nil)
	radarRec := httptest.NewRecorder()
	mux.ServeHTTP(radarRec, radarReq)
	if radarRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from /api/v1/health/radar, got %d", radarRec.Code)
	}
	var radar map[string]any
	if err := json.Unmarshal(radarRec.Body.Bytes(), &radar); err != nil {
		t.Fatal(err)
	}
	score, _ := radar["overall_score"].(float64)
	watchdog, _ := radar["e2e_watchdog_status"].(string)
	if score >= 85 || watchdog == "稳定畅通" {
		t.Fatalf("DoD #1 violation: uninitialized/offline core reported score=%v watchdog=%q", score, watchdog)
	}
	if _, hasTruth := radar["state_truth"]; !hasTruth {
		t.Fatal("expected state_truth object in /api/v1/health/radar")
	}

	// 3. 验证 /api/v1/system/status 同步携带单一真源 state_truth
	stReq := httptest.NewRequest(http.MethodGet, "/api/v1/system/status", nil)
	stRec := httptest.NewRecorder()
	mux.ServeHTTP(stRec, stReq)
	var stMap map[string]any
	if err := json.Unmarshal(stRec.Body.Bytes(), &stMap); err != nil {
		t.Fatal(err)
	}
	stTruth, ok := stMap["state_truth"].(map[string]any)
	if !ok {
		t.Fatalf("expected state_truth in /api/v1/system/status, got %+v", stMap["state_truth"])
	}
	if lc, _ := stTruth["lifecycle_state"].(string); lc == "" {
		t.Fatalf("expected non-empty state_truth.lifecycle_state in /api/v1/system/status, got %+v", stTruth)
	}
	radarTruth, _ := radar["state_truth"].(map[string]any)
	if lc, _ := radarTruth["lifecycle_state"].(string); lc == "" {
		t.Fatalf("expected non-empty state_truth.lifecycle_state in /api/v1/health/radar, got %+v", radarTruth)
	}
}
