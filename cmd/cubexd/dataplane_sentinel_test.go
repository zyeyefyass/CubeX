package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func buildMockDNSAResponse(req []byte, rcode byte, ip4 []byte) []byte {
	resp := make([]byte, 0, len(req)+16)
	resp = append(resp, req[0], req[1])
	resp = append(resp, 0x81, 0x80|(rcode&0x0f))
	resp = append(resp, 0x00, 0x01) // QDCOUNT=1
	if rcode == 0 && len(ip4) == 4 {
		resp = append(resp, 0x00, 0x01) // ANCOUNT=1
	} else {
		resp = append(resp, 0x00, 0x00)
	}
	resp = append(resp, 0x00, 0x00, 0x00, 0x00)
	resp = append(resp, req[12:]...)
	if rcode == 0 && len(ip4) == 4 {
		resp = append(resp,
			0xc0, 0x0c, // pointer to QNAME
			0x00, 0x01, // TYPE A
			0x00, 0x01, // CLASS IN
			0x00, 0x00, 0x00, 0x05, // TTL 5s
			0x00, 0x04, // RDLENGTH 4
			ip4[0], ip4[1], ip4[2], ip4[3],
		)
	}
	return resp
}

func TestV1011_SyntheticDNSSentinelStrictValidation(t *testing.T) {
	runMock := func(rcode byte, ip4 []byte) bool {
		pc, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen udp failed: %v", err)
		}
		defer pc.Close()
		go func() {
			buf := make([]byte, 512)
			n, addr, err := pc.ReadFrom(buf)
			if err != nil || n < 12 {
				return
			}
			_, _ = pc.WriteTo(buildMockDNSAResponse(buf[:n], rcode, ip4), addr)
		}()
		port := pc.LocalAddr().(*net.UDPAddr).Port
		return probeSyntheticDNSSentinel("127.0.0.1", port, 300*time.Millisecond)
	}

	if !runMock(0, []byte{127, 0, 20, 26}) {
		t.Fatal("expected synthetic DNS sentinel PASS for NOERROR + 127.0.20.26")
	}
	if runMock(2, nil) {
		t.Fatal("expected synthetic DNS sentinel FAIL for SERVFAIL")
	}
	if runMock(0, []byte{198, 18, 0, 1}) {
		t.Fatal("expected synthetic DNS sentinel FAIL for wrong Fake-IP answer")
	}
}

func TestV1011_DataplaneAPIEndpointAuthExemptAndCompilerInjection(t *testing.T) {
	// 1. Auth middleware must exempt /api/v1/health/dataplane so router Netwatch/watchdog works even with password lock
	authMgr := NewConsoleAuthManager(t.TempDir())
	if err := authMgr.SetPassword("admin", "SuperSecret123!"); err != nil {
		t.Fatalf("SetPassword failed: %v", err)
	}
	engMgr := engine.NewManager(t.TempDir(), schema.NewDefaultIR())
	srv := &Server{engMgr: engMgr}
	srv.dataplaneSnapshot.Store(&DataplaneHealthSnapshot{
		Status:         "ok",
		State:          "healthy",
		Healthy:        true,
		ActiveEngine:   "mihomo",
		CoreAlive:      true,
		ClashAPI:       true,
		TunReady:       true,
		DNSService:     true,
		DNSSentinel:    true,
		SentinelDomain: compiler.CubexHealthSentinelHost,
		SentinelIP:     compiler.CubexHealthSentinelIPv4,
		CheckedAt:      time.Now().Format(time.RFC3339),
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health/dataplane", srv.healthzDataplaneHandler())
	protected := authMiddleware(authMgr, mux)

	rec := httptest.NewRecorder()
	protected.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health/dataplane", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 without auth for /api/v1/health/dataplane, got %d", rec.Code)
	}
	var snap DataplaneHealthSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal dataplane snapshot failed: %v", err)
	}
	if !snap.DNSSentinel || snap.SentinelDomain != "health.cubex.local" || snap.SentinelIP != "127.0.20.26" {
		t.Fatalf("unexpected sentinel snapshot: %+v", snap)
	}

	// 2. Host manager with iKuai enabled but NO password in memory must degrade gracefully without disk persistence
	hm := host.NewManager(t.TempDir())
	_ = hm.SaveConfig(host.HostConfig{
		Enabled:      true,
		Host:         "192.168.100.1",
		Port:         80,
		User:         "admin",
		Password:     "",
		PlatformType: "ikuai",
	})
	acted, notice, _, err := hm.SetIKuaiDataplaneEscape(true)
	if err != nil || acted || notice == "" {
		t.Fatalf("expected graceful fallback notice when memory has no iKuai password, got acted=%v notice=%q err=%v", acted, notice, err)
	}
}
