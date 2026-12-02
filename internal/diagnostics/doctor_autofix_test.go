package diagnostics

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorAutoFix_WhitelistGuard(t *testing.T) {
	if !IsDoctorAutoFixAllowed("host_ip_forward") || !IsDoctorAutoFixAllowed("port_53_listener") {
		t.Fatal("expected whitelisted checks to be allowed")
	}
	if IsDoctorAutoFixAllowed("tun_device") || IsDoctorAutoFixAllowed("disk_space") || IsDoctorAutoFixAllowed("unknown_id") {
		t.Fatal("non-whitelisted checks must never be auto-fixed")
	}
}

func TestDoctorAutoFix_SysctlAndResolvAndResolved(t *testing.T) {
	tmp := t.TempDir()
	backupDir := filepath.Join(tmp, "backups")
	ipFwdFile := filepath.Join(tmp, "ip_forward")
	_ = os.WriteFile(ipFwdFile, []byte("0\n"), 0644)

	rpDir := filepath.Join(tmp, "conf")
	for _, sub := range []string{"all", "default", "eth0"} {
		_ = os.MkdirAll(filepath.Join(rpDir, sub), 0755)
		_ = os.WriteFile(filepath.Join(rpDir, sub, "rp_filter"), []byte("1\n"), 0644)
	}

	sysctlConf := filepath.Join(tmp, "99-cubex.conf")
	resolvConf := filepath.Join(tmp, "resolv.conf")
	_ = os.WriteFile(resolvConf, []byte("nameserver 127.0.0.53\n"), 0644)
	realResolv := filepath.Join(tmp, "real-resolv.conf")
	_ = os.WriteFile(realResolv, []byte("nameserver 223.5.5.5\n"), 0644)
	dhcpcdConf := filepath.Join(tmp, "dhcpcd.conf")
	_ = os.WriteFile(dhcpcdConf, []byte("hostname\n"), 0644)
	dropIn := filepath.Join(tmp, "resolved.conf.d", "99-cubex.conf")

	var ranCmds []string
	deps := autoFixDeps{
		goos:              "linux",
		sysctlConfPath:    sysctlConf,
		ipForwardProcPath: ipFwdFile,
		rpFilterProcDir:   rpDir,
		resolvConfPath:    resolvConf,
		dhcpcdConfPath:    dhcpcdConf,
		resolvedDropIn:    dropIn,
		systemdResolvReal: realResolv,
		runCmd: func(_ context.Context, name string, args ...string) (string, error) {
			ranCmds = append(ranCmds, name+" "+strings.Join(args, " "))
			if name == "iptables-save" {
				return "*nat\n-A POSTROUTING -j MASQUERADE\n-A POSTROUTING -o eth0 -j MASQUERADE\nCOMMIT\n", nil
			}
			return "", nil
		},
		listNatRules: func(_ context.Context) (string, error) {
			return "-A POSTROUTING -j MASQUERADE\n-A POSTROUTING -o eth0 -j MASQUERADE\n", nil
		},
		listPort53: func(_ context.Context) (string, error) {
			return `udp UNCONN 0 0 127.0.0.53:53 0.0.0.0:* users:(("systemd-resolve",pid=412,fd=13))`, nil
		},
		detectDefaultGw: func() (string, string) {
			return "10.0.0.1", "eth0"
		},
	}

	// 1. ip_forward
	r1 := executeAutoFixItem(context.Background(), deps, "host_ip_forward", "10.0.0.99", backupDir, CheckItemStatus{ID: "host_ip_forward"})
	if r1.Status != "fixed" {
		t.Fatalf("ip_forward expected fixed, got %+v", r1)
	}
	b, _ := os.ReadFile(ipFwdFile)
	if strings.TrimSpace(string(b)) != "1" {
		t.Fatalf("ip_forward not updated: %q", string(b))
	}

	// 2. rp_filter
	r2 := executeAutoFixItem(context.Background(), deps, "host_rp_filter", "10.0.0.99", backupDir, CheckItemStatus{ID: "host_rp_filter"})
	if r2.Status != "fixed" {
		t.Fatalf("rp_filter expected fixed, got %+v", r2)
	}
	sc, _ := os.ReadFile(sysctlConf)
	if !strings.Contains(string(sc), "net.ipv4.conf.eth0.rp_filter = 2") {
		t.Fatalf("99-cubex.conf missing eth0 rp_filter: %s", string(sc))
	}

	// 3. nat_masquerade: must ONLY delete unconditional global rule, NEVER touch -o eth0
	r3 := executeAutoFixItem(context.Background(), deps, "host_nat_masquerade", "10.0.0.99", backupDir, CheckItemStatus{ID: "host_nat_masquerade"})
	if r3.Status != "fixed" || r3.BackupPath == "" {
		t.Fatalf("nat_masquerade expected fixed with backup, got %+v", r3)
	}
	for _, cmd := range ranCmds {
		if strings.Contains(cmd, "-o eth0") {
			t.Fatalf("must NOT delete scoped -o eth0 MASQUERADE rule, ran: %s", cmd)
		}
	}

	// 4. port_53_listener with systemd-resolved: writes drop-in & switches resolv.conf off 127.0.0.53
	r4 := executeAutoFixItem(context.Background(), deps, "port_53_listener", "10.0.0.99", backupDir, CheckItemStatus{ID: "port_53_listener"})
	if r4.Status != "fixed" {
		t.Fatalf("port_53_listener expected fixed, got %+v", r4)
	}
	di, err := os.ReadFile(dropIn)
	if err != nil || !strings.Contains(string(di), "DNSStubListener=no") {
		t.Fatalf("drop-in missing DNSStubListener=no: %v %s", err, string(di))
	}
	curResolv, _ := os.ReadFile(resolvConf)
	if strings.Contains(string(curResolv), "127.0.0.53") {
		t.Fatalf("resolv.conf still points to 127.0.0.53 after disabling stub: %s", string(curResolv))
	}

	// 5. port_53_listener with dnsmasq: MUST refuse to kill & return manual_required
	deps.listPort53 = func(_ context.Context) (string, error) {
		return `udp UNCONN 0 0 0.0.0.0:53 0.0.0.0:* users:(("dnsmasq",pid=999,fd=4))`, nil
	}
	r5 := executeAutoFixItem(context.Background(), deps, "port_53_listener", "10.0.0.99", backupDir, CheckItemStatus{ID: "port_53_listener"})
	if r5.Status != "manual_required" {
		t.Fatalf("dnsmasq conflict must return manual_required, got %+v", r5)
	}

	// 6. resolv_conf_loop_guard: idempotent dhcpcd + safe resolv.conf
	_ = os.Remove(resolvConf)
	_ = os.WriteFile(resolvConf, []byte("nameserver 10.0.0.99\n"), 0644)
	r6 := executeAutoFixItem(context.Background(), deps, "resolv_conf_loop_guard", "10.0.0.99", backupDir, CheckItemStatus{ID: "resolv_conf_loop_guard"})
	if r6.Status != "fixed" {
		t.Fatalf("resolv_conf_loop_guard expected fixed, got %+v", r6)
	}
	dh, _ := os.ReadFile(dhcpcdConf)
	if !strings.Contains(string(dh), "nohook resolv.conf") {
		t.Fatalf("dhcpcd.conf missing nohook resolv.conf: %s", string(dh))
	}
}
