package ikuai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestV1027_PreserveHostDHCP_ApplyAndRemoveAndFetchLANClients(t *testing.T) {
	var mu sync.Mutex
	var dhcpEdits int
	var opt6Changes int
	var staticAdds int
	var staticDels int

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v1027_sess"})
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
				_ = json.NewEncoder(w).Encode(RPCResponse{
					Result: 30000,
					Data: json.RawMessage(`{"data":[{"id":1,"interface":"lan1","gateway":"192.168.50.1","dns1":"223.5.5.5","dns2":"119.29.29.29"}]}`),
				})
				return
			}
			dhcpEdits++
		case "dhcp_option", "dhcp_opts", "dhcp_custom":
			if req.Action == "show" {
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[]}`)})
				return
			}
			opt6Changes++
		case "static_rt":
			switch req.Action {
			case "show":
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[{"id":9,"dst_addr":"198.18.0.0","netmask":"255.254.0.0","gateway":"192.168.50.253","tagname":"CubeX"}]}`)})
				return
			case "add":
				staticAdds++
			case "del":
				staticDels++
			}
		case "arp":
			_ = json.NewEncoder(w).Encode(RPCResponse{
				Result: 30000,
				Data:   json.RawMessage(`{"data":[{"ip_addr":"192.168.88.10","mac":"AA:BB:CC:DD:EE:01","interface":"vlan88","hostname":"nas-vlan88"}]}`),
			})
			return
		case "dhcp_lease":
			_ = json.NewEncoder(w).Encode(RPCResponse{
				Result: 30000,
				Data:   json.RawMessage(`{"data":[{"ip_addr":"192.168.50.12","mac":"AA:BB:CC:DD:EE:02","interface":"lan1","hostname":"tv-living"}]}`),
			})
			return
		}
		_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{
		Host:             u.Hostname(),
		Port:             port,
		User:             "admin",
		Password:         "pass",
		PreserveHostDHCP: true,
	})

	applyLogs, err := client.ApplyBypass("192.168.50.253")
	if err != nil {
		t.Fatalf("ApplyBypass failed: %v", err)
	}
	removeLogs, err := client.RemoveBypass("192.168.50.253", "223.5.5.5")
	if err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}

	mu.Lock()
	gotDhcpEdits := dhcpEdits
	gotOpt6Changes := opt6Changes
	gotStaticDels := staticDels
	mu.Unlock()

	if gotDhcpEdits != 0 || gotOpt6Changes != 0 {
		t.Fatalf("PreserveHostDHCP=true must NEVER modify DHCP server or Option 6, got dhcpEdits=%d opt6Changes=%d", gotDhcpEdits, gotOpt6Changes)
	}
	if gotStaticDels == 0 {
		t.Fatalf("expected RemoveBypass to withdraw CubeX static route, got 0 dels")
	}
	if !strings.Contains(strings.Join(applyLogs, "\n"), "跳过主路由 DHCP") {
		t.Fatalf("expected apply logs to document PreserveHostDHCP skip, got %v", applyLogs)
	}
	if !strings.Contains(strings.Join(removeLogs, "\n"), "跳过 DHCP DNS 改动") {
		t.Fatalf("expected remove logs to document PreserveHostDHCP skip, got %v", removeLogs)
	}
	_ = staticAdds

	clients, err := client.FetchLANClients(512)
	if err != nil || len(clients) != 2 {
		t.Fatalf("expected 2 cross-VLAN iKuai clients, got %d err=%v (%+v)", len(clients), err, clients)
	}
}
