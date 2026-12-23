package ros

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestIssue29_ApplyRoutingNeverDeletesUserWireGuardOrGenericRules verifies that
// applyRoutingLocked leaves user-owned WireGuard interfaces, ports 13231/51820,
// 10.88.0.x addresses, non-CubeX Phantun NAT rules, and custom DNS NAT rules untouched,
// while still cleaning an explicitly marked legacy CubeX Phantun NAT rule.
func TestIssue29_ApplyRoutingNeverDeletesUserWireGuardOrGenericRules(t *testing.T) {
	var deleted []string

	mockROS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodDelete {
			deleted = append(deleted, r.URL.Path)
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return
		}
		if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
			_ = json.NewEncoder(w).Encode(map[string]any{".id": "*NEW"})
			return
		}
		switch r.URL.Path {
		case "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.25.2"})
		case "/rest/interface/wireguard":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*WG0", "name": "wg0"},
				{".id": "*WG1", "name": "wg-home"},
				{".id": "*WG2", "name": "cubex-user"},
			})
		case "/rest/ip/firewall/filter":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*F1", "chain": "input", "dst-port": "13231", "comment": "my wireguard"},
				{".id": "*F2", "chain": "input", "dst-port": "51820", "comment": "office vpn"},
			})
		case "/rest/ip/address":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*A1", "address": "10.88.0.1/24", "interface": "wg0"},
				{".id": "*A2", "address": "192.168.88.1/24", "interface": "bridge"},
			})
		case "/rest/ip/firewall/nat":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*N_USER_PHANTUN", "chain": "dstnat", "comment": "User Phantun UDP"},
				{".id": "*N_USER_DNS", "chain": "dstnat", "comment": "Custom DNS Forward"},
				{".id": "*N_LEGACY_CUBEX_PHANTUN", "chain": "dstnat", "comment": "CubeX Phantun Legacy"},
			})
		case "/rest/ip/dhcp-server/network":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{".id": "*DH1", "address": "192.168.88.0/24", "gateway": "192.168.88.1", "dns-server": "192.168.88.1"},
			})
		case "/rest/ip/dns":
			_ = json.NewEncoder(w).Encode(map[string]any{"servers": "223.5.5.5"})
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

	if _, err := mgr.ApplyRouting("192.168.88.2"); err != nil {
		t.Fatalf("ApplyRouting failed: %v", err)
	}

	forbidden := []string{"*WG0", "*WG1", "*WG2", "*F1", "*F2", "*A1", "*A2", "*N_USER_PHANTUN", "*N_USER_DNS"}
	for _, p := range deleted {
		for _, bad := range forbidden {
			if strings.Contains(p, bad) {
				t.Fatalf("Issue #29 regression: deleted user-owned object %s (all deleted=%v)", p, deleted)
			}
		}
	}
	foundLegacyPhantun := false
	for _, p := range deleted {
		if p == "/rest/ip/firewall/nat/*N_LEGACY_CUBEX_PHANTUN" {
			foundLegacyPhantun = true
		}
	}
	if !foundLegacyPhantun {
		t.Fatalf("expected legacy CubeX Phantun NAT rule to be cleaned, deleted=%v", deleted)
	}
}
