package openwrt

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// Run the same POSIX snippets sent to OpenWrt, with no SSH or live netlink calls.
func runRouteSnippet(t *testing.T, snippet, target, iface, route string, fail bool) string {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires POSIX shell")
	}
	const mocks = `set -e
uci() {
    case "$*" in
        '-q get network.cubex_shim.device') echo macvlan-shim ;;
        '-q get network.cubex_shim_route.target') echo "$target" ;;
        '-q get network.cubex_fakeip.interface') echo "$iface" ;;
        '-q get network.cubex_fakeip.gateway') echo 192.0.2.11 ;;
        *) echo "uci $*" ;;
    esac
}
ip() {
    case "$*" in
        'route show 198.18.0.0/15') echo "$route" ;;
        'link set macvlan-shim up') [ "$fail" = false ] ;;
        *) echo "ip $*" ;;
    esac
}
`
	cmd := exec.Command(sh, "-c", mocks+fmt.Sprintf(snippet, "192.0.2.11"))
	cmd.Env = []string{"target=" + target, "iface=" + iface, "route=" + route, fmt.Sprint("fail=", fail)}
	out, err := cmd.CombinedOutput()
	if (err != nil) != fail {
		t.Fatalf("unexpected shell result: %v, %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestMacvlanInspect(t *testing.T) {
	const good = "198.18.0.0/15 via 192.0.2.11 dev macvlan-shim proto static"
	const wrong = "198.18.0.0/15 via 192.0.2.11 dev br-lan"
	for _, tc := range []struct{ name, target, iface, route, want string }{
		{"shim", "192.0.2.11", "cubex_shim", good, "ROUTE_OK"},
		{"wrong device", "192.0.2.11", "cubex_shim", wrong, "ROUTE_MISSING"},
		{"wrong UCI", "192.0.2.11", "lan", good, "ROUTE_MISSING"},
		{"only UCI", "192.0.2.11", "cubex_shim", "", "ROUTE_MISSING"},
		{"prefix collision", "192.0.2.11", "cubex_shim", strings.Replace(good, ".11 ", ".110 ", 1), "ROUTE_MISSING"},
		{"remote", "192.0.2.12", "lan", wrong, "ROUTE_OK"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := runRouteSnippet(t, inspectFakeIPRoute, tc.target, tc.iface, tc.route, false); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMacvlanWatchdogScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("requires POSIX shell")
	}
	for _, preserve := range []bool{true, false} {
		for _, extra := range []bool{true, false} {
			c := NewClient(Config{PreserveHostDHCP: preserve, RouteTelegramCIDRs: &extra})
			script := c.buildBypassScript("192.0.2.11")
			keep := fmt.Sprintf(`[ "$route_iface" = cubex_shim ] && [ "%t" = true ]`, !preserve && !extra)
			if strings.Contains(script, "%!") || !strings.Contains(script, keep) {
				t.Fatal("invalid watchdog template or ownership check")
			}
			_, body, found := strings.Cut(script, "cat << 'EOF' > /usr/bin/cubex-watchdog.sh\n")
			watchdog, _, _ := strings.Cut(body, "\nEOF\n")
			if !found || !strings.Contains(watchdog, `via "$CUBEX_IP" dev macvlan-shim`) ||
				strings.Contains(watchdog, "set_local_dns_redirects 1") == preserve ||
				strings.Contains(watchdog, "set_local_dns_redirects 0") == preserve {
				t.Fatal("wrong recovery device or DNS ownership")
			}
			for _, text := range []string{script, watchdog} {
				cmd := exec.Command(sh, "-n")
				cmd.Stdin = strings.NewReader(text)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("shell syntax: %v: %s", err, out)
				}
			}
		}
	}
}

func TestMacvlanApply(t *testing.T) {
	out := runRouteSnippet(t, applyFakeIPRoute, "192.0.2.11", "lan", "", false)
	if !strings.Contains(out, "ip route replace 192.0.2.11/32 dev macvlan-shim\nip route replace 198.18.0.0/15 via 192.0.2.11 dev macvlan-shim") ||
		!strings.Contains(out, "network.cubex_fakeip.interface=cubex_shim") {
		t.Fatal(out)
	}
	out = runRouteSnippet(t, applyFakeIPRoute, "192.0.2.12", "lan", "", false)
	if strings.Contains(out, "macvlan-shim") || !strings.Contains(out, "network.cubex_fakeip.interface=lan") {
		t.Fatal(out)
	}
	if out = runRouteSnippet(t, applyFakeIPRoute, "192.0.2.11", "lan", "", true); strings.Contains(out, "uci commit") {
		t.Fatal("failed shim setup committed a LAN route")
	}
}
