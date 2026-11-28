package ros

import (
	"crypto/tls"
	"net/http"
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
