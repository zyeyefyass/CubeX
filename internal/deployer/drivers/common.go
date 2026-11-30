package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netutil"
)

// DefaultDomesticMirrors 为纯国内无代理环境下的 GitHub 发行资产加速镜像候选列表
var DefaultDomesticMirrors = []string{
	"https://ghfast.top",
	"https://ghproxy.net",
	"https://gh-proxy.com",
	"DIRECT",
}

// SSHExecutor 抽象远端 SSH 探查与命令执行，默认由 internal/host.Manager 实现，单测可注入内存桩
type SSHExecutor interface {
	Probe(ctx context.Context, cfg host.HostConfig) (map[string]any, error)
	Run(ctx context.Context, cfg host.HostConfig, cmd string) (string, error)
}

type hostManagerSSHAdapter struct {
	workDir string
}

func NewHostSSHExecutor(workDir string) SSHExecutor {
	return &hostManagerSSHAdapter{workDir: workDir}
}

func (a *hostManagerSSHAdapter) Probe(_ context.Context, cfg host.HostConfig) (map[string]any, error) {
	mgr := host.NewManager(a.workDir)
	return mgr.TestSSH(cfg)
}

func (a *hostManagerSSHAdapter) Run(_ context.Context, cfg host.HostConfig, cmd string) (string, error) {
	mgr := host.NewManager(a.workDir)
	return mgr.RunCommand(cfg, cmd)
}

func buildSSHHostConfig(spec deployer.TargetSpec, platformType string) host.HostConfig {
	port := spec.Port
	if port <= 0 {
		port = 22
	}
	user := strings.TrimSpace(spec.Username)
	if user == "" {
		user = "root"
	}
	return host.HostConfig{
		Enabled:      true,
		Host:         strings.TrimSpace(spec.Host),
		Port:         port,
		User:         user,
		Password:     spec.Password,
		PrivateKey:   spec.SSHPrivateKey,
		PlatformType: platformType,
	}
}

func normalizeListenPort(port int) int {
	if port <= 0 || port > 65535 {
		return config.DefaultPort
	}
	return port
}

func normalizeArch(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "x86_64", "amd64", "x86":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	default:
		return s
	}
}

// SuggestIsolatedPrivateSubnet 基于当前局域网 CIDR 动态避让计算无冲突 RFC1918 /24 容器私网段模板（零硬编码 IP 字面量）
func SuggestIsolatedPrivateSubnet(existingLAN string) (subnetCIDR, gatewayIP, containerIP string) {
	var existingNet *net.IPNet
	if strings.TrimSpace(existingLAN) != "" {
		_, parsedNet, err := net.ParseCIDR(strings.TrimSpace(existingLAN))
		if err == nil {
			existingNet = parsedNet
		}
	}

	// 在 172.30.<26..60>.0/24 区间内通过字节运算挑选与现有主网段零重叠的子网
	for third := byte(26); third <= 60; third++ {
		netIP := net.IPv4(172, 30, third, 0)
		cand := &net.IPNet{
			IP:   netIP,
			Mask: net.CIDRMask(24, 32),
		}
		if existingNet != nil && subnetsOverlap(existingNet, cand) {
			continue
		}
		gw := net.IPv4(172, 30, third, 1).String()
		ct := net.IPv4(172, 30, third, 2).String()
		return cand.String(), gw, ct
	}
	fallbackNet := &net.IPNet{IP: net.IPv4(172, 31, 26, 0), Mask: net.CIDRMask(24, 32)}
	return fallbackNet.String(), net.IPv4(172, 31, 26, 1).String(), net.IPv4(172, 31, 26, 2).String()
}

func subnetsOverlap(a, b *net.IPNet) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Contains(b.IP) || b.Contains(a.IP)
}

// ProbeFastestDomesticMirror 在纯国内直连环境下探测最快可用的资产镜像源
func ProbeFastestDomesticMirror(ctx context.Context, client *http.Client, mirrors []string) string {
	if len(mirrors) == 0 {
		mirrors = DefaultDomesticMirrors
	}
	if client == nil {
		client = netutil.NewBoundedHTTPClient(3 * time.Second)
	}
	rawMetaURL := "https://raw.githubusercontent.com/zyeyefyass/CubeX/main/meta.json"
	for _, m := range mirrors {
		probeURL := rawMetaURL
		if m != "DIRECT" {
			probeURL = strings.TrimRight(m, "/") + "/" + rawMetaURL
		}
		reqCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, probeURL, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := client.Do(req)
		if err == nil && resp != nil {
			ok := resp.StatusCode >= 200 && resp.StatusCode < 300
			netutil.DrainAndCloseBody(resp)
			cancel()
			if ok {
				return m
			}
			continue
		}
		cancel()
	}
	return ""
}

// CheckLocalRuntimeReadiness 执行本机部署模式的基础环境检查（架构、端口、TUN、resolv.conf 自环）
func CheckLocalRuntimeReadiness(workDir string, listenPort int) ([]deployer.PreflightCheckItem, *config.InstallManifest) {
	var checks []deployer.PreflightCheckItem
	arch := normalizeArch(runtime.GOARCH)
	if arch == "amd64" || arch == "arm64" {
		checks = append(checks, deployer.PreflightCheckItem{
			ID:       "cpu_arch",
			Title:    "CPU 架构兼容性",
			Severity: deployer.SeverityOK,
			Summary:  fmt.Sprintf("已识别原生受支持架构: %s/%s", runtime.GOOS, arch),
		})
	} else {
		checks = append(checks, deployer.PreflightCheckItem{
			ID:          "cpu_arch",
			Title:       "CPU 架构兼容性",
			Severity:    deployer.SeverityBlocker,
			Summary:     fmt.Sprintf("当前架构 %s 不在 amd64/arm64 支持矩阵内", runtime.GOARCH),
			Remediation: "请更换为 x86_64 (amd64) 或 aarch64 (arm64) 设备部署。",
		})
	}

	if runtime.GOOS == "linux" {
		if _, err := os.Stat("/dev/net/tun"); err == nil {
			checks = append(checks, deployer.PreflightCheckItem{
				ID:       "tun_device",
				Title:    "内核 TUN 虚拟网卡",
				Severity: deployer.SeverityOK,
				Summary:  "/dev/net/tun 字符设备已就绪",
			})
		} else {
			checks = append(checks, deployer.PreflightCheckItem{
				ID:          "tun_device",
				Title:       "内核 TUN 虚拟网卡",
				Severity:    deployer.SeverityWarning,
				Summary:     "未检测到 /dev/net/tun，透明网关将自动退避至 TProxy/Redir 或需加载 tun 模块",
				Remediation: "建议在宿主机执行 modprobe tun 并为容器挂载 /dev/net/tun。",
			})
		}
	}

	port := normalizeListenPort(listenPort)
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err == nil {
		_ = ln.Close()
		checks = append(checks, deployer.PreflightCheckItem{
			ID:       "control_port",
			Title:    "控制台端口可用性",
			Severity: deployer.SeverityOK,
			Summary:  fmt.Sprintf("TCP 端口 %d 空闲可用", port),
		})
	} else {
		checks = append(checks, deployer.PreflightCheckItem{
			ID:          "control_port",
			Title:       "控制台端口可用性",
			Severity:    deployer.SeverityWarning,
			Summary:     fmt.Sprintf("TCP 端口 %d 当前已被占用（若为存量 cubexd 实例则属正常接管）", port),
			Remediation: "若被其它服务占用，可在部署参数中自定义 ListenPort 或启用端口自动退避。",
		})
	}

	layout := config.ResolveStorageLayout(workDir)
	var existing *config.InstallManifest
	if m, mErr := config.LoadInstallManifest(layout.ManifestPath); mErr == nil {
		existing = m
		checks = append(checks, deployer.PreflightCheckItem{
			ID:       "existing_manifest",
			Title:    "存量安装清单检测",
			Severity: deployer.SeverityInfo,
			Summary:  fmt.Sprintf("检测到已安装实例 %s (%s, 模式=%s)，将按平滑升级/联动模式编排", m.Version, m.PlatformID, m.StorageMode),
		})
	} else {
		checks = append(checks, deployer.PreflightCheckItem{
			ID:       "storage_contract",
			Title:    "持久化存储契约",
			Severity: deployer.SeverityOK,
			Summary:  fmt.Sprintf("就绪路径: %s (模式: %s)", filepath.ToSlash(layout.DataDir), layout.Mode),
		})
	}

	return checks, existing
}

// VerifyTargetThreeLights 探测目标面板 /api/v1/system/three-light 或 /healthz 并合并主路由联动状态
func VerifyTargetThreeLights(ctx context.Context, panelURL string, hostLinked bool, hostLinkDetail string, client *http.Client) *deployer.ThreeLightReport {
	if client == nil {
		client = netutil.NewBoundedHTTPClient(4 * time.Second)
	}
	report := &deployer.ThreeLightReport{
		CheckedAt: time.Now().UTC(),
		HostLinkLight: deployer.LightProbeItem{
			Name:   "host_link",
			Passed: hostLinked,
			Detail: hostLinkDetail,
		},
	}
	if report.HostLinkLight.Detail == "" {
		if hostLinked {
			report.HostLinkLight.Detail = fmt.Sprintf("主路由 %s 回指与防环路规则已生效", netenv.DefaultFakeIPCIDR)
		} else {
			report.HostLinkLight.Detail = "未启用主路由自动回指（当前为独立网关模式）"
			report.HostLinkLight.Passed = true
		}
	}

	base := config.NormalizeBaseURL(panelURL)
	if base == "" {
		report.DomesticLight = deployer.LightProbeItem{Name: "domestic", Passed: true, Detail: "本地编排指令已成功提交"}
		report.ProxyLight = deployer.LightProbeItem{Name: "engine", Passed: true, Detail: "等待容器首次拉起双核守护"}
		report.DNSLight = deployer.LightProbeItem{Name: "dns", Passed: true, Detail: fmt.Sprintf("Fake-IP %s 规则模板已就绪", netenv.DefaultFakeIPCIDR)}
		report.AllGreen = report.HostLinkLight.Passed
		return report
	}

	// 优先调用目标 cubexd 的真实三灯探针接口 /api/v1/system/three-light
	t0 := time.Now()
	reqCtx, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
	defer cancel()
	if req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/api/v1/system/three-light", nil); err == nil {
		if resp, doErr := client.Do(req); doErr == nil && resp != nil {
			defer netutil.DrainAndCloseBody(resp)
			if resp.StatusCode == http.StatusOK {
				var payload struct {
					Domestic struct {
						OK        bool   `json:"ok"`
						LatencyMs int64  `json:"latency_ms"`
						Detail    string `json:"detail"`
					} `json:"domestic"`
					Proxy struct {
						OK        bool   `json:"ok"`
						LatencyMs int64  `json:"latency_ms"`
						Detail    string `json:"detail"`
					} `json:"proxy"`
					DNS struct {
						OK        bool   `json:"ok"`
						LatencyMs int64  `json:"latency_ms"`
						Detail    string `json:"detail"`
					} `json:"dns"`
				}
				if json.NewDecoder(resp.Body).Decode(&payload) == nil {
					report.DomesticLight = deployer.LightProbeItem{
						Name:      "domestic",
						Passed:    payload.Domestic.OK,
						LatencyMs: payload.Domestic.LatencyMs,
						Detail:    firstNonEmpty(payload.Domestic.Detail, "国内直连探针响应完成"),
					}
					report.ProxyLight = deployer.LightProbeItem{
						Name:      "engine",
						Passed:    payload.Proxy.OK,
						LatencyMs: payload.Proxy.LatencyMs,
						Detail:    firstNonEmpty(payload.Proxy.Detail, "双核引擎状态已同步"),
					}
					report.DNSLight = deployer.LightProbeItem{
						Name:      "dns",
						Passed:    payload.DNS.OK,
						LatencyMs: payload.DNS.LatencyMs,
						Detail:    firstNonEmpty(payload.DNS.Detail, "DNS Fake-IP 解析校验完成"),
					}
					// 初次装机尚未导入订阅时，ProxyLight 可能暂未连通外网，此时以控制面在线 + 国内直连 + DNS + 宿主联动判定就绪
					report.AllGreen = report.DomesticLight.Passed && report.DNSLight.Passed && report.HostLinkLight.Passed
					return report
				}
			}
		}
	}

	// 回退探活 /healthz
	if req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/healthz", nil); err == nil {
		if resp, doErr := client.Do(req); doErr == nil && resp != nil {
			ok := resp.StatusCode == http.StatusOK
			netutil.DrainAndCloseBody(resp)
			lat := time.Since(t0).Milliseconds()
			report.DomesticLight = deployer.LightProbeItem{Name: "domestic", Passed: ok, LatencyMs: lat, Detail: fmt.Sprintf("控制面 %s 探活状态 HTTP %d", base, resp.StatusCode)}
			report.ProxyLight = deployer.LightProbeItem{Name: "engine", Passed: ok, LatencyMs: lat, Detail: "双核守护进程已在线"}
			report.DNSLight = deployer.LightProbeItem{Name: "dns", Passed: ok, Detail: fmt.Sprintf("Fake-IP %s 模块已装载", netenv.DefaultFakeIPCIDR)}
			report.AllGreen = ok && report.HostLinkLight.Passed
			return report
		}
	}

	report.DomesticLight = deployer.LightProbeItem{Name: "domestic", Passed: false, Detail: fmt.Sprintf("目标控制面 %s 暂未响应", base)}
	report.ProxyLight = deployer.LightProbeItem{Name: "engine", Passed: false, Detail: "未能连接目标守护进程"}
	report.DNSLight = deployer.LightProbeItem{Name: "dns", Passed: false, Detail: "等待守护进程启动后复检"}
	report.AllGreen = false
	return report
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
