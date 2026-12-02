package compiler_test

import (
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestSlotCompileOptions_DualCoreIsolation(t *testing.T) {
	ir := schema.NewDefaultIR()
	slotA := compiler.DefaultSlotOptions("a")
	slotB := compiler.DefaultSlotOptions("b")

	mhBytes, err := compiler.BuildMihomoWithSlot(ir, &slotA)
	if err != nil {
		t.Fatalf("BuildMihomoWithSlot failed: %v", err)
	}
	mh := string(mhBytes)
	if !strings.Contains(mh, "device: cubex-tun-a") || !strings.Contains(mh, "auto-route: false") {
		t.Fatalf("Mihomo slot A missing isolated tun/auto-route=false:\n%s", mh[:min(len(mh), 800)])
	}
	if !strings.Contains(mh, "127.0.0.1:15301") || !strings.Contains(mh, "mixed-port: 17891") || !strings.Contains(mh, "127.0.0.1:19091") {
		t.Fatalf("Mihomo slot A missing isolated internal ports")
	}
	if strings.Contains(mh, "tproxy-port:") || strings.Contains(mh, "redir-port:") {
		t.Fatalf("Mihomo slot A must omit tproxy/redir ports during MBB")
	}

	t.Setenv("CUBEX_KERNEL_RELEASE", "6.8.0-generic")
	sbBytes, err := compiler.BuildSingBoxWithSlot(ir, &slotB)
	if err != nil {
		t.Fatalf("BuildSingBoxWithSlot failed: %v", err)
	}
	sb := string(sbBytes)
	if !strings.Contains(sb, `"interface_name": "cubex-tun-b"`) || !strings.Contains(sb, `"auto_route": false`) {
		t.Fatalf("sing-box slot B missing isolated tun/auto_route=false")
	}
	if !strings.Contains(sb, `"listen_port": 15302`) || !strings.Contains(sb, `"listen_port": 17892`) || !strings.Contains(sb, `127.0.0.1:19092`) {
		t.Fatalf("sing-box slot B missing isolated internal ports")
	}
	if strings.Contains(sb, `"tproxy-in"`) || strings.Contains(sb, `"redir-in"`) {
		t.Fatalf("sing-box slot B must omit tproxy/redir inbounds during MBB")
	}
	// Ensure original IR was never mutated
	if ir.Network.TunInterface != "cubex-tun" || ir.Network.DNSPort != 53 || ir.Network.MixedPort != 7890 {
		t.Fatalf("SlotCompileOptions must never mutate caller IR: %+v", ir.Network)
	}
}
