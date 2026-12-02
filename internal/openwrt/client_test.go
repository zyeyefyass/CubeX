package openwrt

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestNewClient(t *testing.T) {
	cfg := Config{
		Host:     "192.168.1.1",
		Port:     0,
		User:     "",
		Password: "password123",
	}
	c := NewClient(cfg)
	if c.cfg.Port != 80 {
		t.Errorf("expected default port 80, got %d", c.cfg.Port)
	}
	if c.cfg.User != "root" {
		t.Errorf("expected default user root, got %s", c.cfg.User)
	}
	if c.getBaseURL() != "http://192.168.1.1:80/ubus" {
		t.Errorf("unexpected base URL: %s", c.getBaseURL())
	}
}

func TestUbusSessionMock(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req UbusRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if req.Method == "call" && len(req.Params) >= 2 && req.Params[1] == "session" {
			// Login response
			resp := UbusResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`[0, {"ubus_rpc_session": "test-sid-12345"}]`),
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		if req.Method == "call" && len(req.Params) >= 2 && req.Params[1] == "system" {
			// system.info response
			resp := UbusResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: json.RawMessage(`[0, {
					"hostname": "OpenWrt-Router",
					"model": "x86_64 VirtualBox",
					"release": {
						"distribution": "OpenWrt",
						"version": "23.05.3"
					},
					"memory": {
						"total": 1073741824,
						"free": 536870912
					}
				}]`),
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("failed to parse test server url: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())

	c := NewClient(Config{
		Host:     u.Hostname(),
		Port:     port,
		User:     "root",
		Password: "pwd",
	})

	info, err := c.probeViaUbus()
	if err != nil {
		t.Fatalf("probeViaUbus failed: %v", err)
	}
	if info.Hostname != "OpenWrt-Router" {
		t.Errorf("unexpected hostname: %s", info.Hostname)
	}
	if info.Release != "OpenWrt 23.05.3" {
		t.Errorf("unexpected release: %s", info.Release)
	}
}

func TestEnsureUbusSession_AuthMuConcurrent(t *testing.T) {
	loginCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req UbusRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.Method == "call" && len(req.Params) >= 2 && req.Params[1] == "session" {
			loginCount++
			resp := UbusResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  json.RawMessage(`[0, {"ubus_rpc_session": "sid-concurrent-1"}]`),
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient(Config{Host: u.Hostname(), Port: port, User: "root", Password: "pwd"})

	// Call ensureUbusSession concurrently from multiple goroutines
	done := make(chan error, 5)
	for i := 0; i < 5; i++ {
		go func() {
			done <- c.ensureUbusSession()
		}()
	}
	for i := 0; i < 5; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent ensureUbusSession failed: %v", err)
		}
	}

	if c.ubusSID != "sid-concurrent-1" {
		t.Fatalf("expected sid-concurrent-1, got %q", c.ubusSID)
	}
}

func TestInspectRoutingRejectsInvalidIP(t *testing.T) {
	c := NewClient(Config{Host: "198.51.100.1", Port: 22, User: "root", Password: "pwd"})
	for _, bad := range []string{"", "127.0.0.1", "198.51.100.2; rm -rf /", "not-an-ip", "::1"} {
		if _, _, _, err := c.InspectRouting(bad); err == nil {
			t.Fatalf("expected InspectRouting to reject invalid cubexIP %q", bad)
		}
	}
}

func TestBuildIPv6HardeningScript_ZeroIntrusionAndFallback(t *testing.T) {
	script := buildIPv6HardeningScript()
	for _, forbidden := range []string{
		"uci set dhcp.lan.ra='server'",
		"uci set dhcp.lan.dhcpv6='server'",
		"/etc/init.d/odhcpd enable",
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("OpenWrt IPv6 hardening script must NOT override user mode with %q", forbidden)
		}
	}
	for _, required := range []string{
		"if uci -q get dhcp.lan >/dev/null 2>&1; then",
		"uci set dhcp.lan.dns_service='0'",
		"uci -q delete dhcp.lan.dns || true",
		"uci set dhcp.lan.ra_dns='0'",
		"if [ -x /etc/init.d/odhcpd ]; then",
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("OpenWrt IPv6 hardening script missing required guard %q", required)
		}
	}
}
