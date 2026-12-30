package openwrt

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func findPOSIXShell() (string, error) {
	if p, err := exec.LookPath("sh"); err == nil {
		return p, nil
	}
	for _, cand := range []string{
		`C:\Program Files\Git\bin\sh.exe`,
		`C:\Program Files\Git\usr\bin\sh.exe`,
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("POSIX shell not found")
}

// Run the same POSIX snippets sent to OpenWrt, with no SSH or live netlink calls.
func runRouteSnippet(t *testing.T, snippet, target, iface, route string, fail bool) string {
	t.Helper()
	sh, err := findPOSIXShell()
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
	sh, err := findPOSIXShell()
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

func TestV1035DnsmasqOnlyAndRemoveBypassSymmetry(t *testing.T) {
	// 1. InspectRouting checks dnsmasq server token accurately (no prefix collision .11 vs .110) and flags legacy Option 6
	sh, err := findPOSIXShell()
	if err == nil {
		for _, tc := range []struct {
			name     string
			servers  string
			opts     string
			wantDNS  bool
			wantHint bool
		}{
			{"exact match", "192.0.2.11", "3,192.0.2.1 6,192.0.2.1", true, false},
			{"exact match with legacy opt6", "192.0.2.11", "3,192.0.2.1 6,192.0.2.11", true, true},
			{"prefix collision", "192.0.2.110", "", false, false},
			{"legacy opt6 only", "223.5.5.5", "6,192.0.2.11", false, true},
		} {
			t.Run("inspect_"+tc.name, func(t *testing.T) {
				var captured string
				c := NewClient(Config{})
				c.sshExec = func(cmd, stdin string, _ time.Duration) (string, error) {
					captured = stdin
					mocks := `uci() {
						case "$*" in
							'-q get dhcp.@dnsmasq[0].server') echo "$MOCK_SERVERS" ;;
							'-q get dhcp.lan.dhcp_option') echo "$MOCK_OPTS" ;;
							'-q get network.cubex_shim.device') echo "" ;;
							'-q get network.cubex_fakeip.gateway') echo "192.0.2.11" ;;
							*) return 1 ;;
						esac
					}
					ip() { echo "198.18.0.0/15 via 192.0.2.11 dev br-lan"; }
					`
					execCmd := exec.Command(sh, "-c", mocks+stdin)
					execCmd.Env = []string{"MOCK_SERVERS=" + tc.servers, "MOCK_OPTS=" + tc.opts}
					out, runErr := execCmd.CombinedOutput()
					return string(out), runErr
				}
				_, hasDNS, details, err := c.InspectRouting("192.0.2.11")
				if err != nil {
					t.Fatalf("InspectRouting failed: %v (script=%s)", err, captured)
				}
				if hasDNS != tc.wantDNS {
					t.Fatalf("hasDNS=%v, want %v (details=%s)", hasDNS, tc.wantDNS, details)
				}
				gotHint := strings.Contains(details, "Option 6 残留")
				if gotHint != tc.wantHint {
					t.Fatalf("legacy hint=%v, want %v (details=%s)", gotHint, tc.wantHint, details)
				}
			})
		}
	}

	// 2. Direct script verification for InspectRouting, ApplyBypass, and RemoveBypass
	var capturedScripts []string
	c := NewClient(Config{PreserveHostDHCP: false})
	c.sshExec = func(cmd, stdin string, _ time.Duration) (string, error) {
		capturedScripts = append(capturedScripts, stdin)
		return "ROUTE_OK\nDNS_OK\nLEGACY_OPT6\n", nil
	}

	hasRoute, hasDNS, details, err := c.InspectRouting("192.0.2.11")
	if err != nil || !hasRoute || !hasDNS {
		t.Fatalf("InspectRouting unexpected: route=%v dns=%v err=%v", hasRoute, hasDNS, err)
	}
	if !strings.Contains(details, "dnsmasq") || !strings.Contains(details, "Option 6 残留") {
		t.Fatalf("InspectRouting details missing dnsmasq/legacy hint: %s", details)
	}
	inspectScript := capturedScripts[0]
	if !strings.Contains(inspectScript, "dhcp.@dnsmasq[0].server") || !strings.Contains(inspectScript, `*" 192.0.2.11 "*)`) {
		t.Fatalf("InspectRouting must check exact dnsmasq server token:\n%s", inspectScript)
	}

	// 3. ApplyBypass must switch dnsmasq only, clean exact legacy Option 6, restart dnsmasq, and guard old watchdog
	bypassScript := c.buildBypassScript("192.0.2.11")
	if strings.Contains(bypassScript, "uci add_list dhcp.lan.dhcp_option=") {
		t.Fatal("ApplyBypass must never inject dhcp.lan.dhcp_option (Option 6)")
	}
	if !strings.Contains(bypassScript, `if [ "$opt" = "6,192.0.2.11" ]; then`) {
		t.Fatal("ApplyBypass must remove only exact legacy CubeX Option 6 residue")
	}
	if !strings.Contains(bypassScript, `! grep -Fq 'dhcp.lan.dhcp_option="6,' /usr/bin/cubex-watchdog.sh`) {
		t.Fatal("ApplyBypass must upgrade legacy installer watchdogs that still write Option 6")
	}
	if !strings.Contains(bypassScript, "nslookup -type=A") || !strings.Contains(bypassScript, `nslookup "${SENTINEL_DOMAIN}" "${CUBEX_IP}"`) {
		t.Fatal("watchdog nslookup must include BusyBox fallback")
	}
	if strings.Count(bypassScript, "/etc/init.d/dnsmasq restart") < 3 {
		t.Fatal("ApplyBypass and watchdog up/down must restart dnsmasq to flush cache")
	}

	// 4. RemoveBypass must symmetrically remove cubex_dns_hairpin_{udp,tcp} and preserve unrelated Option 6 entries
	capturedScripts = nil
	if _, err := c.RemoveBypass(""); err != nil {
		t.Fatalf("RemoveBypass error: %v", err)
	}
	rmScript := capturedScripts[0]
	for _, needle := range []string{
		"uci -q delete firewall.cubex_dns_hairpin_udp",
		"uci -q delete firewall.cubex_dns_hairpin_tcp",
		`if [ -n "$OLD_CUBEX_IP" ] && [ "$opt" = "6,${OLD_CUBEX_IP}" ]; then`,
	} {
		if !strings.Contains(rmScript, needle) {
			t.Fatalf("RemoveBypass missing %q", needle)
		}
	}
	if strings.Contains(rmScript, "6,*) uci -q del_list dhcp.lan.dhcp_option=") {
		t.Fatal("RemoveBypass must not blindly delete unrelated custom Option 6 entries")
	}
}
