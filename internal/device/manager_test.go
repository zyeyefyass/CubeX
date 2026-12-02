package device

import (
	"testing"
)

func TestV1013_BatchSetDevicePoliciesAtomicAndPreserveMedia(t *testing.T) {
	mgr := NewManager(t.TempDir(), nil, "")

	if err := mgr.SetDeviceMode("192.168.50.10", "AA:BB:CC:DD:EE:01", "proxy"); err != nil {
		t.Fatalf("set proxy: %v", err)
	}
	if err := mgr.SetDeviceMode("192.168.50.11", "AA:BB:CC:DD:EE:02", "media"); err != nil {
		t.Fatalf("set media: %v", err)
	}
	if err := mgr.SetDeviceMode("192.168.50.12", "AA:BB:CC:DD:EE:03", "proxy"); err != nil {
		t.Fatalf("set proxy 2: %v", err)
	}

	// Batch switch to direct while preserving media tier
	res, err := mgr.BatchSetDevicePolicies(
		[]string{"192.168.50.10", "192.168.50.11", "192.168.50.12"},
		false,
		true,
	)
	if err != nil {
		t.Fatalf("BatchSetDevicePolicies failed: %v", err)
	}
	if res.Updated != 2 || res.SkippedMedia != 1 {
		t.Fatalf("expected updated=2 skipped_media=1, got %+v", res)
	}

	pols := mgr.GetPolicies()
	if pols["192.168.50.10"].Mode != "bypass" || pols["192.168.50.12"].Mode != "bypass" {
		t.Fatalf("expected unified bypass mode for direct devices, got %+v", pols)
	}
	if pols["192.168.50.11"].Mode != "media" {
		t.Fatalf("expected media device preserved, got %+v", pols["192.168.50.11"])
	}

	// Batch switch to proxy without preserving media overrides all
	res2, err := mgr.BatchSetDevicePolicies(
		[]string{"192.168.50.10", "192.168.50.11", "192.168.50.12"},
		true,
		false,
	)
	if err != nil {
		t.Fatalf("BatchSetDevicePolicies override failed: %v", err)
	}
	if res2.Updated != 3 || res2.SkippedMedia != 0 {
		t.Fatalf("expected updated=3 skipped_media=0, got %+v", res2)
	}
	if mgr.GetPolicies()["192.168.50.11"].Mode != "proxy" {
		t.Fatalf("expected media device switched to proxy when preserveMedia=false")
	}
}

func TestV1013_GetDevicesDeterministicOrdering(t *testing.T) {
	list := []Device{
		{IP: "192.168.1.100", MAC: "AA:00:00:00:00:05", Online: true, Mode: "proxy"},
		{IP: "192.168.1.20", MAC: "AA:00:00:00:00:04", Online: true, Mode: "proxy"},
		{IP: "192.168.1.50", MAC: "AA:00:00:00:00:03", Online: false, IsCustom: true, Mode: "media"},
		{IP: "192.168.1.30", MAC: "AA:00:00:00:00:02", Online: true, IsCustom: true, Mode: "proxy"},
		{IP: "192.168.1.5", MAC: "AA:00:00:00:00:01", Online: true, Mode: "media"},
		{IP: "-", MAC: "AA:00:00:00:00:00", Online: false, IsCustom: true, Mode: "rule"},
	}

	sortDevicesDeterministically(list)

	wantOrder := []string{
		"192.168.1.5",   // online + non-default(media) + IP 5
		"192.168.1.30",  // online + custom alias + IP 30
		"192.168.1.20",  // online + default + IP 20 (< 100 numerically!)
		"192.168.1.100", // online + default + IP 100
		"192.168.1.50",  // offline + custom/media + valid IP
		"-",             // offline + custom + no IP
	}
	for i, want := range wantOrder {
		if list[i].IP != want {
			t.Fatalf("index %d: want IP %q, got %q (full=%+v)", i, want, list[i].IP, list)
		}
	}
}

func TestV1015_BatchSetDevicePoliciesPreservesNodeLocked(t *testing.T) {
	mgr := NewManager(t.TempDir(), nil, "")

	_ = mgr.SetPolicy("192.168.50.10", "AA:BB:CC:DD:EE:10", "proxy", "")
	_ = mgr.SetPolicy("192.168.50.11", "AA:BB:CC:DD:EE:11", "media", "")
	_ = mgr.SetPolicy("192.168.50.12", "AA:BB:CC:DD:EE:12", "node", "香港自动")

	res, err := mgr.BatchSetDevicePolicies(
		[]string{"192.168.50.10", "192.168.50.11", "192.168.50.12"},
		false,
		true,
	)
	if err != nil {
		t.Fatalf("BatchSetDevicePolicies failed: %v", err)
	}
	if res.Updated != 1 || res.SkippedMedia != 1 || res.SkippedLocked != 1 {
		t.Fatalf("expected updated=1 skipped_media=1 skipped_locked=1, got %+v", res)
	}
	pols := mgr.GetPolicies()
	if pols["192.168.50.10"].Mode != "bypass" {
		t.Fatalf("expected normal device switched to bypass, got %+v", pols["192.168.50.10"])
	}
	if pols["192.168.50.12"].Mode != "node" || pols["192.168.50.12"].BoundNode != "香港自动" {
		t.Fatalf("expected locked node device preserved, got %+v", pols["192.168.50.12"])
	}
}
