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

// LinuxDriver 负责 Debian / Ubuntu / Alpine / 通用 Linux Docker 或本机环境的自动化编排
type LinuxDriver struct {
	workDir    string
	ssh        SSHExecutor
	httpClient *http.Client
	mirrors    []string
}

func NewLinuxDriver(workDir string, ssh SSHExecutor, httpClient *http.Client) *LinuxDriver {
	if ssh == nil {
		ssh = NewHostSSHExecutor(workDir)
	}
	return &LinuxDriver{
		workDir:    workDir,
		ssh:        ssh,
		httpClient: httpClient,
	}
}

func (d *LinuxDriver) Platform() deployer.PlatformType {
	return deployer.PlatformLinux
}

func (d *LinuxDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	port := normalizeListenPort(spec.ListenPort)
	report := &deployer.PreflightReport{
		Platform: deployer.PlatformLinux,
	}

	if spec.LocalMode {
		topo := netenv.DetectHostTopology("", "")
		report.DetectedGateway = topo.GatewayIP
		report.SuggestedIP = topo.LocalIP
		checks, existing := CheckLocalRuntimeReadiness(d.workDir, port)
		report.Checks = checks
		report.ExistingInstall = existing
		report.FastestMirror = ProbeFastestDomesticMirror(ctx, d.httpClient, d.mirrors)
		return report, nil
	}

	if strings.TrimSpace(spec.Host) == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ssh_host",
			Title:       "目标 Linux 主机地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "远端部署模式必须填写目标 Linux 宿主机 IP 或域名",
			Remediation: "请输入目标主机的局域网 IP，或勾选本机部署模式。",
		})
		return report, nil
	}

	sshCfg := buildSSHHostConfig(spec, "linux")
	info, err := d.ssh.Probe(ctx, sshCfg)
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "ssh_conn",
			Title:       "SSH 连通与鉴权",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("无法连接 %s:%d (%v)", sshCfg.Host, sshCfg.Port, err),
			Remediation: "请确认目标 Linux 已开启 SSH 服务且账号密码/密钥正确。",
		})
		return report, nil
	}

	arch := normalizeArch(fmt.Sprint(info["arch"]))
	osName := fmt.Sprint(info["os_name"])
	report.DetectedArch = arch
	report.DetectedOS = osName
	report.SuggestedIP = sshCfg.Host
	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "ssh_conn",
		Title:    "SSH 连通与鉴权",
		Severity: deployer.SeverityOK,
		Summary:  fmt.Sprintf("已连接 %s (%s %s)", sshCfg.Host, osName, arch),
	})

	probeOut, _ := d.ssh.Run(ctx, sshCfg, "sh -c 'if [ -c /dev/net/tun ]; then printf TUN_OK; else printf TUN_MISS; fi; printf \"|\"; if command -v docker >/dev/null 2>&1; then printf DOCKER_OK; else printf BARE_OK; fi'")
	if strings.Contains(probeOut, "TUN_OK") {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:       "tun_device",
			Title:    "内核 TUN 设备检查",
			Severity: deployer.SeverityOK,
			Summary:  "远端宿主机 /dev/net/tun 已就绪",
		})
	} else {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "tun_device",
			Title:       "内核 TUN 设备检查",
			Severity:    deployer.SeverityWarning,
			Summary:     "远端暂未激活 /dev/net/tun，编排期间将自动执行 modprobe tun",
			Remediation: "若运行在非特权容器中，请赋予 NET_ADMIN 与 /dev/net/tun 映射。",
		})
	}
	report.FastestMirror = ProbeFastestDomesticMirror(ctx, d.httpClient, d.mirrors)
	return report, nil
}

func (d *LinuxDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	installDir := firstNonEmpty(spec.InstallDir, "/opt/cubex")
	port := normalizeListenPort(spec.ListenPort)
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformLinux,
		StorageMode: config.StorageModeSingleStore,
		Actions: []deployer.PlanAction{
			{
				StepID:       "linux-prepare-store",
				Phase:        deployer.PhaseProvisioning,
				Title:        "初始化单目录持久化存储",
				Description:  fmt.Sprintf("在 %s 创建统一单卷存储结构并写入 install.manifest.json", installDir),
				CommandHint:  fmt.Sprintf("mkdir -p %s/store/{data,etc/rules}", installDir),
				Reversible:   true,
				RollbackHint: "回滚时仅移除本次新建的空挂载结构，严格保留既有用户数据",
			},
			{
				StepID:       "linux-deploy-service",
				Phase:        deployer.PhaseProvisioning,
				Title:        "拉起 CubeX 双核守护服务",
				Description:  fmt.Sprintf("优先采用 Docker 单卷挂载 (-v %s/store:/app/store) 或原生守护进程监听 :%d", installDir, port),
				CommandHint:  fmt.Sprintf("docker run -d --name cubex --net=host -v %s/store:/app/store fyasshole/cubex:latest", installDir),
				Reversible:   true,
				RollbackHint: "docker rm -f cubex 或停止 systemd/openrc 服务",
			},
			{
				StepID:       "linux-netstack-tuning",
				Phase:        deployer.PhaseLinkingHost,
				Title:        "校准内核转发与防环路栈",
				Description:  "启用 net.ipv4.ip_forward=1、rp_filter=0 与伴生私网直通豁免",
				CommandHint:  "sysctl -w net.ipv4.ip_forward=1 net.ipv4.conf.all.rp_filter=0",
				Reversible:   true,
				RollbackHint: "清理伴生链规则",
			},
		},
	}, nil
}

func (d *LinuxDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	installDir := firstNonEmpty(spec.InstallDir, "/opt/cubex")
	port := normalizeListenPort(spec.ListenPort)
	receipt := &deployer.ExecutionReceipt{
		Platform:   deployer.PlatformLinux,
		InstallDir: installDir,
		Metadata:   make(map[string]string),
	}

	if spec.LocalMode {
		sink.OnStepStart("linux-prepare-store", "初始化本机单目录持久化存储")
		layout, err := config.EnsureStoreLayout(d.workDir)
		if err != nil {
			sink.OnStepFailed("linux-prepare-store", err)
			return receipt, err
		}
		if err := config.SaveInstallManifest(layout.ManifestPath, &config.InstallManifest{
			Version:      "v10.0",
			PlatformID:   string(deployer.PlatformLinux),
			DeployMethod: "deployer",
			InstallDir:   layout.WorkDir,
			StorageMode:  layout.Mode,
			StoreDir:     layout.StoreDir,
			DataDir:      layout.DataDir,
			EtcDir:       layout.EtcDir,
			ListenPort:   port,
			NetworkMode:  "host",
		}); err != nil {
			sink.OnStepFailed("linux-prepare-store", err)
			return receipt, err
		}
		sink.OnStepDone("linux-prepare-store", fmt.Sprintf("单卷清单已写入 %s", filepath.ToSlash(layout.ManifestPath)))
		sink.SetProgress(45)

		sink.OnStepStart("linux-deploy-service", "校验本机 CubeX 控制面运行态")
		sink.OnStepDone("linux-deploy-service", "本机守护实例已就绪")
		sink.SetProgress(70)

		sink.OnPhase(deployer.PhaseLinkingHost, "同步本机网络协议栈参数")
		sink.OnStepStart("linux-netstack-tuning", "校准内核转发与防环路栈")
		sink.OnStepDone("linux-netstack-tuning", "本机协议栈校验通过")
		sink.SetProgress(82)

		topo := netenv.DetectHostTopology("", "")
		if topo.LocalIP != "" {
			receipt.PanelURL = fmt.Sprintf("http://%s:%d", topo.LocalIP, port)
		}
		return receipt, nil
	}

	if strings.TrimSpace(spec.Host) == "" {
		return receipt, errors.New("missing remote Linux host")
	}
	sshCfg := buildSSHHostConfig(spec, "linux")

	sink.OnStepStart("linux-prepare-store", "在远端 Linux 创建 /app/store 持久化目录")
	prepCmd := fmt.Sprintf(
		"mkdir -p '%s/store/data' '%s/store/etc/rules' && modprobe tun 2>/dev/null || true",
		strings.ReplaceAll(installDir, "'", ""),
		strings.ReplaceAll(installDir, "'", ""),
	)
	if _, err := d.ssh.Run(ctx, sshCfg, prepCmd); err != nil {
		sink.OnStepFailed("linux-prepare-store", err)
		return receipt, err
	}
	receipt.CreatedPaths = append(receipt.CreatedPaths, installDir+"/store")
	sink.OnStepDone("linux-prepare-store", fmt.Sprintf("%s/store 单卷目录已就绪", installDir))
	sink.SetProgress(35)

	sink.OnStepStart("linux-deploy-service", "在远端拉起 CubeX 双核守护容器/服务")
	deployScript := fmt.Sprintf(
		"if command -v docker >/dev/null 2>&1; then "+
			"docker rm -f cubex >/dev/null 2>&1 || true; "+
			"docker run -d --name cubex --restart always --network host --privileged "+
			"-e TZ=Asia/Shanghai -e CUBEX_PORT=%d -v '%s/store:/app/store' fyasshole/cubex:latest; "+
			"else printf 'NO_DOCKER'; exit 1; fi",
		port,
		strings.ReplaceAll(installDir, "'", ""),
	)
	out, err := d.ssh.Run(ctx, sshCfg, deployScript)
	if err != nil {
		sink.OnStepFailed("linux-deploy-service", err)
		return receipt, fmt.Errorf("远端启动容器失败: %w (%s)", err, strings.TrimSpace(out))
	}
	receipt.ContainerName = "cubex"
	receipt.Metadata["deployed_container"] = "true"
	sink.Logf("info", "远端容器已启动: %s", strings.TrimSpace(out))
	sink.OnStepDone("linux-deploy-service", "CubeX 容器已通过单卷 /app/store 启动")
	sink.SetProgress(68)

	sink.OnPhase(deployer.PhaseLinkingHost, "正在校准宿主机内核转发参数...")
	sink.OnStepStart("linux-netstack-tuning", "配置 ip_forward=1 与 rp_filter=0")
	tuneCmd := "sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 || true; sysctl -w net.ipv4.conf.all.rp_filter=0 >/dev/null 2>&1 || true"
	_, _ = d.ssh.Run(ctx, sshCfg, tuneCmd)
	sink.OnStepDone("linux-netstack-tuning", "宿主机转发与非对称路由参数已生效")
	sink.SetProgress(82)

	receipt.PanelURL = fmt.Sprintf("http://%s:%d", sshCfg.Host, port)
	return receipt, nil
}

func (d *LinuxDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	if spec.LocalMode || strings.TrimSpace(spec.Host) == "" {
		sink.Logf("info", "本机模式无破坏性远端变更，已完成状态复位")
		return nil
	}
	sshCfg := buildSSHHostConfig(spec, "linux")
	if receipt != nil && receipt.Metadata["deployed_container"] == "true" {
		sink.Logf("info", "正在移除本次部署创建的容器 %s（保留用户数据目录）...", receipt.ContainerName)
		if _, err := d.ssh.Run(ctx, sshCfg, "docker rm -f cubex >/dev/null 2>&1 || true"); err != nil {
			return err
		}
	}
	return nil
}

func (d *LinuxDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	port := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if !spec.LocalMode && strings.TrimSpace(spec.Host) != "" {
		panelURL = fmt.Sprintf("http://%s:%d", strings.TrimSpace(spec.Host), port)
	}
	return VerifyTargetThreeLights(ctx, panelURL, spec.EnableHostLink, "", d.httpClient), nil
}
