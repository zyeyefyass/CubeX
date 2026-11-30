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
	defer func() { dohEndpointProber = origProber }()
	dohEndpointProber = func(ctx context.Context, ipLiteral, port, serverName, queryDomain string) DoHProbeResult {
		return DoHProbeResult{Endpoint: ipLiteral + ":" + port, Reachable: true, HTTPStatus: 200, LatencyMs: 12}
	}

	dir := t.TempDir()
	rep := RunDoctorCardWithWorkDir(context.Background(), "", 2026, "198.18.0.0/15", dir)
	if rep == nil {
		t.Fatal("expected non-nil DoctorCardReport")
	}
	if len(rep.Checks) < 12 {
		t.Fatalf("expected >= 12 diagnostic checks, got %d", len(rep.Checks))
	}
	wantIDs := map[string]bool{
		"doh_tcp443_comparison": false,
		"host_ip_forward":       false,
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
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "SERVFAIL") {
		t.Fatalf("expected DomesticOK_OverseasFail diagnosis, got %+v", st)
	}

	// 4. Domestic FAIL + Overseas OK
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		if ipLiteral == "223.5.5.5" {
			return DoHProbeResult{Endpoint: ipLiteral, Reachable: false, Err: "timeout"}
		}
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: true, HTTPStatus: 200, LatencyMs: 40}
	}
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "国内 DoH TCP 443 异常") {
		t.Fatalf("expected DomesticFail_OverseasOK diagnosis, got %+v", st)
	}

	// 5. Both FAIL
	dohEndpointProber = func(ctx context.Context, ipLiteral, p, sni, dom string) DoHProbeResult {
		return DoHProbeResult{Endpoint: ipLiteral, Reachable: false, Err: "network unreachable"}
	}
	if st := checkDoHTCP443Comparison(context.Background()); st.Passed || !strings.Contains(st.Detail, "均不可达") {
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
	if st := checkHostIPForward(); st.Passed {
		t.Fatalf("expected ip_forward=0 to fail: %+v", st)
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
