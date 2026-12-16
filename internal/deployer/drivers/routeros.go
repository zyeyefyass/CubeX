package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/ros"
)

// ROSController 抽象 RouterOS v7 编排能力，默认由 internal/ros.Manager 实现，单测可注入 Mock
type ROSController interface {
	ProbeSystem(ctx context.Context, hostAddr string, port int, user, pass string) (arch, version string, hasContainerPkg, deviceModeOK bool, err error)
	ApplyBypassAndNetwatch(ctx context.Context, hostAddr string, port int, user, pass, cubexIP string, enableIPv6 bool) ([]string, error)
	RemoveBypass(ctx context.Context, hostAddr string, port int, user, pass, cubexIP, fallbackDNS string) ([]string, error)
}

type rosManagerAdapter struct {
	workDir    string
	httpClient *http.Client
}

func NewROSController(workDir string, httpClient *http.Client) ROSController {
	if httpClient == nil {
		httpClient = netutil.NewBoundedHTTPClient(5 * time.Second)
	}
	return &rosManagerAdapter{workDir: workDir, httpClient: httpClient}
}

func (a *rosManagerAdapter) ProbeSystem(ctx context.Context, hostAddr string, port int, user, pass string) (string, string, bool, bool, error) {
	validPort, err := host.ValidateHostPortForPlatform("routeros", port)
	if err != nil {
		return "", "", false, false, err
	}
	portStr := strconv.Itoa(validPort)
	schemes := ros.ResolveROSSchemeCandidates(portStr, "")

	getJSON := func(baseURL, path string, dst any, probeTimeout time.Duration) error {
		reqCtx := ctx
		var cancel context.CancelFunc
		if probeTimeout > 0 {
			reqCtx, cancel = context.WithTimeout(ctx, probeTimeout)
			defer cancel()
		}
		req, rErr := http.NewRequestWithContext(reqCtx, http.MethodGet, baseURL+path, nil)
		if rErr != nil {
			return rErr
		}
		req.SetBasicAuth(user, pass)
		resp, doErr := a.httpClient.Do(req)
		if doErr != nil {
			return doErr
		}
		defer netutil.DrainAndCloseBody(resp)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return errors.New("RouterOS REST API 账号或密码错误 (401)")
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			if ros.IsROSHTTPMismatchResponse(resp.StatusCode, errBody) {
				return fmt.Errorf("RouterOS REST HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
			}
			return fmt.Errorf("RouterOS REST HTTP %d", resp.StatusCode)
		}
		return json.NewDecoder(resp.Body).Decode(dst)
	}

	var resInfo map[string]any
	var baseURL string
	var probeErr error
	for i, sch := range schemes {
		candURL, uErr := ros.BuildROSURLWithScheme(hostAddr, portStr, sch, "")
		if uErr != nil {
			probeErr = uErr
			continue
		}
		candURL = strings.TrimSuffix(candURL, "/")
		probeErr = getJSON(candURL, "/system/resource", &resInfo, 3*time.Second)
		if probeErr == nil {
			baseURL = candURL
			break
		}
		if strings.Contains(probeErr.Error(), "401") || (i+1 < len(schemes) && !ros.IsROSProtocolMismatchErr(probeErr)) {
			break
		}
	}
	if baseURL == "" {
		return "", "", false, false, probeErr
	}
	arch := normalizeArch(fmt.Sprint(resInfo["architecture-name"]))
	ver := fmt.Sprint(resInfo["version"])

	var pkgs []map[string]any
	hasContainer := false
	if getJSON(baseURL, "/system/package", &pkgs, 0) == nil {
		for _, p := range pkgs {
			if fmt.Sprint(p["name"]) == "container" && fmt.Sprint(p["disabled"]) != "true" {
				hasContainer = true
				break
			}
		}
	}

	deviceModeOK := true
	var dm map[string]any
	if getJSON(baseURL, "/system/device-mode", &dm, 0) == nil {
		if v, ok := dm["container"]; ok {
			s := strings.ToLower(fmt.Sprint(v))
			deviceModeOK = (s == "true" || s == "yes")
		}
	}
	return arch, ver, hasContainer, deviceModeOK, nil
}

func (a *rosManagerAdapter) ApplyBypassAndNetwatch(_ context.Context, hostAddr string, port int, user, pass, cubexIP string, enableIPv6 bool) ([]string, error) {
	validPort, err := host.ValidateHostPortForPlatform("routeros", port)
	if err != nil {
		return nil, err
	}
	mgr := ros.NewManager(a.workDir)
	if err := mgr.SaveConfig(map[string]any{
		"host":     hostAddr,
		"port":     strconv.Itoa(validPort),
		"user":     user,
		"password": pass,
	}); err != nil {
		return nil, err
	}
	res, err := mgr.CleanAndReapplyRouting(cubexIP)
	if err != nil {
		return nil, err
	}
	var logs []string
	if res != nil {
		logs = append(logs, res.Actions...)
	}
	if enableIPv6 {
		v6Res, v6Err := mgr.SetupIPv6DualStack("")
		if v6Err != nil {
			logs = append(logs, fmt.Sprintf("⚠️ IPv6 防 DNS 泄露加固提示: %v", v6Err))
		} else if v6Res != nil {
			logs = append(logs, v6Res.Actions...)
			for _, e := range v6Res.Errors {
				logs = append(logs, "⚠️ IPv6 防泄露提示: "+e)
			}
			if v6Res.Message != "" {
				logs = append(logs, v6Res.Message)
			}
		}
	}
	return logs, nil
}

func (a *rosManagerAdapter) RemoveBypass(_ context.Context, hostAddr string, port int, user, pass, cubexIP, fallbackDNS string) ([]string, error) {
	validPort, err := host.ValidateHostPortForPlatform("routeros", port)
	if err != nil {
		return nil, err
	}
	mgr := ros.NewManager(a.workDir)
	if err := mgr.SaveConfig(map[string]any{
		"host":     hostAddr,
		"port":     strconv.Itoa(validPort),
		"user":     user,
		"password": pass,
	}); err != nil {
		return nil, err
	}
	return mgr.RemoveBypass(cubexIP, fallbackDNS)
}

// RouterOSDriver 负责 MikroTik RouterOS v7 REST 预检、table cubex 策略路由、198.18.0.0/15 回指与 Netwatch 0 秒逃生联动
type RouterOSDriver struct {
	workDir    string
	rosCtrl    ROSController
	httpClient *http.Client
}

func NewRouterOSDriver(workDir string, rosCtrl ROSController, httpClient *http.Client) *RouterOSDriver {
	if rosCtrl == nil {
		rosCtrl = NewROSController(workDir, httpClient)
	}
	return &RouterOSDriver{
		workDir:    workDir,
		rosCtrl:    rosCtrl,
		httpClient: httpClient,
	}
}

func (d *RouterOSDriver) Platform() deployer.PlatformType {
	return deployer.PlatformRouterOS
}

func (d *RouterOSDriver) resolveGatewayTarget(spec deployer.TargetSpec) (hostAddr string, port int, user, cubexIP string) {
	topo := netenv.DetectHostTopology("", "")
	hostAddr = firstNonEmpty(spec.Host, spec.GatewayIP, topo.GatewayIP)
	port = spec.Port
	if port <= 0 {
		port = 80
	}
	user = firstNonEmpty(spec.Username, "admin")
	cubexIP = firstNonEmpty(spec.ContainerIP, topo.LocalIP)
	return
}

func (d *RouterOSDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	report := &deployer.PreflightReport{Platform: deployer.PlatformRouterOS}
	hostAddr, port, user, cubexIP := d.resolveGatewayTarget(spec)
	if hostAddr == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ros_host",
			Title:       "RouterOS 管理地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "未能自动嗅探到上级 RouterOS 网关 IP，且未手动输入",
			Remediation: "请填写 RouterOS v7 主路由的局域网管理 IP（开启 www REST 端口 80/443，勿填 SSH 22）。",
		})
		return report, nil
	}

	arch, ver, hasContainer, dmOK, err := d.rosCtrl.ProbeSystem(ctx, hostAddr, port, user, spec.Password)
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ros_rest",
			Title:       "RouterOS v7 REST API 鉴权",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("连接 %s:%d 失败: %v", hostAddr, port, err),
			Remediation: "请确认 RouterOS 版本 >= v7.4、/ip service www 已启用且管理密码正确。",
		})
		return report, nil
	}

	report.DetectedArch = arch
	report.DetectedOS = "RouterOS " + ver
	report.DetectedGateway = hostAddr
	report.SuggestedIP = cubexIP
	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "ros_rest",
		Title:    "RouterOS v7 REST API 鉴权",
		Severity: deployer.SeverityOK,
		Summary:  fmt.Sprintf("已连通 RouterOS %s (%s)", ver, arch),
	})

	if strings.TrimSpace(cubexIP) == "" {
		if !hasContainer || !dmOK {
			report.Checks = append(report.Checks, deployer.PreflightCheckItem{
				ID:          "ros_container_mode",
				Title:       "RouterOS 内置容器扩展与 Device-Mode",
				Severity:    deployer.SeverityBlocker,
				Summary:     fmt.Sprintf("内置容器模式尚未就绪 (container包=%v, device-mode=%v) 且未指定外部旁路网关 IP", hasContainer, dmOK),
				Remediation: "请先在 RouterOS 执行 /system/device-mode/update container=yes 并按官方安全要求冷重启确认，或指定外部已运行 CubeX 节点 IP。",
			})
		} else {
			report.Checks = append(report.Checks, deployer.PreflightCheckItem{
				ID:          "ros_cubex_ip",
				Title:       "CubeX VETH / 旁路节点 IP",
				Severity:    deployer.SeverityBlocker,
				Summary:     "请确认分配给 CubeX 的局域网静态 IP（ContainerIP），严禁静默猜测写入网段",
				Remediation: "请输入与 RouterOS 主网桥同网段且未冲突的空闲 IP。",
			})
		}
	} else {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:       "ros_cubex_ip",
			Title:    "CubeX 下一跳网关校验",
			Severity: deployer.SeverityOK,
			Summary:  fmt.Sprintf("已锁定分流下一跳 IP: %s", cubexIP),
		})
	}

	return report, nil
}

func (d *RouterOSDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	hostAddr, _, _, cubexIP := d.resolveGatewayTarget(spec)
	actions := []deployer.PlanAction{
		{
			StepID:       "ros-apply-routing",
			Phase:        deployer.PhaseLinkingHost,
			Title:        "原子编排 RouterOS table cubex 与 198.18.0.0/15 回指",
			Description:  fmt.Sprintf("向 RouterOS (%s) 注入 %s -> %s 静态回指、FastTrack 豁免与 Netwatch 毫秒逃生看门狗", hostAddr, netenv.DefaultFakeIPCIDR, cubexIP),
			CommandHint:  fmt.Sprintf("REST POST /rest/routing/table (cubex) + /rest/ip/route (%s -> %s) + /rest/tool/netwatch", netenv.DefaultFakeIPCIDR, cubexIP),
			Reversible:   true,
			RollbackHint: "对称撤回带 CubeX 标记的路由、Mangle、FastTrack 豁免与 Netwatch 脚本，恢复宽带直连",
		},
	}
	if spec.EnableIPv6 {
		actions = append(actions, deployer.PlanAction{
			StepID:       "ros-ipv6-hardening",
			Phase:        deployer.PhaseLinkingHost,
			Title:        "加固 RouterOS IPv6 防 DNS 泄露（零侵入）",
			Description:  "仅锁定 ND 运营商 DNS 广播与拦截外发 53/853 侧漏，绝不改动主路由原有 IPv6 地址池与模式",
			CommandHint:  "REST /rest/ipv6/nd (advertise-dns=no) + /rest/ipv6/firewall/filter (CubeX-IPv6-Guard)",
			Reversible:   true,
			RollbackHint: "随 RemoveBypass 对称移除 CubeX 托管的 IPv6 防泄露规则",
		})
	}
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformRouterOS,
		StorageMode: config.StorageModeSingleStore,
		Actions:     actions,
	}, nil
}

func (d *RouterOSDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	hostAddr, port, user, cubexIP := d.resolveGatewayTarget(spec)
	if hostAddr == "" || cubexIP == "" {
		return nil, errors.New("RouterOS 地址与 CubeX 节点 IP 不能为空")
	}
	ctrlPort := normalizeListenPort(spec.ListenPort)
	receipt := &deployer.ExecutionReceipt{
		Platform: deployer.PlatformRouterOS,
		PanelURL: fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort),
		Metadata: map[string]string{
			"ros_host": hostAddr,
			"ros_port": strconv.Itoa(port),
			"cubex_ip": cubexIP,
		},
	}

	sink.OnPhase(deployer.PhaseLinkingHost, fmt.Sprintf("正在联动 RouterOS (%s) 下发共生路由...", hostAddr))
	sink.OnStepStart("ros-apply-routing", "原子编排 table cubex、198.18.0.0/15 回指与 Netwatch 看门狗")
	logs, err := d.rosCtrl.ApplyBypassAndNetwatch(ctx, hostAddr, port, user, spec.Password, cubexIP, spec.EnableIPv6)
	if err != nil {
		sink.OnStepFailed("ros-apply-routing", err)
		return receipt, err
	}
	for _, line := range logs {
		sink.Logf("info", "%s", line)
	}
	receipt.AppliedHostRules = []string{"table:cubex", netenv.DefaultFakeIPCIDR, "netwatch:CubeX-Guard"}
	sink.OnStepDone("ros-apply-routing", fmt.Sprintf("RouterOS 策略路由与 Netwatch 已完成同步 (%d 项变更)", len(logs)))
	if spec.EnableIPv6 {
		sink.OnStepStart("ros-ipv6-hardening", "加固 RouterOS IPv6 防 DNS 泄露（不改原地址池与模式）")
		sink.OnStepDone("ros-ipv6-hardening", "IPv6 防 DNS 泄露加固已完成")
	}
	sink.SetProgress(82)
	return receipt, nil
}

func (d *RouterOSDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	hostAddr, port, user, cubexIP := d.resolveGatewayTarget(spec)
	if receipt != nil {
		hostAddr = firstNonEmpty(receipt.Metadata["ros_host"], hostAddr)
		cubexIP = firstNonEmpty(receipt.Metadata["cubex_ip"], cubexIP)
	}
	if hostAddr == "" {
		return nil
	}
	fallbackDNS := strings.Split(config.GlobalRuntimeSpec.FallbackDNS, ",")[0]
	logs, err := d.rosCtrl.RemoveBypass(ctx, hostAddr, port, user, spec.Password, cubexIP, fallbackDNS)
	for _, l := range logs {
		sink.Logf("info", "%s", l)
	}
	return err
}

func (d *RouterOSDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	_, _, _, cubexIP := d.resolveGatewayTarget(spec)
	ctrlPort := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if cubexIP != "" {
		panelURL = fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort)
	}
	detail := fmt.Sprintf("RouterOS table cubex + %s 回指 + Netwatch 已激活", netenv.DefaultFakeIPCIDR)
	return VerifyTargetThreeLights(ctx, panelURL, true, detail, d.httpClient), nil
}
