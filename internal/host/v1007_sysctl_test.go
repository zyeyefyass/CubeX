package host

import (
	"strings"
	"testing"
)

func TestV1007_GenerateFirewallScript_SysctlDPersistence(t *testing.T) {
	m := NewManager(t.TempDir())
	for _, mode := range []string{"strict", "permissive"} {
		script := m.GenerateFirewallScript(mode, false)
		for _, want := range []string{
			"/etc/sysctl.d/99-cubex.conf",
			"net.ipv4.ip_forward=1",
			"net.ipv4.conf.all.rp_filter=2",
			"net.ipv4.conf.all.send_redirects=0",
		} {
			if !strings.Contains(script, want) {
				t.Fatalf("mode=%s firewall script missing %q", mode, want)
			}
		}
	}
}
