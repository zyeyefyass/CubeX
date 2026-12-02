package main

import "testing"

func TestShouldListenPort80_DefaultDisabled(t *testing.T) {
	t.Setenv("CUBEX_ENABLE_PORT80", "")
	if shouldListenPort80(":2026") {
		t.Fatal("default shouldListenPort80(:2026) must be false to never hijack host port 80 (e.g. fnOS trim_nginx)")
	}
	if shouldListenPort80("0.0.0.0:2026") {
		t.Fatal("default shouldListenPort80(0.0.0.0:2026) must be false")
	}

	t.Setenv("CUBEX_ENABLE_PORT80", "1")
	if !shouldListenPort80(":2026") {
		t.Fatal("explicit CUBEX_ENABLE_PORT80=1 should allow port 80 on non-80 listenAddr")
	}
	if shouldListenPort80(":80") || shouldListenPort80("0.0.0.0:80") {
		t.Fatal("listenAddr already on :80 must not spawn duplicate port 80 listener")
	}
}
