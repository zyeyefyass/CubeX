package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1023_GroupBandwidthTop3DeferResetAndSubColdStart(t *testing.T) {
	t.Run("group_top3_selection_defer_reset_on_cancel_and_quota", func(t *testing.T) {
		var mu sync.Mutex
		var switchLog []string
		var blockPayload atomic.Bool

		payloadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, 128*1024))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if blockPayload.Load() {
				time.Sleep(800 * time.Millisecond)
			}
		}))
		defer payloadSrv.Close()

		mockClash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/proxies/"+schema.ProbeSlotGroupName) {
				var body struct {
					Name string `json:"name"`
				}
				_ = json.NewDecoder(r.Body).Decode(&body)
				mu.Lock()
				switchLog = append(switchLog, body.Name)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"delay": 25})
		}))
		defer mockClash.Close()

		mixedLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer mixedLn.Close()
		mixedSrv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(make([]byte, 256*1024))
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				if blockPayload.Load() {
					time.Sleep(800 * time.Millisecond)
				}
			}),
		}
		go func() { _ = mixedSrv.Serve(mixedLn) }()
		defer mixedSrv.Close()

		clashU, _ := url.Parse(mockClash.URL)
		clashPort, _ := strconv.Atoi(clashU.Port())
		_, mixedPortStr, _ := net.SplitHostPort(mixedLn.Addr().String())
		mixedPort, _ := strconv.Atoi(mixedPortStr)

		origURLs := burstSpeedtestPayloadURLs
		burstSpeedtestPayloadURLs = []string{payloadSrv.URL}
		defer func() { burstSpeedtestPayloadURLs = origURLs }()

		tmpDir := t.TempDir()
		ir := schema.NewDefaultIR()
		ir.Network.ClashAPIPort = clashPort
		ir.Network.MixedPort = mixedPort
		ir.Proxies = []schema.ProxyNode{
			{Name: "Node-US-01", Type: "vless", Server: "us01.example.com", Port: 443, Delay: 35, DelayStatus: "ok"},
			{Name: "Node-US-02", Type: "vless", Server: "us02.example.com", Port: 443, Delay: 15, DelayStatus: "ok"},
			{Name: "Node-US-03", Type: "vless", Server: "us03.example.com", Port: 443, Delay: 55, DelayStatus: "ok"},
			{Name: "Node-US-04", Type: "vless", Server: "us04.example.com", Port: 443, Delay: 95, DelayStatus: "ok"},
			{Name: "Node-US-Dead", Type: "vless", Server: "dead.example.com", Port: 443, Delay: 10, DelayStatus: "timeout"},
		}
		ir.Groups = []schema.StrategyGroup{
			{
				Name:    "🇺🇸 美国自动",
				Type:    "urltest",
				Proxies: []string{"Node-US-Dead", "Node-US-04", "Node-US-01", "Node-US-02", "Node-US-03"},
			},
			{
				Name:    "🌐 国外流量",
				Type:    "select",
				Now:     "🇺🇸 美国自动",
				Proxies: []string{"🇺🇸 美国自动"},
			},
		}

		engMgr := engine.NewManager(tmpDir, ir)
		defer engMgr.Stop()

		srv := &Server{
			workDir:         tmpDir,
			engMgr:          engMgr,
			ewmaMgr:         probe.NewEWMAManager(),
			triangleEngine:  probe.NewTriangleEngine(0.40, 0.30, 0.30),
			bandwidthProber: probe.NewBandwidthProber(probe.DefaultQuotaConfig),
			logBuffer:       NewRingLogBuffer(50),
			delayCache:      make(map[string]delayCacheEntry),
			delaySFGroup:    make(map[string]*delayFlightCall),
			stopCh:          make(chan struct{}),
		}
		defer srv.Close()

		// 1. Trigger group Top-3 sampling
		req := httptest.NewRequest(http.MethodPost, "/api/v1/probe/group-bandwidth", strings.NewReader(`{"group":"🇺🇸 美国自动"}`))
		rec := httptest.NewRecorder()
		srv.handleGroupBandwidthProbe(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			OK              bool                       `json:"ok"`
			CandidatesCount int                        `json:"candidates_count"`
			TestedCount     int                        `json:"tested_count"`
			FreshCount      int                        `json:"fresh_count"`
			Results         []groupBandwidthNodeResult `json:"results"`
			DailyUsedBytes  int64                      `json:"daily_used_bytes"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response failed: %v", err)
		}
		if !out.OK || out.CandidatesCount != 3 || out.TestedCount != 3 || out.FreshCount != 3 {
			t.Fatalf("expected strictly Top-3 healthy nodes tested, got %+v", out)
		}
		wantOrder := []string{"Node-US-02", "Node-US-01", "Node-US-03"} // sorted by ascending delay: 15, 35, 55; Node-US-04 & Node-US-Dead excluded
		for i, wantName := range wantOrder {
			if out.Results[i].Node != wantName || out.Results[i].ThroughputMbps <= 0 || out.Results[i].TriangleScore <= 0 {
				t.Fatalf("result[%d] = %+v, want node %s with positive throughput & triangle score", i, out.Results[i], wantName)
			}
		}

		// Verify probe-slot was switched and reset back to restoreTarget ("🌐 国外流量") after each probe
		mu.Lock()
		lastSwitched := switchLog[len(switchLog)-1]
		mu.Unlock()
		if lastSwitched != "🌐 国外流量" {
			t.Fatalf("expected probe-slot reset to '🌐 国外流量', last switch was %q (log=%v)", lastSwitched, switchLog)
		}

		// 2. Second group call without force -> must reuse 6h cache with 0 extra bytes
		req2 := httptest.NewRequest(http.MethodPost, "/api/v1/probe/group-bandwidth", strings.NewReader(`{"group":"🇺🇸 美国自动"}`))
		rec2 := httptest.NewRecorder()
		srv.handleGroupBandwidthProbe(rec2, req2)
		var out2 struct {
			CachedCount    int   `json:"cached_count"`
			FreshCount     int   `json:"fresh_count"`
			DailyUsedBytes int64 `json:"daily_used_bytes"`
		}
		_ = json.Unmarshal(rec2.Body.Bytes(), &out2)
		if out2.CachedCount != 3 || out2.FreshCount != 0 || out2.DailyUsedBytes != out.DailyUsedBytes {
			t.Fatalf("expected 3 cached hits and 0 extra quota bytes, got %+v (prev bytes=%d)", out2, out.DailyUsedBytes)
		}

		// 3. Canceled context mid-flight must still trigger defer probe-slot reset back to "🌐 国外流量"
		mu.Lock()
		switchLog = nil
		mu.Unlock()
		blockPayload.Store(true)
		cancelCtx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer cancel()
		_, _, _ = srv.probeSingleNodeBandwidth(cancelCtx, ir, ir.Proxies[0], 35, true)
		mu.Lock()
		deferLog := append([]string(nil), switchLog...)
		mu.Unlock()
		if len(deferLog) < 2 || deferLog[0] != "Node-US-01" || deferLog[len(deferLog)-1] != "🌐 国外流量" {
			t.Fatalf("expected defer reset of cubex-probe-slot even on ctx cancellation, got %v", deferLog)
		}
	})

	t.Run("cold_start_0_nodes_skips_proxy_check_and_sub_add_returns_error_hint", func(t *testing.T) {
		tmpDir := t.TempDir()
		ir := schema.NewDefaultIR() // 0 proxy nodes, no running core
		engMgr := engine.NewManager(tmpDir, ir)
		defer engMgr.Stop()

		srv := &Server{
			workDir:      tmpDir,
			engMgr:       engMgr,
			logBuffer:    NewRingLogBuffer(20),
			delayCache:   make(map[string]delayCacheEntry),
			delaySFGroup: make(map[string]*delayFlightCall),
			stopCh:       make(chan struct{}),
		}
		defer srv.Close()

		if _, ready := srv.resolveReadyLocalMixedProxy(t.Context()); ready {
			t.Fatalf("expected resolveReadyLocalMixedProxy=false when 0 nodes and core not running")
		}

		subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer subSrv.Close()

		body := `{"name":"TestSub","url":"` + subSrv.URL + `/sub?token=secret123"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sub/add", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.handleSubAdd(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out["status"] != "error" || out["http_status"] != float64(401) || strings.TrimSpace(out["error_hint"].(string)) == "" {
			t.Fatalf("expected handleSubAdd to return 401 and non-empty plain-Chinese error_hint, got %+v", out)
		}
		if strings.Contains(rec.Body.String(), "secret123") {
			t.Fatalf("response leaked subscription token: %s", rec.Body.String())
		}
	})
}
