package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/sub"
)

func TestV1021_SelfLoopbackVsLANCascadeProbe(t *testing.T) {
	clashSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/proxies/") && strings.HasSuffix(r.URL.Path, "/delay") {
			_ = json.NewEncoder(w).Encode(map[string]any{"delay": 2})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer clashSrv.Close()

	var clashPort int
	_, _ = fmt.Sscanf(strings.TrimPrefix(clashSrv.URL, "http://127.0.0.1:"), "%d", &clashPort)

	ir := schema.NewDefaultIR()
	ir.Network.MixedPort = 7890
	ir.Network.ClashAPIPort = clashPort
	mgr := engine.NewManager(t.TempDir(), ir)

	srv := &Server{
		engMgr:       mgr,
		delayCache:   make(map[string]delayCacheEntry),
		delaySFGroup: make(map[string]*delayFlightCall),
		logBuffer:    NewRingLogBuffer(16),
	}

	// Self-listener loopback must fail immediately with loopback_error
	loopNode := schema.ProxyNode{Name: "SelfLoop", Type: "socks5", Server: "127.0.0.1", Port: 7890}
	resLoop := srv.executeNodeRealDelayProbe(loopNode, clashPort, "")
	if resLoop.Delay != 0 || resLoop.Status != "loopback_error" {
		t.Fatalf("expected self-listener loopback to return loopback_error, got %+v", resLoop)
	}

	// LAN cascade upstream at 2ms must stay Status=="ok"
	cascadeNode := schema.ProxyNode{Name: "Cascade-Upstream", Type: "vless", Server: "192.168.50.2", Port: 443}
	resCascade := srv.executeNodeRealDelayProbe(cascadeNode, clashPort, "")
	if resCascade.Delay != 2 || resCascade.Status != "ok" {
		t.Fatalf("expected LAN cascade upstream 2ms to stay ok, got %+v", resCascade)
	}
}

func TestV1021_SubEntityMismatchBypassesDebounce(t *testing.T) {
	subPayload := `proxies:
  - name: "🇯🇵 日本-01"
    type: ss
    server: 198.51.100.51
    port: 8388
    cipher: aes-128-gcm
    password: secret
  - name: "🇸🇬 新加坡-01"
    type: ss
    server: 198.51.100.52
    port: 8388
    cipher: aes-128-gcm
    password: secret
`
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(subPayload))
	}))
	defer subSrv.Close()

	// Prime autoSyncGuard with the identical fetched nodes (as if synced previously),
	// while the active IR has Enabled=true, NodeCount=2, but 0 actual entities in ir.Proxies.
	parsedNodes, err := sub.ParseSubscription([]byte(subPayload))
	if err != nil || len(parsedNodes) != 2 {
		t.Fatalf("ParseSubscription setup failed: %v", err)
	}
	for i := range parsedNodes {
		parsedNodes[i].SubID = "sub_mismatch"
		parsedNodes[i].Name = "[通用云] " + parsedNodes[i].Name
	}

	// 1. First verify guard skips unchanged when entities ARE present
	irWithEntities := schema.NewDefaultIR()
	irWithEntities.Subscriptions = []schema.Subscription{
		{ID: "sub_mismatch", Name: "通用云", URL: subSrv.URL, Enabled: true, NodeCount: 2},
	}
	irWithEntities.Proxies = append(irWithEntities.Proxies, parsedNodes...)
	mgrSkip := engine.NewManager(t.TempDir(), irWithEntities)
	guard := sub.NewAutoSyncGuard()
	guard.SetInitialState(mgrSkip.GetIR().Proxies)

	srvSkip := &Server{
		workDir:       t.TempDir(),
		engMgr:        mgrSkip,
		autoSyncGuard: guard,
		logBuffer:     NewRingLogBuffer(32),
	}
	recSkip := httptest.NewRecorder()
	srvSkip.handleSubUpdate(recSkip, httptest.NewRequest(http.MethodPost, "/api/v1/sub/update", bytes.NewBufferString(`{"id":"sub_mismatch"}`)))
	if recSkip.Code != http.StatusOK || !strings.Contains(recSkip.Body.String(), "skipped_unchanged") {
		t.Fatalf("expected baseline update with entities present to return skipped_unchanged, got code=%d body=%s", recSkip.Code, recSkip.Body.String())
	}

	// 2. Now simulate metadata/entity mismatch: Enabled=true, NodeCount=2, but 0 actual entities in ir.Proxies
	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{
			ID:        "sub_mismatch",
			Name:      "通用云",
			URL:       subSrv.URL,
			Enabled:   true,
			NodeCount: 2,
		},
	}
	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{
		workDir:       t.TempDir(),
		engMgr:        mgr,
		autoSyncGuard: guard,
		logBuffer:     NewRingLogBuffer(32),
	}

	reqBody := bytes.NewBufferString(`{"id":"sub_mismatch"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sub/update", reqBody)
	rec := httptest.NewRecorder()
	srv.handleSubUpdate(rec, req)

	// In unit test hosts without core binary, SwitchEngine fails after reloadEngineFn already bypassed debounce and restored IR
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "skipped_unchanged") {
		t.Fatalf("expected entity mismatch to bypass debounce, but got skipped_unchanged: %s", rec.Body.String())
	}
	if rec.Code != http.StatusOK && !strings.Contains(rec.Body.String(), "apply updated subscription nodes failed") {
		t.Fatalf("unexpected handleSubUpdate error: code=%d body=%s", rec.Code, rec.Body.String())
	}

	hasRepairLog := false
	for _, entry := range srv.logBuffer.GetLogs(32) {
		if strings.Contains(entry.Message, "强制自愈补拉") {
			hasRepairLog = true
			break
		}
	}
	if !hasRepairLog {
		t.Fatalf("expected forced entity-repair log entry, got logs: %+v", srv.logBuffer.GetLogs(32))
	}

	updatedIR := mgr.GetIR()
	found := 0
	for _, p := range updatedIR.Proxies {
		if p.SubID == "sub_mismatch" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("expected 2 recovered entities in IR, got %d", found)
	}
}

func TestV1021_SyncGroupsAndConditionalReload(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "🇸🇬 新加坡-01", Type: "vless", Server: "198.51.100.61", Port: 443, Delay: 120, DelayStatus: "ok"},
		{Name: "🇸🇬 新加坡-02", Type: "vless", Server: "198.51.100.62", Port: 443, Delay: 25, DelayStatus: "ok"},
	}
	schema.SyncAllStrategyGroups(ir)

	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{
		engMgr:    mgr,
		logBuffer: NewRingLogBuffer(16),
	}
	t.Cleanup(func() {
		srv.reloadTimerMu.Lock()
		if srv.reloadTimer != nil {
			srv.reloadTimer.Stop()
		}
		srv.reloadTimerMu.Unlock()
	})

	// Simulate latency flip of the current top node (idx 1 = 新加坡-02 @ 25ms) so group order reverses
	prevGroups := cloneStrategyGroupsSnapshot(ir.Groups)
	ir.Proxies[1].DelayStatus = "timeout"
	ir.Proxies[1].Delay = 0
	if changed := srv.syncGroupsAndReloadIfChanged(ir, prevGroups, "test1"); !changed {
		t.Fatalf("expected groupsChanged=true when top node failed and ordering updated")
	}

	// Subsequent slight delay jitter with identical ordering must NOT trigger reload
	prevGroups2 := cloneStrategyGroupsSnapshot(ir.Groups)
	ir.Proxies[0].Delay = 115
	if changed := srv.syncGroupsAndReloadIfChanged(ir, prevGroups2, "test2"); changed {
		t.Fatalf("expected groupsChanged=false when only ms value jittered without group order change")
	}
}

func TestV1021_CustomGroupAddWithExcludeKeywords(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "[云] 🇭🇰 香港 BGP 0.1x", Type: "vless", Server: "198.51.100.71", Port: 443},
		{Name: "[云] 🇭🇰 香港 IPLC 专线", Type: "vless", Server: "198.51.100.72", Port: 443},
	}
	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{
		engMgr:    mgr,
		logBuffer: NewRingLogBuffer(16),
	}
	t.Cleanup(func() {
		srv.reloadTimerMu.Lock()
		if srv.reloadTimer != nil {
			srv.reloadTimer.Stop()
		}
		srv.reloadTimerMu.Unlock()
	})

	payload := `{"name":"港专线","type":"urltest","filter_keywords":["香港"],"exclude_keywords":["0.1x"],"filter_logic":"OR"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/routing/group/add", bytes.NewBufferString(payload))
	rec := httptest.NewRecorder()
	srv.handleCustomGroupAdd(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("handleCustomGroupAdd failed: status=%d body=%s", rec.Code, rec.Body.String())
	}

	updatedIR := mgr.GetIR()
	var created *schema.StrategyGroup
	for i := range updatedIR.Groups {
		if updatedIR.Groups[i].Name == "港专线" {
			created = &updatedIR.Groups[i]
			break
		}
	}
	if created == nil {
		t.Fatalf("custom group 港专线 not saved")
	}
	if len(created.ExcludeKeywords) != 1 || created.ExcludeKeywords[0] != "0.1x" {
		t.Errorf("expected ExcludeKeywords=[0.1x], got %v", created.ExcludeKeywords)
	}
	if len(created.Proxies) != 1 || created.Proxies[0] != "[云] 🇭🇰 香港 IPLC 专线" {
		t.Errorf("expected excluded 0.1x node omitted, got %v", created.Proxies)
	}
}
