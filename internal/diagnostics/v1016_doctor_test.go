package diagnostics

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestV1016_FindHostBinaryAndDoctorZeroNodesCheck(t *testing.T) {
	binDir := t.TempDir()
	fakeNft := filepath.Join(binDir, "nft")
	if err := os.WriteFile(fakeNft, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if got, ok := findHostBinary("nft", binDir); !ok || got != fakeNft {
		t.Fatalf("expected findHostBinary to locate %q outside PATH, got ok=%v path=%q", fakeNft, ok, got)
	}

	origDom := domesticConnectivityProber
	origPrx := proxyConnectivityProber
	defer func() {
		domesticConnectivityProber = origDom
		proxyConnectivityProber = origPrx
	}()
	domesticConnectivityProber = func(ctx context.Context) ConnectivityProbeResult {
		return ConnectivityProbeResult{Reachable: true, HTTPStatus: 204, LatencyMs: 18}
	}
	proxyConnectivityProber = func(ctx context.Context) ConnectivityProbeResult {
		t.Fatal("proxyConnectivityProber must not report success when 0 proxy nodes exist")
		return ConnectivityProbeResult{ProxyUp: true, Reachable: true, HTTPStatus: 204, LatencyMs: 99}
	}

	// 1. Zero non-direct proxies in store/data/config.ir.json -> MUST fail with guidance
	workDir := t.TempDir()
	storeData := filepath.Join(workDir, "store", "data")
	_ = os.MkdirAll(storeData, 0755)
	_ = os.MkdirAll(filepath.Join(workDir, "store", "etc"), 0755)
	irZero := map[string]any{
		"proxies": []map[string]any{{"name": "DIRECT", "type": "direct"}},
		"network": map[string]any{"mixed_port": 7890, "clash_api_port": 9090},
	}
	bZero, _ := json.Marshal(irZero)
	if err := os.WriteFile(filepath.Join(storeData, "config.ir.json"), bZero, 0644); err != nil {
		t.Fatal(err)
	}
	stZero := checkDomesticVsProxyConnectivityWithWorkDir(context.Background(), workDir)
	if stZero.Passed || !strings.Contains(stZero.Detail, "尚未导入任何可用代理节点") {
		t.Fatalf("expected 0-node doctor check to fail clearly, got %+v", stZero)
	}

	// 2. Non-direct node exists, but Clash API reports 国外流量 -> DIRECT
	clashSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"now": "DIRECT"})
	}))
	defer clashSrv.Close()
	portStr := clashSrv.Listener.Addr().String()
	idx := strings.LastIndex(portStr, ":")
	port, _ := strconv.Atoi(portStr[idx+1:])
	irDirectGroup := map[string]any{
		"proxies": []map[string]any{{"name": "HK-1", "type": "trojan"}},
		"network": map[string]any{"mixed_port": 7890, "clash_api_port": port},
	}
	bDir, _ := json.Marshal(irDirectGroup)
	_ = os.WriteFile(filepath.Join(storeData, "config.ir.json"), bDir, 0644)

	stDirect := checkDomesticVsProxyConnectivityWithWorkDir(context.Background(), workDir)
	if stDirect.Passed || !strings.Contains(stDirect.Detail, "DIRECT") {
		t.Fatalf("expected DIRECT group guard to catch false positive, got %+v", stDirect)
	}
}

func TestV1016_AutoFixResolvLoopMultiStackAndBackupOnce(t *testing.T) {
	tmp := t.TempDir()
	resolvConf := filepath.Join(tmp, "resolv.conf")
	_ = os.WriteFile(resolvConf, []byte("nameserver 127.0.0.1\n"), 0644)
	dhclientConf := filepath.Join(tmp, "dhclient.conf")
	_ = os.WriteFile(dhclientConf, []byte("# original dhclient\n"), 0644)
	resolvedDropIn := filepath.Join(tmp, "resolved.conf.d", "99-cubex.conf")
	resolvedDNSDropIn := filepath.Join(tmp, "resolved.conf.d", "99-cubex-dns.conf")

	var cmds []string
	deps := autoFixDeps{
		goos:              "linux",
		resolvConfPath:    resolvConf,
		dhcpcdConfPath:    filepath.Join(tmp, "missing-dhcpcd.conf"),
		dhclientConfPath:  dhclientConf,
		resolvedDropIn:    resolvedDropIn,
		resolvedDNSDropIn: resolvedDNSDropIn,
		systemdResolvReal: filepath.Join(tmp, "missing-systemd-resolv.conf"),
		nmcliBin:          "nmcli",
		runCmd: func(_ context.Context, name string, args ...string) (string, error) {
			line := name + " " + strings.Join(args, " ")
			cmds = append(cmds, line)
			if name == "systemctl" && len(args) >= 2 && args[0] == "is-active" {
				return "active", nil
			}
			if name == "nmcli" && len(args) >= 2 && args[1] == "-f" && args[2] == "RUNNING" {
				return "running", nil
			}
			if name == "nmcli" && strings.Contains(line, "connection show --active") {
				return "uuid-eth0:eth0\n", nil
			}
			return "", nil
		},
		detectDefaultGw: func() (string, string) { return "192.168.31.1", "eth0" },
	}

	res := autoFixResolvLoop(context.Background(), deps, "192.168.31.133", filepath.Join(tmp, "backup"), DoctorAutoFixItemResult{ID: "resolv_conf_loop_guard"})
	if res.Status != "fixed" {
		t.Fatalf("expected fixed, got %+v", res)
	}
	bakData, err := os.ReadFile(resolvConf + ".cubex.bak")
	if err != nil || string(bakData) != "nameserver 127.0.0.1\n" {
		t.Fatalf("expected original resolv.conf backed up once, got err=%v data=%q", err, string(bakData))
	}
	dhBak, err := os.ReadFile(dhclientConf + ".cubex.bak")
	if err != nil || string(dhBak) != "# original dhclient\n" {
		t.Fatalf("expected original dhclient.conf backed up once, got err=%v data=%q", err, string(dhBak))
	}
	dhAfter, _ := os.ReadFile(dhclientConf)
	if !strings.Contains(string(dhAfter), "supersede domain-name-servers 192.168.31.1, 223.5.5.5;") {
		t.Fatalf("expected dhclient supersede line, got %q", string(dhAfter))
	}
	resDrop, _ := os.ReadFile(resolvedDNSDropIn)
	if !strings.Contains(string(resDrop), "DNS=192.168.31.1 223.5.5.5") {
		t.Fatalf("expected systemd-resolved drop-in, got %q", string(resDrop))
	}
	joinedCmds := strings.Join(cmds, "\n")
	if !strings.Contains(joinedCmds, "nmcli con mod uuid-eth0 ipv4.dns 192.168.31.1 223.5.5.5") {
		t.Fatalf("expected nmcli modification command, got:\n%s", joinedCmds)
	}
}
