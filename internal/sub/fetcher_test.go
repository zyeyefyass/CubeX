package sub

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFetcherErrorAttribution(t *testing.T) {
	f := NewFetcher()

	t.Run("http_status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()
		_, err := f.doFetch(srv.URL+"/api/sub?token=secret123", f.client)
		cat, dom, _ := ClassifyFetchError(err)
		if cat != "http_status" {
			t.Fatalf("category = %q, want http_status (err=%v)", cat, err)
		}
		if dom != "127.0.0.1" {
			t.Fatalf("domain = %q, want 127.0.0.1", dom)
		}
		if strings.Contains(err.Error(), "secret123") {
			t.Fatalf("error leaked subscription query token: %v", err)
		}
	})

	t.Run("parse_failed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<html>502 Bad Gateway</html>"))
		}))
		defer srv.Close()
		_, err := f.doFetch(srv.URL+"/sub?token=abc", f.client)
		cat, _, _ := ClassifyFetchError(err)
		if cat != "parse_failed" {
			t.Fatalf("category = %q, want parse_failed (err=%v)", cat, err)
		}
	})

	t.Run("body_too_large", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			chunk := bytes.Repeat([]byte("A"), 1024*1024)
			for i := 0; i < 16; i++ {
				_, _ = w.Write(chunk)
			}
		}))
		defer srv.Close()
		_, err := f.doFetch(srv.URL, f.client)
		cat, _, _ := ClassifyFetchError(err)
		if cat != "body_too_large" {
			t.Fatalf("category = %q, want body_too_large (err=%v)", cat, err)
		}
	})

	t.Run("dns_failed", func(t *testing.T) {
		cat := classifyRawErrorString(&net.DNSError{Err: "no such host", Name: "bad.invalid"})
		if cat != "dns_failed" {
			t.Fatalf("category = %q, want dns_failed", cat)
		}
	})

	t.Run("connect_timeout", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}))
		defer srv.Close()
		shortClient := &http.Client{Timeout: 50 * time.Millisecond}
		_, err := f.doFetch(srv.URL+"?token=SECRET_TOK", shortClient)
		cat, _, _ := ClassifyFetchError(err)
		if cat != "connect_timeout" {
			t.Fatalf("category = %q, want connect_timeout (err=%v)", cat, err)
		}
		if strings.Contains(err.Error(), "SECRET_TOK") {
			t.Fatalf("expected error string desensitized without URL token, got %q", err.Error())
		}
	})

	t.Run("tls_failed", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer srv.Close()
		strictClient := &http.Client{
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: false}},
		}
		_, err := f.doFetch(srv.URL, strictClient)
		cat, _, _ := ClassifyFetchError(err)
		if cat != "tls_failed" {
			t.Fatalf("category = %q, want tls_failed (err=%v)", cat, err)
		}
		var fe *FetchError
		if !errors.As(err, &fe) {
			t.Fatalf("expected *FetchError")
		}
	})

	t.Run("v1015_detailed_http_403_empty_and_html_hint", func(t *testing.T) {
		srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv403.Close()
		_, err403 := f.doFetch(srv403.URL, f.client)
		cat, _, _, code, hint := ClassifyFetchErrorDetails(err403)
		if cat != "http_status" || code != 403 || !strings.Contains(hint, "403") {
			t.Fatalf("unexpected 403 attribution: cat=%q code=%d hint=%q", cat, code, hint)
		}

		srvEmpty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("   \r\n "))
		}))
		defer srvEmpty.Close()
		_, errEmpty := f.doFetch(srvEmpty.URL, f.client)
		catE, _, _, _, hintE := ClassifyFetchErrorDetails(errEmpty)
		if catE != "empty_body" || !strings.Contains(hintE, "空白") {
			t.Fatalf("unexpected empty attribution: cat=%q hint=%q", catE, hintE)
		}

		srvHTML := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Cloudflare Challenge</body></html>"))
		}))
		defer srvHTML.Close()
		_, errHTML := f.doFetch(srvHTML.URL, f.client)
		catH, _, _, _, hintH := ClassifyFetchErrorDetails(errHTML)
		if catH != "parse_failed" || !strings.Contains(hintH, "网页") {
			t.Fatalf("unexpected html attribution: cat=%q hint=%q", catH, hintH)
		}
	})
}

func TestV1023_RestrainedMultiUAFallbackAndCircuitBreak(t *testing.T) {
	t.Run("fallback_ua_succeeds_within_3_requests_with_backoff", func(t *testing.T) {
		var seenUAs []string
		var hitTimes []time.Time
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenUAs = append(seenUAs, r.Header.Get("User-Agent"))
			hitTimes = append(hitTimes, time.Now())
			if len(seenUAs) < 2 {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("<html><body>Please use another client</body></html>"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ@node-hk-01.example.com:443#Node-HK-01"))
		}))
		defer srv.Close()

		f := NewFetcherWithOptions(FetchOptions{
			UABackoff:       520 * time.Millisecond,
			ProxyReadyCheck: func(ctx context.Context) (string, bool) { return "", false },
		})
		res, err := f.FetchWithContext(t.Context(), srv.URL+"/sub?token=secret_v1023")
		if err != nil || res == nil || res.NodeCount != 1 {
			t.Fatalf("expected UA fallback success with 1 node, got res=%+v err=%v", res, err)
		}
		if len(seenUAs) != 2 || seenUAs[0] == seenUAs[1] {
			t.Fatalf("expected 2 distinct UAs attempted, got %v", seenUAs)
		}
		if elapsed := hitTimes[1].Sub(hitTimes[0]); elapsed < 500*time.Millisecond {
			t.Fatalf("expected backoff >= 500ms between UA retries, got %v", elapsed)
		}
	})

	t.Run("hard_limit_max_3_ua_requests_on_persistent_html", func(t *testing.T) {
		attempts := 0
		proxyChecked := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Challenge</body></html>"))
		}))
		defer srv.Close()

		f := NewFetcherWithOptions(FetchOptions{
			UABackoff: 5 * time.Millisecond,
			ProxyReadyCheck: func(ctx context.Context) (string, bool) {
				proxyChecked++
				return "", false
			},
		})
		_, err := f.FetchWithContext(t.Context(), srv.URL+"/api/v1?token=tok_hidden")
		if err == nil {
			t.Fatalf("expected error on persistent HTML challenge")
		}
		if attempts != 3 {
			t.Fatalf("expected strictly <= 3 UA requests on direct fetch, got %d", attempts)
		}
		if proxyChecked != 1 {
			t.Fatalf("expected proxy readiness probe called once after HTML challenge exhaustion, got %d", proxyChecked)
		}
		if strings.Contains(err.Error(), "tok_hidden") {
			t.Fatalf("token leaked in error: %v", err)
		}
	})

	t.Run("explicit_refusal_401_403_404_410_429_stops_immediately_without_ua_or_proxy", func(t *testing.T) {
		for _, code := range []int{401, 403, 404, 410, 429} {
			attempts := 0
			proxyChecked := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts++
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				_, _ = w.Write([]byte(`{"error":"invalid token or access denied"}`))
			}))
			f := NewFetcherWithOptions(FetchOptions{
				UABackoff: 5 * time.Millisecond,
				ProxyReadyCheck: func(ctx context.Context) (string, bool) {
					proxyChecked++
					return "http://127.0.0.1:7890", true
				},
			})
			_, err := f.FetchWithContext(t.Context(), srv.URL+"/sub?token=secret999")
			srv.Close()
			if err == nil {
				t.Fatalf("HTTP %d: expected error", code)
			}
			if attempts != 1 {
				t.Fatalf("HTTP %d: expected immediate stop after 1 request, got %d", code, attempts)
			}
			if proxyChecked != 0 {
				t.Fatalf("HTTP %d: expected 0 proxy fallback probes on explicit refusal, got %d", code, proxyChecked)
			}
			cat, dom, usedProxy, gotCode, hint := ClassifyFetchErrorDetails(err)
			if cat != "http_status" || gotCode != code || usedProxy || hint == "" || dom != "127.0.0.1" {
				t.Fatalf("HTTP %d: bad attribution cat=%q code=%d usedProxy=%v dom=%q hint=%q", code, cat, gotCode, usedProxy, dom, hint)
			}
		}
	})

	t.Run("proxy_ready_check_skips_dead_proxy_fast", func(t *testing.T) {
		proxyCalled := false
		f := NewFetcherWithOptions(FetchOptions{
			UABackoff: 5 * time.Millisecond,
			ProxyReadyCheck: func(ctx context.Context) (string, bool) {
				proxyCalled = true
				return "", false
			},
		})
		start := time.Now()
		// Close immediately on dead local port to trigger direct network error
		_, err := f.FetchWithContext(t.Context(), "http://127.0.0.1:1/sub?token=secret_p")
		elapsed := time.Since(start)
		if err == nil {
			t.Fatalf("expected network error on unreachable port")
		}
		if !proxyCalled {
			t.Fatalf("expected ProxyReadyCheck to be consulted")
		}
		if elapsed > 2*time.Second {
			t.Fatalf("expected fast fail without 20s proxy block, took %v", elapsed)
		}
		if strings.Contains(err.Error(), "secret_p") {
			t.Fatalf("error leaked subscription secret: %v", err)
		}
	})
}
