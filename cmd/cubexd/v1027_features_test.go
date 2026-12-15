package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1027_ThreeLightProbe_UAAnd403FallbackAndAllFail(t *testing.T) {
	var seenUA atomic.Value
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA.Store(r.UserAgent())
		if strings.Contains(r.RequestURI, "cf-403") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if strings.Contains(r.RequestURI, "gstatic-204") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxySrv.Close()

	// 1. Primary 403 -> Secondary 204 => OK with noise-reduction notice
	res := probeProxyTargetsCtx(context.Background(), proxySrv.Listener.Addr().String(), []string{
		"http://cf-403.example/generate_204",
		"http://gstatic-204.example/generate_204",
	}, 2*time.Second)
	if !res.OK || !strings.Contains(res.Detail, "403") || !strings.Contains(res.Detail, "不影响常规访问") {
		t.Fatalf("expected 403 fallback to succeed cleanly, got %+v", res)
	}
	if ua, _ := seenUA.Load().(string); !strings.Contains(ua, "Mozilla/5.0") {
		t.Fatalf("expected realistic browser User-Agent header, got %q", ua)
	}

	// 2. All probes 403 => honest failure report
	resAllFail := probeProxyTargetsCtx(context.Background(), proxySrv.Listener.Addr().String(), []string{
		"http://cf-403.example/generate_204",
		"http://other-403.example/generate_204",
	}, 2*time.Second)
	if resAllFail.OK || !strings.Contains(resAllFail.Detail, "HTTP 403") {
		t.Fatalf("expected all-403 to report failure, got %+v", resAllFail)
	}

	// 3. Diagnosis text contains zero forbidden sensitive terms
	tr, diag := buildThreeLightDiagnosis(7890, schema.EngineMihomo, "198.18.0.0/16",
		threeLightConnResult{OK: true}, threeLightDNSResult{OK: true},
		diagnostics.TransparentForwardStatus{OK: false, AsymmetricRisk: true, Reasons: []string{"mock risk"}}, false)
	if strings.Contains(diag, "翻墙") || strings.Contains(tr.Detail, "翻墙") {
		t.Fatalf("diagnosis still contains forbidden word: %q", diag)
	}
}

func TestV1027_PreserveHostDHCP_PreviewConfigAndROSNoOverwrite(t *testing.T) {
	tmp := t.TempDir()
	ir := schema.NewDefaultIR()
	mgr := engine.NewManager(tmp, ir)

	var rosDnsWrites atomic.Int32
	var rosDhcpWrites atomic.Int32
	rosSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/rest")
		switch {
		case p == "/system/resource":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"version": "7.25.3"}})
		case p == "/ip/dns" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"servers": "223.5.5.5"})
		case strings.HasPrefix(p, "/ip/dns/set"):
			rosDnsWrites.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{})
		case strings.HasPrefix(p, "/ip/dhcp-server/network"):
			if r.Method == http.MethodPatch || r.Method == http.MethodPut || r.Method == http.MethodPost {
				rosDhcpWrites.Add(1)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{".id": "*1", "address": "192.168.10.0/24", "gateway": "192.168.10.1", "dns-server": "223.5.5.5"}})
		default:
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		}
	}))
	defer rosSrv.Close()

	hostMgr := host.NewManager(tmp)
	rosMgr := ros.NewManager(tmp)
	srv := &Server{engMgr: mgr, hostMgr: hostMgr, rosMgr: rosMgr}

	cfgPayload, _ := json.Marshal(host.HostConfig{
		Enabled:          true,
		Host:             "192.168.10.1",
		Port:             80,
		User:             "admin",
		Password:         "secret",
		PlatformType:     "routeros",
		PreserveHostDHCP: true,
	})
	recCfg := httptest.NewRecorder()
	srv.handleHostConfig(recCfg, httptest.NewRequest(http.MethodPost, "/api/v1/host/config", bytes.NewReader(cfgPayload)))
	if recCfg.Code != http.StatusOK {
		t.Fatalf("handleHostConfig status=%d", recCfg.Code)
	}

	recPrev := httptest.NewRecorder()
	srv.handleHostPreview(recPrev, httptest.NewRequest(http.MethodGet, "/api/v1/host/preview", nil))
	var prev map[string]any
	_ = json.Unmarshal(recPrev.Body.Bytes(), &prev)
	if ph, _ := prev["preserve_host_dhcp"].(bool); !ph {
		t.Fatalf("expected handleHostPreview preserve_host_dhcp=true, got %+v", prev)
	}
	itemsJSON, _ := json.Marshal(prev["items"])
	if !strings.Contains(string(itemsJSON), "跳过修改主路由 DHCP") {
		t.Fatalf("expected preview items to mention skipping DHCP modification, got %s", itemsJSON)
	}

	// Verify ROS PreserveHostDHCP avoids touching /ip/dns/set and /ip/dhcp-server/network on RemoveBypass
	addrParts := strings.Split(strings.TrimPrefix(rosSrv.URL, "https://"), ":")
	_ = rosMgr.SaveConfig(map[string]any{
		"host":               addrParts[0],
		"port":               addrParts[1],
		"user":               "admin",
		"password":           "secret",
		"preserve_host_dhcp": true,
	})
	logs, err := rosMgr.RemoveBypass("192.168.10.2", "114.114.114.114")
	if err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	if rosDnsWrites.Load() != 0 || rosDhcpWrites.Load() != 0 {
		t.Fatalf("expected 0 DNS/DHCP writes on ROS RemoveBypass with PreserveHostDHCP=true, got dns=%d dhcp=%d logs=%v",
			rosDnsWrites.Load(), rosDhcpWrites.Load(), logs)
	}
}

func TestV1027_DeviceBoundNodeDisabledOrMissingFallbackBothCores(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "JP-01", Type: "ss", Server: "198.51.100.1", Port: 443, Password: "p", Cipher: "aes-128-gcm"},
		{Name: "HK-Disabled", Type: "ss", Server: "198.51.100.2", Port: 443, Password: "p", Cipher: "aes-128-gcm", Disabled: true},
	}
	schema.SyncAllStrategyGroups(ir)
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.90.11", Mode: "node", BoundNode: "HK-Disabled"},
		{IP: "192.168.90.12", Mode: "node", BoundNode: "Removed-Node"},
	}

	miYAML, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	if strings.Contains(string(miYAML), "HK-Disabled") || strings.Contains(string(miYAML), "Removed-Node") {
		t.Fatalf("Mihomo output still contains disabled/removed BoundNode:\n%s", string(miYAML))
	}

	sbJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	if strings.Contains(string(sbJSON), "HK-Disabled") || strings.Contains(string(sbJSON), "Removed-Node") {
		t.Fatalf("sing-box output still contains disabled/removed BoundNode:\n%s", string(sbJSON))
	}
}

func TestV1027_DeviceBoundNodeAllProxiesDisabledOrDroppedFallback(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "[Sub] Only-Disabled", Type: "ss", Server: "198.51.100.2", Port: 443, Password: "p", Cipher: "aes-128-gcm", Disabled: true},
	}
	schema.SyncAllStrategyGroups(ir)
	ir.DevicePolicies = []schema.DevicePolicy{
		{IP: "192.168.90.20", Mode: "node", BoundNode: "Only-Disabled"},
	}

	miYAML, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	if strings.Contains(string(miYAML), "Only-Disabled") {
		t.Fatalf("Mihomo output leaked unprefixed disabled node when all proxies disabled:\n%s", string(miYAML))
	}

	sbJSON, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingBox failed: %v", err)
	}
	if strings.Contains(string(sbJSON), "Only-Disabled") {
		t.Fatalf("sing-box output leaked unprefixed disabled node when all proxies disabled:\n%s", string(sbJSON))
	}
}
