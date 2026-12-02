package netenv

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookupOUIAndHTTPSignatures(t *testing.T) {
	cases := []struct {
		mac      string
		wantFam  string
		wantPlat string
		wantKey  string
	}{
		{"D4:CA:6D:11:22:33", "routeros", "routeros", ""},
		{"28:6c:07:aa:bb:cc", "consumer", "manual", "xiaomi"},
		{"AC:9E:17:01:02:03", "consumer", "manual", "asus"},
		{"50:D4:F7:AA:BB:CC", "consumer", "manual", "tplink"},
		{"C8:D1:5E:12:34:56", "consumer", "manual", "huawei"},
		{"94:83:C4:11:22:33", "openwrt", "openwrt", ""},
	}
	for _, tc := range cases {
		_, fam, plat, key, ok := LookupOUI(tc.mac)
		if !ok || fam != tc.wantFam || plat != tc.wantPlat || key != tc.wantKey {
			t.Fatalf("LookupOUI(%s) = (ok=%v fam=%s plat=%s key=%s), want (%s, %s, %s)", tc.mac, ok, fam, plat, key, tc.wantFam, tc.wantPlat, tc.wantKey)
		}
	}

	httpCases := []struct {
		sig      string
		wantPlat string
		wantFam  string
	}{
		{"<html><title>RouterOS router configuration page</title></html>", "routeros", "routeros"},
		{"Server: iKuai Web Console", "ikuai", "ikuai"},
		{"<title>iStoreOS - LuCI</title>", "openwrt", "openwrt"},
		{"Location: /cgi-bin/luci/", "openwrt", "openwrt"},
		{"<title>MiWiFi 路由器</title>", "manual", "consumer"},
	}
	for _, tc := range httpCases {
		_, fam, plat, _, _, ok := MatchRouterHTTPSignature(tc.sig)
		if !ok || fam != tc.wantFam || plat != tc.wantPlat {
			t.Fatalf("MatchRouterHTTPSignature(%q) = (ok=%v fam=%s plat=%s), want (%s, %s)", tc.sig, ok, fam, plat, tc.wantFam, tc.wantPlat)
		}
	}
}

func TestLookupMACInARPFile(t *testing.T) {
	arpContent := `IP address       HW type     Flags       HW address            Mask     Device
192.168.50.1     0x1         0x2         ac:9e:17:12:34:56     *        eth0
192.168.50.9     0x1         0x0         00:00:00:00:00:00     *        eth0
`
	tmp := filepath.Join(t.TempDir(), "arp")
	if err := os.WriteFile(tmp, []byte(arpContent), 0644); err != nil {
		t.Fatal(err)
	}
	if mac := lookupMACInARPFile(tmp, "192.168.50.1"); mac != "AC:9E:17:12:34:56" {
		t.Fatalf("expected AC:9E:17:12:34:56, got %q", mac)
	}
	if mac := lookupMACInARPFile(tmp, "192.168.50.9"); mac != "" {
		t.Fatalf("expected empty MAC for incomplete ARP entry, got %q", mac)
	}
}
