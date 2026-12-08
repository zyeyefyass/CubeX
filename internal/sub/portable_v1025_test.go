package sub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestPortableAuthGuard_TokenRotationAndBoundedAntiSpoofRateLimit(t *testing.T) {
	dir := t.TempDir()
	g := NewPortableAuthGuard(dir)
	cfg1 := g.Snapshot()
	if !cfg1.Enabled || len(cfg1.Token) < 32 {
		t.Fatalf("expected enabled compact high-entropy token, got %+v", cfg1)
	}

	// Reload from disk must preserve the exact same token
	g2 := NewPortableAuthGuard(dir)
	if g2.Snapshot().Token != cfg1.Token {
		t.Fatalf("expected persisted token across reload, got %q != %q", g2.Snapshot().Token, cfg1.Token)
	}

	// Direct public IP cannot bypass rate limiting by rotating X-Forwarded-For
	for i := 1; i <= 4; i++ {
		req := httptest.NewRequest(http.MethodGet, "/sub/clash?token=wrong", nil)
		req.RemoteAddr = "203.0.113.55:44312"
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
		dec := g.VerifyRequest(req)
		if dec.Allowed || dec.StatusCode != http.StatusForbidden {
			t.Fatalf("attempt %d expected 403 Forbidden, got %+v", i, dec)
		}
	}
	req5 := httptest.NewRequest(http.MethodGet, "/sub/clash?token=wrong", nil)
	req5.RemoteAddr = "203.0.113.55:44312"
	req5.Header.Set("X-Forwarded-For", "198.51.100.99")
	dec5 := g.VerifyRequest(req5)
	if dec5.Allowed || dec5.StatusCode != http.StatusTooManyRequests || dec5.RetryAfterSec <= 0 {
		t.Fatalf("attempt 5 expected 429 cooldown with Retry-After, got %+v", dec5)
	}

	// Trusted local reverse proxy CAN differentiate client IPs via X-Forwarded-For
	reqProxy := httptest.NewRequest(http.MethodGet, "/sub/clash?token=wrong", nil)
	reqProxy.RemoteAddr = "127.0.0.1:50001"
	reqProxy.Header.Set("X-Forwarded-For", "198.51.100.200")
	decProxy := g.VerifyRequest(reqProxy)
	if decProxy.StatusCode != http.StatusForbidden {
		t.Fatalf("separate trusted proxy client IP should not inherit 203.0.113.55 cooldown, got %+v", decProxy)
	}

	// Valid Bearer token succeeds cleanly
	reqOK := httptest.NewRequest(http.MethodGet, "/sub/clash", nil)
	reqOK.RemoteAddr = "192.168.1.50:55555"
	reqOK.Header.Set("Authorization", "Bearer "+cfg1.Token)
	if decOK := g.VerifyRequest(reqOK); !decOK.Allowed || decOK.StatusCode != http.StatusOK {
		t.Fatalf("valid Bearer token rejected: %+v", decOK)
	}

	// Rotation invalidates old token immediately
	cfg2, err := g.RotateToken()
	if err != nil {
		t.Fatalf("RotateToken failed: %v", err)
	}
	if cfg2.Token == "" || cfg2.Token == cfg1.Token {
		t.Fatalf("expected new rotated token, old=%q new=%q", cfg1.Token, cfg2.Token)
	}
	reqOld := httptest.NewRequest(http.MethodGet, "/sub/clash?token="+cfg1.Token, nil)
	reqOld.RemoteAddr = "192.168.1.50:55556"
	if decOld := g.VerifyRequest(reqOld); decOld.Allowed || decOld.StatusCode != http.StatusForbidden {
		t.Fatalf("rotated old token should fail with 403, got %+v", decOld)
	}

	// Disable switch blocks even valid new token
	if _, err := g.SetEnabled(false); err != nil {
		t.Fatalf("SetEnabled(false) failed: %v", err)
	}
	reqDisabled := httptest.NewRequest(http.MethodGet, "/sub/clash?token="+cfg2.Token, nil)
	if decDis := g.VerifyRequest(reqDisabled); decDis.Allowed || decDis.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled export should reject with 403, got %+v", decDis)
	}

	// Memory bound <= portableMaxTrackedIPs
	gCap := NewPortableAuthGuard("")
	for i := 0; i < portableMaxTrackedIPs+250; i++ {
		reqFlood := httptest.NewRequest(http.MethodGet, "/sub/clash?token=bad", nil)
		reqFlood.RemoteAddr = fmt.Sprintf("203.0.%d.%d:1234", (i>>8)&0xff, i&0xff)
		_ = gCap.VerifyRequest(reqFlood)
	}
	if cnt := gCap.TrackedFailureCount(); cnt > portableMaxTrackedIPs {
		t.Fatalf("rate limiter tracking map exceeded bound %d: got %d", portableMaxTrackedIPs, cnt)
	}
}

func TestCenterHandlers_TokenProtectedAndRuleFileSafe(t *testing.T) {
	dir := t.TempDir()
	rulesDir := filepath.Join(dir, "etc", "rules")
	if err := os.MkdirAll(rulesDir, 0755); err != nil {
		t.Fatalf("mkdir rulesDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(rulesDir, "geosite-cn.srs"), []byte("srs-dummy-bytes"), 0644); err != nil {
		t.Fatalf("write dummy srs: %v", err)
	}

	ir := schema.NewDefaultIR()
	ir.Proxies = append(ir.Proxies,
		schema.ProxyNode{Name: "HK-Public", Type: "trojan", Server: "hk.example.net", Port: 443, Password: "p1"},
		schema.ProxyNode{Name: "Local-APK", Type: "socks5", Server: "127.0.0.1", Port: 35230, SubID: "custom"},
	)
	schema.SyncAllStrategyGroups(ir)

	c := NewCenterWithWorkDir(dir, func() *schema.ConfigIR { return ir })
	tok := c.AuthGuard().Snapshot().Token

	// Unauthorized returns 401
	recUnauth := httptest.NewRecorder()
	c.HandleClash(recUnauth, httptest.NewRequest(http.MethodGet, "http://192.168.1.10:2026/sub/clash", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("missing token expected 401, got %d", recUnauth.Code)
	}

	// Authorized Clash export strips cubex-probe-slot and Local-APK
	recOK := httptest.NewRecorder()
	c.HandleClash(recOK, httptest.NewRequest(http.MethodGet, "http://192.168.1.10:2026/sub/clash?token="+tok, nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("authorized /sub/clash expected 200, got %d: %s", recOK.Code, recOK.Body.String())
	}
	body := recOK.Body.String()
	if strings.Contains(body, schema.ProbeSlotGroupName) || strings.Contains(body, "Local-APK") || strings.Contains(body, "tproxy-port") {
		t.Fatalf("portable /sub/clash leaked gateway fields:\n%s", body)
	}
	if recOK.Header().Get("Subscription-Userinfo") != "" {
		t.Fatalf("expected fake Subscription-Userinfo header removed")
	}

	// Authorized rule file serving + path traversal rejection
	recRule := httptest.NewRecorder()
	c.HandleRuleFile(recRule, httptest.NewRequest(http.MethodGet, "http://192.168.1.10:2026/sub/rules/geosite-cn.srs?token="+tok, nil))
	if recRule.Code != http.StatusOK || recRule.Body.String() != "srs-dummy-bytes" {
		t.Fatalf("authorized /sub/rules failed: code=%d body=%q", recRule.Code, recRule.Body.String())
	}

	recTrav := httptest.NewRecorder()
	c.HandleRuleFile(recTrav, httptest.NewRequest(http.MethodGet, "http://192.168.1.10:2026/sub/rules/../config.ir.json?token="+tok, nil))
	if recTrav.Code != http.StatusNotFound {
		t.Fatalf("path traversal /sub/rules must return 404, got %d", recTrav.Code)
	}
}

func TestIsNonLANPlainHTTPRequest(t *testing.T) {
	lanReq := httptest.NewRequest(http.MethodGet, "http://192.168.100.10:2026/api/v1/sub/portable/info", nil)
	lanReq.Host = "192.168.100.10:2026"
	if IsNonLANPlainHTTPRequest(lanReq) {
		t.Fatalf("expected RFC1918 LAN HTTP not flagged as non-LAN plaintext")
	}

	wanPlain := httptest.NewRequest(http.MethodGet, "http://home.ddns.example.com:2026/api/v1/sub/portable/info", nil)
	wanPlain.Host = "home.ddns.example.com:2026"
	if !IsNonLANPlainHTTPRequest(wanPlain) {
		t.Fatalf("expected public domain plaintext HTTP flagged as non-LAN plaintext high risk")
	}

	wanHTTPSProxy := httptest.NewRequest(http.MethodGet, "http://home.ddns.example.com/api/v1/sub/portable/info", nil)
	wanHTTPSProxy.Host = "home.ddns.example.com"
	wanHTTPSProxy.RemoteAddr = "127.0.0.1:45678"
	wanHTTPSProxy.Header.Set("X-Forwarded-Proto", "https")
	if IsNonLANPlainHTTPRequest(wanHTTPSProxy) {
		t.Fatalf("expected HTTPS behind trusted local reverse proxy not flagged as plaintext HTTP")
	}
}
