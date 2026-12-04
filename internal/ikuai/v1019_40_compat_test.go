package ikuai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestV1019_SanitizeJSONNilPreservesStrings(t *testing.T) {
	raw := []byte(`{"code":20000,"message":"vanilla nil in string stays \"nil\"","results":{"data":[{"id":1,"extra":nil,"tag":"none_nil"}]}}`)
	cleaned := sanitizeIKuaiJSONNil(raw)

	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Results struct {
			Data []map[string]any `json:"data"`
		} `json:"results"`
	}
	if err := json.Unmarshal(cleaned, &parsed); err != nil {
		t.Fatalf("expected cleaned JSON to parse cleanly, err=%v, cleaned=%s", err, string(cleaned))
	}
	if !strings.Contains(parsed.Message, `"nil"`) || parsed.Message == "vanilla null" {
		t.Fatalf("string literal containing nil was corrupted: %q", parsed.Message)
	}
	if parsed.Results.Data[0]["extra"] != nil {
		t.Fatalf("expected bare nil to decode as JSON null/Go nil, got %#v", parsed.Results.Data[0]["extra"])
	}
	if parsed.Results.Data[0]["tag"] != "none_nil" {
		t.Fatalf("unexpected tag mutation: %v", parsed.Results.Data[0]["tag"])
	}
	resp := RPCResponse{Code: parsed.Code}
	if !resp.IsSuccess() {
		t.Fatalf("expected Code=20000 to be treated as success")
	}
}

func TestV1019_CustomHTTPSPortLoginAndStripIntOnEdit(t *testing.T) {
	var dhcpEditPayload map[string]any
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "tls_custom_sess"})
			_, _ = w.Write([]byte(`{"code":20000,"message":"Success","data":nil}`))
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.FuncName {
		case "dhcp_server":
			switch req.Action {
			case "show":
				_, _ = w.Write([]byte(`{"code":0,"results":{"data":[{"id":1,"interface":"lan1","dns1":"223.5.5.5","dns1_int":3741664517,"dns2":"","gateway":"192.168.10.1","gateway_int":3232238081}],"extra":nil}}`))
			case "edit":
				if m, ok := req.Param.(map[string]any); ok {
					dhcpEditPayload = m
				}
				_, _ = w.Write([]byte(`{"code":20000,"message":"ok"}`))
			}
		case "static_rt":
			if req.Action == "show" {
				_, _ = w.Write([]byte(`{"code":0,"results":{"data":[{"id":5,"dst_addr":"198.18.0.0","netmask":"255.254.0.0","gateway":"192.168.10.250","tagname":"CubeX-Bypass"}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"code":20000,"message":"ok"}`))
			}
		default:
			_, _ = w.Write([]byte(`{"code":0,"results":{"data":[]}}`))
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port()) // 非 443/8443 随机 TLS 端口
	client := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})

	if _, err := client.ApplyBypass("192.168.10.250"); err != nil {
		t.Fatalf("ApplyBypass over custom HTTPS port failed: %v", err)
	}
	if !client.useHTTPS {
		t.Fatalf("expected client.useHTTPS=true after custom TLS port login")
	}
	if dhcpEditPayload == nil {
		t.Fatalf("expected dhcp_server edit call")
	}
	for k := range dhcpEditPayload {
		if strings.HasSuffix(k, "_int") {
			t.Fatalf("expected read-only %q field to be stripped from edit payload", k)
		}
	}
	if dhcpEditPayload["dns1"] != "192.168.10.250" {
		t.Fatalf("expected dns1=192.168.10.250, got %v", dhcpEditPayload["dns1"])
	}
}

func TestV1019_StreamIPPortMultiWANInspectExemptAndRemove(t *testing.T) {
	hasIPPortExemption := false
	deletedIPPortID := ""

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Action/login" {
			http.SetCookie(w, &http.Cookie{Name: "sess_key", Value: "v4_ipport_sess"})
			_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
			return
		}
		var req RPCRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.FuncName {
		case "stream_ip":
			// 模拟部分 4.0 固件仅开放 stream_ipport、禁用 stream_ip
			_, _ = w.Write([]byte(`{"code":10014,"message":"func not supported"}`))
		case "stream_ipport":
			switch req.Action {
			case "show":
				rows := []map[string]any{
					{
						"id":        11,
						"tagname":   "wan2_five_tuple",
						"interface": "wan2",
						"mode":      6,
						"dst_addr":  map[string]any{"custom": []string{"0.0.0.0/0"}, "object": []string{}},
						"comment":   "multiwan",
					},
				}
				if hasIPPortExemption {
					rows = append(rows, map[string]any{
						"id":        12,
						"tagname":   "CubeX-MultiWAN",
						"interface": "lan1",
						"mode":      0,
						"dst_addr":  map[string]any{"custom": []string{"198.18.0.0/15"}, "object": []string{}},
						"comment":   "CubeX-MultiWAN-Exempt",
					})
				}
				b, _ := json.Marshal(map[string]any{"data": rows})
				_, _ = fmt.Fprintf(w, `{"code":0,"results":%s}`, string(b))
			case "add":
				m, _ := req.Param.(map[string]any)
				if mode, ok := m["mode"].(float64); ok && mode == 5 {
					t.Fatalf("must never emit deprecated iKuai 4.0.210+ mode=5")
				}
				if isCubeXMultiWANRecord(m) {
					hasIPPortExemption = true
				}
				_, _ = w.Write([]byte(`{"code":0,"rowid":12}`))
			case "del":
				if m, ok := req.Param.(map[string]any); ok {
					deletedIPPortID = fmt.Sprintf("%v", m["id"])
					if deletedIPPortID == "12" {
						hasIPPortExemption = false
					}
				}
				_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
			}
		case "dhcp_server":
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "interface": "lan1", "dns1": "192.168.1.20", "gateway": "192.168.1.1"}}})
			_, _ = fmt.Fprintf(w, `{"code":0,"results":%s}`, string(b))
		case "static_rt":
			b, _ := json.Marshal(map[string]any{"data": []map[string]any{{"id": 1, "dst_addr": "198.18.0.0", "netmask": "255.254.0.0", "gateway": "192.168.1.20", "tagname": "CubeX-Bypass"}}})
			_, _ = fmt.Fprintf(w, `{"code":0,"results":%s}`, string(b))
		default:
			_, _ = w.Write([]byte(`{"code":0,"results":{"data":[]}}`))
		}
	}))
	defer ts.Close()

	u, _ := url.Parse(ts.URL)
	port, _ := strconv.Atoi(u.Port())
	c := NewClient(Config{Host: u.Hostname(), Port: port, User: "admin", Password: "pwd"})

	// 1. Inspect detects stream_ipport rule and initially sees FakeIPProtected=false
	info, err := c.InspectMultiWANPolicy("192.168.1.20")
	if err != nil {
		t.Fatalf("InspectMultiWANPolicy failed: %v", err)
	}
	if !info.HasMultiWAN || info.FakeIPProtected {
		t.Fatalf("expected HasMultiWAN=true and FakeIPProtected=false, got %+v", info)
	}

	// 2. ApplyMultiWANExemption falls back to stream_ipport and avoids mode=5
	logs, err := c.ApplyMultiWANExemption("192.168.1.20", "lan1")
	if err != nil || !hasIPPortExemption {
		t.Fatalf("expected stream_ipport exemption added, logs=%v err=%v", logs, err)
	}

	// 3. Re-inspect now reports FakeIPProtected=true
	info2, err := c.InspectMultiWANPolicy("192.168.1.20")
	if err != nil || !info2.FakeIPProtected {
		t.Fatalf("expected FakeIPProtected=true after exemption, got %+v err=%v", info2, err)
	}

	// 4. RemoveBypass cleanly removes stream_ipport rule id=12
	if _, err := c.RemoveBypass("192.168.1.20", "223.5.5.5"); err != nil {
		t.Fatalf("RemoveBypass failed: %v", err)
	}
	if deletedIPPortID != "12" || hasIPPortExemption {
		t.Fatalf("expected stream_ipport rule id=12 deleted, got deleted=%q has=%v", deletedIPPortID, hasIPPortExemption)
	}
}
