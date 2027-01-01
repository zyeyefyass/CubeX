package diagnostics

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenWrtFW4_LocateLANByNameNeverMutateZone0Wan(t *testing.T) {
	tmp := t.TempDir()
	relFile := filepath.Join(tmp, "openwrt_release")
	if err := os.WriteFile(relFile, []byte("DISTRIB_ID='ImmortalWrt'\n"), 0644); err != nil {
		t.Fatalf("write fake release file: %v", err)
	}

	uciState := map[string]string{
		"firewall.@zone[0]":         "zone",
		"firewall.@zone[0].name":    "wan",
		"firewall.@zone[0].forward": "REJECT",
		"firewall.@zone[1]":         "zone",
		"firewall.@zone[1].name":    "lan",
		"firewall.@zone[1].forward": "REJECT",
	}

	reloaded := false
	deps := openwrtFW4Deps{
		goos:         "linux",
		releaseFiles: []string{relFile},
		hasUCIBin:    func() bool { return true },
		isFW4Host:    func(context.Context) bool { return true },
		runUCICmd: func(_ context.Context, args ...string) (string, error) {
			if len(args) >= 3 && args[0] == "-q" && args[1] == "get" {
				v, ok := uciState[args[2]]
				if !ok {
					return "", fmt.Errorf("not found: %s", args[2])
				}
				return v, nil
			}
			if len(args) >= 3 && args[0] == "-q" && args[1] == "delete" {
				pfx := args[2]
				for k := range uciState {
					if k == pfx || strings.HasPrefix(k, pfx+".") {
						delete(uciState, k)
					}
				}
				return "", nil
			}
			if len(args) >= 2 && args[0] == "set" {
				kv := strings.SplitN(args[1], "=", 2)
				if len(kv) == 2 {
					uciState[kv[0]] = kv[1]
				}
				return "", nil
			}
			if len(args) >= 2 && args[0] == "commit" {
				return "", nil
			}
			return "", fmt.Errorf("unexpected uci args: %v", args)
		},
		reloadFirewall: func(context.Context) error {
			reloaded = true
			return nil
		},
	}

	before := checkOpenWrtFW4ForwardWithDeps(context.Background(), deps)
	if before.Passed {
		t.Fatalf("expected OpenWrt fw4 check to fail when lan forward=REJECT and cubex_bypass missing")
	}
	if !strings.Contains(before.Detail, "firewall.@zone[1](name=lan)") {
		t.Fatalf("expected detail to pinpoint @zone[1](name=lan), got: %s", before.Detail)
	}

	backupDir := filepath.Join(tmp, "backup")
	res := autoFixOpenWrtFW4ForwardWithDeps(context.Background(), deps, backupDir, DoctorAutoFixItemResult{ID: "openwrt_fw4_forward"})
	if res.Status != "fixed" || !reloaded || res.BackupPath == "" {
		t.Fatalf("expected fixed with backup & firewall reload, got: %+v reloaded=%v", res, reloaded)
	}

	// CRITICAL PATCH #3 ASSERTION: @zone[0] (wan) MUST REMAIN REJECT!
	if uciState["firewall.@zone[0].forward"] != "REJECT" {
		t.Fatalf("SAFETY VIOLATION: wan zone (@zone[0]) forward was mutated to %q", uciState["firewall.@zone[0].forward"])
	}
	// @zone[1] (lan) MUST BE ACCEPT!
	if uciState["firewall.@zone[1].forward"] != "ACCEPT" {
		t.Fatalf("expected lan zone (@zone[1]) forward=ACCEPT, got %q", uciState["firewall.@zone[1].forward"])
	}
	if uciState["firewall.cubex_bypass.dest_ip"] != "198.18.0.0/15" || uciState["firewall.cubex_bypass.no_flow_offload"] != "1" {
		t.Fatalf("missing cubex_bypass fw4 properties: %+v", uciState)
	}
	for key := range uciState {
		if strings.HasPrefix(key, "firewall.cubex_fakeip_hairpin") {
			t.Fatalf("unexpected Fake-IP SNAT configuration: %s", key)
		}
	}

	// Backup file must preserve prior REJECT value
	bakBytes, err := os.ReadFile(res.BackupPath)
	if err != nil || !strings.Contains(string(bakBytes), "forward=REJECT") {
		t.Fatalf("expected backup preserving forward=REJECT, err=%v data=%q", err, string(bakBytes))
	}

	after := checkOpenWrtFW4ForwardWithDeps(context.Background(), deps)
	if !after.Passed {
		t.Fatalf("expected OpenWrt fw4 check to PASS after fix, got: %+v", after)
	}

	// Repairing an unrelated forwarding problem must preserve both operator choices.
	const section = "firewall.cubex_fakeip_hairpin"
	for _, enabled := range []string{"0", "1"} {
		uciState[section] = "nat"
		uciState[section+".target"] = "MASQUERADE"
		uciState[section+".enabled"] = enabled
		uciState[section+".src_ip"] = "192.0.2.10"
		delete(uciState, "firewall.cubex_bypass.target")
		result := autoFixOpenWrtFW4ForwardWithDeps(context.Background(), deps, backupDir, DoctorAutoFixItemResult{})
		if result.Status != "fixed" || uciState["firewall.cubex_bypass.target"] != "ACCEPT" {
			t.Fatalf("forwarding repair failed: %+v", result)
		}
		if uciState[section+".enabled"] != enabled || uciState[section+".src_ip"] != "192.0.2.10" || uciState[section+".target"] != "MASQUERADE" {
			t.Fatalf("repair changed existing Fake-IP NAT policy (enabled=%s): %+v", enabled, uciState)
		}
	}
}
