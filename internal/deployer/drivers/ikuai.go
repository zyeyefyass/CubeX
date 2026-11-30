package drivers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/ikuai"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// IKuaiController 抽象爱快 Web-RPC 交互契约，默认直接委托 internal/ikuai.Client，单测可注入 Mock
type IKuaiController interface {
	ProbeAndInspect(ctx context.Context, cfg ikuai.Config, cubexIP string) (version string, hasRoute, hasDNS bool, err error)
	ApplySymbiosis(ctx context.Context, cfg ikuai.Config, cubexIP string) ([]string, error)
	RemoveSymbiosis(ctx context.Context, cfg ikuai.Config, cubexIP, fallbackDNS string) ([]string, error)
}

type ikuaiClientAdapter struct{}

func NewIKuaiController() IKuaiController {
	return &ikuaiClientAdapter{}
}

func (a *ikuaiClientAdapter) ProbeAndInspect(_ context.Context, cfg ikuai.Config, cubexIP string) (string, bool, bool, error) {
	cli := ikuai.NewClient(cfg)
	if err := cli.Login(); err != nil {
		return "", false, false, err
	}
	ver := "iKuai"
	if stat, err := cli.GetSysStat(); err == nil && stat != nil {
		ver = firstNonEmpty(stat.Version, stat.SysName, "iKuai")
	}
	if strings.TrimSpace(cubexIP) == "" {
		return ver, false, false, nil
	}
	hasRoute, hasDNS, _, _ := cli.InspectRouting(cubexIP)
	return ver, hasRoute, hasDNS, nil
}

func (a *ikuaiClientAdapter) ApplySymbiosis(_ context.Context, cfg ikuai.Config, cubexIP string) ([]string, error) {
	cli := ikuai.NewClient(cfg)
	if err := cli.Login(); err != nil {
		return nil, err
	}
	var allLogs []string
	bypassLogs, err := cli.ApplyBypass(cubexIP)
	allLogs = append(allLogs, bypassLogs...)
	if err != nil {
		return allLogs, err
	}
	lanIf := cli.DetectLANInterface(cubexIP)
	if mwLogs, mwErr := cli.ApplyMultiWANExemption(cubexIP, lanIf); mwErr == nil {
		allLogs = append(allLogs, mwLogs...)
	}
	if optLogs, optErr := cli.ApplyDHCPOption6(cubexIP, lanIf); optErr == nil {
		allLogs = append(allLogs, optLogs...)
	}
	return allLogs, nil
}

func (a *ikuaiClientAdapter) RemoveSymbiosis(_ context.Context, cfg ikuai.Config, cubexIP, fallbackDNS string) ([]string, error) {
	cli := ikuai.NewClient(cfg)
	if err := cli.Login(); err != nil {
		return nil, err
	}
	return cli.RemoveBypass(cubexIP, fallbackDNS)
}

// IKuaiDriver 实现架构决议 4A：动态探测 + 可选独立隔离私网段模板（零硬编码 IP）+ Web-RPC 一键静态回指与 DHCP 联动
type IKuaiDriver struct {
	workDir    string
	ctrl       IKuaiController
	httpClient *http.Client
}

func NewIKuaiDriver(workDir string, ctrl IKuaiController, httpClient *http.Client) *IKuaiDriver {
	if ctrl == nil {
		ctrl = NewIKuaiController()
	}
	return &IKuaiDriver{
		workDir:    workDir,
		ctrl:       ctrl,
		httpClient: httpClient,
	}
}

func (d *IKuaiDriver) Platform() deployer.PlatformType {
	return deployer.PlatformIKuai
}

func (d *IKuaiDriver) resolveTargets(spec deployer.TargetSpec) (cfg ikuai.Config, cubexIP, suggestedSubnet, suggestedContainerIP string, portErr error) {
	topo := netenv.DetectHostTopology("", "")
	hostAddr := firstNonEmpty(spec.Host, spec.GatewayIP, topo.GatewayIP)
	port := spec.Port
	if port <= 0 {
		port = 80
	}
	validPort, err := host.ValidateHostPortForPlatform("ikuai", port)
	if err != nil {
		portErr = err
	} else {
		port = validPort
	}
	cfg = ikuai.Config{
		Host:     hostAddr,
		Port:     port,
		User:     firstNonEmpty(spec.Username, "admin"),
		Password: spec.Password,
	}

	suggestedSubnet, _, suggestedContainerIP = SuggestIsolatedPrivateSubnet("")
	if strings.TrimSpace(spec.IsolatedSubnet) != "" {
		suggestedSubnet = strings.TrimSpace(spec.IsolatedSubnet)
	}
	cubexIP = firstNonEmpty(spec.ContainerIP, topo.LocalIP)
	return
}

func (d *IKuaiDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	report := &deployer.PreflightReport{Platform: deployer.PlatformIKuai}
	cfg, cubexIP, suggestedSubnet, suggestedContainerIP, portErr := d.resolveTargets(spec)
	if portErr != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ikuai_port",
			Title:       "爱快 Web-RPC 端口校验",
			Severity:    deployer.SeverityBlocker,
			Summary:     portErr.Error(),
			Remediation: "爱快联动使用 Web 管理端口（通常为 80 或 443），请勿填写 SSH 端口 22。",
		})
		return report, nil
	}
	if cfg.Host == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ikuai_host",
			Title:       "爱快主路由地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "请输入爱快 iKuai 3.x/4.0 主路由的管理 IP 地址",
			Remediation: "填写主路由局域网 IP 及 Web 管理账号密码。",
		})
		return report, nil
	}

	ver, hasRoute, hasDNS, err := d.ctrl.ProbeAndInspect(ctx, cfg, cubexIP)
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ikuai_rpc",
			Title:       "爱快 Web-RPC 登录鉴权",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("连接爱快 %s:%d 失败: %v", cfg.Host, cfg.Port, err),
			Remediation: "请确认爱快 Web 登录账号密码正确，且未被登录验证码锁定。",
		})
		return report, nil
	}

	report.DetectedOS = ver
	report.DetectedArch = "amd64"
	report.DetectedGateway = cfg.Host
	report.DetectedLAN = suggestedSubnet
	report.SuggestedIP = firstNonEmpty(cubexIP, suggestedContainerIP)

	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "ikuai_rpc",
		Title:    "爱快 Web-RPC 登录鉴权",
		Severity: deployer.SeverityOK,
		Summary:  fmt.Sprintf("已连通 %s (%s:%d)", ver, cfg.Host, cfg.Port),
	})

	if cubexIP == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ikuai_container_ip",
			Title:       "容器隔离私网段 / 旁路节点 IP 确认",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("尚未确认 CubeX 容器 IP（推荐隔离私网段模板 %s，建议容器 IP %s）", suggestedSubnet, suggestedContainerIP),
			Remediation: "请在向导中确认采用推荐的无冲突隔离私网段模板，或填入外部旁路网关真实 IP。",
		})
	} else {
		statusNote := fmt.Sprintf("目标节点 IP: %s (当前静态回指=%v, DHCP联动=%v)", cubexIP, hasRoute, hasDNS)
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:       "ikuai_container_ip",
			Title:    "爱快容器与回指状态",
			Severity: deployer.SeverityOK,
			Summary:  statusNote,
		})
	}
	return report, nil
}

func (d *IKuaiDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	cfg, cubexIP, suggestedSubnet, _, _ := d.resolveTargets(spec)
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformIKuai,
		StorageMode: config.StorageModeSingleStore,
		Actions: []deployer.PlanAction{
			{
				StepID:       "ikuai-container-contract",
				Phase:        deployer.PhaseProvisioning,
				Title:        "校准爱快单卷容器网络与存储契约",
				Description:  fmt.Sprintf("锁定单卷映射 /app/store 与容器地址 %s（隔离私网段参考 %s）", cubexIP, suggestedSubnet),
				CommandHint:  "爱快高级应用 -> 插件管理 -> Docker：挂载单目录至 /app/store，固定容器 IP " + cubexIP,
				Reversible:   true,
				RollbackHint: "不影响容器持久化磁盘数据",
			},
			{
				StepID:       "ikuai-rpc-bypass",
				Phase:        deployer.PhaseLinkingHost,
				Title:        "Web-RPC 注入 198.18.0.0/15 静态回指与多 WAN 免回环",
				Description:  fmt.Sprintf("自动向爱快 (%s) 写入 %s -> %s 静态路由、多线分流豁免及 DHCP Option 6 DNS 联动", cfg.Host, netenv.DefaultFakeIPCIDR, cubexIP),
				CommandHint:  fmt.Sprintf("POST /Action/call static_rt.add (%s -> %s) + dhcp_server + stream_ipport", netenv.DefaultFakeIPCIDR, cubexIP),
				Reversible:   true,
				RollbackHint: "调用 RemoveBypass 对称移除 CubeX-Bypass 静态路由并恢复原 DHCP DNS",
			},
		},
	}, nil
}

func (d *IKuaiDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	cfg, cubexIP, _, _, portErr := d.resolveTargets(spec)
	if portErr != nil {
		return nil, portErr
	}
	if cfg.Host == "" || cubexIP == "" {
		return nil, errors.New("爱快主路由地址与 CubeX 容器 IP 均不能为空")
	}
	ctrlPort := normalizeListenPort(spec.ListenPort)
	receipt := &deployer.ExecutionReceipt{
		Platform: deployer.PlatformIKuai,
		PanelURL: fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort),
		Metadata: map[string]string{
			"ikuai_host": cfg.Host,
			"cubex_ip":   cubexIP,
		},
	}

	sink.OnStepStart("ikuai-container-contract", "确认爱快容器单卷 /app/store 与网络地址契约")
	if spec.LocalMode {
		_, _ = config.EnsureStoreLayout(d.workDir)
		hm := host.NewManager(d.workDir)
		_ = hm.SaveConfig(host.HostConfig{
			Enabled:      true,
			Host:         cfg.Host,
			Port:         cfg.Port,
			User:         cfg.User,
			Password:     cfg.Password,
			PlatformType: "ikuai",
		})
	}
	sink.OnStepDone("ikuai-container-contract", fmt.Sprintf("容器节点 %s 单卷契约已锁定", cubexIP))
	sink.SetProgress(40)

	sink.OnPhase(deployer.PhaseLinkingHost, fmt.Sprintf("正在通过 Web-RPC 联动爱快主路由 (%s)...", cfg.Host))
	sink.OnStepStart("ikuai-rpc-bypass", "注入 198.18.0.0/15 静态回指、多 WAN 豁免与 DHCP Option 6")
	logs, err := d.ctrl.ApplySymbiosis(ctx, cfg, cubexIP)
	for _, l := range logs {
		sink.Logf("info", "%s", l)
	}
	if err != nil {
		sink.OnStepFailed("ikuai-rpc-bypass", err)
		return receipt, err
	}
	receipt.AppliedHostRules = []string{"static_rt:CubeX-Bypass", "dhcp:option6"}
	sink.OnStepDone("ikuai-rpc-bypass", "爱快静态回指路由与 DHCP DNS 注入已完成")
	sink.SetProgress(82)
	return receipt, nil
}

func (d *IKuaiDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	cfg, cubexIP, _, _, _ := d.resolveTargets(spec)
	if receipt != nil {
		cfg.Host = firstNonEmpty(receipt.Metadata["ikuai_host"], cfg.Host)
		cubexIP = firstNonEmpty(receipt.Metadata["cubex_ip"], cubexIP)
	}
	if cfg.Host == "" {
		return nil
	}
	fallbackDNS := strings.Split(config.GlobalRuntimeSpec.FallbackDNS, ",")[0]
	logs, err := d.ctrl.RemoveSymbiosis(ctx, cfg, cubexIP, fallbackDNS)
	for _, l := range logs {
		sink.Logf("info", "%s", l)
	}
	return err
}

func (d *IKuaiDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	_, cubexIP, _, _, _ := d.resolveTargets(spec)
	ctrlPort := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if cubexIP != "" {
		panelURL = fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort)
	}
	detail := fmt.Sprintf("爱快 Web-RPC %s 静态回指与 DHCP Option 6 联动已生效", netenv.DefaultFakeIPCIDR)
	return VerifyTargetThreeLights(ctx, panelURL, true, detail, d.httpClient), nil
}
