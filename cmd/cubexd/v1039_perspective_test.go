package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1039_IPPerspectiveNoFakeFields(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "香港原生住宅专线-01", Type: "vless", Server: "hk.example.com", Port: 443, UUID: "11111111-1111-1111-1111-111111111111"},
		{Name: "落地节点-01", Type: "vless", Server: "land.example.com", Port: 443, UUID: "22222222-2222-2222-2222-222222222222", DialerProxy: "香港原生住宅专线-01"},
	}
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.0.2.50", Mode: "node", BoundNode: "落地节点-01"},
	}
	engMgr := engine.NewManager(t.TempDir(), ir)

	srv := &Server{
		engMgr:         engMgr,
		triangleEngine: probe.NewTriangleEngine(0.40, 0.30, 0.30),
	}

	// Ensure clean cache for this test node
	ipPerspectiveMu.Lock()
	delete(ipPerspectiveCache, "香港原生住宅专线-01")
	ipPerspectiveMu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/config/proxies/ip-perspective?node=%E9%A6%99%E6%B8%AF%E5%8E%9F%E7%94%9F%E4%BD%8F%E5%AE%85%E4%B8%93%E7%BA%BF-01", nil)
	rec := httptest.NewRecorder()
	srv.handleProxyIPPerspective(rec, req)

	body := rec.Body.String()
	for _, fake := range []string{"HKBN", "AS9269", "AS13335", "原生住宅IP", "流媒体全解锁", "Tier-1"} {
		if strings.Contains(body, fake) {
			t.Fatalf("handleProxyIPPerspective leaked fake hardcoded string %q: %s", fake, body)
		}
	}

	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	q3, _ := out["quadrant_3_asn"].(map[string]any)
	q4, _ := out["quadrant_4_cleanliness"].(map[string]any)
	if q3["region"] != "未探测" || q3["asn"] != "未探测" || q3["isp"] != "未探测" {
		t.Fatalf("expected honest 未探测 in q3, got %+v", q3)
	}
	if q4["fraud_score"] != nil || q4["ip_type"] != "未探测" {
		t.Fatalf("expected nil fraud_score and 未探测 ip_type in q4, got %+v", q4)
	}

	protected := collectProtectedProxyNames(ir)
	if !protected["香港原生住宅专线-01"] || !protected["落地节点-01"] {
		t.Fatalf("expected both relay and landing nodes protected, got %+v", protected)
	}
}
