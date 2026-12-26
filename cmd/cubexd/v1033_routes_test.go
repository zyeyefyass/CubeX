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
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1033_NodeUpdateChainAndBackupV2Routes(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "etc", "rules"), 0755)
	_ = os.MkdirAll(filepath.Join(dir, "data"), 0755)
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0755)
	t.Setenv("CUBEX_STORE_DIR", dir)

	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub1", Name: "机场测试", URL: "https://sub.example.com/1?token=KEEP_ME", Enabled: true},
	}
	ir.Proxies = []schema.ProxyNode{
		{SubID: "sub1", Name: "[机场测试] 🇭🇰 香港-01", Type: "trojan", Server: "hk.example.com", Port: 443, Password: "p1"},
		{SubID: "custom", Name: "[自建] PureHome", Type: "trojan", Server: "home.example.com", Port: 443, Password: "p2"},
		{SubID: "custom", Name: "[自建] RelayNode", Type: "socks5", Server: "relay.example.com", Port: 1080},
	}
	schema.SyncAllStrategyGroups(ir)

	engMgr := engine.NewManager(dir, ir)
	rosMgr := ros.NewManager(dir)
	defer rosMgr.Close()
	s := &Server{
		workDir: dir,
		engMgr:  engMgr,
		rosMgr:  rosMgr,
	}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)

	// 1. Valid chain update via group target
	recOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/update",
		strings.NewReader(`{"sub_id":"custom","name":"[自建] PureHome","dialer_proxy":"🇭🇰 香港自动"}`))
	mux.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("node/update status=%d body=%s", recOK.Code, recOK.Body.String())
	}

	// 2. Reject reserved DIRECT target
	recDirect := httptest.NewRecorder()
	reqDirect := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/update",
		strings.NewReader(`{"sub_id":"custom","name":"[自建] PureHome","dialer_proxy":"DIRECT"}`))
	mux.ServeHTTP(recDirect, reqDirect)
	if recDirect.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when setting DIRECT as dialer_proxy, got %d (%s)", recDirect.Code, recDirect.Body.String())
	}

	// 3. Reject A->B->A cycle
	recB1 := httptest.NewRecorder()
	mux.ServeHTTP(recB1, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/update",
		strings.NewReader(`{"sub_id":"custom","name":"[自建] PureHome","dialer_proxy":"[自建] RelayNode"}`)))
	if recB1.Code != http.StatusOK {
		t.Fatalf("failed to set PureHome->RelayNode: %s", recB1.Body.String())
	}
	recCycle := httptest.NewRecorder()
	mux.ServeHTTP(recCycle, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/update",
		strings.NewReader(`{"sub_id":"custom","name":"[自建] RelayNode","dialer_proxy":"[自建] PureHome"}`)))
	if recCycle.Code != http.StatusBadRequest || !strings.Contains(recCycle.Body.String(), "环路") {
		t.Fatalf("expected 400 cycle error, got %d (%s)", recCycle.Code, recCycle.Body.String())
	}

	// 4. Backup v2 export + wrong-pass fail + lossless import round-trip
	recExp := httptest.NewRecorder()
	mux.ServeHTTP(recExp, httptest.NewRequest(http.MethodPost, "/api/v1/system/backup/v2/export",
		strings.NewReader(`{"passphrase":"migration-key-123","include_host_creds":false}`)))
	if recExp.Code != http.StatusOK {
		t.Fatalf("backup/v2/export failed status=%d body=%s", recExp.Code, recExp.Body.String())
	}
	exportedJSON := recExp.Body.Bytes()
	var bCheck backup.CubexPortableBackup
	if err := json.Unmarshal(exportedJSON, &bCheck); err != nil || !bCheck.Encrypted {
		t.Fatalf("expected encrypted cubex-backup-v1 payload, err=%v", err)
	}

	// Wrong passphrase fails with 400
	impWrongBody, _ := json.Marshal(map[string]any{"backup": json.RawMessage(exportedJSON), "passphrase": "wrong-password"})
	recImpWrong := httptest.NewRecorder()
	mux.ServeHTTP(recImpWrong, httptest.NewRequest(http.MethodPost, "/api/v1/system/backup/v2/import", bytes.NewReader(impWrongBody)))
	if recImpWrong.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong passphrase, got %d", recImpWrong.Code)
	}

	// Valid import succeeds
	impBody, _ := json.Marshal(map[string]any{"backup": json.RawMessage(exportedJSON), "passphrase": "migration-key-123"})
	recImp := httptest.NewRecorder()
	mux.ServeHTTP(recImp, httptest.NewRequest(http.MethodPost, "/api/v1/system/backup/v2/import", bytes.NewReader(impBody)))
	if recImp.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid v2 import, got %d body=%s", recImp.Code, recImp.Body.String())
	}
}
