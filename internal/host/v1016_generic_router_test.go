package host

import (
	"strings"
	"testing"
)

func TestV1016_GenericRouterPortAndSSHScripts(t *testing.T) {
	if !IsGenericRouterPlatform("generic_router") || !IsGenericRouterPlatform("GENERIC") || IsGenericRouterPlatform("openwrt") {
		t.Fatalf("unexpected IsGenericRouterPlatform result")
	}

	port, err := ValidateHostPortForPlatform("generic_router", 0)
	if err != nil || port != 22 {
		t.Fatalf("expected generic_router default port 22, got port=%d err=%v", port, err)
	}
	portCustom, err := ValidateHostPortForPlatform("generic_router", 2222)
	if err != nil || portCustom != 2222 {
		t.Fatalf("expected generic_router custom port 2222, got port=%d err=%v", portCustom, err)
	}

	script, err := BuildGenericRouterStaticRouteScript("192.168.31.133")
	if err != nil {
		t.Fatalf("BuildGenericRouterStaticRouteScript error: %v", err)
	}
	for _, want := range []string{
		"ip route replace 198.18.0.0/15 via 192.168.31.133",
		"uci set network.cubex_fakeip=route",
		"uci set network.cubex_fakeip.target='198.18.0.0'",
		"uci set network.cubex_fakeip.netmask='255.254.0.0'",
		"uci set network.cubex_fakeip.gateway='192.168.31.133'",
		"uci commit network",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %q in script:\n%s", want, script)
		}
	}
	for _, forbidden := range []string{"/etc/init.d/network reload", "dnsmasq", "firewall", "target='198.18.0.0/15'"} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("script must not contain %q:\n%s", forbidden, script)
		}
	}

	if _, err := BuildGenericRouterStaticRouteScript("not-an-ip"); err == nil {
		t.Fatalf("expected invalid IPv4 error")
	}

	withdraw := BuildGenericRouterWithdrawScript()
	if !strings.Contains(withdraw, "ip route del 198.18.0.0/15") || !strings.Contains(withdraw, "uci -q delete network.cubex_fakeip") {
		t.Fatalf("unexpected withdraw script:\n%s", withdraw)
	}
	if strings.Contains(withdraw, "/etc/init.d/network reload") {
		t.Fatalf("withdraw script must not reload network/wifi:\n%s", withdraw)
	}
}
