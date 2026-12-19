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

	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1029_ModeGlobalTarget_GroupRuleToggle_StorageAndPreview(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	_ = os.MkdirAll(filepath.Join(dataDir, "backups"), 0755)
	_ = os.WriteFile(filepath.Join(dataDir, "singbox_cache.db-wal"), []byte("wal"), 0600)
	staleBin := filepath.Join(tmp, "mihomo.old")
	_ = os.WriteFile(staleBin, make([]byte, 2048), 0644)

	ir := schema.NewDefaultIR()
	ir.Proxies = append(ir.Proxies, schema.ProxyNode{
		Name: "HK-Edge-01", Type: "vless", Server: "1.2.3.4", Port: 443, UUID: "11111111-1111-1111-1111-111111111111",
	})
	schema.SyncAllStrategyGroups(ir)

	abMgr := adblock.NewManager("http://127.0.0.1:9090")
	abMgr.InitStorage(tmp)

	engMgr := engine.NewManager(tmp, ir)
	defer engMgr.Stop()

	srv := &Server{
		workDir:    tmp,
		engMgr:     engMgr,
		adblockMgr: abMgr,
		hostMgr:    host.NewManager(tmp),
		rosMgr:     ros.NewManager(tmp),
		logBuffer:  NewRingLogBuffer(64),
	}

	// 1. POST /api/v1/engine/mode with global_target
	bodyMode := bytes.NewBufferString(`{"mode":"global","global_target":"HK-Edge-01"}`)
	recMode := httptest.NewRecorder()
	srv.handleEngineMode(recMode, httptest.NewRequest(http.MethodPost, "/api/v1/engine/mode", bodyMode))
	if recMode.Code != http.StatusOK || !strings.Contains(recMode.Body.String(), `"ok":true`) {
		t.Fatalf("handleEngineMode status=%d body=%s", recMode.Code, recMode.Body.String())
	}
	if srv.engMgr.GetIR().Meta.ProxyMode != schema.ModeGlobal || srv.engMgr.GetIR().Meta.GlobalTarget != "HK-Edge-01" {
		t.Fatalf("unexpected IR meta after handleEngineMode: %+v", srv.engMgr.GetIR().Meta)
	}

	// 2. POST /api/v1/groups/rule-toggle on YouTube (business group) & 🛑 广告拦截 (adblock sync)
	bodyYT := bytes.NewBufferString(`{"group_name":"YouTube","disabled":true}`)
	recYT := httptest.NewRecorder()
	srv.handleGroupRuleToggle(recYT, httptest.NewRequest(http.MethodPost, "/api/v1/groups/rule-toggle", bodyYT))
	var ytResp map[string]any
	if err := json.Unmarshal(recYT.Body.Bytes(), &ytResp); err != nil || ytResp["ok"] != true {
		t.Fatalf("handleGroupRuleToggle(YouTube) failed: %s", recYT.Body.String())
	}
	if !srv.engMgr.GetIR().IsGroupRuleRoutingDisabled("YouTube") {
		t.Fatalf("expected YouTube RuleDisabled=true after toggle")
	}

	bodyRule := bytes.NewBufferString(`{"group_name":"🛑 广告拦截","disabled":true}`)
	recRule := httptest.NewRecorder()
	srv.handleGroupRuleToggle(recRule, httptest.NewRequest(http.MethodPost, "/api/v1/groups/rule-toggle", bodyRule))
	var ruleResp map[string]any
	if err := json.Unmarshal(recRule.Body.Bytes(), &ruleResp); err != nil || ruleResp["ok"] != true {
		t.Fatalf("handleGroupRuleToggle failed: %s", recRule.Body.String())
	}
	if srv.engMgr.GetIR().AdBlockEnabled {
		t.Fatalf("expected AdBlockEnabled=false when 🛑 广告拦截 rule_disabled=true")
	}

	// 3. GET /api/v1/system/storage & POST /api/v1/system/storage/clean (must preserve WAL & config.ir.json)
	recStor := httptest.NewRecorder()
	srv.handleSystemStorage(recStor, httptest.NewRequest(http.MethodGet, "/api/v1/system/storage", nil))
	if !strings.Contains(recStor.Body.String(), `"stale_core_bytes":2048`) {
		t.Fatalf("unexpected storage inspect response: %s", recStor.Body.String())
	}
	recClean := httptest.NewRecorder()
	srv.handleSystemStorageClean(recClean, httptest.NewRequest(http.MethodPost, "/api/v1/system/storage/clean", nil))
	if _, err := os.Stat(staleBin); !os.IsNotExist(err) {
		t.Fatalf("expected mihomo.old removed by safe clean")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "singbox_cache.db-wal")); err != nil {
		t.Fatalf("CRITICAL: storage clean MUST NEVER remove WAL files: %v", err)
	}

	// 4. GET /api/v1/host/preview includes route_telegram_cidrs by default
	recPrev := httptest.NewRecorder()
	srv.handleHostPreview(recPrev, httptest.NewRequest(http.MethodGet, "/api/v1/host/preview?platform=openwrt", nil))
	if !strings.Contains(recPrev.Body.String(), `"route_telegram_cidrs":true`) || !strings.Contains(recPrev.Body.String(), "Telegram 官方裸 IP 段") {
		t.Fatalf("expected host preview to include Telegram CIDR item by default, got %s", recPrev.Body.String())
	}
}
