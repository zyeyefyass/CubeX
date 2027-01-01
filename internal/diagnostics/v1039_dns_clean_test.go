package diagnostics

import "testing"

func TestV1039_DNSCleanCheckHonestOfflineAndIPv4Only(t *testing.T) {
	// Offline environment must return skip, never fake green pass
	offline := runDNSCleanCheck(false, true, "127.0.0.1:53")
	if offline.Status != "skip" {
		t.Fatalf("expected skip when offline, got %+v", offline)
	}

	// Closed local port must return info, never fake green pass
	closed := runDNSCleanCheck(true, false, "127.0.0.1:1")
	if closed.Status != "info" {
		t.Fatalf("expected info when local DNS unreachable, got %+v", closed)
	}
}
