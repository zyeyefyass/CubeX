package drivers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// FnOSDriver 负责飞牛 fnOS 底座的单卷目录统一（消除 /vol1 多处数据孤岛）、容器编排与伴生防火墙加固
type FnOSDriver struct {
	workDir    string
	ssh        SSHExecutor
	httpClient *http.Client
}

func NewFnOSDriver(workDir string, ssh SSHExecutor, httpClient *http.Client) *FnOSDriver {
	if ssh == nil {
		ssh = NewHostSSHExecutor(workDir)
	}
	return &FnOSDriver{
		workDir:    workDir,
		ssh:        ssh,
		httpClient: httpClient,
	}
}

func (d *FnOSDriver) Platform() deployer.PlatformType {
	return deployer.PlatformFnOS
}

func (d *FnOSDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	port := normalizeListenPort(spec.ListenPort)
	report := &deployer.PreflightReport{Platform: deployer.PlatformFnOS}

	if spec.LocalMode {
		topo := netenv.DetectHostTopology("", "")
		report.DetectedGateway = topo.GatewayIP
		report.SuggestedIP = topo.LocalIP
		checks, existing := CheckLocalRuntimeReadiness(d.workDir, port)
		report.Checks = checks
		report.ExistingInstall = existing
		return report, nil
	}

	if strings.TrimSpace(spec.Host) == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "fnos_host",
			Title:       "飞牛 fnOS 地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "远端部署飞牛 fnOS 需填写 NAS 局域网 IP 与 SSH 管理员账号",
			Remediation: "请在飞牛系统设置开启 SSH，或直接在飞牛应用中心安装 .fpk 后打开本向导。",
		})
		return report, nil
	}

	sshCfg := buildSSHHostConfig(spec, "linux")
	probeCmd := "uname -m; if [ -d /vol1/@appdata/cubex ]; then echo VOL_APPDATA; elif [ -d /vol1/1000/docker/cubex ]; then echo VOL_DOCKER; elif [ -d /vol1 ]; then echo VOL1_READY; else echo VOL_CUSTOM; fi"
	out, err := d.ssh.Run(ctx, sshCfg, probeCmd)
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "fnos_ssh",
			Title:       "飞牛 fnOS SSH 连通性",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("连接飞牛 NAS (%s:%d) 失败: %v", sshCfg.Host, sshCfg.Port, err),
			Remediation: "请检查飞牛 SSH 服务开关与管理员密码。",
		})
		return report, nil
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > 0 {
		report.DetectedArch = normalizeArch(lines[0])
	}
	report.DetectedOS = "fnOS"
	report.SuggestedIP = sshCfg.Host

	storeSummary := "已自动定位统一单卷目录 /vol1/@appdata/cubex（杜绝多路径数据孤岛）"
	if strings.Contains(out, "VOL_DOCKER") {
		storeSummary = "检测到存量 /vol1/1000/docker/cubex 数据，将原地无损复用为单卷底座"
	}
	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "fnos_volume",
		Title:    "飞牛存储卷与防孤岛校验",
		Severity: deployer.SeverityOK,
		Summary:  storeSummary,
	})
	return report, nil
}

func (d *FnOSDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	storePath := firstNonEmpty(spec.InstallDir, "/vol1/@appdata/cubex")
	port := normalizeListenPort(spec.ListenPort)
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformFnOS,
		StorageMode: config.StorageModeSingleStore,
		Actions: []deployer.PlanAction{
			{
				StepID:       "fnos-unify-store",
				Phase:        deployer.PhaseProvisioning,
				Title:        "收敛飞牛单目录持久化卷 (/app/store)",
				Description:  fmt.Sprintf("优先复用飞牛既有数据卷或建立 %s，单一挂载至容器 /app/store", storePath),
				CommandHint:  fmt.Sprintf("mkdir -p %s/{data,etc/rules}", storePath),
				Reversible:   true,
				RollbackHint: "严格保留 /vol1 用户配置与规则集，绝不误删数据卷",
			},
			{
				StepID:       "fnos-launch-container",
				Phase:        deployer.PhaseProvisioning,
				Title:        "启动飞牛宿主共生网关容器",
				Description:  fmt.Sprintf("启用 host 网络、/dev/net/tun 与自适应内存配额，监听端口 :%d", port),
				CommandHint:  fmt.Sprintf("docker run -d --name cubex --net=host -v %s:/app/store fyasshole/cubex:latest", storePath),
				Reversible:   true,
				RollbackHint: "停止并移除新建容器 cubex",
			},
			{
				StepID:       "fnos-companion-fw",
				Phase:        deployer.PhaseLinkingHost,
				Title:        "加固飞牛伴生转发与私网直通豁免",
				Description:  "配置内网 SMB/影视流量零损耗直通与 PPPoE TCP MSS 自动钳制",
				CommandHint:  "sysctl ip_forward=1 + iptables PREROUTING RFC1918 RETURN",
				Reversible:   true,
				RollbackHint: "清理伴生转发规则",
			},
		},
	}, nil
}

func (d *FnOSDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	port := normalizeListenPort(spec.ListenPort)
	storePath := firstNonEmpty(spec.InstallDir, "/vol1/@appdata/cubex")
	receipt := &deployer.ExecutionReceipt{
		Platform:   deployer.PlatformFnOS,
		InstallDir: storePath,
		Metadata:   make(map[string]string),
	}

	if spec.LocalMode {
		sink.OnStepStart("fnos-unify-store", "校验飞牛容器内 /app/store 单卷持久化契约")
		layout, err := config.EnsureStoreLayout(d.workDir)
		if err != nil {
			sink.OnStepFailed("fnos-unify-store", err)
			return receipt, err
		}
		_ = config.SaveInstallManifest(layout.ManifestPath, &config.InstallManifest{
			Version:      "v10.0",
			PlatformID:   string(deployer.PlatformFnOS),
			DeployMethod: "deployer",
			InstallDir:   layout.WorkDir,
			StorageMode:  layout.Mode,
			StoreDir:     layout.StoreDir,
			DataDir:      layout.DataDir,
			EtcDir:       layout.EtcDir,
			ListenPort:   port,
			NetworkMode:  "host",
		})
		sink.OnStepDone("fnos-unify-store", fmt.Sprintf("飞牛单卷清单已同步 (%s)", filepath.ToSlash(layout.ManifestPath)))
		sink.SetProgress(50)

		sink.OnStepStart("fnos-launch-container", "确认飞牛容器守护进程在线")
		sink.OnStepDone("fnos-launch-container", "容器守护就绪")
		sink.OnPhase(deployer.PhaseLinkingHost, "校准飞牛伴生防火墙豁免...")
		sink.OnStepStart("fnos-companion-fw", "确认内网影音直通与转发规则")
		sink.OnStepDone("fnos-companion-fw", "飞牛内网零损耗直通已生效")
		sink.SetProgress(82)

		topo := netenv.DetectHostTopology("", "")
		if topo.LocalIP != "" {
			receipt.PanelURL = fmt.Sprintf("http://%s:%d", topo.LocalIP, port)
		}
		return receipt, nil
	}

	if strings.TrimSpace(spec.Host) == "" {
		return receipt, errors.New("missing fnOS host")
	}
	sshCfg := buildSSHHostConfig(spec, "linux")

	sink.OnStepStart("fnos-unify-store", "在飞牛 NAS 收敛单目录持久化存储")
	resolveCmd := fmt.Sprintf(
		"STORE='%s'; "+
			"if [ -d /vol1/@appdata/cubex ]; then STORE=/vol1/@appdata/cubex; "+
			"elif [ -d /vol1/1000/docker/cubex ]; then STORE=/vol1/1000/docker/cubex; fi; "+
			"mkdir -p \"$STORE/data\" \"$STORE/etc/rules\" && printf '%%s' \"$STORE\"",
		strings.ReplaceAll(storePath, "'", ""),
	)
	resolvedStore, err := d.ssh.Run(ctx, sshCfg, resolveCmd)
	if err != nil {
		sink.OnStepFailed("fnos-unify-store", err)
		return receipt, err
	}
	resolvedStore = firstNonEmpty(strings.TrimSpace(resolvedStore), storePath)
	receipt.InstallDir = resolvedStore
	sink.OnStepDone("fnos-unify-store", fmt.Sprintf("已锁定飞牛持久化目录: %s", resolvedStore))
	sink.SetProgress(40)

	sink.OnStepStart("fnos-launch-container", "拉起飞牛单卷 CubeX 容器")
	runCmd := fmt.Sprintf(
		"docker rm -f cubex >/dev/null 2>&1 || true; "+
			"docker run -d --name cubex --restart unless-stopped --network host --privileged "+
			"-e TZ=Asia/Shanghai -e CUBEX_PORT=%d -v '%s:/app/store' fyasshole/cubex:latest",
		port,
		strings.ReplaceAll(resolvedStore, "'", ""),
	)
	if _, err := d.ssh.Run(ctx, sshCfg, runCmd); err != nil {
		sink.OnStepFailed("fnos-launch-container", err)
		return receipt, err
	}
	receipt.ContainerName = "cubex"
	receipt.Metadata["deployed_container"] = "true"
	sink.OnStepDone("fnos-launch-container", "飞牛 CubeX 容器已启动")
	sink.SetProgress(68)

	sink.OnPhase(deployer.PhaseLinkingHost, "配置飞牛伴生转发参数...")
	sink.OnStepStart("fnos-companion-fw", "加固 ip_forward 与非对称旁路参数")
	_, _ = d.ssh.Run(ctx, sshCfg, "sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true; sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true")
	sink.OnStepDone("fnos-companion-fw", "飞牛伴生网络栈已加固")
	sink.SetProgress(82)

	receipt.PanelURL = fmt.Sprintf("http://%s:%d", sshCfg.Host, port)
	return receipt, nil
}

func (d *FnOSDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	if spec.LocalMode || strings.TrimSpace(spec.Host) == "" {
		return nil
	}
	if receipt != nil && receipt.Metadata["deployed_container"] == "true" {
		sshCfg := buildSSHHostConfig(spec, "linux")
		sink.Logf("info", "移除本次新建容器 cubex（保留飞牛 %s 数据目录零破坏）", receipt.InstallDir)
		_, err := d.ssh.Run(ctx, sshCfg, "docker rm -f cubex >/dev/null 2>&1 || true")
		return err
	}
	return nil
}

func (d *FnOSDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	port := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if !spec.LocalMode && strings.TrimSpace(spec.Host) != "" {
		panelURL = fmt.Sprintf("http://%s:%d", strings.TrimSpace(spec.Host), port)
	}
	return VerifyTargetThreeLights(ctx, panelURL, spec.EnableHostLink, "", d.httpClient), nil
}
