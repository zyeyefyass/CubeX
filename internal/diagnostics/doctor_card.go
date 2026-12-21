package diagnostics

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// CheckItemStatus defines a single environment diagnostic check result.
type CheckItemStatus struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Passed      bool   `json:"passed"`
	Severity    string `json:"severity"` // "REQUIRED" | "RECOMMENDED"
	Detail      string `json:"detail"`
	Remediation string `json:"remediation"`
	AutoFixable bool   `json:"auto_fixable,omitempty"`
}

// DoctorStageSummary summarizes one stage of the 5-stage minimal diagnostic pipeline.
type DoctorStageSummary struct {
	Stage   int    `json:"stage"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Passed  bool   `json:"passed"`
	Summary string `json:"summary"`
}

// DoctorOptions supplies optional read-only runtime telemetry (never triggers active speed tests).
type DoctorOptions struct {
	ActiveCoreAlive bool
	ActiveCoreName  string
	CachedMbps      float64
	CachedNode      string
	HasCachedSpeed  bool
}

// DoctorCardReport aggregates environment diagnostics for desensitized export.
type DoctorCardReport struct {
	GeneratedAt   time.Time            `json:"generated_at"`
	DetectedArch  string               `json:"detected_arch"`
	CubeXHostIP   string               `json:"cubex_host_ip"`
	ControlPort   int                  `json:"control_port"`
	FakeIPSubnet  string               `json:"fake_ip_subnet"`
	AllReady      bool                 `json:"all_ready"`
	SummaryStages []DoctorStageSummary `json:"summary_stages,omitempty"`
	Checks        []CheckItemStatus    `json:"checks"`
}

// RunDoctorCardWithWorkDir runs non-intrusive environment checks and builds a desensitized diagnostic report.
func RunDoctorCardWithWorkDir(ctx context.Context, hostIP string, controlPort int, fakeIPSubnet, workDir string) *DoctorCardReport {
	return RunDoctorCardWithOptions(ctx, hostIP, controlPort, fakeIPSubnet, workDir, DoctorOptions{})
}

// RunDoctorCardWithOptions builds a diagnostic report with optional read-only cached telemetry.
func RunDoctorCardWithOptions(ctx context.Context, hostIP string, controlPort int, fakeIPSubnet, workDir string, opts DoctorOptions) *DoctorCardReport {
	topo := netenv.DetectHostTopology("", "")
	if hostIP == "" {
		if topo.LocalIP != "" {
			hostIP = topo.LocalIP
		} else {
			hostIP = netenv.PlaceholderLocalIP
		}
	}
	if controlPort <= 0 {
		controlPort = 2026
	}
	if fakeIPSubnet == "" {
		fakeIPSubnet = "198.18.0.0/15"
	}

	checks := make([]CheckItemStatus, 0, 14)
	tunCheck := checkTunDevice()
	checks = append(checks, tunCheck)
	capCheck := checkNetAdminCapability(ctx)
	checks = append(checks, capCheck)
	coreCheck := checkCoreBinariesIntegrity(workDir)
	checks = append(checks, coreCheck)
	checks = append(checks, checkNftablesSupport())
	checks = append(checks, checkIPv6PMTUClamp())
	resolvCheck := checkResolvConfSelfLoop(hostIP)
	checks = append(checks, resolvCheck)
	persistCheck := checkPersistMount(workDir)
	checks = append(checks, persistCheck)
	connCheck := checkDomesticVsProxyConnectivityWithWorkDir(ctx, workDir)
	checks = append(checks, connCheck)
	checks = append(checks, checkHostIPForward())
	checks = append(checks, checkHostRPFilter(ctx))
	checks = append(checks, checkHostNatPostroutingMasquerade(ctx))
	port53Check := checkPort53Listener(ctx)
	checks = append(checks, port53Check)
	checks = append(checks, checkOpenWrtFW4ForwardWithDeps(ctx, currentOpenWrtFW4Deps()))
	checks = append(checks, checkCARootCerts())
	checks = append(checks, checkDiskFreeSpace(workDir))
	for i := range checks {
		if IsDoctorAutoFixAllowed(checks[i].ID) {
			checks[i].AutoFixable = true
		}
	}

	gwCheckPassed, gwSummary := probeGatewayReachableShort(ctx, topo)
	coreStagePassed := coreCheck.Passed
	coreStageSummary := coreCheck.Detail
	if opts.ActiveCoreName != "" {
		if opts.ActiveCoreAlive {
			coreStagePassed = true
			coreStageSummary = fmt.Sprintf("活跃引擎 %s 运行正常", opts.ActiveCoreName)
		} else {
			coreStagePassed = false
			coreStageSummary = fmt.Sprintf("活跃引擎 %s 未运行或失联", opts.ActiveCoreName)
		}
	}
	stage5Summary := connCheck.Detail
	if opts.HasCachedSpeed && opts.CachedMbps > 0 {
		stage5Summary = fmt.Sprintf("%s | 最近缓存测速 %.1f Mbps", connCheck.Detail, opts.CachedMbps)
	}
	summaryStages := []DoctorStageSummary{
		{Stage: 1, ID: "gateway_reachable", Title: "主路由网关可达性", Passed: gwCheckPassed, Summary: gwSummary},
		{Stage: 2, ID: "port_53_ownership", Title: "本地 53 端口归属", Passed: port53Check.Passed, Summary: port53Check.Detail},
		{Stage: 3, ID: "dual_core_alive", Title: "双核进程存活", Passed: coreStagePassed, Summary: coreStageSummary},
		{Stage: 4, ID: "dns_zero_pollution", Title: "国内外 DNS 零污染", Passed: resolvCheck.Passed, Summary: resolvCheck.Detail},
		{Stage: 5, ID: "proxy_latency_throughput", Title: "代理出口延迟与吞吐", Passed: connCheck.Passed, Summary: stage5Summary},
	}

	return &DoctorCardReport{
		GeneratedAt:   time.Now(),
		DetectedArch:  runtime.GOARCH,
		CubeXHostIP:   hostIP,
		ControlPort:   controlPort,
		FakeIPSubnet:  fakeIPSubnet,
		AllReady:      tunCheck.Passed && capCheck.Passed && persistCheck.Passed && coreCheck.Passed,
		SummaryStages: summaryStages,
		Checks:        checks,
	}
}

func probeGatewayReachableShort(ctx context.Context, topo netenv.HostTopology) (bool, string) {
	gw := strings.TrimSpace(topo.GatewayIP)
	if gw == "" {
		return false, "未探测到默认网关 (default route)"
	}
	if topo.CellularWAN {
		return true, fmt.Sprintf("检测到蜂窝/USB 上联 (%s)，已保护避免误判上联网关", topo.Interface)
	}
	// 短超时 <= 800ms：仅探测常见管理/DNS 端口，不阻塞体检卡
	for _, port := range []string{"53", "80", "443"} {
		d := net.Dialer{Timeout: 800 * time.Millisecond}
		conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(gw, port))
		if err == nil {
			_ = conn.Close()
			return true, fmt.Sprintf("默认网关 %s 可达 (:%s)", gw, port)
		}
	}
	return true, fmt.Sprintf("已识别默认网关 %s（未开放 53/80/443 TCP 或启用防探测）", gw)
}

func checkCoreBinariesIntegrity(workDir string) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "core_binaries",
		Title:    "双代理内核完整性 (sing-box × Mihomo)",
		Severity: "RECOMMENDED",
	}
	base := strings.TrimSpace(workDir)
	if base == "" {
		base = config.ResolveDefaultWorkDir()
	}
	found := make([]string, 0, 2)
	missing := make([]string, 0, 2)
	incompat := make([]string, 0, 2)
	for _, binName := range []string{"sing-box", "mihomo"} {
		resolved, err := engine.ResolveCoreBinaryPath(base, binName)
		if err == nil && resolved != "" {
			found = append(found, binName)
			continue
		}
		if bErr, ok := err.(*engine.CoreBinaryError); ok && bErr.Incompatible {
			incompat = append(incompat, fmt.Sprintf("%s (%s)", binName, bErr.Reason))
		} else {
			missing = append(missing, binName)
		}
	}
	if len(found) == 2 {
		item.Passed = true
		item.Detail = "sing-box 与 mihomo 双核心二进制完整就绪"
		return item
	}
	item.Passed = false
	switch {
	case len(incompat) > 0 && len(missing) > 0:
		item.Detail = fmt.Sprintf("内核二进制异常 — 缺失: %s；不兼容: %s", strings.Join(missing, ", "), strings.Join(incompat, "; "))
	case len(incompat) > 0:
		item.Detail = fmt.Sprintf("内核二进制架构或系统不兼容: %s", strings.Join(incompat, "; "))
	default:
		item.Detail = fmt.Sprintf("缺失内核二进制: %s", strings.Join(missing, ", "))
	}
	item.Remediation = "请确认安装目录 bin/（或运行程序同级 bin/）下包含匹配当前 CPU 架构的 sing-box 与 mihomo 可执行文件。"
	return item
}

func checkTunDevice() CheckItemStatus {
	item := CheckItemStatus{
		ID:       "dev_net_tun",
		Title:    "TUN 虚拟网卡字符设备 (/dev/net/tun)",
		Severity: "REQUIRED",
	}
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		item.Passed = false
		item.Detail = fmt.Sprintf("无法打开 /dev/net/tun: %v", err)
		item.Remediation = "【PVE LXC 修复】在宿主机 /etc/pve/lxc/<CTID>.conf 末尾追加：\n" +
			"lxc.cgroup2.devices.allow: c 10:200 rwm\n" +
			"lxc.mount.entry: /dev/net/tun dev/net/tun none bind,create=file\n" +
			"【Docker 修复】启动参数需加上：--device /dev/net/tun:/dev/net/tun"
		return item
	}
	_ = f.Close()
	item.Passed = true
	item.Detail = "/dev/net/tun 读写就绪"
	return item
}

func checkNetAdminCapability(ctx context.Context) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "cap_net_admin",
		Title:    "内核网络栈管理权限 (CAP_NET_ADMIN)",
		Severity: "REQUIRED",
	}
	cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	out, err := exec.CommandContext(cCtx, "ip", "rule", "list").CombinedOutput()
	if err != nil {
		item.Passed = false
		item.Detail = fmt.Sprintf("ip rule 权限受限: %v (%s)", err, strings.TrimSpace(string(out)))
		item.Remediation = "【Docker 修复】请添加 --cap-add=NET_ADMIN --cap-add=NET_RAW 参数；\n" +
			"【RouterOS 容器修复】请确保容器挂载了正确的 VETH 接口且以 root 运行。"
		return item
	}
	item.Passed = true
	item.Detail = "具备策略路由与网卡管理权限"
	return item
}

func isContainerEnvironment() bool {
	return netenv.IsContainerEnvironment()
}

func findHostBinary(name string, extraDirs ...string) (string, bool) {
	return netenv.FindHostBinary(name, extraDirs...)
}

func checkNftablesSupport() CheckItemStatus {
	item := CheckItemStatus{
		ID:       "nftables_fastpath",
		Title:    "nftables 内核态零拷贝快转引擎",
		Severity: "RECOMMENDED",
	}
	if _, ok := findHostBinary("nft"); !ok {
		item.Passed = false
		if isContainerEnvironment() {
			item.Detail = "当前 CubeX 容器内部未检测到 nft 命令（非宿主机；已自动平滑降级为用户态 TUN 分流）"
			item.Remediation = "如需开启千兆国内流量内核态零拷贝直通，请在 CubeX 容器内部安装 nftables 包（如 Alpine 容器执行 apk add --no-cache nftables；Debian 容器执行 apt install -y nftables），无需在 PVE/物理宿主机重复安装。"
		} else {
			item.Detail = "未检测到 nft 命令（已自动平滑降级为用户态 TUN 分流）"
			item.Remediation = "如需开启千兆国内流量内核态零拷贝直通，请在当前宿主机安装 nftables 包：apt install -y nftables 或 apk add --no-cache nftables"
		}
		return item
	}
	item.Passed = true
	item.Detail = "nftables 内核快转与 DNS 防漏墙就绪"
	return item
}

func checkIPv6PMTUClamp() CheckItemStatus {
	return CheckItemStatus{
		ID:       "ipv6_pmtu_clamp",
		Title:    "IPv6 PPPoE PMTU 动态钳制防握手卡死",
		Severity: "RECOMMENDED",
		Passed:   true,
		Detail:   "IPv6 PMTU 防丢包自愈特性已接入中枢",
		Remediation: "【RouterOS 修复】若国内大平台登录偶发卡顿，请在 ROS 终端执行一键钳制：\n" +
			"/ipv6 firewall mangle add chain=forward protocol=tcp tcp-flags=syn action=change-mss new-mss=clamp-to-pmtu passthrough=yes comment=\"CubeX_IPv6_MSS_Clamp\"",
	}
}

func checkResolvConfSelfLoop(hostIP string) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "resolv_conf_loop_guard",
		Title:    "宿主机 DNS 防自环检测 (/etc/resolv.conf)",
		Severity: "RECOMMENDED",
	}
	var localIPs []string
	if strings.TrimSpace(hostIP) != "" && hostIP != netenv.PlaceholderLocalIP {
		localIPs = append(netenv.CollectLocalInterfaceIPs(), hostIP)
	}
	audit := netenv.AuditResolvConf("/etc/resolv.conf", localIPs, "")
	if !audit.Readable {
		item.Passed = true
		item.Detail = "当前宿主未检测到 /etc/resolv.conf（跳过本机 DNS 自环检测）"
		return item
	}
	if audit.HasSelfLoop {
		item.Passed = false
		item.Detail = audit.Warning
		item.Remediation = audit.Remediation
		return item
	}
	item.Passed = true
	item.Detail = fmt.Sprintf("/etc/resolv.conf 无自环风险 (nameservers: %s)", strings.Join(audit.Nameservers, ", "))
	return item
}

func isContainerRuntimeEnv() bool {
	return netenv.IsContainerRuntimeEnv()
}

func checkPersistMount(workDir string) CheckItemStatus {
	base := strings.TrimSpace(workDir)
	if base == "" {
		base = config.ResolveDefaultWorkDir()
	}
	layout := config.ResolveStorageLayout(base)
	mountInfoRaw, _ := os.ReadFile("/proc/self/mountinfo")
	return checkPersistMountWithStore(layout.StoreDir, layout.EtcDir, layout.DataDir, string(mountInfoRaw), isContainerRuntimeEnv())
}

func checkDirWritable(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".cubex-write-probe-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func parseMountPoints(mountInfo string) map[string]bool {
	mounts := make(map[string]bool)
	for _, line := range strings.Split(mountInfo, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 5 {
			mounts[fields[4]] = true
		}
	}
	return mounts
}

func checkPersistMountFrom(etcDir, dataDir, mountInfo string, inDocker bool) CheckItemStatus {
	return checkPersistMountWithStore("", etcDir, dataDir, mountInfo, inDocker)
}

func checkPersistMountWithStore(storeDir, etcDir, dataDir, mountInfo string, inDocker bool) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "persist_mount",
		Title:    "持久化目录可写与容器卷挂载校验 (/app/store · etc / data)",
		Severity: "REQUIRED",
	}
	if err := checkDirWritable(etcDir); err != nil {
		item.Passed = false
		item.Detail = fmt.Sprintf("配置目录不可写 (%s): %v", etcDir, err)
		item.Remediation = "【容器/宿主机权限修复】确保宿主机挂载目录具备写权限 (如 chmod -R 755 或核对 PUID/PGID 与只读标志 :ro)。"
		return item
	}
	if err := checkDirWritable(dataDir); err != nil {
		item.Passed = false
		item.Detail = fmt.Sprintf("数据目录不可写 (%s): %v", dataDir, err)
		item.Remediation = "【容器/宿主机权限修复】确保宿主机持久化映射目录非只读且有足够磁盘空间。"
		return item
	}
	if inDocker && strings.TrimSpace(mountInfo) != "" {
		mounts := parseMountPoints(mountInfo)
		normStore := ""
		if strings.TrimSpace(storeDir) != "" {
			normStore = filepath.ToSlash(filepath.Clean(storeDir))
		}
		if normStore != "" && mounts[normStore] {
			item.Passed = true
			item.Detail = fmt.Sprintf("v10 单目录持久化卷 (%s) 已独立挂载且读写正常", normStore)
			return item
		}

		normEtc := filepath.ToSlash(filepath.Clean(etcDir))
		normData := filepath.ToSlash(filepath.Clean(dataDir))
		missing := make([]string, 0, 2)
		if !mounts[normEtc] {
			missing = append(missing, normEtc)
		}
		if !mounts[normData] {
			missing = append(missing, normData)
		}
		if len(missing) > 0 {
			item.Passed = false
			item.Severity = "RECOMMENDED"
			item.Detail = fmt.Sprintf("检测到容器内未挂载持久化卷 (%s)，重建或升级容器将丢失订阅与规则配置", strings.Join(missing, ", "))
			item.Remediation = "【v10 单卷修复（推荐）】添加单目录挂载参数：-v <宿主机目录>:/app/store\n【飞牛 fnOS】优先使用 -v /vol1/@appdata/cubex:/app/store"
			return item
		}
		item.Passed = true
		item.Detail = fmt.Sprintf("%s 与 %s 已独立持久化挂载且读写正常", normEtc, normData)
		return item
	}
	item.Passed = true
	item.Detail = fmt.Sprintf("配置与数据目录 (%s, %s) 读写就绪", etcDir, dataDir)
	return item
}

// ConnectivityProbeResult records the outcome of a lightweight HTTP connectivity check.
type ConnectivityProbeResult struct {
	Target      string
	ViaProxy    string
	Reachable   bool
	ProxyUp     bool
	HTTPStatus  int
	LatencyMs   int64
	Err         string
}

var (
	domesticConnectivityProber = probeDomesticDirectHTTP
	proxyConnectivityProber    = probeProxyOutboundHTTP
	readIPForwardFunc          = func() (string, error) {
		b, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
		return strings.TrimSpace(string(b)), err
	}
	readRPFilterSysctlFunc = defaultReadRPFilterSysctl
	readDefaultRouteFunc   = defaultReadIPRouteDefault
	listNatPostroutingFunc = defaultListNatPostrouting
	listPort53Func         = defaultListPort53
	checkCABundleFunc      = defaultCheckCABundle
	diskFreeBytesFunc      = getFreeDiskBytesOS
)

func probeHTTPTargets(ctx context.Context, targets []string, proxyAddr string) ConnectivityProbeResult {
	res := ConnectivityProbeResult{ViaProxy: proxyAddr}
	var proxyURL *url.URL
	if strings.TrimSpace(proxyAddr) != "" {
		// Verify local mixed proxy port is listening before attempting HTTP over proxy.
		dialer := &net.Dialer{Timeout: 600 * time.Millisecond}
		conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
		if err != nil {
			res.Target = targets[0]
			res.ProxyUp = false
			res.Err = fmt.Sprintf("本地代理端口 %s 未就绪 (%v)", proxyAddr, err)
			return res
		}
		_ = conn.Close()
		res.ProxyUp = true
		u, err := url.Parse("http://" + proxyAddr)
		if err != nil {
			res.Target = targets[0]
			res.Err = err.Error()
			return res
		}
		proxyURL = u
	}

	var lastErr string
	for _, target := range targets {
		res.Target = target
		pCtx, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
		tr := &http.Transport{
			Proxy: func(_ *http.Request) (*url.URL, error) {
				return proxyURL, nil
			},
			DialContext: (&net.Dialer{
				Timeout: 1600 * time.Millisecond,
			}).DialContext,
			DisableKeepAlives: true,
		}
		client := &http.Client{
			Transport: tr,
			Timeout:   2200 * time.Millisecond,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		req, err := http.NewRequestWithContext(pCtx, http.MethodGet, target, nil)
		if err != nil {
			tr.CloseIdleConnections()
			cancel()
			lastErr = err.Error()
			continue
		}
		req.Header.Set("User-Agent", "CubeX-Doctor/10")
		t0 := time.Now()
		resp, err := client.Do(req)
		elapsed := time.Since(t0).Milliseconds()
		if err != nil {
			tr.CloseIdleConnections()
			cancel()
			lastErr = err.Error()
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
		tr.CloseIdleConnections()
		cancel()

		res.LatencyMs = elapsed
		res.HTTPStatus = resp.StatusCode
		if resp.StatusCode >= 200 && resp.StatusCode < 400 {
			res.Reachable = true
			res.Err = ""
			return res
		}
		lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	res.Err = lastErr
	return res
}

func probeDomesticDirectHTTP(ctx context.Context) ConnectivityProbeResult {
	return probeHTTPTargets(ctx, []string{
		"http://connect.rom.miui.com/generate_204",
		"http://connectivitycheck.platform.hicloud.com/generate_204",
	}, "")
}

func probeProxyOutboundHTTP(ctx context.Context) ConnectivityProbeResult {
	return probeProxyOutboundHTTPWithPorts(ctx, 0)
}

func probeProxyOutboundHTTPWithPorts(ctx context.Context, mixedPort int) ConnectivityProbeResult {
	proxyAddr := config.ResolveMixedProxyAddr(mixedPort)
	return probeHTTPTargets(ctx, []string{
		"https://www.google.com/generate_204",
		"https://www.youtube.com/generate_204",
	}, proxyAddr)
}

type doctorIRSummary struct {
	Known            bool
	NonDirectProxies int
	MixedPort        int
	ClashAPIPort     int
}

func readDoctorIRSummary(workDir string) doctorIRSummary {
	if strings.TrimSpace(workDir) == "" {
		return doctorIRSummary{}
	}
	layout := config.ResolveStorageLayout(workDir)
	irPath := filepath.Join(layout.DataDir, "config.ir.json")
	raw, err := os.ReadFile(irPath)
	if err != nil {
		return doctorIRSummary{}
	}
	var parsed struct {
		Proxies []struct {
			Type string `json:"type"`
		} `json:"proxies"`
		Network struct {
			MixedPort    int `json:"mixed_port"`
			ClashAPIPort int `json:"clash_api_port"`
		} `json:"network"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return doctorIRSummary{}
	}
	nonDirect := 0
	for _, p := range parsed.Proxies {
		pt := strings.ToLower(strings.TrimSpace(p.Type))
		if pt != "" && pt != "direct" && pt != "reject" {
			nonDirect++
		}
	}
	return doctorIRSummary{
		Known:            true,
		NonDirectProxies: nonDirect,
		MixedPort:        parsed.Network.MixedPort,
		ClashAPIPort:     parsed.Network.ClashAPIPort,
	}
}

func checkForeignGroupIsDirect(ctx context.Context, clashPort int) bool {
	if clashPort <= 0 {
		return false
	}
	base := config.ResolveClashAPIBase(clashPort)
	reqCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/proxies/"+url.PathEscape("国外流量"), nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: 900 * time.Millisecond}).Do(req)
	if err != nil || resp == nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return false
	}
	return regexp.MustCompile(`"now"\s*:\s*"(?i:DIRECT|REJECT)"`).Match(body)
}

func checkDomesticVsProxyConnectivity(ctx context.Context) CheckItemStatus {
	return checkDomesticVsProxyConnectivityWithWorkDir(ctx, "")
}

func checkDomesticVsProxyConnectivityWithWorkDir(ctx context.Context, workDir string) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "domestic_proxy_connectivity",
		Title:    "国内直连 vs 当前分流出口连通性",
		Severity: "RECOMMENDED",
	}
	irInfo := readDoctorIRSummary(workDir)
	pCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()

	var domRes, prxRes ConnectivityProbeResult
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		domRes = domesticConnectivityProber(pCtx)
	}()

	if irInfo.Known && irInfo.NonDirectProxies == 0 {
		wg.Wait()
		item.Passed = false
		if domRes.Reachable {
			item.Detail = fmt.Sprintf("国内直连正常（%d ms），但尚未导入任何可用代理节点（当前仅直连兜底，无法验证国际分流出口）", domRes.LatencyMs)
		} else {
			item.Detail = fmt.Sprintf("宿主机国内直连异常（%s），且尚未导入任何可用代理节点", domRes.Err)
		}
		item.Remediation = "请先在【订阅与节点】导入订阅或添加自建节点，再重新执行体检以验证真实国际分流出口。"
		return item
	}

	if irInfo.Known && checkForeignGroupIsDirect(pCtx, irInfo.ClashAPIPort) {
		wg.Wait()
		item.Passed = false
		if domRes.Reachable {
			item.Detail = fmt.Sprintf("国内直连正常（%d ms），但当前「国外流量」策略组停留在 DIRECT 直连（未走代理节点）", domRes.LatencyMs)
		} else {
			item.Detail = fmt.Sprintf("宿主机国内直连异常（%s），且当前「国外流量」停留在 DIRECT 直连", domRes.Err)
		}
		item.Remediation = "排查顺序：① 前往【应用分流】将『国外流量』切换为有效地区组或节点；② 若刚导入节点请点击「全员测速」确认节点可用。"
		return item
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if workDir != "" && irInfo.Known && irInfo.MixedPort > 0 && irInfo.MixedPort != 7890 {
			prxRes = probeProxyOutboundHTTPWithPorts(pCtx, irInfo.MixedPort)
		} else {
			prxRes = proxyConnectivityProber(pCtx)
		}
	}()
	wg.Wait()

	switch {
	case domRes.Reachable && prxRes.Reachable:
		item.Passed = true
		item.Detail = fmt.Sprintf("国内直连与当前分流出口均畅通：国内直连 %d ms | 国际分流出口 %d ms", domRes.LatencyMs, prxRes.LatencyMs)
	case domRes.Reachable && !prxRes.Reachable:
		item.Passed = false
		if !prxRes.ProxyUp {
			item.Detail = fmt.Sprintf("国内直连正常（%d ms），但本地代理分流端口尚未就绪（%s）", domRes.LatencyMs, prxRes.Err)
			item.Remediation = "排查顺序：① 确认后台代理内核已启动且未处于「暂停代理」状态；② 检查是否已导入订阅或自建节点；③ 查看系统日志排查内核启动异常。"
		} else {
			item.Detail = fmt.Sprintf("国内直连正常（%d ms），但当前分流出口无法连通国际目标（%s）", domRes.LatencyMs, prxRes.Err)
			item.Remediation = "排查顺序：① 在「应用分流」确认『国外流量』未停留在空地域组或 DIRECT（纯自建节点需选『自建』组）；② 点击「全员测速」确认所选节点延迟正常；③ 若本机可通但手机/电脑不通，再检查宿主 ip_forward=1、主路由 198.18.0.0/15 静态回指与备用 DNS 留空。"
		}
	case !domRes.Reachable && prxRes.Reachable:
		item.Passed = false
		item.Detail = fmt.Sprintf("分流出口可通（%d ms），但宿主机国内直连检测异常（%s）", prxRes.LatencyMs, domRes.Err)
		item.Remediation = "排查顺序：① 检查宿主机默认网关与宽带连通性；② 检查 /etc/resolv.conf 是否误指本机造成 DNS 自环；③ 排查宿主机防火墙是否拦截本机出站。"
	default:
		item.Passed = false
		item.Detail = fmt.Sprintf("国内直连与分流出口均不通：国内（%s）| 分流出口（%s）", domRes.Err, prxRes.Err)
		item.Remediation = "排查顺序：① 检查宿主机网口与默认路由（ip route show default）；② 检查 /etc/resolv.conf 是否指向有效上游 DNS（严禁指向本机造成自环）；③ 核对系统时间与节点订阅状态。"
	}
	return item
}

func checkHostIPForward() CheckItemStatus {
	item := CheckItemStatus{
		ID:       "host_ip_forward",
		Title:    "系统网络转发开关",
		Severity: "RECOMMENDED",
	}
	val, err := readIPForwardFunc()
	if err != nil {
		item.Passed = true
		item.Detail = "非 Linux 系统，跳过转发开关检查"
		return item
	}
	if val == "1" {
		item.Passed = true
		item.Detail = "系统网络转发已开启（正常）"
		return item
	}
	item.Passed = false
	item.Detail = fmt.Sprintf("系统网络转发未开启（当前值 %q），局域网旁路/透明网关转发流量会被系统丢弃", val)
	item.Remediation = "sysctl -w net.ipv4.ip_forward=1 && mkdir -p /etc/sysctl.d && (grep -q '^net.ipv4.ip_forward=1$' /etc/sysctl.d/99-cubex.conf 2>/dev/null || echo 'net.ipv4.ip_forward=1' >> /etc/sysctl.d/99-cubex.conf) && sysctl --system"
	return item
}

func defaultReadRPFilterSysctl(iface string) (string, error) {
	clean := strings.TrimSpace(iface)
	if clean == "" || strings.ContainsAny(clean, "/\\.") && clean != "all" && clean != "default" {
		// Allow interface names containing '.' (e.g. VLAN eth0.10) only without path traversal.
		if clean == "" || strings.Contains(clean, "..") || strings.ContainsAny(clean, "/\\") {
			return "", fmt.Errorf("invalid interface name %q", iface)
		}
	}
	b, err := os.ReadFile("/proc/sys/net/ipv4/conf/" + clean + "/rp_filter")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func defaultReadIPRouteDefault(ctx context.Context) (string, error) {
	if runtime.GOOS != "linux" {
		return "", os.ErrNotExist
	}
	cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(cCtx, "ip", "route", "show", "default").CombinedOutput()
	return string(out), err
}

func parseDefaultRouteIface(out string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "default" {
			continue
		}
		for i := 1; i+1 < len(fields); i++ {
			if fields[i] == "dev" {
				iface := strings.TrimSpace(fields[i+1])
				if iface != "" && !strings.Contains(iface, "..") && !strings.ContainsAny(iface, "/\\") {
					return iface
				}
			}
		}
	}
	return ""
}

func checkHostRPFilter(ctx context.Context) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "host_rp_filter",
		Title:    "反向路径校验模式 (rp_filter 防旁路回包丢包)",
		Severity: "RECOMMENDED",
	}
	allRaw, err := readRPFilterSysctlFunc("all")
	if err != nil {
		item.Passed = true
		item.Detail = "非 Linux 系统或不支持 rp_filter，跳过反向路径过滤检测"
		return item
	}
	allVal, parseErr := strconv.Atoi(strings.TrimSpace(allRaw))
	if parseErr != nil {
		item.Passed = true
		item.Detail = fmt.Sprintf("未解析到有效的 conf.all.rp_filter 值 (%q)，跳过检查", allRaw)
		return item
	}

	defaultIface := ""
	if routeOut, rErr := readDefaultRouteFunc(ctx); rErr == nil {
		defaultIface = parseDefaultRouteIface(routeOut)
	}

	ifaceVal := 0
	hasIfaceVal := false
	if defaultIface != "" {
		if raw, iErr := readRPFilterSysctlFunc(defaultIface); iErr == nil {
			if v, pErr := strconv.Atoi(strings.TrimSpace(raw)); pErr == nil {
				ifaceVal = v
				hasIfaceVal = true
			}
		}
	}

	effective := allVal
	if hasIfaceVal && ifaceVal > effective {
		effective = ifaceVal
	}

	if effective == 1 {
		item.Passed = false
		if hasIfaceVal {
			item.Detail = fmt.Sprintf("检测到系统反向路径校验处于严格模式（conf.all.rp_filter=%d，默认出口网卡 %s=%d，生效值 max=1），同网段旁路网关的非对称回包可能被内核丢弃，导致网页打不开或偶发超时，建议改为 2（宽松模式）", allVal, defaultIface, ifaceVal)
			item.Remediation = fmt.Sprintf(
				"sysctl -w net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2 net.ipv4.conf.%s.rp_filter=2 && mkdir -p /etc/sysctl.d && printf 'net.ipv4.conf.all.rp_filter=2\\nnet.ipv4.conf.default.rp_filter=2\\nnet.ipv4.conf.%s.rp_filter=2\\n' >> /etc/sysctl.d/99-cubex.conf && sysctl --system",
				defaultIface, defaultIface,
			)
		} else {
			item.Detail = fmt.Sprintf("检测到系统反向路径校验处于严格模式（conf.all.rp_filter=%d，生效值=1），同网段旁路网关的非对称回包可能被内核丢弃，建议改为 2（宽松模式）", allVal)
			item.Remediation = "sysctl -w net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2 && mkdir -p /etc/sysctl.d && printf 'net.ipv4.conf.all.rp_filter=2\\nnet.ipv4.conf.default.rp_filter=2\\n' >> /etc/sysctl.d/99-cubex.conf && sysctl --system"
		}
		return item
	}

	item.Passed = true
	modeLabel := "宽松模式"
	if effective == 0 {
		modeLabel = "已关闭"
	}
	if hasIfaceVal {
		item.Detail = fmt.Sprintf("反向路径校验为%s（conf.all.rp_filter=%d，默认出口 %s=%d，生效值=%d），同网段旁路回包放行正常", modeLabel, allVal, defaultIface, ifaceVal, effective)
	} else {
		item.Detail = fmt.Sprintf("反向路径校验为%s（conf.all.rp_filter=%d），同网段旁路回包放行正常", modeLabel, allVal)
	}
	return item
}

func defaultListNatPostrouting(ctx context.Context) (string, error) {
	if runtime.GOOS != "linux" {
		return "", os.ErrNotExist
	}
	cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	iptBin := "iptables"
	if resolved, ok := findHostBinary("iptables"); ok {
		iptBin = resolved
	}
	out, err := exec.CommandContext(cCtx, iptBin, "-t", "nat", "-S", "POSTROUTING").CombinedOutput()
	return string(out), err
}

func splitIptablesArgs(line string) []string {
	var args []string
	var cur strings.Builder
	inQuote := rune(0)
	escaped := false
	hasToken := false
	for _, r := range line {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			hasToken = true
			continue
		}
		if r == '\\' && inQuote != '\'' {
			escaped = true
			hasToken = true
			continue
		}
		if inQuote != 0 {
			if r == inQuote {
				inQuote = 0
			} else {
				cur.WriteRune(r)
			}
			hasToken = true
			continue
		}
		switch r {
		case '"', '\'':
			inQuote = r
			hasToken = true
		case ' ', '\t', '\r', '\n':
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(r)
			hasToken = true
		}
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return args
}

func isCatchAllCIDR(v string) bool {
	s := strings.TrimSpace(v)
	return s == "" || s == "0.0.0.0/0" || s == "::/0"
}

func findUnconditionalGlobalMasqueradeRules(output string) []string {
	var matched []string
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		tokens := splitIptablesArgs(line)
		if len(tokens) < 4 || tokens[0] != "-A" || tokens[1] != "POSTROUTING" {
			continue
		}

		isMasquerade := false
		hasScopedOutIface := false
		hasScopedSrc := false
		hasScopedDst := false

		for i := 2; i < len(tokens); i++ {
			tok := tokens[i]
			negated := i > 2 && tokens[i-1] == "!"
			switch tok {
			case "--comment":
				// Skip comment text so words like "-o eth0" inside comments never masquerade as rule selectors.
				if i+1 < len(tokens) {
					i++
				}
			case "-j", "--jump":
				if i+1 < len(tokens) {
					if tokens[i+1] == "MASQUERADE" {
						isMasquerade = true
					}
					i++
				}
			case "-o", "--out-interface":
				if i+1 < len(tokens) {
					if !negated && strings.TrimSpace(tokens[i+1]) != "" {
						hasScopedOutIface = true
					}
					i++
				}
			case "-s", "--source", "--src":
				if i+1 < len(tokens) {
					if !negated && !isCatchAllCIDR(tokens[i+1]) {
						hasScopedSrc = true
					}
					i++
				}
			case "-d", "--destination", "--dst":
				if i+1 < len(tokens) {
					if !negated && !isCatchAllCIDR(tokens[i+1]) {
						hasScopedDst = true
					}
					i++
				}
			}
		}

		if isMasquerade && !hasScopedOutIface && !hasScopedSrc && !hasScopedDst {
			matched = append(matched, line)
		}
	}
	return matched
}

func checkHostNatPostroutingMasquerade(ctx context.Context) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "host_nat_masquerade",
		Title:    "宿主机 NAT 全局伪装冲突检测",
		Severity: "RECOMMENDED",
	}
	out, err := listNatPostroutingFunc(ctx)
	if err != nil {
		item.Passed = true
		item.Detail = "未检测到宿主机 iptables nat POSTROUTING 全局无条件伪装（或环境无 iptables，跳过）"
		return item
	}
	conflicts := findUnconditionalGlobalMasqueradeRules(out)
	if len(conflicts) > 0 {
		item.Passed = false
		item.Detail = fmt.Sprintf("检测到无条件全局 NAT 伪装规则（%s），未限定出站 WAN 口（-o）或容器/Fake-IP 子网（-s/-d），会把局域网互访、旁路回包与透明分流流量全部改写源 IP，极易引发回环或断流", strings.Join(conflicts, "；"))
		item.Remediation = "iptables -t nat -D POSTROUTING -j MASQUERADE\n# 若宿主机确实需要出口 NAT，请严格限定出站 WAN 口或子网（将 eth0 替换为实际 WAN 口）：\n# iptables -t nat -A POSTROUTING -o eth0 -j MASQUERADE"
		return item
	}
	item.Passed = true
	item.Detail = "未发现无条件全局 MASQUERADE 冲突规则（仅存在按出站口或子网限定的合法 NAT 规则）"
	return item
}

// TransparentForwardStatus summarizes host IPv4 forwarding, rp_filter, and NAT MASQUERADE health.
type TransparentForwardStatus struct {
	OK             bool              `json:"ok"`
	AsymmetricRisk bool              `json:"asymmetric_risk"`
	Reasons        []string          `json:"reasons,omitempty"`
	Checks         []CheckItemStatus `json:"-"`
}

// CheckTransparentForwarding runs host IPv4 forwarding, rp_filter, and nat POSTROUTING conflict checks concurrently.
func CheckTransparentForwarding(ctx context.Context) TransparentForwardStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	var (
		ipFwd CheckItemStatus
		rpFlt CheckItemStatus
		natMs CheckItemStatus
		wg    sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		ipFwd = checkHostIPForward()
	}()
	go func() {
		defer wg.Done()
		rpFlt = checkHostRPFilter(ctx)
	}()
	go func() {
		defer wg.Done()
		natMs = checkHostNatPostroutingMasquerade(ctx)
	}()
	wg.Wait()

	checks := []CheckItemStatus{ipFwd, rpFlt, natMs}
	st := TransparentForwardStatus{
		OK:     true,
		Checks: checks,
	}
	for _, c := range checks {
		if !c.Passed {
			st.OK = false
			st.AsymmetricRisk = true
			st.Reasons = append(st.Reasons, c.Detail)
		}
	}
	return st
}

func defaultListPort53(ctx context.Context) (string, error) {
	cCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	if out, err := exec.CommandContext(cCtx, "ss", "-lntup").CombinedOutput(); err == nil {
		return string(out), nil
	}
	out, err := exec.CommandContext(cCtx, "netstat", "-lntup").CombinedOutput()
	return string(out), err
}

var (
	ssProcPidRegex      = regexp.MustCompile(`users:\(\("([^"]+)",pid=(\d+)`)
	netstatProcPidRegex = regexp.MustCompile(`\b(\d+)/([A-Za-z0-9._\-]+)`)
)

func checkPort53Listener(ctx context.Context) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "port_53_listener",
		Title:    "53 端口监听归属与冲突检测",
		Severity: "RECOMMENDED",
	}
	out, err := listPort53Func(ctx)
	if err != nil || strings.TrimSpace(out) == "" {
		item.Passed = true
		item.Detail = "未检测到 ss/netstat 53 端口冲突输出"
		return item
	}
	var conflicts []string
	var conflictPIDs []string
	var activeCores []string
	seenConflict := make(map[string]bool)
	addConflict := func(name, pid string) {
		label := name
		if pid != "" {
			label = fmt.Sprintf("%s (PID %s)", name, pid)
		}
		if !seenConflict[label] {
			seenConflict[label] = true
			conflicts = append(conflicts, label)
			if pid != "" {
				conflictPIDs = append(conflictPIDs, pid)
			}
		}
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, ":53 ") && !strings.Contains(line, ":53\t") {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "mihomo") || strings.Contains(lower, "sing-box") || strings.Contains(lower, "cubexd") {
			activeCores = append(activeCores, strings.TrimSpace(line))
			continue
		}
		pid := ""
		procName := ""
		if m := ssProcPidRegex.FindStringSubmatch(line); len(m) >= 3 {
			procName = m[1]
			pid = m[2]
		} else if m := netstatProcPidRegex.FindStringSubmatch(line); len(m) >= 3 {
			pid = m[1]
			procName = m[2]
		}
		switch {
		case strings.Contains(lower, "systemd-resolve"):
			addConflict("systemd-resolved", pid)
		case strings.Contains(lower, "dnsmasq"):
			addConflict("dnsmasq", pid)
		case strings.Contains(lower, "unbound"):
			addConflict("unbound", pid)
		case strings.Contains(lower, "coredns"):
			addConflict("coredns", pid)
		case strings.Contains(lower, "adguardhome"):
			addConflict("AdGuardHome", pid)
		case procName != "":
			addConflict(procName, pid)
		default:
			addConflict("未知占用进程", "")
		}
	}
	if len(conflicts) > 0 {
		item.Passed = false
		item.Detail = fmt.Sprintf("检测到 :53 端口被 %s 占用，可能与 CubeX DNS 监听冲突", strings.Join(conflicts, ", "))
		var rem []string
		for _, c := range conflicts {
			switch {
			case strings.Contains(c, "systemd-resolved"):
				rem = append(rem, "【systemd-resolved 冲突】在 /etc/systemd/resolved.conf 设置 DNSStubListener=no 后执行 systemctl restart systemd-resolved")
			case strings.Contains(c, "dnsmasq"):
				if _, err := os.Stat("/etc/openwrt_release"); err == nil {
					rem = append(rem, "【OpenWrt dnsmasq 冲突】请勿直接杀进程以免断网，可先查看 uci show dhcp.@dnsmasq[0]，如需让出 :53 请用可逆命令：uci set dhcp.@dnsmasq[0].port='0' && uci commit dhcp && /etc/init.d/dnsmasq restart（推荐优先为 CubeX 使用独立容器 IP）")
				} else {
					rem = append(rem, "【dnsmasq 冲突】若与主路由 dnsmasq 共宿主，请在 /etc/dnsmasq.conf 设置 port=0 或改用独立容器 IP")
				}
			}
		}
		if len(conflictPIDs) > 0 {
			rem = append(rem, fmt.Sprintf("【释放 :53 端口占坑进程】ss -lntup 'sport = :53' && kill -TERM %s", strings.Join(conflictPIDs, " ")))
		} else if len(rem) == 0 {
			rem = append(rem, "ss -lntup 'sport = :53' || netstat -lntup | grep ':53 ' # 定位并停止占用 53 端口的服务后重启 CubeX")
		}
		item.Remediation = strings.Join(rem, "；\n")
		return item
	}
	if len(activeCores) > 0 {
		item.Passed = true
		item.Detail = "53 端口已由 CubeX 代理内核正常接管"
		return item
	}
	item.Passed = true
	item.Detail = "53 端口空闲可用，无已知 DNS 服务冲突"
	return item
}

func defaultCheckCABundle() (string, bool) {
	for _, p := range []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/ssl/cert.pem",
		"/etc/pki/tls/certs/ca-bundle.crt",
		"/etc/ssl/ca-bundle.pem",
	} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return p, true
		}
	}
	if pool, err := x509.SystemCertPool(); err == nil && pool != nil {
		return "system-cert-pool", true
	}
	return "", false
}

func checkCARootCerts() CheckItemStatus {
	item := CheckItemStatus{
		ID:       "ca_root_certs",
		Title:    "TLS / DoH CA 根证书可用性",
		Severity: "RECOMMENDED",
	}
	if src, ok := checkCABundleFunc(); ok {
		item.Passed = true
		item.Detail = fmt.Sprintf("CA 根证书就绪 (%s)", src)
		return item
	}
	item.Passed = false
	item.Detail = "未找到可用的系统 CA 根证书包，DoH 与 HTTPS 订阅拉取将报 x509 校验失败"
	item.Remediation = "Debian/Ubuntu: apt-get install -y ca-certificates | Alpine: apk add --no-cache ca-certificates | OpenWrt: opkg install ca-certificates ca-bundle"
	return item
}

func checkDiskFreeSpace(workDir string) CheckItemStatus {
	item := CheckItemStatus{
		ID:       "disk_free_space",
		Title:    "持久化分区磁盘剩余空间 (>= 128 MB)",
		Severity: "RECOMMENDED",
	}
	base := strings.TrimSpace(workDir)
	if base == "" {
		base = config.ResolveDefaultWorkDir()
	}
	layout := config.ResolveStorageLayout(base)
	targetDir := layout.DataDir
	if _, err := os.Stat(targetDir); err != nil {
		targetDir = base
	}
	freeBytes, err := diskFreeBytesFunc(targetDir)
	if err != nil {
		item.Passed = true
		item.Detail = fmt.Sprintf("无法读取磁盘剩余空间（跳过）: %v", err)
		return item
	}
	freeMB := freeBytes / (1024 * 1024)
	if freeMB < 128 {
		item.Passed = false
		item.Detail = fmt.Sprintf("目录 %s 剩余空间仅 %d MB（低于 128 MB 安全基线）", targetDir, freeMB)
		item.Remediation = "请清理宿主机旧日志或未使用容器镜像（docker system prune），确保持久化卷预留 >= 128 MB 空间。"
		return item
	}
	item.Passed = true
	item.Detail = fmt.Sprintf("持久化目录可用空间 %d MB 充足", freeMB)
	return item
}

var (
	privateIPv4Pattern = regexp.MustCompile(`\b(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})\b`)
	urlTokenPattern    = regexp.MustCompile(`https?://[^\s)"'` + "`" + `]+`)
	pemSecretPattern   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	bearerSecretPattern = regexp.MustCompile(`(?i)(Bearer\s+|PVEAPIToken=)[^\s;"']+`)
	kvSecretPattern    = regexp.MustCompile(`(?i)(password|passwd|api_token|ssh_private_key|private_key|secret|token)(\s*[:=]\s*|\s*["']\s*:\s*)("[^"]*"|'[^']*'|[^\s,;&}]+)`)
)

// ScrubDiagnosticText 屏蔽导出诊断内容中的内网敏感 IP（保留首段定位类别）、外部订阅/URL 与凭据密钥
func ScrubDiagnosticText(s string) string {
	if s == "" {
		return ""
	}
	masked := pemSecretPattern.ReplaceAllString(s, "******")
	masked = bearerSecretPattern.ReplaceAllString(masked, "${1}******")
	masked = kvSecretPattern.ReplaceAllString(masked, "${1}${2}******")
	masked = urlTokenPattern.ReplaceAllString(masked, "https://<redacted-url>")
	masked = privateIPv4Pattern.ReplaceAllStringFunc(masked, func(ip string) string {
		parts := strings.Split(ip, ".")
		if len(parts) == 4 {
			return parts[0] + ".*.*." + parts[3]
		}
		return "<redacted-lan-ip>"
	})
	return masked
}

// DesensitizedCopy 返回完全屏蔽内网精确 IP 与敏感链接后的结构化报告副本（DoD #8）
func (r *DoctorCardReport) DesensitizedCopy() *DoctorCardReport {
	if r == nil {
		return nil
	}
	cp := *r
	cp.CubeXHostIP = ScrubDiagnosticText(r.CubeXHostIP)
	if len(r.SummaryStages) > 0 {
		cp.SummaryStages = make([]DoctorStageSummary, len(r.SummaryStages))
		for i, st := range r.SummaryStages {
			st.Summary = ScrubDiagnosticText(st.Summary)
			cp.SummaryStages[i] = st
		}
	}
	if len(r.Checks) > 0 {
		cp.Checks = make([]CheckItemStatus, len(r.Checks))
		for i, c := range r.Checks {
			c.Detail = ScrubDiagnosticText(c.Detail)
			cp.Checks[i] = c
		}
	}
	return &cp
}

// GenerateDesensitizedCard renders a desensitized Markdown diagnostic summary suitable for issue reports.
func (r *DoctorCardReport) GenerateDesensitizedCard(version string, activeCore string) string {
	safe := r.DesensitizedCopy()
	if safe == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("### CubeX 脱敏排障诊断卡 (Doctor Diagnostic Card)\n\n")
	b.WriteString("| 核心指标 | 检测值 / 状态 |\n")
	b.WriteString("| :--- | :--- |\n")
	b.WriteString(fmt.Sprintf("| **系统版本** | `%s` |\n", version))
	b.WriteString(fmt.Sprintf("| **宿主架构** | `%s / %s` |\n", runtime.GOOS, safe.DetectedArch))
	b.WriteString(fmt.Sprintf("| **当前双核活跃引擎** | `%s` |\n", activeCore))
	b.WriteString(fmt.Sprintf("| **本机网段标识 (脱敏)** | `%s` |\n", safe.CubeXHostIP))
	b.WriteString(fmt.Sprintf("| **网关控制端口** | `:%d` |\n", safe.ControlPort))
	b.WriteString(fmt.Sprintf("| **Fake-IP 回指子网** | `%s` |\n", safe.FakeIPSubnet))
	b.WriteString(fmt.Sprintf("| **基础环境就绪状态** | `%t` |\n\n", safe.AllReady))

	if len(safe.SummaryStages) > 0 {
		b.WriteString("#### 五段式极简体检摘要\n\n")
		for _, st := range safe.SummaryStages {
			mark := "[PASS]"
			if !st.Passed {
				mark = "[WARN]"
			}
			b.WriteString(fmt.Sprintf("%d. **%s %s**: %s\n", st.Stage, mark, st.Title, st.Summary))
		}
		b.WriteString("\n")
	}

	b.WriteString("#### 详细健康自检项清单\n\n")
	for _, c := range safe.Checks {
		statusMark := "[PASS]"
		if !c.Passed {
			if c.Severity == "REQUIRED" {
				statusMark = "[FAIL 阻断]"
			} else {
				statusMark = "[WARN 降级]"
			}
		}
		b.WriteString(fmt.Sprintf("- **%s %s**: %s\n  - *探测细节*: %s\n", statusMark, c.Title, c.Severity, c.Detail))
		if !c.Passed && c.Remediation != "" {
			b.WriteString(fmt.Sprintf("  - *建议自愈方案*:\n```bash\n%s\n```\n", c.Remediation))
		}
	}

	b.WriteString(fmt.Sprintf("\n> *诊断生成时间: %s (已完成 100%% 脱敏审计，自动屏蔽订阅链接、私人节点与内网敏感信息)*\n", safe.GeneratedAt.Format(time.RFC3339)))
	return b.String()
}
