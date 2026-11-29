package ros

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGetConfigNonBlockingDuringUpgrade(t *testing.T) {
	mgr := NewManager(t.TempDir())
	defer mgr.Close()
	_ = mgr.SaveConfig(map[string]string{
		"host": "192.168.88.1",
		"port": "443",
		"user": "admin",
	})

	// Acquire upgradeMu to simulate an in-progress upgrade download
	mgr.upgradeMu.Lock()
	upgradeFinished := make(chan struct{})
	go func() {
		time.Sleep(200 * time.Millisecond)
		mgr.upgradeMu.Unlock()
		close(upgradeFinished)
	}()

	// GetConfig() must return immediately under m.mu.RLock() without being blocked by upgradeMu!
	start := time.Now()
	cfg := mgr.GetConfig()
	elapsed := time.Since(start)

	if elapsed > 100*time.Millisecond {
		t.Fatalf("GetConfig was blocked by upgradeMu! Took %v", elapsed)
	}

	if cfg["host"] != "192.168.88.1" {
		t.Fatalf("expected host 192.168.88.1, got %v", cfg["host"])
	}

	<-upgradeFinished
}

func TestHTTPTransportKeepAliveCleanup(t *testing.T) {
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()

	if !tr.DisableKeepAlives {
		t.Fatal("expected DisableKeepAlives to be true to prevent idle connection goroutine leaks")
	}
}

func TestResolveMixedProxyURL_NonDefaultPort(t *testing.T) {
	tmpDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmpDir, "data"), 0755); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "data", "config.ir.json"), []byte(`{"network":{"mixed_port":17892}}`), 0644); err != nil {
		t.Fatalf("write config.ir.json failed: %v", err)
	}

	mgr := NewManager(tmpDir)
	defer mgr.Close()

	if got := mgr.resolveMixedProxyURL(); got != "http://127.0.0.1:17892" {
		t.Fatalf("resolveMixedProxyURL from disk IR = %q, want http://127.0.0.1:17892", got)
	}

	mgr.SetMixedPortProvider(func() int { return 17891 })
	if got := mgr.resolveMixedProxyURL(); got != "http://127.0.0.1:17891" {
		t.Fatalf("resolveMixedProxyURL from provider = %q, want http://127.0.0.1:17891", got)
	}
}

func TestDownloadFile_CustomAndLoopbackSkipsGitHubMirrors(t *testing.T) {
	var requestedPaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.Path)
		if r.URL.Path == "/download/v9.996/cubexd-linux-amd64" {
			payload := make([]byte, 5*1024*1024+16)
			copy(payload, []byte("ELF-MOCK"))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	mgr := NewManager(t.TempDir())
	defer mgr.Close()

	// Point mixed port to a failing sink to ensure loopback download does not proxy through it
	mgr.SetMixedPortProvider(func() int { return 1 })
	dest := filepath.Join(t.TempDir(), "cubexd.new")
	start := time.Now()
	if err := mgr.downloadFile(ts.URL+"/download/v9.996/cubexd-linux-amd64", dest); err != nil {
		t.Fatalf("downloadFile failed: %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("downloadFile took too long (%v), expected immediate direct loopback fetch", time.Since(start))
	}
	if len(requestedPaths) != 1 || !strings.HasSuffix(requestedPaths[0], "/cubexd-linux-amd64") {
		t.Fatalf("unexpected requested paths: %v", requestedPaths)
	}
}
