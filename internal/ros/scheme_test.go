package ros

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestResolveROSSchemeCandidates(t *testing.T) {
	cases := []struct {
		port   string
		pref   string
		expect []string
	}{
		{"80", "", []string{"http"}},
		{"443", "", []string{"https", "http"}},
		{"5299", "", []string{"http", "https"}},
		{"8443", "", []string{"http", "https"}},
		{"5299", "https", []string{"https", "http"}},
		{"5299", "http", []string{"http", "https"}},
	}
	for _, tc := range cases {
		got := ResolveROSSchemeCandidates(tc.port, tc.pref)
		if !reflect.DeepEqual(got, tc.expect) {
			t.Fatalf("ResolveROSSchemeCandidates(%q, %q) = %v, want %v", tc.port, tc.pref, got, tc.expect)
		}
	}
}

func TestROS_Port22Rejected(t *testing.T) {
	if _, err := BuildROSURLWithScheme("192.168.88.1", "22", "http", "system/resource"); err == nil || !strings.Contains(err.Error(), "22") {
		t.Fatalf("expected SSH port 22 to be rejected, got err=%v", err)
	}
}

func TestROS_CustomHTTP5299_EndToEnd(t *testing.T) {
	var schemeHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&schemeHits, 1)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.22.1", "board-name": "RB5009"})
		case r.Method == http.MethodGet && r.URL.Path == "/rest/routing/table":
			_ = json.NewEncoder(w).Encode([]map[string]any{{".id": "*T1", "name": "cubex", "fib": "true"}})
		case r.Method == http.MethodGet && r.URL.Path == "/rest/container":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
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

	if err := mgr.SaveConfig(map[string]string{
		"host":     host,
		"port":     port,
		"user":     "admin",
		"password": "secret",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := mgr.ApplyRouting("192.168.88.2"); err != nil {
		t.Fatalf("expected custom plain HTTP ROS port %s to succeed without TLS handshake error, got: %v", port, err)
	}
	if _, err := mgr.InspectRouting(); err != nil {
		t.Fatalf("expected InspectRouting to succeed on HTTP custom port, got: %v", err)
	}
	if got := mgr.GetConfig()["scheme"]; got != "http" {
		t.Fatalf("expected remembered working scheme='http', got %q", got)
	}
	if atomic.LoadInt32(&schemeHits) == 0 {
		t.Fatalf("expected HTTP server to receive REST calls")
	}
}

func TestROS_CustomTLSFallback_PersistsScheme(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rest/system/resource" {
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.25.3", "board-name": "CHR"})
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{})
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
		"password": "secret",
	})

	connected, ver := mgr.checkROSConnection()
	if !connected || !strings.Contains(ver, "7.25.3") {
		t.Fatalf("expected HTTP->HTTPS fallback to succeed on TLS server port %s, connected=%v ver=%q", port, connected, ver)
	}
	if got := mgr.GetConfig()["scheme"]; got != "https" {
		t.Fatalf("expected scheme to persist as 'https' after successful fallback, got %q", got)
	}
}

func TestROS_FailedProbePreservesValidConfig(t *testing.T) {
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	if err := mgr.SaveConfig(map[string]string{
		"host":     "127.0.0.1",
		"port":     "5299",
		"scheme":   "http",
		"user":     "admin",
		"password": "secret",
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate temporary connection refusal (unreachable port)
	_ = mgr.SaveConfig(map[string]string{
		"host":   "127.0.0.1",
		"port":   "1",
		"scheme": "http",
		"user":   "admin",
	})
	_, _ = mgr.GetROS("system/resource")
	if got := mgr.GetConfig()["scheme"]; got != "http" {
		t.Fatalf("expected failed probe not to overwrite explicit/valid scheme, got %q", got)
	}
}

func TestROS_ContainerMemoryFieldGracefulDegradation(t *testing.T) {
	var patched []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/rest/system/resource":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "7.22.1"})
		case r.Method == http.MethodGet && r.URL.Path == "/rest/container":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				".id":            "*1",
				"name":           "cubex",
				"tag":            "fyasshole/cubex:latest",
				"restart-policy": "",
				"memory-high":    "unlimited",
				"memory-max":     "unlimited",
			}})
		case r.Method == http.MethodPatch && r.URL.Path == "/rest/container/*1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			for k := range body {
				patched = append(patched, k)
			}
			// Simulate combined patch or memory-max rejected on older/restricted ROS while restart-policy & memory-high succeed individually
			if _, hasMemMax := body["memory-max"]; hasMemMax {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"detail":"unknown parameter memory-max"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{})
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

	res, err := mgr.applyRoutingLocked("192.168.88.2")
	if err != nil {
		t.Fatalf("expected applyRoutingLocked to degrade gracefully on unsupported container field, got err=%v", err)
	}
	if res == nil {
		t.Fatalf("expected non-nil RoutingResult")
	}
	joined := strings.Join(patched, ",")
	if !strings.Contains(joined, "restart-policy") || !strings.Contains(joined, "memory-high") {
		t.Fatalf("expected independent fallback patches for restart-policy & memory-high, got patched=%v", patched)
	}
	actionsJoined := strings.Join(res.Actions, "\n")
	if !strings.Contains(actionsJoined, "兼容降级") {
		t.Fatalf("expected graceful degradation log message in Actions, got %v", res.Actions)
	}
}
