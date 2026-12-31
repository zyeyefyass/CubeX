package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1036_ExtractChainEndpoints(t *testing.T) {
	leaf, top := extractChainEndpoints([]string{"leaf-direct", "mid-group", "top-group"})
	if leaf != "leaf-direct" || top != "top-group" {
		t.Fatalf("got leaf=%q top=%q, want leaf-direct/top-group", leaf, top)
	}
	leaf1, top1 := extractChainEndpoints([]string{"DIRECT"})
	if leaf1 != "DIRECT" || top1 != "DIRECT" {
		t.Fatalf("single element mismatch: %q/%q", leaf1, top1)
	}
	leaf0, top0 := extractChainEndpoints(nil)
	if leaf0 != "" || top0 != "" {
		t.Fatalf("empty mismatch: %q/%q", leaf0, top0)
	}
}

func TestV1036_ExtractSafeRuleSuffix(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantExc bool
	}{
		{"api.github.com", "github.com", false},
		{"a.b.co.uk", "b.co.uk", false},
		{"sub.service.com.cn", "service.com.cn", false},
		{"d1234.cloudfront.net", "d1234.cloudfront.net", false},
		{"cloudfront.net", "cloudfront.net", true},
		{"cdn.jsdelivr.net", "cdn.jsdelivr.net", true},
		{"com.cn", "com.cn", true},
		{"com", "com", true},
		{"1.1.1.1", "1.1.1.1", true},
	}
	for _, tc := range cases {
		got, exc := extractSafeRuleSuffix(tc.in)
		if got != tc.want || exc != tc.wantExc {
			t.Errorf("extractSafeRuleSuffix(%q) = (%q, %v), want (%q, %v)", tc.in, got, exc, tc.want, tc.wantExc)
		}
	}
}

func TestV1036_SessionTraceDedupCapAndRiskSplit(t *testing.T) {
	srv := &Server{stopCh: make(chan struct{})}
	sess := &activeTraceSession{
		active:      true,
		srcIP:       "192.0.2.10",
		durationSec: 30,
		startedAt:   time.Now(),
		expiresAt:   time.Now().Add(30 * time.Second),
		seenConnIDs: make(map[string]struct{}),
		domains:     make(map[string]*sessionDomainEntry),
	}

	batch := []engineConnItem{
		{ID: "c1", SrcIP: "192.0.2.10", Host: "chatgpt.com", TopGroup: "AI 专线", LeafNode: "US-01"},
		{ID: "c1", SrcIP: "192.0.2.10", Host: "chatgpt.com", TopGroup: "AI 专线", LeafNode: "US-01"}, // duplicate ID ignored
		{ID: "c2", SrcIP: "192.0.2.10", Host: "challenges.cloudflare.com", TopGroup: "DIRECT", LeafNode: "DIRECT"},
		{ID: "c3", SrcIP: "192.0.2.99", Host: "other-device.example", TopGroup: "DIRECT", LeafNode: "DIRECT"}, // filtered out
	}
	srv.recordSessionSnapshot(sess, batch)

	payload := buildSessionSnapshotPayload(sess, time.Now())
	if payload["domain_count"].(int) != 2 {
		t.Fatalf("expected 2 domains, got %v", payload["domain_count"])
	}
	if payload["total_seen"].(int) != 2 {
		t.Fatalf("expected total_seen=2 after dedup, got %v", payload["total_seen"])
	}
	splits := payload["risk_splits"].([]sessionRiskSplit)
	if len(splits) == 0 {
		t.Fatalf("expected AI + Turnstile cross-exit risk split alert")
	}

	// Verify 256-domain memory cap
	many := make([]engineConnItem, 0, 300)
	for i := 0; i < 300; i++ {
		many = append(many, engineConnItem{
			ID:       fmt.Sprintf("cap-%d", i),
			SrcIP:    "192.0.2.10",
			Host:     fmt.Sprintf("h%d.example.org", i),
			TopGroup: "DIRECT",
			LeafNode: "DIRECT",
		})
	}
	srv.recordSessionSnapshot(sess, many)
	capPayload := buildSessionSnapshotPayload(sess, time.Now())
	if capPayload["domain_count"].(int) > sessionMaxDomains {
		t.Fatalf("domain_count exceeded cap %d: got %v", sessionMaxDomains, capPayload["domain_count"])
	}
	if !capPayload["truncated"].(bool) {
		t.Fatalf("expected truncated=true after exceeding 256 domains")
	}
}

func TestV1036_ParseCloudflareTraceAndExitCheckGuards(t *testing.T) {
	ip, loc, colo := parseCloudflareTrace("fl=123\nip=203.0.113.5\nloc=sg\ncolo=sin\n")
	if ip != "203.0.113.5" || loc != "SG" || colo != "SIN" {
		t.Fatalf("unexpected trace parse: ip=%q loc=%q colo=%q", ip, loc, colo)
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "loopback-bad", Type: "vless", Server: "127.0.0.1", Port: 443},
	}
	mgr := engine.NewManager(t.TempDir(), ir)
	srv := &Server{engMgr: mgr, stopCh: make(chan struct{})}

	// Unsaved node returns prompt
	rec1 := httptest.NewRecorder()
	srv.handleNodeExitQuickCheck(rec1, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/test-exit", bytes.NewBufferString(`{"name":"unsaved-node"}`)))
	if rec1.Code != http.StatusNotFound || !strings.Contains(rec1.Body.String(), "请先保存节点后再测试") {
		t.Fatalf("unsaved node check failed: code=%d body=%s", rec1.Code, rec1.Body.String())
	}

	// Loopback node rejected by SSRF guard
	rec2 := httptest.NewRecorder()
	srv.handleNodeExitQuickCheck(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/config/subscriptions/node/test-exit", bytes.NewBufferString(`{"name":"loopback-bad"}`)))
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 SSRF guard for loopback server, got %d body=%s", rec2.Code, rec2.Body.String())
	}

	// VmRSS snapshot returns no fake fallback (36.5/28.5/18.2/15.5)
	appRSS, coreRSS, total := srv.getLiveMemoryMetrics()
	for _, fake := range []float64{36.5, 28.5, 18.2, 15.5} {
		if coreRSS == fake || appRSS == fake {
			t.Fatalf("fake fallback memory detected: app=%v core=%v total=%v", appRSS, coreRSS, total)
		}
	}
	_ = json.Valid
}
