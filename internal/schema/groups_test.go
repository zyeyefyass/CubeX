package schema

import (
	"testing"
)

func TestRegionAndBusinessGroupsSync(t *testing.T) {
	ir := NewDefaultIR()

	// Inject sample proxy nodes representing different regions
	ir.Proxies = []ProxyNode{
		{Name: "DIRECT", Type: "direct"},
		{Name: "REJECT", Type: "block"},
		{Name: "🇭🇰 香港 01 [BGP]", Type: "ss", Server: "1.1.1.1", Port: 8388},
		{Name: "🇭🇰 香港 02 [CN2 GIA]", Type: "ss", Server: "1.1.1.2", Port: 8388},
		{Name: "🇹🇼 台湾 01 [Hinet]", Type: "ss", Server: "1.1.1.3", Port: 8388},
		{Name: "🇸🇬 新加坡 01 [AWS]", Type: "ss", Server: "1.1.1.4", Port: 8388},
		{Name: "[HHost-JP] 🇯🇵 cloud xtls-reality", Type: "vless", Server: "1.1.1.5", Port: 8388},
		{Name: "[Mtice] 🇯🇵 日本东京 01", Type: "ss", Server: "1.1.1.6", Port: 8388},
		{Name: "🇰🇷 韩国首尔 01", Type: "ss", Server: "1.1.1.7", Port: 8388},
		{Name: "🇺🇸 美国洛杉矶 01", Type: "ss", Server: "1.1.1.8", Port: 8388},
		{Name: "🇬🇧 英国伦敦 01", Type: "ss", Server: "1.1.1.9", Port: 8388},
		{Name: "🇩🇪 德国法兰克福 01", Type: "ss", Server: "1.1.1.10", Port: 8388},
	}

	SyncAllStrategyGroups(ir)

	// Check that 24 regional groups (8 regions * 3 policies) + standard business groups are created
	if len(ir.Groups) < 36 {
		t.Fatalf("expected at least 36 groups (24 regional + 12 business), got %d", len(ir.Groups))
	}
	disasterCount := 0
	for _, g := range ir.Groups {
		if g.Policy == "disaster" {
			disasterCount++
		}
	}
	if disasterCount != 8 {
		t.Fatalf("expected 8 regional disaster groups, got %d", disasterCount)
	}

	groupMap := make(map[string]StrategyGroup)
	for _, g := range ir.Groups {
		groupMap[g.Name] = g
	}

	// Verify Hong Kong region: manual deleted, auto -> fall -> disaster added
	if _, ok := groupMap["🇭🇰 香港手动"]; ok {
		t.Fatalf("unexpected '🇭🇰 香港手动' group, should be removed")
	}

	hkAuto, ok := groupMap["🇭🇰 香港自动"]
	if !ok {
		t.Fatalf("missing '🇭🇰 香港自动' group")
	}
	if len(hkAuto.Proxies) != 2 {
		t.Errorf("expected 2 HK proxies in '🇭🇰 香港自动', got %d", len(hkAuto.Proxies))
	}

	hkFall, ok := groupMap["🇭🇰 香港故转"]
	if !ok {
		t.Fatalf("missing '🇭🇰 香港故转' group")
	}
	if len(hkFall.Proxies) != 2 {
		t.Errorf("expected 2 HK proxies in '🇭🇰 香港故转', got %d", len(hkFall.Proxies))
	}

	hkDisaster, ok := groupMap["🇭🇰 香港容灾"]
	if !ok {
		t.Fatalf("missing '🇭🇰 香港容灾' group")
	}
	// HK Disaster contains nodes + DIRECT
	if len(hkDisaster.Proxies) < 2 {
		t.Errorf("expected at least 2 HK proxies in '🇭🇰 香港容灾', got %d", len(hkDisaster.Proxies))
	}

	// Verify Taiwan region groups
	twAuto, ok := groupMap["🇹🇼 台湾自动"]
	if !ok {
		t.Fatalf("missing '🇹🇼 台湾自动' group")
	}
	if len(twAuto.Proxies) != 1 {
		t.Errorf("expected 1 TW proxy, got %d", len(twAuto.Proxies))
	}

	// Verify Japan region groups
	jpAuto, ok := groupMap["🇯🇵 日本自动"]
	if !ok {
		t.Fatalf("missing '🇯🇵 日本自动' group")
	}
	if len(jpAuto.Proxies) != 2 {
		t.Errorf("expected 2 JP proxies in '🇯🇵 日本自动', got %d: %v", len(jpAuto.Proxies), jpAuto.Proxies)
	}

	// Verify Korea region groups
	krAuto, ok := groupMap["🇰🇷 韩国自动"]
	if !ok {
		t.Fatalf("missing '🇰🇷 韩国自动' group")
	}
	if len(krAuto.Proxies) != 1 {
		t.Errorf("expected 1 KR proxy in '🇰🇷 韩国自动', got %d: %v", len(krAuto.Proxies), krAuto.Proxies)
	}

	// Verify Singapore region groups
	sgAuto, ok := groupMap["🇸🇬 新加坡自动"]
	if !ok {
		t.Fatalf("missing '🇸🇬 新加坡自动' group")
	}
	if len(sgAuto.Proxies) != 1 {
		t.Errorf("expected 1 SG proxy, got %d", len(sgAuto.Proxies))
	}

	// Verify US region groups
	usAuto, ok := groupMap["🇺🇸 美国自动"]
	if !ok {
		t.Fatalf("missing '🇺🇸 美国自动' group")
	}
	if len(usAuto.Proxies) != 1 {
		t.Errorf("expected 1 US proxy, got %d", len(usAuto.Proxies))
	}

	// Verify Others region groups (UK, Germany)
	otherAuto, ok := groupMap["🌐 其它自动"]
	if !ok {
		t.Fatalf("missing '🌐 其它自动' group")
	}
	if len(otherAuto.Proxies) != 2 {
		t.Errorf("expected 2 Others proxies, got %d", len(otherAuto.Proxies))
	}

	// Verify Business Groups exist
	expectedBiz := []string{
		"🎯 国内流量",
		"🌐 国外流量",
		"AI",
		"Gemini & Antigravity",
		"YouTube",
		"Google",
		"GitHub & Docker",
		"Telegram",
		"Twitter (X)",
		"Netflix & 流媒体",
		"Apple 服务",
		"Microsoft",
		"Spotify",
		"Steam 游戏",
		"🐟 漏网之鱼",
	}

	for _, bName := range expectedBiz {
		if _, exists := groupMap[bName]; !exists {
			t.Errorf("expected business group %s to exist", bName)
		}
	}

	// Verify Region Statistics
	stats := ExtractRegionStats(ir)
	if len(stats) != len(StandardRegions) {
		t.Fatalf("expected %d region stats, got %d", len(StandardRegions), len(stats))
	}
}

func TestDisabledSubscriptionExclusion(t *testing.T) {
	ir := NewDefaultIR()
	ir.Subscriptions = []Subscription{
		{
			ID:      "sub-active",
			Name:    "高速云",
			Enabled: true,
		},
		{
			ID:      "sub-disabled",
			Name:    "极速云",
			Enabled: false,
		},
	}

	ir.Proxies = []ProxyNode{
		{Name: "[高速云] 🇯🇵 日本01", Type: "ss", Server: "1.1.1.1", Port: 8388, SubID: "sub-active"},
		{Name: "[极速云] 🇯🇵 日本02", Type: "ss", Server: "1.1.1.2", Port: 8388, SubID: "sub-disabled"},
		{Name: "[极速云] 🇺🇸 美国01", Type: "ss", Server: "1.1.1.3", Port: 8388, SubID: "sub-disabled"},
	}

	// Pre-populate group with Now pointing to disabled sub node
	ir.Groups = []StrategyGroup{
		{
			Name:    "Gemini & Antigravity",
			Type:    "select",
			Proxies: []string{"[高速云] 🇯🇵 日本01", "[极速云] 🇯🇵 日本02"},
			Now:     "[极速云] 🇯🇵 日本02",
		},
	}

	SyncAllStrategyGroups(ir)

	// Check Gemini & Antigravity group
	var geminiGroup *StrategyGroup
	for i := range ir.Groups {
		if ir.Groups[i].Name == "Gemini & Antigravity" {
			geminiGroup = &ir.Groups[i]
			break
		}
	}
	if geminiGroup == nil {
		t.Fatalf("Gemini & Antigravity group not found")
	}

	// Now should have fallen back away from the disabled node
	if geminiGroup.Now == "[极速云] 🇯🇵 日本02" {
		t.Errorf("expected Now to fall back from disabled sub node, but got %s", geminiGroup.Now)
	}

	// Proxies should not contain any nodes from sub-disabled
	for _, p := range geminiGroup.Proxies {
		if p == "[极速云] 🇯🇵 日本02" || p == "[极速云] 🇺🇸 美国01" {
			t.Errorf("found disabled sub node %s in group proxies", p)
		}
	}

	// Regional Japan group should only have [高速云] 🇯🇵 日本01
	for _, g := range ir.Groups {
		if g.Name == "🇯🇵 日本自动" {
			for _, p := range g.Proxies {
				if p == "[极速云] 🇯🇵 日本02" {
					t.Errorf("found disabled sub node in 🇯🇵 日本自动: %s", p)
				}
			}
		}
	}
}

func TestFilterNodesByKeywords(t *testing.T) {
	proxies := []ProxyNode{
		{Name: "[云] 🇭🇰 香港 BGP 01", Type: "vless", Server: "1.1.1.1", Port: 443},
		{Name: "[云] 🇭🇰 香港 专线 02", Type: "vmess", Server: "1.1.1.2", Port: 443},
		{Name: "[云] 🇯🇵 日本 BGP 01", Type: "trojan", Server: "1.1.1.3", Port: 443},
		{Name: "[云] 🇺🇸 美国 01", Type: "shadowsocks", Server: "1.1.1.4", Port: 443},
		{Name: "[云] 剩余流量: 100G", Type: "vless", Server: "1.1.1.5", Port: 443},
		{Name: "DIRECT", Type: "direct"},
	}

	// 1. Test OR logic
	resOR := FilterNodesByKeywords(proxies, []string{"香港", "日本"}, "OR", "")
	if len(resOR) != 3 {
		t.Fatalf("expected 3 nodes for OR, got %d: %v", len(resOR), resOR)
	}

	// 2. Test AND logic
	resAND := FilterNodesByKeywords(proxies, []string{"香港", "BGP"}, "AND", "")
	if len(resAND) != 1 || resAND[0] != "[云] 🇭🇰 香港 BGP 01" {
		t.Fatalf("expected 1 node for AND, got %d: %v", len(resAND), resAND)
	}

	// 3. Test Invalid Node Filtering
	resNotice := FilterNodesByKeywords(proxies, []string{"剩余流量"}, "OR", "")
	if len(resNotice) != 0 {
		t.Fatalf("expected informational notice node to be filtered, got: %v", resNotice)
	}

	// 4. Test Case-Insensitive matching
	resCase := FilterNodesByKeywords(proxies, []string{"bgp"}, "OR", "")
	if len(resCase) != 2 {
		t.Fatalf("expected 2 nodes for case-insensitive 'bgp', got %d: %v", len(resCase), resCase)
	}
}

func TestConfigIR_CloneDeepIsolation(t *testing.T) {
	orig := NewDefaultIR()
	orig.Meta.ActiveEngine = EngineSingbox
	orig.Proxies = append(orig.Proxies, ProxyNode{
		Name:      "n1",
		Type:      "vless",
		Server:    "1.2.3.4",
		Port:      443,
		RawConfig: map[string]any{"nested": map[string]any{"alpn": []string{"h2"}}},
	})
	idx := len(orig.Proxies) - 1
	orig.Rules = append(orig.Rules, Rule{Type: "DOMAIN-SUFFIX", Value: "example.com", Target: "DIRECT"})
	rIdx := len(orig.Rules) - 1
	orig.UserOverrides = &UserOverrideRules{ForceDirectDomains: []string{"example.org"}}

	cloned := orig.Clone()
	cloned.Meta.ActiveEngine = EngineMihomo
	cloned.Proxies[idx].Name = "mutated"
	cloned.Proxies[idx].RawConfig["nested"].(map[string]any)["alpn"].([]string)[0] = "http/1.1"
	cloned.Rules[rIdx].Value = "mutated.com"
	cloned.UserOverrides.ForceDirectDomains[0] = "mutated.org"

	if orig.Meta.ActiveEngine != EngineSingbox {
		t.Fatalf("orig Meta.ActiveEngine mutated")
	}
	if orig.Proxies[idx].Name != "n1" {
		t.Fatalf("orig Proxies[idx].Name mutated")
	}
	if orig.Proxies[idx].RawConfig["nested"].(map[string]any)["alpn"].([]string)[0] != "h2" {
		t.Fatalf("orig nested slice in RawConfig mutated")
	}
	if orig.Rules[rIdx].Value != "example.com" {
		t.Fatalf("orig Rules[rIdx] mutated")
	}
	if orig.UserOverrides.ForceDirectDomains[0] != "example.org" {
		t.Fatalf("orig UserOverrides mutated")
	}
}

func TestV1013_CustomOnlyAndOthersOnlyDefaultSelection(t *testing.T) {
	// Case 1: Only self-hosted custom node imported (Issue #19 bug reproduction).
	irCustom := NewDefaultIR()
	irCustom.Proxies = []ProxyNode{
		{Name: "MyVPS-01", Type: "vless", Server: "198.51.100.10", Port: 443, SubID: "custom"},
	}
	SyncAllStrategyGroups(irCustom)

	for _, gName := range []string{"🌐 国外流量", "YouTube", "AI", "🐟 漏网之鱼"} {
		found := false
		for _, g := range irCustom.Groups {
			if g.Name == gName {
				found = true
				if g.Now != "🏠 自建自动" {
					t.Fatalf("group %q expected defaultNow=🏠 自建自动 for custom-only setup, got %q", gName, g.Now)
				}
			}
		}
		if !found {
			t.Fatalf("missing expected business group %q", gName)
		}
	}

	// Verify HK regional failover also borrows custom node instead of falling back to DIRECT
	for _, g := range irCustom.Groups {
		if g.Name == "🇭🇰 香港自动" {
			if len(g.Proxies) == 1 && g.Proxies[0] == "DIRECT" {
				t.Fatalf("🇭🇰 香港自动 should borrow available custom node rather than DIRECT when custom nodes exist")
			}
		}
	}

	// Case 2: Only non-major-region nodes (e.g. Germany/UK -> OTHERS)
	irOthers := NewDefaultIR()
	irOthers.Proxies = []ProxyNode{
		{Name: "德国-Frankfurt-01", Type: "trojan", Server: "198.51.100.20", Port: 443, SubID: "sub1"},
	}
	SyncAllStrategyGroups(irOthers)

	for _, gName := range []string{"🌐 国外流量", "YouTube", "AI", "🐟 漏网之鱼"} {
		for _, g := range irOthers.Groups {
			if g.Name == gName && g.Now != "🌐 其它自动" {
				t.Fatalf("group %q expected defaultNow=🌐 其它自动 for others-only setup, got %q", gName, g.Now)
			}
		}
	}
}

func TestV1021_CombinedInformationalNodesAndZeroFalsePositive(t *testing.T) {
	shouldFilter := []string{
		"剩余流量：500GB",
		"套餐到期：2027-01-01",
		"更新客户端至最新版本",
		"客户端太旧，请升级",
		"使用教程：点击查看",
		"请到网站获取新地址",
		"官网：https://example.com",
		"Traffic: 120 GB",
		"Expire Date: 2027-05-01",
		"备用网址 https://sub.example.org",
	}
	for _, name := range shouldFilter {
		if !IsInformationalOrInvalidNode(name) {
			t.Errorf("expected informational notice %q to be filtered, but it was kept", name)
		}
	}

	mustPreserve := []string{
		"🇭🇰 香港 01 |0.1x",
		"🇸🇬 狮城 0.2x 备用",
		"❗ 🇯🇵 日本 0.1x",
		"自建更新测试线",
		"高速大流量中转节点",
		"日本官方直连专线",
		"[自建] 备用中转01",
	}
	for _, name := range mustPreserve {
		if IsInformationalOrInvalidNode(name) {
			t.Errorf("false positive: normal/low-multiplier node %q was wrongly filtered", name)
		}
	}
}

func TestV1021_SGBoundaryExcludesNewZealandAndNoticeWords(t *testing.T) {
	ir := NewDefaultIR()
	ir.Proxies = []ProxyNode{
		{Name: "🇸🇬 狮城 BGP 01", Type: "vless", Server: "198.51.100.1", Port: 443},
		{Name: "新01 [IPLC]", Type: "ss", Server: "198.51.100.2", Port: 443},
		{Name: "🇳🇿 新西兰奥克兰 01", Type: "vless", Server: "198.51.100.3", Port: 443},
		{Name: "New Zealand AKL", Type: "trojan", Server: "198.51.100.4", Port: 443},
		{Name: "高速更新测试线", Type: "ss", Server: "198.51.100.5", Port: 443},
		{Name: "最新中转线路 01", Type: "vmess", Server: "198.51.100.6", Port: 443},
	}

	SyncAllStrategyGroups(ir)

	var sgAuto, othersAuto *StrategyGroup
	for i := range ir.Groups {
		if ir.Groups[i].Name == "🇸🇬 新加坡自动" {
			sgAuto = &ir.Groups[i]
		} else if ir.Groups[i].Name == "🌐 其它自动" {
			othersAuto = &ir.Groups[i]
		}
	}
	if sgAuto == nil || othersAuto == nil {
		t.Fatalf("missing SG or OTHERS auto groups")
	}
	if len(sgAuto.Proxies) != 2 {
		t.Fatalf("expected 2 SG nodes, got %d: %v", len(sgAuto.Proxies), sgAuto.Proxies)
	}
	for _, wrong := range []string{"🇳🇿 新西兰奥克兰 01", "高速更新测试线", "最新中转线路 01"} {
		if containsString(sgAuto.Proxies, wrong) {
			t.Errorf("non-SG node %q leaked into 🇸🇬 新加坡自动", wrong)
		}
		if !containsString(othersAuto.Proxies, wrong) {
			t.Errorf("expected %q to fall back to 🌐 其它自动, got %v", wrong, othersAuto.Proxies)
		}
	}
}

func TestV1021_HealthTierSorting_CascadeSafe_And_AllDeadExemption(t *testing.T) {
	ir := NewDefaultIR()
	ir.Proxies = []ProxyNode{
		{Name: "🇸🇬 新加坡-Broken-MPLS", Type: "vless", Server: "198.51.100.10", Port: 443, Delay: 0, DelayStatus: "timeout"},
		{Name: "🇸🇬 新加坡-Standby", Type: "ss", Server: "198.51.100.11", Port: 443, Delay: 0, DelayStatus: ""},
		{Name: "🇸🇬 新加坡-LAN级联", Type: "vless", Server: "192.168.50.2", Port: 7890, Delay: 2, DelayStatus: "ok"},
		{Name: "🇸🇬 新加坡-Normal", Type: "trojan", Server: "198.51.100.12", Port: 443, Delay: 65, DelayStatus: "ok"},
		{Name: "🇯🇵 日本-Healthy", Type: "vless", Server: "198.51.100.13", Port: 443, Delay: 40, DelayStatus: "ok"},
	}

	SyncAllStrategyGroups(ir)

	var sgAuto, sgDisaster *StrategyGroup
	for i := range ir.Groups {
		if ir.Groups[i].Name == "🇸🇬 新加坡自动" {
			sgAuto = &ir.Groups[i]
		} else if ir.Groups[i].Name == "🇸🇬 新加坡容灾" {
			sgDisaster = &ir.Groups[i]
		}
	}
	if sgAuto == nil || sgDisaster == nil {
		t.Fatalf("missing SG groups")
	}
	// Expected order in SG Auto: 2 healthy nodes first (LAN级联 + Normal), then Standby, then Broken at tail
	if len(sgAuto.Proxies) != 4 {
		t.Fatalf("expected 4 nodes in SG Auto, got %v", sgAuto.Proxies)
	}
	if sgAuto.Proxies[0] != "🇸🇬 新加坡-LAN级联" || sgAuto.Proxies[1] != "🇸🇬 新加坡-Normal" {
		t.Errorf("expected 2ms LAN cascade & Normal healthy nodes at top, got %v", sgAuto.Proxies)
	}
	if sgAuto.Proxies[2] != "🇸🇬 新加坡-Standby" {
		t.Errorf("expected STANDBY node at index 2 (not evicted), got %v", sgAuto.Proxies)
	}
	if sgAuto.Proxies[3] != "🇸🇬 新加坡-Broken-MPLS" {
		t.Errorf("expected broken node demoted to tail, got %v", sgAuto.Proxies)
	}
	// In disaster group, cross-region healthy JP node must sit before broken local node
	jpIdx := -1
	brokenIdx := -1
	for i, n := range sgDisaster.Proxies {
		if n == "🇯🇵 日本-Healthy" {
			jpIdx = i
		}
		if n == "🇸🇬 新加坡-Broken-MPLS" {
			brokenIdx = i
		}
	}
	if jpIdx < 0 || brokenIdx < 0 || jpIdx >= brokenIdx {
		t.Errorf("expected cross-region healthy node before broken local node in 容灾, got %v", sgDisaster.Proxies)
	}

	// All-dead exemption: when every concrete node is failed, preserve all nodes and never collapse to DIRECT
	irDead := NewDefaultIR()
	irDead.Proxies = []ProxyNode{
		{Name: "🇯🇵 日本-01", Type: "vless", Server: "198.51.100.21", Port: 443, Delay: 0, DelayStatus: "timeout"},
		{Name: "🇯🇵 日本-02 [MPLS]", Type: "ss", Server: "198.51.100.22", Port: 443, Delay: 0, DelayStatus: "dns_failed"},
	}
	SyncAllStrategyGroups(irDead)
	for _, g := range irDead.Groups {
		if g.Name == "🇯🇵 日本自动" {
			if len(g.Proxies) != 2 || containsString(g.Proxies, "DIRECT") {
				t.Fatalf("all-dead exemption failed: expected 2 nodes retained without DIRECT fallback, got %v", g.Proxies)
			}
		}
	}
}

func TestV1021_AIGroupDynamicSubgroupHKMOLeakPrevention(t *testing.T) {
	// Case 1: Mixed setup with HK + US, and NO custom nodes -> 🏠 自建自动 borrows HK -> must be excluded from AI & Gemini
	ir := NewDefaultIR()
	ir.Proxies = []ProxyNode{
		{Name: "🇭🇰 香港 01", Type: "vless", Server: "198.51.100.30", Port: 443},
		{Name: "🇺🇸 美国 01", Type: "vless", Server: "198.51.100.31", Port: 443},
		{Name: "[自建] HK-专线", Type: "vless", Server: "198.51.100.32", Port: 443, SubID: "custom"},
		{Name: "HongKong-Relay", Type: "trojan", Server: "198.51.100.33", Port: 443},
	}
	SyncAllStrategyGroups(ir)

	for _, aiName := range []string{"AI", "Gemini & Antigravity"} {
		for _, g := range ir.Groups {
			if g.Name == aiName {
				for _, forbidden := range []string{"🏠 自建自动", "🏠 自建故转", "🌐 其它自动", "🌐 其它故转"} {
					if containsString(g.Proxies, forbidden) {
						t.Errorf("%s leaked HK-containing subgroup %q in %v", aiName, forbidden, g.Proxies)
					}
				}
			}
		}
	}
}

func TestV1021_FilterNodesByKeywordsWithExclude_And_AllExcludedFallback(t *testing.T) {
	proxies := []ProxyNode{
		{Name: "[云] 🇭🇰 香港 BGP 0.1x", Type: "vless", Server: "198.51.100.40", Port: 443},
		{Name: "[云] 🇭🇰 香港 IPLC 专线", Type: "vless", Server: "198.51.100.41", Port: 443},
		{Name: "[云] 🇸🇬 新加坡 测试 02", Type: "vmess", Server: "198.51.100.42", Port: 443},
		{Name: "DIRECT", Type: "direct"},
	}

	// Positive + Exclude with whitespace/case tolerance
	res := FilterNodesByKeywordsWithExclude(proxies, []string{"香港"}, []string{"", " 0.1X "}, "OR", "")
	if len(res) != 1 || res[0] != "[云] 🇭🇰 香港 IPLC 专线" {
		t.Fatalf("expected only IPLC line after excluding 0.1x, got %v", res)
	}

	// ALL logic with empty include keywords + exclude keywords
	resAll := FilterNodesByKeywordsWithExclude(proxies, nil, []string{"测试", "0.1x"}, "ALL", "")
	if len(resAll) != 1 || resAll[0] != "[云] 🇭🇰 香港 IPLC 专线" {
		t.Fatalf("expected ALL+exclude to return 1 clean node, got %v", resAll)
	}

	// All-excluded exemption: excluding "香港" when include only matched HK must fall back to pre-exclude matches
	resExempt := FilterNodesByKeywordsWithExclude(proxies, []string{"香港"}, []string{"香港"}, "OR", "")
	if len(resExempt) != 2 {
		t.Fatalf("expected all-excluded exemption to retain 2 HK matches, got %v", resExempt)
	}
}
