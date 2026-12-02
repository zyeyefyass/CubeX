package engine

import "testing"

func TestV1007_DiagLogPreservesNodeHandshakeFailures(t *testing.T) {
	cases := []string{
		"outbound/hysteria2[hy2]: quic handshake timeout: context deadline exceeded",
		"x509: certificate signed by unknown authority",
		"authenticate failed for hysteria2 server",
	}
	for _, line := range cases {
		if !isDNSDiagRelevantLine(line) {
			t.Fatalf("expected diag filter to preserve node failure line: %q", line)
		}
	}
}
