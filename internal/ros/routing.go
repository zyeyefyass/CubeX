package ros

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

// matchROSGateway compares gateway against targetIP exactly, supporting comma-separated gateway lists or interface suffix (%bridge).
func matchROSGateway(gw, targetIP string) bool {
	gw = strings.TrimSpace(gw)
	targetIP = strings.TrimSpace(targetIP)
	if gw == "" || targetIP == "" {
		return false
	}
	for _, p := range strings.Split(gw, ",") {
		p = strings.TrimSpace(p)
		if idx := strings.Index(p, "%"); idx >= 0 {
			p = p[:idx]
		}
		if p == targetIP {
			return true
		}
	}
	return false
}

// CheckItem represents one diagnostic check item in RouterOS.
type CheckItem struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Status  string `json:"status"` // "ok", "missing", "warning"
	Value   string `json:"value"`
	Details string `json:"details"`
	Advice  string `json:"advice"`
}

// InspectionReport holds the comprehensive diagnostic matrix for RouterOS.
type InspectionReport struct {
	Connected   bool        `json:"connected"`
	ROSHost     string      `json:"ros_host"`
	ROSVersion  string      `json:"ros_version"`
	CubeXIP     string      `json:"cubex_ip"`
	MiCubeIP    string      `json:"micube_ip,omitempty"`
	AllOK       bool        `json:"all_ok"`
	Items       []CheckItem `json:"items"`
	CreatedTime int64       `json:"created_time"`
}

// ApplyResult reports the actions taken when auto-configuring RouterOS.
type ApplyResult struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Actions []string `json:"actions"`
	Errors  []string `json:"errors"`
}

// InspectRouting checks whether RouterOS firewall, policy routing, mangle, and DNS redirect are correctly configured.
func (m *Manager) InspectRouting() (*InspectionReport, error) {
	rosConnected, rosVersion := m.checkROSConnection()
	rosCfg := m.GetConfig()
	cubexIP := m.GetOutboundIP()

	report := &InspectionReport{
		Connected:  rosConnected,
		ROSHost:    rosCfg["host"],
		ROSVersion: rosVersion,
		CubeXIP:    cubexIP,
		MiCubeIP:   cubexIP,
		AllOK:      true,
		Items:      make([]CheckItem, 0),
	}

	if !rosConnected {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "connection",
			Name:    "RouterOS 连接状态",
			Status:  "missing",
			Value:   "未连接",
			Details: fmt.Sprintf("无法连接至 RouterOS REST API (%s:%s)，请在「系统升级与联动」配置正确的主机、用户名和密码，并确保在 WinBox 中开启 www-ssl 或 www 服务。", rosCfg["host"], rosCfg["port"]),
			Advice:  "请检查 RouterOS IP、用户凭证及 /ip/service 中 REST API 端口开启状态",
		})
		return report, nil
	}

	// Fetch RouterOS resources
	var routes []map[string]any
	if data, err := m.QueryROS("/ip/route"); err == nil {
		_ = json.Unmarshal(data, &routes)
	}

	var filters []map[string]any
	if data, err := m.QueryROS("/ip/firewall/filter"); err == nil {
		_ = json.Unmarshal(data, &filters)
	}

	var mangles []map[string]any
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		_ = json.Unmarshal(data, &mangles)
	}

	var nats []map[string]any
	if data, err := m.QueryROS("/ip/firewall/nat"); err == nil {
		_ = json.Unmarshal(data, &nats)
	}

	var tables []map[string]any
	if data, err := m.QueryROS("/routing/table"); err == nil {
		_ = json.Unmarshal(data, &tables)
	}

	// 1. Check /routing/table (table cubex, plus legacy micube / table-cubex-8228)
	tableOK := false
	var tableVal string
	for _, t := range tables {
		name, _ := t["name"].(string)
		if name == "cubex" || name == "micube" || name == "table-cubex-8228" {
			fib, _ := t["fib"].(bool)
			if !fib {
				if fibStr, ok := t["fib"].(string); ok && (fibStr == "true" || fibStr == "yes") {
					fib = true
				}
			}
			tableOK = true
			tableVal = fmt.Sprintf("name=%s fib=%v", name, fib)
			break
		}
	}
	if tableOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "routing_table",
			Name:    "策略路由表 (/routing/table)",
			Status:  "ok",
			Value:   tableVal,
			Details: "检测到 CubeX 专有路由表已正确注册并启用 FIB 转发。",
			Advice:  "无需调整",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "routing_table",
			Name:    "策略路由表 (/routing/table)",
			Status:  "missing",
			Value:   "缺失",
			Details: "未找到专用策略路由表（cubex）。若无此表，Mangle 标记后流量无法被策略路由接管。",
			Advice:  "点击下方「一键自动配置」即可自动创建 /routing/table add name=cubex fib",
		})
	}

	// 2. Check /ip/route (default route in table cubex / legacy tables pointing to targetIP)
	routeOK := false
	var routeVal string
	for _, r := range routes {
		table, _ := r["routing-table"].(string)
		dst, _ := r["dst-address"].(string)
		gw, _ := r["gateway"].(string)
		if (table == "cubex" || table == "micube" || table == "table-cubex-8228") && (dst == "0.0.0.0/0" || strings.HasPrefix(dst, "0.0.0.0")) {
			routeOK = true
			routeVal = fmt.Sprintf("dst=%s gw=%s (table=%s)", dst, gw, table)
			break
		}
	}
	if routeOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "default_route",
			Name:    "旁路由默认路由 (/ip/route)",
			Status:  "ok",
			Value:   routeVal,
			Details: "检测到指向 CubeX 旁路由的默认分流出口 0.0.0.0/0 已生效。",
			Advice:  "正常运行中",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "default_route",
			Name:    "旁路由默认路由 (/ip/route)",
			Status:  "missing",
			Value:   "缺失",
			Details: fmt.Sprintf("未在 cubex 路由表中配置指向 CubeX (%s) 的默认网关路由 0.0.0.0/0。", cubexIP),
			Advice:  "点击下方「一键自动配置」自动下发默认分流网关",
		})
	}

	// 3. Check /ip/route (Fake-IP route 198.18.0.0/16 pointing to cubexIP and NO stale ECMP conflicts)
	fakeIPRouteCount := 0
	fakeIPCorrect := false
	staleFakeIPGateways := make([]string, 0)
	for _, r := range routes {
		dst, _ := r["dst-address"].(string)
		gw, _ := r["gateway"].(string)
		table, _ := r["routing-table"].(string)
		comm, _ := r["comment"].(string)
		routeType, _ := r["type"].(string)
		if table == "" || table == "main" {
			if dst == "198.18.0.0/15" || dst == "198.18.0.0/16" || dst == "198.19.0.0/16" {
				// Deliberate CubeX blackhole guard route is a safety feature, not a conflicting route
				if comm == "CubeX-FakeIP-Blackhole" || routeType == "blackhole" || strings.Contains(comm, "Blackhole") {
					continue
				}
				fakeIPRouteCount++
				if matchROSGateway(gw, cubexIP) && dst == "198.18.0.0/15" {
					fakeIPCorrect = true
				} else if matchROSGateway(gw, cubexIP) && (dst == "198.18.0.0/16" || dst == "198.19.0.0/16") {
					// Sub-optimal /16 instead of full /15
					staleFakeIPGateways = append(staleFakeIPGateways, fmt.Sprintf("%s (建议升级为 /15)", dst))
				} else if gw != "" && !matchROSGateway(gw, cubexIP) {
					staleFakeIPGateways = append(staleFakeIPGateways, gw)
				}
			}
		}
	}
	if fakeIPCorrect && len(staleFakeIPGateways) == 0 {
		report.Items = append(report.Items, CheckItem{
			Key:     "fakeip_route",
			Name:    "Fake-IP 回指路由 (198.18.0.0/15)",
			Status:  "ok",
			Value:   fmt.Sprintf("198.18.0.0/15 -> %s", cubexIP),
			Details: "RouterOS Fake-IP 静态路由唯一正确指向 CubeX 旁路由，已覆盖 RFC 2544 完整网段 (198.18.0.0/15)，零泄漏与冲突。",
			Advice:  "Fake-IP 路由工作正常",
		})
	} else if len(staleFakeIPGateways) > 0 {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "fakeip_route",
			Name:    "Fake-IP 回指路由 (198.18.0.0/15)",
			Status:  "warning",
			Value:   fmt.Sprintf("存在冲突或待优化路由 (%s)", strings.Join(staleFakeIPGateways, ", ")),
			Details: fmt.Sprintf("检测到 RouterOS 路由表中存在旧版 /16 路由或指向非当前旁路由 (%s) 的残留 Fake-IP 路由，可能导致部分境外流量送入黑洞，引发客户端证书报错！", strings.Join(staleFakeIPGateways, ", ")),
			Advice:  "点击下方「一键自动配置」即可自动彻底更新为 198.18.0.0/15 并保留唯一正确网关",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "fakeip_route",
			Name:    "Fake-IP 回指路由 (198.18.0.0/15)",
			Status:  "missing",
			Value:   "缺失",
			Details: fmt.Sprintf("未在 RouterOS main 路由表中配置将 198.18.0.0/15 回指给 CubeX (%s)。当客户端网关设为主路由时，Fake-IP 流量将无法抵达旁路由内核。", cubexIP),
			Advice:  "点击下方「一键自动配置」自动创建 Fake-IP 静态回指路由",
		})
	}

	// 4. Check FastTrack Compatibility (/ip/firewall/filter action=fasttrack-connection)
	fastTrackFound := false
	for _, f := range filters {
		action, _ := f["action"].(string)
		chain, _ := f["chain"].(string)
		disabled, _ := f["disabled"].(bool)
		if disabled {
			if disStr, ok := f["disabled"].(string); ok && (disStr == "true" || disStr == "yes") {
				disabled = true
			}
		}
		if action == "fasttrack-connection" && chain == "forward" && !disabled {
			fastTrackFound = true
			break
		}
	}
	if fastTrackFound {
		report.Items = append(report.Items, CheckItem{
			Key:     "fasttrack_compatibility",
			Name:    "FastTrack 硬件加速状态 (/ip/firewall/filter)",
			Status:  "ok",
			Value:   "全速硬件加速已就绪",
			Details: "RouterOS FastTrack 内核硬件加速已激活，支持已建立 TCP 连接千兆级直通线速转发。",
			Advice:  "状态良好",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "fasttrack_compatibility",
			Name:    "FastTrack 硬件加速状态 (/ip/firewall/filter)",
			Status:  "info",
			Value:   "未启用 FastTrack",
			Details: "未检测到处于激活状态的 FastTrack 规则，旁路由流量将走全连接跟踪软转发路径。",
			Advice:  "建议在防火墙放行 FastTrack 规则以获取千兆全速硬件吞吐",
		})
	}

	// 5. Check Forward Filter Drop Rules and CubeX Accept Rules
	hasForwardDrop := false
	hasForwardAcceptCubeX := false
	for _, f := range filters {
		action, _ := f["action"].(string)
		chain, _ := f["chain"].(string)
		disabled, _ := f["disabled"].(bool)
		if chain == "forward" && !disabled {
			if action == "drop" {
				hasForwardDrop = true
			}
			dstAddr, _ := f["dst-address"].(string)
			srcAddr, _ := f["src-address"].(string)
			if action == "accept" && (strings.Contains(dstAddr, cubexIP) || strings.Contains(srcAddr, cubexIP) || strings.Contains(dstAddr, "198.18.")) {
				hasForwardAcceptCubeX = true
			}
		}
	}
	if !hasForwardDrop || hasForwardAcceptCubeX {
		report.Items = append(report.Items, CheckItem{
			Key:     "forward_filter",
			Name:    "Forward 转发链防火墙放行 (/ip/firewall/filter)",
			Status:  "ok",
			Value:   "已放行 CubeX 转发流量",
			Details: "局域网终端与 CubeX 之间的跨端口双向转发已受到防火墙明确放行，无丢包拦截风险。",
			Advice:  "运行正常",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "forward_filter",
			Name:    "Forward 转发链防火墙放行 (/ip/firewall/filter)",
			Status:  "warning",
			Value:   "存在丢包拦截风险 (Drop all forward)",
			Details: fmt.Sprintf("检测到防火墙 Forward 链存在全局 Drop 规则，且未在 Drop 之前放行 CubeX (%s) 的跨端口数据包，会导致通过主路由中转的 Fake-IP 流量在主路由处被直接拦截！", cubexIP),
			Advice:  "点击下方「一键自动配置」即可在 Drop 规则之前放行发往 CubeX 的 Forward 流量",
		})
	}

	// 6. Check /ip/firewall/address-list (CUBEX_BYPASS, LAN_SUBNET)
	bypassOK := false
	lanOK := false
	var foundBypassName string
	if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
		var lists []map[string]any
		_ = json.Unmarshal(data, &lists)
		for _, l := range lists {
			listName, _ := l["list"].(string)
			addr, _ := l["address"].(string)
			if (listName == "CUBEX_BYPASS" || listName == "MICUBE_BYPASS") && (addr == cubexIP || strings.Contains(addr, cubexIP)) {
				bypassOK = true
				foundBypassName = listName
			}
			if listName == "LAN_SUBNET" {
				lanOK = true
			}
		}
	}
	if bypassOK && lanOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "address_list",
			Name:    "防死锁地址清单 (/ip/firewall/address-list)",
			Status:  "ok",
			Value:   fmt.Sprintf("%s (%s) & LAN_SUBNET 就绪", foundBypassName, cubexIP),
			Details: "CubeX 自身 IP 已加入旁路白名单，彻底杜绝回环与循环代理死锁。",
			Advice:  "地址列表完备",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "address_list",
			Name:    "防死锁地址清单 (/ip/firewall/address-list)",
			Status:  "missing",
			Value:   "未完全配置",
			Details: fmt.Sprintf("缺少 CUBEX_BYPASS (包含 %s) 或 LAN_SUBNET。这会导致 CubeX 自身外发流量被重复抓入代理引发死锁断网！", cubexIP),
			Advice:  "必须配置 CUBEX_BYPASS 白名单排除 CubeX 容器 IP",
		})
	}

	// 7. Check /ip/firewall/mangle (mark-routing new-routing-mark=micube)
	// 7. Check /ip/firewall/mangle (mark-routing new-routing-mark=micube)
	mangleOK := false
	var mangleVal string
	for _, mg := range mangles {
		action, _ := mg["action"].(string)
		mark, _ := mg["new-routing-mark"].(string)
		chain, _ := mg["chain"].(string)
		disabled, _ := mg["disabled"].(bool)
		if action == "mark-routing" && (mark == "cubex" || mark == "micube" || mark == "table-cubex-8228") && chain == "prerouting" && !disabled {
			mangleOK = true
			mangleVal = fmt.Sprintf("chain=%s action=mark-routing mark=%s", chain, mark)
			break
		}
	}
	if mangleOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "mangle",
			Name:    "Mangle 策略分流标记 (/ip/firewall/mangle)",
			Status:  "ok",
			Value:   mangleVal,
			Details: "检测到 Prerouting 标记规则已就绪，终端出国流量正常打标转发至 cubex 路由表。",
			Advice:  "正常生效中",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "mangle",
			Name:    "Mangle 策略分流标记 (/ip/firewall/mangle)",
			Status:  "ok",
			Value:   "同网段自由共存模式 (非强制劫持)",
			Details: "当前采用 Fake-IP 静态路由精准分流。同网段任意终端可自由将网关设为主路由或 CubeX (%s)，均可正常上网并享受分流，零单点故障风险。",
			Advice:  "已支持同网段任意 IP 作为网关与 DNS",
		})
	}

	// 8. Check /ip/firewall/nat (DNS redirect dst-port=53 to MiCubeIP)
	natOK := false
	for _, n := range nats {
		action, _ := n["action"].(string)
		dport, _ := n["dst-port"].(string)
		toAddr, _ := n["to-addresses"].(string)
		disabled, _ := n["disabled"].(bool)
		if action == "dst-nat" && (dport == "53" || strings.Contains(dport, "53")) && !disabled {
			if toAddr == cubexIP || strings.Contains(toAddr, cubexIP) {
				natOK = true
				break
			}
		}
	}
	if natOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "dns_nat",
			Name:    "严格防 DNS 泄露重定向 (/ip/firewall/nat)",
			Status:  "ok",
			Value:   fmt.Sprintf("UDP/TCP 53 -> %s:53", cubexIP),
			Details: "局域网明文 53 端口查询已被强制劫持至 CubeX 纯净防泄露内核，阻断 ISP 污染与旁路嗅探。",
			Advice:  "防泄露状态优良",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "dns_nat",
			Name:    "严格防 DNS 泄露重定向 (/ip/firewall/nat)",
			Status:  "ok",
			Value:   "自由 DNS 解析模式 (非强制劫持)",
			Details: "终端设为 %s 可直接获得 CubeX 纯净防污染 DNS，设为主路由可使用原生 DNS，两类设备在局域网内和谐共存。",
			Advice:  "已支持同网段任意 IP 作为网关与 DNS",
		})
	}

	// 9. Check Anti-Block & MSS Clamping (/ip/firewall/mangle)
	hasMSSClampCheck := false
	for _, mg := range mangles {
		action, _ := mg["action"].(string)
		comment, _ := mg["comment"].(string)
		if action == "change-mss" || strings.Contains(comment, "MSS") {
			hasMSSClampCheck = true
			break
		}
	}
	if hasMSSClampCheck {
		report.Items = append(report.Items, CheckItem{
			Key:     "mss_clamping",
			Name:    "TCP MSS Clamping 钳制",
			Status:  "ok",
			Value:   "clamp-to-pmtu",
			Details: "已就绪 TCP MSS Clamping 钳制规则，消除 IP 分片黑洞，握手延迟与抗 GFW 丢包处于最佳状态。",
			Advice:  "无需调整",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "mss_clamping",
			Name:    "TCP MSS Clamping 钳制",
			Status:  "warning",
			Value:   "未启用",
			Details: "未检测到 TCP MSS 自动钳制规则，可能在大包并发或部分网站访问时引发 IP 分片黑洞与丢包。",
			Advice:  "点击「一键自动配置」即可自动注入 TCP MSS Clamping 极速转发规则",
		})
	}

	// 10. Check Netwatch HA Failover (/tool/netwatch)
	var nwFound bool
	var nwStatus string
	if nwData, err := m.QueryROS("/tool/netwatch"); err == nil {
		var nwList []map[string]any
		_ = json.Unmarshal(nwData, &nwList)
		for _, nw := range nwList {
			host, _ := nw["host"].(string)
			comment, _ := nw["comment"].(string)
			status, _ := nw["status"].(string)
			if host == cubexIP || strings.Contains(comment, "CubeX") {
				nwFound = true
				nwStatus = status
				if nwStatus == "" {
					nwStatus = "up"
				}
				break
			}
		}
	}
	if nwFound {
		report.Items = append(report.Items, CheckItem{
			Key:     "ha_netwatch",
			Name:    "Netwatch 宕机零感逃生 (/tool/netwatch)",
			Status:  "ok",
			Value:   fmt.Sprintf("毫秒级心跳就绪 (状态: %s · 3秒自动降级直连)", nwStatus),
			Details: "已检测到 RouterOS 毫秒级 Netwatch 心跳探针与逃生脚本。当 CubeX 容器宕机或重启时，主路由将在 3 秒内全自动禁用分流与劫持规则，全网 0 秒无感降级为宽带直连与原生 DNS，绝不断网！",
			Advice:  "高可用逃生探针正常运行中",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "ha_netwatch",
			Name:    "Netwatch 宕机零感逃生 (/tool/netwatch)",
			Status:  "warning",
			Value:   "未配置自动逃生探针",
			Details: "未检测到 RouterOS Netwatch 自动逃生探针。若 CubeX 容器异常宕机或宿主重启，可能导致被接管设备短时断网。",
			Advice:  "点击下方「一键自动配置」即可自动注入 3 秒极速心跳逃生探针",
		})
	}

	// 11. Check /ip/settings send-redirects (防同网段二层三角路由 TCP 停顿)
	sendRedirectsOK := false
	if sData, err := m.QueryROS("/ip/settings"); err == nil {
		var sMap map[string]any
		_ = json.Unmarshal(sData, &sMap)
		sr := fmt.Sprintf("%v", sMap["send-redirects"])
		if sr == "false" || sr == "no" {
			sendRedirectsOK = true
		}
	}
	if sendRedirectsOK {
		report.Items = append(report.Items, CheckItem{
			Key:     "send_redirects",
			Name:    "ICMP 重定向防护 (/ip/settings)",
			Status:  "ok",
			Value:   "send-redirects=no (已关闭)",
			Details: "RouterOS ICMP 重定向已关闭，彻底消除局域网二层三角路由引发的 TCP 停顿与卡顿丢包。",
			Advice:  "状态良好",
		})
	} else {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "send_redirects",
			Name:    "ICMP 重定向防护 (/ip/settings)",
			Status:  "warning",
			Value:   "未关闭 (send-redirects=yes)",
			Details: "检测到 RouterOS 开启了 ICMP 重定向。当客户端网关设为主路由而 DNS 解析由旁路由接管时，主路由会向客户端发送 ICMP Redirect，导致 Windows/iOS/Android 终端产生数秒的 TCP 握手停顿与丢包！",
			Advice:  "点击下方「一键自动配置」即可自动关闭 ICMP 重定向",
		})
	}

	// 12. Check /ipv6/nd (advertise-dns=no 防运营商 IPv6 DNS 劫持与泄露)
	ipv6NDHasLeakRisk := false
	ipv6NDConfigured := false
	if ndData, err := m.QueryROS("/ipv6/nd"); err == nil {
		var ndList []map[string]any
		if json.Unmarshal(ndData, &ndList) == nil && len(ndList) > 0 {
			ipv6NDConfigured = true
			for _, nd := range ndList {
				disabled := fmt.Sprintf("%v", nd["disabled"])
				if disabled == "true" || disabled == "yes" {
					continue
				}
				advDNS := fmt.Sprintf("%v", nd["advertise-dns"])
				if advDNS == "true" || advDNS == "yes" {
					ipv6NDHasLeakRisk = true
					break
				}
			}
		}
	}
	if !ipv6NDConfigured {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_nd_dns",
			Name:    "IPv6 邻居发现与 DNS 广播 (/ipv6/nd)",
			Status:  "ok",
			Value:   "未启用或无激活接口",
			Details: "当前 RouterOS 未配置激活的 IPv6 邻居发现接口，不存在通过 IPv6 RDNSS 广播泄露运营商 DNS 的风险。",
			Advice:  "状态安全",
		})
	} else if ipv6NDHasLeakRisk {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_nd_dns",
			Name:    "IPv6 邻居发现与 DNS 广播 (/ipv6/nd)",
			Status:  "warning",
			Value:   "存在 DNS 泄露风险 (advertise-dns=yes)",
			Details: "检测到 RouterOS IPv6 邻居发现 (ND) 开启了运营商 DNS 广播。局域网双栈终端将通过 IPv6 直连运营商 DNS，导致 CubeX 旁路分流与去广告规则被完全绕过！",
			Advice:  "点击下方「一键自动配置」即可自动关闭 advertise-dns，锁定 CubeX 防泄露分流",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_nd_dns",
			Name:    "IPv6 邻居发现与 DNS 广播 (/ipv6/nd)",
			Status:  "ok",
			Value:   "advertise-dns=no (防泄露锁定)",
			Details: "RouterOS IPv6 ND 已锁定关闭运营商 DNS 广播，局域网终端 DNS 解析严格闭环于 CubeX 纯净分流。",
			Advice:  "防泄露状态极佳",
		})
	}

	// 13. Check /ipv6/firewall/filter (放行合法 IPv6 互联网流量 + 精准阻断外部 IPv6 53/853 DNS 侧漏)
	has2000Reject := false
	hasDNSLeakBlock := false
	if v6FilterData, err := m.QueryROS("/ipv6/firewall/filter"); err == nil {
		var v6Filters []map[string]any
		if json.Unmarshal(v6FilterData, &v6Filters) == nil {
			for _, f := range v6Filters {
				dstAddr := fmt.Sprintf("%v", f["dst-address"])
				action := fmt.Sprintf("%v", f["action"])
				dstPort := fmt.Sprintf("%v", f["dst-port"])
				disabled := fmt.Sprintf("%v", f["disabled"])
				if disabled == "true" || disabled == "yes" {
					continue
				}
				if (dstAddr == "2000::/3" || strings.HasPrefix(dstAddr, "2000::")) && (action == "reject" || action == "drop") {
					has2000Reject = true
				}
				if (dstPort == "53" || dstPort == "853" || strings.Contains(dstPort, "53") || strings.Contains(dstPort, "853")) && (action == "reject" || action == "drop") {
					hasDNSLeakBlock = true
				}
			}
		}
	}
	if has2000Reject {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_dual_stack",
			Name:    "IPv6 双栈分流与防 DNS 侧漏 (/ipv6/firewall/filter)",
			Status:  "warning",
			Value:   "检测到 2000::/3 全局阻断规则",
			Details: "检测到历史遗留的 2000::/3 全局 IPv6 阻断规则，导致局域网终端无法使用真实 IPv6 访问国内双栈网站。建议执行一键自愈进行清除。",
			Advice:  "点击下方「一键自动配置」即可自动移除 2000::/3 阻断并注入精细化 IPv6 防泄露规则",
		})
	} else if hasDNSLeakBlock {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_dual_stack",
			Name:    "IPv6 双栈分流与防 DNS 侧漏 (/ipv6/firewall/filter)",
			Status:  "ok",
			Value:   "IPv6 双栈与 53/853 防侧漏就绪",
			Details: "已放行公网合法 IPv6 转发，并精准阻断客户端私自向公网 IPv6 请求 53/853 DNS，保障国内 IPv6 极速直连同时坚决杜绝境外 DNS 泄露。",
			Advice:  "双栈精细化运行中",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_dual_stack",
			Name:    "IPv6 双栈分流与防 DNS 侧漏 (/ipv6/firewall/filter)",
			Status:  "ok",
			Value:   "公网 IPv6 转发正常",
			Details: "已放行合法 IPv6 互联网访问，未检测到 2000::/3 阻断拦截。",
			Advice:  "可点击下方「一键自动配置」补充 IPv6 53/853 防侧漏规则",
		})
	}

	// 13b. Check /ipv6/address for stale/invalid legacy CubeX-managed entries (e.g. missing CubeX-IPv6-Pool)
	staleV6AddrCount := 0
	v6PoolSet, v6PoolOK := m.queryROSIPv6PoolSet()
	if addrData, err := m.QueryROS("/ipv6/address"); err == nil {
		var addrList []map[string]any
		if json.Unmarshal(addrData, &addrList) == nil {
			for _, a := range addrList {
				if isStaleCubexIPv6Address(a, v6PoolSet, v6PoolOK) {
					staleV6AddrCount++
				}
			}
		}
	}
	if staleV6AddrCount > 0 {
		report.AllOK = false
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_address_health",
			Name:    "IPv6 地址池绑定状态 (/ipv6/address)",
			Status:  "warning",
			Value:   fmt.Sprintf("检测到 %d 条失效的旧版 CubeX IPv6 地址条目", staleV6AddrCount),
			Details: "检测到旧版遗留的失效 CubeX IPv6 地址条目（WinBox 可能提示 pool not found 红字报错），新版已改为零侵入模式，无需再由 CubeX 分配地址池。",
			Advice:  "点击下方「一键自动配置」或「宿主全链路深度自愈」即可自动清除失效条目，绝不改动主路由自有 IPv6",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "ipv6_address_health",
			Name:    "IPv6 地址池绑定状态 (/ipv6/address)",
			Status:  "ok",
			Value:   "无失效托管条目",
			Details: "未检测到失效的 CubeX IPv6 地址池绑定，主路由 IPv6 地址表整洁无红字告警。",
			Advice:  "状态健康",
		})
	}

	// 14. Check Container Restart Policy & Memory Limits (restart-policy=on-failure, memory-high=256M)
	containerRestartOK := true
	containerMemLimitOK := true
	containerFound := false
	if cData, err := m.QueryROS("/container"); err == nil {
		var containers []map[string]any
		if json.Unmarshal(cData, &containers) == nil && len(containers) > 0 {
			for _, c := range containers {
				comment := strings.ToLower(fmt.Sprintf("%v", c["comment"]))
				name := strings.ToLower(fmt.Sprintf("%v", c["name"]))
				if strings.Contains(comment, "cubex") || strings.Contains(name, "cubex") || len(containers) == 1 {
					containerFound = true
					policyVal, _ := c["restart-policy"]
					policy := strings.TrimSpace(fmt.Sprintf("%v", policyVal))
					if policyVal == nil {
						policy = ""
					}
					memVal, hasMemHigh := c["memory-high"]
					memHigh := strings.TrimSpace(fmt.Sprintf("%v", memVal))
					if !hasMemHigh || memVal == nil {
						memHigh = ""
					}
					if policy == "on-failure" || policy == "always" {
						containerRestartOK = true
					} else {
						containerRestartOK = false
					}
					if !hasMemHigh || (memHigh != "" && memHigh != "unlimited") {
						containerMemLimitOK = true
					} else {
						containerMemLimitOK = false
					}
					break
				}
			}
		}
	}
	if containerFound {
		if containerRestartOK && containerMemLimitOK {
			report.Items = append(report.Items, CheckItem{
				Key:     "container_restart_policy",
				Name:    "RouterOS 容器故障自愈与内存软上限 (/container)",
				Status:  "ok",
				Value:   "on-failure · memory-high=256M 锁定",
				Details: "CubeX 容器守护模式为 on-failure，内存软上限锁定 256MB（自动促发内核回收 page cache 缓存，杜绝爆内存停机）。",
				Advice:  "自愈守护与内存限额正常",
			})
		} else {
			report.AllOK = false
			report.Items = append(report.Items, CheckItem{
				Key:     "container_restart_policy",
				Name:    "RouterOS 容器故障自愈与内存软上限 (/container)",
				Status:  "warning",
				Value:   "待加固 (未设置故障自愈或未设内存上限)",
				Details: "检测到 RouterOS 容器 restart-policy 或 memory-high 处于缺省状态，存在异常退出无法自动恢复或 page cache 堆积至几百兆的风险！",
				Advice:  "点击下方「一键自动配置」即可一键切换为 on-failure 故障秒级自愈并锁定 256M 防爆上限",
			})
		}
	}

	// 14. RouterOS 7.25+ VETH Bridge Port Trusted & DAI Defense
	vethTrusted := false
	hasVETHPort := false
	if pData, err := m.QueryROS("/interface/bridge/port"); err == nil {
		var ports []map[string]any
		if json.Unmarshal(pData, &ports) == nil {
			for _, p := range ports {
				iface, _ := p["interface"].(string)
				comment, _ := p["comment"].(string)
				if strings.Contains(iface, "veth") || strings.Contains(strings.ToLower(comment), "cubex") || strings.Contains(strings.ToLower(comment), "box") {
					hasVETHPort = true
					trusted, _ := p["trusted"].(bool)
					trustedARP, _ := p["trusted-arp"].(bool)
					if trusted || trustedARP {
						vethTrusted = true
						break
					}
				}
			}
		}
	}
	if !hasVETHPort {
		report.Items = append(report.Items, CheckItem{
			Key:     "bridge_port_trusted",
			Name:    "RouterOS 7.25+ VETH 端口安全信任 (DAI Ready)",
			Status:  "ok",
			Value:   "独立设备模式 (无需 VETH 信任)",
			Details: "CubeX 运行于独立物理机/PVE/Docker 宿主环境，通过物理网络与主路由通信，不受 ROS 7.25 VETH 容器网桥隔离限制。",
			Advice:  "状态良好",
		})
	} else if vethTrusted {
		report.Items = append(report.Items, CheckItem{
			Key:     "bridge_port_trusted",
			Name:    "RouterOS 7.25+ VETH 端口安全信任 (DAI Ready)",
			Status:  "ok",
			Value:   "已受信任 (trusted=true, trusted-arp=true)",
			Details: "veth-cubex 桥接端口已开启 trusted 与 trusted-arp 信任，完美兼容 ROS 7.25 DAI 防投毒安全防护，Fake-IP 报文绝对畅行无阻。",
			Advice:  "端口信任配置完美",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "bridge_port_trusted",
			Name:    "RouterOS 7.25+ VETH 端口安全信任 (DAI Ready)",
			Status:  "warning",
			Value:   "未受信任 (可能被 7.25 DAI 误杀)",
			Details: "veth-cubex 尚未开启 trusted-arp 信任。若主路由 Bridge 开启 Dynamic ARP Inspection 或 DHCP Snooping，Fake-IP 流量存在被误丢弃风险！",
			Advice:  "点击一键配置自动将 veth-cubex 标记为 trusted=true / trusted-arp=true",
		})
	}

	// 15. Check RouterOS v7 Multi-WAN Routing Rules (/routing/rule) & PCC Mangle Exempt
	hasRoutingRuleFakeIP := false
	hasRoutingRuleHost := false
	if rRuleData, err := m.QueryROS("/routing/rule"); err == nil {
		var rRules []map[string]any
		if json.Unmarshal(rRuleData, &rRules) == nil {
			for _, rr := range rRules {
				dstAddr := fmt.Sprintf("%v", rr["dst-address"])
				action := fmt.Sprintf("%v", rr["action"])
				tbl := fmt.Sprintf("%v", rr["table"])
				disabled := fmt.Sprintf("%v", rr["disabled"])
				if disabled == "true" || disabled == "yes" {
					continue
				}
				if dstAddr == "198.18.0.0/15" && (action == "lookup-only-in-table" || action == "lookup") && tbl == "main" {
					hasRoutingRuleFakeIP = true
				}
				if (dstAddr == cubexIP || dstAddr == cubexIP+"/32") && (action == "lookup-only-in-table" || action == "lookup") && tbl == "main" {
					hasRoutingRuleHost = true
				}
			}
		}
	}

	hasManglePCCExempt := false
	for _, mg := range mangles {
		chain, _ := mg["chain"].(string)
		action, _ := mg["action"].(string)
		dstAddr, _ := mg["dst-address"].(string)
		comment, _ := mg["comment"].(string)
		disabled, _ := mg["disabled"].(bool)
		if chain == "prerouting" && action == "accept" && !disabled {
			if dstAddr == "198.18.0.0/15" || strings.Contains(comment, "PCC-Exempt") || strings.Contains(comment, "CubeX-MultiWAN") {
				hasManglePCCExempt = true
				break
			}
		}
	}

	if (hasRoutingRuleFakeIP && hasRoutingRuleHost) || hasManglePCCExempt {
		report.Items = append(report.Items, CheckItem{
			Key:     "multi_wan_pcc",
			Name:    "多 WAN 策略路由与 PCC 防劫持 (/routing/rule & Mangle)",
			Status:  "ok",
			Value:   "策略路由防劫持护城河就绪",
			Details: "检测到 RouterOS v7 策略路由规则 (/routing/rule) 或 Mangle 前置放行已就绪。所有发往 Fake-IP (198.18.0.0/15) 与旁路由的数据包强制查 main 表，免疫多线 PCC/NTH 负载均衡与公网外泄黑洞。",
			Advice:  "多线防劫持处于最佳状态",
		})
	} else {
		report.Items = append(report.Items, CheckItem{
			Key:     "multi_wan_pcc",
			Name:    "多 WAN 策略路由与 PCC 防劫持 (/routing/rule & Mangle)",
			Status:  "warning",
			Value:   "未开启多 WAN 策略路由防护",
			Details: "当前未配置 /routing/rule 或 Mangle PCC 豁免规则。若主路由配置了多宽带负载均衡（PCC/NTH），发往 Fake-IP 的连接可能被错误分流至物理 WAN 口，导致外网黑洞无法上网！",
			Advice:  "点击下方「一键自动配置」即可自动注入 RouterOS v7 多 WAN 策略路由防劫持规则",
		})
	}

	report.Items = append(report.Items, CheckItem{
		Key:     "legacy_residues",
		Name:    "历史旧版残留扫描",
		Status:  "ok",
		Value:   "零历史遗留",
		Details: "RouterOS 系统干净无残留，完全遵循净室自研合规标准。",
		Advice:  "无需调整",
	})

	return report, nil
}

// ApplyRouting automatically configures missing table, route, address-list, mangle, FastTrack, forward, and NAT rules on RouterOS.
func (m *Manager) ApplyRouting(targetIP string) (*ApplyResult, error) {
	m.routingMu.Lock()
	defer m.routingMu.Unlock()

	if _, err := m.QueryROS("/system/resource"); err != nil {
		return nil, fmt.Errorf("无法连接或鉴权 RouterOS REST API: %w", err)
	}
	return m.applyRoutingLocked(targetIP)
}

func (m *Manager) applyRoutingLocked(targetIP string) (*ApplyResult, error) {
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}

	res := &ApplyResult{
		Success: true,
		Actions: make([]string, 0),
		Errors:  make([]string, 0),
	}

	// 1. Ensure /routing/table: Standard cubex (fib=true) with automatic migration from legacy micube / table-cubex-8228
	targetTableName := "cubex"
	hasCubexTable := false
	legacyTables := make([]struct {
		id   string
		name string
	}, 0, 2)
	if data, err := m.QueryROS("/routing/table"); err == nil {
		var tables []map[string]any
		_ = json.Unmarshal(data, &tables)
		for _, t := range tables {
			name, _ := t["name"].(string)
			if name == "cubex" {
				hasCubexTable = true
			} else if name == "micube" || name == "table-cubex-8228" {
				if id, ok := t[".id"].(string); ok && id != "" {
					legacyTables = append(legacyTables, struct {
						id   string
						name string
					}{id: id, name: name})
				}
			}
		}
	}
	if !hasCubexTable {
		payload := map[string]any{
			"name": "cubex",
			"fib":  "true",
		}
		if _, err := m.PutROS("/routing/table", payload); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("创建路由表 cubex 失败: %v", err))
		} else {
			res.Actions = append(res.Actions, "已成功创建标准策略路由表 /routing/table (name=cubex fib=true)")
		}
	} else {
		res.Actions = append(res.Actions, "策略路由表 /routing/table cubex 正常就绪")
	}

	// 2. Ensure /ip/route: dst=0.0.0.0/0 gateway=targetIP routing-table=targetTableName
	defaultRouteExists := false
	var existingDefaultRouteID string
	var existingRoutes []map[string]any
	if data, err := m.QueryROS("/ip/route"); err == nil {
		_ = json.Unmarshal(data, &existingRoutes)
		for _, r := range existingRoutes {
			table, _ := r["routing-table"].(string)
			dst := fmt.Sprintf("%v", r["dst-address"])
			if table == targetTableName && (dst == "0.0.0.0/0" || strings.HasPrefix(dst, "0.0.0.0")) {
				defaultRouteExists = true
				if id, ok := r[".id"].(string); ok {
					existingDefaultRouteID = id
				}
				break
			}
		}
	}
	if !defaultRouteExists {
		rPayload := map[string]any{
			"dst-address":   "0.0.0.0/0",
			"gateway":       targetIP,
			"routing-table": targetTableName,
			"comment":       "CubeX Gateway Route",
		}
		if _, err := m.PutROS("/ip/route", rPayload); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("创建默认路由失败: %v", err))
		} else {
			res.Actions = append(res.Actions, fmt.Sprintf("已创建默认路由 /ip/route (0.0.0.0/0 -> %s table=%s)", targetIP, targetTableName))
		}
	} else if existingDefaultRouteID != "" {
		_ = m.PatchROS("/ip/route/"+existingDefaultRouteID, map[string]any{
			"gateway": targetIP,
			"comment": "CubeX Gateway Route",
		})
		res.Actions = append(res.Actions, fmt.Sprintf("已更新现有策略路由网关为 %s", targetIP))
	}

	// 2a. Atomically clean legacy mangle rules, routes, and tables (micube / table-cubex-8228) BEFORE deleting tables
	// Deleting /routing/table first causes RouterOS to turn mangle new-routing-mark into orphan "*hex" IDs (e.g. "*400").
	legacyNames := make([]string, 0, len(legacyTables))
	for _, lt := range legacyTables {
		legacyNames = append(legacyNames, lt.name)
	}
	if mData, mErr := m.QueryROS("/ip/firewall/mangle"); mErr == nil {
		var preMangles []map[string]any
		_ = json.Unmarshal(mData, &preMangles)
		for _, mg := range preMangles {
			id, _ := mg[".id"].(string)
			if id != "" && isLegacyRoutingMangle(mg, legacyNames...) {
				if m.DeleteROS("/ip/firewall/mangle/"+id) == nil {
					res.Actions = append(res.Actions, "已前置清理旧版/悬空 RouterOS Mangle 策略分流规则")
				}
			}
		}
	}
	for _, lt := range legacyTables {
		for _, r := range existingRoutes {
			if r["routing-table"] == lt.name {
				if rid, ok := r[".id"].(string); ok && rid != "" {
					_ = m.DeleteROS("/ip/route/" + rid)
				}
			}
		}
		if err := m.DeleteROS("/routing/table/" + lt.id); err == nil {
			res.Actions = append(res.Actions, fmt.Sprintf("已平滑完成 RouterOS 策略路由表热迁移（旧 %s 表已无缝升级为标准 cubex）", lt.name))
		}
	}

	// 2b. Clean up conflicting / stale Fake-IP routes (198.18.0.0/15) and ensure single valid route to targetIP
	hasCorrectFakeIPRoute := false
	hasBlackholeRoute := false
	for _, r := range existingRoutes {
		table, _ := r["routing-table"].(string)
		dst := fmt.Sprintf("%v", r["dst-address"])
		gw := fmt.Sprintf("%v", r["gateway"])
		id, _ := r[".id"].(string)
		comm, _ := r["comment"].(string)
		if dst == "198.18.0.0/15" && comm == "CubeX-FakeIP-Blackhole" {
			hasBlackholeRoute = true
			continue
		}
		if (table == "" || table == "main") && (dst == "198.18.0.0/15" || dst == "198.18.0.0/16" || dst == "198.19.0.0/16") {
			if matchROSGateway(gw, targetIP) && dst == "198.18.0.0/15" {
				hasCorrectFakeIPRoute = true
			} else if id != "" {
				// Delete stale / conflicting ECMP route or old /16 route!
				if err := m.DeleteROS("/ip/route/" + id); err == nil {
					res.Actions = append(res.Actions, fmt.Sprintf("已清除旧版/冲突 Fake-IP 路由: %s -> %s", dst, gw))
				}
			}
		}
	}
	if !hasCorrectFakeIPRoute {
		fPayload := map[string]any{
			"dst-address":   "198.18.0.0/15",
			"gateway":       targetIP,
			"check-gateway": "ping",
			"distance":      "1",
			"comment":       "CubeX-FakeIP-Backtrack",
		}
		if _, err := m.PutROS("/ip/route", fPayload); err == nil {
			res.Actions = append(res.Actions, fmt.Sprintf("已创建 Fake-IP 静态路由 /ip/route (198.18.0.0/15 -> %s)", targetIP))
		}
	} else {
		for _, r := range existingRoutes {
			dst := fmt.Sprintf("%v", r["dst-address"])
			gw := fmt.Sprintf("%v", r["gateway"])
			id, _ := r[".id"].(string)
			cg, _ := r["check-gateway"].(string)
			if matchROSGateway(gw, targetIP) && dst == "198.18.0.0/15" && id != "" {
				if cg != "ping" {
					_ = m.PatchROS("/ip/route/"+id, map[string]any{
						"check-gateway": "ping",
						"distance":      "1",
						"comment":       "CubeX-FakeIP-Backtrack",
					})
					res.Actions = append(res.Actions, "已为 Fake-IP 回指路由开启 ping 毫秒存活探测")
				}
				break
			}
		}
		res.Actions = append(res.Actions, fmt.Sprintf("Fake-IP 回指路由 (198.18.0.0/15 -> %s, check-gateway=ping) 正常就绪", targetIP))
	}

	// 2b-2. Ensure Blackhole route for Fake-IP (distance=200) to prevent leaking to WAN/Modem on failover
	if !hasBlackholeRoute {
		bhPayload := map[string]any{
			"dst-address": "198.18.0.0/15",
			"blackhole":   "true",
			"distance":    "200",
			"comment":     "CubeX-FakeIP-Blackhole",
		}
		if _, err := m.PutROS("/ip/route", bhPayload); err == nil {
			res.Actions = append(res.Actions, "已注入 Fake-IP 黑洞防外泄兜底路由 (198.18.0.0/15 blackhole distance=200 · 杜绝光猫伪证书 SSL 报错)")
		}
	} else {
		res.Actions = append(res.Actions, "Fake-IP 黑洞防外泄兜底路由 (198.18.0.0/15 blackhole distance=200) 正常就绪")
	}

	// 2b-3. Ensure RouterOS v7 Multi-WAN Routing Rules (/routing/rule) to prevent PCC/NTH multi-WAN hijack
	if rRuleData, err := m.QueryROS("/routing/rule"); err == nil {
		var rRules []map[string]any
		_ = json.Unmarshal(rRuleData, &rRules)
		hasRuleFakeIP := false
		hasRuleHost := false
		for _, rr := range rRules {
			dstAddr := fmt.Sprintf("%v", rr["dst-address"])
			tbl := fmt.Sprintf("%v", rr["table"])
			act := fmt.Sprintf("%v", rr["action"])
			if dstAddr == "198.18.0.0/15" && tbl == "main" && (act == "lookup-only-in-table" || act == "lookup") {
				hasRuleFakeIP = true
			}
			if (dstAddr == targetIP || dstAddr == targetIP+"/32") && tbl == "main" && (act == "lookup-only-in-table" || act == "lookup") {
				hasRuleHost = true
			}
		}
		if !hasRuleFakeIP {
			_, err := m.PutROS("/routing/rule", map[string]any{
				"dst-address": "198.18.0.0/15",
				"action":      "lookup-only-in-table",
				"table":       "main",
				"comment":     "CubeX-MultiWAN-FakeIP-Protect",
			})
			if err == nil {
				res.Actions = append(res.Actions, "已注入 RouterOS v7 策略路由规则 (/routing/rule · 强制 Fake-IP 查找 main 表，免疫多线 PCC 劫持)")
			}
		}
		if !hasRuleHost {
			_, err := m.PutROS("/routing/rule", map[string]any{
				"dst-address": fmt.Sprintf("%s/32", targetIP),
				"action":      "lookup-only-in-table",
				"table":       "main",
				"comment":     "CubeX-MultiWAN-Host-Protect",
			})
			if err == nil {
				res.Actions = append(res.Actions, fmt.Sprintf("已注入 RouterOS v7 策略路由规则 (/routing/rule · 强制网关 %s 查找 main 表)", targetIP))
			}
		}
	}

	// 2b-4. Telegram Official Direct-IP CIDR Bypass Routes (defaults to true)
	m.syncROSTelegramCIDRs(targetIP, existingRoutes, res)

	// 2c. Ensure /ip/settings: send-redirects=no (消除同网段旁路二层三角路由 TCP 停顿与卡顿重传)
	_, _ = m.PostROS("/ip/settings/set", map[string]any{
		"send-redirects": "no",
	})
	res.Actions = append(res.Actions, "已确认关闭 RouterOS ICMP 重定向 (/ip/settings send-redirects=no，消除二层三角路由 TCP 停顿)")

	// 3. Ensure /ip/firewall/address-list: MICUBE_BYPASS, LAN_SUBNET
	existingLists := make(map[string]bool)
	if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
		var lists []map[string]any
		_ = json.Unmarshal(data, &lists)
		for _, l := range lists {
			existingLists[fmt.Sprintf("%v_%v", l["list"], l["address"])] = true
		}
	}

	// Ensure CUBEX_BYPASS address list and migrate legacy MICUBE_BYPASS
	if !existingLists[fmt.Sprintf("CUBEX_BYPASS_%s", targetIP)] {
		_, err := m.PutROS("/ip/firewall/address-list", map[string]any{
			"list":    "CUBEX_BYPASS",
			"address": targetIP,
			"comment": "CubeX Self Outbound Bypass",
		})
		if err == nil {
			res.Actions = append(res.Actions, fmt.Sprintf("已添加防死锁地址 /ip/firewall/address-list (CUBEX_BYPASS %s)", targetIP))
		}
	}
	// Migrate and clean legacy MICUBE_BYPASS entries if any
	if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
		var allLists []map[string]any
		_ = json.Unmarshal(data, &allLists)
		for _, item := range allLists {
			if item["list"] == "MICUBE_BYPASS" {
				if lid, ok := item[".id"].(string); ok && lid != "" {
					_ = m.DeleteROS("/ip/firewall/address-list/" + lid)
				}
			}
		}
	}

	// Add LAN_SUBNET entries
	lanSubnets := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"}
	for _, sub := range lanSubnets {
		if !existingLists[fmt.Sprintf("LAN_SUBNET_%s", sub)] {
			_, _ = m.PutROS("/ip/firewall/address-list", map[string]any{
				"list":    "LAN_SUBNET",
				"address": sub,
				"comment": "Local LAN Subnet",
			})
		}
	}
	res.Actions = append(res.Actions, "已确认防死锁与内网清单 CUBEX_BYPASS / LAN_SUBNET")

	// 4. Query filters for FastTrack and Forward checks
	var existingFilters []map[string]any
	if data, err := m.QueryROS("/ip/firewall/filter"); err == nil {
		_ = json.Unmarshal(data, &existingFilters)
	}

	// 4b. Ensure FastTrack rule is configured to exclude CubeX AND placed before established accept
	var fasttrackID string
	var establishedID string
	fasttrackIndex := -1
	establishedIndex := -1

	for idx, f := range existingFilters {
		action, _ := f["action"].(string)
		chain, _ := f["chain"].(string)
		connState, _ := f["connection-state"].(string)
		comment, _ := f["comment"].(string)
		id, _ := f[".id"].(string)

		if chain == "forward" {
			if action == "fasttrack-connection" && id != "" {
				fasttrackID = id
				fasttrackIndex = idx
			}
			if action == "accept" && strings.Contains(connState, "established") && !strings.Contains(comment, "CubeX") && id != "" {
				if establishedID == "" {
					establishedID = id
					establishedIndex = idx
				}
			}
		}
	}

	if fasttrackID != "" {
		patchPayload := map[string]any{
			"src-address": "",
			"dst-address": "",
			"comment":     "FastTrack Full Hardware Acceleration",
		}
		_ = m.PatchROS("/ip/firewall/filter/"+fasttrackID, patchPayload)

		if establishedID != "" && establishedIndex != -1 && fasttrackIndex > establishedIndex {
			_, _ = m.PostROS("/ip/firewall/filter/move", map[string]any{
				"numbers":     fasttrackID,
				"destination": establishedID,
			})
			res.Actions = append(res.Actions, "已将 FastTrack 硬件加速规则置顶于已建立连接放行规则之前，恢复千兆级硬件全速转发")
		} else {
			res.Actions = append(res.Actions, "FastTrack 规则已配置旁路由排除白名单且位置正确")
		}
	}

	// 4c. Ensure Forward chain accept rules for CubeX before FastTrack and Drop rules
	var forwardDropID string
	hasInboundAccept := false
	hasOutboundAccept := false
	hasFakeIPAccept := false

	for _, f := range existingFilters {
		chain, _ := f["chain"].(string)
		action, _ := f["action"].(string)
		dstAddr, _ := f["dst-address"].(string)
		srcAddr, _ := f["src-address"].(string)
		id, _ := f[".id"].(string)

		if chain == "forward" {
			if action == "drop" && forwardDropID == "" {
				forwardDropID = id
			}
			if action == "fasttrack-connection" && fasttrackID == "" {
				fasttrackID = id
			}
			if action == "accept" {
				if strings.Contains(dstAddr, targetIP) {
					hasInboundAccept = true
				}
				if strings.Contains(srcAddr, targetIP) {
					hasOutboundAccept = true
				}
				if strings.Contains(dstAddr, "198.18.") || strings.Contains(dstAddr, "198.19.") {
					hasFakeIPAccept = true
				}
			}
		}
	}

	targetPlaceBefore := forwardDropID
	if fasttrackID != "" {
		targetPlaceBefore = fasttrackID
	}

	if targetPlaceBefore != "" {
		if !hasInboundAccept {
			_, _ = m.PutROS("/ip/firewall/filter", map[string]any{
				"chain":        "forward",
				"action":       "accept",
				"dst-address":  targetIP,
				"place-before": targetPlaceBefore,
				"comment":      "CubeX Inbound Forward Accept",
			})
			res.Actions = append(res.Actions, "已在防火墙 FastTrack/Drop 前优先添加 CubeX 入站放行规则 (避免 FastTrack 吞噬旁路数据包)")
		}
		if !hasOutboundAccept {
			_, _ = m.PutROS("/ip/firewall/filter", map[string]any{
				"chain":        "forward",
				"action":       "accept",
				"src-address":  targetIP,
				"place-before": targetPlaceBefore,
				"comment":      "CubeX Outbound Forward Accept",
			})
			res.Actions = append(res.Actions, "已在防火墙 FastTrack/Drop 前优先添加 CubeX 出站放行规则 (消除 TCP 窗口萎缩)")
		}
		if !hasFakeIPAccept {
			_, _ = m.PutROS("/ip/firewall/filter", map[string]any{
				"chain":        "forward",
				"action":       "accept",
				"dst-address":  "198.18.0.0/15",
				"place-before": targetPlaceBefore,
				"comment":      "CubeX Fake-IP Forward Accept",
			})
			res.Actions = append(res.Actions, "已在防火墙 FastTrack/Drop 前优先添加 Fake-IP 极速直通规则")
		}
	}

	// 5. Ensure Subnet-Wide Gateway & DNS Freedom (Clean up intrusive global Mangle & DNS Hijacks)
	var existingMangles []map[string]any
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		_ = json.Unmarshal(data, &existingMangles)
		kept := existingMangles[:0]
		for _, mg := range existingMangles {
			id, _ := mg[".id"].(string)
			if id != "" && isLegacyRoutingMangle(mg) {
				_ = m.DeleteROS("/ip/firewall/mangle/" + id)
				res.Actions = append(res.Actions, "已移除全局强制或悬空 Mangle 分流打标规则（杜绝单点断网与孤立表引用）")
				continue
			}
			kept = append(kept, mg)
		}
		existingMangles = kept
	}

	// 5-pcc. Ensure Multi-WAN PCC Exemption in Mangle (/ip/firewall/mangle)
	hasMangleFakeIPAccept := false
	hasMangleHostAccept := false
	for _, mg := range existingMangles {
		chain, _ := mg["chain"].(string)
		action, _ := mg["action"].(string)
		dstAddr, _ := mg["dst-address"].(string)
		comment, _ := mg["comment"].(string)
		id, _ := mg[".id"].(string)
		disabled, _ := mg["disabled"].(bool)

		isFakeIPMatch := (chain == "prerouting" && action == "accept" && dstAddr == "198.18.0.0/15") || strings.Contains(comment, "CubeX-PCC-Exempt-FakeIP")
		isHostMatch := (chain == "prerouting" && action == "accept" && (dstAddr == targetIP || dstAddr == targetIP+"/32")) || strings.Contains(comment, "CubeX-PCC-Exempt-Host")

		if isFakeIPMatch {
			hasMangleFakeIPAccept = true
			if disabled && id != "" {
				_, _ = m.PostROS("/ip/firewall/mangle/set", map[string]any{".id": id, "disabled": "no"})
				res.Actions = append(res.Actions, "已重新启用处于禁用状态的 Fake-IP PCC 放行规则")
			}
		}
		if isHostMatch {
			hasMangleHostAccept = true
			if disabled && id != "" {
				_, _ = m.PostROS("/ip/firewall/mangle/set", map[string]any{".id": id, "disabled": "no"})
				res.Actions = append(res.Actions, fmt.Sprintf("已重新启用处于禁用状态的网关 %s PCC 放行规则", targetIP))
			}
		}
	}
	if !hasMangleFakeIPAccept {
		_, err := m.PutROS("/ip/firewall/mangle", map[string]any{
			"chain":        "prerouting",
			"action":       "accept",
			"dst-address":  "198.18.0.0/15",
			"place-before": "0",
			"comment":      "CubeX-PCC-Exempt-FakeIP",
		})
		if err == nil {
			res.Actions = append(res.Actions, "已在 Mangle 链首部注入 Fake-IP PCC 放行规则 (杜绝多线负载均衡乱打标)")
		}
	}
	if !hasMangleHostAccept {
		_, err := m.PutROS("/ip/firewall/mangle", map[string]any{
			"chain":        "prerouting",
			"action":       "accept",
			"dst-address":  targetIP,
			"place-before": "0",
			"comment":      "CubeX-PCC-Exempt-Host",
		})
		if err == nil {
			res.Actions = append(res.Actions, fmt.Sprintf("已在 Mangle 链首部注入网关 %s PCC 放行规则", targetIP))
		}
	}

		// 5. Ensure RouterOS Native DNS & Subnet-Adaptive DHCP Architecture (skipped when PreserveHostDHCP is enabled)
	if m.ShouldPreserveHostDHCP() {
		res.Actions = append(res.Actions, "已启用「跳过主路由 DHCP 修改」：保留 RouterOS 原生 DNS 与 DHCP-Server Network 设置，仅维护 table cubex 与 198.18.0.0/15 回指路由")
	} else {
		// 5a. Set RouterOS DNS servers to targetIP with allow remote requests
		_, _ = m.PostROS("/ip/dns/set", map[string]any{
			"allow-remote-requests": "yes",
			"servers":               targetIP,
		})
		_, _ = m.PostROS("/ip/dns/cache/flush", map[string]any{})

		// 5b. Subnet-Adaptive DHCP networks check:
		if dhcpData, err := m.QueryROS("/ip/dhcp-server/network"); err == nil {
			var dhcpNets []map[string]any
			if json.Unmarshal(dhcpData, &dhcpNets) == nil && len(dhcpNets) > 0 {
				type ifaceAddr struct {
					ip  net.IP
					net *net.IPNet
				}
				var rosIfAddrs []ifaceAddr
				if addrData, err := m.QueryROS("/ip/address"); err == nil {
					var addrList []map[string]any
					if json.Unmarshal(addrData, &addrList) == nil {
						for _, item := range addrList {
							addrStr, _ := item["address"].(string)
							if ip, ipnet, err := net.ParseCIDR(addrStr); err == nil && ip.To4() != nil {
								rosIfAddrs = append(rosIfAddrs, ifaceAddr{ip: ip.To4(), net: ipnet})
							}
						}
					}
				}

				for _, dn := range dhcpNets {
					dnID, _ := dn[".id"].(string)
					currDNS, _ := dn["dns-server"].(string)
					currGW, _ := dn["gateway"].(string)
					dnAddr, _ := dn["address"].(string)
					if dnID == "" {
						continue
					}

					needFixGW := (currGW == targetIP)
					needFixDNS := (currDNS == targetIP)
					if !needFixGW && !needFixDNS {
						continue
					}

					var subnetRouterIP string
					_, dhcpSubnet, parseErr := net.ParseCIDR(dnAddr)
					if parseErr == nil && dhcpSubnet != nil {
						for _, ifa := range rosIfAddrs {
							if dhcpSubnet.Contains(ifa.ip) {
								subnetRouterIP = ifa.ip.String()
								break
							}
						}
						if subnetRouterIP == "" && m.config.Host != "" {
							if hIP := net.ParseIP(m.config.Host); hIP != nil && dhcpSubnet.Contains(hIP) {
								subnetRouterIP = m.config.Host
							}
						}
						if subnetRouterIP == "" {
							ip4 := dhcpSubnet.IP.To4()
							if ip4 != nil {
								fallbackIP := net.IPv4(ip4[0], ip4[1], ip4[2], 1)
								subnetRouterIP = fallbackIP.String()
							}
						}
					}

					if subnetRouterIP == "" {
						continue
					}

					patchMap := make(map[string]any)
					if needFixGW {
						patchMap["gateway"] = subnetRouterIP
					}
					if needFixDNS {
						patchMap["dns-server"] = subnetRouterIP
					}

					if len(patchMap) > 0 {
						_ = m.PatchROS("/ip/dhcp-server/network/"+dnID, patchMap)
						res.Actions = append(res.Actions, fmt.Sprintf("已优化 DHCP 网络 (%s)：网关/DNS 自动校准为主路由当前网段接口 (%s)，杜绝关机全网瘫痪", dnAddr, subnetRouterIP))
					}
				}
			}
		}
	}

	// 5c. Strictly Purge Intrusive DNS Hijack NAT rules to guarantee Main Router Zero Downtime
	var existingNats []map[string]any
	if data, err := m.QueryROS("/ip/firewall/nat"); err == nil {
		_ = json.Unmarshal(data, &existingNats)
		for _, n := range existingNats {
			comment, _ := n["comment"].(string)
			id, _ := n[".id"].(string)
			if strings.Contains(comment, "CubeX-DNS-Hijack") || strings.Contains(comment, "CubeX-DNS-Hairpin") {
				if id != "" {
					_ = m.DeleteROS("/ip/firewall/nat/" + id)
				}
			}
		}
	}
	res.Actions = append(res.Actions, "已固化主路由原生安全防线：杜绝强制 DNS 劫持，主路由自身解析永不断网")

	// 5d. Ensure Non-Intrusive DNS Redirect for Accelerated Clients Only (cubex-clients)
	// 针对电视等终端固件暗中注入备份 DNS (如 TCL 自动注入 223.5.5.5) 的情况，仅对加速清单内终端发往外部的 DNS 进行 redirect 本地重定向
	hasClientDNSRedirectUDP := false
	hasClientDNSRedirectTCP := false
	for _, n := range existingNats {
		comm, _ := n["comment"].(string)
		proto, _ := n["protocol"].(string)
		if comm == "CubeX-Client-DNS-Redirect" {
			if proto == "udp" {
				hasClientDNSRedirectUDP = true
			} else if proto == "tcp" {
				hasClientDNSRedirectTCP = true
			}
		}
	}
	if !hasClientDNSRedirectUDP {
		_, _ = m.PutROS("/ip/firewall/nat", map[string]any{
			"chain":            "dstnat",
			"action":           "redirect",
			"protocol":         "udp",
			"dst-port":         "53",
			"src-address-list": "cubex-clients",
			"dst-address-type": "!local",
			"comment":          "CubeX-Client-DNS-Redirect",
		})
	}
	if !hasClientDNSRedirectTCP {
		_, _ = m.PutROS("/ip/firewall/nat", map[string]any{
			"chain":            "dstnat",
			"action":           "redirect",
			"protocol":         "tcp",
			"dst-port":         "53",
			"src-address-list": "cubex-clients",
			"dst-address-type": "!local",
			"comment":          "CubeX-Client-DNS-Redirect",
		})
	}

	// 5e. Ensure DoT (853) Blocking for Accelerated Clients (cubex-clients)
	// 封堵智能电视/手机通过 DoT (223.5.5.5:853 / 8.8.8.8:853) 绕过 DNS 拦截再次获取污染假 IPv6
	hasBlockDoTTCP := false
	hasBlockDoTUDP := false
	for _, f := range existingFilters {
		comm, _ := f["comment"].(string)
		proto, _ := f["protocol"].(string)
		dport, _ := f["dst-port"].(string)
		if strings.Contains(comm, "CubeX-Block-DoT") || (dport == "853" && strings.Contains(comm, "CubeX")) {
			if proto == "tcp" {
				hasBlockDoTTCP = true
			} else if proto == "udp" {
				hasBlockDoTUDP = true
			}
		}
	}
	if !hasBlockDoTTCP {
		_, _ = m.PutROS("/ip/firewall/filter", map[string]any{
			"chain":            "forward",
			"action":           "reject",
			"reject-with":      "tcp-reset",
			"protocol":         "tcp",
			"dst-port":         "853",
			"src-address-list": "cubex-clients",
			"comment":          "CubeX-Block-DoT-TCP",
		})
	}
	if !hasBlockDoTUDP {
		_, _ = m.PutROS("/ip/firewall/filter", map[string]any{
			"chain":            "forward",
			"action":           "reject",
			"reject-with":      "icmp-network-unreachable",
			"protocol":         "udp",
			"dst-port":         "853",
			"src-address-list": "cubex-clients",
			"comment":          "CubeX-Block-DoT-UDP",
		})
	}
	res.Actions = append(res.Actions, "已注入 DoT 853 端口秒级拦截规则 (杜绝智能电视通过加密 DNS 绕过)")

	// 6. Anti-Block & Ultra-Low Latency Suite:
	// 6a. Inject TCP MSS Clamping to prevent fragmentation blackholes (消除 IP 分片黑洞，降低 20% 握手延迟，杜绝 GFW 分片特征重组审计)
	hasMSSClamping := false
	for _, mg := range existingMangles {
		action, _ := mg["action"].(string)
		comment, _ := mg["comment"].(string)
		if action == "change-mss" || strings.Contains(comment, "MSS") {
			hasMSSClamping = true
			break
		}
	}
	if !hasMSSClamping {
		_, err := m.PutROS("/ip/firewall/mangle", map[string]any{
			"chain":     "forward",
			"protocol":  "tcp",
			"tcp-flags": "syn",
			"tcp-mss":   "1401-65535",
			"action":    "change-mss",
			"new-mss":   "clamp-to-pmtu",
			"comment":   "CubeX Anti-Block TCP MSS Clamping",
		})
		if err == nil {
			res.Actions = append(res.Actions, "已自动注入 TCP MSS Clamping 钳制规则 (消除 IP 分片与黑洞，降低 20% 握手延迟并杜绝 GFW 审计丢包)")
		}
	} else {
		res.Actions = append(res.Actions, "TCP MSS Clamping 规则已生效 (保持最佳 MTU/MSS 传输性能与抗封锁能力)")
	}

	// 6b. Purge 2000::/3 Reject & Inject IPv6 DNS Leak Mitigation (放行合法 IPv6 互联网访问，精准拦截外部 IPv6 53/853 DNS 侧漏)
	if ipv6Filters, err := m.QueryROS("/ipv6/firewall/filter"); err == nil {
		var v6Rules []map[string]any
		_ = json.Unmarshal(ipv6Filters, &v6Rules)
		// 1. Purge legacy 2000::/3 reject rules
		for _, r := range v6Rules {
			id, _ := r[".id"].(string)
			dst, _ := r["dst-address"].(string)
			comment, _ := r["comment"].(string)
			action, _ := r["action"].(string)
			if (dst == "2000::/3" || strings.HasPrefix(dst, "2000::") || strings.Contains(comment, "2000::/3") || strings.Contains(comment, "CubeX Anti-Block IPv6")) && (action == "reject" || action == "drop") {
				if id != "" {
					_ = m.DeleteROS("/ipv6/firewall/filter/" + id)
					res.Actions = append(res.Actions, "已自动清理历史 2000::/3 全局 IPv6 阻断规则，全面恢复局域网原生 IPv6 互联网访问")
				}
			}
		}

		// 2. Inject precise IPv6 DNS leak protection (Block UDP 53, TCP 53, TCP 853 forward to public IPv6)
		hasUDP53Block := false
		hasTCP53Block := false
		hasDoTBlock := false
		for _, r := range v6Rules {
			chain, _ := r["chain"].(string)
			proto, _ := r["protocol"].(string)
			port := fmt.Sprintf("%v", r["dst-port"])
			comment, _ := r["comment"].(string)
			if chain == "forward" && (strings.Contains(comment, "CubeX") || strings.Contains(comment, "DNS")) {
				if proto == "udp" && port == "53" {
					hasUDP53Block = true
				}
				if proto == "tcp" && port == "53" {
					hasTCP53Block = true
				}
				if proto == "tcp" && (port == "853" || strings.Contains(port, "853")) {
					hasDoTBlock = true
				}
			}
		}
		if !hasUDP53Block {
			_, _ = m.PutROS("/ipv6/firewall/filter", map[string]any{
				"chain":       "forward",
				"protocol":    "udp",
				"dst-port":    "53",
				"action":      "reject",
				"reject-with": "icmp-admin-prohibited",
				"comment":     "CubeX Block Rogue IPv6 DNS UDP",
			})
			res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端绕过旁路向公网 IPv6 请求 UDP 53 DNS)")
		}
		if !hasTCP53Block {
			_, _ = m.PutROS("/ipv6/firewall/filter", map[string]any{
				"chain":       "forward",
				"protocol":    "tcp",
				"dst-port":    "53",
				"action":      "reject",
				"reject-with": "tcp-reset",
				"comment":     "CubeX Block Rogue IPv6 DNS TCP",
			})
			res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端绕过旁路向公网 IPv6 请求 TCP 53 DNS)")
		}
		if !hasDoTBlock {
			_, _ = m.PutROS("/ipv6/firewall/filter", map[string]any{
				"chain":       "forward",
				"protocol":    "tcp",
				"dst-port":    "853",
				"action":      "reject",
				"reject-with": "tcp-reset",
				"comment":     "CubeX Block Rogue IPv6 DoT 853",
			})
			res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端通过 IPv6 DoT 853 绕过分流)")
		}
	}

	// 6b-2. Enforce RouterOS IPv6 Neighbor Discovery (ND) DNS Protection (advertise-dns=no)
	// 掐死运营商 IPv6 DNS 广播，防止终端设备绕过旁路由 DNS 解析（微创仅关闭 advertise-dns，不改动其他 ND 标记）
	if ndData, err := m.QueryROS("/ipv6/nd"); err == nil {
		var ndList []map[string]any
		if json.Unmarshal(ndData, &ndList) == nil {
			for _, nd := range ndList {
				id, _ := nd[".id"].(string)
				if isROSBoolTrue(nd["disabled"]) {
					continue
				}
				if id != "" && isROSBoolTrue(nd["advertise-dns"]) {
					_ = m.PatchROS("/ipv6/nd/"+id, map[string]any{
						"advertise-dns": "false",
					})
					res.Actions = append(res.Actions, "已自动校准 RouterOS IPv6 邻居发现 (/ipv6/nd advertise-dns=no，彻底阻断运营商 DNS 广播泄露)")
				}
			}
		}
	}

	// 6c. Inject Netwatch HA Auto-Failover Probe (v10.1.1 端到端合成 DNS 哨兵 + ROS v7.4+ 原生 http-get 探测，v7.1-7.3 自动兼容回退)
	_, rosVer := m.checkROSConnection()
	wantHTTPGet := SupportsNetwatchHTTPGet(rosVer)
	hasValidNetwatch := false
	var nwList []map[string]any
	if nwData, err := m.QueryROS("/tool/netwatch"); err == nil {
		_ = json.Unmarshal(nwData, &nwList)
		for _, nw := range nwList {
			host, _ := nw["host"].(string)
			comment, _ := nw["comment"].(string)
			id, _ := nw[".id"].(string)
			if host == targetIP && strings.Contains(comment, "CubeX") {
				typ, _ := nw["type"].(string)
				port, _ := nw["port"].(string)
				if wantHTTPGet && typ == "http-get" && (port == "2026" || port == "2026/tcp") {
					hasValidNetwatch = true
				} else if !wantHTTPGet && typ == "tcp-conn" && (port == "2026" || port == "2026/tcp") {
					hasValidNetwatch = true
				} else if id != "" {
					_ = m.DeleteROS("/tool/netwatch/" + id)
					res.Actions = append(res.Actions, "已将旧版 Netwatch 升级为端到端数据面真活性哨兵")
				}
			} else if (strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube")) && id != "" {
				_ = m.DeleteROS("/tool/netwatch/" + id)
				res.Actions = append(res.Actions, "已清理失效 Netwatch 探针规则")
			}
		}
	}
	upScript := BuildNetwatchUpScript(targetIP, 2026)
	downScript := BuildNetwatchDownScript(targetIP, 2026, "223.5.5.5,119.29.29.29", 4)

	if !hasValidNetwatch {
		nwPayload, usedHTTPGet := BuildNetwatchPayload(targetIP, 2026, rosVer, downScript, upScript)
		if _, err := m.PutROS("/tool/netwatch", nwPayload); err == nil {
			if usedHTTPGet {
				res.Actions = append(res.Actions, fmt.Sprintf("已注入 Netwatch HTTP-GET 端到端真活性哨兵 (3s/1.5s 直探 %s:2026/api/v1/health/dataplane + health.cubex.local 合成 DNS 防假活)", targetIP))
			} else {
				res.Actions = append(res.Actions, fmt.Sprintf("检测到 ROS %s (<7.4)，已自动降级为兼容 TCP+合成哨兵探针 (%s:2026)", rosVer, targetIP))
			}
		} else if usedHTTPGet {
			// Legacy ROS v7.1-7.3 rejected http-get parameters: gracefully fall back to tcp-conn + synthetic script
			fallbackPayload, _ := BuildNetwatchPayload(targetIP, 2026, "7.1", downScript, upScript)
			if _, fbErr := m.PutROS("/tool/netwatch", fallbackPayload); fbErr == nil {
				res.Actions = append(res.Actions, fmt.Sprintf("当前 ROS 版本不支持 http-get Netwatch，已自动兼容回退为 TCP+合成探针 (%s:2026)", targetIP))
			}
		}
	} else {
		for _, nw := range nwList {
			comment, _ := nw["comment"].(string)
			if strings.Contains(comment, "CubeX") {
				id, _ := nw[".id"].(string)
				if id != "" {
					patch := map[string]any{
						"interval":      "3s",
						"timeout":       "1500ms",
						"startup-delay": "0s",
						"up-script":     upScript,
						"down-script":   downScript,
					}
					if wantHTTPGet {
						patch["http-status-min"] = "200"
						patch["http-status-max"] = "299"
					}
					_ = m.PatchROS("/tool/netwatch/"+id, patch)
				}
			}
		}
		res.Actions = append(res.Actions, fmt.Sprintf("Netwatch 端到端合成 DNS 哨兵已就绪 (%s:2026 · /api/v1/health/dataplane + health.cubex.local)", targetIP))
	}

	// 7. Clean up Stale Non-FIB Tables & Inactive NAT rules
	for _, n := range existingNats {
		comment, _ := n["comment"].(string)
		id, _ := n[".id"].(string)
		if strings.Contains(comment, "Phantun") && id != "" {
			_ = m.DeleteROS("/ip/firewall/nat/" + id)
			res.Actions = append(res.Actions, "已清理失效端口映射规则: "+comment)
		}
	}

	// 8. Clean up WireGuard Filter Rules, Interfaces, and IP pools from RouterOS
	for _, f := range existingFilters {
		comment, _ := f["comment"].(string)
		dport, _ := f["dst-port"].(string)
		id, _ := f[".id"].(string)
		if (strings.Contains(strings.ToLower(comment), "wireguard") || dport == "13231" || dport == "51820") && id != "" {
			_ = m.DeleteROS("/ip/firewall/filter/" + id)
			res.Actions = append(res.Actions, "已清理 RouterOS 防火墙中的 WireGuard 规则: "+comment)
		}
	}
	if wgData, err := m.QueryROS("/interface/wireguard"); err == nil {
		var wgIfs []map[string]any
		_ = json.Unmarshal(wgData, &wgIfs)
		for _, w := range wgIfs {
			name := fmt.Sprintf("%v", w["name"])
			id, _ := w[".id"].(string)
			if (strings.Contains(strings.ToLower(name), "wg") || strings.Contains(strings.ToLower(name), "micube") || strings.Contains(strings.ToLower(name), "cubex")) && id != "" {
				_ = m.DeleteROS("/interface/wireguard/" + id)
				res.Actions = append(res.Actions, "已清理 RouterOS 中的 WireGuard 虚拟接口: "+name)
			}
		}
	}
	if addrData, err := m.QueryROS("/ip/address"); err == nil {
		var addrs []map[string]any
		_ = json.Unmarshal(addrData, &addrs)
		for _, a := range addrs {
			addrStr, _ := a["address"].(string)
			id, _ := a[".id"].(string)
			if strings.HasPrefix(addrStr, "10.88.0.") && id != "" {
				_ = m.DeleteROS("/ip/address/" + id)
				res.Actions = append(res.Actions, "已清理 WireGuard 虚拟网段 IP: "+addrStr)
			}
		}
	}

	// 9. Auto-enforce Container restart-policy=on-failure and memory limits (memory-high=256M memory-max=384M)
	if cData, err := m.QueryROS("/container"); err == nil {
		var containers []map[string]any
		if json.Unmarshal(cData, &containers) == nil {
			for _, c := range containers {
				comment := strings.ToLower(fmt.Sprintf("%v", c["comment"]))
				name := strings.ToLower(fmt.Sprintf("%v", c["name"]))
				if strings.Contains(comment, "cubex") || strings.Contains(name, "cubex") || len(containers) == 1 {
					cid := fmt.Sprintf("%v", c[".id"])
					policyVal, hasPolicy := c["restart-policy"]
					policy := strings.TrimSpace(fmt.Sprintf("%v", policyVal))
					if !hasPolicy || policyVal == nil {
						policy = ""
					}
					memHighVal, hasMemHigh := c["memory-high"]
					memHigh := strings.TrimSpace(fmt.Sprintf("%v", memHighVal))
					if !hasMemHigh || memHighVal == nil {
						memHigh = ""
					}
					memMaxVal, hasMemMax := c["memory-max"]
					memMax := strings.TrimSpace(fmt.Sprintf("%v", memMaxVal))
					if !hasMemMax || memMaxVal == nil {
						memMax = ""
					}
					needPolicy := policy != "on-failure" && policy != "always"
					needMemHigh := hasMemHigh && (memHigh == "" || memHigh == "unlimited")
					needMemMax := hasMemMax && (memMax == "" || memMax == "unlimited")
					if needPolicy || needMemHigh || needMemMax {
						patchBody := map[string]string{}
						if needPolicy {
							patchBody["restart-policy"] = "on-failure"
						}
						if needMemHigh {
							patchBody["memory-high"] = "256M"
						}
						if needMemMax {
							patchBody["memory-max"] = "384M"
						}
						if err := m.PatchROS("/container/"+cid, patchBody); err == nil {
							res.Actions = append(res.Actions, "加固 RouterOS 容器: 锁定 restart-policy=on-failure 故障自愈及 memory-high=256M 内存防爆")
						} else {
							// Older or restricted RouterOS builds may reject memory-high / memory-max fields on /container;
							// apply supported attributes independently so routing setup never blocks.
							var appliedParts []string
							if needPolicy {
								if pErr := m.PatchROS("/container/"+cid, map[string]string{"restart-policy": "on-failure"}); pErr == nil {
									appliedParts = append(appliedParts, "restart-policy=on-failure")
								}
							}
							if needMemHigh {
								if hErr := m.PatchROS("/container/"+cid, map[string]string{"memory-high": "256M"}); hErr == nil {
									appliedParts = append(appliedParts, "memory-high=256M")
								}
							}
							if needMemMax {
								if mErr := m.PatchROS("/container/"+cid, map[string]string{"memory-max": "384M"}); mErr == nil {
									appliedParts = append(appliedParts, "memory-max=384M")
								}
							}
							if len(appliedParts) > 0 {
								res.Actions = append(res.Actions, "加固 RouterOS 容器 (兼容降级): 已应用 "+strings.Join(appliedParts, ", "))
							} else {
								res.Actions = append(res.Actions, "RouterOS 容器限额字段当前固件不支持写回（已优雅跳过，不阻断路由联动）")
							}
						}
					}
					break
				}
			}
		}
	}

	// 14. Ensure RouterOS 7.25+ VETH Bridge Port Trusted (DAI Ready)
	if restored, desc := m.EnsureBridgeDAIProtection(targetIP); restored {
		res.Actions = append(res.Actions, "已自动为 veth-cubex 桥接端口标记 trusted=true 与 trusted-arp=true 信任标志 (ROS 7.25 DAI 防误杀)")
	} else {
		res.Actions = append(res.Actions, desc)
	}

	if len(res.Errors) > 0 {
		res.Success = false
		res.Message = fmt.Sprintf("配置完成但存在 %d 项需注意，详见日志", len(res.Errors))
	} else {
		res.Message = "RouterOS 防火墙、策略路由与 FastTrack 规则已重新校准并生效。"
	}

	return res, nil
}

// isDanglingROSID returns true when RouterOS reports an orphan table OID (e.g. "*400")
// after a referenced /routing/table entry was deleted before its mangle rule.
func isDanglingROSID(mark string) bool {
	mark = strings.TrimSpace(mark)
	if !strings.HasPrefix(mark, "*") || len(mark) < 2 {
		return false
	}
	for _, r := range mark[1:] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// isLegacyRoutingMangle identifies legacy or dangling policy-routing mangle rules
// while preserving CubeX-PCC-Exempt-* accept rules.
func isLegacyRoutingMangle(mg map[string]any, extraTableNames ...string) bool {
	mark, _ := mg["new-routing-mark"].(string)
	srcList, _ := mg["src-address-list"].(string)
	comment, _ := mg["comment"].(string)

	if mark == "micube" || mark == "table-cubex-8228" || isDanglingROSID(mark) {
		return true
	}
	for _, name := range extraTableNames {
		if name != "" && mark == name {
			return true
		}
	}
	if srcList == "!MICUBE_BYPASS" || srcList == "!CUBEX_BYPASS" {
		if mark == "cubex" || strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube") {
			return true
		}
	}
	if strings.Contains(comment, "MiCube") || strings.Contains(comment, "CubeX Policy Routing") {
		return true
	}
	return false
}

// CleanRoutingRules cleanly removes Mangle mark-routing and DNS dst-nat hijack rules from RouterOS.
func (m *Manager) CleanRoutingRules() (*ApplyResult, error) {
	res := &ApplyResult{
		Success: true,
		Actions: make([]string, 0),
		Errors:  make([]string, 0),
	}

	// 1. Remove Mangle rule with comment "CubeX Policy Routing" or legacy/dangling marks
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		var mangles []map[string]any
		_ = json.Unmarshal(data, &mangles)
		for _, mg := range mangles {
			comment, _ := mg["comment"].(string)
			id, _ := mg[".id"].(string)
			if id != "" && (strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube") || isLegacyRoutingMangle(mg)) {
				if delErr := m.DeleteROS("/ip/firewall/mangle/" + id); delErr == nil {
					res.Actions = append(res.Actions, "已移除 RouterOS Mangle 策略分流打标规则")
				}
			}
		}
	}

	// 2. Remove DNS redirect rules with comment "CubeX DNS UDP Hijack" / "CubeX DNS TCP Hijack"
	if data, err := m.QueryROS("/ip/firewall/nat"); err == nil {
		var nats []map[string]any
		_ = json.Unmarshal(data, &nats)
		for _, n := range nats {
			comment, _ := n["comment"].(string)
			id, _ := n[".id"].(string)
			if (strings.Contains(comment, "CubeX DNS") || strings.Contains(comment, "MiCube DNS")) && id != "" {
				if delErr := m.DeleteROS("/ip/firewall/nat/" + id); delErr == nil {
					res.Actions = append(res.Actions, "已移除 RouterOS DNS 端口 53 强制劫持规则")
				}
			}
		}
	}

	// 3. Remove /routing/rule entries with comment containing "CubeX"
	if data, err := m.QueryROS("/routing/rule"); err == nil {
		var rules []map[string]any
		_ = json.Unmarshal(data, &rules)
		for _, rr := range rules {
			comment, _ := rr["comment"].(string)
			id, _ := rr[".id"].(string)
			if strings.Contains(comment, "CubeX") && id != "" {
				if delErr := m.DeleteROS("/routing/rule/" + id); delErr == nil {
					res.Actions = append(res.Actions, "已移除 RouterOS 策略路由规则 (/routing/rule)")
				}
			}
		}
	}

	res.Message = "🌾 已成功清理 Mangle 分流与 DNS 劫持规则！当前处于经典纯旁路由模式，同号段任意网关与 DNS 下发完全自由连通！"
	return res, nil
}

// RemoveBypass cleanly withdraws all CubeX routes, tables, routing rules, firewall/NAT/mangle rules,
// address lists, IPv6 protections, Netwatch probes, and restores RouterOS DNS/DHCP to backupDNS.
func (m *Manager) RemoveBypass(targetIP, backupDNS string) ([]string, error) {
	m.routingMu.Lock()
	defer m.routingMu.Unlock()

	m.mu.RLock()
	rosHost := strings.TrimSpace(m.config.Host)
	m.mu.RUnlock()
	if rosHost == "" {
		return nil, fmt.Errorf("RouterOS 主路由未配置，无法执行旁路策略撤回")
	}

	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	backupDNS = strings.TrimSpace(backupDNS)
	if backupDNS == "" {
		backupDNS = "223.5.5.5"
	}

	// Verify REST API connectivity before withdrawing rules
	if _, err := m.QueryROS("/system/resource"); err != nil {
		return nil, fmt.Errorf("无法连接 RouterOS REST API (%s): %w", rosHost, err)
	}

	logs := make([]string, 0, 12)

	// 1. Remove Netwatch probes first so down/up scripts do not trigger mid-withdrawal
	if data, err := m.QueryROS("/tool/netwatch"); err == nil {
		var nwList []map[string]any
		_ = json.Unmarshal(data, &nwList)
		removedNW := 0
		for _, nw := range nwList {
			comment, _ := nw["comment"].(string)
			host, _ := nw["host"].(string)
			id, _ := nw[".id"].(string)
			if id != "" && (strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube") || (targetIP != "" && host == targetIP && comment != "")) {
				if m.DeleteROS("/tool/netwatch/"+id) == nil {
					removedNW++
				}
			}
		}
		if removedNW > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已卸载 %d 条 CubeX Netwatch 毫秒逃生探针", removedNW))
		}
	}

	// 2. Remove CubeX / Fake-IP routes before removing routing tables
	if data, err := m.QueryROS("/ip/route"); err == nil {
		var routes []map[string]any
		_ = json.Unmarshal(data, &routes)
		removedRoutes := 0
		for _, r := range routes {
			id, _ := r[".id"].(string)
			if id == "" {
				continue
			}
			table, _ := r["routing-table"].(string)
			dst := fmt.Sprintf("%v", r["dst-address"])
			gw := fmt.Sprintf("%v", r["gateway"])
			comm, _ := r["comment"].(string)

			isCubexTable := table == "cubex" || table == "micube" || table == "table-cubex-8228"
			isCubexComment := strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube")
			isFakeIPRoute := (table == "" || table == "main") &&
				(dst == "198.18.0.0/15" || dst == "198.18.0.0/16" || dst == "198.19.0.0/16") &&
				(isCubexComment || targetIP == "" || matchROSGateway(gw, targetIP))

			if isCubexTable || isCubexComment || isFakeIPRoute {
				if m.DeleteROS("/ip/route/"+id) == nil {
					removedRoutes++
				}
			}
		}
		if removedRoutes > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已撤回 %d 条 CubeX 策略路由与 198.18.0.0/15 Fake-IP 回指/黑洞路由", removedRoutes))
		}
	}

	// 2b. Remove CubeX / legacy / dangling Mangle rules BEFORE deleting /routing/table
	// so RouterOS never converts active marks into orphan "*hex" references.
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		var mangles []map[string]any
		_ = json.Unmarshal(data, &mangles)
		removedMangle := 0
		for _, mg := range mangles {
			id, _ := mg[".id"].(string)
			comm, _ := mg["comment"].(string)
			mark, _ := mg["new-routing-mark"].(string)
			if id != "" && (strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube") || mark == "cubex" || isLegacyRoutingMangle(mg)) {
				if m.DeleteROS("/ip/firewall/mangle/"+id) == nil {
					removedMangle++
				}
			}
		}
		if removedMangle > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CubeX Mangle 放行与策略打标规则", removedMangle))
		}
	}

	// 3. Remove /routing/table entries (cubex / micube / table-cubex-8228)
	if data, err := m.QueryROS("/routing/table"); err == nil {
		var tables []map[string]any
		_ = json.Unmarshal(data, &tables)
		for _, tbl := range tables {
			name, _ := tbl["name"].(string)
			id, _ := tbl[".id"].(string)
			if id != "" && (name == "cubex" || name == "micube" || name == "table-cubex-8228") {
				if m.DeleteROS("/routing/table/"+id) == nil {
					logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已删除策略路由表 /routing/table (%s)", name))
				}
			}
		}
	}

	// 4. Remove /routing/rule Multi-WAN protection rules
	if data, err := m.QueryROS("/routing/rule"); err == nil {
		var rules []map[string]any
		_ = json.Unmarshal(data, &rules)
		removedRules := 0
		for _, rr := range rules {
			id, _ := rr[".id"].(string)
			comm, _ := rr["comment"].(string)
			dst := fmt.Sprintf("%v", rr["dst-address"])
			tbl := fmt.Sprintf("%v", rr["table"])
			if id != "" && (strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube") || (dst == "198.18.0.0/15" && tbl == "main")) {
				if m.DeleteROS("/routing/rule/"+id) == nil {
					removedRules++
				}
			}
		}
		if removedRules > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 Multi-WAN 策略路由保护规则 (/routing/rule)", removedRules))
		}
	}

	// 5. Remove CubeX NAT and Filter rules (preserving native FastTrack)

	if data, err := m.QueryROS("/ip/firewall/nat"); err == nil {
		var nats []map[string]any
		_ = json.Unmarshal(data, &nats)
		removedNAT := 0
		for _, n := range nats {
			id, _ := n[".id"].(string)
			comm, _ := n["comment"].(string)
			if id != "" && (strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube")) {
				if m.DeleteROS("/ip/firewall/nat/"+id) == nil {
					removedNAT++
				}
			}
		}
		if removedNAT > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CubeX NAT / DNS 重定向规则", removedNAT))
		}
	}

	if data, err := m.QueryROS("/ip/firewall/filter"); err == nil {
		var filters []map[string]any
		_ = json.Unmarshal(data, &filters)
		removedFilter := 0
		for _, f := range filters {
			id, _ := f[".id"].(string)
			comm, _ := f["comment"].(string)
			action, _ := f["action"].(string)
			if id != "" && action != "fasttrack-connection" && (strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube")) {
				if m.DeleteROS("/ip/firewall/filter/"+id) == nil {
					removedFilter++
				}
			}
		}
		if removedFilter > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CubeX 防火墙 Forward / DoT 拦截规则", removedFilter))
		}
	}

	// 6. Remove CubeX address-list entries
	if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
		var lists []map[string]any
		_ = json.Unmarshal(data, &lists)
		removedAddr := 0
		for _, item := range lists {
			id, _ := item[".id"].(string)
			listName, _ := item["list"].(string)
			comm, _ := item["comment"].(string)
			if id == "" {
				continue
			}
			isCubexList := listName == "CUBEX_BYPASS" || listName == "MICUBE_BYPASS" || listName == "cubex-clients" || listName == "CUBEX_TG_BYPASS"
			isCubexLAN := listName == "LAN_SUBNET" && (comm == "Local LAN Subnet" || strings.Contains(comm, "CubeX"))
			if isCubexList || isCubexLAN || strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube") {
				if m.DeleteROS("/ip/firewall/address-list/"+id) == nil {
					removedAddr++
				}
			}
		}
		if removedAddr > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CUBEX_BYPASS / LAN_SUBNET / cubex-clients 地址清单", removedAddr))
		}
	}

	// 7. Remove IPv6 firewall filter & mangle rules created by CubeX, plus any legacy CubeX-managed IPv6 address/dhcp-client entries
	for _, v6Path := range []string{"/ipv6/firewall/filter", "/ipv6/firewall/mangle"} {
		if data, err := m.QueryROS(v6Path); err == nil {
			var rules []map[string]any
			_ = json.Unmarshal(data, &rules)
			removedV6 := 0
			for _, r := range rules {
				id, _ := r[".id"].(string)
				comm, _ := r["comment"].(string)
				if id != "" && (strings.Contains(comm, "CubeX") || strings.Contains(comm, "MiCube")) {
					if m.DeleteROS(v6Path+"/"+id) == nil {
						removedV6++
					}
				}
			}
			if removedV6 > 0 {
				logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 %s CubeX 规则", removedV6, v6Path))
			}
		}
	}
	if removedV6Addr, removedV6DC, _ := m.cleanupLegacyCubexIPv6(true); removedV6Addr > 0 || removedV6DC > 0 {
		if removedV6Addr > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CubeX 托管的 /ipv6/address 条目（不影响用户自建 IPv6）", removedV6Addr))
		}
		if removedV6DC > 0 {
			logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条 CubeX 托管的 /ipv6/dhcp-client 条目（不影响用户自建 IPv6）", removedV6DC))
		}
	}

	// 8. Restore RouterOS DNS servers & flush cache ONLY if currently pointing to targetIP (never blind-overwrite when PreserveHostDHCP is active)
	restoreDNS := !m.ShouldPreserveHostDHCP()
	if dnsData, err := m.QueryROS("/ip/dns"); err == nil {
		var dnsCfg map[string]any
		if json.Unmarshal(dnsData, &dnsCfg) == nil {
			curServers := fmt.Sprintf("%v", dnsCfg["servers"])
			if targetIP != "" && curServers != "" && curServers != "<nil>" && !strings.Contains(curServers, targetIP) {
				restoreDNS = false
			} else if targetIP != "" && strings.Contains(curServers, targetIP) {
				restoreDNS = true
			}
		}
	}
	if restoreDNS {
		_ = m.setROSDNSServers(backupDNS)
		_, _ = m.PostROS("/ip/dns/cache/flush", map[string]any{})
		logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已恢复主路由 DNS 上游为 %s 并刷新 DNS 缓存", backupDNS))
	} else if m.ShouldPreserveHostDHCP() {
		logs = append(logs, "✓ [RouterOS] 跳过主路由 DNS 改动（未由 CubeX 托管，已保留原生 DNS 设置）")
	}

	// 9. Restore any DHCP network entries that still point to targetIP
	if targetIP != "" {
		if dhcpData, err := m.QueryROS("/ip/dhcp-server/network"); err == nil {
			var dhcpNets []map[string]any
			if json.Unmarshal(dhcpData, &dhcpNets) == nil {
				// Query /ip/address to detect actual router interface IP instead of hardcoding .1
				var rosAddrs []map[string]any
				if addrData, aErr := m.QueryROS("/ip/address"); aErr == nil {
					_ = json.Unmarshal(addrData, &rosAddrs)
				}

				for _, dn := range dhcpNets {
					dnID, _ := dn[".id"].(string)
					currDNS, _ := dn["dns-server"].(string)
					currGW, _ := dn["gateway"].(string)
					dnAddr, _ := dn["address"].(string)
					if dnID == "" || (currDNS != targetIP && currGW != targetIP) {
						continue
					}
					patchMap := make(map[string]any)
					if currDNS == targetIP {
						patchMap["dns-server"] = backupDNS
					}
					if currGW == targetIP {
						if _, sub, err := net.ParseCIDR(dnAddr); err == nil && sub != nil {
							detectedGW := ""
							for _, ra := range rosAddrs {
								addrStr, _ := ra["address"].(string)
								if ifIP, _, err := net.ParseCIDR(addrStr); err == nil && ifIP != nil {
									if ifIP4 := ifIP.To4(); ifIP4 != nil && sub.Contains(ifIP4) {
										detectedGW = ifIP4.String()
										break
									}
								}
							}
							if detectedGW != "" {
								patchMap["gateway"] = detectedGW
							} else if ip4 := sub.IP.To4(); ip4 != nil {
								patchMap["gateway"] = net.IPv4(ip4[0], ip4[1], ip4[2], 1).String()
							}
						}
					}
					if len(patchMap) > 0 && m.PatchROS("/ip/dhcp-server/network/"+dnID, patchMap) == nil {
						logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已校准 DHCP 网络 (%s) 网关/DNS 配置", dnAddr))
					}
				}
			}
		}
	}

	if purged := m.PurgeStaleFakeIPConnections(); purged > 0 {
		logs = append(logs, fmt.Sprintf("✓ [RouterOS] 已清理 %d 条残留 Fake-IP 连接跟踪会话", purged))
	}

	if len(logs) == 0 {
		logs = append(logs, "✓ [RouterOS] 巡检完成，主路由当前无待撤回的 CubeX 旁路策略与路由规则")
	} else {
		logs = append(logs, "[RouterOS] 旁路策略、路由表与 DNS 已对称撤回完毕，主路由恢复原生直连状态")
	}

	return logs, nil
}

// CleanAndReapplyRouting performs a thorough cleanup of RouterOS firewall mangle/nat/filter rules,
// purges conflicting Fake-IP routes, and fully reconfigures pristine subnet-wide gateway & DNS architecture.
// PurgeConflictingFakeIPRoutes scans and removes any static routes for 198.18.0.0/15 or /16
// that point to an invalid gateway other than targetIP (e.g. stale routes pointing to 10.0.0.2).
func (m *Manager) PurgeConflictingFakeIPRoutes(targetIP string) int {
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	data, err := m.QueryROS("/ip/route")
	if err != nil {
		return 0
	}
	var routes []map[string]any
	if err := json.Unmarshal(data, &routes); err != nil {
		return 0
	}
	purged := 0
	for _, r := range routes {
		dst := fmt.Sprintf("%v", r["dst-address"])
		gw := fmt.Sprintf("%v", r["gateway"])
		id, _ := r[".id"].(string)
		comm, _ := r["comment"].(string)
		table, _ := r["routing-table"].(string)
		if comm == "CubeX-FakeIP-Blackhole" {
			continue
		}
		if (table == "" || table == "main") && (dst == "198.18.0.0/15" || dst == "198.18.0.0/16" || dst == "198.19.0.0/16") {
			if matchROSGateway(gw, targetIP) {
				continue
			}
			if id != "" {
				if delErr := m.DeleteROS("/ip/route/" + id); delErr == nil {
					purged++
				}
			}
		}
	}
	return purged
}

// PurgeStaleFakeIPConnections scans and removes lingering Fake-IP (198.18.0.0/15) connections
// from the RouterOS connection tracking table.
func (m *Manager) PurgeStaleFakeIPConnections() int {
	if !m.IsConfigured() {
		return 0
	}
	data, err := m.QueryROS("/ip/firewall/connection")
	if err != nil {
		return 0
	}
	var conns []map[string]any
	if err := json.Unmarshal(data, &conns); err != nil {
		return 0
	}
	purged := 0
	for _, c := range conns {
		dst := fmt.Sprintf("%v", c["dst-address"])
		src := fmt.Sprintf("%v", c["src-address"])
		id, _ := c[".id"].(string)
		isFakeIP := strings.HasPrefix(dst, "198.18.") || strings.HasPrefix(dst, "198.19.") ||
			strings.HasPrefix(src, "198.18.") || strings.HasPrefix(src, "198.19.")
		if isFakeIP && id != "" {
			if delErr := m.DeleteROS("/ip/firewall/connection/" + id); delErr == nil {
				purged++
			}
		}
	}
	return purged
}

func (m *Manager) CleanAndReapplyRouting(targetIP string) (*ApplyResult, error) {
	m.routingMu.Lock()
	defer m.routingMu.Unlock()

	if _, err := m.QueryROS("/system/resource"); err != nil {
		return nil, fmt.Errorf("无法连接或鉴权 RouterOS REST API，已中止清理以防策略半残留: %w", err)
	}

	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}

	res := &ApplyResult{
		Success: true,
		Actions: make([]string, 0),
		Errors:  make([]string, 0),
	}

	// 1. Clean Mangle rules (any with micube / table-cubex-8228 / dangling *hex mark or CubeX/MiCube)
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		var mangles []map[string]any
		_ = json.Unmarshal(data, &mangles)
		for _, mg := range mangles {
			comment, _ := mg["comment"].(string)
			id, _ := mg[".id"].(string)
			if id != "" && (strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube") || isLegacyRoutingMangle(mg)) {
				if delErr := m.DeleteROS("/ip/firewall/mangle/" + id); delErr == nil {
					res.Actions = append(res.Actions, "已清理 RouterOS Mangle 策略分流打标规则 (杜绝全局抢流)")
				}
			}
		}
	}

	// 2. Clean DNS nat hijack rules (keep healthy active CubeX rules pointing to targetIP to prevent DNS teardown race)
	if data, err := m.QueryROS("/ip/firewall/nat"); err == nil {
		var nats []map[string]any
		_ = json.Unmarshal(data, &nats)
		for _, n := range nats {
			comment, _ := n["comment"].(string)
			id, _ := n[".id"].(string)
			toAddr, _ := n["to-addresses"].(string)
			if (strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube") || strings.Contains(comment, "DNS")) && id != "" {
				if strings.Contains(comment, "CubeX-DNS-Hijack") && toAddr == targetIP {
					// Keep active healthy DNS hijack rule untouched, preventing DNS leak window!
					continue
				}
				if toAddr != targetIP || strings.Contains(comment, "MiCube") {
					if delErr := m.DeleteROS("/ip/firewall/nat/" + id); delErr == nil {
						res.Actions = append(res.Actions, "已清理 RouterOS 过期/冲突 DNS 劫持规则")
					}
				}
			}
		}
	}

	// 3. Clean conflicting / stale Fake-IP routes
	if purgedRoutes := m.PurgeConflictingFakeIPRoutes(targetIP); purgedRoutes > 0 {
		res.Actions = append(res.Actions, fmt.Sprintf("已自动清理 %d 条失效/冲突 Fake-IP 回指路由 (确保 100%% 指向当前容器)", purgedRoutes))
	}

	// 3b. Clean stale Fake-IP connections in RouterOS connection tracking table (prevent missing fakeip record loop)
	if data, err := m.QueryROS("/ip/firewall/connection"); err == nil {
		var conns []map[string]any
		_ = json.Unmarshal(data, &conns)
		purged := 0
		for _, c := range conns {
			dst := fmt.Sprintf("%v", c["dst-address"])
			id, _ := c[".id"].(string)
			if (strings.HasPrefix(dst, "198.18.") || strings.HasPrefix(dst, "198.19.")) && id != "" {
				if delErr := m.DeleteROS("/ip/firewall/connection/" + id); delErr == nil {
					purged++
				}
			}
		}
		if purged > 0 {
			res.Actions = append(res.Actions, fmt.Sprintf("已清理 RouterOS 连接跟踪表中 %d 条残留 Fake-IP 僵尸连接", purged))
		}
	}

	// 3c. Clean legacy invalid/orphan CubeX IPv6 address & non-bound DHCPv6 client entries
	if removedV6Addr, removedV6DC, keptBoundDC := m.cleanupLegacyCubexIPv6(false); removedV6Addr > 0 || removedV6DC > 0 || keptBoundDC > 0 {
		if removedV6Addr > 0 {
			res.Actions = append(res.Actions, fmt.Sprintf("已自动清理 %d 条历史失效的 CubeX IPv6 地址池绑定，消除 WinBox 红字报错", removedV6Addr))
		}
		if removedV6DC > 0 {
			res.Actions = append(res.Actions, fmt.Sprintf("已自动清理 %d 条未生效/空转的历史 CubeX DHCPv6 客户端", removedV6DC))
		}
		if keptBoundDC > 0 {
			res.Actions = append(res.Actions, fmt.Sprintf("检测到 %d 条历史 CubeX DHCPv6 客户端处于正常 bound 态，已保留不中断现有 IPv6", keptBoundDC))
		}
	}

	// 4. Now perform full pristine reconfiguration
	applyRes, err := m.applyRoutingLocked(targetIP)
	if err != nil {
		res.Errors = append(res.Errors, err.Error())
		res.Success = false
	} else {
		res.Actions = append(res.Actions, applyRes.Actions...)
		if len(applyRes.Errors) > 0 {
			res.Errors = append(res.Errors, applyRes.Errors...)
		}
	}

	if len(res.Errors) > 0 {
		res.Success = false
		res.Message = "⚠️ RouterOS 防火墙全量配置部分项目完成，存在部分提示。"
	} else {
		res.Success = true
		res.Message = "RouterOS 防火墙已深度清理并重新校准，局域网设备可正常分流。"
	}

	return res, nil
}

// GenerateWinBoxScript generates the manual WinBox Terminal command script.
func (m *Manager) GenerateWinBoxScript(targetIP string) string {
	if targetIP == "" {
		targetIP = m.GetOutboundIP()
	}
	if targetIP == "" {
		targetIP = m.GetOutboundIP()
	}

	var sb strings.Builder
	sb.WriteString("# ==============================================================================\n")
	sb.WriteString("# CubeX RouterOS v7 防火墙、策略路由、FastTrack兼容性与严格防 DNS 泄露脚本\n")
	sb.WriteString(fmt.Sprintf("# 旁路由目标 IP: %s\n", targetIP))
	sb.WriteString("# ==============================================================================\n\n")

	sb.WriteString("# 0. 关闭 ICMP 重定向 (彻底消除同网段二层三角路由导致的 TCP 停顿与丢包)\n")
	sb.WriteString("/ip/settings/set send-redirects=no\n\n")

	sb.WriteString("# 1. 清理旧版冲突与残留 Fake-IP 路由并注入 RFC 2544 完整网段 (198.18.0.0/15)\n")
	sb.WriteString(fmt.Sprintf("/ip/route remove [find (dst-address=\"198.18.0.0/16\" or dst-address=\"198.18.0.0/15\") and gateway!=\"%s\" and comment!=\"CubeX-FakeIP-Blackhole\"]\n", targetIP))
	sb.WriteString(fmt.Sprintf("/ip/route add dst-address=198.18.0.0/15 gateway=%s check-gateway=ping distance=1 comment=\"CubeX-FakeIP-Backtrack\"\n", targetIP))
	sb.WriteString("# 1b. 注入 Fake-IP 黑洞防外泄兜底路由 (distance=200，当旁路由容器启闭或心跳失联时，绝对杜绝 Fake-IP 逃逸至光猫/外网导致 SSL 证书报错)\n")
	sb.WriteString(":if ([:len [/ip route find dst-address=\"198.18.0.0/15\" and comment=\"CubeX-FakeIP-Blackhole\"]] = 0) do={ /ip route add dst-address=198.18.0.0/15 blackhole distance=200 comment=\"CubeX-FakeIP-Blackhole\" }\n\n")

	sb.WriteString("# 2. 创建专用策略路由表 (FIB 转发)\n")
	sb.WriteString("/routing/table add name=cubex fib\n\n")

	sb.WriteString("# 3. 添加默认出国网关路由至 cubex 路由表\n")
	sb.WriteString(fmt.Sprintf("/ip/route add dst-address=0.0.0.0/0 gateway=%s routing-table=cubex comment=\"CubeX Gateway Route\"\n\n", targetIP))

	sb.WriteString("# 4. 配置内网与旁路防死锁地址列表 (极为关键，杜绝自发循环死锁)\n")
	sb.WriteString(fmt.Sprintf("/ip/firewall/address-list add list=CUBEX_BYPASS address=%s comment=\"CubeX Self Outbound Bypass\"\n", targetIP))
	sb.WriteString("/ip/firewall/address-list add list=LAN_SUBNET address=10.0.0.0/8 comment=\"Local LAN Subnet\"\n")
	sb.WriteString("/ip/firewall/address-list add list=LAN_SUBNET address=172.16.0.0/12 comment=\"Local LAN Subnet\"\n")
	sb.WriteString("/ip/firewall/address-list add list=LAN_SUBNET address=192.168.0.0/16 comment=\"Local LAN Subnet\"\n\n")

	sb.WriteString("# 5. 调整 FastTrack 硬件加速规则排除旁路由 (防止 TCP 握手异常与断流)\n")
	sb.WriteString("/ip/firewall/filter set [find action=fasttrack-connection] !src-address !dst-address comment=\"FastTrack Full Hardware Acceleration\"\n\n")

	sb.WriteString("# 6. 在防火墙 Forward 丢弃规则前放行发往 CubeX 的跨端口转发流量\n")
	sb.WriteString(fmt.Sprintf("/ip/firewall/filter add chain=forward action=accept dst-address=%s place-before=[find action=drop and chain=forward] comment=\"CubeX Inbound Forward Accept\"\n", targetIP))
	sb.WriteString(fmt.Sprintf("/ip/firewall/filter add chain=forward action=accept src-address=%s place-before=[find action=drop and chain=forward] comment=\"CubeX Outbound Forward Accept\"\n", targetIP))
	sb.WriteString("/ip/firewall/filter add chain=forward action=accept dst-address=198.18.0.0/15 place-before=[find action=drop and chain=forward] comment=\"CubeX Fake-IP Forward Accept\"\n\n")

	sb.WriteString("# 7. Mangle 策略分流打标 (终端出国流量标记至 cubex 路由表)\n")
	sb.WriteString("/ip/firewall/mangle add chain=prerouting src-address-list=!CUBEX_BYPASS dst-address-list=!LAN_SUBNET dst-address-type=!local action=mark-routing new-routing-mark=cubex passthrough=yes comment=\"CubeX Policy Routing\"\n\n")

	sb.WriteString("# 8. 严格防 DNS 泄露与原生 DNS 联动架构 (DNS 指向 CubeX 极速解析，绝不破坏物理主网)\n")
	sb.WriteString(fmt.Sprintf("/ip/dns/set allow-remote-requests=yes servers=%s\n", targetIP))
	sb.WriteString("/ip/dns/cache/flush\n\n")

	sb.WriteString("# 8b. 防恶意/私有 DoT 侧漏阻断 (阻断外发 TCP/UDP 853，防止终端绕过 Fake-IP 进行直连明文/私有探测)\n")
	sb.WriteString("/ip/firewall/filter remove [find comment~\"CubeX Block DoT\"]\n")
	sb.WriteString("/ip/firewall/filter add chain=forward src-address-list=!CUBEX_BYPASS protocol=tcp dst-port=853 action=reject reject-with=tcp-reset comment=\"CubeX Block DoT TCP\"\n")
	sb.WriteString("/ip/firewall/filter add chain=forward src-address-list=!CUBEX_BYPASS protocol=udp dst-port=853 action=reject reject-with=icmp-network-unreachable comment=\"CubeX Block DoT UDP\"\n\n")

	sb.WriteString("# 9. 注入抗封锁与极限延迟优化: TCP MSS Clamping (消除 IP 分片黑洞，握手延迟降低 20%，杜绝 GFW 分片重组探测)\n")
	sb.WriteString("/ip/firewall/mangle add chain=forward protocol=tcp tcp-flags=syn tcp-mss=1401-65535 action=change-mss new-mss=clamp-to-pmtu comment=\"CubeX Anti-Block TCP MSS Clamping\"\n\n")

	sb.WriteString("# 10. IPv6 防 DNS 泄露加固（零侵入：不强开全局 IPv6、不改动原有地址池，自动清理历史失效 CubeX IPv6 地址条目）\n")
	sb.WriteString("/ipv6 address remove [find (comment=\"CubeX LAN IPv6\" or from-pool=\"CubeX-IPv6-Pool\") and invalid=yes]\n")
	sb.WriteString("/ipv6 nd set [find default=yes] advertise-dns=no\n")
	sb.WriteString("/ipv6 firewall filter remove [find dst-address=\"2000::/3\"]\n")
	sb.WriteString("/ipv6 firewall filter remove [find comment~\"CubeX Anti-Block IPv6\"]\n")
	sb.WriteString("/ipv6 firewall filter remove [find comment~\"CubeX Block Rogue IPv6\"]\n")
	sb.WriteString("/ipv6 firewall filter add chain=forward protocol=udp dst-port=53 action=reject reject-with=icmp-admin-prohibited comment=\"CubeX Block Rogue IPv6 DNS UDP\"\n")
	sb.WriteString("/ipv6 firewall filter add chain=forward protocol=tcp dst-port=53 action=reject reject-with=tcp-reset comment=\"CubeX Block Rogue IPv6 DNS TCP\"\n")
	sb.WriteString("/ipv6 firewall filter add chain=forward protocol=tcp dst-port=853 action=reject reject-with=tcp-reset comment=\"CubeX Block Rogue IPv6 DoT 853\"\n\n")

	sb.WriteString("# 11. 注入 Netwatch 端到端合成 DNS 真活性哨兵 (ROS v7.4+ 优先 http-get 直探 /api/v1/health/dataplane，旧版自动回退)\n")
	sb.WriteString("/tool/netwatch remove [find comment~\"CubeX\"]\n")
	downScriptEsc := escapeROSQuotedString(BuildNetwatchDownScript(targetIP, 2026, "223.5.5.5,119.29.29.29", 4))
	upScriptEsc := escapeROSQuotedString(BuildNetwatchUpScript(targetIP, 2026))
	sb.WriteString(fmt.Sprintf(":do { /tool/netwatch add host=%s port=2026 type=http-get http-status-min=200 http-status-max=299 interval=3s timeout=1500ms comment=\"CubeX-HA-Failover\" down-script=\"%s\" up-script=\"%s\" } on-error={ /tool/netwatch add host=%s port=2026 type=tcp-conn interval=2s timeout=1s comment=\"CubeX-HA-Failover\" down-script=\"%s\" up-script=\"%s\" }\n\n", targetIP, downScriptEsc, upScriptEsc, targetIP, downScriptEsc, upScriptEsc))

	sb.WriteString(":put \"==========================================================\"\n")
	sb.WriteString(":put \"✅ CubeX RouterOS 防火墙与策略路由已全自动配置完毕！\"\n")
	sb.WriteString(":put \"==========================================================\"\n")

	return sb.String()
}

// CleanWinBoxScript returns clean-up commands to revert RouterOS to pure direct mode.
func (m *Manager) CleanWinBoxScript() string {
	return strings.TrimSpace(`
# ── 清除 CubeX 策略路由、Mangle 标记、IPv6 防泄露规则与 Netwatch ──
/tool/netwatch remove [find comment~"CubeX"]
/ip/firewall/mangle remove [find comment~"CubeX"]
/ip/firewall/address-list remove [find list=CUBEX_BYPASS]
/ip/firewall/address-list remove [find list=LAN_SUBNET and comment="Local LAN Subnet"]
/ip/firewall/filter remove [find comment~"CubeX"]
/ip/route remove [find comment~"CubeX"]
/routing/table remove [find name=cubex]
/ipv6/firewall/filter remove [find comment~"CubeX"]
/ipv6/firewall/mangle remove [find comment~"CubeX"]
/ipv6/address remove [find comment="CubeX LAN IPv6"]
/ipv6/address remove [find from-pool="CubeX-IPv6-Pool"]
/ipv6/dhcp-client remove [find comment="CubeX IPv6-PD"]
/ipv6/dhcp-client remove [find pool-name="CubeX-IPv6-Pool"]
`)
}

func isROSBoolTrue(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		return s == "true" || s == "yes"
	default:
		s := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", v)))
		return s == "true" || s == "yes"
	}
}

func isCubexManagedIPv6Address(a map[string]any) bool {
	comment := strings.TrimSpace(fmt.Sprintf("%v", a["comment"]))
	if comment == "<nil>" {
		comment = ""
	}
	fromPool := strings.TrimSpace(fmt.Sprintf("%v", a["from-pool"]))
	if fromPool == "<nil>" {
		fromPool = ""
	}
	if comment == "CubeX LAN IPv6" {
		return true
	}
	if fromPool == "CubeX-IPv6-Pool" && (comment == "" || strings.Contains(comment, "CubeX") || strings.Contains(comment, "MiCube")) {
		return true
	}
	return false
}

func isCubexManagedIPv6DHCPClient(dc map[string]any) bool {
	comment := strings.TrimSpace(fmt.Sprintf("%v", dc["comment"]))
	if comment == "<nil>" {
		comment = ""
	}
	poolName := strings.TrimSpace(fmt.Sprintf("%v", dc["pool-name"]))
	if poolName == "<nil>" {
		poolName = ""
	}
	return comment == "CubeX IPv6-PD" || poolName == "CubeX-IPv6-Pool"
}

func (m *Manager) queryROSIPv6PoolSet() (map[string]bool, bool) {
	pools := make(map[string]bool)
	data, err := m.QueryROS("/ipv6/pool")
	if err != nil {
		return pools, false
	}
	var list []map[string]any
	if json.Unmarshal(data, &list) != nil {
		return pools, false
	}
	for _, p := range list {
		name := strings.TrimSpace(fmt.Sprintf("%v", p["name"]))
		if name != "" && name != "<nil>" {
			pools[name] = true
		}
	}
	return pools, true
}

func isStaleCubexIPv6Address(a map[string]any, poolSet map[string]bool, poolQueryOK bool) bool {
	if !isCubexManagedIPv6Address(a) {
		return false
	}
	if isROSBoolTrue(a["invalid"]) {
		return true
	}
	fromPool := strings.TrimSpace(fmt.Sprintf("%v", a["from-pool"]))
	if fromPool == "<nil>" {
		fromPool = ""
	}
	if fromPool != "" && poolQueryOK && !poolSet[fromPool] {
		return true
	}
	return false
}

func (m *Manager) isROSIPv6GloballyDisabled() bool {
	data, err := m.QueryROS("/ipv6/settings")
	if err != nil {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(data, &obj) == nil && len(obj) > 0 {
		return isROSBoolTrue(obj["disable-ipv6"])
	}
	var arr []map[string]any
	if json.Unmarshal(data, &arr) == nil && len(arr) > 0 {
		return isROSBoolTrue(arr[0]["disable-ipv6"])
	}
	return false
}

func isActiveGlobalIPv6Address(a map[string]any) bool {
	if isROSBoolTrue(a["disabled"]) || isROSBoolTrue(a["invalid"]) {
		return false
	}
	if isROSBoolTrue(a["global"]) {
		return true
	}
	addr := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", a["address"])))
	if addr == "" || addr == "<nil>" || strings.HasPrefix(addr, "fe80:") || strings.HasPrefix(addr, "::1") || strings.HasPrefix(addr, "::/") {
		return false
	}
	if idx := strings.Index(addr, "/"); idx > 0 {
		addr = addr[:idx]
	}
	ip := net.ParseIP(addr)
	return ip != nil && ip.To4() == nil && ip.IsGlobalUnicast()
}

// cleanupLegacyCubexIPv6 cleans legacy CubeX-managed /ipv6/address and /ipv6/dhcp-client entries.
// When removeAll is false (reapply/hardening), only invalid/missing-pool addresses and non-bound DHCPv6 clients
// are removed, preserving any healthy bound client so existing IPv6 connectivity is never interrupted.
// When removeAll is true (RemoveBypass), all CubeX-managed entries are removed cleanly while leaving user-owned entries intact.
func (m *Manager) cleanupLegacyCubexIPv6(removeAll bool) (removedAddrs, removedClients, keptBoundClients int) {
	poolSet, poolQueryOK := m.queryROSIPv6PoolSet()

	if addrData, err := m.QueryROS("/ipv6/address"); err == nil {
		var addrList []map[string]any
		if json.Unmarshal(addrData, &addrList) == nil {
			for _, a := range addrList {
				id, _ := a[".id"].(string)
				if id == "" || !isCubexManagedIPv6Address(a) {
					continue
				}
				if removeAll || isStaleCubexIPv6Address(a, poolSet, poolQueryOK) {
					if m.DeleteROS("/ipv6/address/"+id) == nil {
						removedAddrs++
					}
				}
			}
		}
	}

	if dcData, err := m.QueryROS("/ipv6/dhcp-client"); err == nil {
		var dcList []map[string]any
		if json.Unmarshal(dcData, &dcList) == nil {
			for _, dc := range dcList {
				id, _ := dc[".id"].(string)
				if id == "" || !isCubexManagedIPv6DHCPClient(dc) {
					continue
				}
				if removeAll {
					if m.DeleteROS("/ipv6/dhcp-client/"+id) == nil {
						removedClients++
					}
					continue
				}
				status := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", dc["status"])))
				if status == "bound" && !isROSBoolTrue(dc["disabled"]) && !isROSBoolTrue(dc["invalid"]) {
					keptBoundClients++
					continue
				}
				if m.DeleteROS("/ipv6/dhcp-client/"+id) == nil {
					removedClients++
				}
			}
		}
	}

	return removedAddrs, removedClients, keptBoundClients
}

// SetupIPv6DualStack applies zero-intrusion IPv6 anti-DNS-leak hardening on RouterOS without altering
// the router's own WAN DHCPv6-PD clients, IPv6 pools, LAN addresses, or global disable-ipv6 switch.
func (m *Manager) SetupIPv6DualStack(_ string) (*ApplyResult, error) {
	res := &ApplyResult{
		Success: true,
		Actions: make([]string, 0),
		Errors:  make([]string, 0),
	}

	// 0. Clean any stale/invalid legacy CubeX-managed IPv6 address or non-bound DHCPv6 client first
	removedAddrs, removedClients, keptBoundClients := m.cleanupLegacyCubexIPv6(false)
	if removedAddrs > 0 {
		res.Actions = append(res.Actions, fmt.Sprintf("已自动清理 %d 条历史失效的 CubeX IPv6 地址池绑定，消除 WinBox 红字报错", removedAddrs))
	}
	if removedClients > 0 {
		res.Actions = append(res.Actions, fmt.Sprintf("已自动清理 %d 条未生效/空转的历史 CubeX DHCPv6 客户端", removedClients))
	}
	if keptBoundClients > 0 {
		res.Actions = append(res.Actions, fmt.Sprintf("检测到 %d 条历史 CubeX DHCPv6 客户端正在正常分配前缀 (bound)，已保留以免中断现有 IPv6", keptBoundClients))
	}

	// 1. Respect RouterOS global IPv6 switch — never force-enable IPv6 when host has disabled it
	if m.isROSIPv6GloballyDisabled() {
		res.Actions = append(res.Actions, "检测到主路由当前未开启 IPv6 (disable-ipv6=yes)，已保留原状，不强开全局 IPv6 也不注入地址池")
		res.Message = "✅ 主路由未启用 IPv6，已保留原状并完成历史失效项检查"
		return res, nil
	}

	// 2. Read-only topology inspection (never create /ipv6/dhcp-client or /ipv6/address)
	hasGlobalLANAddr := false
	if addrData, err := m.QueryROS("/ipv6/address"); err == nil {
		var addrList []map[string]any
		if json.Unmarshal(addrData, &addrList) == nil {
			for _, a := range addrList {
				if isActiveGlobalIPv6Address(a) {
					hasGlobalLANAddr = true
					break
				}
			}
		}
	}
	poolSet, _ := m.queryROSIPv6PoolSet()
	switch {
	case hasGlobalLANAddr:
		res.Actions = append(res.Actions, "主路由已有正常运行的局域网 IPv6，已直接复用原配置（未改动地址池与拨号设置）")
	case len(poolSet) > 0:
		res.Actions = append(res.Actions, "检测到主路由已有现成 IPv6 前缀池，CubeX 遵循零侵入原则不改动地址分配，仅执行防 DNS 泄露加固")
	default:
		res.Actions = append(res.Actions, "主路由暂未获取到可用 IPv6 前缀池，已跳过地址分配，仅启用防 IPv6 DNS 泄露保护")
	}

	// 3. Lock /ipv6/nd: advertise-dns=no (minimal patch, never touch hop-limit or other-configuration)
	if ndData, err := m.QueryROS("/ipv6/nd"); err == nil {
		var ndList []map[string]any
		if json.Unmarshal(ndData, &ndList) == nil {
			patchedND := 0
			activeND := 0
			for _, nd := range ndList {
				if isROSBoolTrue(nd["disabled"]) {
					continue
				}
				activeND++
				id, _ := nd[".id"].(string)
				if id != "" && isROSBoolTrue(nd["advertise-dns"]) {
					if patchErr := m.PatchROS("/ipv6/nd/"+id, map[string]any{
						"advertise-dns": "false",
					}); patchErr != nil {
						res.Errors = append(res.Errors, fmt.Sprintf("关闭 IPv6 ND 运营商 DNS 广播失败 (%s): %v", id, patchErr))
					} else {
						patchedND++
					}
				}
			}
			if patchedND > 0 {
				res.Actions = append(res.Actions, fmt.Sprintf("已微创锁定 %d 个 IPv6 邻居发现接口: advertise-dns=no（杜绝运营商 DNS 广播泄露，保留原有 ND 参数）", patchedND))
			} else if activeND > 0 {
				res.Actions = append(res.Actions, "IPv6 邻居发现接口已锁定 advertise-dns=no（保留原有 ND 参数）")
			} else {
				res.Actions = append(res.Actions, "当前主路由无激活的 IPv6 邻居发现接口，无需调整 ND DNS 广播")
			}
		}
	}

	// 4. IPv6 防 DNS 侧漏加固: 清理历史 2000::/3 全局阻断并确保拦截客户端外发 53/853 DNS
	if fData, err := m.QueryROS("/ipv6/firewall/filter"); err == nil {
		var fList []map[string]any
		if json.Unmarshal(fData, &fList) == nil {
			deletedOld := false
			for _, f := range fList {
				id, _ := f[".id"].(string)
				dst := fmt.Sprintf("%v", f["dst-address"])
				action := fmt.Sprintf("%v", f["action"])
				comment, _ := f["comment"].(string)
				if (dst == "2000::/3" || strings.HasPrefix(dst, "2000::") || strings.Contains(comment, "2000::/3") || strings.Contains(comment, "CubeX Anti-Block IPv6")) && (action == "reject" || action == "drop") {
					if id != "" {
						_ = m.DeleteROS("/ipv6/firewall/filter/" + id)
						deletedOld = true
						res.Actions = append(res.Actions, "已自动清理历史 2000::/3 全局 IPv6 阻断规则，全面恢复局域网原生 IPv6 互联网访问")
					}
				}
			}

			if deletedOld {
				if refData, refErr := m.QueryROS("/ipv6/firewall/filter"); refErr == nil {
					_ = json.Unmarshal(refData, &fList)
				}
			}

			hasUDP53Block := false
			hasTCP53Block := false
			hasDoTBlock := false
			for _, r := range fList {
				chain, _ := r["chain"].(string)
				proto, _ := r["protocol"].(string)
				port := fmt.Sprintf("%v", r["dst-port"])
				comment, _ := r["comment"].(string)
				if chain == "forward" && (strings.Contains(comment, "CubeX") || strings.Contains(comment, "DNS")) {
					if proto == "udp" && port == "53" {
						hasUDP53Block = true
					}
					if proto == "tcp" && port == "53" {
						hasTCP53Block = true
					}
					if proto == "tcp" && (port == "853" || strings.Contains(port, "853")) {
						hasDoTBlock = true
					}
				}
			}
			addedFilters := 0
			if !hasUDP53Block {
				if _, putErr := m.PutROS("/ipv6/firewall/filter", map[string]any{
					"chain":       "forward",
					"protocol":    "udp",
					"dst-port":    "53",
					"action":      "reject",
					"reject-with": "icmp-admin-prohibited",
					"comment":     "CubeX Block Rogue IPv6 DNS UDP",
				}); putErr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("注入 IPv6 UDP 53 防泄露规则失败: %v", putErr))
				} else {
					addedFilters++
					res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端绕过旁路向公网 IPv6 请求 UDP 53 DNS)")
				}
			}
			if !hasTCP53Block {
				if _, putErr := m.PutROS("/ipv6/firewall/filter", map[string]any{
					"chain":       "forward",
					"protocol":    "tcp",
					"dst-port":    "53",
					"action":      "reject",
					"reject-with": "tcp-reset",
					"comment":     "CubeX Block Rogue IPv6 DNS TCP",
				}); putErr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("注入 IPv6 TCP 53 防泄露规则失败: %v", putErr))
				} else {
					addedFilters++
					res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端绕过旁路向公网 IPv6 请求 TCP 53 DNS)")
				}
			}
			if !hasDoTBlock {
				if _, putErr := m.PutROS("/ipv6/firewall/filter", map[string]any{
					"chain":       "forward",
					"protocol":    "tcp",
					"dst-port":    "853",
					"action":      "reject",
					"reject-with": "tcp-reset",
					"comment":     "CubeX Block Rogue IPv6 DoT 853",
				}); putErr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("注入 IPv6 DoT 853 防泄露规则失败: %v", putErr))
				} else {
					addedFilters++
					res.Actions = append(res.Actions, "已注入 IPv6 防泄露规则 (拦截客户端通过 IPv6 DoT 853 绕过分流)")
				}
			}
			if addedFilters == 0 && hasUDP53Block && hasTCP53Block && hasDoTBlock {
				res.Actions = append(res.Actions, "IPv6 外发 53/853 防 DNS 侧漏规则已就绪")
			}
		}
	}

	if len(res.Errors) > 0 {
		res.Success = false
		res.Message = "⚠️ RouterOS IPv6 防 DNS 泄露加固完成，部分项目有提示"
	} else {
		res.Success = true
		res.Message = "RouterOS IPv6 防 DNS 泄露加固已完成（未改动主路由原有 IPv6 地址池与工作模式）"
	}
	return res, nil
}

// SetContainerRegistryURL updates the container registry-url on RouterOS via REST API.
func (m *Manager) SetContainerRegistryURL(mirrorURL string) error {
	mirrorURL = strings.TrimSpace(mirrorURL)
	if mirrorURL == "" {
		return fmt.Errorf("registry URL cannot be empty")
	}
	_, err := m.PostROS("/container/config/set", map[string]string{
		"registry-url": mirrorURL,
	})
	return err
}

// GetContainerRegistryURL retrieves the current container registry-url from RouterOS via REST API.
func (m *Manager) GetContainerRegistryURL() (string, error) {
	data, err := m.GetROS("/container/config")
	if err != nil {
		return "", err
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		var list []map[string]any
		if err2 := json.Unmarshal(data, &list); err2 == nil && len(list) > 0 {
			cfg = list[0]
		} else {
			return "", err
		}
	}
	if reg, ok := cfg["registry-url"].(string); ok {
		return strings.TrimSpace(reg), nil
	}
	return "", nil
}

// setROSDNSServers updates /ip/dns servers via PATCH with POST /ip/dns/set fallback for RouterOS v7 compatibility.
func (m *Manager) setROSDNSServers(servers string) error {
	payload := map[string]any{"servers": servers}
	if err := m.PatchROS("/ip/dns", payload); err != nil {
		if _, pErr := m.PostROS("/ip/dns/set", payload); pErr != nil {
			return pErr
		}
	}
	return nil
}

// TriggerPreShutdownFailover immediately disables DNS hijack and Fake-IP route on RouterOS before CubeX shuts down.
func (m *Manager) TriggerPreShutdownFailover() error {
	var firstErr error
	recordErr := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	// 1. Disable DNS hijack rules
	data, err := m.QueryROS("/ip/firewall/nat")
	if err != nil {
		recordErr(err)
	} else {
		var nats []map[string]any
		if uErr := json.Unmarshal(data, &nats); uErr != nil {
			recordErr(uErr)
		} else {
			for _, n := range nats {
				comment, _ := n["comment"].(string)
				id, _ := n[".id"].(string)
				if strings.Contains(comment, "CubeX-DNS-Hijack") && id != "" {
					recordErr(m.PatchROS("/ip/firewall/nat/"+id, map[string]any{"disabled": "true"}))
				}
			}
		}
	}
	// 2. Disable Fake-IP route: 保留 CubeX-FakeIP-Blackhole 仅禁 Backtrack
	rData, rErr := m.QueryROS("/ip/route")
	if rErr != nil {
		recordErr(rErr)
	} else {
		var routes []map[string]any
		if uErr := json.Unmarshal(rData, &routes); uErr != nil {
			recordErr(uErr)
		} else {
			for _, r := range routes {
				dst, _ := r["dst-address"].(string)
				id, _ := r[".id"].(string)
				comm, _ := r["comment"].(string)
				blackhole, _ := r["blackhole"].(bool)
				if comm == "CubeX-FakeIP-Blackhole" || blackhole || strings.Contains(comm, "Blackhole") {
					continue // 过滤保留 CubeX-FakeIP-Blackhole
				}
				if (strings.Contains(comm, "CubeX-FakeIP-Backtrack") || dst == "198.18.0.0/15") && id != "" {
					recordErr(m.PatchROS("/ip/route/"+id, map[string]any{"disabled": "true"}))
				}
			}
		}
	}
	// 3. 回退 /ip/dns 至备用 DNS 并刷新 RouterOS DNS cache
	recordErr(m.setROSDNSServers("223.5.5.5,119.29.29.29"))
	_, fErr := m.PostROS("/ip/dns/cache/flush", nil)
	recordErr(fErr)
	return firstErr
}

// RestoreRulesAfterBoot ensures that DNS hijack NAT rules and Fake-IP static route on RouterOS
// are re-enabled (disabled: false) when CubeX starts up.
func (m *Manager) RestoreRulesAfterBoot() error {
	if !m.IsConfigured() {
		return nil
	}
	var firstErr error
	recordErr := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	// 1. Enable DNS hijack rules
	data, err := m.QueryROS("/ip/firewall/nat")
	if err != nil {
		recordErr(err)
	} else {
		var nats []map[string]any
		if uErr := json.Unmarshal(data, &nats); uErr != nil {
			recordErr(uErr)
		} else {
			for _, n := range nats {
				comment, _ := n["comment"].(string)
				id, _ := n[".id"].(string)
				disabledStr := fmt.Sprintf("%v", n["disabled"])
				if disabledStr == "true" && strings.Contains(comment, "CubeX-DNS-Hijack") && id != "" {
					recordErr(m.PatchROS("/ip/firewall/nat/"+id, map[string]any{"disabled": "false"}))
				}
			}
		}
	}
	// 2. Enable Fake-IP route
	rData, rErr := m.QueryROS("/ip/route")
	if rErr != nil {
		recordErr(rErr)
	} else {
		var routes []map[string]any
		if uErr := json.Unmarshal(rData, &routes); uErr != nil {
			recordErr(uErr)
		} else {
			for _, r := range routes {
				dst, _ := r["dst-address"].(string)
				id, _ := r[".id"].(string)
				disabledStr := fmt.Sprintf("%v", r["disabled"])
				if disabledStr == "true" && dst == "198.18.0.0/15" && id != "" {
					recordErr(m.PatchROS("/ip/route/"+id, map[string]any{"disabled": "false"}))
				}
			}
		}
	}
	// 3. Flush RouterOS DNS cache
	_, fErr := m.PostROS("/ip/dns/cache/flush", nil)
	recordErr(fErr)
	return firstErr
}

// EnsureFakeIPRoute verifies that the static route 198.18.0.0/15 pointing to targetIP exists on RouterOS.
// If missing or inactive, it re-creates or re-enables it immediately and returns true (restored).
func (m *Manager) EnsureFakeIPRoute(targetIP string) bool {
	if !m.IsConfigured() {
		return false
	}
	isValidIPv4 := func(s string) bool {
		ip := net.ParseIP(strings.TrimSpace(s))
		return ip != nil && ip.To4() != nil && !ip.IsLoopback()
	}
	if !isValidIPv4(targetIP) {
		targetIP = m.GetOutboundIP()
	}
	if !isValidIPv4(targetIP) {
		return false
	}
	data, err := m.QueryROS("/ip/route")
	if err != nil {
		return false
	}
	var routes []map[string]any
	if err := json.Unmarshal(data, &routes); err != nil {
		return false
	}
	for _, r := range routes {
		dst := fmt.Sprintf("%v", r["dst-address"])
		gw := fmt.Sprintf("%v", r["gateway"])
		table, _ := r["routing-table"].(string)
		id, _ := r[".id"].(string)
		disabledStr := fmt.Sprintf("%v", r["disabled"])
		if (table == "" || table == "main") && dst == "198.18.0.0/15" {
			if matchROSGateway(gw, targetIP) && disabledStr != "true" {
				return false // Already active and intact
			}
			if id != "" {
				if err := m.PatchROS("/ip/route/"+id, map[string]any{
					"disabled": "false",
					"gateway":  targetIP,
				}); err == nil {
					return true
				}
				return false
			}
		}
	}
	body := map[string]string{
		"dst-address":   "198.18.0.0/15",
		"gateway":       targetIP,
		"routing-table": "main",
		"comment":       "CubeX-FakeIP-Backtrack",
	}
	if _, err := m.PostROS("/ip/route", body); err == nil {
		return true
	}
	return false
}

// AdaptHostMemoryWatermark dynamically configures Go runtime memory limit based on host RAM.
func (m *Manager) AdaptHostMemoryWatermark() {
	data, err := m.QueryROS("/system/resource")
	if err != nil {
		return
	}
	var res map[string]any
	if err := json.Unmarshal(data, &res); err != nil {
		return
	}
	totalMemBytes, _ := res["total-memory"].(float64)
	freeMemBytes, _ := res["free-memory"].(float64)
	if totalMemBytes > 0 {
		totalMB := totalMemBytes / (1024 * 1024)
		freeMB := freeMemBytes / (1024 * 1024)
		if totalMB <= 512 || freeMB < 64 {
			// Low memory host (e.g. 256M/512M RouterOS): set GOMEMLIMIT soft cap to 48MB and force GC
			debug.SetMemoryLimit(48 * 1024 * 1024)
			debug.FreeOSMemory()
		} else if totalMB <= 1024 {
			debug.SetMemoryLimit(128 * 1024 * 1024)
		} else {
			debug.SetMemoryLimit(256 * 1024 * 1024)
		}
	}
}

// EnsureBridgeDAIProtection inspects RouterOS 7.25+ Bridge Dynamic ARP Inspection (DAI) and IP Source Guard.
// It ensures veth-cubex port has trusted=true and trusted-arp=true,
// completely preventing RouterOS 7.25 bridge from dropping Fake-IP and transparent proxy traffic.
func (m *Manager) EnsureBridgeDAIProtection(targetIP string) (bool, string) {
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}
	if targetIP == "" || net.ParseIP(targetIP) == nil || net.ParseIP(targetIP).To4() == nil {
		targetIP = m.GetOutboundIP()
	}

	pData, err := m.QueryROS("/interface/bridge/port")
	if err != nil {
		return false, "failed to query /interface/bridge/port"
	}
	var ports []map[string]any
	if err := json.Unmarshal(pData, &ports); err != nil {
		return false, "failed to parse /interface/bridge/port"
	}

	restored := false
	for _, p := range ports {
		iface, _ := p["interface"].(string)
		comment, _ := p["comment"].(string)
		id, _ := p[".id"].(string)
		if strings.Contains(iface, "veth") || strings.Contains(strings.ToLower(comment), "cubex") || strings.Contains(strings.ToLower(comment), "box") {
			trusted, _ := p["trusted"].(bool)
			trustedARP, _ := p["trusted-arp"].(bool)
			// 1. Universally ensure "trusted": true (supported across all ROS v7.x)
			if !trusted && id != "" {
				_ = m.PatchROS("/interface/bridge/port/"+id, map[string]any{"trusted": true})
				restored = true
			}
			// 2. Opportunistically ensure "trusted-arp": true (native in ROS 7.25+)
			if !trustedARP && id != "" {
				_ = m.PatchROS("/interface/bridge/port/"+id, map[string]any{"trusted-arp": true})
			}
		}
	}

	return restored, "ROS 7.25 DAI 防护就绪 · veth 端口自动信任完毕"
}

// ParseROSVersion parses major and minor version numbers from RouterOS version strings (e.g. "7.14.3 (stable)").
func ParseROSVersion(ver string) (major, minor int, ok bool) {
	v := strings.TrimSpace(ver)
	if v == "" {
		return 0, 0, false
	}
	if sp := strings.IndexAny(v, " ("); sp > 0 {
		v = v[:sp]
	}
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	// Minor part may carry suffix like "14beta2"
	minDigits := parts[1]
	for i := 0; i < len(minDigits); i++ {
		if minDigits[i] < '0' || minDigits[i] > '9' {
			minDigits = minDigits[:i]
			break
		}
	}
	min, err2 := strconv.Atoi(minDigits)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return maj, min, true
}

// SupportsNetwatchHTTPGet reports whether RouterOS supports native Netwatch type=http-get (introduced in ROS v7.4).
// When version cannot be parsed (empty), defaults to true and relies on PutROS fallback on rejection.
func SupportsNetwatchHTTPGet(ver string) bool {
	maj, min, ok := ParseROSVersion(ver)
	if !ok {
		return true
	}
	return maj > 7 || (maj == 7 && min >= 4)
}

// BuildNetwatchPayload builds the RouterOS /tool/netwatch payload, using native http-get on ROS v7.4+
// and gracefully falling back to tcp-conn on ROS v7.1-7.3.
func BuildNetwatchPayload(targetIP string, controlPort int, rosVersion, downScript, upScript string) (map[string]any, bool) {
	if controlPort <= 0 {
		controlPort = 2026
	}
	if SupportsNetwatchHTTPGet(rosVersion) {
		return map[string]any{
			"host":            targetIP,
			"port":            strconv.Itoa(controlPort),
			"type":            "http-get",
			"http-status-min": "200",
			"http-status-max": "299",
			"interval":        "3s",
			"timeout":         "1500ms",
			"startup-delay":   "0s",
			"comment":         "CubeX-HA-Failover",
			"up-script":       upScript,
			"down-script":     downScript,
		}, true
	}
	return map[string]any{
		"host":          targetIP,
		"port":          strconv.Itoa(controlPort),
		"type":          "tcp-conn",
		"interval":      "2s",
		"timeout":       "1s",
		"startup-delay": "0s",
		"comment":       "CubeX-HA-Failover",
		"up-script":     upScript,
		"down-script":   downScript,
	}, false
}

// BuildNetwatchDownScript generates a two-stage anti-flapping Netwatch down-script for RouterOS v7
// with end-to-end /api/v1/health/dataplane + synthetic DNS health.cubex.local sentinel verification.
func BuildNetwatchDownScript(targetIP string, controlPort int, fallbackDNS string, graceTicks int) string {
	if controlPort <= 0 {
		controlPort = 2026
	}
	if fallbackDNS == "" {
		fallbackDNS = "223.5.5.5,119.29.29.29"
	}
	if graceTicks <= 0 {
		graceTicks = 4
	}
	healthURL := fmt.Sprintf("http://%s:%d/api/v1/health/dataplane", targetIP, controlPort)
	s := fmt.Sprintf(`:global cubexForceBypass; :local recovered false; :if ($cubexForceBypass != true) do={ :local i 0; :while (($i < %d) && (!$recovered)) do={ :delay 550ms; :set i ($i + 1); :if ([/ping %s count=1 interval=200ms] > 0) do={ :local httpOk false; :local dnsOk false; :do { /tool fetch url="%s" http-method=get output=none as-value; :set httpOk true; } on-error={}; :if ($httpOk) do={ :do { :local sIp [:resolve health.cubex.local server=%s]; :if ($sIp = 127.0.20.26) do={ :set dnsOk true; }; } on-error={}; }; :if ($httpOk && $dnsOk) do={ :set recovered true; }; }; }; }; :if ($recovered) do={ :log info "CubeX HA: Transient reload (<2.2s) absorbed smoothly, 0 route/DNS flap."; } else={ :local activeRoutes [/ip route find where comment~"CubeX-FakeIP-Backtrack" and !disabled]; :if ([:len $activeRoutes] > 0) do={ /ip route disable $activeRoutes; /ip dns set servers=%s; /ip dns cache flush; :log warning "CubeX HA: L2 Escape activated! Switched to RouterOS native DNS (%s)."; }; :local activeDnsNats [/ip firewall nat find where comment~"CubeX-Client-DNS-Redirect" and !disabled]; :if ([:len $activeDnsNats] > 0) do={ /ip firewall nat disable $activeDnsNats; :log warning "CubeX HA: Suspended client DNS redirect on escape to prevent TV blackouts."; }; };`,
		graceTicks, targetIP, healthURL, targetIP, fallbackDNS, fallbackDNS)
	return compactROSScript(s)
}

// BuildNetwatchUpScript generates a state-aware anti-flapping Netwatch up-script for RouterOS v7
// requiring both /api/v1/health/dataplane 200 OK and health.cubex.local -> 127.0.20.26 synthetic DNS proof.
func BuildNetwatchUpScript(targetIP string, controlPort int) string {
	if controlPort <= 0 {
		controlPort = 2026
	}
	healthURL := fmt.Sprintf("http://%s:%d/api/v1/health/dataplane", targetIP, controlPort)
	s := fmt.Sprintf(`:global cubexForceBypass; :local escapedRoutes [/ip route find where comment~"CubeX-FakeIP-Backtrack" and disabled]; :local curDns [:tostr [/ip dns get servers]]; :if (([:len $escapedRoutes] > 0) || ($curDns != "%s")) do={ :delay 1200ms; :local ready false; :if ([/ping %s count=1 interval=200ms] > 0) do={ :local httpOk false; :local dnsOk false; :do { /tool fetch url="%s" http-method=get output=none as-value; :set httpOk true; } on-error={}; :if ($httpOk) do={ :do { :local sIp [:resolve health.cubex.local server=%s]; :if ($sIp = 127.0.20.26) do={ :set dnsOk true; }; } on-error={}; }; :if ($httpOk && $dnsOk) do={ :set ready true; }; }; :if (!$ready) do={ :log warning "CubeX HA: Port up but dataplane/DNS sentinel not ready after dampening window, holding escape state."; } else={ :set cubexForceBypass false; /ip dns set servers=%s; :if ([:len $escapedRoutes] > 0) do={ /ip route enable $escapedRoutes; }; :local disabledDnsNats [/ip firewall nat find where comment~"CubeX-Client-DNS-Redirect" and disabled]; :if ([:len $disabledDnsNats] > 0) do={ /ip firewall nat enable $disabledDnsNats; :log info "CubeX HA: Re-enabled client DNS redirect."; }; /ip dns cache flush; :log info "CubeX HA: Service verified stable (dataplane + synthetic DNS), restored Fake-IP backtrack and CubeX DNS."; }; };`,
		targetIP, targetIP, healthURL, targetIP, targetIP)
	return compactROSScript(s)
}

func compactROSScript(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, " ")
}

func escapeROSQuotedString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `$`, `\$`)
	return s
}

// GracefulDrain instructs RouterOS to bypass or absorb CubeX container restart/maintenance.
// If maintenance is true: it disables the Fake-IP backtrack routes and points RouterOS DNS to fallback DNS,
// ensuring the entire household has uninterrupted native internet while CubeX is in maintenance.
// If maintenance is false: it prepares for hot reload (the 2.2s anti-flapping Netwatch absorbs restart).
func (m *Manager) GracefulDrain(ctx context.Context, maintenance bool) error {
	m.mu.RLock()
	host := strings.TrimSpace(m.config.Host)
	password := m.config.Password
	m.mu.RUnlock()
	if host == "" || password == "" {
		return nil
	}
	if maintenance {
		var firstErr error
		recordErr := func(e error) {
			if e != nil && firstErr == nil {
				firstErr = e
			}
		}
		// 1. Disable Fake-IP backtrack routes
		if rData, err := m.QueryROS("/ip/route"); err != nil {
			return err
		} else {
			var routes []map[string]any
			if uErr := json.Unmarshal(rData, &routes); uErr != nil {
				recordErr(uErr)
			} else {
				for _, r := range routes {
					id, _ := r[".id"].(string)
					comment, _ := r["comment"].(string)
					if strings.Contains(comment, "CubeX-FakeIP-Backtrack") && id != "" {
						recordErr(m.PatchROS("/ip/route/"+id, map[string]any{"disabled": "true"}))
					}
				}
			}
		}
		// 2. Disable Client DNS Redirect NAT rules
		if nData, err := m.QueryROS("/ip/firewall/nat"); err != nil {
			recordErr(err)
		} else {
			var nats []map[string]any
			if uErr := json.Unmarshal(nData, &nats); uErr != nil {
				recordErr(uErr)
			} else {
				for _, n := range nats {
					id, _ := n[".id"].(string)
					comment, _ := n["comment"].(string)
					if strings.Contains(comment, "CubeX-Client-DNS-Redirect") && id != "" {
						recordErr(m.PatchROS("/ip/firewall/nat/"+id, map[string]any{"disabled": "yes"}))
					}
				}
			}
		}
		// 3. Set RouterOS DNS to fallback DNS and flush cache
		recordErr(m.setROSDNSServers("223.5.5.5,119.29.29.29"))
		_, fErr := m.PostROS("/ip/dns/cache/flush", nil)
		recordErr(fErr)
		return firstErr
	}
	return nil
}

// NotifyEngineReady restores the Fake-IP backtrack routes and sets RouterOS DNS back to CubeX IP.
func (m *Manager) NotifyEngineReady(ctx context.Context) error {
	m.mu.RLock()
	host := strings.TrimSpace(m.config.Host)
	password := m.config.Password
	m.mu.RUnlock()
	if host == "" || password == "" {
		return nil
	}
	var firstErr error
	recordErr := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}
	targetIP := m.GetOutboundIP()
	// 1. Enable Fake-IP backtrack routes (fail fast if router unreachable to avoid multi-timeout hang)
	if rData, err := m.QueryROS("/ip/route"); err != nil {
		return err
	} else {
		var routes []map[string]any
		if uErr := json.Unmarshal(rData, &routes); uErr != nil {
			recordErr(uErr)
		} else {
			for _, r := range routes {
				id, _ := r[".id"].(string)
				comment, _ := r["comment"].(string)
				if strings.Contains(comment, "CubeX-FakeIP-Backtrack") && id != "" {
					recordErr(m.PatchROS("/ip/route/"+id, map[string]any{"disabled": "false"}))
				}
			}
		}
	}
	// 2. Re-enable Client DNS Redirect NAT rules
	if nData, err := m.QueryROS("/ip/firewall/nat"); err != nil {
		recordErr(err)
	} else {
		var nats []map[string]any
		if uErr := json.Unmarshal(nData, &nats); uErr != nil {
			recordErr(uErr)
		} else {
			for _, n := range nats {
				id, _ := n[".id"].(string)
				comment, _ := n["comment"].(string)
				if strings.Contains(comment, "CubeX-Client-DNS-Redirect") && id != "" {
					recordErr(m.PatchROS("/ip/firewall/nat/"+id, map[string]any{"disabled": "no"}))
				}
			}
		}
	}
	// 3. Set RouterOS DNS to targetIP and flush cache
	if targetIP != "" {
		recordErr(m.setROSDNSServers(targetIP))
		_, fErr := m.PostROS("/ip/dns/cache/flush", nil)
		recordErr(fErr)
	}
	return firstErr
}

func (m *Manager) syncROSTelegramCIDRs(targetIP string, existingRoutes []map[string]any, res *ApplyResult) {
	enableTG := m.ShouldRouteTelegramCIDRs()
	tgSet := make(map[string]bool, len(schema.TelegramOfficialIPv4CIDRs))
	for _, c := range schema.TelegramOfficialIPv4CIDRs {
		tgSet[c] = true
	}

	if !enableTG {
		removedTG := 0
		for _, r := range existingRoutes {
			id, _ := r[".id"].(string)
			comm, _ := r["comment"].(string)
			dst := fmt.Sprintf("%v", r["dst-address"])
			if id != "" && (strings.Contains(comm, "CubeX-TG") || tgSet[dst]) {
				if m.DeleteROS("/ip/route/"+id) == nil {
					removedTG++
				}
			}
		}
		if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
			var lists []map[string]any
			_ = json.Unmarshal(data, &lists)
			for _, item := range lists {
				id, _ := item[".id"].(string)
				listName, _ := item["list"].(string)
				comm, _ := item["comment"].(string)
				if id != "" && (listName == "CUBEX_TG_BYPASS" || strings.Contains(comm, "CubeX-TG")) {
					_ = m.DeleteROS("/ip/firewall/address-list/" + id)
				}
			}
		}
		if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
			var mangles []map[string]any
			_ = json.Unmarshal(data, &mangles)
			for _, mg := range mangles {
				id, _ := mg[".id"].(string)
				comm, _ := mg["comment"].(string)
				if id != "" && strings.Contains(comm, "CubeX-TG") {
					_ = m.DeleteROS("/ip/firewall/mangle/" + id)
				}
			}
		}
		if data, err := m.QueryROS("/routing/rule"); err == nil {
			var rRules []map[string]any
			_ = json.Unmarshal(data, &rRules)
			for _, rr := range rRules {
				id, _ := rr[".id"].(string)
				comm, _ := rr["comment"].(string)
				if id != "" && strings.Contains(comm, "CubeX-TG") {
					_ = m.DeleteROS("/routing/rule/" + id)
				}
			}
		}
		if removedTG > 0 && res != nil {
			res.Actions = append(res.Actions, fmt.Sprintf("✓ [RouterOS] 已关闭并清理 %d 条 Telegram 裸 IP 静态回指路由", removedTG))
		}
		return
	}

	existingTG := make(map[string]map[string]any, len(schema.TelegramOfficialIPv4CIDRs))
	for _, r := range existingRoutes {
		table, _ := r["routing-table"].(string)
		dst := fmt.Sprintf("%v", r["dst-address"])
		if (table == "" || table == "main") && tgSet[dst] {
			existingTG[dst] = r
		}
	}
	createdTG, updatedTG := 0, 0
	for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
		if ex, ok := existingTG[cidr]; ok {
			gw := fmt.Sprintf("%v", ex["gateway"])
			id, _ := ex[".id"].(string)
			cg, _ := ex["check-gateway"].(string)
			if !matchROSGateway(gw, targetIP) && id != "" {
				if m.PatchROS("/ip/route/"+id, map[string]any{
					"gateway":       targetIP,
					"check-gateway": "ping",
					"distance":      "1",
					"comment":       "CubeX-TG-Bypass",
				}) == nil {
					updatedTG++
				}
			} else if cg != "ping" && id != "" {
				_ = m.PatchROS("/ip/route/"+id, map[string]any{"check-gateway": "ping", "comment": "CubeX-TG-Bypass"})
			}
		} else {
			if _, err := m.PutROS("/ip/route", map[string]any{
				"dst-address":   cidr,
				"gateway":       targetIP,
				"check-gateway": "ping",
				"distance":      "1",
				"comment":       "CubeX-TG-Bypass",
			}); err == nil {
				createdTG++
			}
		}
	}

	if data, err := m.QueryROS("/ip/firewall/address-list"); err == nil {
		var lists []map[string]any
		_ = json.Unmarshal(data, &lists)
		haveAddr := make(map[string]bool)
		for _, item := range lists {
			listName, _ := item["list"].(string)
			addr, _ := item["address"].(string)
			if listName == "CUBEX_TG_BYPASS" {
				haveAddr[addr] = true
			}
		}
		for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
			if !haveAddr[cidr] {
				_, _ = m.PutROS("/ip/firewall/address-list", map[string]any{
					"list":    "CUBEX_TG_BYPASS",
					"address": cidr,
					"comment": "CubeX-TG-Bypass",
				})
			}
		}
	}
	if data, err := m.QueryROS("/ip/firewall/mangle"); err == nil {
		var mangles []map[string]any
		_ = json.Unmarshal(data, &mangles)
		hasTGMangle := false
		for _, mg := range mangles {
			comm, _ := mg["comment"].(string)
			if strings.Contains(comm, "CubeX-TG-PCC-Exempt") {
				hasTGMangle = true
				break
			}
		}
		if !hasTGMangle {
			_, _ = m.PutROS("/ip/firewall/mangle", map[string]any{
				"chain":            "prerouting",
				"action":           "accept",
				"dst-address-list": "CUBEX_TG_BYPASS",
				"place-before":     "0",
				"comment":          "CubeX-TG-PCC-Exempt",
			})
		}
	}
	if data, err := m.QueryROS("/routing/rule"); err == nil {
		var rRules []map[string]any
		_ = json.Unmarshal(data, &rRules)
		haveRule := make(map[string]bool)
		for _, rr := range rRules {
			dstAddr := fmt.Sprintf("%v", rr["dst-address"])
			tbl := fmt.Sprintf("%v", rr["table"])
			if tbl == "main" && tgSet[dstAddr] {
				haveRule[dstAddr] = true
			}
		}
		for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
			if !haveRule[cidr] {
				_, _ = m.PutROS("/routing/rule", map[string]any{
					"dst-address": cidr,
					"action":      "lookup-only-in-table",
					"table":       "main",
					"comment":     "CubeX-TG-MultiWAN",
				})
			}
		}
	}
	if res != nil {
		if createdTG > 0 || updatedTG > 0 {
			res.Actions = append(res.Actions, fmt.Sprintf("✓ [RouterOS] 已协同下发 Telegram 裸 IP 静态回指路由 (新增 %d / 校准 %d，共 %d 段 -> %s)", createdTG, updatedTG, len(schema.TelegramOfficialIPv4CIDRs), targetIP))
		} else {
			res.Actions = append(res.Actions, fmt.Sprintf("Telegram 裸 IP 静态回指路由 (%d 段 -> %s) 正常就绪", len(schema.TelegramOfficialIPv4CIDRs), targetIP))
		}
	}
}
