package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"gopkg.in/yaml.v3"
)

// applyDevicePolicyAndReload unifies /api/v1/devices/policy and /api/v1/host/router/clients/toggle
// onto one atomic write -> IR sync -> MBB hot-reload -> targeted stale connection kill pipeline.
func (s *Server) applyDevicePolicyAndReload(ip, mac, mode, boundNode string) (bool, error) {
	return s.applyDevicePolicyWithSceneAndReload(ip, mac, mode, boundNode, "", false)
}

func normalizeDeviceSceneAndMode(mode, boundNode, sceneTag string, bypassAdblock bool) (normMode, normBound, normScene string, effBypassAdblock bool) {
	normScene = strings.ToLower(strings.TrimSpace(sceneTag))
	normMode = strings.ToLower(strings.TrimSpace(mode))
	normBound = strings.TrimSpace(boundNode)
	effBypassAdblock = bypassAdblock

	switch normScene {
	case "office":
		normMode = "bypass"
		normBound = ""
		effBypassAdblock = true
	case "nas":
		normMode = "bypass"
		normBound = ""
		effBypassAdblock = false
	case "nas_media", "media":
		normScene = "nas_media"
		normMode = "media"
		effBypassAdblock = false
	case "gaming":
		normMode = "proxy"
		effBypassAdblock = false
	case "proxy":
		normMode = "proxy"
		effBypassAdblock = false
	}

	if normMode == "" {
		normMode = "proxy"
	}
	switch normMode {
	case "direct", "bypass":
		normMode = "bypass"
	case "media":
		normMode = "media"
		if normScene == "" {
			normScene = "nas_media"
		}
	case "node":
		normMode = "node"
		if strings.EqualFold(normBound, "DIRECT") {
			normMode = "bypass"
			normBound = ""
		} else if normBound == "" {
			normMode = "proxy"
		}
	default:
		normMode = "proxy"
	}
	if effBypassAdblock && normScene == "" {
		normScene = "office"
	}
	return normMode, normBound, normScene, effBypassAdblock
}

func syncGamingSceneDeviceIP(ir *schema.ConfigIR, ip, normScene string) {
	cleanIP := strings.TrimSpace(ip)
	if ir == nil || cleanIP == "" || cleanIP == "-" {
		return
	}
	if normScene == "gaming" {
		if ir.FamilyScenes == nil {
			ir.FamilyScenes = &schema.FamilyScenesConfig{}
		}
		ir.FamilyScenes.GamingLowLatency = true
		for _, cur := range ir.FamilyScenes.GamingDeviceIPs {
			if strings.TrimSpace(cur) == cleanIP {
				return
			}
		}
		ir.FamilyScenes.GamingDeviceIPs = append(ir.FamilyScenes.GamingDeviceIPs, cleanIP)
		return
	}
	if ir.FamilyScenes != nil && len(ir.FamilyScenes.GamingDeviceIPs) > 0 {
		filtered := ir.FamilyScenes.GamingDeviceIPs[:0]
		for _, cur := range ir.FamilyScenes.GamingDeviceIPs {
			if strings.TrimSpace(cur) != cleanIP {
				filtered = append(filtered, cur)
			}
		}
		ir.FamilyScenes.GamingDeviceIPs = filtered
	}
}

func (s *Server) applyDevicePolicyWithSceneAndReload(ip, mac, mode, boundNode, sceneTag string, bypassAdblock bool) (bool, error) {
	if s.devMgr == nil {
		return false, fmt.Errorf("device manager not initialized")
	}
	normMode, cleanBound, normScene, effBypassAdblock := normalizeDeviceSceneAndMode(mode, boundNode, sceneTag, bypassAdblock)

	if normMode == "node" {
		if err := s.devMgr.SetPolicyWithScene(ip, mac, "node", cleanBound, normScene, effBypassAdblock); err != nil {
			return false, err
		}
	} else {
		if err := s.devMgr.SetDeviceModeWithScene(ip, mac, normMode, normScene, effBypassAdblock); err != nil {
			return false, err
		}
	}

	reloaded := false
	var reloadErr error
	if s.engMgr != nil {
		ir := s.engMgr.GetIR()
		if ir != nil {
			syncGamingSceneDeviceIP(ir, ip, normScene)
			s.syncDevicePoliciesToIR(ir)
			s.engMgr.UpdateIR(ir)
			if _, err := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine()); err != nil {
				reloadErr = err
				log.Printf("⚠️ [DevicePolicy] 双核热重载失败 (ip=%s mode=%s scene=%s): %v", ip, normMode, normScene, err)
			} else {
				reloaded = true
			}
		}
	}

	if s.staleFlowKiller != nil && ip != "" && ip != "-" {
		SafeGo("KillClientConns", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
			defer cancel()
			if _, kErr := s.staleFlowKiller.KillClientConnections(ctx, ip); kErr != nil {
				log.Printf("⚠️ [StaleKiller] 斩断终端 %s 旧连接失败: %v", ip, kErr)
			}
		})
	}

	return reloaded, reloadErr
}

// deviceVerifyReport describes compiled rule & live connection verification for a single LAN device.
type deviceVerifyReport struct {
	OK                  bool     `json:"ok"`
	IP                  string   `json:"ip"`
	Mode                string   `json:"mode"`
	BoundNode           string   `json:"bound_node,omitempty"`
	EffectiveTarget     string   `json:"effective_target,omitempty"`
	TargetFallback      bool     `json:"target_fallback,omitempty"`
	EffectiveLayer      string   `json:"effective_layer"`      // "routeros_hardware" | "gateway_kernel"
	EffectiveLayerLabel string   `json:"effective_layer_label"`
	ActiveEngine        string   `json:"active_engine"`
	CompiledRuleFound   bool     `json:"compiled_rule_found"`
	CompiledRuleCount   int      `json:"compiled_rule_count"`
	MediaAccelRuleCount int      `json:"media_accel_rule_count"`
	DirectFallbackFound bool     `json:"direct_fallback_found"`
	LiveProxiedConns    int      `json:"live_proxied_conns"`
	LiveDirectConns     int      `json:"live_direct_conns"`
	SampleAccelHosts    []string `json:"sample_accel_hosts,omitempty"`
	SampleDirectHosts   []string `json:"sample_direct_hosts,omitempty"`
	Summary             string   `json:"summary"`
	CheckedAt           string   `json:"checked_at"`
}

func (s *Server) handleDeviceVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	targetIP := strings.TrimSpace(r.URL.Query().Get("ip"))
	if targetIP == "" {
		sendJSON(w, map[string]any{"ok": false, "error": "缺少 ip 参数"})
		return
	}

	mode := ""
	boundNode := ""
	sceneTag := ""
	bypassAdblock := false
	if s.devMgr != nil {
		for _, d := range s.devMgr.GetDevices() {
			if d.IP == targetIP {
				mode = d.Mode
				boundNode = d.BoundNode
				sceneTag = d.SceneTag
				bypassAdblock = d.BypassAdblock
				break
			}
		}
		if mode == "" || mode == "rule" || (mode == "node" && boundNode == "") {
			policies := s.devMgr.GetPolicies()
			if p, ok := policies[targetIP]; ok && p.Mode != "" {
				mode = p.Mode
				sceneTag = p.SceneTag
				bypassAdblock = p.BypassAdblock
				if p.BoundNode != "" {
					boundNode = p.BoundNode
				}
			} else {
				for _, p := range policies {
					if p.LastIP == targetIP && p.Mode != "" {
						mode = p.Mode
						sceneTag = p.SceneTag
						bypassAdblock = p.BypassAdblock
						if p.BoundNode != "" {
							boundNode = p.BoundNode
						}
						break
					}
				}
			}
		}
	}
	if mode == "" || mode == "rule" {
		mode = "proxy"
	}
	if mode == "bypass" {
		mode = "direct"
	}

	activeEng := schema.EngineMihomo
	if s.engMgr != nil {
		activeEng = s.engMgr.GetActiveEngine()
	}

	effectiveLayer := "gateway_kernel"
	effectiveLayerLabel := "网关内核分流生效"
	if s.rosMgr != nil && s.rosMgr.IsConfigured() {
		effectiveLayer = "routeros_hardware"
		effectiveLayerLabel = "RouterOS 主路由 + 内核双层联动"
	}

	report := deviceVerifyReport{
		OK:                  true,
		IP:                  targetIP,
		Mode:                mode,
		BoundNode:           boundNode,
		EffectiveLayer:      effectiveLayer,
		EffectiveLayerLabel: effectiveLayerLabel,
		ActiveEngine:        string(activeEng),
		CheckedAt:           time.Now().Format("15:04:05"),
	}

	// 1. Inspect compiled config artifact on disk to verify actual rule emission
	layout := config.ResolveStorageLayout(s.workDir)
	cidr := targetIP + "/32"
	if strings.Contains(targetIP, ":") {
		cidr = targetIP + "/128"
	}
	if activeEng == schema.EngineSingbox {
		for _, fname := range []string{"config.json", "sing-box.json"} {
			if raw, err := os.ReadFile(filepath.Join(layout.EtcDir, fname)); err == nil {
				s.inspectSingboxDeviceRules(raw, cidr, &report)
				break
			}
		}
	} else {
		for _, fname := range []string{"config.yaml", "mihomo.yaml"} {
			if raw, err := os.ReadFile(filepath.Join(layout.EtcDir, fname)); err == nil {
				s.inspectMihomoDeviceRules(string(raw), cidr, &report)
				break
			}
		}
	}

	// 2. Query active core Clash API /connections for real-time traffic confirmation
	s.inspectLiveDeviceConnections(targetIP, &report)

	// 3. Build human-readable verification verdict
	switch mode {
	case "media":
		if report.MediaAccelRuleCount > 0 && report.DirectFallbackFound {
			report.Summary = fmt.Sprintf("影音档位已真实生效：已编译 %d 条刮削/镜像定向加速规则 + 1 条兜底直连（当前活跃：加速 %d 条 / 直连 %d 条）",
				report.MediaAccelRuleCount, report.LiveProxiedConns, report.LiveDirectConns)
		} else {
			report.OK = false
			report.Summary = "未在当前内核配置中检测到完整的影音加速与直连兜底规则，建议重新点击一次「影音」触发下发"
		}
	case "direct":
		if report.DirectFallbackFound || effectiveLayer == "routeros_hardware" {
			if bypassAdblock || strings.EqualFold(sceneTag, "office") {
				report.Summary = fmt.Sprintf("办公直连（已绕过广告拦截）已生效（%s，当前活跃：直连 %d 条 / 加速 %d 条）",
					effectiveLayerLabel, report.LiveDirectConns, report.LiveProxiedConns)
			} else {
				report.Summary = fmt.Sprintf("直连档位已生效（%s，当前活跃：直连 %d 条 / 加速 %d 条）",
					effectiveLayerLabel, report.LiveDirectConns, report.LiveProxiedConns)
			}
		} else {
			report.OK = false
			report.Summary = "未在内核配置中找到该设备的直连规则，请重新切换一次「直连」"
		}
	case "node":
		boundTargetExists := false
		if s.engMgr != nil {
			if ir := s.engMgr.GetIR(); ir != nil && boundNode != "" {
				for _, g := range ir.Groups {
					if g.Name == boundNode && !g.Disabled {
						boundTargetExists = true
						break
					}
				}
				if !boundTargetExists {
					for _, p := range ir.Proxies {
						if p.Name == boundNode {
							boundTargetExists = true
							break
						}
					}
				}
			}
		}
		eff := report.EffectiveTarget
		if eff == "" && report.DirectFallbackFound {
			eff = "DIRECT"
		}
		if boundNode != "" && (!boundTargetExists || (eff != "" && !strings.EqualFold(eff, boundNode))) {
			report.TargetFallback = true
			report.OK = false
			fallbackShow := eff
			if fallbackShow == "" {
				fallbackShow = "默认海外分流"
			}
			report.Summary = fmt.Sprintf("原锁定目标「%s」已失效，规则已自动降级为【%s】，请重新选择可用地区或切回智能分流", boundNode, fallbackShow)
		} else if report.CompiledRuleFound {
			if eff == "" {
				eff = boundNode
			}
			report.Summary = fmt.Sprintf("锁区出口【%s】已真实生效（%s，当前活跃：出口 %d 条 / 直连 %d 条）", eff, effectiveLayerLabel, report.LiveProxiedConns, report.LiveDirectConns)
		} else {
			report.OK = false
			report.Summary = "未在当前内核配置中检测到该设备的指定出口规则，建议重新选择目标策略组"
		}
	default:
		report.Summary = fmt.Sprintf("旁路智能分流运行中（%s，当前活跃：加速 %d 条 / 直连 %d 条）",
			effectiveLayerLabel, report.LiveProxiedConns, report.LiveDirectConns)
	}

	sendJSON(w, report)
}

func (s *Server) inspectMihomoDeviceRules(yamlText, cidr string, rep *deviceVerifyReport) {
	prefix := "SRC-IP-CIDR," + cidr
	var parsed struct {
		Rules []string `yaml:"rules"`
	}
	candidates := parsed.Rules
	if err := yaml.Unmarshal([]byte(yamlText), &parsed); err == nil && len(parsed.Rules) > 0 {
		candidates = parsed.Rules
	} else {
		candidates = strings.Split(yamlText, "\n")
	}

	for _, line := range candidates {
		trim := strings.TrimSpace(line)
		if !strings.Contains(trim, prefix) {
			continue
		}
		rep.CompiledRuleFound = true
		rep.CompiledRuleCount++
		if strings.Contains(trim, "AND,(("+prefix+")") {
			rep.MediaAccelRuleCount++
		} else if strings.Contains(trim, prefix+",DIRECT") {
			rep.DirectFallbackFound = true
			if rep.EffectiveTarget == "" {
				rep.EffectiveTarget = "DIRECT"
			}
		} else if idx := strings.Index(trim, prefix+","); idx >= 0 {
			rest := strings.TrimSpace(trim[idx+len(prefix)+1:])
			rest = strings.TrimRight(rest, `"'`)
			if comma := strings.Index(rest, ","); comma >= 0 {
				rest = strings.TrimSpace(rest[:comma])
			}
			if rest != "" {
				rep.EffectiveTarget = rest
			}
		}
	}
}

func (s *Server) inspectSingboxDeviceRules(jsonBytes []byte, cidr string, rep *deviceVerifyReport) {
	var parsed struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(jsonBytes, &parsed); err != nil {
		return
	}
	for _, rule := range parsed.Route.Rules {
		srcs, ok := rule["source_ip_cidr"].([]any)
		if !ok {
			continue
		}
		matched := false
		for _, item := range srcs {
			if str, ok := item.(string); ok && str == cidr {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		rep.CompiledRuleFound = true
		rep.CompiledRuleCount++
		outbound, _ := rule["outbound"].(string)
		_, hasKw := rule["domain_keyword"]
		_, hasSuf := rule["domain_suffix"]
		if (hasKw || hasSuf) && outbound != "direct" {
			rep.MediaAccelRuleCount++
		} else if outbound == "direct" && !hasKw && !hasSuf {
			rep.DirectFallbackFound = true
			if rep.EffectiveTarget == "" {
				rep.EffectiveTarget = "DIRECT"
			}
		} else if outbound != "" && !hasKw && !hasSuf {
			rep.EffectiveTarget = outbound
		}
	}
}

func (s *Server) inspectLiveDeviceConnections(targetIP string, rep *deviceVerifyReport) {
	clashPort := 9090
	if s.engMgr != nil && s.engMgr.GetIR() != nil && s.engMgr.GetIR().Network.ClashAPIPort > 0 {
		clashPort = s.engMgr.GetIR().Network.ClashAPIPort
	}
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("%s/connections", config.ResolveClashAPIBase(clashPort)))
	if err != nil {
		return
	}
	defer netutil.DrainAndCloseBody(resp)

	var connData struct {
		Connections []struct {
			Metadata struct {
				SourceIP string `json:"sourceIP"`
				Host     string `json:"host"`
				DestIP   string `json:"destinationIP"`
			} `json:"metadata"`
			Chains []string `json:"chains"`
		} `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&connData); err != nil {
		return
	}
	seenAccel := make(map[string]struct{})
	seenDirect := make(map[string]struct{})
	for _, c := range connData.Connections {
		if c.Metadata.SourceIP != targetIP {
			continue
		}
		host := c.Metadata.Host
		if host == "" {
			host = c.Metadata.DestIP
		}
		isDirect := len(c.Chains) > 0 && strings.EqualFold(c.Chains[0], "DIRECT")
		if isDirect {
			rep.LiveDirectConns++
			if host != "" && len(rep.SampleDirectHosts) < 5 {
				if _, dup := seenDirect[host]; !dup {
					seenDirect[host] = struct{}{}
					rep.SampleDirectHosts = append(rep.SampleDirectHosts, host)
				}
			}
		} else {
			rep.LiveProxiedConns++
			if host != "" && len(rep.SampleAccelHosts) < 5 {
				if _, dup := seenAccel[host]; !dup {
					seenAccel[host] = struct{}{}
					rep.SampleAccelHosts = append(rep.SampleAccelHosts, host)
				}
			}
		}
	}
}

// classifyHouseholdDevice classifies a LAN device into "iot", "nas", "game", or "general".
func (s *Server) classifyHouseholdDevice(dev device.Device) string {
	combined := strings.ToLower(strings.TrimSpace(dev.Name + " " + dev.HostName + " " + dev.MAC))
	brand, _, _, _, _ := netenv.LookupOUI(dev.MAC)
	combined += " " + strings.ToLower(brand)

	// NAS / media servers first
	for _, kw := range []string{"nas", "fnos", "飞牛", "synology", "群晖", "qnap", "威联通", "zspace", "极空间", "unraid", "truenas", "emby", "plex", "jellyfin", "pve"} {
		if strings.Contains(combined, kw) {
			return "nas"
		}
	}
	// Gaming consoles
	for _, kw := range []string{"ps5", "ps4", "playstation", "nintendo", "switch", "xbox", "steamdeck"} {
		if strings.Contains(combined, kw) {
			return "game"
		}
	}
	// Smart home / IoT devices (explicit conservative matching; never touches regular PC/phone)
	for _, kw := range []string{
		"esp_", "espressif", "tuya", "mijia", "米家", "lumi", "aqara", "yeelight", "roborock", "dreame",
		"石头", "扫地", "摄像头", "camera", "ipc", "doorbell", "门锁", "空调", "冰箱", "洗衣机", "净化器",
		"插座", "开关", "灯泡", "音箱", "xiaoai", "小爱", "天猫精灵", "homepod", "tv", "电视", "投影", "回音壁", "soundbar",
	} {
		if strings.Contains(combined, kw) {
			return "iot"
		}
	}
	if s.iotGuardMgr != nil {
		cls, _ := s.iotGuardMgr.ClassifyDevice(dev.Name+" "+dev.HostName, dev.MAC)
		if cls == device.CategoryCamera || cls == device.CategorySpeaker || cls == device.CategoryGateway || cls == device.CategoryAppliance {
			return "iot"
		}
	}
	return "general"
}

func (s *Server) handleFamilyScenes(w http.ResponseWriter, r *http.Request) {
	if s.engMgr == nil || s.engMgr.GetIR() == nil {
		sendJSON(w, map[string]any{"ok": false, "error": "引擎配置尚未初始化"})
		return
	}

	if r.Method == http.MethodGet {
		ir := s.engMgr.GetIR()
		cfg := schema.FamilyScenesConfig{}
		if ir.FamilyScenes != nil {
			cfg = *ir.FamilyScenes
		}

		devices := []device.Device{}
		if s.devMgr != nil {
			devices = s.devMgr.GetDevices()
		}
		iotCount, nasCount, gameCount, activeCount := 0, 0, 0, 0
		var nasCandidates, gameCandidates, iotCandidates []map[string]any
		for _, d := range devices {
			if d.Online {
				activeCount++
			}
			cat := s.classifyHouseholdDevice(d)
			item := map[string]any{"ip": d.IP, "mac": d.MAC, "name": d.Name, "mode": d.Mode, "online": d.Online}
			switch cat {
			case "iot":
				iotCount++
				iotCandidates = append(iotCandidates, item)
			case "nas":
				nasCount++
				nasCandidates = append(nasCandidates, item)
			case "game":
				gameCount++
				gameCandidates = append(gameCandidates, item)
			}
		}

		topo := netenv.DetectHostTopology("", "")
		localIP := compiler.ResolveCubexLocalIPv4(topo.LocalIP)
		dnsPort := ir.Network.DNSPort
		if dnsPort <= 0 {
			dnsPort = 53
		}
		mixedPort := ir.Network.MixedPort
		if mixedPort <= 0 {
			mixedPort = 7890
		}

		cubexLocal := map[string]any{"access_url": "http://cubex.local:2026", "running": false, "bound_ip": localIP}
		if s.mdnsResponder != nil {
			st := s.mdnsResponder.Status()
			cubexLocal = map[string]any{
				"access_url":    st.AccessURL,
				"running":       st.Running,
				"bound_ip":      st.BoundIP,
				"fallback_note": st.FallbackNote,
			}
		}

		wlCIDRs := compiler.CollectWhitelistDeviceCIDRs(ir)
		callerIP := resolveClientIPFromReq(r)
		callerWhitelisted := false
		if callerIP != "" {
			for _, c := range wlCIDRs {
				if strings.HasPrefix(c, callerIP+"/") {
					callerWhitelisted = true
					break
				}
			}
		}
		callerMAC := ""
		if callerIP != "" {
			for _, d := range devices {
				if d.IP == callerIP && d.MAC != "" && d.MAC != "-" {
					callerMAC = d.MAC
					break
				}
			}
		}
		forwarderOpenWrt := false
		if s.hostMgr != nil && strings.EqualFold(strings.TrimSpace(s.hostMgr.GetConfig().PlatformType), "openwrt") {
			forwarderOpenWrt = true
		}
		exemptCount := len(compiler.CollectDNSForwarderExemptCIDRs(ir, topo.GatewayIP))

		sendJSON(w, map[string]any{
			"ok":     true,
			"scenes": cfg,
			"whitelist_summary": map[string]any{
				"active":                 cfg.NewDevicesDefaultDirect,
				"allowed_count":          len(wlCIDRs),
				"caller_ip":              callerIP,
				"caller_mac":             callerMAC,
				"caller_whitelisted":     callerWhitelisted,
				"openwrt_forwarder_mode": forwarderOpenWrt,
				"dns_exempt_count":       exemptCount,
			},
			"summary": map[string]any{
				"iot_count":        iotCount,
				"nas_count":        nasCount,
				"game_count":       gameCount,
				"online_devices":   activeCount,
				"iot_candidates":   iotCandidates,
				"nas_candidates":   nasCandidates,
				"game_candidates":  gameCandidates,
			},
			"single_device_guide": map[string]any{
				"gateway_ip":      localIP,
				"dns_ip":          localIP,
				"dns_port":        dnsPort,
				"mixed_port":      mixedPort,
				"cubex_local_url": "http://cubex.local:2026",
				"upstream_gw":     topo.GatewayIP,
			},
			"cubex_local": cubexLocal,
		})
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req schema.FamilyScenesConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ir := s.engMgr.GetIR()
	ir.FamilyScenes = &req

	var affectedIoT, affectedNAS int
	if s.devMgr != nil {
		devices := s.devMgr.GetDevices()
		for _, d := range devices {
			targetIP := d.IP
			if targetIP == "-" {
				targetIP = ""
			}
			if targetIP == "" && (d.MAC == "" || d.MAC == "-") {
				continue
			}
			cat := s.classifyHouseholdDevice(d)
			// Scheme A (Conservative): only switch identified smart-home/IoT devices to direct; leave PC/phones intact.
			if req.IoTDirectUmbrella && cat == "iot" && d.Mode != "bypass" && d.Mode != "direct" {
				if err := s.devMgr.SetDeviceMode(targetIP, d.MAC, "direct"); err == nil {
					affectedIoT++
				}
			}
			if req.NASMediaPTGuard && cat == "nas" && d.Mode != "media" {
				if err := s.devMgr.SetDeviceMode(targetIP, d.MAC, "media"); err == nil {
					affectedNAS++
				}
			}
		}
		s.syncDevicePoliciesToIR(ir)
	}

	s.engMgr.UpdateIR(ir)
	reloaded := false
	var reloadWarn string
	if _, err := s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine()); err != nil {
		reloadWarn = err.Error()
		log.Printf("⚠️ [FamilyScenes] 双核热重载警告: %v", err)
	} else {
		reloaded = true
	}

	s.logBuffer.Add("INFO", "SCENES", fmt.Sprintf(
		"家庭场景已更新: 智能家居直连保护=%v(新切换%d台) · 新设备默认直连=%v · NAS影音PT保护=%v(新切换%d台) · 游戏低延迟=%v",
		req.IoTDirectUmbrella, affectedIoT, req.NewDevicesDefaultDirect, req.NASMediaPTGuard, affectedNAS, req.GamingLowLatency,
	))

	sendJSON(w, map[string]any{
		"ok":           true,
		"scenes":       req,
		"affected_iot": affectedIoT,
		"affected_nas": affectedNAS,
		"reloaded":     reloaded,
		"warning":      reloadWarn,
		"message":      "家庭场景配置已应用并同步至双核引擎",
	})
}
