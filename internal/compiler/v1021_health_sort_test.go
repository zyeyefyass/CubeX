package compiler_test

import (
	"encoding/json"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

func TestV1021_DualCoreHealthTierSortingAndAllDeadExemption(t *testing.T) {
	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "SG-Broken-MPLS", Type: "vless", Server: "198.51.100.1", Port: 443, UUID: "11111111-2222-3333-4444-555555555555", Delay: 0, DelayStatus: "timeout"},
		{Name: "SG-Standby", Type: "ss", Server: "198.51.100.2", Port: 8388, Cipher: "aes-128-gcm", Password: "sec", Delay: 0, DelayStatus: ""},
		{Name: "SG-LAN-Cascade", Type: "ss", Server: "192.168.50.2", Port: 7890, Cipher: "aes-128-gcm", Password: "sec", Delay: 2, DelayStatus: "ok"},
		{Name: "SG-Normal", Type: "ss", Server: "198.51.100.3", Port: 8388, Cipher: "aes-128-gcm", Password: "sec", Delay: 55, DelayStatus: "ok"},
	}
	ir.Groups = []schema.StrategyGroup{
		{
			Name:    "SG-Auto",
			Type:    "urltest",
			Proxies: []string{"SG-Broken-MPLS", "SG-Standby", "SG-LAN-Cascade", "SG-Normal"},
			Now:     "SG-Broken-MPLS",
		},
		{
			Name:    "AllDead-Auto",
			Type:    "fallback",
			Proxies: []string{"SG-Broken-MPLS"},
			Now:     "SG-Broken-MPLS",
		},
	}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatalf("BuildMihomo failed: %v", err)
	}
	var mhCfg struct {
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
	}
	if err := yaml.Unmarshal(mhBytes, &mhCfg); err != nil {
		t.Fatalf("unmarshal mihomo yaml: %v", err)
	}

	var mhAuto, mhDead []string
	for _, g := range mhCfg.ProxyGroups {
		if g.Name == "SG-Auto" {
			mhAuto = g.Proxies
		} else if g.Name == "AllDead-Auto" {
			mhDead = g.Proxies
		}
	}
	if len(mhAuto) != 4 || mhAuto[0] != "SG-LAN-Cascade" || mhAuto[1] != "SG-Normal" || mhAuto[2] != "SG-Standby" || mhAuto[3] != "SG-Broken-MPLS" {
		t.Errorf("Mihomo SG-Auto unexpected order: %v", mhAuto)
	}
	if len(mhDead) != 1 || mhDead[0] != "SG-Broken-MPLS" {
		t.Errorf("Mihomo AllDead-Auto expected preserved node, got %v", mhDead)
	}

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatalf("BuildSingbox failed: %v", err)
	}
	var sbCfg struct {
		Outbounds []struct {
			Tag       string   `json:"tag"`
			Outbounds []string `json:"outbounds"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(sbBytes, &sbCfg); err != nil {
		t.Fatalf("unmarshal singbox json: %v", err)
	}
	var sbAuto, sbDead []string
	for _, ob := range sbCfg.Outbounds {
		if ob.Tag == "SG-Auto" {
			sbAuto = ob.Outbounds
		} else if ob.Tag == "AllDead-Auto" {
			sbDead = ob.Outbounds
		}
	}
	if len(sbAuto) != 4 || sbAuto[0] != "SG-LAN-Cascade" || sbAuto[1] != "SG-Normal" || sbAuto[2] != "SG-Standby" || sbAuto[3] != "SG-Broken-MPLS" {
		t.Errorf("sing-box SG-Auto unexpected order: %v", sbAuto)
	}
	if len(sbDead) != 1 || sbDead[0] != "SG-Broken-MPLS" {
		t.Errorf("sing-box AllDead-Auto expected preserved node, got %v", sbDead)
	}
}
