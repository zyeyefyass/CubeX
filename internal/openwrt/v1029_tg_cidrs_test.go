package openwrt

import (
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1029_OpenWrtTelegramCIDRsAndFw4Rules(t *testing.T) {
	applyOn, upOn, downOn := buildOpenWrtTelegramRouteSnippets("192.168.50.253", true)
	for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
		if !strings.Contains(applyOn, cidr) {
			t.Fatalf("expected apply script to contain TG CIDR %s", cidr)
		}
		if !strings.Contains(upOn, cidr) || !strings.Contains(downOn, cidr) {
			t.Fatalf("expected watchdog up/down to contain TG CIDR %s", cidr)
		}
	}
	if !strings.Contains(applyOn, "network.cubex_tg_0=route") || !strings.Contains(applyOn, "mwan3.cubex_tg_0=rule") {
		t.Fatalf("missing UCI network/mwan3 cubex_tg_ entries:\n%s", applyOn)
	}

	fwOn := buildOpenWrtTelegramFirewallSnippet(true)
	if !strings.Contains(fwOn, "firewall.cubex_tg_bypass.src='lan'") ||
		!strings.Contains(fwOn, "firewall.cubex_tg_bypass.no_flow_offload='1'") ||
		!strings.Contains(fwOn, "firewall.cubex_tg_hairpin=nat") ||
		!strings.Contains(fwOn, `cubex_tg_exempt`) {
		t.Fatalf("missing fw4 cubex_tg_* rules/exemptions:\n%s", fwOn)
	}

	applyOff, _, _ := buildOpenWrtTelegramRouteSnippets("192.168.50.253", false)
	fwOff := buildOpenWrtTelegramFirewallSnippet(false)
	if !strings.Contains(applyOff, "uci -q delete \"network.cubex_tg_${_i}\"") || !strings.Contains(fwOff, "uci -q delete firewall.cubex_tg_bypass") {
		t.Fatalf("expected clean rollback when RouteTelegramCIDRs=false")
	}
}
