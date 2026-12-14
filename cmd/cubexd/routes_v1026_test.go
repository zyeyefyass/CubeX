package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
)

func TestV1026_NodeToggleAndPortableCountAndTunStackIR(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "etc"), 0755)
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0755)

	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub1", Name: "机场测试", URL: "https://example.com/sub", Enabled: true},
	}
	ir.Proxies = []schema.ProxyNode{
		{Name: "HK-01", Type: "vless", Server: "203.0.113.10", Port: 443, UUID: "11111111-1111-4111-8111-111111111111", SubID: "sub1"},
		{Name: "JP-02", Type: "trojan", Server: "203.0.113.11", Port: 443, Password: "pw2", SubID: "sub1"},
	}
	schema.SyncAllStrategyGroups(ir)

	engMgr := engine.NewManager(dir, ir)
	rosMgr := ros.NewManager(dir)
	defer rosMgr.Close()
	srv := &Server{
		workDir: dir,
		engMgr:  engMgr,
		rosMgr:  rosMgr,
	}

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 1. Toggle [机场测试] HK-01 disabled
	body1, _ := json.Marshal(map[string]any{
		"sub_id":    "sub1",
		"node_name": "[机场测试] HK-01",
		"disabled":  true,
	})
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/toggle", bytes.NewReader(body1)))
	if rec1.Code != http.StatusOK {
		t.Fatalf("node/toggle disable returned %d: %s", rec1.Code, rec1.Body.String())
	}
	var toggleResp map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &toggleResp); err != nil {
		t.Fatalf("decode node/toggle resp: %v", err)
	}
	if toggleResp["ok"] != true || toggleResp["disabled"] != true {
		t.Fatalf("unexpected toggle response: %+v", toggleResp)
	}

	cur := engMgr.GetIR()
	if !cur.Proxies[0].Disabled || cur.Proxies[0].DelayStatus != "disabled" {
		t.Fatalf("expected HK-01 disabled with status 'disabled', got %+v", cur.Proxies[0])
	}
	if !cur.Subscriptions[0].ShouldDisableNode(cur.Proxies[0]) {
		t.Fatalf("expected subscription DisabledNodes to record HK-01 fingerprint, got %+v", cur.Subscriptions[0].DisabledNodes)
	}
	if cnt, _ := compiler.CountPortableFilteredProxies(cur); cnt != 1 {
		t.Fatalf("expected CountPortableFilteredProxies=1 when HK-01 disabled, got %d", cnt)
	}

	// 2. Toggle [机场测试] HK-01 back to enabled
	body2, _ := json.Marshal(map[string]any{
		"sub_id":    "sub1",
		"node_name": "[机场测试] HK-01",
		"disabled":  false,
	})
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/toggle", bytes.NewReader(body2)))
	if rec2.Code != http.StatusOK {
		t.Fatalf("node/toggle enable returned %d: %s", rec2.Code, rec2.Body.String())
	}
	cur2 := engMgr.GetIR()
	if cur2.Proxies[0].Disabled {
		t.Fatalf("expected HK-01 re-enabled")
	}
	if cnt, _ := compiler.CountPortableFilteredProxies(cur2); cnt != 2 {
		t.Fatalf("expected CountPortableFilteredProxies=2 when HK-01 re-enabled, got %d", cnt)
	}

	// 3. Reject invalid TunStack in /api/v1/config/ir with structured JSON error, accept gvisor & PATCH
	badIR := engMgr.GetIR()
	badIR.Network.TunStack = "invalid-stack"
	badBytes, _ := json.Marshal(badIR)
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodPost, "/api/v1/config/ir", bytes.NewReader(badBytes)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 for invalid TunStack, got %d (%s)", recBad.Code, recBad.Body.String())
	}
	var badErrBody map[string]any
	if err := json.Unmarshal(recBad.Body.Bytes(), &badErrBody); err != nil || badErrBody["ok"] != false || badErrBody["error"] == "" {
		t.Fatalf("expected JSON error body from /api/v1/config/ir, got %s", recBad.Body.String())
	}

	// Empty TunStack normalizes to "mixed"
	emptyIR := engMgr.GetIR()
	emptyIR.Network.TunStack = ""
	emptyBytes, _ := json.Marshal(emptyIR)
	recEmpty := httptest.NewRecorder()
	mux.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/api/v1/config/ir", bytes.NewReader(emptyBytes)))
	if recEmpty.Code != http.StatusOK || engMgr.GetIR().Network.TunStack != "mixed" {
		t.Fatalf("expected empty TunStack to normalize to 'mixed', code=%d stack=%q", recEmpty.Code, engMgr.GetIR().Network.TunStack)
	}

	// Missing node returns JSON 404 from /api/v1/config/subscriptions/node/toggle
	recMiss := httptest.NewRecorder()
	mux.ServeHTTP(recMiss, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/toggle", strings.NewReader(`{"sub_id":"sub1","node_name":"missing-node"}`)))
	if recMiss.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing node, got %d (%s)", recMiss.Code, recMiss.Body.String())
	}
	var missErr map[string]any
	if err := json.Unmarshal(recMiss.Body.Bytes(), &missErr); err != nil || missErr["ok"] != false || !strings.Contains(fmt.Sprint(missErr["error"]), "missing-node") {
		t.Fatalf("expected JSON error body from node/toggle, got %s", recMiss.Body.String())
	}

	// PATCH /api/v1/config/ir updates only TunStack without clobbering subscriptions/proxies
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/config/ir", strings.NewReader(`{"tun_stack":"gvisor"}`))
	recPatch := httptest.NewRecorder()
	mux.ServeHTTP(recPatch, patchReq)
	if recPatch.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 for PATCH TunStack=gvisor, got %d (%s)", recPatch.Code, recPatch.Body.String())
	}
	afterPatch := engMgr.GetIR()
	if afterPatch.Network.TunStack != "gvisor" || len(afterPatch.Proxies) != 2 {
		t.Fatalf("PATCH should preserve proxies and set TunStack=gvisor, got stack=%q proxies=%d", afterPatch.Network.TunStack, len(afterPatch.Proxies))
	}
}

func TestV1026_ConcurrentNodeToggleAndTunStackPatch(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "etc"), 0755)
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0755)

	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub1", Name: "并发机场", URL: "https://example.com/sub", Enabled: true},
	}
	ir.Proxies = []schema.ProxyNode{
		{Name: "[并发机场] HK-01", Type: "vless", Server: "203.0.113.10", Port: 443, UUID: "11111111-1111-4111-8111-111111111111", SubID: "sub1"},
		{Name: "[并发机场] JP-02", Type: "trojan", Server: "203.0.113.11", Port: 443, Password: "pw2", SubID: "sub1"},
	}
	schema.SyncAllStrategyGroups(ir)

	engMgr := engine.NewManager(dir, ir)
	rosMgr := ros.NewManager(dir)
	defer rosMgr.Close()
	srv := &Server{workDir: dir, engMgr: engMgr, rosMgr: rosMgr}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	var wg sync.WaitGroup
	errs := make(chan string, 3)

	wg.Add(3)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/toggle", strings.NewReader(`{"sub_id":"sub1","node_name":"[并发机场] HK-01","disabled":true}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			errs <- fmt.Sprintf("toggle HK-01 failed: %d %s", rec.Code, rec.Body.String())
		}
	}()
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/toggle", strings.NewReader(`{"sub_id":"sub1","node_name":"[并发机场] JP-02","disabled":true}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			errs <- fmt.Sprintf("toggle JP-02 failed: %d %s", rec.Code, rec.Body.String())
		}
	}()
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/config/ir", strings.NewReader(`{"tun_stack":"gvisor"}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			errs <- fmt.Sprintf("patch tun_stack failed: %d %s", rec.Code, rec.Body.String())
		}
	}()
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}

	finalIR := engMgr.GetIR()
	if finalIR.Network.TunStack != "gvisor" {
		t.Fatalf("expected TunStack=gvisor preserved under concurrency, got %q", finalIR.Network.TunStack)
	}
	for _, p := range finalIR.Proxies {
		if !p.Disabled || !finalIR.Subscriptions[0].ShouldDisableNode(p) {
			t.Fatalf("lost disabled state for %q under concurrent node/toggle + PATCH: proxy=%+v subDisabled=%+v", p.Name, p, finalIR.Subscriptions[0].DisabledNodes)
		}
	}
}

func TestV1026_SubRollbackAndEditPreserveDisabledNodes(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	_ = os.MkdirAll(filepath.Join(dir, "etc"), 0755)
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0755)
	_ = os.MkdirAll(dataDir, 0755)

	nodeDisabled := schema.ProxyNode{
		Name:   "[测试订阅] HK-Disabled",
		Type:   "vless",
		Server: "203.0.113.20",
		Port:   443,
		UUID:   "22222222-2222-4222-8222-222222222222",
		SubID:  "sub1",
	}
	nodeEnabled := schema.ProxyNode{
		Name:     "[测试订阅] SG-Active",
		Type:     "trojan",
		Server:   "203.0.113.21",
		Port:     443,
		Password: "sgpw",
		SubID:    "sub1",
	}

	subRec := schema.Subscription{
		ID:      "sub1",
		Name:    "测试订阅",
		URL:     "https://old.example.invalid/sub",
		Enabled: true,
	}
	subRec.SetNodeDisabled(nodeDisabled, true)

	snapStore := sub.NewSnapshotStore(dataDir)
	if saved, err := snapStore.SaveIfChanged(subRec, []schema.ProxyNode{nodeDisabled, nodeEnabled}, "测试前备份"); err != nil || !saved {
		t.Fatalf("SaveIfChanged failed: saved=%v err=%v", saved, err)
	}
	snaps, err := snapStore.ListSummaries("sub1")
	if err != nil || len(snaps) == 0 {
		t.Fatalf("expected snapshot created: err=%v len=%d", err, len(snaps))
	}

	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{subRec}
	ir.Proxies = []schema.ProxyNode{nodeEnabled}
	schema.SyncAllStrategyGroups(ir)

	engMgr := engine.NewManager(dir, ir)
	rosMgr := ros.NewManager(dir)
	defer rosMgr.Close()
	srv := &Server{
		workDir:      dir,
		engMgr:       engMgr,
		rosMgr:       rosMgr,
		subSnapshots: snapStore,
	}
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	// 1. Snapshot rollback must re-apply DisabledNodes fingerprint onto restored nodes
	rbBody, _ := json.Marshal(map[string]string{"id": "sub1", "snapshot_id": snaps[0].SnapshotID})
	recRB := httptest.NewRecorder()
	mux.ServeHTTP(recRB, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/rollback", bytes.NewReader(rbBody)))
	if recRB.Code != http.StatusOK {
		t.Fatalf("rollback returned %d: %s", recRB.Code, recRB.Body.String())
	}
	irAfterRB := engMgr.GetIR()
	foundDisabled := false
	for _, p := range irAfterRB.Proxies {
		if p.Name == nodeDisabled.Name {
			foundDisabled = true
			if !p.Disabled || p.DelayStatus != "disabled" {
				t.Fatalf("rollback resurrected disabled node %+v", p)
			}
		}
	}
	if !foundDisabled {
		t.Fatalf("rollback failed to restore %s", nodeDisabled.Name)
	}

	// 2. Updating subscription URL via /api/v1/config/subscriptions/edit must preserve DisabledNodes
	clashYAML := `proxies:
  - name: HK-Disabled
    type: vless
    server: 203.0.113.20
    port: 443
    uuid: 22222222-2222-4222-8222-222222222222
  - name: SG-Active
    type: trojan
    server: 203.0.113.21
    port: 443
    password: sgpw
`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write([]byte(clashYAML))
	}))
	defer ts.Close()

	editBody, _ := json.Marshal(map[string]string{"id": "sub1", "name": "测试订阅", "url": ts.URL})
	recEdit := httptest.NewRecorder()
	mux.ServeHTTP(recEdit, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/edit", bytes.NewReader(editBody)))
	if recEdit.Code != http.StatusOK {
		t.Fatalf("edit sub returned %d: %s", recEdit.Code, recEdit.Body.String())
	}
	irAfterEdit := engMgr.GetIR()
	foundDisabledEdit := false
	for _, p := range irAfterEdit.Proxies {
		if p.Name == nodeDisabled.Name {
			foundDisabledEdit = true
			if !p.Disabled || p.DelayStatus != "disabled" {
				t.Fatalf("handleSubEdit URL change resurrected disabled node %+v", p)
			}
		}
	}
	if !foundDisabledEdit {
		t.Fatalf("handleSubEdit missing %s", nodeDisabled.Name)
	}
}

func TestV1026_DryRunErrorExtractionAndSummary(t *testing.T) {
	sample := "dry-run failed: time=\"2026-12-14\" level=fatal msg=\"rule set not found: tiktok\" Authorization: Bearer topsecret123"
	got := summarizeTimelineErr(errors.New(sample))
	if !strings.Contains(got, "配置校验未通过") || !strings.Contains(got, "rule set not found: tiktok") {
		t.Fatalf("unexpected summarized error: %q", got)
	}
	if strings.Contains(got, "topsecret123") {
		t.Fatalf("summarized error leaked secret: %q", got)
	}
}
