package device

import (
	"sync/atomic"
	"testing"
)

func TestV1027_CrossVLANDiscoveryCacheAndBounds(t *testing.T) {
	mgr := NewManager(t.TempDir(), nil, "http://127.0.0.1:19090")
	var fetchCalls atomic.Int32

	mgr.SetHostClientFetcher(func() []HostRouterDevice {
		fetchCalls.Add(1)
		out := make([]HostRouterDevice, 0, 600)
		for i := 0; i < 600; i++ {
			// Exceeds 512 limit -> Manager must cap at 512
			ipSuffix := (i % 250) + 2
			subnet := 50 + (i / 250)
			out = append(out, HostRouterDevice{
				IP:        "172.16." + string(rune('0'+subnet/10)) + string(rune('0'+subnet%10)) + "." + itoaSmall(ipSuffix),
				MAC:       "AA:BB:CC:00:00:01",
				HostName:  "vlan-dev",
				Interface: "vlan50",
				Source:    "OpenWrt 主路由",
				Online:    true,
			})
		}
		return out
	})

	devs1 := mgr.GetDevices()
	devs2 := mgr.GetDevices()
	devs3 := mgr.GetDevices()

	if fetchCalls.Load() != 1 {
		t.Fatalf("expected 20s host router client cache to serve 3 polls with 1 fetch call, got %d", fetchCalls.Load())
	}
	if len(devs1) == 0 || len(devs1) > 512 {
		t.Fatalf("expected bounded device count (1..512), got %d", len(devs1))
	}
	if len(devs2) != len(devs1) || len(devs3) != len(devs1) {
		t.Fatalf("expected cached GetDevices counts to match: %d vs %d vs %d", len(devs1), len(devs2), len(devs3))
	}
	if devs1[0].SubnetLabel == "" {
		t.Fatalf("expected cross-VLAN SubnetLabel populated, got empty on %+v", devs1[0])
	}
}

func itoaSmall(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [8]byte
	pos := len(buf)
	for v > 0 {
		pos--
		buf[pos] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[pos:])
}
