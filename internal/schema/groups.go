package schema

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// RegionDef defines standard geographic routing clusters.
type RegionDef struct {
	ID           string
	Name         string
	Flag         string
	Regex        *regexp.Regexp
	AutoName     string
	FallName     string
	DisasterName string
}

// StandardRegions defines standard geographic and custom node routing clusters.
var StandardRegions = []RegionDef{
	{
		ID:           "HK",
		Name:         "香港",
		Flag:         "🇭🇰",
		Regex:        regexp.MustCompile(`(?i)(🇭🇰|港|hk|hong\s*kong|hkt|cmi)`),
		AutoName:     "🇭🇰 香港自动",
		FallName:     "🇭🇰 香港故转",
		DisasterName: "🇭🇰 香港容灾",
	},
	{
		ID:           "TW",
		Name:         "台湾",
		Flag:         "🇹🇼",
		Regex:        regexp.MustCompile(`(?i)(🇹🇼|台|tw|taiwan|taipei|hinet|台北|新北|台中|高雄)`),
		AutoName:     "🇹🇼 台湾自动",
		FallName:     "🇹🇼 台湾故转",
		DisasterName: "🇹🇼 台湾容灾",
	},
	{
		ID:           "JP",
		Name:         "日本",
		Flag:         "🇯🇵",
		Regex:        regexp.MustCompile(`(?i)(🇯🇵|日|jp|japan|tokyo|osaka|saitama|yokohama|fukuoka|东京|大阪|埼玉|横滨|名古屋|福冈)`),
		AutoName:     "🇯🇵 日本自动",
		FallName:     "🇯🇵 日本故转",
		DisasterName: "🇯🇵 日本容灾",
	},
	{
		ID:           "KR",
		Name:         "韩国",
		Flag:         "🇰🇷",
		Regex:        regexp.MustCompile(`(?i)(🇰🇷|韩|kr|korea|seoul|incheon|首尔|仁川|春川)`),
		AutoName:     "🇰🇷 韩国自动",
		FallName:     "🇰🇷 韩国故转",
		DisasterName: "🇰🇷 韩国容灾",
	},
	{
		ID:           "SG",
		Name:         "新加坡",
		Flag:         "🇸🇬",
		Regex:        regexp.MustCompile(`(?i)(🇸🇬|新|sg|singapore|lion\s*city|狮城)`),
		AutoName:     "🇸🇬 新加坡自动",
		FallName:     "🇸🇬 新加坡故转",
		DisasterName: "🇸🇬 新加坡容灾",
	},
	{
		ID:           "US",
		Name:         "美国",
		Flag:         "🇺🇸",
		Regex:        regexp.MustCompile(`(?i)(🇺🇸|美|us|usa|united\s*states|america|los\s*angeles|silicon\s*valley|seattle|dallas|new\s*york|san\s*jose|chicago|phoenix|atlanta|virginia|oregon|portland|miami|denver|boston|houston|洛杉矶|硅谷|西雅图|达拉斯|纽约|圣何塞|芝加哥|凤凰城|亚特兰大|弗吉尼亚|俄勒冈|波特兰|迈阿密|丹佛|波士顿|休斯顿)`),
		AutoName:     "🇺🇸 美国自动",
		FallName:     "🇺🇸 美国故转",
		DisasterName: "🇺🇸 美国容灾",
	},
	{
		ID:           "CUSTOM",
		Name:         "自建",
		Flag:         "🏠",
		Regex:        nil, // Handled specifically for manually added nodes
		AutoName:     "🏠 自建自动",
		FallName:     "🏠 自建故转",
		DisasterName: "🏠 自建容灾",
	},
	{
		ID:           "OTHERS",
		Name:         "其它",
		Flag:         "🌐",
		Regex:        nil, // Catch-all for non-HK/TW/JP/KR/SG/US airport nodes
		AutoName:     "🌐 其它自动",
		FallName:     "🌐 其它故转",
		DisasterName: "🌐 其它容灾",
	},
}

// RegionalFailoverOrder defines the cross-region multi-active disaster failover priority
var RegionalFailoverOrder = map[string][]string{
	"HK":     {"TW", "SG", "JP", "KR", "US", "CUSTOM", "OTHERS"},
	"TW":     {"HK", "JP", "SG", "KR", "US", "CUSTOM", "OTHERS"},
	"JP":     {"KR", "SG", "HK", "TW", "US", "CUSTOM", "OTHERS"},
	"KR":     {"JP", "HK", "SG", "TW", "US", "CUSTOM", "OTHERS"},
	"SG":     {"HK", "JP", "TW", "KR", "US", "CUSTOM", "OTHERS"},
	"US":     {"TW", "JP", "KR", "SG", "CUSTOM", "OTHERS"},
	"CUSTOM": {"HK", "JP", "SG", "TW", "KR", "US", "OTHERS"},
	"OTHERS": {"HK", "JP", "SG", "TW", "KR", "US", "CUSTOM"},
}

// StandardBusinessGroups defines standard application routing groups matching user's config.yaml.
var StandardBusinessGroups = []struct {
	Name string
	Icon string
}{
	{Name: "🎯 国内流量", Icon: "direct"},
	{Name: "🌐 国外流量", Icon: "globe"},
	{Name: "AI", Icon: "openai"},
	{Name: "Gemini & Antigravity", Icon: "google"},
	{Name: "YouTube", Icon: "youtube"},
	{Name: "Google", Icon: "google"},
	{Name: "GitHub & Docker", Icon: "github"},
	{Name: "Telegram", Icon: "telegram"},
	{Name: "Twitter (X)", Icon: "twitter"},
	{Name: "Netflix & 流媒体", Icon: "netflix"},
	{Name: "Apple 服务", Icon: "apple"},
	{Name: "Microsoft", Icon: "microsoft"},
	{Name: "Spotify", Icon: "spotify"},
	{Name: "Steam 游戏", Icon: "steam"},
	{Name: "🐟 漏网之鱼", Icon: "fish"},
}

// AlignNodeAirportPrefixes prepends subscription/airport name to proxy node names if not already present.
func AlignNodeAirportPrefixes(ir *ConfigIR) {
	if ir == nil || len(ir.Proxies) == 0 {
		return
	}

	subNameMap := make(map[string]string)
	for _, sub := range ir.Subscriptions {
		if sub.ID != "" && sub.Name != "" {
			subNameMap[sub.ID] = sub.Name
		}
	}

	renameMap := make(map[string]string)

	for i := range ir.Proxies {
		p := &ir.Proxies[i]
		if p.Type == "direct" || p.Type == "block" || p.Type == "reject" {
			continue
		}

		if p.SubID == "custom" || strings.HasPrefix(p.Name, "[自建]") || (p.SubID == "" && strings.Contains(strings.ToLower(p.Name), "自建")) {
			if !strings.HasPrefix(p.Name, "[") {
				oldName := p.Name
				newName := fmt.Sprintf("[自建] %s", oldName)
				p.Name = newName
				renameMap[oldName] = newName
			}
			continue
		}

		airportName := ""
		if p.SubID != "" && subNameMap[p.SubID] != "" {
			airportName = subNameMap[p.SubID]
		}

		if airportName != "" {
			prefix := fmt.Sprintf("[%s]", airportName)
			if !strings.HasPrefix(p.Name, "[") {
				oldName := p.Name
				newName := fmt.Sprintf("%s %s", prefix, oldName)
				p.Name = newName
				renameMap[oldName] = newName
			}
		}
	}

	if len(renameMap) == 0 {
		return
	}

	// Also update groups referencing old node names
	for gi := range ir.Groups {
		g := &ir.Groups[gi]
		if newNow, exists := renameMap[g.Now]; exists {
			g.Now = newNow
		}
		for pi := range g.Proxies {
			if newP, exists := renameMap[g.Proxies[pi]]; exists {
				g.Proxies[pi] = newP
			}
		}
	}
}

// SyncAllStrategyGroups dynamically aligns region clusters (24 groups) and business routing groups.
func SyncAllStrategyGroups(ir *ConfigIR) {
	if ir == nil {
		return
	}

	// 0. Ensure standard DNS port is strictly 53 (never leak or divert to 1053)
	if ir.Network.DNSPort == 0 || ir.Network.DNSPort == 1053 {
		ir.Network.DNSPort = 53
	}

	// 1. Ensure all nodes have airport prefixes
	AlignNodeAirportPrefixes(ir)

	// Build map of disabled or exhausted subscriptions
	disabledSubIDs := make(map[string]bool)
	disabledSubPrefixes := make([]string, 0)
	for _, sub := range ir.Subscriptions {
		if !sub.Enabled || (sub.TotalBytes > 0 && sub.UsedBytes >= sub.TotalBytes) {
			if sub.ID != "" {
				disabledSubIDs[sub.ID] = true
			}
			if sub.Name != "" {
				disabledSubPrefixes = append(disabledSubPrefixes, fmt.Sprintf("[%s]", sub.Name))
			}
		}
	}

	isProxyDisabled := func(p *ProxyNode) bool {
		if p.Disabled {
			return true
		}
		if p.SubID != "" && disabledSubIDs[p.SubID] {
			return true
		}
		for _, pfx := range disabledSubPrefixes {
			if strings.HasPrefix(p.Name, pfx) {
				return true
			}
		}
		return false
	}

	isTagDisabled := func(tag string) bool {
		for _, pfx := range disabledSubPrefixes {
			if strings.HasPrefix(tag, pfx) {
				return true
			}
		}
		return false
	}

	// 1. Classify all proxies into regional buckets
	regionNodes := make(map[string][]string)
	for _, reg := range StandardRegions {
		regionNodes[reg.ID] = make([]string, 0)
	}

	for _, p := range ir.Proxies {
		if p.Type == "direct" || p.Type == "block" || p.Type == "reject" || isProxyDisabled(&p) {
			continue
		}
		name := p.Name
		if IsInformationalOrInvalidNode(name) {
			continue
		}

		// Check if it's a manually added custom node
		if p.SubID == "custom" || strings.HasPrefix(name, "[自建]") || (p.SubID == "" && strings.Contains(strings.ToLower(name), "自建")) {
			regionNodes["CUSTOM"] = append(regionNodes["CUSTOM"], name)
			continue
		}

		matched := false
		for _, reg := range StandardRegions {
			if reg.ID == "CUSTOM" || reg.ID == "OTHERS" {
				continue
			}
			// Strict isolation: HHost-JP node is strictly excluded from Taiwan groups
			if (reg.ID == "TW" || strings.Contains(reg.Name, "台湾")) && strings.Contains(strings.ToLower(name), "hhost") && strings.Contains(strings.ToLower(name), "jp") {
				continue
			}
			if matchRegionDef(reg, name) {
				regionNodes[reg.ID] = append(regionNodes[reg.ID], name)
				matched = true
				break
			}
		}
		if !matched {
			if p.SubID == "custom" || strings.HasPrefix(name, "[自建]") || strings.Contains(name, "自建") {
				regionNodes["CUSTOM"] = append(regionNodes["CUSTOM"], name)
			} else {
				regionNodes["OTHERS"] = append(regionNodes["OTHERS"], name)
			}
		}
	}

	// Universal Health Tiering + Quality Sorting: healthy tested nodes first, STANDBY preserved, broken demoted
	for regID, nList := range regionNodes {
		SortNodeNamesByHealthAndQuality(nList, ir.Proxies)
		regionNodes[regID] = nList
	}

	// Existing groups map for preserving selections and custom additions
	existingMap := make(map[string]StrategyGroup)
	for _, g := range ir.Groups {
		existingMap[g.Name] = g
	}

	newGroups := make([]StrategyGroup, 0)

	// Minimal core groups mode: keep only core domestic/overseas/fallback groups + user custom groups.
	// Built-in & custom rules pointing to pruned groups safely resolve to 🌐 国外流量 / 🐟 漏网之鱼 at compile time.
	if ir.Meta.MinimalGroups {
		concreteNodes := make([]string, 0)
		for _, p := range ir.Proxies {
			if p.Type != "direct" && p.Type != "block" && p.Type != "reject" && !isProxyDisabled(&p) {
				if IsInformationalOrInvalidNode(p.Name) {
					continue
				}
				concreteNodes = append(concreteNodes, p.Name)
			}
		}
		SortNodeNamesByHealthAndQuality(concreteNodes, ir.Proxies)

		overseasMembers := append([]string(nil), concreteNodes...)
		overseasMembers = append(overseasMembers, "DIRECT")

		domesticGrp := StrategyGroup{
			Name:     "🎯 国内流量",
			Type:     "select",
			Proxies:  []string{"DIRECT"},
			Now:      "DIRECT",
			Category: "business",
			Icon:     "direct",
		}
		if eg, ok := existingMap["🎯 国内流量"]; ok && eg.Now != "" && containsString(domesticGrp.Proxies, eg.Now) {
			domesticGrp.Now = eg.Now
		}

		overseasNow := "DIRECT"
		for _, m := range overseasMembers {
			if m != "DIRECT" {
				overseasNow = m
				break
			}
		}
		if eg, ok := existingMap["🌐 国外流量"]; ok && eg.Now != "" && containsString(overseasMembers, eg.Now) && !(eg.Now == "DIRECT" && len(concreteNodes) > 0) {
			overseasNow = eg.Now
		}
		overseasGrp := StrategyGroup{
			Name:     "🌐 国外流量",
			Type:     "select",
			Proxies:  overseasMembers,
			Now:      overseasNow,
			Category: "business",
			Icon:     "globe",
		}

		catchAllMembers := make([]string, 0, len(concreteNodes)+2)
		catchAllMembers = append(catchAllMembers, "🌐 国外流量")
		catchAllMembers = append(catchAllMembers, concreteNodes...)
		catchAllMembers = append(catchAllMembers, "DIRECT")
		catchAllNow := "🌐 国外流量"
		if eg, ok := existingMap["🐟 漏网之鱼"]; ok && eg.Now != "" && containsString(catchAllMembers, eg.Now) && !(eg.Now == "DIRECT" && len(concreteNodes) > 0) {
			catchAllNow = eg.Now
		}
		catchAllGrp := StrategyGroup{
			Name:     "🐟 漏网之鱼",
			Type:     "select",
			Proxies:  catchAllMembers,
			Now:      catchAllNow,
			Category: "business",
			Icon:     "fish",
		}

		newGroups = append(newGroups, domesticGrp, overseasGrp, catchAllGrp)
		for _, g := range ir.Groups {
			if !g.IsCustom || strings.Contains(g.Name, "??") || strings.Contains(g.Name, "\ufffd") || strings.TrimSpace(g.Name) == "" {
				continue
			}
			if len(g.FilterKeywords) > 0 || len(g.ExcludeKeywords) > 0 || g.FilterRegex != "" {
				matchedNodes := FilterNodesByKeywordsWithExclude(ir.Proxies, g.FilterKeywords, g.ExcludeKeywords, g.FilterLogic, g.FilterRegex)
				if len(matchedNodes) > 0 {
					SortNodeNamesByHealthAndQuality(matchedNodes, ir.Proxies)
					g.Proxies = matchedNodes
				} else {
					g.Proxies = []string{"DIRECT"}
				}
				if g.Now == "" || !containsString(g.Proxies, g.Now) {
					g.Now = g.Proxies[0]
				}
			}
			found := false
			for _, ng := range newGroups {
				if ng.Name == g.Name {
					found = true
					break
				}
			}
			if !found {
				newGroups = append(newGroups, g)
			}
		}
		enforceChainCycleAvoidance(ir, newGroups)
		ir.Groups = newGroups
		return
	}

	regionGroupMembers := make(map[string][]string, len(StandardRegions)*3)

	// 3. Ensure all Regional Strategy Groups exist (Sorted: 地区自动 -> 地区故转 -> 地区容灾)
	for _, reg := range StandardRegions {
		nodes := regionNodes[reg.ID]
		if len(nodes) == 0 {
			// Multi-active cross-region failover: borrow healthy regional nodes rather than prematurely falling back to DIRECT
			if failoverRegions, ok := RegionalFailoverOrder[reg.ID]; ok {
				for _, fRegID := range failoverRegions {
					if fNodes, fOk := regionNodes[fRegID]; fOk && len(fNodes) > 0 {
						for _, fn := range fNodes {
							if fn != "DIRECT" && !containsString(nodes, fn) {
								nodes = append(nodes, fn)
							}
						}
					}
				}
			}
			if len(nodes) == 0 {
				nodes = []string{"DIRECT"}
			} else {
				SortNodeNamesByHealthAndQuality(nodes, ir.Proxies)
			}
		}

		// (1) 地区自动 (url-test 最优延迟)
		autoGrp := StrategyGroup{
			Name:      reg.AutoName,
			Type:      "urltest",
			Proxies:   append([]string(nil), nodes...),
			Now:       nodes[0],
			URL:       "https://www.gstatic.com/generate_204",
			Interval:  300,
			Tolerance: 50,
			Category:  "region",
			Region:    reg.ID,
			Policy:    "auto",
			Icon:      reg.Flag,
		}
		newGroups = append(newGroups, autoGrp)
		regionGroupMembers[reg.AutoName] = autoGrp.Proxies

		// (2) 地区故转 (fallback 顺位主备)
		fallGrp := StrategyGroup{
			Name:     reg.FallName,
			Type:     "fallback",
			Proxies:  append([]string(nil), nodes...),
			Now:      nodes[0],
			URL:      "https://www.gstatic.com/generate_204",
			Interval: 300,
			Category: "region",
			Region:   reg.ID,
			Policy:   "fallback",
			Icon:     reg.Flag,
		}
		newGroups = append(newGroups, fallGrp)
		regionGroupMembers[reg.FallName] = fallGrp.Proxies

		// (3) 地区容灾 (disaster 跨区多活容灾兜底: 健康节点前置，明确失联/熔断节点下沉至容灾尾端)
		disasterNodes := append([]string{}, nodes...)
		if failoverRegions, ok := RegionalFailoverOrder[reg.ID]; ok {
			for _, fRegID := range failoverRegions {
				if fNodes, fOk := regionNodes[fRegID]; fOk && len(fNodes) > 0 {
					for _, fn := range fNodes {
						if fn != "DIRECT" && !containsString(disasterNodes, fn) {
							disasterNodes = append(disasterNodes, fn)
						}
					}
				}
			}
		}
		SortNodeNamesByHealthAndQuality(disasterNodes, ir.Proxies)
		if !containsString(disasterNodes, "DIRECT") {
			disasterNodes = append(disasterNodes, "DIRECT")
		}
		disasterGrp := StrategyGroup{
			Name:     reg.DisasterName,
			Type:     "fallback",
			Proxies:  disasterNodes,
			Now:      disasterNodes[0],
			URL:      "https://www.gstatic.com/generate_204",
			Interval: 180,
			Category: "region",
			Region:   reg.ID,
			Policy:   "disaster",
			Icon:     reg.Flag,
		}
		newGroups = append(newGroups, disasterGrp)
		regionGroupMembers[reg.DisasterName] = disasterGrp.Proxies
	}

	// 4. Ensure Business Routing Groups exist (Order: 地区自动, 地区故转, 地区容灾)
	allRegionalCandidateProxies := make([]string, 0)
	for _, reg := range StandardRegions {
		allRegionalCandidateProxies = append(allRegionalCandidateProxies, reg.AutoName, reg.FallName, reg.DisasterName)
	}
	// Append concrete proxy nodes as well for granular manual override (with quality sorting)
	concreteNodes := make([]string, 0)
	for _, p := range ir.Proxies {
		if p.Type != "direct" && p.Type != "block" && p.Type != "reject" && !isProxyDisabled(&p) {
			if IsInformationalOrInvalidNode(p.Name) {
				continue
			}
			concreteNodes = append(concreteNodes, p.Name)
		}
	}
	SortNodeNamesByHealthAndQuality(concreteNodes, ir.Proxies)
	allRegionalCandidateProxies = append(allRegionalCandidateProxies, concreteNodes...)
	allRegionalCandidateProxies = append(allRegionalCandidateProxies, "DIRECT")

	groupContainsHKOrMO := func(groupName string) bool {
		members, ok := regionGroupMembers[groupName]
		if !ok {
			return false
		}
		for _, m := range members {
			if containsHKOrMONodeName(m) {
				return true
			}
		}
		return false
	}

	isAIOrSensitiveGroup := func(name string) bool {
		lower := strings.ToLower(name)
		return strings.Contains(lower, "ai") || strings.Contains(lower, "gemini") ||
			strings.Contains(lower, "antigravity") || strings.Contains(lower, "openai") ||
			strings.Contains(lower, "claude") || strings.Contains(lower, "chatgpt") ||
			strings.Contains(lower, "tiktok")
	}

	for _, bg := range StandardBusinessGroups {
		candidates := append([]string{}, allRegionalCandidateProxies...)

		// 严格合规隔离与专属优化：AI与敏感服务 (Gemini / Antigravity / OpenAI / Claude / TikTok)
		// 严格禁止中国大陆、中国香港、中国澳门出站，并优先将专线与流媒体/AI解锁节点前置
		if isAIOrSensitiveGroup(bg.Name) {
			aiCandidates := make([]string, 0, len(candidates))
			aiSpecialNodes := make([]string, 0)
			otherNodes := make([]string, 0)

			// Preferred low-latency AI regions
			preferredAIRegions := []string{
				"🇸🇬 新加坡自动", "🇯🇵 日本自动", "🇹🇼 台湾自动", "🇺🇸 美国自动", "🇰🇷 韩国自动",
				"🇸🇬 新加坡故转", "🇯🇵 日本故转", "🇹🇼 台湾故转", "🇺🇸 美国故转",
				"🇸🇬 新加坡容灾", "🇯🇵 日本容灾", "🇹🇼 台湾容灾", "🇺🇸 美国容灾",
			}

			for _, c := range candidates {
				if containsHKOrMONodeName(c) || c == "DIRECT" || c == "REJECT" || c == "block" {
					continue
				}
				// Dynamic subgroup leak guard: exclude region subgroups (e.g. 其它自动/故转, 自建自动/故转)
				// only when their resolved members actually contain HK/MO outbounds.
				if groupContainsHKOrMO(c) {
					continue
				}
				cLower := strings.ToLower(c)

				// Check if it's one of the preferred dynamic groups
				if containsString(preferredAIRegions, c) {
					continue // Will be added in priority order below
				}

				// Check if it's an explicit AI/Streaming certified node
				if strings.Contains(cLower, "ai") || strings.Contains(cLower, "openai") ||
					strings.Contains(cLower, "claude") || strings.Contains(cLower, "chatgpt") ||
					strings.Contains(c, "流媒体") || strings.Contains(cLower, "mpls") {
					aiSpecialNodes = append(aiSpecialNodes, c)
				} else {
					otherNodes = append(otherNodes, c)
				}
			}

			for _, pref := range preferredAIRegions {
				if containsString(candidates, pref) {
					aiCandidates = append(aiCandidates, pref)
				}
			}
			aiCandidates = append(aiCandidates, aiSpecialNodes...)
			aiCandidates = append(aiCandidates, otherNodes...)

			if len(aiCandidates) > 0 {
				candidates = aiCandidates
			}
		}

		hasNativeNodes := func(groupName string) bool {
			if groupName == "" || groupName == "DIRECT" || groupName == "REJECT" || groupName == "block" {
				return false
			}
			for _, reg := range StandardRegions {
				if reg.AutoName == groupName || reg.FallName == groupName || reg.DisasterName == groupName {
					return len(regionNodes[reg.ID]) > 0
				}
			}
			return true
		}

		pickPreferredDefault := func(prefs []string) string {
			// Pass 1: strictly choose preferred regional auto group that owns real native nodes
			for _, pref := range prefs {
				if containsString(candidates, pref) && hasNativeNodes(pref) {
					return pref
				}
			}
			// Pass 2: pick any candidate with real non-DIRECT nodes (covers custom/other/single nodes)
			for _, c := range candidates {
				if c == "DIRECT" || c == "REJECT" || c == "block" {
					continue
				}
				if hasNativeNodes(c) {
					return c
				}
			}
			// Pass 3: only when zero real nodes exist anywhere, fall back to first preferred candidate
			for _, pref := range prefs {
				if containsString(candidates, pref) {
					return pref
				}
			}
			return candidates[0]
		}

		defaultNow := candidates[0]
		if bg.Name == "Apple 服务" || bg.Name == "Microsoft" || bg.Name == "🎯 国内流量" {
			defaultNow = "DIRECT"
		} else if bg.Name == "AI" || bg.Name == "Gemini & Antigravity" {
			// Prioritize low-latency Asia-Pacific AI-unlocked regions first (SG -> JP -> TW -> US -> CUSTOM -> OTHERS)
			defaultNow = pickPreferredDefault([]string{"🇸🇬 新加坡自动", "🇯🇵 日本自动", "🇹🇼 台湾自动", "🇺🇸 美国自动", "🏠 自建自动", "🌐 其它自动"})
		} else if bg.Name == "YouTube" || bg.Name == "Netflix & 流媒体" || bg.Name == "Google" {
			defaultNow = pickPreferredDefault([]string{"🇯🇵 日本自动", "🇭🇰 香港自动", "🇸🇬 新加坡自动", "🇹🇼 台湾自动", "🇺🇸 美国自动", "🏠 自建自动", "🌐 其它自动"})
		} else {
			// All other foreign groups (🌐 国外流量, 🐟 漏网之鱼, Telegram, Twitter, GitHub, etc.)
			defaultNow = pickPreferredDefault([]string{"🇭🇰 香港自动", "🇯🇵 日本自动", "🇸🇬 新加坡自动", "🇹🇼 台湾自动", "🇺🇸 美国自动", "🏠 自建自动", "🌐 其它自动"})
		}

		bizGrp := StrategyGroup{
			Name:     bg.Name,
			Type:     "select",
			Proxies:  candidates,
			Now:      defaultNow,
			Category: "business",
			Icon:     bg.Icon,
			IsCustom: false,
		}

		validCandidateMap := make(map[string]bool)
		for _, c := range candidates {
			validCandidateMap[c] = true
		}

		if eg, exists := existingMap[bg.Name]; exists {
			if eg.Now != "" && containsString(candidates, eg.Now) && !isTagDisabled(eg.Now) && !IsInformationalOrInvalidNode(eg.Now) {
				if eg.Now == "DIRECT" && bg.Name != "Apple 服务" && bg.Name != "Microsoft" && bg.Name != "🎯 国内流量" {
					bizGrp.Now = defaultNow
				} else if (bg.Name == "AI" || bg.Name == "Gemini & Antigravity") && (eg.Now == "🇭🇰 香港自动" || eg.Now == "🇭🇰 香港故转" || eg.Now == "🇭🇰 香港容灾") {
					bizGrp.Now = defaultNow
				} else if !hasNativeNodes(eg.Now) && bg.Name != "Apple 服务" && bg.Name != "Microsoft" && bg.Name != "🎯 国内流量" {
					// Self-healing: if selected region has no native nodes, automatically adopt defaultNow (the region with healthy nodes)
					bizGrp.Now = defaultNow
				} else {
					bizGrp.Now = eg.Now
				}
			} else {
				bizGrp.Now = defaultNow
			}
			if len(eg.Proxies) > 0 {
				bizGrp.Proxies = mergeProxiesFiltered(validCandidateMap, candidates, eg.Proxies)
			}
		} else if bg.Name == "AI" || bg.Name == "Gemini & Antigravity" {
			for _, oldName := range []string{"OpenAI & AI", "OpenAI / Claude", "OpenAI", "ChatGPT"} {
				if eg, ok := existingMap[oldName]; ok {
					if eg.Now != "" && containsString(candidates, eg.Now) {
						if eg.Now == "DIRECT" {
							bizGrp.Now = defaultNow
						} else {
							bizGrp.Now = eg.Now
						}
					}
					if len(eg.Proxies) > 0 {
						bizGrp.Proxies = mergeProxiesUnique(candidates, eg.Proxies)
					}
					break
				}
			}
		}
		newGroups = append(newGroups, bizGrp)
	}

	// 5. Preserve user custom-added business groups (filter out corrupt or placeholder names)
	for _, g := range ir.Groups {
		if g.IsCustom {
			// Skip corrupted names like '?? Spotify??' or empty
			if strings.Contains(g.Name, "??") || strings.Contains(g.Name, "\ufffd") || strings.TrimSpace(g.Name) == "" {
				continue
			}
			// Strict isolation: if custom group name contains "台湾", exclude HHost-JP
			if strings.Contains(g.Name, "台湾") {
				filteredProxies := make([]string, 0, len(g.Proxies))
				for _, px := range g.Proxies {
					pxLower := strings.ToLower(px)
					if strings.Contains(pxLower, "hhost") && strings.Contains(pxLower, "jp") {
						continue
					}
					filteredProxies = append(filteredProxies, px)
				}
				g.Proxies = filteredProxies
				if strings.Contains(strings.ToLower(g.Now), "hhost") && strings.Contains(strings.ToLower(g.Now), "jp") {
					if len(g.Proxies) > 0 {
						g.Now = g.Proxies[0]
					}
				}
			}

			// Dynamic multi-keyword filtering (OR / AND / ALL logic + optional ExcludeKeywords)
			if len(g.FilterKeywords) > 0 || len(g.ExcludeKeywords) > 0 || g.FilterRegex != "" {
				matchedNodes := FilterNodesByKeywordsWithExclude(ir.Proxies, g.FilterKeywords, g.ExcludeKeywords, g.FilterLogic, g.FilterRegex)
				if len(matchedNodes) > 0 {
					SortNodeNamesByHealthAndQuality(matchedNodes, ir.Proxies)
					g.Proxies = matchedNodes
				} else {
					g.Proxies = []string{"DIRECT"}
				}
				if g.Now == "" || !containsString(g.Proxies, g.Now) {
					g.Now = g.Proxies[0]
				}
			}

			// Strict compliance: if custom group is AI or TikTok, filter out HK, MO, and DIRECT outbounds
			if isAIOrSensitiveGroup(g.Name) {
				filteredProxies := make([]string, 0, len(g.Proxies))
				for _, px := range g.Proxies {
					if containsHKOrMONodeName(px) || groupContainsHKOrMO(px) || px == "DIRECT" {
						continue
					}
					filteredProxies = append(filteredProxies, px)
				}
				if len(filteredProxies) > 0 {
					g.Proxies = filteredProxies
				}
				if containsHKOrMONodeName(g.Now) || groupContainsHKOrMO(g.Now) || g.Now == "DIRECT" {
					if len(g.Proxies) > 0 {
						g.Now = g.Proxies[0]
					}
				}
			}
			// Skip if already in newGroups
			found := false
			for _, ng := range newGroups {
				if ng.Name == g.Name {
					found = true
					break
				}
			}
			if !found {
				newGroups = append(newGroups, g)
			}
		}
	}

	enforceChainCycleAvoidance(ir, newGroups)
	ir.Groups = newGroups
}

func buildNormalizedNodeDialerMap(ir *ConfigIR) (map[string]string, map[string]bool) {
	nodeDialer := make(map[string]string)
	activeNodes := make(map[string]bool)
	if ir == nil {
		return nodeDialer, activeNodes
	}
	subNameByID := make(map[string]string, len(ir.Subscriptions))
	disabledSubIDs := make(map[string]bool)
	for _, s := range ir.Subscriptions {
		if s.ID != "" && s.Name != "" {
			subNameByID[s.ID] = s.Name
		}
		if !s.Enabled || (s.TotalBytes > 0 && s.UsedBytes >= s.TotalBytes) {
			disabledSubIDs[s.ID] = true
		}
	}
	for _, p := range ir.Proxies {
		if p.Name == "" || p.Disabled || (p.SubID != "" && disabledSubIDs[p.SubID]) {
			continue
		}
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt == "" || pt == "direct" || pt == "block" || pt == "reject" {
			continue
		}
		activeNodes[p.Name] = true
	}
	for _, p := range ir.Proxies {
		if !activeNodes[p.Name] {
			continue
		}
		rawTarget := ExtractProxyDialerTarget(p)
		if rawTarget == "" || IsReservedChainTarget(rawTarget) || rawTarget == p.Name {
			continue
		}
		target := rawTarget
		if p.SubID != "" {
			if sn := strings.TrimSpace(subNameByID[p.SubID]); sn != "" {
				prefixed := fmt.Sprintf("[%s] %s", sn, rawTarget)
				if activeNodes[prefixed] {
					target = prefixed
				}
			}
		}
		if !IsReservedChainTarget(target) && target != p.Name {
			nodeDialer[p.Name] = target
		}
	}
	return nodeDialer, activeNodes
}

func nodeDependsOnTargetGroup(startNode, targetGroup string, nodeDialer map[string]string, groupMembers map[string][]string) bool {
	visited := make(map[string]bool, 16)
	var dfs func(cur string, viaDialer bool) bool
	dfs = func(cur string, viaDialer bool) bool {
		if cur == "" || IsReservedChainTarget(cur) {
			return false
		}
		if viaDialer && cur == targetGroup {
			return true
		}
		key := cur
		if visited[key] {
			return false
		}
		visited[key] = true
		if next, ok := nodeDialer[cur]; ok && next != "" {
			if dfs(next, true) {
				return true
			}
		}
		if members, ok := groupMembers[cur]; ok {
			for _, m := range members {
				if dfs(m, true) {
					return true
				}
			}
		}
		return false
	}
	if firstHop, ok := nodeDialer[startNode]; ok && firstHop != "" {
		visited[startNode] = true
		return dfs(firstHop, true)
	}
	return false
}

// enforceChainCycleAvoidance prevents implicit cross-group cycles by removing any chained landing node
// from groups that it depends on directly or transitively as a dialer/detour hop.
func enforceChainCycleAvoidance(ir *ConfigIR, groups []StrategyGroup) {
	if ir == nil || len(groups) == 0 {
		return
	}
	nodeDialer, activeNodes := buildNormalizedNodeDialerMap(ir)
	if len(nodeDialer) == 0 {
		return
	}

	maxIter := len(groups) + 2
	for iter := 0; iter < maxIter; iter++ {
		changed := false
		groupMembers := make(map[string][]string, len(groups))
		for _, g := range groups {
			groupMembers[g.Name] = g.Proxies
		}
		for i := range groups {
			g := &groups[i]
			filtered := make([]string, 0, len(g.Proxies))
			removedNow := false
			for _, member := range g.Proxies {
				if activeNodes[member] && nodeDependsOnTargetGroup(member, g.Name, nodeDialer, groupMembers) {
					if g.Now == member {
						removedNow = true
					}
					changed = true
					continue
				}
				filtered = append(filtered, member)
			}
			if len(filtered) != len(g.Proxies) {
				if len(filtered) == 0 {
					filtered = []string{"DIRECT"}
				}
				g.Proxies = filtered
				if removedNow || g.Now == "" || !containsString(filtered, g.Now) {
					g.Now = filtered[0]
				}
			}
		}
		if !changed {
			break
		}
	}
}

// DetectChainCycle reports a descriptive cycle chain if the IR's DialerProxy graph contains any cycle
// across direct node hops or strategy group memberships.
func DetectChainCycle(ir *ConfigIR) (string, bool) {
	if ir == nil {
		return "", false
	}
	nodeDialer, activeNodes := buildNormalizedNodeDialerMap(ir)
	if len(nodeDialer) == 0 {
		return "", false
	}
	groupMembers := make(map[string][]string, len(ir.Groups))
	for _, g := range ir.Groups {
		groupMembers[g.Name] = g.Proxies
	}

	// 0=unvisited, 1=visiting, 2=done
	color := make(map[string]int, len(nodeDialer)+len(groupMembers))
	stack := make([]string, 0, 16)

	var dfs func(u string) (string, bool)
	dfs = func(u string) (string, bool) {
		color[u] = 1
		stack = append(stack, u)
		var nexts []string
		if activeNodes[u] {
			if t := nodeDialer[u]; t != "" {
				nexts = []string{t}
			}
		} else if members, ok := groupMembers[u]; ok {
			nexts = members
		}
		for _, v := range nexts {
			if IsReservedChainTarget(v) {
				continue
			}
			if color[v] == 1 {
				start := 0
				for idx, s := range stack {
					if s == v {
						start = idx
						break
					}
				}
				chain := append(append([]string(nil), stack[start:]...), v)
				return strings.Join(chain, " -> "), true
			}
			if color[v] == 0 {
				if desc, cyclic := dfs(v); cyclic {
					return desc, true
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[u] = 2
		return "", false
	}

	for n := range nodeDialer {
		if color[n] == 0 {
			if desc, cyclic := dfs(n); cyclic {
				return desc, true
			}
		}
	}
	return "", false
}

// GetRegionSummary returns statistics for the 7 geographic regions.
type RegionStat struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Flag          string   `json:"flag"`
	TotalNodes    int      `json:"total_nodes"`
	ActiveNode    string   `json:"active_node"`
	LatencyMs     int      `json:"latency_ms"`
	AutoGroup     string   `json:"auto_group"`
	FallGroup     string   `json:"fall_group"`
	DisasterGroup string   `json:"disaster_group"`
	NodeNames     []string `json:"node_names"`
}

func ExtractRegionStats(ir *ConfigIR) []RegionStat {
	if ir == nil {
		return nil
	}

	SyncAllStrategyGroups(ir)

	stats := make([]RegionStat, 0, len(StandardRegions))
	groupMap := make(map[string]StrategyGroup)
	for _, g := range ir.Groups {
		groupMap[g.Name] = g
	}

	for _, reg := range StandardRegions {
		autoGrp := groupMap[reg.AutoName]
		nodes := make([]string, 0)
		for _, p := range autoGrp.Proxies {
			if p != "DIRECT" && p != "REJECT" {
				nodes = append(nodes, p)
			}
		}

		stat := RegionStat{
			ID:            reg.ID,
			Name:          reg.Name,
			Flag:          reg.Flag,
			TotalNodes:    len(nodes),
			ActiveNode:    autoGrp.Now,
			LatencyMs:     32, // calculated or default
			AutoGroup:     reg.AutoName,
			FallGroup:     reg.FallName,
			DisasterGroup: reg.DisasterName,
			NodeNames:     nodes,
		}

		if stat.ActiveNode == "" && len(nodes) > 0 {
			stat.ActiveNode = nodes[0]
		}
		stats = append(stats, stat)
	}

	return stats
}

func mergeProxiesUnique(base, extra []string) []string {
	seen := make(map[string]bool)
	res := make([]string, 0, len(base)+len(extra))
	for _, item := range base {
		if strings.HasSuffix(item, "容灾") {
			continue
		}
		if !seen[item] {
			seen[item] = true
			res = append(res, item)
		}
	}
	for _, item := range extra {
		if strings.HasSuffix(item, "容灾") {
			continue
		}
		if !seen[item] {
			seen[item] = true
			res = append(res, item)
		}
	}
	return res
}

func mergeProxiesFiltered(validCandidates map[string]bool, base, extra []string) []string {
	seen := make(map[string]bool)
	res := make([]string, 0, len(base)+len(extra))
	for _, item := range base {
		if strings.HasSuffix(item, "容灾") || IsInformationalOrInvalidNode(item) {
			continue
		}
		if !seen[item] {
			seen[item] = true
			res = append(res, item)
		}
	}
	for _, item := range extra {
		if strings.HasSuffix(item, "容灾") || IsInformationalOrInvalidNode(item) {
			continue
		}
		if validCandidates[item] && !seen[item] {
			seen[item] = true
			res = append(res, item)
		}
	}
	return res
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

var (
	// 组合特征伪节点识别正则：对"更新/重置/到期/流量/官方/备用/额度"等高碰撞词必须匹配公告/数值/日期/网址语境，
	// 严禁仅凭孤立汉字或 "|0.1x" 等低倍率标识误杀正常自建与高性价比线路。
	pseudoNodeComboPatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:更新|升级).{0,8}(?:客户端|订阅|软件|版本|app)`),
		regexp.MustCompile(`(?i)(?:客户端|软件|版本).{0,6}(?:更新|太旧|过旧|升级)`),
		regexp.MustCompile(`(?i)(?:剩余|已用|可用|本月|重置|套餐|总计|共).{0,6}(?:流量|额度|traffic|balance)`),
		regexp.MustCompile(`(?i)(?:流量|traffic|balance)\s*[:：]\s*(?:\d|未知|不限)`),
		regexp.MustCompile(`(?i)\b(?:traffic|balance)\b.{0,12}\d+(?:\.\d+)?\s*(?:kb|mb|gb|tb|pb|g|t|m)`),
		regexp.MustCompile(`(?i)(?:到期|过期|有效期|重置|续费).{0,10}(?:\d{4}[-/年]\d{1,2}|\d+\s*(?:天|日|小时|个月)|[:：]\s*\S+)`),
		regexp.MustCompile(`(?i)(?:官网|官方|客服|群组|频道|网站|网址|通知|公告|教程|返利)\s*[:：]\s*\S+`),
		regexp.MustCompile(`(?i)(?:官网|官方|网址|网站|群组|频道|客服)\s*(?:https?://|[a-z0-9-]+\.[a-z]{2,})`),
		regexp.MustCompile(`(?i)(?:访问|前往|点击|加入|关注|联系|查看).{0,6}(?:官网|网站|网址|群组|频道|客服|通知|公告|教程)`),
		regexp.MustCompile(`(?i)备用\s*(?:网址|地址|域名|官网|群组)`),
	}
	sgFalsePositiveReplacer = strings.NewReplacer(
		"新西兰", " ",
		"new zealand", " ",
		"更新", " ",
		"最新", " ",
		"创新", " ",
		"刷新", " ",
		"新增", " ",
		"全新", " ",
		"新颖", " ",
	)
)

func matchRegionDef(reg RegionDef, name string) bool {
	if reg.Regex == nil {
		return false
	}
	if reg.ID == "SG" {
		normalized := sgFalsePositiveReplacer.Replace(strings.ToLower(name))
		return reg.Regex.MatchString(normalized)
	}
	return reg.Regex.MatchString(name)
}

func containsHKOrMONodeName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(name, "香港") || strings.Contains(lower, "hk") || strings.Contains(name, "🇭🇰") ||
		strings.Contains(lower, "hong kong") || strings.Contains(lower, "hongkong") ||
		strings.Contains(name, "澳门") || strings.Contains(lower, "macau") || strings.Contains(lower, "macao") ||
		strings.Contains(name, "🇲🇴")
}

// IsInformationalOrInvalidNode filters out airport notices, traffic balance notices, and expired tags
// using unambiguous phrases and combined contextual features (never false-positing low-multiplier or custom nodes).
func IsInformationalOrInvalidNode(name string) bool {
	lower := strings.ToLower(name)
	explicitNotices := []string{
		"剩余流量", "套餐到期", "下次重置", "距离下次重置", "到期时间", "过期时间",
		"订阅地址失效", "请重新复制", "如果只显示此节点", "客户端太旧",
		"更新客户端", "防失联", "重置剩余", "请到网站", "使用教程",
		"expire date", "expiredate", "↓↓", "↑↑", "打开下面",
		"最新网址", "最新地址", "永久官网", "永久域名",
	}
	for _, kw := range explicitNotices {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	for _, pat := range pseudoNodeComboPatterns {
		if pat.MatchString(lower) {
			return true
		}
	}
	return false
}

// IsBrokenDelayStatus reports whether a node probe status represents an explicit outage or loop error.
func IsBrokenDelayStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "timeout", "dns_failed", "conn_refused", "resource_limit", "tls_failed", "conn_reset", "error", "loopback_error", "not_found":
		return true
	default:
		return false
	}
}

// ClassifyProxyHealthTier classifies a node into:
//   - Tier 0: healthy & reachable (preserving 1-3ms LAN/cascade nodes in Tier 0)
//   - Tier 1: STANDBY untested nodes (preserved available before first probe)
//   - Tier 2: explicitly broken / failed / loopback-error nodes (demoted to disaster tail)
func ClassifyProxyHealthTier(p *ProxyNode) (tier int, subTier int) {
	if p == nil {
		return 1, 0
	}
	if IsBrokenDelayStatus(p.DelayStatus) {
		return 2, 0
	}
	if p.Delay > 0 {
		switch strings.ToLower(strings.TrimSpace(p.DelayStatus)) {
		case "", "ok":
			return 0, 0
		case "ok_tcp_fallback", "ok_suspect_low":
			// Keep reachable 1-3ms cascade and TCP-fallback nodes in Tier 0, ordered gently after normal ok probes.
			return 0, 1
		default:
			return 0, 0
		}
	}
	return 1, 0
}

// SortNodeNamesByHealthAndQuality orders outbound targets by health tier, quality score, and delay,
// keeping STANDBY nodes eligible and applying all-dead exemption when every concrete node is down.
func SortNodeNamesByHealthAndQuality(names []string, proxies []ProxyNode) {
	if len(names) <= 1 {
		return
	}
	proxyMap := make(map[string]*ProxyNode, len(proxies))
	for i := range proxies {
		if proxies[i].Name != "" {
			proxyMap[proxies[i].Name] = &proxies[i]
		}
	}

	concreteCount := 0
	brokenConcreteCount := 0
	for _, name := range names {
		if strings.EqualFold(name, "DIRECT") || strings.EqualFold(name, "REJECT") || strings.EqualFold(name, "block") {
			continue
		}
		concreteCount++
		if p, ok := proxyMap[name]; ok {
			t, _ := ClassifyProxyHealthTier(p)
			if t == 2 {
				brokenConcreteCount++
			}
		}
	}
	// All-dead exemption: when every concrete candidate is broken, sort by quality score only and preserve all nodes.
	allBrokenExempt := concreteCount > 0 && brokenConcreteCount == concreteCount

	sort.SliceStable(names, func(i, j int) bool {
		ni, nj := names[i], names[j]
		di := strings.EqualFold(ni, "DIRECT") || strings.EqualFold(ni, "REJECT")
		dj := strings.EqualFold(nj, "DIRECT") || strings.EqualFold(nj, "REJECT")
		if di != dj {
			return !di // keep DIRECT/REJECT at the end of sorted proxy lists
		}
		if !allBrokenExempt {
			ti, sti := ClassifyProxyHealthTier(proxyMap[ni])
			tj, stj := ClassifyProxyHealthTier(proxyMap[nj])
			if ti != tj {
				return ti < tj
			}
			if sti != stj {
				return sti < stj
			}
		}
		qi, qj := getNodeQualityScore(ni), getNodeQualityScore(nj)
		if qi != qj {
			return qi < qj
		}
		pi, pj := proxyMap[ni], proxyMap[nj]
		if pi != nil && pj != nil && pi.Delay > 0 && pj.Delay > 0 && pi.Delay != pj.Delay {
			return pi.Delay < pj.Delay
		}
		return false
	})
}

// SortNodesByQuality prioritizes high-speed, dedicated, low-latency nodes
func SortNodesByQuality(nodes []string) {
	sort.SliceStable(nodes, func(i, j int) bool {
		return getNodeQualityScore(nodes[i]) < getNodeQualityScore(nodes[j])
	})
}

func getNodeQualityScore(name string) int {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "mpls") || strings.Contains(lower, "iplc") || strings.Contains(lower, "专线") {
		return 0
	}
	if strings.Contains(lower, "优化") || strings.Contains(lower, "bgp") || strings.Contains(lower, "cn2") || strings.Contains(lower, "gia") || strings.Contains(lower, "9929") {
		return 1
	}
	if strings.Contains(lower, "reality") || strings.Contains(lower, "vless") || strings.Contains(lower, "trojan") {
		return 2
	}
	if strings.Contains(lower, "hy2") || strings.Contains(lower, "hysteria") || strings.Contains(lower, "tuic") {
		return 3
	}
	if strings.Contains(lower, "原生") || strings.Contains(lower, "直连") {
		return 4
	}
	return 5
}

// FilterNodesByKeywords dynamically filters a proxy node list using comma-separated keywords with OR / AND / ALL logic.
func FilterNodesByKeywords(proxies []ProxyNode, keywords []string, logic string, regexStr string) []string {
	return FilterNodesByKeywordsWithExclude(proxies, keywords, nil, logic, regexStr)
}

// FilterNodesByKeywordsWithExclude filters proxy nodes using inclusion keywords/logic/regex plus optional exclusion keywords.
// When exclusion keywords remove all otherwise-matched candidates, an all-excluded exemption falls back to the pre-exclusion matches
// to prevent empty strategy groups and traffic outages.
func FilterNodesByKeywordsWithExclude(proxies []ProxyNode, keywords, excludeKeywords []string, logic string, regexStr string) []string {
	if len(proxies) == 0 {
		return nil
	}
	cleanKws := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw != "" {
			cleanKws = append(cleanKws, strings.ToLower(kw))
		}
	}
	cleanExcludes := make([]string, 0, len(excludeKeywords))
	for _, ex := range excludeKeywords {
		ex = strings.TrimSpace(ex)
		if ex != "" {
			cleanExcludes = append(cleanExcludes, strings.ToLower(ex))
		}
	}
	logic = strings.ToUpper(strings.TrimSpace(logic))
	if logic != "AND" && logic != "ALL" {
		logic = "OR"
	}
	if len(cleanKws) == 0 && strings.TrimSpace(regexStr) == "" && logic != "ALL" {
		return nil
	}
	var compiledRegex *regexp.Regexp
	if strings.TrimSpace(regexStr) != "" {
		compiledRegex, _ = regexp.Compile(strings.TrimSpace(regexStr))
	}

	baseMatched := make([]string, 0)
	seen := make(map[string]bool)

	for _, p := range proxies {
		pType := strings.ToLower(p.Type)
		if pType == "direct" || pType == "block" || pType == "reject" || p.Name == "" {
			continue
		}
		if IsInformationalOrInvalidNode(p.Name) {
			continue
		}
		lowerName := strings.ToLower(p.Name)
		matched := false
		if logic == "ALL" {
			matched = true
		} else if len(cleanKws) > 0 {
			if logic == "AND" {
				matched = true
				for _, kw := range cleanKws {
					if !strings.Contains(lowerName, kw) {
						matched = false
						break
					}
				}
			} else { // "OR"
				for _, kw := range cleanKws {
					if strings.Contains(lowerName, kw) {
						matched = true
						break
					}
				}
			}
		} else {
			matched = true
		}

		if matched && compiledRegex != nil {
			if !compiledRegex.MatchString(p.Name) {
				matched = false
			}
		}

		if matched && !seen[p.Name] {
			seen[p.Name] = true
			baseMatched = append(baseMatched, p.Name)
		}
	}

	if len(cleanExcludes) == 0 || len(baseMatched) == 0 {
		return baseMatched
	}

	filtered := make([]string, 0, len(baseMatched))
	for _, name := range baseMatched {
		lowerName := strings.ToLower(name)
		excluded := false
		for _, ex := range cleanExcludes {
			if strings.Contains(lowerName, ex) {
				excluded = true
				break
			}
		}
		if !excluded {
			filtered = append(filtered, name)
		}
	}
	// All-excluded safety exemption: never return an empty list if baseMatched had valid candidates.
	if len(filtered) == 0 {
		return baseMatched
	}
	return filtered
}
