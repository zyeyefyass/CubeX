package ikuai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestV1011_SetBypassEscapeDisableAndRestoreWithoutDelete(t *testing.T) {
	routeEnabled := "yes"
	dhcpDNS1 := "192.168.50.10"
	dhcpDNS2 := "223.5.5.5"
	deleteCalls := 0

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "test-sess"})
			_, _ = w.Write([]byte(`{"Result":10000,"ErrMsg":"Success"}`))
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.FuncName {
		case "static_rt":
			switch req.Action {
			case "show":
				b, _ := json.Marshal(map[string]any{
					"Result": 30000,
					"Data": map[string]any{
						"data": []map[string]any{
							{"id": 7, "dst_addr": "198.18.0.0/15", "gateway": "192.168.50.10", "comment": "CubeX-FakeIP", "enabled": routeEnabled},
						},
					},
				})
				_, _ = w.Write(b)
			case "edit":
				if p, ok := req.Param.(map[string]any); ok {
					if v, ok := p["enabled"].(string); ok {
						routeEnabled = v
					}
				}
				_, _ = w.Write([]byte(`{"Result":30000,"ErrMsg":"Success"}`))
			case "del":
				deleteCalls++
				_, _ = w.Write([]byte(`{"Result":30000,"ErrMsg":"Success"}`))
			}
		case "dhcp_server":
			switch req.Action {
			case "show":
				b, _ := json.Marshal(map[string]any{
					"Result": 30000,
					"Data": map[string]any{
						"data": []map[string]any{
							{"id": 1, "interface": "lan1", "dns1": dhcpDNS1, "dns2": dhcpDNS2, "gateway": "192.168.50.1"},
						},
					},
				})
				_, _ = w.Write(b)
			case "edit":
				if p, ok := req.Param.(map[string]any); ok {
					if v, ok := p["dns1"].(string); ok {
						dhcpDNS1 = v
					}
				}
				_, _ = w.Write([]byte(`{"Result":30000,"ErrMsg":"Success"}`))
			}
		default:
			_, _ = w.Write([]byte(`{"Result":30000,"ErrMsg":"Success","Data":{"data":[]}}`))
		}
	}))
	defer ts.Close()

	hostPort := strings.TrimPrefix(ts.URL, "http://")
	parts := strings.Split(hostPort, ":")
	port := 80
	if len(parts) == 2 {
		_, _ = json.Marshal(parts)
		for _, ch := range parts[1] {
			port = port*10 + int(ch-'0')
		}
		port -= 80 * func() int {
			p := 1
			for range parts[1] {
				p *= 10
			}
			return p
		}()
	}

	c := NewClient(Config{Host: parts[0], Port: port, User: "admin", Password: "pw"})
	if logs, err := c.SetBypassEscape("192.168.50.10", "223.5.5.5", true); err != nil || len(logs) == 0 {
		t.Fatalf("escape failed: logs=%v err=%v", logs, err)
	}
	if routeEnabled != "no" || dhcpDNS1 != "223.5.5.5" || deleteCalls != 0 {
		t.Fatalf("unexpected escape state: routeEnabled=%s dhcpDNS1=%s deleteCalls=%d", routeEnabled, dhcpDNS1, deleteCalls)
	}

	if logs, err := c.SetBypassEscape("192.168.50.10", "223.5.5.5", false); err != nil || len(logs) == 0 {
		t.Fatalf("restore failed: logs=%v err=%v", logs, err)
	}
	if routeEnabled != "yes" || dhcpDNS1 != "192.168.50.10" || deleteCalls != 0 {
		t.Fatalf("unexpected restore state: routeEnabled=%s dhcpDNS1=%s deleteCalls=%d", routeEnabled, dhcpDNS1, deleteCalls)
	}
}
