package host

import (
	"testing"
)

func TestIssue16_LocalHostIsolatedFromGatewayRouterCache(t *testing.T) {
	mgr := NewManager(t.TempDir())

	// Simulate remote OpenWrt gateway probe polluting cachedInfo
	mgr.mu.Lock()
	mgr.config.Enabled = true
	mgr.config.Host = "192.168.50.1"
	mgr.config.PlatformType = "openwrt"
	mgr.cachedInfo = &HostInfo{
		Connected:          true,
		OSName:             "OpenWrt 18.06-SNAPSHOT unknown",
		PlatformID:         "openwrt",
		KernelVersion:      "4.4.60",
		Arch:               "amd64",
		HostName:           "OpenWrt",
		CPUCores:           4,
		IPForward:          true,
		FirewallConfigured: true,
		LinkedGateway:      "OpenWrt 18.06-SNAPSHOT unknown",
	}
	mgr.mu.Unlock()

	localInfo := mgr.DetectLocalHostInfo()
	if localInfo.PlatformID == "openwrt" || localInfo.OSName == "OpenWrt 18.06-SNAPSHOT unknown" {
		t.Fatalf("DetectLocalHostInfo was polluted by remote OpenWrt gateway cache: %+v", localInfo)
	}

	platID, _ := mgr.DetectLocalSummary()
	if platID == "openwrt" {
		t.Fatalf("DetectLocalSummary must not return remote openwrt platformID, got %q", platID)
	}

	gw := mgr.GetGatewayRouterInfo()
	if gw == nil || gw.PlatformID != "openwrt" || gw.KernelVersion != "4.4.60" {
		t.Fatalf("expected GetGatewayRouterInfo to preserve remote OpenWrt info, got %+v", gw)
	}

	// Verify pure Debian LXC detection helper
	deb := detectLocalHostInfoFrom(
		"",
		"PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\n",
		"6.8.12-4-pve",
		"cubex-deb",
		false,
		false,
		"container=lxc",
		"",
		"amd64",
		2,
	)
	if deb.PlatformID != "pve" {
		t.Fatalf("expected PlatformID=pve for PVE LXC Debian, got %q", deb.PlatformID)
	}
	if deb.OSName != "PVE LXC (Debian)" {
		t.Fatalf("expected OSName='PVE LXC (Debian)', got %q", deb.OSName)
	}
	if !deb.IsContainer || deb.ContainerType != "PVE LXC (CT) 容器" {
		t.Fatalf("expected PVE LXC container detection, got IsContainer=%v Type=%q", deb.IsContainer, deb.ContainerType)
	}

	bareDeb := detectLocalHostInfoFrom(
		"",
		"PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\n",
		"6.1.0-25-amd64",
		"cubex-bare-deb",
		false,
		false,
		"",
		"",
		"amd64",
		4,
	)
	if bareDeb.PlatformID != "debian" || bareDeb.OSName != "Debian GNU/Linux 12 (bookworm)" {
		t.Fatalf("expected bare Debian detection, got %+v", bareDeb)
	}
}

func TestV1002_LocalRuntimeLabelIsolatedFromLinkedRouterOS(t *testing.T) {
	pveDeb := detectLocalHostInfoFrom(
		"",
		"PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nID=debian\n",
		"6.8.12-4-pve",
		"cubex-ct",
		false,
		false,
		"container=lxc",
		"",
		"amd64",
		2,
	)
	if got := FormatLocalRuntimeLabel(pveDeb); got != "PVE LXC" {
		t.Fatalf("expected PVE LXC runtime label, got %q", got)
	}

	bareDeb := detectLocalHostInfoFrom(
		"",
		"PRETTY_NAME=\"Debian GNU/Linux 12 (bookworm)\"\nID=debian\n",
		"6.1.0-25-amd64",
		"cubex-linux",
		false,
		false,
		"",
		"",
		"arm64",
		4,
	)
	if got := FormatLocalRuntimeLabel(bareDeb); got != "Debian" {
		t.Fatalf("expected Debian runtime label, got %q", got)
	}

	rosContainer := LocalHostInfo{
		PlatformID:    "routeros",
		OSName:        "RouterOS Container",
		Arch:          "arm64",
		IsContainer:   true,
		ContainerType: "RouterOS 容器",
	}
	if got := FormatLocalRuntimeLabel(rosContainer); got != "RouterOS 容器" {
		t.Fatalf("expected RouterOS 容器 only for real local RouterOS container, got %q", got)
	}

	// Ensure linked RouterOS gateway cache never leaks into local runtime label
	mgr := NewManager(t.TempDir())
	mgr.mu.Lock()
	mgr.cachedInfo = &HostInfo{
		Connected:  true,
		PlatformID: "routeros",
		OSName:     "MikroTik RouterOS 7.19.4 (stable)",
	}
	mgr.mu.Unlock()
	local := mgr.DetectLocalHostInfo()
	if got := FormatLocalRuntimeLabel(local); got == "RouterOS 容器" {
		t.Fatalf("linked remote RouterOS must not overwrite local runtime label: local=%+v", local)
	}
}

func TestV1018_LocalHostInfo_IPForwardDetection(t *testing.T) {
	orig := readLocalIPForwardFunc
	defer func() { readLocalIPForwardFunc = orig }()

	mgr := NewManager(t.TempDir())
	readLocalIPForwardFunc = func() string { return "1" }
	if got := mgr.DetectLocalHostInfo(); !got.IPForward {
		t.Fatalf("expected LocalHostInfo.IPForward=true when ip_forward=1, got %+v", got)
	}

	readLocalIPForwardFunc = func() string { return "0" }
	if got := mgr.DetectLocalHostInfo(); got.IPForward {
		t.Fatalf("expected LocalHostInfo.IPForward=false when ip_forward=0, got %+v", got)
	}

	readLocalIPForwardFunc = func() string { return "" }
	if got := mgr.DetectLocalHostInfo(); got.IPForward {
		t.Fatalf("expected LocalHostInfo.IPForward=false when ip_forward unreadable, got %+v", got)
	}
}
