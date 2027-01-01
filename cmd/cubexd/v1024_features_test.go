package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1024_NodeAddLoopbackVsExternalLocalPort(t *testing.T) {
	ir := schema.NewDefaultIR()
	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{engMgr: mgr}

	// 1. Self-listening MixedPort (7890) MUST be rejected
	reqSelf := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/add", strings.NewReader(`{"name":"SelfLoop","link":"socks5://127.0.0.1:7890"}`))
	recSelf := httptest.NewRecorder()
	srv.handleNodeAdd(recSelf, reqSelf)
	var resSelf map[string]any
	_ = json.Unmarshal(recSelf.Body.Bytes(), &resSelf)
	if ok, _ := resSelf["ok"].(bool); ok {
		t.Fatalf("expected self MixedPort 127.0.0.1:7890 to be rejected, got ok=true: %+v", resSelf)
	}

	// 2. External third-party local mixed port (127.0.0.1:35230) MUST be allowed
	reqExt := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/add", strings.NewReader(`{"name":"LocalClient35230","link":"socks5://127.0.0.1:35230"}`))
	recExt := httptest.NewRecorder()
	srv.handleNodeAdd(recExt, reqExt)
	var resExt map[string]any
	_ = json.Unmarshal(recExt.Body.Bytes(), &resExt)
	if ok, _ := resExt["ok"].(bool); !ok {
		t.Fatalf("expected external local port 127.0.0.1:35230 to succeed, got %+v", resExt)
	}
}

func TestV1024_SubAutoUpdateToggleAndCronSkip(t *testing.T) {
	var hits int32
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ss://YWVzLTEyOC1nY206c2VjcmV0@198.51.100.77:8388#NewNode"))
	}))
	defer subSrv.Close()

	ir := schema.NewDefaultIR()
	ir.Subscriptions = []schema.Subscription{
		{ID: "sub_lock", Name: "FrozenSub", URL: subSrv.URL, Enabled: true, NodeCount: 1},
	}
	ir.Proxies = append(ir.Proxies, schema.ProxyNode{
		Name:     "[FrozenSub] ExistingNode",
		Type:     "ss",
		Server:   "198.51.100.70",
		Port:     8388,
		Cipher:   "aes-128-gcm",
		Password: "secret",
		SubID:    "sub_lock",
	})
	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{engMgr: mgr}

	// Disable auto_update via /api/v1/config/subscriptions/edit without re-fetching URL
	editBody := `{"id":"sub_lock","name":"FrozenSub","url":` + string(mustJSONBytes(subSrv.URL)) + `,"auto_update":false}`
	reqEdit := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/edit", strings.NewReader(editBody))
	recEdit := httptest.NewRecorder()
	srv.handleSubEdit(recEdit, reqEdit)
	var resEdit map[string]any
	_ = json.Unmarshal(recEdit.Body.Bytes(), &resEdit)
	if ok, _ := resEdit["ok"].(bool); !ok || resEdit["auto_update"] != false {
		t.Fatalf("handleSubEdit failed to disable auto_update: %+v", resEdit)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("toggling auto_update without changing URL must not hit upstream sub URL, got hits=%d", hits)
	}

	// Scheduled auto cron MUST skip FrozenSub and keep ExistingNode intact
	_, _, _, err := srv.updateAllSubscriptionsWithOptions(true)
	if err != nil {
		t.Fatalf("updateAllSubscriptionsWithOptions(true) error: %v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatalf("expected auto cron to skip auto_update=false sub, got hits=%d", hits)
	}
	foundExisting := false
	for _, p := range srv.engMgr.GetIR().Proxies {
		if p.Name == "[FrozenSub] ExistingNode" {
			foundExisting = true
		}
	}
	if !foundExisting {
		t.Fatalf("expected ExistingNode preserved when auto cron skipped sub")
	}

	// Manual UpdateAllSubscriptions still fetches enabled sub even when auto_update=false;
	// in an isolated temp dir without a core binary, v10.3.8 atomically rolls back instead of swallowing reload failure.
	_, _, err = srv.UpdateAllSubscriptions()
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("expected manual sync to fetch sub once, got hits=%d", hits)
	}
	if err != nil {
		if !strings.Contains(err.Error(), "目标内核二进制缺失") {
			t.Fatalf("manual UpdateAllSubscriptions unexpected error: %v", err)
		}
		foundExistingAfterRollback := false
		for _, p := range srv.engMgr.GetIR().Proxies {
			if p.Name == "[FrozenSub] ExistingNode" {
				foundExistingAfterRollback = true
			}
		}
		if !foundExistingAfterRollback {
			t.Fatalf("expected ExistingNode restored after reload-failure atomic rollback")
		}
	}
}

func TestV1024_MinimalToggleAndHostPreviewContracts(t *testing.T) {
	ir := schema.NewDefaultIR()
	mgr := engine.NewManager(t.TempDir(), ir)
	tmp := t.TempDir()
	srv := &Server{
		engMgr:  mgr,
		hostMgr: host.NewManager(tmp),
		rosMgr:  ros.NewManager(tmp),
	}

	reqMin := httptest.NewRequest(http.MethodPost, "/api/v1/config/routing/minimal-toggle", bytes.NewBufferString(`{"minimal_groups":true}`))
	recMin := httptest.NewRecorder()
	srv.handleMinimalGroupsToggle(recMin, reqMin)
	var minOut map[string]any
	_ = json.Unmarshal(recMin.Body.Bytes(), &minOut)
	if ok, _ := minOut["ok"].(bool); !ok || minOut["minimal_groups"] != true {
		t.Fatalf("minimal toggle failed: %+v", minOut)
	}

	reqPrev := httptest.NewRequest(http.MethodGet, "/api/v1/host/preview", nil)
	recPrev := httptest.NewRecorder()
	srv.handleHostPreview(recPrev, reqPrev)
	var prevOut map[string]any
	_ = json.Unmarshal(recPrev.Body.Bytes(), &prevOut)
	if ok, _ := prevOut["ok"].(bool); !ok || prevOut["title"] == "" {
		t.Fatalf("host preview failed: %+v", prevOut)
	}
}

func mustJSONBytes(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
