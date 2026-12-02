package deployer

import (
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// PlatformType 标识 CubeX 10.0 支持的 6 大目标部署底座
type PlatformType string

const (
	PlatformLinux    PlatformType = "linux"
	PlatformPVELXC   PlatformType = "pve_lxc"
	PlatformRouterOS PlatformType = "routeros"
	PlatformIKuai    PlatformType = "ikuai"
	PlatformOpenWrt  PlatformType = "openwrt"
	PlatformFnOS     PlatformType = "fnos"
)

// AllPlatforms 返回受支持的全部平台枚举
func AllPlatforms() []PlatformType {
	return []PlatformType{
		PlatformLinux,
		PlatformPVELXC,
		PlatformRouterOS,
		PlatformIKuai,
		PlatformOpenWrt,
		PlatformFnOS,
	}
}

// IsValid 校验平台标识是否合法
func (p PlatformType) IsValid() bool {
	switch p {
	case PlatformLinux, PlatformPVELXC, PlatformRouterOS, PlatformIKuai, PlatformOpenWrt, PlatformFnOS:
		return true
	default:
		return false
	}
}

// JobPhase 定义 Deployer 确定性状态机的生命周期阶段
type JobPhase string

const (
	PhaseIdle         JobPhase = "idle"
	PhasePreflight    JobPhase = "preflight"
	PhasePlanned      JobPhase = "planned"
	PhaseProvisioning JobPhase = "provisioning"
	PhaseLinkingHost  JobPhase = "linking_host"
	PhaseVerifying    JobPhase = "verifying"
	PhaseCompleted    JobPhase = "completed"
	PhaseFailed       JobPhase = "failed"
	PhaseRollingBack  JobPhase = "rolling_back"
	PhaseRolledBack   JobPhase = "rolled_back"
)

// IsTerminal 返回当前阶段是否为非运行稳态（允许发起新作业或回滚）
func (p JobPhase) IsTerminal() bool {
	switch p {
	case PhaseIdle, PhasePreflight, PhasePlanned, PhaseCompleted, PhaseFailed, PhaseRolledBack:
		return true
	default:
		return false
	}
}

// StepStatus 定义单个编排步骤的执行状态
type StepStatus string

const (
	StepPending    StepStatus = "pending"
	StepRunning    StepStatus = "running"
	StepSucceeded  StepStatus = "succeeded"
	StepSkipped    StepStatus = "skipped"
	StepFailed     StepStatus = "failed"
	StepRolledBack StepStatus = "rolled_back"
)

const RedactedPlaceholder = "******"

// TargetSpec 描述用户提交的目标底座连接参数与期望编排选项
// 注意：所有密码/私钥字段仅在内存执行期使用，落盘或返回快照前必须调用 Redacted()
type TargetSpec struct {
	Platform        PlatformType      `json:"platform"`
	LocalMode       bool              `json:"local_mode"`                 // 是否直接在当前本机环境编排
	Host            string            `json:"host,omitempty"`             // 远端宿主机或主路由 IP/域名（动态输入，零硬编码）
	Port            int               `json:"port,omitempty"`             // SSH / REST / Web-RPC 端口
	Username        string            `json:"username,omitempty"`         // 管理员账号
	Password        string            `json:"password,omitempty"`         // 仅内存态使用，快照脱敏
	SSHPrivateKey   string            `json:"ssh_private_key,omitempty"`  // 仅内存态使用，快照脱敏
	APIToken        string            `json:"api_token,omitempty"`        // 仅内存态使用，快照脱敏
	InstallDir      string            `json:"install_dir,omitempty"`      // 期望安装路径或挂载宿主机目录
	StorageMode     config.StorageMode `json:"storage_mode,omitempty"`    // 默认 single_store
	ListenPort      int               `json:"listen_port,omitempty"`      // 控制台端口（默认 2026）
	PreferredEngine string            `json:"preferred_engine,omitempty"` // "sing-box" | "mihomo"
	EnableHostLink  bool              `json:"enable_host_link"`           // 部署完成后自动注入主路由 198.18.0.0/15 回指与 DNS 联动
	EnableIPv6      bool              `json:"enable_ipv6"`                // 是否同步加固 IPv6 防 DNS 泄露
	IsolatedSubnet  string            `json:"isolated_subnet,omitempty"`  // 爱快/Macvlan 可选用户确认私网段 CIDR（严禁代码写死）
	ContainerIP     string            `json:"container_ip,omitempty"`     // 容器静态 IP（由拓扑避让计算并经用户确认）
	GatewayIP       string            `json:"gateway_ip,omitempty"`       // 主路由网关 IP（动态探测或用户确认）
	ExtraOptions    map[string]string `json:"extra_options,omitempty"`
}

// Secrets 提取当前目标配置中的非空敏感凭据，供日志脱敏器擦除
func (s TargetSpec) Secrets() []string {
	var out []string
	for _, v := range []string{s.Password, s.SSHPrivateKey, s.APIToken} {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" && trimmed != RedactedPlaceholder {
			out = append(out, trimmed)
		}
	}
	return out
}

// Redacted 返回擦除全部明文密钥后的安全副本，可安全序列化落盘或返回前端
func (s TargetSpec) Redacted() TargetSpec {
	cp := s
	cp.Host = ScrubSensitiveText(cp.Host)
	if strings.TrimSpace(cp.Password) != "" {
		cp.Password = RedactedPlaceholder
	}
	if strings.TrimSpace(cp.SSHPrivateKey) != "" {
		cp.SSHPrivateKey = RedactedPlaceholder
	}
	if strings.TrimSpace(cp.APIToken) != "" {
		cp.APIToken = RedactedPlaceholder
	}
	if len(s.ExtraOptions) > 0 {
		cp.ExtraOptions = make(map[string]string, len(s.ExtraOptions))
		for k, v := range s.ExtraOptions {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "pass") || strings.Contains(lk, "secret") || strings.Contains(lk, "token") || strings.Contains(lk, "key") {
				if strings.TrimSpace(v) != "" {
					cp.ExtraOptions[k] = RedactedPlaceholder
					continue
				}
			}
			cp.ExtraOptions[k] = ScrubSensitiveText(v)
		}
	}
	return cp
}

// CheckSeverity 标识预检项严重级别
type CheckSeverity string

const (
	SeverityOK      CheckSeverity = "ok"
	SeverityInfo    CheckSeverity = "info"
	SeverityWarning CheckSeverity = "warning"
	SeverityBlocker CheckSeverity = "blocker"
)

// PreflightCheckItem 表示单项部署前环境探测结果
type PreflightCheckItem struct {
	ID          string        `json:"id"`
	Title       string        `json:"title"`
	Severity    CheckSeverity `json:"severity"`
	Summary     string        `json:"summary"`
	Remediation string        `json:"remediation,omitempty"`
}

// PreflightReport 汇总目标底座只读预检结论
type PreflightReport struct {
	Platform        PlatformType          `json:"platform"`
	CheckedAt       time.Time             `json:"checked_at"`
	Ready           bool                  `json:"ready"`
	BlockerCount    int                   `json:"blocker_count"`
	WarningCount    int                   `json:"warning_count"`
	DetectedArch    string                `json:"detected_arch,omitempty"`
	DetectedOS      string                `json:"detected_os,omitempty"`
	DetectedLAN     string                `json:"detected_lan,omitempty"`
	DetectedGateway string                `json:"detected_gateway,omitempty"`
	SuggestedIP     string                `json:"suggested_ip,omitempty"`
	FastestMirror   string                `json:"fastest_mirror,omitempty"`
	ExistingInstall *config.InstallManifest `json:"existing_install,omitempty"`
	Checks          []PreflightCheckItem  `json:"checks"`
}

// PlanAction 描述 Dry-Run 计划中的单个原子编排步骤
type PlanAction struct {
	StepID      string `json:"step_id"`
	Phase       JobPhase `json:"phase"`
	Title       string `json:"title"`
	Description string `json:"description"`
	CommandHint string `json:"command_hint,omitempty"` // 面向用户透明展示的等效操作摘要（不含敏感凭据）
	Reversible  bool   `json:"reversible"`
	RollbackHint string `json:"rollback_hint,omitempty"`
}

// DeployPlan 为经用户审阅确认后方可执行的结构化部署计划
type DeployPlan struct {
	PlanID      string          `json:"plan_id"`
	Platform    PlatformType    `json:"platform"`
	CreatedAt   time.Time       `json:"created_at"`
	Target      TargetSpec      `json:"target"` // 始终为 Redacted 副本
	StorageMode config.StorageMode `json:"storage_mode"`
	Actions     []PlanAction    `json:"actions"`
}

// StepState 跟踪作业运行期每个步骤的实时状态与耗时
type StepState struct {
	StepID     string     `json:"step_id"`
	Title      string     `json:"title"`
	Phase      JobPhase   `json:"phase"`
	Status     StepStatus `json:"status"`
	Message    string     `json:"message,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	DurationMs int64      `json:"duration_ms,omitempty"`
}

// ExecutionReceipt 保存已执行变更的可逆回滚凭据（仅含非敏感资源标识）
type ExecutionReceipt struct {
	Platform         PlatformType      `json:"platform"`
	InstallDir       string            `json:"install_dir,omitempty"`
	ContainerName    string            `json:"container_name,omitempty"`
	CreatedPaths     []string          `json:"created_paths,omitempty"`
	AppliedHostRules []string          `json:"applied_host_rules,omitempty"`
	PanelURL         string            `json:"panel_url,omitempty"`
	Metadata         map[string]string `json:"metadata,omitempty"`
}

// LightProbeItem 表示三灯验收中的单灯检测结果
type LightProbeItem struct {
	Name      string `json:"name"`
	Passed    bool   `json:"passed"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Detail    string `json:"detail"`
}

// ThreeLightReport 汇总部署收尾阶段的四维闭环验收结果
type ThreeLightReport struct {
	CheckedAt     time.Time      `json:"checked_at"`
	AllGreen      bool           `json:"all_green"`
	DomesticLight LightProbeItem `json:"domestic_light"` // 国内直连可达性
	ProxyLight    LightProbeItem `json:"proxy_light"`    // 双核引擎 / 境外链路就绪度
	DNSLight      LightProbeItem `json:"dns_light"`      // Fake-IP 198.18.0.0/15 与防 DNS 泄露校验
	HostLinkLight LightProbeItem `json:"host_link_light"` // 主路由策略路由 / 回指就绪度
}

// JobSnapshot 为可持久化与对外返回的完整作业状态快照
type JobSnapshot struct {
	JobID       string            `json:"job_id"`
	PlanID      string            `json:"plan_id"`
	Platform    PlatformType      `json:"platform"`
	Phase       JobPhase          `json:"phase"`
	ProgressPct int               `json:"progress_pct"`
	Target      TargetSpec        `json:"target"` // 强制脱敏后保存
	Steps       []StepState       `json:"steps"`
	Receipt     *ExecutionReceipt `json:"receipt,omitempty"`
	Verification *ThreeLightReport `json:"verification,omitempty"`
	LastError   string            `json:"last_error,omitempty"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

// BootstrapInfo 为 Deployer 首页首次加载提供的零硬编码环境快照
type BootstrapInfo struct {
	Version           string                  `json:"version"`
	CoreVersions      map[string]string       `json:"core_versions"`
	OS                string                  `json:"os"`
	Arch              string                  `json:"arch"`
	TopologyReady     bool                    `json:"topology_ready"`
	TopologyWarning   string                  `json:"topology_warning,omitempty"`
	LocalIP           string                  `json:"local_ip,omitempty"`
	GatewayIP         string                  `json:"gateway_ip,omitempty"`
	SubnetCIDR        string                  `json:"subnet_cidr,omitempty"`
	FakeIPCIDR        string                  `json:"fake_ip_cidr"`
	InterfaceName     string                    `json:"interface_name,omitempty"`
	CubexLocalURL     string                    `json:"cubex_local_url,omitempty"`
	RouterFingerprint *netenv.RouterFingerprint `json:"router_fingerprint,omitempty"`
	StorageLayout     config.StoreLayout        `json:"storage_layout"`
	ExistingManifest  *config.InstallManifest `json:"existing_manifest,omitempty"`
	RegisteredDrivers []PlatformType          `json:"registered_drivers"`
	ActiveJob         *JobSnapshot            `json:"active_job,omitempty"`
}
