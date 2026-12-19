package ikuai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1029_IKuaiTelegramCIDRs_ApplyAndDisableAndRemove(t *testing.T) {
	var mu sync.Mutex
	routes := map[int]map[string]any{
		1: {"id": 1, "dst_addr": "198.18.0.0", "netmask": "255.254.0.0", "gateway": "192.168.50.253", "tagname": "CubeX-Bypass"},
	}
	nextID := 2

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v1029_sess"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000, ErrMsg: "Success"})
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		mu.Lock()
		defer mu.Unlock()

		switch req.FuncName {
		case "dhcp_server", "dhcp":
			if req.Action == "show" {
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[{"id":1,"interface":"lan1","gateway":"192.168.50.1","dns1":"223.5.5.5","dns2":"119.29.29.29"}]}`)})
				return
			}
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
		case "dhcp_option", "dhcp_opts", "dhcp_custom", "stream_ip", "stream_ipport", "stream_port":
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[]}`)})
		case "static_rt":
			switch req.Action {
			case "show":
				var list []map[string]any
				for _, v := range routes {
					list = append(list, v)
				}
				b, _ := json.Marshal(map[string]any{"data": list})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: b})
			case "add":
				if pMap, ok := req.Param.(map[string]any); ok {
					pMap["id"] = nextID
					routes[nextID] = pMap
					nextID++
				}
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
			case "del":
				if pMap, ok := req.Param.(map[string]any); ok {
					if idf, ok := pMap["id"].(float64); ok {
						delete(routes, int(idf))
					}
				}
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
			}
		default:
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[]}`)})
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	portNum, _ := strconv.Atoi(u.Port())

	// 1. Default (nil => true): must inject all 9 Telegram routes
	c := NewClient(Config{Host: u.Hostname(), Port: portNum, User: "admin", Password: "pwd", PreserveHostDHCP: true})
	c.httpClient = ts.Client()
	if _, err := c.ApplyBypass("192.168.50.253"); err != nil {
		t.Fatalf("ApplyBypass failed: %v", err)
	}
	mu.Lock()
	countWithTG := len(routes)
	mu.Unlock()
	if countWithTG != 1+len(schema.TelegramOfficialIPv4CIDRs) {
		t.Fatalf("expected %d static routes after default TG injection, got %d", 1+len(schema.TelegramOfficialIPv4CIDRs), countWithTG)
	}

	// 2. Toggle off (false): must clean ONLY TG routes while preserving Fake-IP route
	fVal := false
	c.cfg.RouteTelegramCIDRs = &fVal
	if _, err := c.ApplyBypass("192.168.50.253"); err != nil {
		t.Fatalf("ApplyBypass with TG disabled failed: %v", err)
	}
	mu.Lock()
	countAfterDisable := len(routes)
	mu.Unlock()
	if countAfterDisable != 1 {
		t.Fatalf("expected 1 Fake-IP route left after disabling TG routes, got %d", countAfterDisable)
	}

	// 3. Re-enable and RemoveBypass: must remove ALL CubeX routes cleanly
	c.cfg.RouteTelegramCIDRs = nil
	_, _ = c.ApplyBypass("192.168.50.253")
	if _, err := c.RemoveBypass("192.168.50.253", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	mu.Lock()
	countAfterRemove := len(routes)
	mu.Unlock()
	if countAfterRemove != 0 {
		t.Fatalf("expected 0 CubeX routes remaining after RemoveBypass, got %d", countAfterRemove)
	}
}
