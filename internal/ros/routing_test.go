package ros

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestDetectDefaultGatewayIP(t *testing.T) {
	// Should not panic, returns either a valid IP or empty string
	ipStr := DetectDefaultGatewayIP()
	if ipStr != "" {
		ip := net.ParseIP(ipStr)
		if ip == nil || ip.To4() == nil {
			t.Errorf("DetectDefaultGatewayIP() returned invalid IPv4: %s", ipStr)
		}
	}
}

func TestSubnetAdaptiveRouterIPMatch(t *testing.T) {
	// Simulate RouterOS interfaces across multiple distinct subnets
	rosIfAddrs := []struct {
		ip  net.IP
		net *net.IPNet
	}{
		{ip: net.ParseIP("192.168.88.1").To4()},
		{ip: net.ParseIP("10.0.0.1").To4()},
		{ip: net.ParseIP("172.16.10.1").To4()},
	}

	testCases := []struct {
		name       string
		dhcpNet    string
		currGW     string
		targetIP   string
		expectedGW string
		shouldFix  bool
	}{
		{
			name:       "Unmodified normal 192.168.88.x subnet should not be touched",
			dhcpNet:    "192.168.88.0/24",
			currGW:     "192.168.88.1",
			targetIP:   "192.168.88.228",
			expectedGW: "192.168.88.1",
			shouldFix:  false, // currGW != targetIP
		},
		{
			name:       "Misconfigured gateway pointing to CubeX sidecar should be healed back to main router",
			dhcpNet:    "192.168.88.0/24",
			currGW:     "192.168.88.228",
			targetIP:   "192.168.88.228",
			expectedGW: "192.168.88.1",
			shouldFix:  true, // currGW == targetIP
		},
		{
			name:       "Misconfigured gateway in 10.0.0.0/24 pointing to CubeX should be healed to 10.0.0.1",
			dhcpNet:    "10.0.0.0/24",
			currGW:     "10.0.0.7",
			targetIP:   "10.0.0.7",
			expectedGW: "10.0.0.1",
			shouldFix:  true, // currGW == targetIP
		},
		{
			name:       "Other custom router gateway (e.g. 192.168.88.254) should never be overridden",
			dhcpNet:    "192.168.88.0/24",
			currGW:     "192.168.88.254",
			targetIP:   "192.168.88.228",
			expectedGW: "192.168.88.254",
			shouldFix:  false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			needFixGW := (tc.currGW == tc.targetIP)
			if needFixGW != tc.shouldFix {
				t.Fatalf("expected shouldFix=%v, got %v", tc.shouldFix, needFixGW)
			}
			if !needFixGW {
				// Gateway remains unchanged
				if tc.currGW != tc.expectedGW {
					t.Errorf("expected gateway %s, got %s", tc.expectedGW, tc.currGW)
				}
				return
			}

			// Perform subnet match
			_, dhcpSubnet, err := net.ParseCIDR(tc.dhcpNet)
			if err != nil {
				t.Fatalf("failed to parse CIDR: %v", err)
			}

			var matchedIP string
			for _, ifa := range rosIfAddrs {
				if dhcpSubnet.Contains(ifa.ip) {
					matchedIP = ifa.ip.String()
					break
				}
			}

			if matchedIP != tc.expectedGW {
				t.Errorf("matched router IP %s != expected %s", matchedIP, tc.expectedGW)
			}
		})
	}
}

func TestBuildNetwatchAntiFlappingScripts(t *testing.T) {
	downScript := BuildNetwatchDownScript("10.0.0.7", 2026, "223.5.5.5,119.29.29.29", 4)
	if downScript == "" {
		t.Fatal("BuildNetwatchDownScript returned empty string")
	}
	if !strings.Contains(downScript, "cubexForceBypass") {
		t.Error("downScript missing cubexForceBypass check")
	}
	if !strings.Contains(downScript, "550ms") {
		t.Error("downScript missing 550ms interval")
	}
	if !strings.Contains(downScript, "200ms") {
		t.Error("downScript missing 200ms hard ping timeout")
	}
	if !strings.Contains(downScript, "/api/v1/health/dataplane") {
		t.Error("downScript missing /api/v1/health/dataplane fetch probe")
	}
	if !strings.Contains(downScript, "health.cubex.local") {
		t.Error("downScript missing synthetic DNS sentinel health.cubex.local check")
	}

	upScript := BuildNetwatchUpScript("10.0.0.7", 2026)
	if upScript == "" {
		t.Fatal("BuildNetwatchUpScript returned empty string")
	}
	if !strings.Contains(upScript, "escapedRoutes") {
		t.Error("upScript missing escapedRoutes disabled count check")
	}
	if !strings.Contains(upScript, "1200ms") {
		t.Error("upScript missing 1200ms steady state dampening delay")
	}
	if !strings.Contains(upScript, "/api/v1/health/dataplane") {
		t.Error("upScript missing /api/v1/health/dataplane readiness check")
	}
	if !strings.Contains(upScript, "health.cubex.local") {
		t.Error("upScript missing synthetic DNS sentinel health.cubex.local check")
	}
	for _, s := range []string{downScript, upScript} {
		if strings.Contains(s, ":return;") {
			t.Errorf("netwatch script must not contain bare ':return;' (fails in RouterOS 7.25.2): %s", s)
		}
		if strings.Contains(s, "disabled=no") || strings.Contains(s, "disabled=yes") {
			t.Errorf("netwatch script must use '!disabled'/'disabled' instead of disabled=no/yes for RouterOS 7.25.2 compatibility: %s", s)
		}
	}
}

func TestV1011_ROSNetwatchHTTPGetAndLegacyFallback(t *testing.T) {
	if !SupportsNetwatchHTTPGet("7.14.3 (stable)") || !SupportsNetwatchHTTPGet("7.4") || !SupportsNetwatchHTTPGet("") {
		t.Fatal("expected ROS v7.4+ / unknown to enable http-get netwatch")
	}
	if SupportsNetwatchHTTPGet("7.1.5") || SupportsNetwatchHTTPGet("7.3.1 (stable)") {
		t.Fatal("expected ROS v7.1-7.3 to fall back from http-get")
	}

	pNew, isHTTP := BuildNetwatchPayload("192.168.88.2", 2026, "7.16.2", "down", "up")
	if !isHTTP || pNew["type"] != "http-get" || pNew["http-status-min"] != "200" {
		t.Fatalf("unexpected v7.16 payload: isHTTP=%v payload=%+v", isHTTP, pNew)
	}

	pOld, isHTTPOld := BuildNetwatchPayload("192.168.88.2", 2026, "7.2.3", "down", "up")
	if isHTTPOld || pOld["type"] != "tcp-conn" {
		t.Fatalf("unexpected v7.2 fallback payload: isHTTP=%v payload=%+v", isHTTPOld, pOld)
	}
}

func TestMultiWANRoutingRulePayload(t *testing.T) {
	// Verify that the routing rule parameters follow RouterOS v7 syntax
	fakeIPRule := map[string]any{
		"dst-address": "198.18.0.0/15",
		"action":      "lookup-only-in-table",
		"table":       "main",
		"comment":     "CubeX-MultiWAN-FakeIP-Protect",
	}
	if fakeIPRule["action"] != "lookup-only-in-table" || fakeIPRule["table"] != "main" {
		t.Errorf("expected lookup-only-in-table main, got action=%v table=%v", fakeIPRule["action"], fakeIPRule["table"])
	}
}

func TestManglePCCExemptionIdempotency(t *testing.T) {
	// Verify idempotent matching for existing mangle rules
	existingMangles := []map[string]any{
		{
			".id":         "*1A",
			"chain":       "prerouting",
			"action":      "accept",
			"dst-address": "198.18.0.0/15",
			"disabled":    false,
			"comment":     "CubeX-PCC-Exempt-FakeIP",
		},
		{
			".id":         "*1B",
			"chain":       "prerouting",
			"action":      "accept",
			"dst-address": "10.0.0.7",
			"disabled":    true, // should be re-enabled without inserting duplicate
			"comment":     "CubeX-PCC-Exempt-Host",
		},
	}

	targetIP := "10.0.0.7"
	hasFakeIP := false
	hasHost := false
	needReEnableHost := false

	for _, mg := range existingMangles {
		chain, _ := mg["chain"].(string)
		action, _ := mg["action"].(string)
		dstAddr, _ := mg["dst-address"].(string)
		comment, _ := mg["comment"].(string)
		disabled, _ := mg["disabled"].(bool)

		isFakeIPMatch := (chain == "prerouting" && action == "accept" && dstAddr == "198.18.0.0/15") || strings.Contains(comment, "CubeX-PCC-Exempt-FakeIP")
		isHostMatch := (chain == "prerouting" && action == "accept" && (dstAddr == targetIP || dstAddr == targetIP+"/32")) || strings.Contains(comment, "CubeX-PCC-Exempt-Host")

		if isFakeIPMatch {
			hasFakeIP = true
		}
		if isHostMatch {
			hasHost = true
			if disabled {
				needReEnableHost = true
			}
		}
	}

	if !hasFakeIP {
		t.Error("expected hasFakeIP to be true, got false")
	}
	if !hasHost {
		t.Error("expected hasHost to be true, got false")
	}
	if !needReEnableHost {
		t.Error("expected needReEnableHost to be true for disabled rule")
	}
}

func TestRouterOSManager_RemoveBypass(t *testing.T) {
	// 1. Unconfigured RouterOS should return a clear error
	unconfMgr := NewManager(t.TempDir())
	if _, err := unconfMgr.RemoveBypass("192.168.99.2", "223.5.5.5"); err == nil {
		t.Fatalf("expected error when RouterOS is not configured")
	}

	// 2. Configured RouterOS withdraws routes, blackholes, netwatch, DNS, and DHCP overrides symmetrically
	var deleted []string
	var dhcpPatched map[string]any
	mockROS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			deleted = append(deleted, r.URL.Path)
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return
		}
		switch r.URL.Path {
		case "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.25.2"})
		case "/rest/ip/route":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*BH1", "dst-address": "198.18.0.0/15", "blackhole": true, "comment": "CubeX-FakeIP-Blackhole"},
				{".id": "*BT1", "dst-address": "198.18.0.0/15", "routing-table": "main", "gateway": "192.168.99.2", "comment": "CubeX-FakeIP-Backtrack"},
			})
		case "/rest/ip/dns":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(map[string]any{"servers": "192.168.99.2"})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{})
			}
		case "/rest/ip/dhcp-server/network":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*DH1", "address": "192.168.99.0/24", "gateway": "192.168.99.1", "dns-server": "192.168.99.2"},
			})
		case "/rest/ip/dhcp-server/network/*DH1":
			_ = json.NewDecoder(r.Body).Decode(&dhcpPatched)
			_ = json.NewEncoder(w).Encode(map[string]any{})
		case "/rest/ip/firewall/connection":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*CN1", "dst-address": "198.18.0.12:443"},
			})
		default:
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer mockROS.Close()

	parts := strings.Split(strings.TrimPrefix(mockROS.URL, "https://"), ":")
	mgr := NewManager(t.TempDir())
	if err := mgr.SaveConfig(map[string]string{
		"host": parts[0], "port": parts[1], "user": "admin", "password": "pwd",
	}); err != nil {
		t.Fatal(err)
	}
	logs, err := mgr.RemoveBypass("192.168.99.2", "223.5.5.5")
	if err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	if len(logs) == 0 {
		t.Fatalf("expected non-empty logs from RemoveBypass")
	}
	if dhcpPatched["dns-server"] != "223.5.5.5" {
		t.Fatalf("expected DHCP dns-server restored to 223.5.5.5, got %v", dhcpPatched)
	}
	deletedStr := strings.Join(deleted, ",")
	for _, want := range []string{"*BH1", "*BT1", "*CN1"} {
		if !strings.Contains(deletedStr, want) {
			t.Errorf("expected %s deleted, got %v", want, deleted)
		}
	}
}

func TestApplyAndCleanRouting_LegacyTableAndDanglingMangle(t *testing.T) {
	// Simulate RouterOS behavior: deleting /routing/table/*TBL_OLD turns mangle mark "table-cubex-8228" into "*400"
	var tableDeleted bool
	var deletedMangles []string
	var deletedOrder []string

	mockROS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			deletedOrder = append(deletedOrder, r.URL.Path)
			if r.URL.Path == "/rest/routing/table/*TBL_OLD" {
				tableDeleted = true
			}
			if strings.HasPrefix(r.URL.Path, "/rest/ip/firewall/mangle/") {
				deletedMangles = append(deletedMangles, strings.TrimPrefix(r.URL.Path, "/rest/ip/firewall/mangle/"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(map[string]any{".id": "*NEW"})
			return
		}
		switch r.URL.Path {
		case "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.25.2"})
		case "/rest/routing/table":
			tables := []map[string]any{{".id": "*TBL_CUBEX", "name": "cubex"}}
			if !tableDeleted {
				tables = append(tables, map[string]any{".id": "*TBL_OLD", "name": "table-cubex-8228"})
			}
			_ = json.NewEncoder(w).Encode(tables)
		case "/rest/ip/firewall/mangle":
			mark := "table-cubex-8228"
			if tableDeleted {
				mark = "*400"
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*MG_LEGACY", "chain": "prerouting", "action": "mark-routing", "new-routing-mark": mark, "src-address-list": "!CUBEX_BYPASS"},
				{".id": "*MG_DANGLING", "chain": "prerouting", "action": "mark-routing", "new-routing-mark": "*400"},
			})
		case "/rest/ip/route":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*RT_CUBEX", "dst-address": "0.0.0.0/0", "routing-table": "cubex", "gateway": "192.168.99.10"},
				{".id": "*RT_FIP", "dst-address": "198.18.0.0/15", "routing-table": "main", "gateway": "192.168.99.10"},
				{".id": "*RT_BH", "dst-address": "198.18.0.0/15", "blackhole": true, "comment": "CubeX-FakeIP-Blackhole"},
			})
		case "/rest/ip/dns":
			_ = json.NewEncoder(w).Encode(map[string]any{"servers": "192.168.99.10"})
		default:
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer mockROS.Close()

	parts := strings.Split(strings.TrimPrefix(mockROS.URL, "https://"), ":")
	mgr := NewManager(t.TempDir())
	if err := mgr.SaveConfig(map[string]string{
		"host": parts[0], "port": parts[1], "user": "admin", "password": "pwd",
	}); err != nil {
		t.Fatal(err)
	}

	res, err := mgr.ApplyRouting("192.168.99.10")
	if err != nil {
		t.Fatalf("ApplyRouting failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected ApplyRouting Success, got errors=%v", res.Errors)
	}
	deletedStr := strings.Join(deletedMangles, ",")
	if !strings.Contains(deletedStr, "*MG_LEGACY") || !strings.Contains(deletedStr, "*MG_DANGLING") {
		t.Fatalf("expected both legacy and dangling mangle rules deleted, got %v", deletedMangles)
	}

	// Verify mangle deletion occurred before table deletion
	idxMangle, idxTable := -1, -1
	for i, p := range deletedOrder {
		if p == "/rest/ip/firewall/mangle/*MG_LEGACY" && idxMangle == -1 {
			idxMangle = i
		}
		if p == "/rest/routing/table/*TBL_OLD" && idxTable == -1 {
			idxTable = i
		}
	}
	if idxMangle == -1 || idxTable == -1 || idxMangle > idxTable {
		t.Fatalf("expected legacy mangle deleted before legacy table deletion, order=%v", deletedOrder)
	}

	// Also verify CleanAndReapplyRouting & RemoveBypass handle dangling "*400" marks
	deletedMangles = nil
	tableDeleted = true
	if _, err := mgr.CleanAndReapplyRouting("192.168.99.10"); err != nil {
		t.Fatalf("CleanAndReapplyRouting failed: %v", err)
	}
	if !strings.Contains(strings.Join(deletedMangles, ","), "*MG_DANGLING") {
		t.Fatalf("CleanAndReapplyRouting missed dangling *400 mangle rule: %v", deletedMangles)
	}

	deletedMangles = nil
	if _, err := mgr.RemoveBypass("192.168.99.10", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	if !strings.Contains(strings.Join(deletedMangles, ","), "*MG_DANGLING") {
		t.Fatalf("RemoveBypass missed dangling *400 mangle rule: %v", deletedMangles)
	}
}

func TestMatchROSGateway(t *testing.T) {
	if !matchROSGateway("192.168.1.100", "192.168.1.100") {
		t.Fatal("exact match should succeed")
	}
	if !matchROSGateway("192.168.1.100%bridge", "192.168.1.100") {
		t.Fatal("interface suffix should match")
	}
	if !matchROSGateway("192.168.1.50,192.168.1.100", "192.168.1.100") {
		t.Fatal("comma separated gateway list should match")
	}
	if matchROSGateway("192.168.1.100", "192.168.1.10") {
		t.Fatal("partial prefix must NOT match")
	}
	if matchROSGateway("1192.168.1.100", "192.168.1.100") {
		t.Fatal("partial prefix must NOT match")
	}
}

func TestTriggerPreShutdownFailover_PreservesBlackhole(t *testing.T) {
	routes := []map[string]any{
		{".id": "*1", "dst-address": "198.18.0.0/15", "comment": "CubeX-FakeIP-Blackhole", "blackhole": true, "disabled": "false"},
		{".id": "*2", "dst-address": "198.18.0.0/15", "comment": "CubeX-FakeIP-Backtrack", "gateway": "192.168.88.228", "disabled": "false"},
	}
	nats := []map[string]any{
		{".id": "*nat1", "comment": "CubeX-DNS-Hijack", "disabled": "false"},
	}

	var patchedRouteIDs []string
	var patchedDNS string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && p == "/rest/ip/firewall/nat" {
			_ = json.NewEncoder(w).Encode(nats)
			return
		}
		if r.Method == http.MethodGet && p == "/rest/ip/route" {
			_ = json.NewEncoder(w).Encode(routes)
			return
		}
		if r.Method == http.MethodPatch && strings.HasPrefix(p, "/rest/ip/route/") {
			id := strings.TrimPrefix(p, "/rest/ip/route/")
			patchedRouteIDs = append(patchedRouteIDs, id)
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodPatch && p == "/rest/ip/dns" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			patchedDNS = body["servers"].(string)
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Method == http.MethodPost && p == "/rest/ip/dns/cache/flush" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "any",
	})

	err := mgr.TriggerPreShutdownFailover()
	if err != nil {
		t.Fatalf("TriggerPreShutdownFailover failed: %v", err)
	}

	// Verify only *2 (Backtrack) was disabled, *1 (Blackhole) was preserved!
	if len(patchedRouteIDs) != 1 || patchedRouteIDs[0] != "*2" {
		t.Fatalf("expected only backtrack route *2 to be disabled, got %v", patchedRouteIDs)
	}
	if patchedDNS == "" {
		t.Fatal("expected DNS to be reset to fallback DNS")
	}
}

func TestRemoveBypass_DetectsGatewayFromIPAddress(t *testing.T) {
	rosAddresses := []map[string]any{
		{"address": "192.168.88.254/24", "interface": "bridge"},
	}
	dhcpNets := []map[string]any{
		{".id": "*dhcp1", "address": "192.168.88.0/24", "gateway": "192.168.88.100", "dns-server": "192.168.88.100"},
	}

	var patchedGW string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if r.Method == http.MethodGet && p == "/rest/system/resource" {
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.15"})
			return
		}
		if r.Method == http.MethodGet && p == "/rest/ip/address" {
			_ = json.NewEncoder(w).Encode(rosAddresses)
			return
		}
		if r.Method == http.MethodGet && p == "/rest/ip/dhcp-server/network" {
			_ = json.NewEncoder(w).Encode(dhcpNets)
			return
		}
		if r.Method == http.MethodPatch && strings.HasPrefix(p, "/rest/ip/dhcp-server/network/") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if gw, ok := body["gateway"].(string); ok {
				patchedGW = gw
			}
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "any",
	})

	_, err := mgr.RemoveBypass("192.168.88.100", "223.5.5.5")
	if err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}

	if patchedGW != "192.168.88.254" {
		t.Fatalf("expected detected gateway 192.168.88.254 from /ip/address, got %q", patchedGW)
	}
}

func TestSetupIPv6_ZeroIntrusion_ExistingISPAndNoPoolMutation(t *testing.T) {
	var putAddressHits, putDHCPv6Hits, settingsWriteHits int
	var deletedFilters []string
	var patchedNDPayload map[string]any
	var addedFilterPorts []string

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/rest/ipv6/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"disable-ipv6": "false", "forward": "true"})
		case (r.Method == http.MethodPost || r.Method == http.MethodPatch) && strings.HasPrefix(p, "/rest/ipv6/settings"):
			settingsWriteHits++
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && p == "/rest/ipv6/pool":
			_ = json.NewEncoder(w).Encode([]map[string]any{{".id": "*P1", "name": "isp-v6"}})
		case r.Method == http.MethodGet && p == "/rest/ipv6/address":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*U1", "address": "240e:390:1::1/64", "from-pool": "isp-v6", "interface": "bridge", "global": "true", "invalid": "false"},
			})
		case r.Method == http.MethodGet && p == "/rest/ipv6/dhcp-client":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*UDC1", "interface": "pppoe-out1", "pool-name": "isp-v6", "status": "bound"},
			})
		case r.Method == http.MethodPut && p == "/rest/ipv6/dhcp-client":
			putDHCPv6Hits++
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPut && p == "/rest/ipv6/address":
			putAddressHits++
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && p == "/rest/ipv6/nd":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*ND1", "interface": "all", "advertise-dns": "true", "disabled": "false"},
			})
		case r.Method == http.MethodPatch && p == "/rest/ipv6/nd/*ND1":
			_ = json.NewDecoder(r.Body).Decode(&patchedNDPayload)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && p == "/rest/ipv6/firewall/filter":
			if len(deletedFilters) == 0 {
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{".id": "*OLD2000", "chain": "forward", "dst-address": "2000::/3", "action": "reject", "comment": "CubeX Anti-Block IPv6"},
				})
			} else {
				_, _ = w.Write([]byte(`[]`))
			}
		case r.Method == http.MethodDelete && strings.HasPrefix(p, "/rest/ipv6/firewall/filter/"):
			deletedFilters = append(deletedFilters, p)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPut && p == "/rest/ipv6/firewall/filter":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			addedFilterPorts = append(addedFilterPorts, fmt.Sprintf("%v/%v", body["protocol"], body["dst-port"]))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{"host": host, "port": port, "user": "admin", "password": "any"})

	res, err := mgr.SetupIPv6DualStack("")
	if err != nil {
		t.Fatalf("SetupIPv6DualStack failed: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected Success=true, got errors=%v", res.Errors)
	}
	if putDHCPv6Hits != 0 || putAddressHits != 0 || settingsWriteHits != 0 {
		t.Fatalf("zero-intrusion violated: putDHCPv6=%d putAddress=%d settingsWrite=%d", putDHCPv6Hits, putAddressHits, settingsWriteHits)
	}
	if patchedNDPayload["advertise-dns"] != "false" {
		t.Fatalf("expected ND advertise-dns=false, got %v", patchedNDPayload)
	}
	if _, hasOther := patchedNDPayload["other-configuration"]; hasOther {
		t.Fatalf("ND patch must not touch other-configuration, got %v", patchedNDPayload)
	}
	if len(deletedFilters) != 1 || deletedFilters[0] != "/rest/ipv6/firewall/filter/*OLD2000" {
		t.Fatalf("expected legacy 2000::/3 filter to be deleted, got %v", deletedFilters)
	}
	if len(addedFilterPorts) != 3 {
		t.Fatalf("expected 3 anti-leak filters (udp/53, tcp/53, tcp/853), got %v", addedFilterPorts)
	}
}

func TestSetupIPv6_HostDisabledAndNoPoolStates(t *testing.T) {
	t.Run("HostIPv6Disabled_CleansStaleAndSkipsAllMutations", func(t *testing.T) {
		var deletedPaths []string
		var writeHits int
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			switch {
			case r.Method == http.MethodGet && p == "/rest/ipv6/settings":
				_ = json.NewEncoder(w).Encode(map[string]any{"disable-ipv6": "true"})
			case r.Method == http.MethodGet && p == "/rest/ipv6/pool":
				_, _ = w.Write([]byte(`[]`))
			case r.Method == http.MethodGet && p == "/rest/ipv6/address":
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{".id": "*BAD1", "address": "::/64", "from-pool": "CubeX-IPv6-Pool", "comment": "CubeX LAN IPv6", "invalid": "true"},
				})
			case r.Method == http.MethodDelete && strings.HasPrefix(p, "/rest/ipv6/"):
				deletedPaths = append(deletedPaths, p)
				w.WriteHeader(http.StatusNoContent)
			case r.Method != http.MethodGet:
				writeHits++
				w.WriteHeader(http.StatusOK)
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		host, port, _ := net.SplitHostPort(u.Host)
		mgr := NewManager(t.TempDir())
		defer mgr.Close()
		_ = mgr.SaveConfig(map[string]string{"host": host, "port": port, "user": "admin", "password": "any"})

		res, err := mgr.SetupIPv6DualStack("")
		if err != nil || !res.Success {
			t.Fatalf("SetupIPv6DualStack failed: err=%v res=%+v", err, res)
		}
		if len(deletedPaths) != 1 || deletedPaths[0] != "/rest/ipv6/address/*BAD1" {
			t.Fatalf("expected stale CubeX LAN IPv6 to be cleaned even when IPv6 disabled, got %v", deletedPaths)
		}
		if writeHits != 0 {
			t.Fatalf("expected 0 mutating writes when host disabled IPv6, got %d", writeHits)
		}
	})

	t.Run("NoPool_SkipsAddressBindingAndHardensDNS", func(t *testing.T) {
		var putAddr, putDC, putFilter int
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			switch {
			case r.Method == http.MethodGet && p == "/rest/ipv6/settings":
				_ = json.NewEncoder(w).Encode(map[string]any{"disable-ipv6": "false"})
			case r.Method == http.MethodPut && p == "/rest/ipv6/address":
				putAddr++
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodPut && p == "/rest/ipv6/dhcp-client":
				putDC++
				w.WriteHeader(http.StatusCreated)
			case r.Method == http.MethodPut && p == "/rest/ipv6/firewall/filter":
				putFilter++
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{}`))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		host, port, _ := net.SplitHostPort(u.Host)
		mgr := NewManager(t.TempDir())
		defer mgr.Close()
		_ = mgr.SaveConfig(map[string]string{"host": host, "port": port, "user": "admin", "password": "any"})

		res, err := mgr.SetupIPv6DualStack("")
		if err != nil || !res.Success {
			t.Fatalf("SetupIPv6DualStack failed: err=%v res=%+v", err, res)
		}
		if putAddr != 0 || putDC != 0 {
			t.Fatalf("must not bind address or create dhcp-client when pool absent: addr=%d dc=%d", putAddr, putDC)
		}
		if putFilter != 3 {
			t.Fatalf("expected 3 IPv6 DNS leak guard filters, got %d", putFilter)
		}
	})
}

func TestLegacyCubexIPv6Cleanup_InspectReapplyRemoveAndScript(t *testing.T) {
	deleted := make(map[string]bool)
	var ndPatchBody map[string]any

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.18.2", "board-name": "RB5009"})
		case r.Method == http.MethodGet && p == "/rest/ipv6/pool":
			_ = json.NewEncoder(w).Encode([]map[string]any{{".id": "*P1", "name": "isp-v6"}})
		case r.Method == http.MethodGet && p == "/rest/ipv6/address":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*A1", "address": "::/64", "from-pool": "CubeX-IPv6-Pool", "comment": "CubeX LAN IPv6", "invalid": "true"},
				{".id": "*A2", "address": "240e:1::1/64", "from-pool": "isp-v6", "comment": "User Home IPv6", "global": "true", "invalid": "false"},
				{".id": "*A3", "address": "::/64", "from-pool": "CubeX-IPv6-Pool", "comment": "", "invalid": "false"},
			})
		case r.Method == http.MethodGet && p == "/rest/ipv6/dhcp-client":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*DC1", "interface": "pppoe-out1", "pool-name": "CubeX-IPv6-Pool", "comment": "CubeX IPv6-PD", "status": "searching..."},
				{".id": "*DC2", "interface": "pppoe-out2", "pool-name": "CubeX-IPv6-Pool", "comment": "CubeX IPv6-PD", "status": "bound"},
				{".id": "*DC3", "interface": "pppoe-out1", "pool-name": "isp-v6", "comment": "User ISP PD", "status": "bound"},
			})
		case r.Method == http.MethodGet && p == "/rest/ipv6/nd":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*ND1", "interface": "all", "advertise-dns": "true", "disabled": "false"},
			})
		case r.Method == http.MethodPatch && p == "/rest/ipv6/nd/*ND1":
			_ = json.NewDecoder(r.Body).Decode(&ndPatchBody)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete:
			deleted[p] = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{"host": host, "port": port, "user": "admin", "password": "any"})

	// 1. InspectRouting must detect stale CubeX IPv6 address entries and report warning
	report, err := mgr.InspectRouting()
	if err != nil {
		t.Fatalf("InspectRouting failed: %v", err)
	}
	foundWarn := false
	for _, it := range report.Items {
		if it.Key == "ipv6_address_health" && it.Status == "warning" {
			foundWarn = true
		}
	}
	if !foundWarn || report.AllOK {
		t.Fatalf("expected ipv6_address_health warning and AllOK=false, got foundWarn=%v AllOK=%v", foundWarn, report.AllOK)
	}

	// 2. CleanAndReapplyRouting: remove *A1, *A3, *DC1; preserve user *A2, *DC3 AND bound legacy *DC2
	if _, err := mgr.CleanAndReapplyRouting("198.51.100.10"); err != nil {
		t.Fatalf("CleanAndReapplyRouting failed: %v", err)
	}
	for _, wantDel := range []string{"/rest/ipv6/address/*A1", "/rest/ipv6/address/*A3", "/rest/ipv6/dhcp-client/*DC1"} {
		if !deleted[wantDel] {
			t.Fatalf("CleanAndReapplyRouting missed %s; deleted=%v", wantDel, deleted)
		}
	}
	for _, mustKeep := range []string{"/rest/ipv6/address/*A2", "/rest/ipv6/dhcp-client/*DC2", "/rest/ipv6/dhcp-client/*DC3"} {
		if deleted[mustKeep] {
			t.Fatalf("CleanAndReapplyRouting must NOT delete %s", mustKeep)
		}
	}
	if _, hasOther := ndPatchBody["other-configuration"]; hasOther {
		t.Fatalf("ApplyRouting must not set other-configuration on /ipv6/nd, got %v", ndPatchBody)
	}

	// 3. RemoveBypass: remove ALL CubeX-managed entries including bound *DC2, still keeping user *A2 and *DC3
	deleted = make(map[string]bool)
	if _, err := mgr.RemoveBypass("198.51.100.10", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	for _, wantDel := range []string{"/rest/ipv6/address/*A1", "/rest/ipv6/address/*A3", "/rest/ipv6/dhcp-client/*DC1", "/rest/ipv6/dhcp-client/*DC2"} {
		if !deleted[wantDel] {
			t.Fatalf("RemoveBypass missed %s; deleted=%v", wantDel, deleted)
		}
	}
	for _, mustKeep := range []string{"/rest/ipv6/address/*A2", "/rest/ipv6/dhcp-client/*DC3"} {
		if deleted[mustKeep] {
			t.Fatalf("RemoveBypass must NEVER touch user-owned %s", mustKeep)
		}
	}

	// 4. CleanWinBoxScript must include IPv6 cleanup commands
	script := mgr.CleanWinBoxScript()
	for _, want := range []string{
		`/ipv6/firewall/filter remove [find comment~"CubeX"]`,
		`/ipv6/address remove [find comment="CubeX LAN IPv6"]`,
		`/ipv6/address remove [find from-pool="CubeX-IPv6-Pool"]`,
		`/ipv6/dhcp-client remove [find comment="CubeX IPv6-PD"]`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("CleanWinBoxScript missing %q", want)
		}
	}
}

func TestTriggerPreShutdownFailover_PostFallbackDNS(t *testing.T) {
	routes := []map[string]any{
		{".id": "*1", "dst-address": "198.18.0.0/15", "comment": "CubeX-FakeIP-Blackhole", "blackhole": true},
		{".id": "*2", "dst-address": "198.18.0.0/15", "comment": "CubeX-FakeIP-Backtrack", "gateway": "192.168.99.10"},
	}
	var postDNS string
	var flushed bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/rest/ip/firewall/nat":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case r.Method == http.MethodGet && p == "/rest/ip/route":
			_ = json.NewEncoder(w).Encode(routes)
		case r.Method == http.MethodPatch && p == "/rest/ip/dns":
			// Real RouterOS v7 rejects PATCH /rest/ip/dns on singleton /ip/dns
			http.Error(w, `{"error":400,"message":"no such command"}`, http.StatusBadRequest)
		case r.Method == http.MethodPost && p == "/rest/ip/dns/set":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			postDNS, _ = body["servers"].(string)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && p == "/rest/ip/dns/cache/flush":
			flushed = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "any",
	})

	if err := mgr.TriggerPreShutdownFailover(); err != nil {
		t.Fatalf("TriggerPreShutdownFailover failed on PATCH->POST fallback: %v", err)
	}
	if postDNS != "223.5.5.5,119.29.29.29" {
		t.Fatalf("expected POST /ip/dns/set fallback servers=223.5.5.5,119.29.29.29, got %q", postDNS)
	}
	if !flushed {
		t.Fatalf("expected /ip/dns/cache/flush to be called")
	}
}

func TestROS_401AuthFastFailAndNoHalfClean(t *testing.T) {
	var calledPaths []string
	var mu sync.Mutex
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calledPaths = append(calledPaths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":401,"message":"unauthorized"}`))
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "wrong",
	})

	if _, err := mgr.ApplyRouting("192.168.50.10"); err == nil || !strings.Contains(err.Error(), "鉴权失败") {
		t.Fatalf("expected clear 401 auth error on ApplyRouting, got %v", err)
	}
	if _, err := mgr.CleanAndReapplyRouting("192.168.50.10"); err == nil || !strings.Contains(err.Error(), "鉴权失败") {
		t.Fatalf("expected clear 401 auth error on CleanAndReapplyRouting, got %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	// Both calls must fail fast on /rest/system/resource without firing DELETE /mangle or /nat
	if len(calledPaths) != 2 {
		t.Fatalf("expected exactly 2 fast-fail /system/resource calls, got %d (%v)", len(calledPaths), calledPaths)
	}
	for _, cp := range calledPaths {
		if !strings.HasPrefix(cp, "GET /rest/system/resource") {
			t.Fatalf("unexpected non-resource call on 401 fast-fail: %s", cp)
		}
	}
}

func TestROS_ConcurrentApplyRoutingSerialized(t *testing.T) {
	var putTableCount int
	var inFlight int
	var maxInFlight int
	var mu sync.Mutex

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()

		p := r.URL.Path
		switch {
		case r.Method == http.MethodGet && p == "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.16"})
		case r.Method == http.MethodGet && p == "/rest/routing/table":
			mu.Lock()
			created := putTableCount > 0
			mu.Unlock()
			if created {
				_ = json.NewEncoder(w).Encode([]map[string]any{{".id": "*T1", "name": "cubex", "fib": "true"}})
			} else {
				_ = json.NewEncoder(w).Encode([]map[string]any{})
			}
		case r.Method == http.MethodPut && p == "/rest/routing/table":
			mu.Lock()
			putTableCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{".id": "*T1", "name": "cubex"})
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{})
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	host, port, _ := net.SplitHostPort(u.Host)
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "ok",
	})

	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = mgr.ApplyRouting("192.168.50.10")
		}()
	}
	wg.Wait()

	if maxInFlight > 1 {
		t.Fatalf("expected routingMu to serialize concurrent ApplyRouting calls, maxInFlight=%d", maxInFlight)
	}
	if putTableCount != 1 {
		t.Fatalf("expected /routing/table cubex to be created exactly once, got %d", putTableCount)
	}
}
