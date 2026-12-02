package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
	"gopkg.in/yaml.v3"
)

func TestV1015_DeviceQuickRegionLockAndDualCoreDirectNormalization(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-Edge", Type: "trojan", Server: "hk.example.com", Port: 443, Password: "test"},
		{Name: "SG-Edge", Type: "trojan", Server: "sg.example.com", Port: 443, Password: "test"},
	}
	ir.Groups = []schema.StrategyGroup{
		{Name: "海外分流", Type: "select", Proxies: []string{"香港自动", "新加坡自动", "HK-Edge", "SG-Edge"}, Now: "香港自动", Category: "business"},
		{Name: "香港自动", Type: "urltest", Proxies: []string{"HK-Edge"}, Now: "HK-Edge", Category: "region", Region: "HK"},
		{Name: "新加坡自动", Type: "urltest", Proxies: []string{"SG-Edge"}, Now: "SG-Edge", Category: "region", Region: "SG"},
	}
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.88.20", Mode: "node", BoundNode: "香港自动"},
		{IP: "192.168.88.21", Mode: "node", BoundNode: "DIRECT"},
		{IP: "192.168.88.22", Mode: "node", BoundNode: "已删策略组"},
	}

	// Verify Mihomo compilation
	mhYaml, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mh struct {
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(mhYaml, &mh); err != nil {
		t.Fatal(err)
	}
	rulesJoined := strings.Join(mh.Rules, "\n")
	if !strings.Contains(rulesJoined, "SRC-IP-CIDR,192.168.88.20/32,香港自动") {
		t.Fatalf("missing Mihomo node lock rule: %s", rulesJoined)
	}
	if !strings.Contains(rulesJoined, "SRC-IP-CIDR,192.168.88.21/32,DIRECT") {
		t.Fatalf("missing Mihomo normalized DIRECT rule: %s", rulesJoined)
	}
	if strings.Contains(rulesJoined, "已删策略组") {
		t.Fatalf("stale group leaked into Mihomo rules: %s", rulesJoined)
	}

	// Verify sing-box compilation (must normalize "DIRECT" -> "direct", NOT fallback to foreignDetour)
	sbJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	var sb struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(sbJSON, &sb); err != nil {
		t.Fatal(err)
	}
	found20, found21Direct := false, false
	for _, r := range sb.Route.Rules {
		srcs, _ := r["source_ip_cidr"].([]any)
		if len(srcs) == 0 {
			continue
		}
		ob, _ := r["outbound"].(string)
		if srcs[0] == "192.168.88.20/32" && ob == "香港自动" {
			found20 = true
		}
		if srcs[0] == "192.168.88.21/32" && ob == "direct" {
			found21Direct = true
		}
		if ob == "已删策略组" {
			t.Fatalf("stale group leaked into sing-box outbound: %+v", r)
		}
	}
	if !found20 || !found21Direct {
		t.Fatalf("missing sing-box rules: found20=%v found21Direct=%v", found20, found21Direct)
	}
}

func TestV1015_HandleDeviceToggleAndVerifyNodeFallback(t *testing.T) {
	dir := t.TempDir()
	ir := schema.NewDefaultIR()
	ir.Groups = []schema.StrategyGroup{
		{Name: "海外分流", Type: "select", Proxies: []string{"香港自动"}, Now: "香港自动"},
		{Name: "香港自动", Type: "urltest", Proxies: []string{"HK-1"}, Now: "HK-1", Category: "region"},
	}
	engMgr := engine.NewManager(dir, ir)
	devMgr := device.NewManager(dir, nil, "")
	srv := &Server{
		workDir: dir,
		engMgr:  engMgr,
		devMgr:  devMgr,
	}

	// Lock device to 香港自动 via handleDeviceToggle
	body, _ := json.Marshal(map[string]any{
		"ip":         "192.168.99.50",
		"mac":        "AA:11:22:33:44:50",
		"mode":       "node",
		"bound_node": "香港自动",
	})
	rec := httptest.NewRecorder()
	srv.handleDeviceToggle(rec, httptest.NewRequest(http.MethodPost, "/api/v1/host/router/clients/toggle", bytes.NewReader(body)))
	pols := devMgr.GetPolicies()
	if pols["192.168.99.50"].Mode != "node" || pols["192.168.99.50"].BoundNode != "香港自动" {
		t.Fatalf("expected persisted node lock policy, got %+v", pols["192.168.99.50"])
	}

	// Verify Mihomo YAML unicode-escaped emoji target ("🇭🇰 香港自动") decodes accurately in inspectMihomoDeviceRules
	layout := config.ResolveStorageLayout(dir)
	_ = os.MkdirAll(layout.EtcDir, 0755)
	irEmoji := schema.NewDefaultIR()
	irEmoji.Proxies = []schema.ProxyNode{{Name: "HK-1", Type: "trojan", Server: "hk.example.com", Port: 443, Password: "test"}}
	irEmoji.Groups = []schema.StrategyGroup{
		{Name: "海外分流", Type: "select", Proxies: []string{"🇭🇰 香港自动"}, Now: "🇭🇰 香港自动"},
		{Name: "🇭🇰 香港自动", Type: "urltest", Proxies: []string{"HK-1"}, Now: "HK-1", Category: "region", Region: "HK"},
	}
	irEmoji.DevicePolicies = []schema.DevicePolicy{{IP: "192.168.99.52", Mode: "node", BoundNode: "🇭🇰 香港自动"}}
	mhRaw, err := compiler.BuildMihomo(irEmoji)
	if err != nil {
		t.Fatalf("BuildMihomo emoji failed: %v", err)
	}
	_ = os.WriteFile(filepath.Join(layout.EtcDir, "config.yaml"), mhRaw, 0644)
	_ = devMgr.SetPolicy("192.168.99.52", "AA:11:22:33:44:52", "node", "🇭🇰 香港自动")
	engMgr.UpdateIR(irEmoji)
	vEmojiRec := httptest.NewRecorder()
	srv.handleDeviceVerify(vEmojiRec, httptest.NewRequest(http.MethodGet, "/api/v1/devices/verify?ip=192.168.99.52", nil))
	var repEmoji deviceVerifyReport
	_ = json.Unmarshal(vEmojiRec.Body.Bytes(), &repEmoji)
	if !repEmoji.OK || repEmoji.EffectiveTarget != "🇭🇰 香港自动" {
		t.Fatalf("expected emoji Mihomo verify OK & decoded target, got %+v", repEmoji)
	}

	// Simulate target group removal -> handleDeviceVerify should report TargetFallback=true
	curIR := engMgr.GetIR()
	curIR.Groups = []schema.StrategyGroup{{Name: "海外分流", Type: "select", Proxies: []string{"新加坡自动"}, Now: "新加坡自动"}}
	engMgr.UpdateIR(curIR)

	vRec := httptest.NewRecorder()
	srv.handleDeviceVerify(vRec, httptest.NewRequest(http.MethodGet, "/api/v1/devices/verify?ip=192.168.99.50", nil))
	var rep deviceVerifyReport
	_ = json.Unmarshal(vRec.Body.Bytes(), &rep)
	if !rep.TargetFallback || rep.OK || !strings.Contains(rep.Summary, "已失效") {
		t.Fatalf("expected TargetFallback=true & OK=false on stale target, got %+v", rep)
	}

	// Passing "DIRECT" as bound_node normalizes cleanly to bypass/direct
	bodyDir, _ := json.Marshal(map[string]any{
		"ip":         "192.168.99.51",
		"mac":        "AA:11:22:33:44:51",
		"mode":       "node",
		"bound_node": "DIRECT",
	})
	recDir := httptest.NewRecorder()
	srv.handleDeviceToggle(recDir, httptest.NewRequest(http.MethodPost, "/api/v1/host/router/clients/toggle", bytes.NewReader(bodyDir)))
	if p51 := devMgr.GetPolicies()["192.168.99.51"]; p51.Mode != "bypass" || p51.BoundNode != "" {
		t.Fatalf("expected DIRECT bound_node normalized to bypass, got %+v", p51)
	}
}

func TestV1015_SubDiagnosticsPersistenceAndRollbackLifecycle(t *testing.T) {
	mode := "v1"
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "v1":
			for i := 1; i <= 3; i++ {
				fmt.Fprintf(w, "vless://11111111-1111-1111-1111-111111111111@v1-%d.example.com:443?type=tcp#V1-%d\n", i, i)
			}
		case "v2":
			for i := 1; i <= 4; i++ {
				fmt.Fprintf(w, "vless://22222222-2222-2222-2222-222222222222@v2-%d.example.com:443?type=tcp#V2-%d\n", i, i)
			}
		case "err403":
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer subSrv.Close()

	dir := t.TempDir()
	layout := config.ResolveStorageLayout(dir)
	ir := schema.NewDefaultIR()
	engMgr := engine.NewManager(dir, ir)
	snapStore := sub.NewSnapshotStore(layout.DataDir)
	srv := &Server{
		workDir:      dir,
		engMgr:       engMgr,
		subSnapshots: snapStore,
		logBuffer:    NewRingLogBuffer(32),
	}

	// 1. Add initial v1 subscription (3 nodes)
	addBody, _ := json.Marshal(map[string]string{"name": "AlphaSub", "url": subSrv.URL})
	addRec := httptest.NewRecorder()
	srv.handleSubAdd(addRec, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/add", bytes.NewReader(addBody)))
	if len(engMgr.GetIR().Subscriptions) != 1 || engMgr.GetIR().Subscriptions[0].NodeCount != 3 {
		t.Fatalf("unexpected initial sub state: %+v", engMgr.GetIR().Subscriptions)
	}
	subID := engMgr.GetIR().Subscriptions[0].ID

	// 2. Update to v2 (4 nodes) -> snapshot of v1 (3 nodes) is auto-captured
	mode = "v2"
	updBody, _ := json.Marshal(map[string]any{"id": subID})
	updRec := httptest.NewRecorder()
	srv.handleSubUpdate(updRec, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/update", bytes.NewReader(updBody)))
	if engMgr.GetIR().Subscriptions[0].NodeCount != 4 {
		t.Fatalf("expected updated node count 4, got %d", engMgr.GetIR().Subscriptions[0].NodeCount)
	}

	// Verify snapshots API lists 1 snapshot with 3 nodes
	snapListRec := httptest.NewRecorder()
	srv.handleSubSnapshots(snapListRec, httptest.NewRequest(http.MethodGet, "/api/v1/config/subscriptions/snapshots?id="+subID, nil))
	var snapListResp struct {
		OK        bool                  `json:"ok"`
		Snapshots []sub.SnapshotSummary `json:"snapshots"`
	}
	_ = json.Unmarshal(snapListRec.Body.Bytes(), &snapListResp)
	if !snapListResp.OK || len(snapListResp.Snapshots) != 1 || snapListResp.Snapshots[0].NodeCount != 3 {
		t.Fatalf("expected 1 snapshot with 3 nodes, got %+v", snapListResp)
	}

	// 3. Simulate HTTP 403 failure on UpdateAll -> persistent error recorded, nodes preserved
	mode = "err403"
	allUpdRec := httptest.NewRecorder()
	srv.handleSubUpdate(allUpdRec, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/update", bytes.NewReader([]byte(`{}`))))
	var allResp struct {
		OK          bool                 `json:"ok"`
		FailedCount int                  `json:"failed_count"`
		FailedItems []subSyncFailureItem `json:"failed_items"`
	}
	_ = json.Unmarshal(allUpdRec.Body.Bytes(), &allResp)
	if !allResp.OK || allResp.FailedCount != 1 || len(allResp.FailedItems) != 1 || allResp.FailedItems[0].HTTPStatus != 403 {
		t.Fatalf("unexpected UpdateAll failure payload: %+v", allResp)
	}
	curSub := engMgr.GetIR().Subscriptions[0]
	if curSub.LastStatus != "error" || curSub.LastErrorHTTP != 403 || curSub.NodeCount != 4 {
		t.Fatalf("expected persisted HTTP 403 error & preserved 4 nodes, got %+v", curSub)
	}

	// 4. Rollback to v1 snapshot (3 nodes) -> clears error & restores nodes
	rbBody, _ := json.Marshal(map[string]string{
		"id":          subID,
		"snapshot_id": snapListResp.Snapshots[0].SnapshotID,
	})
	rbRec := httptest.NewRecorder()
	srv.handleSubRollback(rbRec, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/rollback", bytes.NewReader(rbBody)))
	var rbResp map[string]any
	_ = json.Unmarshal(rbRec.Body.Bytes(), &rbResp)
	if rbResp["ok"] != true || int(rbResp["node_count"].(float64)) != 3 {
		t.Fatalf("unexpected rollback response: %+v", rbResp)
	}
	restoredSub := engMgr.GetIR().Subscriptions[0]
	if restoredSub.NodeCount != 3 || restoredSub.LastStatus != "ok" || restoredSub.LastErrorCategory != "" {
		t.Fatalf("expected restored NodeCount=3 & cleared error, got %+v", restoredSub)
	}

	// 5. Deleting subscription removes snapshot file cleanly
	delBody, _ := json.Marshal(map[string]string{"id": subID})
	delRec := httptest.NewRecorder()
	srv.handleSubDelete(delRec, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/delete", bytes.NewReader(delBody)))
	if len(snapStore.ListAllCounts()) != 0 {
		t.Fatalf("expected snapshot store cleaned up after sub deletion, got %+v", snapStore.ListAllCounts())
	}
}
