package netenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestV1030_DetectOpenWrtCellularBridge(t *testing.T) {
	tmp := t.TempDir()
	owRelease := filepath.Join(tmp, "openwrt_release")
	sysNet := filepath.Join(tmp, "net")
	brLan := filepath.Join(sysNet, "br-lan")

	if err := os.WriteFile(owRelease, []byte("DISTRIB_ID='OpenWrt'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(brLan, 0755); err != nil {
		t.Fatal(err)
	}

	// 1. All 3 conditions met -> trigger protection & return br-lan IP
	for _, ifName := range []string{"usb0", "wwan0", "rndis0", "ecm0", "pppoe-wan"} {
		ok, ip := DetectOpenWrtCellularBridge(ifName, owRelease, sysNet, func() string { return "192.0.2.1" })
		if !ok || ip != "192.0.2.1" {
			t.Errorf("iface=%s expected (true, 192.0.2.1), got (%v, %q)", ifName, ok, ip)
		}
	}

	// 2. Normal eth0 -> must NOT trigger
	if ok, _ := DetectOpenWrtCellularBridge("eth0", owRelease, sysNet, func() string { return "192.0.2.1" }); ok {
		t.Errorf("eth0 must not trigger cellular WAN protection")
	}

	// 3. Non-OpenWrt (missing openwrt_release) -> must NOT trigger
	if ok, _ := DetectOpenWrtCellularBridge("usb0", filepath.Join(tmp, "missing_release"), sysNet, func() string { return "192.0.2.1" }); ok {
		t.Errorf("non-OpenWrt host must not trigger cellular WAN protection")
	}

	// 4. Missing br-lan -> must NOT trigger
	if ok, _ := DetectOpenWrtCellularBridge("usb0", owRelease, filepath.Join(tmp, "missing_net"), func() string { return "192.0.2.1" }); ok {
		t.Errorf("host without br-lan must not trigger cellular WAN protection")
	}
}
