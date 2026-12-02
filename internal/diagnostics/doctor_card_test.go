package diagnostics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestRunDoctorCardWithWorkDirAndGenerateCard(t *testing.T) {
	origProber := dohEndpointProber
	origIPFwd := readIPForwardFunc
	origRPF := readRPFilterSysctlFunc
	origRoute := readDefaultRouteFunc
	origNAT := listNatPostroutingFunc
	defer func() {
		dohEndpointProber = origProber
		readIPForwardFunc = origIPFwd
		readRPFilterSysctlFunc = origRPF
		readDefaultRouteFunc = origRoute
		listNatPostroutingFunc = origNAT
	}()
	dohEndpointProber = func(ctx context.Context, ipLiteral, port, serverName, queryDomain string) DoHProbeResult {
		return DoHProbeResult{Endpoint: ipLiteral + ":" + port, Reachable: true, HTTPStatus: 200, LatencyMs: 12}
	}
	readIPForwardFunc = func() (string, error) { return "1", nil }
	readRPFilterSysctlFunc = func(iface string) (string, error) { return "2", nil }
	readDefaultRouteFunc = func(ctx context.Context) (string, error) { return "default via 10.0.0.1 dev eth0", nil }
	listNatPostroutingFunc = func(ctx context.Context) (string, error) { return "-P POSTROUTING ACCEPT\n", nil }

	dir := t.TempDir()
	rep := RunDoctorCardWithWorkDir(context.Background(), "", 2026, "198.18.0.0/15", dir)
	if rep == nil {
		t.Fatal("expected non-nil DoctorCardReport")
	}
	if len(rep.Checks) < 14 {
		t.Fatalf("expected >= 14 diagnostic checks, got %d", len(rep.Checks))
	}
	wantIDs := map[string]bool{
		"doh_tcp443_comparison": false,
		"host_ip_forward":       false,
		"host_rp_filter":        false,
		"host_nat_masquerade":   false,
		"port_53_listener":      false,
		"ca_root_certs":         false,
		"disk_free_space":       false,
	}
	for _, c := range rep.Checks {
		if _, ok := wantIDs[c.ID]; ok {
			wantIDs[c.ID] = true
		}
	}
	for id, seen := range wantIDs {
		if !seen {
			t.Fatalf("missing new doctor check %q in report", id)
		}
	}
	card := rep.GenerateDesensitizedCard("v9.995", "sing-box")
	if !strings.Contains(card, "Doctor Diagnostic Card") || !strings.Contains(card, "v9.995") {
		t.Fatalf("unexpected diagnostic card output: %s", card)
	}
}

func TestDoctorPersistSingleStoreAndDesensitize(t *testing.T) {
	storeDir := t.TempDir()
	mountInfo := "36 25 8:1 / " + strings.ReplaceAll(storeDir, "\\", "/") + " rw,relatime - ext4 /dev/sda1 rw\n"
	st := checkPersistMountWithStore(storeDir, storeDir+"/etc", storeDir+"/data", mountInfo, true)
	if !st.Passed {
		t.Fatalf("expected single-store mountpoint to pass persist_mount check, got %+v", st)
	}

	rep := &DoctorCardReport{
		DetectedArch: "amd64",
		CubeXHostIP:  "192.168.50.88",
		ControlPort:  2026,
		FakeIPSubnet: "198.18.0.0/15",
		Checks: []CheckItemStatus{
			{
				ID:     "sub_test",
				Title:  "测试脱敏",
				Passed: true,
				Detail: "nameserver 192.168.50.1 sub=https://example.com/sub?token=secret123",
			},
		},
	}
	md := rep.GenerateDesensitizedCard("v10.0", "sing-box")
	if strings.Contains(md, "192.168.50.88") || strings.Contains(md, "192.168.50.1") || strings.Contains(md, "secret123") {
		t.Fatalf("desensitized card leaked private IP or subscription token: %s", md)
	}

	pemLeak := ScrubDiagnosticText("Bearer myToken999 password=plainPass -----BEGIN PRIVATE KEY-----\nABC\n-----END PRIVATE KEY-----")
	if strings.Contains(pemLeak, "myToken999") || strings.Contains(pemLeak, "plainPass") || strings.Contains(pemLeak, "BEGIN PRIVATE KEY") {
		t.Fatalf("ScrubDiagnosticText leaked secret: %s", pemLeak)
	}
}

func TestV10_DoctorDoHTCP443ComparisonMatrixAndRealTLS(t *testing.T) {
	origProber := dohEndpointProber
	defer func() { dohEndpointProber = origProber }()

	// 1. Real httptest.NewTLSServer RFC 8484 test
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/dns-message" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 16))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	host, port := u.Hostname(), u.Port()
	// Note: probeDoHEndpointDirect uses system TLS verification, so self-signed cert fails TLS as expected;
	// verify buildRFC8484Query generates a valid DNS header + QNAME.
	pkt := buildRFC8484Query("www.baidu.com")
	if len(pkt) < 20 || pkt[2] != 0x01 || pkt[5] != 0x01 {
		t.Fatalf("invalid RFC8484 query packet: %x", pkt)
	}
	_ = host
	_ = port

	// 2. Both OK
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: true, HTTPStatus: 200, LatencyMs: 15}
	}
	if st := checkDoHTCP443Comparison(context.Background()); !st.Passed {
		t.Fatalf("expected BothOK to pass, got %+v", st)
	}

	// 3. Domestic OK + Overseas FAIL
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		if ipLiteral == "223.5.5.5" {
			return DoHProbeResult{Endpoint: ipLiteral, Reachable: true, HTTPStatus: 200, LatencyMs: 10}
		}
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: false, Err: "i/o timeout"}
	}
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "海外加密解析不通") {
		t.Fatalf("expected DomesticOK_OverseasFail diagnosis, got %+v", st)
	}

	// 4. Domestic FAIL + Overseas OK
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		if ipLiteral == "223.5.5.5" {
			return DoHProbeResult{Endpoint: ipLiteral, Reachable: false, Err: "timeout"}
		}
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: true, HTTPStatus: 200, LatencyMs: 40}
	}
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "国内加密解析异常") {
		t.Fatalf("expected DomesticFail_OverseasOK diagnosis, got %+v", st)
	}

	// 5. Both FAIL
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: false, Err: "network unreachable"}
	}
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "均不通") {
		t.Fatalf("expected BothFail diagnosis, got %+v", st)
	}
}

func TestV10_DoctorHostSystemChecks(t *testing.T) {
	origIPFwd := readIPForwardFunc
	origPort53 := listPort53Func
	origCA := checkCABundleFunc
	origDisk := diskFreeBytesFunc
	defer func() {
		readIPForwardFunc = origIPFwd
		listPort53Func = origPort53
		checkCABundleFunc = origCA
		diskFreeBytesFunc = origDisk
	}()

	// ip_forward
	readIPForwardFunc = func() (string, error) { return "1", nil }
	if st := checkHostIPForward(); !st.Passed {
		t.Fatalf("expected ip_forward=1 to pass: %+v", st)
	}
	readIPForwardFunc = func() (string, error) { return "0", nil }
	stIPFwd := checkHostIPForward()
	if stIPFwd.Passed {
		t.Fatalf("expected ip_forward=0 to fail: %+v", stIPFwd)
	}
	if !strings.Contains(stIPFwd.Remediation, "/etc/sysctl.d/99-cubex.conf") || strings.Contains(stIPFwd.Remediation, "/etc/sysctl.conf") {
		t.Fatalf("expected Debian 13+ /etc/sysctl.d/99-cubex.conf remediation without /etc/sysctl.conf, got: %s", stIPFwd.Remediation)
	}
	readIPForwardFunc = func() (string, error) { return "", os.ErrNotExist }
	if st := checkHostIPForward(); !st.Passed {
		t.Fatalf("expected missing /proc ip_forward to skip/pass: %+v", st)
	}

	// :53 listener
	listPort53Func = func(ctx context.Context) (string, error) {
		return `udp UNCONN 0 0 127.0.0.53:53 0.0.0.0:* users:(("systemd-resolve",pid=412,fd=13))`, nil
	}
	if st := checkPort53Listener(context.Background()); st.Passed || !strings.Contains(st.Detail, "systemd-resolved") {
		t.Fatalf("expected systemd-resolved conflict: %+v", st)
	}
	listPort53Func = func(ctx context.Context) (string, error) {
		return `tcp LISTEN 0 5 0.0.0.0:53 0.0.0.0:* users:(("python3",pid=9876,fd=4))`, nil
	}
	if st := checkPort53Listener(context.Background()); st.Passed || !strings.Contains(st.Detail, "python3") || !strings.Contains(st.Remediation, "9876") {
		t.Fatalf("expected generic :53 squatter detection with PID remediation, got %+v", st)
	}
	listPort53Func = func(ctx context.Context) (string, error) {
		return `udp UNCONN 0 0 0.0.0.0:53 0.0.0.0:* users:(("mihomo",pid=900,fd=12))`, nil
	}
	if st := checkPort53Listener(context.Background()); !st.Passed {
		t.Fatalf("expected mihomo :53 listener to pass: %+v", st)
	}

	// CA certs
	checkCABundleFunc = func() (string, bool) { return "/etc/ssl/certs/ca-certificates.crt", true }
	if st := checkCARootCerts(); !st.Passed {
		t.Fatalf("expected CA cert check to pass: %+v", st)
	}
	checkCABundleFunc = func() (string, bool) { return "", false }
	if st := checkCARootCerts(); st.Passed {
		t.Fatalf("expected missing CA cert check to fail: %+v", st)
	}

	// Disk free space
	diskFreeBytesFunc = func(dir string) (uint64, error) { return 512 * 1024 * 1024, nil }
	if st := checkDiskFreeSpace(t.TempDir()); !st.Passed {
		t.Fatalf("expected 512MB disk space to pass: %+v", st)
	}
	diskFreeBytesFunc = func(dir string) (uint64, error) { return 32 * 1024 * 1024, nil }
	if st := checkDiskFreeSpace(t.TempDir()); st.Passed {
		t.Fatalf("expected 32MB disk space to fail: %+v", st)
	}
}

func TestV1008_DoctorRPFilterMatrix(t *testing.T) {
	origRPF := readRPFilterSysctlFunc
	origRoute := readDefaultRouteFunc
	defer func() {
		readRPFilterSysctlFunc = origRPF
		readDefaultRouteFunc = origRoute
	}()

	if got := parseDefaultRouteIface("10.0.0.0/24 dev eth0 proto kernel\ndefault via 10.0.0.1 dev ens18 proto static metric 100\n"); got != "ens18" {
		t.Fatalf("parseDefaultRouteIface = %q, want ens18", got)
	}

	cases := []struct {
		name       string
		routeOut   string
		sysctls    map[string]string
		readErrAll error
		wantPass   bool
		wantSubstr string
	}{
		{
			name:       "all_1_iface_0_strict",
			routeOut:   "default via 192.168.1.1 dev eth0 proto static",
			sysctls:    map[string]string{"all": "1", "eth0": "0"},
			wantPass:   false,
			wantSubstr: "严格模式",
		},
		{
			name:       "all_0_iface_1_strict",
			routeOut:   "default via 192.168.1.1 dev br-lan proto static",
			sysctls:    map[string]string{"all": "0", "br-lan": "1"},
			wantPass:   false,
			wantSubstr: "br-lan=1",
		},
		{
			name:       "all_1_iface_1_strict",
			routeOut:   "default via 10.0.0.1 dev ens3",
			sysctls:    map[string]string{"all": "1", "ens3": "1"},
			wantPass:   false,
			wantSubstr: "ens3",
		},
		{
			name:       "all_2_iface_1_loose_wins",
			routeOut:   "default via 10.0.0.1 dev eth0",
			sysctls:    map[string]string{"all": "2", "eth0": "1"},
			wantPass:   true,
			wantSubstr: "宽松模式",
		},
		{
			name:       "all_0_iface_2_loose",
			routeOut:   "default via 10.0.0.1 dev eth0",
			sysctls:    map[string]string{"all": "0", "eth0": "2"},
			wantPass:   true,
			wantSubstr: "宽松模式",
		},
		{
			name:       "all_0_iface_0_disabled",
			routeOut:   "default via 10.0.0.1 dev eth0",
			sysctls:    map[string]string{"all": "0", "eth0": "0"},
			wantPass:   true,
			wantSubstr: "已关闭",
		},
		{
			name:       "missing_proc_skip",
			readErrAll: os.ErrNotExist,
			wantPass:   true,
			wantSubstr: "跳过",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			readDefaultRouteFunc = func(ctx context.Context) (string, error) {
				return tc.routeOut, nil
			}
			readRPFilterSysctlFunc = func(iface string) (string, error) {
				if iface == "all" && tc.readErrAll != nil {
					return "", tc.readErrAll
				}
				if v, ok := tc.sysctls[iface]; ok {
					return v, nil
				}
				return "", os.ErrNotExist
			}
			st := checkHostRPFilter(context.Background())
			if st.Passed != tc.wantPass {
				t.Fatalf("Passed = %v, want %v; item=%+v", st.Passed, tc.wantPass, st)
			}
			if !strings.Contains(st.Detail, tc.wantSubstr) {
				t.Fatalf("expected Detail %q to contain %q", st.Detail, tc.wantSubstr)
			}
			if !tc.wantPass && !strings.Contains(st.Remediation, "/etc/sysctl.d/99-cubex.conf") {
				t.Fatalf("expected Remediation to use /etc/sysctl.d/99-cubex.conf, got %q", st.Remediation)
			}
		})
	}
}

func TestV1008_DoctorNatPostroutingMasquerade(t *testing.T) {
	origNAT := listNatPostroutingFunc
	defer func() { listNatPostroutingFunc = origNAT }()

	// 1. Legitimate OpenWrt / Docker / CubeX Fake-IP rules -> MUST NOT trigger false alarm
	listNatPostroutingFunc = func(ctx context.Context) (string, error) {
		return strings.Join([]string{
			"-P POSTROUTING ACCEPT",
			"-A POSTROUTING -o eth0 -j MASQUERADE",
			`-A POSTROUTING -o pppoe-wan -m comment --comment "!fw3" -j MASQUERADE`,
			"-A POSTROUTING -s 172.17.0.0/16 ! -o docker0 -j MASQUERADE",
			"-A POSTROUTING -s 192.168.1.0/24 -j MASQUERADE",
			"-A POSTROUTING -d 198.18.0.0/15 -j MASQUERADE",
			"-A POSTROUTING -j zone_wan_postrouting",
		}, "\n"), nil
	}
	if st := checkHostNatPostroutingMasquerade(context.Background()); !st.Passed {
		t.Fatalf("expected scoped WAN/subnet/Fake-IP rules to pass without false positive, got %+v", st)
	}

	// 2. Unconditional global MASQUERADE -> MUST warn
	listNatPostroutingFunc = func(ctx context.Context) (string, error) {
		return "-P POSTROUTING ACCEPT\n-A POSTROUTING -o eth0 -j MASQUERADE\n-A POSTROUTING -j MASQUERADE\n", nil
	}
	if st := checkHostNatPostroutingMasquerade(context.Background()); st.Passed || !strings.Contains(st.Detail, "-A POSTROUTING -j MASQUERADE") {
		t.Fatalf("expected unconditional global MASQUERADE conflict warning, got %+v", st)
	}

	// 3. Comment spoofing "-o eth0" inside --comment on an unconditional rule -> MUST still warn
	listNatPostroutingFunc = func(ctx context.Context) (string, error) {
		return `-A POSTROUTING -m comment --comment "trick -o eth0" -j MASQUERADE`, nil
	}
	if st := checkHostNatPostroutingMasquerade(context.Background()); st.Passed {
		t.Fatalf("expected unconditional rule with -o inside --comment to warn, got %+v", st)
	}

	// 4. Negated ! -o lo without -s or -d -> MUST warn
	listNatPostroutingFunc = func(ctx context.Context) (string, error) {
		return `-A POSTROUTING ! -o lo -j MASQUERADE`, nil
	}
	if st := checkHostNatPostroutingMasquerade(context.Background()); st.Passed {
		t.Fatalf("expected global ! -o lo MASQUERADE without -s/-d to warn, got %+v", st)
	}

	// 5. iptables missing / error -> skip safely
	listNatPostroutingFunc = func(ctx context.Context) (string, error) {
		return "", os.ErrNotExist
	}
	if st := checkHostNatPostroutingMasquerade(context.Background()); !st.Passed {
		t.Fatalf("expected missing iptables to pass/skip, got %+v", st)
	}
}

func TestV1008_CheckTransparentForwardingAggregation(t *testing.T) {
	origIPFwd := readIPForwardFunc
	origRPF := readRPFilterSysctlFunc
	origRoute := readDefaultRouteFunc
	origNAT := listNatPostroutingFunc
	defer func() {
		readIPForwardFunc = origIPFwd
		readRPFilterSysctlFunc = origRPF
		readDefaultRouteFunc = origRoute
		listNatPostroutingFunc = origNAT
	}()

	readIPForwardFunc = func() (string, error) { return "1", nil }
	readDefaultRouteFunc = func(ctx context.Context) (string, error) { return "default via 10.0.0.1 dev eth0", nil }
	readRPFilterSysctlFunc = func(iface string) (string, error) {
		if iface == "eth0" {
			return "1", nil
		}
		return "0", nil
	}
	listNatPostroutingFunc = func(ctx context.Context) (string, error) { return "-P POSTROUTING ACCEPT\n", nil }

	st := CheckTransparentForwarding(context.Background())
	if st.OK || !st.AsymmetricRisk || len(st.Reasons) != 1 || !strings.Contains(st.Reasons[0], "严格模式") {
		t.Fatalf("expected AsymmetricRisk=true due to rp_filter=1 on eth0, got %+v", st)
	}
}
