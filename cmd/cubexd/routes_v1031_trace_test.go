package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1031_EngineConnectionsAndRuleTrace(t *testing.T) {
	var seenAuth string
	mockClash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/connections" {
			http.NotFound(w, r)
			return
		}
		conns := make([]map[string]any, 0, 120)
		for i := 0; i < 120; i++ {
			host := fmt.Sprintf("host-%d.example.org", i)
			dstIP := "198.18.0.5"
			payload := "other"
			if i == 3 {
				host = "api.github.com"
				dstIP = "198.18.1.9"
				payload = "github"
			}
			conns = append(conns, map[string]any{
				"id":          fmt.Sprintf("c-%d", i),
				"metadata":    map[string]any{"network": "tcp", "sourceIP": "192.0.2.10", "destinationIP": dstIP, "destinationPort": "443", "host": host},
				"upload":      100,
				"download":    200,
				"start":       "2026-12-24T00:00:00Z",
				"chains":      []string{"HK-01", "Proxy"},
				"rule":        "RuleSet",
				"rulePayload": payload,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"connections": conns})
	}))
	defer mockClash.Close()

	portStr := mockClash.URL[strings.LastIndex(mockClash.URL, ":")+1:]
	port, _ := strconv.Atoi(portStr)

	ir := schema.NewDefaultIR()
	ir.Network.ClashAPIPort = port
	ir.Network.ClashSecret = "super-secret-token"
	ir.UserOverrides = &schema.UserOverrideRules{
		ForceDirectDomains: []string{"direct.test.org"},
		ForceProxyDomains:  []string{"proxy.test.org"},
		ForceRejectDomains: []string{"block.test.org"},
	}

	tmpDir := t.TempDir()
	engMgr := engine.NewManager(tmpDir, ir)
	srv := &Server{
		engMgr:          engMgr,
		httpClient:      mockClash.Client(),
		userOverrideMgr: compiler.NewUserOverrideManager(tmpDir),
		adblockMgr:      adblock.NewManager(mockClash.URL),
		logBuffer:       NewRingLogBuffer(32),
	}

	// 1. GET /api/v1/engine/connections: Bearer auth + cap 100
	rec := httptest.NewRecorder()
	srv.handleEngineConnections(rec, httptest.NewRequest(http.MethodGet, "/api/v1/engine/connections?limit=500", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("connections status=%d, want 200", rec.Code)
	}
	if seenAuth != "Bearer super-secret-token" {
		t.Fatalf("expected Bearer auth header, got %q", seenAuth)
	}
	if strings.Contains(rec.Body.String(), "super-secret-token") {
		t.Fatalf("response must never leak ClashSecret")
	}
	var connResp struct {
		OK          bool             `json:"ok"`
		Total       int              `json:"total"`
		Count       int              `json:"count"`
		Connections []engineConnItem `json:"connections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &connResp); err != nil {
		t.Fatal(err)
	}
	if !connResp.OK || connResp.Total != 120 || connResp.Count != 100 || !connResp.Connections[0].IsFakeIP {
		t.Fatalf("unexpected connections response: ok=%v total=%d count=%d", connResp.OK, connResp.Total, connResp.Count)
	}

	// 2. Keyword filter
	recQ := httptest.NewRecorder()
	srv.handleEngineConnections(recQ, httptest.NewRequest(http.MethodGet, "/api/v1/engine/connections?q=github", nil))
	var connQ struct {
		Count       int              `json:"count"`
		Connections []engineConnItem `json:"connections"`
	}
	_ = json.Unmarshal(recQ.Body.Bytes(), &connQ)
	if connQ.Count != 1 || connQ.Connections[0].Host != "api.github.com" {
		t.Fatalf("expected 1 filtered github connection, got %+v", connQ)
	}

	// 3. POST /api/v1/rules/trace: honest core_ruleset vs DDNS vs overrides vs injection rejection
	cases := []struct {
		target     string
		wantCode   int
		wantSource string
		wantDNS    string
		wantOut    string
	}{
		{"direct.test.org", 200, "user_override", "real-ip", "DIRECT"},
		{"proxy.test.org", 200, "user_override", "fake-ip", "PROXIES"},
		{"block.test.org", 200, "user_override", "fake-ip", "REJECT"},
		{"home.duckdns.org", 200, "core_ruleset", "real-ip", "由内核规则集决定"},
		{"api.github.com", 200, "core_ruleset", "fake-ip", "由内核规则集决定"},
		{"bad.com,DIRECT\nMATCH,DIRECT", 400, "", "", ""},
		{"bad domain.com", 400, "", "", ""},
	}
	for _, tc := range cases {
		body, _ := json.Marshal(map[string]string{"target": tc.target})
		rr := httptest.NewRecorder()
		srv.handleRulesTrace(rr, httptest.NewRequest(http.MethodPost, "/api/v1/rules/trace", bytes.NewReader(body)))
		if rr.Code != tc.wantCode {
			t.Fatalf("trace(%q) code=%d, want %d body=%s", tc.target, rr.Code, tc.wantCode, rr.Body.String())
		}
		if tc.wantCode != 200 {
			continue
		}
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		if out["match_source"] != tc.wantSource || out["dns_mode"] != tc.wantDNS || out["outbound"] != tc.wantOut {
			t.Fatalf("trace(%q) got source=%v dns=%v out=%v, want %s/%s/%s", tc.target, out["match_source"], out["dns_mode"], out["outbound"], tc.wantSource, tc.wantDNS, tc.wantOut)
		}
		if tc.target == "api.github.com" && out["live_match"] == nil {
			t.Fatalf("expected live_match for api.github.com")
		}
	}

	// 4. Injection rejection on override-target and adblock whitelist add
	badBody, _ := json.Marshal(map[string]string{"target": "evil.com,DIRECT", "outbound": "DIRECT"})
	r1 := httptest.NewRecorder()
	srv.handleRuleOverrideTarget(r1, httptest.NewRequest(http.MethodPost, "/api/v1/rules/override-target", bytes.NewReader(badBody)))
	if r1.Code != http.StatusBadRequest {
		t.Fatalf("handleRuleOverrideTarget injection code=%d, want 400", r1.Code)
	}

	badAd, _ := json.Marshal(map[string]string{"domain": "evil.com\nfoo"})
	r2 := httptest.NewRecorder()
	srv.handleAdblockWhitelistAdd(r2, httptest.NewRequest(http.MethodPost, "/api/v1/adblock/whitelist/add", bytes.NewReader(badAd)))
	if r2.Code != http.StatusBadRequest {
		t.Fatalf("handleAdblockWhitelistAdd injection code=%d, want 400", r2.Code)
	}
}
