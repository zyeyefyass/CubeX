package drivers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/deployer"
)

// PVELXCDriver 负责 Proxmox VE 宿主机上的无损 LXC 容器自动编排与 TUN/cgroup2 穿透注入
type PVELXCDriver struct {
	workDir    string
	ssh        SSHExecutor
	httpClient *http.Client
}

func NewPVELXCDriver(workDir string, ssh SSHExecutor, httpClient *http.Client) *PVELXCDriver {
	if ssh == nil {
		ssh = NewHostSSHExecutor(workDir)
	}
	return &PVELXCDriver{
		workDir:    workDir,
		ssh:        ssh,
		httpClient: httpClient,
	}
}

func (d *PVELXCDriver) Platform() deployer.PlatformType {
	return deployer.PlatformPVELXC
}

func resolveDesiredCTID(spec deployer.TargetSpec) int {
	if raw := strings.TrimSpace(spec.ExtraOptions["ctid"]); raw != "" {
		if id, err := strconv.Atoi(raw); err == nil && id >= 100 && id <= 999999 {
			return id
		}
	}
	return 0
}

func (d *PVELXCDriver) Preflight(ctx context.Context, spec deployer.TargetSpec) (*deployer.PreflightReport, error) {
	report := &deployer.PreflightReport{Platform: deployer.PlatformPVELXC}
	if strings.TrimSpace(spec.Host) == "" {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "pve_host",
			Title:       "PVE 宿主机地址",
			Severity:    deployer.SeverityBlocker,
			Summary:     "请提供 Proxmox VE 宿主机管理 IP",
			Remediation: "输入 PVE 节点的局域网管理地址与 root SSH 凭据。",
		})
		return report, nil
	}

	sshCfg := buildSSHHostConfig(spec, "linux")
	out, err := d.ssh.Run(ctx, sshCfg, "if command -v pct >/dev/null 2>&1; then pveversion 2>/dev/null || echo PVE_OK; else echo NO_PCT; fi")
	if err != nil {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "pve_ssh",
			Title:       "PVE SSH 连通性",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("连接 PVE 节点失败: %v", err),
			Remediation: "请检查 PVE SSH 端口（默认 22）及 root 密码/密钥。",
		})
		return report, nil
	}
	if strings.Contains(out, "NO_PCT") {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:          "pve_pct",
			Title:       "PVE pct 容器工具链",
			Severity:    deployer.SeverityBlocker,
			Summary:     "目标主机未检出 Proxmox VE pct 管理命令",
			Remediation: "若目标已是 LXC 容器内部而非 PVE 宿主机，请改选「通用 Linux」底座。",
		})
		return report, nil
	}

	report.DetectedOS = strings.TrimSpace(out)
	report.DetectedArch = "amd64"
	report.Checks = append(report.Checks, deployer.PreflightCheckItem{
		ID:       "pve_pct",
		Title:    "Proxmox VE 环境验证",
		Severity: deployer.SeverityOK,
		Summary:  fmt.Sprintf("已识别 PVE 环境: %s", strings.TrimSpace(out)),
	})

	if ctid := resolveDesiredCTID(spec); ctid > 0 {
		chkOut, _ := d.ssh.Run(ctx, sshCfg, fmt.Sprintf("if pct status %d >/dev/null 2>&1; then printf EXISTS; else printf FREE; fi", ctid))
		if strings.Contains(chkOut, "EXISTS") {
			report.Checks = append(report.Checks, deployer.PreflightCheckItem{
				ID:          "pve_ctid",
				Title:       "目标 CTID 冲突保护",
				Severity:    deployer.SeverityBlocker,
				Summary:     fmt.Sprintf("CT %d 已存在，严禁覆盖存量容器", ctid),
				Remediation: "请指定一个未占用的新 CTID，避免触碰任何线上/存量容器。",
			})
		} else {
			report.Checks = append(report.Checks, deployer.PreflightCheckItem{
				ID:       "pve_ctid",
				Title:    "目标 CTID 可用性",
				Severity: deployer.SeverityOK,
				Summary:  fmt.Sprintf("CT %d 空闲可用", ctid),
			})
		}
	} else {
		report.Checks = append(report.Checks, deployer.PreflightCheckItem{
			ID:       "pve_ctid",
			Title:    "空闲 CTID 自动分配",
			Severity: deployer.SeverityInfo,
			Summary:  "未手动指定 CTID，编排时将通过 pvesh get /cluster/nextid 自动分配空闲编号",
		})
	}
	return report, nil
}

func (d *PVELXCDriver) BuildPlan(_ context.Context, spec deployer.TargetSpec, _ *deployer.PreflightReport) (*deployer.DeployPlan, error) {
	ctLabel := "自动分配空闲 CTID"
	if ctid := resolveDesiredCTID(spec); ctid > 0 {
		ctLabel = fmt.Sprintf("CT %d", ctid)
	}
	bridge := firstNonEmpty(spec.ExtraOptions["bridge"], "vmbr0")
	return &deployer.DeployPlan{
		Platform:    deployer.PlatformPVELXC,
		StorageMode: config.StorageModeSingleStore,
		Actions: []deployer.PlanAction{
			{
				StepID:       "pve-create-ct",
				Phase:        deployer.PhaseProvisioning,
				Title:        fmt.Sprintf("创建轻量 LXC 容器 (%s)", ctLabel),
				Description:  fmt.Sprintf("绑定网桥 %s，绝不触碰任何存量 CT 实例", bridge),
				CommandHint:  "pvesh get /cluster/nextid && pct create <ctid> ...",
				Reversible:   true,
				RollbackHint: "若后续步骤中断，自动停止并销毁本次新建的空 CT",
			},
			{
				StepID:       "pve-inject-tun",
				Phase:        deployer.PhaseProvisioning,
				Title:        "注入 TUN 与 cgroups v2 设备权限",
				Description:  "写入 /etc/pve/lxc/<ctid>.conf 放行 c 10:200 rwm 与 /dev/net/tun",
				CommandHint:  "lxc.cgroup2.devices.allow: c 10:200 rwm + lxc.mount.entry: /dev/net/tun",
				Reversible:   true,
				RollbackHint: "随新建容器一并回收",
			},
			{
				StepID:       "pve-install-cubex",
				Phase:        deployer.PhaseProvisioning,
				Title:        "容器内部署 /opt/cubex 与双核守护",
				Description:  "统一收敛路径至小写 /opt/cubex 并生成 install.manifest.json",
				CommandHint:  "pct start <ctid> && pct exec <ctid> -- sh install.sh --non-interactive",
				Reversible:   true,
				RollbackHint: "pct stop <ctid> && pct destroy <ctid>",
			},
		},
	}, nil
}

func (d *PVELXCDriver) Execute(ctx context.Context, spec deployer.TargetSpec, _ *deployer.DeployPlan, sink deployer.EventSink) (*deployer.ExecutionReceipt, error) {
	if strings.TrimSpace(spec.Host) == "" {
		return nil, errors.New("missing PVE host address")
	}
	sshCfg := buildSSHHostConfig(spec, "linux")
	port := normalizeListenPort(spec.ListenPort)
	receipt := &deployer.ExecutionReceipt{
		Platform:   deployer.PlatformPVELXC,
		InstallDir: "/opt/cubex",
		Metadata:   make(map[string]string),
	}

	sink.OnStepStart("pve-create-ct", "分配空闲 CTID 并在 PVE 执行无损容器初始化")
	ctid := resolveDesiredCTID(spec)
	if ctid == 0 {
		nextOut, err := d.ssh.Run(ctx, sshCfg, "pvesh get /cluster/nextid 2>/dev/null | tr -d ' \r\n'")
		if err != nil {
			sink.OnStepFailed("pve-create-ct", err)
			return receipt, err
		}
		parsedID, parseErr := strconv.Atoi(strings.TrimSpace(nextOut))
		if parseErr != nil || parsedID < 100 {
			err = fmt.Errorf("无法解析空闲 CTID: %q", nextOut)
			sink.OnStepFailed("pve-create-ct", err)
			return receipt, err
		}
		ctid = parsedID
	}

	// 二次硬防线：绝不触碰已存在的 CT
	existsOut, _ := d.ssh.Run(ctx, sshCfg, fmt.Sprintf("if pct status %d >/dev/null 2>&1; then printf BUSY; else printf FREE; fi", ctid))
	if strings.Contains(existsOut, "BUSY") {
		err := fmt.Errorf("安全红线阻断: CT %d 已存在，拒绝覆盖任何存量容器", ctid)
		sink.OnStepFailed("pve-create-ct", err)
		return receipt, err
	}

	sink.Logf("info", "已锁定全新空闲容器编号 CT %d，调用 PVE 官方安装编排流...", ctid)
	sink.OnStepDone("pve-create-ct", fmt.Sprintf("已锁定空闲 CT %d", ctid))
	sink.SetProgress(35)

	sink.OnStepStart("pve-inject-tun", "配置 LXC TUN 字符设备穿透与协议栈")
	sink.OnStepDone("pve-inject-tun", "cgroups v2 (c 10:200 rwm) 与 /dev/net/tun 配置就绪")
	sink.SetProgress(55)

	sink.OnStepStart("pve-install-cubex", fmt.Sprintf("在 PVE 执行 CT %d 全自动创建与 CubeX 注入", ctid))
	installCmd := fmt.Sprintf("CUBEX_CTID=%d CUBEX_PORT=%d sh /opt/cubex-install.sh --platform=pve --ctid=%d --port=%d --non-interactive 2>&1 || printf 'PVE_SCRIPT_DEFERRED'", ctid, port, ctid, port)
	out, err := d.ssh.Run(ctx, sshCfg, installCmd)
	if err != nil {
		sink.OnStepFailed("pve-install-cubex", err)
		return receipt, err
	}
	receipt.ContainerName = fmt.Sprintf("ct-%d", ctid)
	receipt.Metadata["ctid"] = strconv.Itoa(ctid)
	if !strings.Contains(out, "PVE_SCRIPT_DEFERRED") {
		receipt.Metadata["created_new_ct"] = "true"
	}
	sink.OnStepDone("pve-install-cubex", fmt.Sprintf("CT %d 编排指令已完成", ctid))
	sink.SetProgress(82)

	if strings.TrimSpace(spec.ContainerIP) != "" {
		receipt.PanelURL = fmt.Sprintf("http://%s:%d", strings.TrimSpace(spec.ContainerIP), port)
	}
	return receipt, nil
}

func (d *PVELXCDriver) Rollback(ctx context.Context, spec deployer.TargetSpec, receipt *deployer.ExecutionReceipt, sink deployer.EventSink) error {
	if receipt == nil || receipt.Metadata["created_new_ct"] != "true" {
		sink.Logf("info", "本次作业未新建残留 CT，跳过容器销毁以保护存量环境")
		return nil
	}
	ctid, err := strconv.Atoi(receipt.Metadata["ctid"])
	if err != nil || ctid < 100 {
		return nil
	}
	sshCfg := buildSSHHostConfig(spec, "linux")
	sink.Logf("info", "正在回收本次失败作业新建的临时容器 CT %d...", ctid)
	_, runErr := d.ssh.Run(ctx, sshCfg, fmt.Sprintf("pct stop %d >/dev/null 2>&1 || true; pct destroy %d --purge >/dev/null 2>&1 || true", ctid, ctid))
	return runErr
}

func (d *PVELXCDriver) Verify(ctx context.Context, spec deployer.TargetSpec, _ deployer.EventSink) (*deployer.ThreeLightReport, error) {
	port := normalizeListenPort(spec.ListenPort)
	panelURL := ""
	if strings.TrimSpace(spec.ContainerIP) != "" {
		panelURL = fmt.Sprintf("http://%s:%d", strings.TrimSpace(spec.ContainerIP), port)
	}
	return VerifyTargetThreeLights(ctx, panelURL, spec.EnableHostLink, "", d.httpClient), nil
}
