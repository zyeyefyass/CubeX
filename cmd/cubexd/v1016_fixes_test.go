package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1016_SpeedTestZeroOnlineAttributionAndHandleSubSpeedTest(t *testing.T) {
	if got := summarizeSpeedTestZeroOnline(2, 5, map[string]NodeDelayResult{
		"a": {Delay: 35, Status: "ok", StatusText: "正常"},
	}); got != "" {
		t.Fatalf("expected empty summary when onlineCount > 0, got %q", got)
	}

	summary := summarizeSpeedTestZeroOnline(0, 3, map[string]NodeDelayResult{
		"n1": {Delay: 0, Status: "not_found", StatusText: "未加载"},
		"n2": {Delay: 0, Status: "not_found", StatusText: "未加载"},
		"n3": {Delay: 0, Status: "dns_failed", StatusText: "DNS解析失败"},
	})
	if !strings.Contains(summary, "0/3 在线") || !strings.Contains(summary, "未加载") {
		t.Fatalf("expected clear 0/3 not_found attribution, got %q", summary)
	}

	// Verify HTTP handler returns diagnostics + error_summary when Clash API returns 404
	clash404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "proxy not found", http.StatusNotFound)
	}))
	defer clash404.Close()
	addr := clash404.Listener.Addr().String()
	var clashPort int
	_, _ = json.Marshal(addr)
	for i := len(addr) - 1; i >= 0; i-- {
		if addr[i] == ':' {
			for _, ch := range addr[i+1:] {
				clashPort = clashPort*10 + int(ch-'0')
			}
			break
		}
	}

	dir := t.TempDir()
	ir := schema.NewDefaultIR()
	ir.Network.ClashAPIPort = clashPort
	ir.Subscriptions = []schema.Subscription{{ID: "sub-x", Name: "SubX", Enabled: true}}
	ir.Proxies = []schema.ProxyNode{
		{SubID: "sub-x", Name: "[SubX] A", Type: "trojan", Server: "a.example.com", Port: 443, Password: "p"},
		{SubID: "sub-x", Name: "[SubX] B", Type: "trojan", Server: "b.example.com", Port: 443, Password: "p"},
	}
	srv := &Server{
		workDir: dir,
		engMgr:  engine.NewManager(dir, ir),
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/speedtest", strings.NewReader(`{"id":"sub-x"}`))
	srv.handleSubSpeedTest(rec, req)

	var body struct {
		OK           bool                       `json:"ok"`
		TestedCount  int                        `json:"tested_count"`
		OnlineCount  int                        `json:"online_count"`
		ErrorSummary string                     `json:"error_summary"`
		Diagnostics  map[string]NodeDelayResult `json:"diagnostics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if !body.OK || body.TestedCount != 2 || body.OnlineCount != 0 {
		t.Fatalf("unexpected speedtest summary: %+v", body)
	}
	if len(body.Diagnostics) != 2 || !strings.Contains(body.ErrorSummary, "0/2 在线") || !strings.Contains(body.ErrorSummary, "未加载") {
		t.Fatalf("expected diagnostics + error_summary, got %+v", body)
	}
}
