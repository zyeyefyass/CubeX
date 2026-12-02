package ikuai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIKuaiClientMock(t *testing.T) {
	// Mock iKuai server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_key_12345"})
			resp := RPCResponse{Result: 10000, ErrMsg: "Success"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path != "/Action/call" {
			http.NotFound(w, r)
			return
		}

		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		if req.FuncName == "login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_key_12345"})
			resp := RPCResponse{Result: 30000, ErrMsg: "Success"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "sysstat" {
			data := map[string]any{
				"verinfo": map[string]any{
					"version": "3.7.14 x64",
					"sysname": "iKuai8",
					"arch":    "x86_64",
				},
				"cpu": map[string]any{
					"load": "2%",
				},
				"memory": map[string]any{
					"used":  "512MB",
					"total": "4096MB",
				},
				"uptime": "120h",
			}
			dataBytes, _ := json.Marshal(data)
			resp := RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "route_static" {
			data := map[string]any{
				"data": []map[string]any{
					{
						"id":        1,
						"ip":        "198.18.0.0",
						"netmask":   "255.254.0.0",
						"gateway":   "192.168.1.200",
						"interface": "lan1",
						"comment":   "CubeX-FakeIP-Bypass",
						"enabled":   "yes",
					},
				},
				"total": 1,
			}
			dataBytes, _ := json.Marshal(data)
			resp := RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "dhcp" || req.FuncName == "dhcp_server" {
			data := map[string]any{
				"data": []map[string]any{
					{
						"id":        1,
						"interface": "lan1",
						"dns1":      "192.168.1.200",
						"gateway":   "192.168.1.1",
					},
				},
				"total": 1,
			}
			dataBytes, _ := json.Marshal(data)
			resp := RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "dhcp_option" || req.FuncName == "dhcp_opts" {
			data := map[string]any{
				"data": []map[string]any{
					{
						"id":        1,
						"opt":       "6",
						"ip":        "192.168.1.200",
						"interface": "lan1",
						"comment":   "CubeX-DNS-Option6",
					},
				},
				"total": 1,
			}
			dataBytes, _ := json.Marshal(data)
			resp := RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		resp := RPCResponse{Result: 30000, ErrMsg: "Success"}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("failed to parse url: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())

	client := NewClient(Config{
		Host:     u.Hostname(),
		Port:     port,
		User:     "admin",
		Password: "password123",
	})

	// Test Login
	if err := client.Login(); err != nil {
		t.Fatalf("Login failed: %v", err)
	}

	// Test SysStat
	stat, err := client.GetSysStat()
	if err != nil {
		t.Fatalf("GetSysStat failed: %v", err)
	}
	if stat.Version != "3.7.14 x64" {
		t.Errorf("expected version 3.7.14 x64, got %s", stat.Version)
	}

	// Test InspectRouting
	hasRoute, hasDNS, details, err := client.InspectRouting("192.168.1.200")
	if err != nil {
		t.Fatalf("InspectRouting failed: %v", err)
	}
	if !hasRoute || !hasDNS {
		t.Errorf("expected hasRoute=true, hasDNS=true, got %v, %v (details: %s)", hasRoute, hasDNS, details)
	}

	// Test ApplyBypass
	logs, err := client.ApplyBypass("192.168.1.200")
	if err != nil {
		t.Fatalf("ApplyBypass failed: %v", err)
	}
	if len(logs) == 0 {
		t.Errorf("expected logs, got none")
	}

	// Test SyncSelfHealing
	syncLogs, err := client.SyncSelfHealing("192.168.1.200")
	if err != nil {
		t.Fatalf("SyncSelfHealing failed: %v", err)
	}
	if len(syncLogs) == 0 {
		t.Errorf("expected syncLogs, got none")
	}
}

func TestIKuaiV4ClientMock(t *testing.T) {
	// Mock iKuai 4.0 server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_v4_session_key"})
			resp := RPCResponse{Result: 10000, Code: 0, Message: "成功"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path != "/Action/call" {
			http.NotFound(w, r)
			return
		}

		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		if req.FuncName == "sysstat" {
			data := map[string]any{
				"verinfo": map[string]any{
					"version": "4.0.314-beta x64",
					"sysname": "iKuai8",
					"arch":    "x86_64",
				},
				"cpu": []map[string]any{
					{"load": "1%"},
				},
				"memory": map[string]any{
					"used":  536870912.0,
					"total": 2147483648.0,
				},
				"uptime": "24h",
			}
			dataBytes, _ := json.Marshal(data)
			resp := RPCResponse{Code: 0, Message: "Success", Results: dataBytes}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "static_rt" {
			if req.Action == "show" {
				data := map[string]any{
					"data": []map[string]any{
						{
							"rowid":     1,
							"dst_addr":  "198.18.0.0/15",
							"gateway":   "10.0.0.7",
							"interface": "lan1",
							"ip_type":   "4",
							"tagname":   "CubeX-FakeIP-Bypass",
						},
					},
					"total": 1,
				}
				dataBytes, _ := json.Marshal(data)
				resp := RPCResponse{Code: 0, Message: "Success", Results: dataBytes}
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
			resp := RPCResponse{Code: 0, Message: "Success", RowID: 1}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "dhcp_server" {
			if req.Action == "show" {
				data := map[string]any{
					"data": []map[string]any{
						{
							"id":        1,
							"interface": "lan1",
							"dns1":      "10.0.0.7",
							"gateway":   "10.0.0.188",
						},
					},
					"total": 1,
				}
				dataBytes, _ := json.Marshal(data)
				resp := RPCResponse{Code: 0, Message: "Success", Results: dataBytes}
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
			resp := RPCResponse{Code: 0, Message: "Success"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if req.FuncName == "dhcp_option" || req.FuncName == "dhcp_opts" {
			if req.Action == "show" {
				data := map[string]any{
					"data": []map[string]any{
						{
							"rowid":     1,
							"opt":       "6",
							"ip":        "10.0.0.7",
							"interface": "lan1",
							"comment":   "CubeX-DNS-Option6",
						},
					},
					"total": 1,
				}
				dataBytes, _ := json.Marshal(data)
				resp := RPCResponse{Code: 0, Message: "Success", Results: dataBytes}
				_ = json.NewEncoder(w).Encode(resp)
				return
			}
			resp := RPCResponse{Code: 0, Message: "Success"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		resp := RPCResponse{Code: 0, Message: "Success"}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatalf("failed to parse url: %v", err)
	}
	port, _ := strconv.Atoi(u.Port())

	client := NewClient(Config{
		Host:     u.Hostname(),
		Port:     port,
		User:     "admin",
		Password: "password123",
	})

	if err := client.Login(); err != nil {
		t.Fatalf("V4 Login failed: %v", err)
	}

	stat, err := client.GetSysStat()
	if err != nil {
		t.Fatalf("V4 GetSysStat failed: %v", err)
	}
	if stat.Version != "4.0.314-beta x64" {
		t.Errorf("expected version 4.0.314-beta x64, got %s", stat.Version)
	}

	hasRoute, hasDNS, details, err := client.InspectRouting("10.0.0.7")
	if err != nil {
		t.Fatalf("V4 InspectRouting failed: %v", err)
	}
	if !hasRoute || !hasDNS {
		t.Errorf("expected hasRoute=true, hasDNS=true, got %v, %v (details: %s)", hasRoute, hasDNS, details)
	}

	logs, err := client.ApplyBypass("10.0.0.7")
	if err != nil {
		t.Fatalf("V4 ApplyBypass failed: %v", err)
	}
	if len(logs) == 0 {
		t.Errorf("expected logs, got none")
	}

	// Test V4 SyncSelfHealing
	syncLogs, err := client.SyncSelfHealing("10.0.0.7")
	if err != nil {
		t.Fatalf("V4 SyncSelfHealing failed: %v", err)
	}
	if len(syncLogs) == 0 {
		t.Errorf("expected V4 syncLogs, got none")
	}
}

func TestIKuaiMultiWANExemption(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_key_12345"})
			resp := RPCResponse{Result: 10000, ErrMsg: "Success"}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/Action/call" {
			var req RPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)

			if req.FuncName == "login" {
				http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_key_12345"})
				resp := RPCResponse{Result: 30000, ErrMsg: "Success"}
				_ = json.NewEncoder(w).Encode(resp)
				return
			}

			if req.FuncName == "stream_ip" && req.Action == "show" {
				data := map[string]any{
					"data": []map[string]any{
						{
							"id":        1,
							"interface": "wan1",
							"dst_ip":    "0.0.0.0-255.255.255.255",
							"comment":   "All WAN1 Load Balance",
						},
					},
					"total": 1,
				}
				dataBytes, _ := json.Marshal(data)
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes})
				return
			}

			if req.FuncName == "stream_ip" && req.Action == "add" {
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
				return
			}
		}

		_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{
		Host: u.Hostname(),
		Port: port,
	})

	mwInfo, err := client.InspectMultiWANPolicy("10.0.0.7")
	if err != nil {
		t.Fatalf("InspectMultiWANPolicy failed: %v", err)
	}
	if !mwInfo.HasMultiWAN {
		t.Errorf("expected HasMultiWAN=true, got false")
	}
	if mwInfo.FakeIPProtected {
		t.Errorf("expected FakeIPProtected=false before exemption, got true")
	}

	logs, err := client.ApplyMultiWANExemption("10.0.0.7", "lan1")
	if err != nil {
		t.Fatalf("ApplyMultiWANExemption failed: %v", err)
	}
	if len(logs) == 0 {
		t.Errorf("expected exemption logs, got none")
	}
}

func TestDetectLANInterface(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_lan"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
			return
		}

		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)

		if req.FuncName == "login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "mock_session_lan"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
			return
		}

		if req.FuncName == "lan" && req.Action == "show" {
			data := map[string]any{
				"data": []map[string]any{
					{
						"interface": "lan1",
						"ip_addr":   "192.168.1.1",
						"netmask":   "255.255.255.0",
					},
					{
						"interface": "lan2",
						"ip_addr":   "10.0.0.1",
						"netmask":   "255.255.255.0",
					},
				},
				"total": 2,
			}
			dataBytes, _ := json.Marshal(data)
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes})
			return
		}
		_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{
		Host: u.Hostname(),
		Port: port,
	})

	// Case 1: 10.0.0.7 in lan2 subnet
	if iface := client.DetectLANInterface("10.0.0.7"); iface != "lan2" {
		t.Errorf("expected lan2 for 10.0.0.7, got %s", iface)
	}

	// Case 2: 192.168.1.100 in lan1 subnet
	if iface := client.DetectLANInterface("192.168.1.100"); iface != "lan1" {
		t.Errorf("expected lan1 for 192.168.1.100, got %s", iface)
	}

	// Case 3: Out-of-range IP defaults to lan1
	if iface := client.DetectLANInterface("172.16.50.2"); iface != "lan1" {
		t.Errorf("expected fallback lan1 for 172.16.50.2, got %s", iface)
	}
}

// 🛡️ 师父防雷补丁 4: 测试并发下的会话重登与双检锁机制
func TestIKuaiConcurrentSessionRelogin(t *testing.T) {
	loginCount := 0
	var mu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			mu.Lock()
			loginCount++
			mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "valid_session"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000, Code: 0, Message: "Success"})
			return
		}

		if r.URL.Path == "/Action/call" {
			cookie, err := r.Cookie("sess_key")
			if err != nil || cookie.Value != "valid_session" {
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10001, ErrMsg: "Session expired, please login"})
				return
			}
			dataBytes, _ := json.Marshal(map[string]any{"data": []any{}})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success", Data: dataBytes})
			return
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{
		Host: u.Hostname(),
		Port: port,
	})

	// Inject expired session initially
	client.sessKey = "expired_cookie"
	client.lastLogin = time.Now().Add(-20 * time.Minute)

	var wg sync.WaitGroup
	workers := 10
	errChan := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := client.Call("sysstat", "show", map[string]string{})
			if err != nil {
				errChan <- err
				return
			}
			if !resp.IsSuccess() {
				errChan <- fmt.Errorf("response not successful: %s", resp.ErrorMessage())
			}
		}()
	}

	wg.Wait()
	close(errChan)

	for err := range errChan {
		t.Fatalf("unexpected error during concurrent call: %v", err)
	}

	mu.Lock()
	count := loginCount
	mu.Unlock()

	// Double-Checked Locking should ensure minimal logins (at most 2 in extreme race, far below workers count)
	if count > 2 {
		t.Errorf("expected at most 2 logins with double-checked locking, got %d", count)
	}
}

func TestIKuaiCircuitBreaker(t *testing.T) {
	// Point to non-routable port to trigger immediate connection failure
	client := NewClient(Config{
		Host: "127.0.0.1",
		Port: 65432,
	})

	// Trigger 3 failures
	for i := 0; i < 3; i++ {
		_, _ = client.Call("sysstat", "show", map[string]string{})
	}

	// 4th call should immediately trigger circuit breaker without network dial
	_, err := client.Call("sysstat", "show", map[string]string{})
	if err == nil {
		t.Fatalf("expected circuit breaker error, got nil")
	}
	if !strings.Contains(err.Error(), "熔断保护") {
		t.Errorf("expected circuit breaker error containing '熔断保护', got: %v", err)
	}
}

func TestIKuaiV4_ApplyBypassIncludesStreamIPAndRemoveBypass(t *testing.T) {
	var streamShowCalled, streamAddCalled, streamDelCalled, rtDelCalled bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v4_test_sess"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000, Code: 0})
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.FuncName {
		case "lan":
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "ip_addr": "192.168.99.8", "netmask": "255.255.255.0", "interface": "lan1"}}})
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
		case "dhcp_server":
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "interface": "lan1", "dns1": "223.5.5.5", "gateway": "192.168.99.8"}}})
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
		case "dhcp_option":
			if req.Action == "show" {
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 7, "opt": "6", "ip": "192.168.99.10", "comment": "CubeX-DNS-Option6"}}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
				return
			}
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
		case "static_rt":
			if req.Action == "show" {
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 9, "dst_addr": "198.18.0.0", "gateway": "192.168.99.10", "tagname": "CubeX-Bypass"}}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
				return
			}
			if req.Action == "del" {
				rtDelCalled = true
			}
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
		case "stream_ip":
			if req.Action == "show" {
				streamShowCalled = true
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 11, "dst_ip": "198.18.0.0/15", "comment": "CubeX-FakeIP"}}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
				return
			}
			if req.Action == "add" {
				streamAddCalled = true
			}
			if req.Action == "del" {
				streamDelCalled = true
			}
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
		default:
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})
	if _, err := client.ApplyBypass("192.168.99.10"); err != nil {
		t.Fatalf("ApplyBypass 4.0 failed: %v", err)
	}
	if !streamShowCalled {
		t.Fatalf("expected iKuai 4.0 ApplyBypass to run Multi-WAN stream_ip exemption check instead of returning early")
	}
	_ = streamAddCalled
	if _, err := client.RemoveBypass("192.168.99.10", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass 4.0 failed: %v", err)
	}
	if !rtDelCalled || !streamDelCalled {
		t.Fatalf("expected RemoveBypass to delete both static_rt (%v) and stream_ip (%v)", rtDelCalled, streamDelCalled)
	}
}

func TestRemoveBypass_ScansAllOptionTables(t *testing.T) {
	tablesChecked := make(map[string]bool)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "test_sess"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000, Code: 0})
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.FuncName == "dhcp_server" {
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "interface": "lan1", "dns1": "223.5.5.5", "gateway": "192.168.1.1"}}})
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
			return
		}
		if req.FuncName == "dhcp_option" || req.FuncName == "dhcp_opts" || req.FuncName == "dhcp_custom" {
			tablesChecked[req.FuncName] = true
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{}})
			_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
			return
		}
		_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	client := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})
	_, err := client.RemoveBypass("192.168.1.100", "223.5.5.5")
	if err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}

	for _, expectedTable := range []string{"dhcp_option", "dhcp_opts", "dhcp_custom"} {
		if !tablesChecked[expectedTable] {
			t.Fatalf("expected RemoveBypass to check %s, tables checked: %v", expectedTable, tablesChecked)
		}
	}
}

func TestIKuaiV4AndV3_ApplyBypassUpgradesLegacySingle16To15(t *testing.T) {
	t.Run("iKuai4_legacy_single_16_upgraded_to_15", func(t *testing.T) {
		deletedID := false
		added15 := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/Action/login" {
				http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v4_sess"})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000, Code: 0})
				return
			}
			var req RPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.FuncName {
			case "dhcp_server":
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "interface": "lan1", "dns1": "192.168.50.10", "gateway": "192.168.50.1"}}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
			case "static_rt":
				switch req.Action {
				case "show":
					// Only legacy 198.18.0.0/16 exists -> sing-box 198.19.0.0/16 would blackhole without upgrade!
					b, _ := json.Marshal(map[string]any{"data": []map[string]any{
						{"id": 42, "dst_addr": "198.18.0.0", "netmask": "255.255.0.0", "gateway": "192.168.50.10"},
					}})
					_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0, Results: b})
				case "del":
					deletedID = true
					_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
				case "add":
					if m, ok := req.Param.(map[string]any); ok && m["dst_addr"] == "198.18.0.0" && m["netmask"] == "255.254.0.0" {
						added15 = true
					}
					_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
				}
			default:
				_ = json.NewEncoder(w).Encode(RPCResponse{Code: 0})
			}
		}))
		defer ts.Close()

		u, _ := url.Parse(ts.URL)
		port, _ := strconv.Atoi(u.Port())
		client := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})
		if _, err := client.ApplyBypass("192.168.50.10"); err != nil {
			t.Fatalf("ApplyBypass 4.0 failed: %v", err)
		}
		if !deletedID || !added15 {
			t.Fatalf("expected legacy /16 deleted (%v) and /15 added (%v)", deletedID, added15)
		}
	})

	t.Run("iKuai3_legacy_single_16_upgraded_to_15", func(t *testing.T) {
		deletedID := false
		added15 := false
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/Action/login" {
				http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v3_sess"})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10000})
				return
			}
			var req RPCRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.FuncName {
			case "static_rt":
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 10014, Code: 10014, ErrMsg: "not supported"})
			case "dhcp_server", "dhcp":
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "interface": "lan1", "dns1": "192.168.50.10", "gateway": "192.168.50.1"}}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: b})
			case "route_static":
				switch req.Action {
				case "show":
					b, _ := json.Marshal(map[string]any{"data": []map[string]any{
						{"id": 7, "ip": "198.18.0.0", "netmask": "255.255.0.0", "gateway": "192.168.50.10"},
					}})
					_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: b})
				case "del":
					deletedID = true
					_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
				case "add":
					if m, ok := req.Param.(map[string]any); ok && m["ip"] == "198.18.0.0" && m["netmask"] == "255.254.0.0" {
						added15 = true
					}
					_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
				}
			default:
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
			}
		}))
		defer ts.Close()

		u, _ := url.Parse(ts.URL)
		port, _ := strconv.Atoi(u.Port())
		client := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})
		if _, err := client.ApplyBypass("192.168.50.10"); err != nil {
			t.Fatalf("ApplyBypass 3.x failed: %v", err)
		}
		if !deletedID || !added15 {
			t.Fatalf("expected iKuai 3.x legacy /16 deleted (%v) and /15 added (%v)", deletedID, added15)
		}
	})
}

func TestIKuai_401NonJSONForceRelogin(t *testing.T) {
	loginCount := 0
	callCount := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			loginCount++
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: fmt.Sprintf("sess-%d", loginCount)})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
			return
		}
		if r.URL.Path == "/Action/call" {
			callCount++
			ck, _ := r.Cookie("sess_key")
			if ck == nil || ck.Value == "expired-sess" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("<html><body>401 Unauthorized</body></html>"))
				return
			}
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})
	c.sessKey = "expired-sess"
	c.lastLogin = time.Now()

	resp, err := c.Call("sysstat", "show", map[string]any{})
	if err != nil || resp == nil || !resp.IsSuccess() {
		t.Fatalf("expected Call to recover via forceRelogin on HTTP 401 HTML, got resp=%v err=%v", resp, err)
	}
	if loginCount != 1 || callCount != 2 {
		t.Fatalf("expected 1 relogin and 2 calls, got login=%d call=%d", loginCount, callCount)
	}
}

func TestIKuai_ApplyBypassClearsDNS2AndEmptyCubexIPRemove(t *testing.T) {
	savedDNS1 := "223.5.5.5"
	savedDNS2 := "114.114.114.114"
	unrelatedDNS1 := "119.29.29.29"
	unrelatedEdited := false
	includeLan2 := false

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "sess-dns2"})
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, ErrMsg: "Success"})
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.FuncName {
		case "dhcp_server":
			switch req.Action {
			case "show":
				rows := []map[string]any{
					{"id": 1, "interface": "lan1", "dns1": savedDNS1, "dns2": savedDNS2, "gateway": "192.168.50.1"},
				}
				if includeLan2 {
					rows = append(rows, map[string]any{
						"id": 2, "interface": "lan2", "dns1": unrelatedDNS1, "dns2": "", "gateway": "192.168.60.1",
					})
				}
				b, _ := json.Marshal(map[string]any{"data": rows})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: b})
			case "edit":
				if m, ok := req.Param.(map[string]any); ok {
					if fmt.Sprintf("%v", m["id"]) == "1" {
						savedDNS1, _ = m["dns1"].(string)
						savedDNS2, _ = m["dns2"].(string)
					} else if fmt.Sprintf("%v", m["id"]) == "2" {
						unrelatedEdited = true
						unrelatedDNS1, _ = m["dns1"].(string)
					}
				}
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
			}
		case "static_rt":
			switch req.Action {
			case "show":
				b, _ := json.Marshal(map[string]any{"data": []map[string]any{
					{"id": 9, "dst_addr": "198.18.0.0", "netmask": "255.254.0.0", "gateway": "192.168.50.10", "tagname": "CubeX-Bypass"},
				}})
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: b})
			default:
				_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000})
			}
		default:
			_ = json.NewEncoder(w).Encode(RPCResponse{Result: 30000, Data: json.RawMessage(`{"data":[]}`)})
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})

	if _, err := c.ApplyBypass("192.168.50.10"); err != nil {
		t.Fatalf("ApplyBypass failed: %v", err)
	}
	if savedDNS1 != "192.168.50.10" || savedDNS2 != "" {
		t.Fatalf("expected dns1=192.168.50.10 and dns2 cleared to empty to prevent DNS race, got dns1=%q dns2=%q", savedDNS1, savedDNS2)
	}
	if unrelatedEdited {
		t.Fatalf("lan2 dhcp entry should not be touched when id=2 is untouched")
	}

	// Now test RemoveBypass with empty cubexIP: should infer 192.168.50.10 from static_rt and NOT touch unrelated lan2 (119.29.29.29)
	includeLan2 = true
	if _, err := c.RemoveBypass("", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	if savedDNS1 != "223.5.5.5" {
		t.Fatalf("expected lan1 dns1 restored to 223.5.5.5, got %q", savedDNS1)
	}
	if unrelatedDNS1 != "119.29.29.29" || unrelatedEdited {
		t.Fatalf("expected unrelated lan2 dns1 to remain 119.29.29.29, got %q (edited=%v)", unrelatedDNS1, unrelatedEdited)
	}
}
