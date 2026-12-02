package main

import (
	"strings"
	"testing"
)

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

	t.Setenv("CUBEX_HOST_PLATFORM", "fnos")
	t.Setenv("CUBEX_ENABLE_PORT80", "1")
	if shouldListenPort80(":2026") {
		t.Fatal("fnOS host platform must force shouldListenPort80 to false even when CUBEX_ENABLE_PORT80=1")
	}
}

func TestBuildLinuxStartupNetCmd_NoGlobalMasquerade(t *testing.T) {
	cmdDefault := buildLinuxStartupNetCmd(false, "eth0")
	if strings.Contains(cmdDefault, "MASQUERADE") {
		t.Fatalf("default Linux startup net cmd must not inject MASQUERADE, got: %s", cmdDefault)
	}
	if !strings.Contains(cmdDefault, "/proc/sys/net/ipv4/ip_forward") {
		t.Fatalf("default Linux startup net cmd should enable ip_forward, got: %s", cmdDefault)
	}

	cmdOptIn := buildLinuxStartupNetCmd(true, "eth0")
	if !strings.Contains(cmdOptIn, "-o eth0 -j MASQUERADE") {
		t.Fatalf("opt-in CUBEX_ENABLE_HOST_MASQUERADE=1 must scope MASQUERADE to -o eth0, got: %s", cmdOptIn)
	}

	cmdNoIface := buildLinuxStartupNetCmd(true, "")
	if !strings.Contains(cmdNoIface, "! -o lo -j MASQUERADE") {
		t.Fatalf("opt-in fallback without iface must exclude lo (! -o lo), got: %s", cmdNoIface)
	}
}
