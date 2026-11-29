package diagnostics

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestDiagnosticsEngine(t *testing.T) {
	eng := NewEngine()
	rep := eng.RunFullDiagnostic("127.0.0.1", "127.0.0.1:7890", "mihomo")

	if len(rep.Checks) < 6 {
		t.Fatalf("expected at least 6 diagnostic checks, got %d", len(rep.Checks))
	}
	if rep.Score <= 0 || rep.Score > 100 {
		t.Fatalf("unexpected score: %d", rep.Score)
	}
	if rep.Summary == "" {
		t.Fatalf("summary should not be empty")
	}

	cached := eng.GetCachedReport()
	if cached == nil || cached.Score != rep.Score {
		t.Fatalf("cached report mismatch")
	}
}

func TestDiagnosticsEngine_NonDefaultPorts(t *testing.T) {
	// Start a custom mixed proxy TCP listener on an ephemeral non-7890 port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	var flushed atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/cache/fakeip/flush" {
			flushed.Store(true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	eng := NewEngine()
	rep := eng.RunFullDiagnostic("127.0.0.1", ln.Addr().String(), "sing-box")
	foundProxyPass := false
	for _, c := range rep.Checks {
		if c.ID == "proxy_connectivity" && c.Status == "pass" {
			foundProxyPass = true
			break
		}
	}
	if !foundProxyPass {
		t.Fatalf("expected proxy_connectivity check to pass on dynamic port %s", ln.Addr().String())
	}

	if _, err := eng.TriggerFastSelfHealWithClashBase(ts.URL); err != nil {
		t.Fatalf("TriggerFastSelfHealWithClashBase failed: %v", err)
	}
	if !flushed.Load() {
		t.Fatalf("expected TriggerFastSelfHealWithClashBase to hit %s/cache/fakeip/flush", ts.URL)
	}
}
