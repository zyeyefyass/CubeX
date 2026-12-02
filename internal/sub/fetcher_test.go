package sub

import (
	"bytes"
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
