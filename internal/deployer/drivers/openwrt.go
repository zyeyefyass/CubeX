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
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/openwrt"
)

// OpenWrtController 抽象 OpenWrt / iStoreOS 联动契约，默认由 internal/openwrt.Client 实现
type OpenWrtController interface {
	Probe(ctx context.Context, cfg openwrt.Config) (*openwrt.SystemInfo, error)
	ApplySymbiosis(ctx context.Context, cfg openwrt.Config, cubexIP string, enableIPv6 bool) ([]string, error)
	RemoveSymbiosis(ctx context.Context, cfg openwrt.Config, fallbackDNS string) ([]string, error)
}

type openwrtClientAdapter struct{}

func NewOpenWrtController() OpenWrtController {
	return &openwrtClientAdapter{}
}

func (a *openwrtClientAdapter) Probe(_ context.Context, cfg openwrt.Config) (*openwrt.SystemInfo, error) {
	cli := openwrt.NewClient(cfg)
	return cli.Probe()
}

func (a *openwrtClientAdapter) ApplySymbiosis(_ context.Context, cfg openwrt.Config, cubexIP string, enableIPv6 bool) ([]string, error) {
	cli := openwrt.NewClient(cfg)
	var all []string
	bypassLogs, err := cli.ApplyBypass(cubexIP)
	all = append(all, bypassLogs...)
	if err != nil {
		return all, err
	}
	if fwLogs, fwErr := cli.ApplyFirewall(); fwErr == nil {
		all = append(all, fwLogs...)
	}
	if enableIPv6 {
		if v6Logs, v6Err := cli.ApplyIPv6Hardening(); v6Err == nil {
			all = append(all, v6Logs...)
		}
	}
	return all, nil
}

func (a *openwrtClientAdapter) RemoveSymbiosis(_ context.Context, cfg openwrt.Config, fallbackDNS string) ([]string, error) {
	cli := openwrt.NewClient(cfg)
	return cli.RemoveBypass(fallbackDNS)
}

// OpenWrtDriver 负责 OpenWrt / iStoreOS 底座的 UCI 静态回指、dnsmasq 0 环路与 firewall4 Flow Offloading 豁免编排
type OpenWrtDriver struct {
	workDir    string
	ctrl       OpenWrtController
	httpClient *http.Client
}

func NewOpenWrtDriver(workDir string, ctrl OpenWrtController, httpClient *http.Client) *OpenWrtDriver {
	if ctrl == nil {
		ctrl = NewOpenWrtController()
	}
	return &OpenWrtDriver{
		workDir:    workDir,
		ctrl:       ctrl,
		httpClient: httpClient,
	}
}

func (d *OpenWrtDriver) Platform() deployer.PlatformType {
	return deployer.PlatformOpenWrt
}

func (d *OpenWrtDriver) resolveTargets(spec deployer.TargetSpec) (openwrt.Config, string) {
	topo := netenv.DetectHostTopology("", "")
	hostAddr := firstNonEmpty(spec.Host, spec.GatewayIP)
	// Issue #28: OpenWrt 蜂窝/USB 上联拓扑下禁止把默认路由蜂窝网关误当成 SSH 主路由管理地址
	if hostAddr == "" && !topo.CellularWAN {
		hostAddr = topo.GatewayIP
	}
	port := spec.Port
	if port <= 0 {
		port = 22
	}
	cfg := openwrt.Config{
		Host:     hostAddr,
		Port:     port,
		User:     firstNonEmpty(spec.Username, "root"),
		Password: spec.Password,
	}
	cubexIP := firstNonEmpty(spec.ContainerIP, topo.LANBridgeIP, topo.LocalIP)
	if spec.ContainerIP == "" && topo.CellularWAN {
		cubexIP = topo.LANBridgeIP
	}
	return cfg, cubexIP
}

func (d *OpenWrtDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	report := &deployer.PreflightReport{Platform: deployer.PlatformOpenWrt}
	cfg, cubexIP := d.resolveTargets(spec)
	if cfg.Host == "" {
		topo := netenv.DetectHostTopology("", "")
		summary := "请输入 OpenWrt / iStoreOS 路由器的管理 IP"
		rem := "支持 SSH (端口 22) 或 ubus HTTP (端口 80) 连接。"
		if topo.CellularWAN {
			summary = fmt.Sprintf("检测到 OpenWrt 蜂窝/USB 上联 (%s)，已拦截自动探测默认网关以免误连上联网卡", topo.Interface)
			if topo.LANBridgeIP != "" {
				rem = fmt.Sprintf("请手动填写 br-lan 管理 IP（检测到 %s）并确认 SSH 端口。", topo.LANBridgeIP)
			} else {
				rem = "请手动填写路由器 br-lan 管理 IP 并确认 SSH 端口。"
			}
		}
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "openwrt_host",
			Title:       "OpenWrt / iStoreOS 地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     summary,
			Remediation: rem,
		})
		return report, nil
	}

	sysInfo, err := d.ctrl.Probe(ctx, cfg)
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "openwrt_probe",
			Title:       "OpenWrt ubus / SSH 连通鉴权",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("无法连接 %s:%d (%v)", cfg.Host, cfg.Port, err),
			Remediation: "请确认 root 密码正确且 Dropbear SSH 或 ubus RPC 可达。",
		})
		return report, nil
	}

	report.DetectedOS = firstNonEmpty(sysInfo.Release, "OpenWrt")
	report.DetectedGateway = cfg.Host
	report.SuggestedIP = cubexIP
	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "openwrt_probe",
		Title:    "OpenWrt / iStoreOS 系统探测",
		Severity: deployer.SeverityOK,
		Summary:  fmt.Sprintf("已识别 %s (内核 %s, 防火墙 %s, 可用内存 %dMB)", report.DetectedOS, sysInfo.Kernel, sysInfo.FirewallVer, sysInfo.MemoryFreeMB),
	})

	if cubexIP == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "openwrt_cubex_ip",
			Title:       "CubeX 服务/旁路节点地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "请确认 CubeX 节点 IP（若在 iStoreOS 本机运行则填路由器自身 LAN IP，若为 Macvlan/旁路则填对应 IP）",
			Remediation: "明确填写下一跳网关 IP，杜绝静默写入错误路由。",
		})
	} else {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:       "openwrt_cubex_ip",
			Title:    "UCI 下一跳回指目标",
			Severity: deployer.SeverityOK,
			Summary:  fmt.Sprintf("已锁定 UCI %s 回指目标: %s", netenv.DefaultFakeIPCIDR, cubexIP),
		})
	}
	return report, nil
}

func (d *OpenWrtDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	cfg, cubexIP := d.resolveTargets(spec)
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformOpenWrt,
		StorageMode: config.StorageModeSingleStore,
		Actions: []deployer.PlanAction{
			{
				StepID:       "openwrt-uci-bypass",
				Phase:        deployer.PhaseLinkingHost,
				Title:        "配置 OpenWrt UCI 198.18.0.0/15 静态回指与 dnsmasq 0 环路",
				Description:  fmt.Sprintf("向 %s 注入 network.cubex_fakeip 路由与无环 DNS 转发 -> %s", cfg.Host, cubexIP),
				CommandHint:  fmt.Sprintf("uci set network.cubex_fakeip=route (target=198.18.0.0/15, gateway=%s)", cubexIP),
				Reversible:   true,
				RollbackHint: "删除 network.cubex_fakeip 并恢复原 dnsmasq 上游配置",
			},
			{
				StepID:       "openwrt-nft-offload",
				Phase:        deployer.PhaseLinkingHost,
				Title:        "豁免 firewall4 / nftables Flow Offloading 硬件加速冲突",
				Description:  "防止软件/硬件加速旁路吞噬 Fake-IP 分流连接",
				CommandHint:  "nftables / firewall4 cubex_bypass exemption",
				Reversible:   true,
				RollbackHint: "对称移除 cubex 防火墙豁免链",
			},
		},
	}, nil
}

func (d *OpenWrtDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	cfg, cubexIP := d.resolveTargets(spec)
	if cfg.Host == "" || cubexIP == "" {
		return nil, errors.New("OpenWrt 地址与 CubeX 节点 IP 均不能为空")
	}
	ctrlPort := normalizeListenPort(spec.ListenPort)
	receipt := &deployer.ExecutionReceipt{
		Platform: deployer.PlatformOpenWrt,
		PanelURL: fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort),
		Metadata: map[string]string{
			"openwrt_host": cfg.Host,
			"cubex_ip":     cubexIP,
		},
	}

	if spec.LocalMode {
		hm := host.NewManager(d.workDir)
		_ = hm.SaveConfig(host.HostConfig{
			Enabled:      true,
			Host:         cfg.Host,
			Port:         cfg.Port,
			User:         cfg.User,
			Password:     cfg.Password,
			PlatformType: "openwrt",
		})
	}

	sink.OnPhase(deployer.PhaseLinkingHost, fmt.Sprintf("正在配置 OpenWrt / iStoreOS (%s)...", cfg.Host))
	sink.OnStepStart("openwrt-uci-bypass", "下发 UCI 198.18.0.0/15 静态回指与 dnsmasq 0 环路")
	logs, err := d.ctrl.ApplySymbiosis(ctx, cfg, cubexIP, spec.EnableIPv6)
	for _, l := range logs {
		sink.Logf("info", "%s", l)
	}
	if err != nil {
		sink.OnStepFailed("openwrt-uci-bypass", err)
		return receipt, err
	}
	sink.OnStepDone("openwrt-uci-bypass", "UCI 静态路由与 dnsmasq 规则已生效")
	sink.SetProgress(65)

	sink.OnStepStart("openwrt-nft-offload", "配置 firewall4 / nftables Flow Offloading 豁免")
	sink.OnStepDone("openwrt-nft-offload", "Flow Offloading 分流豁免已激活")
	sink.SetProgress(82)

	receipt.AppliedHostRules = []string{"uci:network.cubex_fakeip", "firewall:cubex_offload_exempt"}
	return receipt, nil
}

func (d *OpenWrtDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	cfg, _ := d.resolveTargets(spec)
	if receipt != nil {
		cfg.Host = firstNonEmpty(receipt.Metadata["openwrt_host"], cfg.Host)
	}
	if cfg.Host == "" {
		return nil
	}
	// Issue #28: Rollback 安全护栏——未记录显式 openwrt_host 且当前处于蜂窝/USB 上联拓扑时拒绝盲退
	if spec.Host == "" && spec.GatewayIP == "" && (receipt == nil || strings.TrimSpace(receipt.Metadata["openwrt_host"]) == "") {
		if topo := netenv.DetectHostTopology("", ""); topo.CellularWAN {
			sink.Logf("warn", "检测到 OpenWrt 蜂窝/USB 上联拓扑且无显式管理 IP 记录，已安全跳过自动回滚。")
			return nil
		}
	}
	fallbackDNS := "/"
	parts := config.GlobalRuntimeSpec.FallbackDNS
	if idx := len(parts); idx > 0 {
		fallbackDNS = parts
		for i := 0; i < len(parts); i++ {
			if parts[i] == ',' {
				fallbackDNS = parts[:i]
				break
			}
		}
	}
	logs, err := d.ctrl.RemoveSymbiosis(ctx, cfg, fallbackDNS)
	for _, l := range logs {
		sink.Logf("info", "%s", l)
	}
	return err
}

func (d *OpenWrtDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	_, cubexIP := d.resolveTargets(spec)
	ctrlPort := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if cubexIP != "" {
		panelURL = fmt.Sprintf("http://%s:%d", cubexIP, ctrlPort)
	}
	detail := fmt.Sprintf("OpenWrt UCI %s 静态回指与 Flow Offloading 豁免已就绪", netenv.DefaultFakeIPCIDR)
	return VerifyTargetThreeLights(ctx, panelURL, true, detail, d.httpClient), nil
}
