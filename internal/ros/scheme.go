package ros

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
)

// NormalizeROSScheme normalizes explicit RouterOS REST schemes ("http" or "https"),
// treating empty or "auto" values as "" (automatic detection).
func NormalizeROSScheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "http":
		return "http"
	case "https":
		return "https"
	default:
		return ""
	}
}

// ResolveROSSchemeCandidates returns ordered scheme candidates ("http", "https")
// for communicating with RouterOS REST API on the given port.
// Standard port 80 uses "http", port 443 uses "https", and custom ports (e.g. 5299, 8443)
// honor a persisted scheme hint or default to HTTP-first with automatic HTTPS fallback.
func ResolveROSSchemeCandidates(port, configuredScheme string) []string {
	pref := NormalizeROSScheme(configuredScheme)
	if pref == "https" {
		return []string{"https", "http"}
	}
	if pref == "http" {
		return []string{"http", "https"}
	}

	p := sanitizeROSPort(port)
	switch p {
	case "443":
		return []string{"https", "http"}
	case "80":
		return []string{"http"}
	default:
		return []string{"http", "https"}
	}
}

// BuildROSURLWithScheme constructs a RouterOS REST URL for a specific scheme ("http" or "https"),
// rejecting SSH port 22 and invalid port numbers.
func BuildROSURLWithScheme(host, port, scheme, apiPath string) (string, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return "", fmt.Errorf("RouterOS not configured")
	}
	p := strings.TrimSpace(port)
	if p == "22" {
		return "", fmt.Errorf("RouterOS REST API 不能使用 SSH 端口 22，请填写 80 (www) 或 443 (www-ssl)")
	}
	if p == "" || p == "0" {
		p = "80"
	}
	if pNum, err := strconv.Atoi(p); err != nil || pNum < 1 || pNum > 65535 {
		return "", fmt.Errorf("无效 RouterOS 端口: %s", p)
	}
	sch := NormalizeROSScheme(scheme)
	if sch == "" {
		cands := ResolveROSSchemeCandidates(p, "")
		sch = cands[0]
	}
	return fmt.Sprintf("%s://%s/rest/%s", sch, net.JoinHostPort(h, p), strings.TrimPrefix(apiPath, "/")), nil
}

// IsROSProtocolMismatchErr reports whether a transport error indicates talking HTTP to an HTTPS
// port or HTTPS to a plain HTTP port (including short probe timeout when a TLS server stalls on HTTP bytes).
func IsROSProtocolMismatchErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "connection refused") ||
		strings.Contains(low, "no route to host") ||
		strings.Contains(low, "network is unreachable") {
		return false
	}
	for _, needle := range []string{
		"http response to https client",
		"http request to an https server",
		"first record does not look like a tls handshake",
		"tls:",
		"malformed http",
		"net/http: http/1.x transport connection broken",
		"unsupported protocol scheme",
		"oversized record received",
		"eof",
		"connection reset by peer",
		"forcibly closed by the remote host",
		"remote error",
		"context deadline exceeded",
		"client.timeout exceeded",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// IsROSHTTPMismatchResponse reports whether an HTTP response body indicates plain HTTP
// was sent to an HTTPS/TLS endpoint (e.g. Go httptest TLS server HTTP 400).
func IsROSHTTPMismatchResponse(statusCode int, body []byte) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, "http request to an https server")
}
