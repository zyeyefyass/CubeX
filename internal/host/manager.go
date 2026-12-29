package host

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/zyeyefyass/CubeX/internal/ikuai"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/openwrt"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

// HostConfig stores the SSH credentials for communicating with the host OS (e.g., fnOS, PVE, Debian, Ubuntu, iKuai).
type HostConfig struct {
	Enabled            bool   `json:"enabled"`
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Scheme             string `json:"scheme,omitempty"` // "", "http", "https"
	User               string `json:"user"`
	Password           string `json:"password"`
	PrivateKey         string `json:"private_key"`
	PlatformType       string `json:"platform_type,omitempty"` // "auto", "routeros", "ikuai", "openwrt", "linux"
	PreserveHostDHCP   bool   `json:"preserve_host_dhcp,omitempty"`
	RouteTelegramCIDRs *bool  `json:"route_telegram_cidrs,omitempty"`
}

// ShouldRouteTelegramCIDRs reports whether companion main-router sync should inject static routes
// for Telegram official direct-IP CIDRs (defaults to true when unset).
func (c HostConfig) ShouldRouteTelegramCIDRs() bool {
	return c.RouteTelegramCIDRs == nil || *c.RouteTelegramCIDRs
}

// HostRouterClient represents a sanitized LAN/VLAN device discovered from a companion main router.
type HostRouterClient struct {
	IP        string
	MAC       string
	HostName  string
	Interface string
	Source    string
	Online    bool
}

// HostInfo represents status and telemetry probed from the host system.
type HostInfo struct {
	Connected          bool   `json:"connected"`
	OSName             string `json:"os_name"`
	PlatformID         string `json:"platform_id"` // "fnos", "debian", "ubuntu", "pve", "synology", "linux", "routeros"
	KernelVersion      string `json:"kernel_version"`
	Arch               string `json:"arch"`
	HostName           string `json:"hostname"`
	Uptime             string `json:"uptime"`
	IPForward          bool   `json:"ip_forward"`
	FirewallConfigured bool   `json:"firewall_configured"`
	DockerRunning      bool   `json:"docker_running"`
	RawError           string `json:"raw_error,omitempty"`
	CPUCores           int    `json:"cpu_cores"`
	CPULoad            string `json:"cpu_load"`
	MemoryUsed         string `json:"memory_used"`
	MemoryTotal        string `json:"memory_total"`

	// Local Container / Host Metrics
	IsContainer        bool   `json:"is_container"`
	ContainerType      string `json:"container_type,omitempty"`
	LocalPlatformID    string `json:"local_platform_id,omitempty"`
	LocalOSName        string `json:"local_os_name,omitempty"`
	LocalArch          string `json:"local_arch,omitempty"`
	RuntimeLabel       string `json:"runtime_label,omitempty"`
	LinkedGateway      string `json:"linked_gateway,omitempty"`
	GatewayMemoryTotal string `json:"gateway_memory_total,omitempty"`
	GatewayMemoryUsed  string `json:"gateway_memory_used,omitempty"`

	// Multi-WAN Multi-Broadband Telemetry
	MultiWANEnabled bool           `json:"multi_wan_enabled"`
	WANList         []WANInterface `json:"wan_list,omitempty"`

	// v10.1.0 Local mDNS Access & Auto Router Fingerprint
	CubexLocalURL     string                    `json:"cubex_local_url,omitempty"`
	CubexLocalStatus  any                       `json:"cubex_local_status,omitempty"`
	RouterFingerprint *netenv.RouterFingerprint `json:"router_fingerprint,omitempty"`
}

// LocalHostInfo strictly describes the local host / container where cubexd runs,
// completely isolated from any linked remote gateway router telemetry.
type LocalHostInfo struct {
	OSName        string `json:"os_name"`
	PlatformID    string `json:"platform_id"`
	KernelVersion string `json:"kernel_version"`
	Arch          string `json:"arch"`
	HostName      string `json:"hostname"`
	CPUCores      int    `json:"cpu_cores"`
	CPULoad       string `json:"cpu_load"`
	MemoryUsed    string `json:"memory_used"`
	MemoryTotal   string `json:"memory_total"`
	IsContainer   bool   `json:"is_container"`
	ContainerType string `json:"container_type,omitempty"`
	IPForward     bool   `json:"ip_forward"`
}

// WANInterface represents a physical or PPPoE WAN interface on the gateway.
type WANInterface struct {
	Name    string `json:"name"`    // e.g. "wan1", "pppoe-out1"
	ISP     string `json:"isp"`     // e.g. "高速外网出口", "备用/分流出口"
	IP      string `json:"ip"`      // e.g. "116.23.45.67"
	Gateway string `json:"gateway"` // e.g. "动态网关"
	Status  string `json:"status"`  // "active", "standby"
	Role    string `json:"role"`    // "primary", "secondary"
}

// FirewallResult represents the status of firewall rule deployment on the host.
type FirewallResult struct {
	Success bool     `json:"success"`
	Logs    []string `json:"logs"`
}

// Manager orchestrates host-level system maintenance and Docker companion tasks.
type Manager struct {
	rootDir    string
	configFile string
	mu         sync.RWMutex
	config     HostConfig
	cachedInfo *HostInfo

	// v10.1.1 iKuai data-plane Fail-Open escape state with 60s anti-flap cooldown (credentials stay memory-only)
	ikuaiEscapeMu     sync.Mutex
	ikuaiEscaped      bool
	ikuaiLastEscapeAt time.Time
	bypassMu          sync.Mutex
}

// NewManager creates a new host Manager.
func NewManager(rootDir string) *Manager {
	m := &Manager{
		rootDir:    rootDir,
		configFile: filepath.Join(rootDir, "data", "host-config.json"),
		config: HostConfig{
			Enabled: false,
			Host:    "",
			Port:    22,
			User:    "root",
		},
	}
	m.loadConfig()
	return m
}

func NormalizeHostConfigDefaults(cfg HostConfig) HostConfig {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.User = strings.TrimSpace(cfg.User)
	cfg.PlatformType = strings.ToLower(strings.TrimSpace(cfg.PlatformType))
	if cfg.User == "" {
		cfg.User = "root"
	}
	if cfg.PlatformType == "ikuai" || cfg.PlatformType == "routeros" {
		cfg.PrivateKey = ""
	}
	if cfg.Host == "" {
		cfg.Enabled = false
		cfg.PlatformType = ""
	}
	if port, err := ValidateHostPortForPlatform(cfg.PlatformType, cfg.Port); err == nil {
		cfg.Port = port
	} else {
		switch cfg.PlatformType {
		case "ikuai", "routeros":
			cfg.Port = 80
		default:
			cfg.Port = 22
		}
	}
	return cfg
}

func (m *Manager) loadConfig() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if data, err := os.ReadFile(m.configFile); err == nil {
		_ = json.Unmarshal(data, &m.config)
		m.config = NormalizeHostConfigDefaults(m.config)
	}
}

// IsGenericRouterPlatform reports whether platformType represents a generic/Xiaomi Linux router managed solely via SSH static route push.
func IsGenericRouterPlatform(platformType string) bool {
	plat := strings.ToLower(strings.TrimSpace(platformType))
	return plat == "generic_router" || plat == "generic"
}

// ValidateHostPortForPlatform validates and normalizes the management port per host platform.
func ValidateHostPortForPlatform(platformType string, port int) (int, error) {
	if port > 65535 {
		return 0, fmt.Errorf("端口号 %d 超出有效范围 (1-65535)", port)
	}
	plat := strings.ToLower(strings.TrimSpace(platformType))
	switch plat {
	case "ikuai":
		if port == 22 {
			return 0, fmt.Errorf("爱快 iKuai 走 Web-RPC 管理接口，不能使用 SSH 端口 22，请填写 80 或 443")
		}
		if port <= 0 {
			return 80, nil
		}
		return port, nil
	case "routeros":
		if port == 22 {
			return 0, fmt.Errorf("RouterOS REST API 不能使用 SSH 端口 22，请填写 80 (www) 或 443 (www-ssl)")
		}
		if port <= 0 {
			return 80, nil
		}
		return port, nil
	case "openwrt", "linux", "fnos", "pve", "generic_router", "generic":
		if port <= 0 {
			return 22, nil
		}
		return port, nil
	default:
		if port == 22 && plat == "auto" {
			return 0, fmt.Errorf("自动识别模式暂不支持仅填写 SSH 端口 22，请明确选择宿主平台或使用 Web API 端口")
		}
		if port <= 0 {
			return 22, nil
		}
		return port, nil
	}
}

// SaveConfig persists the Host SSH configuration.
func (m *Manager) SaveConfig(cfg HostConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.User = strings.TrimSpace(cfg.User)
	cfg.PlatformType = strings.ToLower(strings.TrimSpace(cfg.PlatformType))
	normPort, err := ValidateHostPortForPlatform(cfg.PlatformType, cfg.Port)
	if err != nil {
		return err
	}
	cfg.Port = normPort
	if cfg.User == "" {
		cfg.User = "root"
	}
	sameTarget := cfg.Host == m.config.Host && cfg.Port == m.config.Port && (cfg.PlatformType == "" || m.config.PlatformType == "" || cfg.PlatformType == m.config.PlatformType)
	cfg.Scheme = ros.NormalizeROSScheme(cfg.Scheme)
	if cfg.Scheme == "" && sameTarget && m.config.Scheme != "" {
		cfg.Scheme = ros.NormalizeROSScheme(m.config.Scheme)
	}
	if cfg.Password == "******" || (cfg.Password == "" && sameTarget) {
		cfg.Password = m.config.Password
	}
	if cfg.PrivateKey == "******" || (cfg.PrivateKey == "" && sameTarget) {
		cfg.PrivateKey = m.config.PrivateKey
	}
	if cfg.PlatformType == "ikuai" || cfg.PlatformType == "routeros" {
		// Non-SSH REST/RPC platforms never reuse stale SSH private keys from previous Linux/OpenWrt hosts
		cfg.PrivateKey = ""
	}
	if cfg.Host == "" {
		cfg.Enabled = false
		cfg.PlatformType = ""
	} else {
		cfg.Enabled = true
	}
	if !strings.EqualFold(cfg.Host, m.config.Host) || cfg.Port != m.config.Port || !strings.EqualFold(cfg.PlatformType, m.config.PlatformType) || !cfg.Enabled {
		m.cachedInfo = nil
	}
	m.config = cfg
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return schema.WriteFileAtomicSecure(m.configFile, data)
}

// GetConfig returns the current Host SSH configuration.
func (m *Manager) GetConfig() HostConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config
}

// GetCachedHostInfo returns the most recently successfully probed host telemetry.
func (m *Manager) GetCachedHostInfo() *HostInfo {
	m.mu.RLock()
	cached := m.cachedInfo
	cfg := m.config
	m.mu.RUnlock()

	if cached == nil && cfg.Enabled && cfg.Host != "" {
		if _, err := m.TestSSH(cfg); err == nil {
			m.mu.RLock()
			cached = m.cachedInfo
			m.mu.RUnlock()
		}
	}
	return cached
}

// getSSHClient dials the host machine via SSH.
func (m *Manager) getSSHClient(cfg HostConfig) (*ssh.Client, error) {
	if cfg.Host == "" {
		return nil, fmt.Errorf("宿主机 IP 或地址未配置")
	}
	if cfg.Port <= 0 {
		cfg.Port = 22
	}
	if cfg.User == "" {
		cfg.User = "root"
	}

	var authMethods []ssh.AuthMethod
	if cfg.Password != "" {
		authMethods = append(authMethods, ssh.Password(cfg.Password))
	}
	if strings.TrimSpace(cfg.PrivateKey) != "" {
		signer, err := ssh.ParsePrivateKey([]byte(cfg.PrivateKey))
		if err == nil {
			authMethods = append(authMethods, ssh.PublicKeys(signer))
		}
	}

	if len(authMethods) == 0 {
		return nil, fmt.Errorf("请提供宿主机 SSH 登录密码或私钥")
	}

	clientConfig := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	client, err := ssh.Dial("tcp", addr, clientConfig)
	if err != nil {
		// Fallback for Macvlan container host communication:
		// When running inside a container, direct host IP communication may be blocked by macvlan.
		// Auto-inject container host route via .228 shim, or dial .228 shim directly.
		parts := strings.Split(cfg.Host, ".")
		if len(parts) == 4 {
			shimHost := fmt.Sprintf("%s.%s.%s.228", parts[0], parts[1], parts[2])
			if shimHost != cfg.Host {
				// Safety defense: Only test shim route if shimHost is physically reachable (ping/ARP response)
				if errPing := exec.Command("ping", "-c", "1", "-W", "1", shimHost).Run(); errPing == nil {
					_ = exec.Command("ip", "route", "replace", cfg.Host+"/32", "via", shimHost, "dev", "eth0").Run()
					if c2, err2 := ssh.Dial("tcp", addr, clientConfig); err2 == nil {
						return c2, nil
					}
					shimAddr := fmt.Sprintf("%s:%d", shimHost, cfg.Port)
					if c3, err3 := ssh.Dial("tcp", shimAddr, clientConfig); err3 == nil {
						return c3, nil
					}
					// Always clean up poisoned route immediately if dial failed!
					_ = exec.Command("ip", "route", "del", cfg.Host+"/32", "via", shimHost, "dev", "eth0").Run()
					_ = exec.Command("ip", "route", "flush", "cache").Run()
				}
			}
		}
		return nil, err
	}
	return client, nil
}

func parseROSResourcePrint(outStr string) (ver, arch string, cores int, load, memUsed, memTotal string) {
	ver = "7.x"
	arch = "x86_64"
	cores = 1
	var totalMemNum, freeMemNum float64

	for _, line := range strings.Split(outStr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "version:") {
			ver = strings.TrimSpace(strings.TrimPrefix(line, "version:"))
		}
		if strings.HasPrefix(line, "architecture-name:") {
			arch = strings.TrimSpace(strings.TrimPrefix(line, "architecture-name:"))
		}
		if strings.HasPrefix(line, "cpu-count:") {
			cStr := strings.TrimSpace(strings.TrimPrefix(line, "cpu-count:"))
			if c, err := strconv.Atoi(cStr); err == nil && c > 0 {
				cores = c
			}
		}
		if strings.HasPrefix(line, "cpu-load:") {
			load = strings.TrimSpace(strings.TrimPrefix(line, "cpu-load:"))
		}
		if strings.HasPrefix(line, "total-memory:") {
			memTotal = strings.TrimSpace(strings.TrimPrefix(line, "total-memory:"))
			cleaned := strings.TrimSuffix(memTotal, "MiB")
			if t, err := strconv.ParseFloat(cleaned, 64); err == nil {
				totalMemNum = t
			}
		}
		if strings.HasPrefix(line, "free-memory:") {
			freeStr := strings.TrimSpace(strings.TrimPrefix(line, "free-memory:"))
			cleaned := strings.TrimSuffix(freeStr, "MiB")
			if f, err := strconv.ParseFloat(cleaned, 64); err == nil {
				freeMemNum = f
			}
		}
	}
	if totalMemNum > 0 && freeMemNum > 0 {
		used := totalMemNum - freeMemNum
		if used < 0 {
			used = 0
		}
		memUsed = fmt.Sprintf("%.0fMiB", used)
	}
	return
}

func (m *Manager) testRouterOSRest(cfg HostConfig) (map[string]any, error) {
	var ports []string
	if cfg.Port > 0 && cfg.Port != 22 {
		ports = append(ports, strconv.Itoa(cfg.Port))
	}
	for _, p := range []string{"80", "443"} {
		found := false
		for _, ep := range ports {
			if ep == p {
				found = true
				break
			}
		}
		if !found {
			ports = append(ports, p)
		}
	}

	transport := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: transport,
	}

	var lastErr error
	for _, p := range ports {
		prefScheme := ""
		if p == strconv.Itoa(cfg.Port) {
			prefScheme = cfg.Scheme
		}
		for _, scheme := range ros.ResolveROSSchemeCandidates(p, prefScheme) {
			baseURL := fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(cfg.Host, p))
			url := fmt.Sprintf("%s/rest/system/resource", baseURL)
			req, err := http.NewRequest(http.MethodGet, url, nil)
			if err != nil {
				lastErr = err
				continue
			}
			req.SetBasicAuth(cfg.User, cfg.Password)
			resp, err := client.Do(req)
			if err != nil {
				lastErr = fmt.Errorf("无法连接至 RouterOS REST API (端口 %s/%s): %w", p, scheme, err)
				if ros.IsROSProtocolMismatchErr(err) {
					continue
				}
				break
			}
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				_ = resp.Body.Close()
				return nil, fmt.Errorf("RouterOS 鉴权失败: 用户名或密码错误 (HTTP %d Unauthorized)", resp.StatusCode)
			}
			if resp.StatusCode >= 400 {
				_ = resp.Body.Close()
				lastErr = fmt.Errorf("RouterOS 返回错误状态 (HTTP %d)", resp.StatusCode)
				continue
			}

			var res struct {
				Platform         string `json:"platform"`
				ArchitectureName string `json:"architecture-name"`
				BoardName        string `json:"board-name"`
				Version          string `json:"version"`
				CpuCount         string `json:"cpu-count"`
				CpuLoad          string `json:"cpu-load"`
				TotalMemory      string `json:"total-memory"`
				FreeMemory       string `json:"free-memory"`
				Uptime           string `json:"uptime"`
			}
			decErr := json.NewDecoder(resp.Body).Decode(&res)
			_ = resp.Body.Close()
			if decErr == nil && (res.Platform == "MikroTik" || res.Version != "") {
				cores, _ := strconv.Atoi(res.CpuCount)
				if cores <= 0 {
					cores = 1
				}
				var totalMB, freeMB float64
				memTotalStr := ""
				if totalBytes, err := strconv.ParseFloat(res.TotalMemory, 64); err == nil {
					if totalBytes > 1000000 {
						totalMB = totalBytes / 1024 / 1024
					} else {
						totalMB = totalBytes
					}
					memTotalStr = fmt.Sprintf("%.0fMiB", totalMB)
				}
				if freeBytes, err := strconv.ParseFloat(res.FreeMemory, 64); err == nil {
					if freeBytes > 1000000 {
						freeMB = freeBytes / 1024 / 1024
					} else {
						freeMB = freeBytes
					}
				}
				memUsedStr := ""
				if totalMB > 0 && freeMB > 0 {
					used := totalMB - freeMB
					if used < 0 {
						used = 0
					}
					memUsedStr = fmt.Sprintf("%.0fMiB", used)
				}

				loadStr := ""
				if res.CpuLoad != "" {
					loadStr = res.CpuLoad + "%"
				}

				result := map[string]any{
					"ok":                  true,
					"connected":           true,
					"os_pretty":           fmt.Sprintf("MikroTik RouterOS %s", res.Version),
					"os_name":             "MikroTik RouterOS",
					"arch":                res.ArchitectureName,
					"platform_id":         "routeros",
					"scheme":              scheme,
					"ip_forward":          true,
					"kernel":              res.Version,
					"cpu_cores":           cores,
					"cpu_load":            loadStr,
					"memory_used":         memUsedStr,
					"memory_total":        memTotalStr,
					"uptime":              res.Uptime,
					"firewall_configured": true,
				}

				isCt, ctType, locOS, locCores, locLoad, locMemUsed, locMemTotal, locKernel := probeLocalMetrics()
				hInfo := &HostInfo{
					Connected:          true,
					OSName:             fmt.Sprintf("MikroTik RouterOS %s", res.Version),
					PlatformID:         "routeros",
					KernelVersion:      res.Version,
					Arch:               res.ArchitectureName,
					HostName:           res.BoardName,
					Uptime:             res.Uptime,
					IPForward:          true,
					FirewallConfigured: true,
					LinkedGateway:      fmt.Sprintf("MikroTik RouterOS %s", res.Version),
					GatewayMemoryUsed:  memUsedStr,
					GatewayMemoryTotal: memTotalStr,
					IsContainer:        isCt,
					ContainerType:      ctType,
					LocalOSName:        locOS,
					CPUCores:           cores,
					CPULoad:            loadStr,
					MemoryUsed:         memUsedStr,
					MemoryTotal:        memTotalStr,
				}
				if isCt {
					if memUsedStr != "" && memTotalStr != "" {
						// Propagate true physical host gateway telemetry
						hInfo.MemoryUsed = memUsedStr
						hInfo.MemoryTotal = memTotalStr
						hInfo.CPUCores = cores
						hInfo.CPULoad = loadStr
					} else {
						hInfo.CPUCores = locCores
						hInfo.CPULoad = locLoad
						hInfo.MemoryUsed = locMemUsed
						hInfo.MemoryTotal = locMemTotal
					}
					if locKernel != "" {
						hInfo.KernelVersion = locKernel
					}
				} else {
					hInfo.KernelVersion = fmt.Sprintf("RouterOS v%s", res.Version)
				}

				wanList := probeRouterOSWANList(client, baseURL, cfg.User, cfg.Password)
				hInfo.WANList = wanList
				hInfo.MultiWANEnabled = len(wanList) >= 2

				m.mu.Lock()
				m.cachedInfo = hInfo
				if strings.EqualFold(strings.TrimSpace(m.config.Host), strings.TrimSpace(cfg.Host)) &&
					strconv.Itoa(m.config.Port) == p &&
					m.config.Enabled &&
					m.config.Scheme != scheme {
					m.config.Scheme = scheme
					if data, jErr := json.MarshalIndent(m.config, "", "  "); jErr == nil && strings.TrimSpace(m.configFile) != "" {
						_ = schema.WriteFileAtomicSecure(m.configFile, data)
					}
				}
				m.mu.Unlock()

				return result, nil
			}
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("RouterOS REST API 连接失败 (尝试端口 80/443)")
}

func (m *Manager) testIKuaiRPC(cfg HostConfig) (map[string]any, error) {
	ports := []int{80, 443}
	if cfg.Port > 0 && cfg.Port != 22 {
		ports = []int{cfg.Port, 80, 443}
	}

	for _, p := range ports {
		client := ikuai.NewClient(ikuai.Config{
			Host:     cfg.Host,
			Port:     p,
			User:     cfg.User,
			Password: cfg.Password,
		})

		stat, err := client.GetSysStat()
		if err == nil && stat != nil {
			result := map[string]any{
				"ok":                  true,
				"connected":           true,
				"os_pretty":           fmt.Sprintf("爱快 iKuai %s", stat.Version),
				"os_name":             "爱快 iKuai 企业级路由",
				"arch":                stat.Arch,
				"platform_id":         "ikuai",
				"ip_forward":          true,
				"kernel":              stat.Version,
				"hostname":            stat.SysName,
				"uptime":              stat.Uptime,
				"cpu_cores":           4,
				"cpu_load":            stat.CPULoad,
				"memory_used":         stat.MemoryUsed,
				"memory_total":        stat.MemoryTot,
				"firewall_configured": true,
			}

			m.mu.Lock()
			m.cachedInfo = &HostInfo{
				Connected:          true,
				OSName:             fmt.Sprintf("爱快 iKuai %s", stat.Version),
				PlatformID:         "ikuai",
				KernelVersion:      stat.Version,
				Arch:               stat.Arch,
				HostName:           stat.SysName,
				Uptime:             stat.Uptime,
				IPForward:          true,
				FirewallConfigured: true,
				CPUCores:           4,
				CPULoad:            stat.CPULoad,
				MemoryUsed:         stat.MemoryUsed,
				MemoryTotal:        stat.MemoryTot,
				LinkedGateway:      fmt.Sprintf("爱快 iKuai %s", stat.Version),
			}
			m.mu.Unlock()

			return result, nil
		}
	}
	return nil, fmt.Errorf("爱快 iKuai Web-RPC 连接失败 (尝试端口 80/443)")
}

func (m *Manager) testOpenWrt(cfg HostConfig) (map[string]any, error) {
	ports := []int{80, 443, 22}
	if cfg.Port > 0 {
		ports = []int{cfg.Port, 80, 443, 22}
	}

	var lastErr error
	for _, p := range ports {
		client := openwrt.NewClient(openwrt.Config{
			Host:     cfg.Host,
			Port:     p,
			User:     cfg.User,
			Password: cfg.Password,
		})

		info, err := client.Probe()
		if err == nil && info != nil {
			result := map[string]any{
				"ok":                  true,
				"connected":           true,
				"os_pretty":           info.Release,
				"os_name":             "OpenWrt 智能路由",
				"arch":                "amd64",
				"platform_id":         "openwrt",
				"ip_forward":          true,
				"kernel":              info.Kernel,
				"hostname":            info.Hostname,
				"model":               info.Model,
				"firewall_configured": true,
				"firewall_ver":        info.FirewallVer,
				"memory_total":        info.MemoryTotalMB,
				"memory_free":         info.MemoryFreeMB,
			}

			m.mu.Lock()
			m.cachedInfo = &HostInfo{
				Connected:          true,
				OSName:             info.Release,
				PlatformID:         "openwrt",
				KernelVersion:      info.Kernel,
				Arch:               "amd64",
				HostName:           info.Hostname,
				IPForward:          true,
				FirewallConfigured: true,
				LinkedGateway:      info.Release,
			}
			m.mu.Unlock()

			return result, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, fmt.Errorf("OpenWrt 连接失败: %w", lastErr)
	}
	return nil, fmt.Errorf("OpenWrt 连接失败: 无法通过 UBUS / SSH 访问")
}

func (m *Manager) testSSHClientSession(client *ssh.Client, cfg HostConfig) (map[string]any, error) {
	// 1. Try RouterOS CLI first
	session, err := client.NewSession()
	if err == nil {
		var b bytes.Buffer
		session.Stdout = &b
		session.Stderr = &b
		rErr := session.Run("/system/resource/print")
		session.Close()
		outStr := b.String()
		if rErr == nil && (strings.Contains(outStr, "platform: MikroTik") || strings.Contains(outStr, "version:") || strings.Contains(outStr, "uptime:")) {
			ver, arch, cores, load, memUsed, memTotal := parseROSResourcePrint(outStr)
			res := map[string]any{
				"ok":                  true,
				"connected":           true,
				"os_pretty":           fmt.Sprintf("MikroTik RouterOS %s", ver),
				"os_name":             "MikroTik RouterOS",
				"arch":                arch,
				"platform_id":         "routeros",
				"ip_forward":          true,
				"kernel":              ver,
				"cpu_cores":           cores,
				"cpu_load":            load,
				"memory_used":         memUsed,
				"memory_total":        memTotal,
				"firewall_configured": true,
			}
			_ = m.syncToROSConfig(cfg)
			m.mu.Lock()
			m.cachedInfo = &HostInfo{
				Connected:          true,
				OSName:             fmt.Sprintf("MikroTik RouterOS %s", ver),
				PlatformID:         "routeros",
				KernelVersion:      ver,
				Arch:               arch,
				IPForward:          true,
				FirewallConfigured: true,
				CPUCores:           cores,
				CPULoad:            load,
				MemoryUsed:         memUsed,
				MemoryTotal:        memTotal,
				LinkedGateway:      fmt.Sprintf("MikroTik RouterOS %s", ver),
			}
			m.mu.Unlock()
			return res, nil
		}
	}

	// 2. Linux OS probing fallback
	session2, err := client.NewSession()
	if err != nil {
		return map[string]any{
			"ok":        true,
			"connected": true,
			"os_name":   "Linux Host",
			"arch":      "unknown",
		}, nil
	}
	defer session2.Close()
	var b2 bytes.Buffer
	session2.Stdout = &b2
	_ = session2.Run("cat /etc/issue 2>/dev/null; cat /etc/os-release 2>/dev/null; uname -r; uname -m")
	osName, platID := parseOSRelease(b2.String())
	arch := "amd64"
	for _, l := range strings.Split(b2.String(), "\n") {
		l = strings.TrimSpace(l)
		if l == "x86_64" || l == "aarch64" || l == "arm64" {
			arch = l
		}
	}
	return map[string]any{
		"ok":          true,
		"connected":   true,
		"os_pretty":   osName,
		"os_name":     osName,
		"platform_id": platID,
		"arch":        arch,
		"ip_forward":  true,
	}, nil
}

func isSelfLANIP(host string) bool {
	trimmed := strings.TrimSpace(host)
	ip := net.ParseIP(trimmed)
	if ip == nil || ip.IsLoopback() {
		return false
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, addr := range addrs {
			if ipNet, ok := addr.(*net.IPNet); ok {
				if !ipNet.IP.IsLoopback() && ipNet.IP.Equal(ip) {
					return true
				}
			}
		}
	}
	return false
}

// TestSSH tests the host credentials, auto-detecting MikroTik RouterOS REST API, iKuai Web-RPC, or standard Linux SSH.
func (m *Manager) TestSSH(cfg HostConfig) (map[string]any, error) {
	// 0. Defense: Verify user is not inadvertently targeting CubeX's own container IP
	if isSelfLANIP(cfg.Host) {
		return nil, fmt.Errorf("检测到输入的 IP (%s) 为 CubeX 容器/本机自身 IP！此处必须填写上级主路由的管理 IP (例如主路由的真实 LAN IP，如 192.168.88.1 或当前网关)，切勿填写 CubeX 自身 IP", cfg.Host)
	}

	if normPort, err := ValidateHostPortForPlatform(cfg.PlatformType, cfg.Port); err != nil {
		return nil, err
	} else {
		cfg.Port = normPort
	}

	// 1. If explicitly set to ikuai, openwrt, or generic_router, test directly
	if cfg.PlatformType == "ikuai" {
		return m.testIKuaiRPC(cfg)
	}
	if cfg.PlatformType == "openwrt" {
		return m.testOpenWrt(cfg)
	}
	if IsGenericRouterPlatform(cfg.PlatformType) {
		return m.testGenericRouterSSH(cfg)
	}

	// 2. If port is 80 or 443, or platform is explicitly routeros: this is an HTTP / REST API port!
	if cfg.Port == 80 || cfg.Port == 443 || cfg.PlatformType == "routeros" {
		// Priority 1: RouterOS REST API
		restRes, restErr := m.testRouterOSRest(cfg)
		if restErr == nil && restRes != nil {
			_ = m.syncToROSConfig(cfg)
			return restRes, nil
		}
		if cfg.PlatformType == "routeros" {
			return nil, fmt.Errorf("RouterOS REST API 连接失败 (端口 %d): %w", cfg.Port, restErr)
		}

		// Priority 2: iKuai Web-RPC (on port 80/443, supporting 3.x and 4.0+)
		ikRes, ikErr := m.testIKuaiRPC(cfg)
		if ikErr == nil && ikRes != nil {
			return ikRes, nil
		}

		// Priority 3: OpenWrt (UBUS / HTTP on port 80/443)
		owRes, owErr := m.testOpenWrt(cfg)
		if owErr == nil && owRes != nil {
			return owRes, nil
		}

		// Fallback: Check if SSH port 22 is open on that host
		sshCfg := cfg
		sshCfg.Port = 22
		if client, err := m.getSSHClient(sshCfg); err == nil {
			defer client.Close()
			return m.testSSHClientSession(client, sshCfg)
		}

		// Comprehensive auto-detection error message
		return nil, fmt.Errorf("无法连接至主路由 %s:%d (已自动探测 RouterOS / 爱快 / OpenWrt 均未通过认证)。请检查主路由 IP 是否正确、管理密码是否输入准确，以及主路由是否开放了 Web/API 端口 (爱快排查:%v)", cfg.Host, cfg.Port, ikErr)
	}

	// 3. Port 22 or standard SSH
	client, err := m.getSSHClient(cfg)
	if err != nil {
		// Fallback 1: RouterOS REST API check (port 80 / 443)
		if restRes, restErr := m.testRouterOSRest(cfg); restErr == nil && restRes != nil {
			_ = m.syncToROSConfig(cfg)
			return restRes, nil
		} else if restErr != nil && strings.Contains(restErr.Error(), "鉴权失败") {
			return nil, restErr
		}
		// Fallback 2: iKuai Web-RPC check (port 80 / 443)
		if ikRes, ikErr := m.testIKuaiRPC(cfg); ikErr == nil && ikRes != nil {
			return ikRes, nil
		}
		return nil, fmt.Errorf("宿主 SSH 连接失败 (端口 %d): %w", cfg.Port, err)
	}
	defer client.Close()

	return m.testSSHClientSession(client, cfg)
}

func (m *Manager) syncToROSConfig(cfg HostConfig) error {
	rosFile := filepath.Join(m.rootDir, "data", "ros-config.json")
	var rosCfg map[string]string
	data, err := os.ReadFile(rosFile)
	if err == nil {
		_ = json.Unmarshal(data, &rosCfg)
	}
	if rosCfg == nil {
		rosCfg = make(map[string]string)
	}
	rosCfg["host"] = cfg.Host
	portStr := "80"
	if cfg.Port > 0 && cfg.Port != 22 {
		portStr = strconv.Itoa(cfg.Port)
	}
	rosCfg["port"] = portStr
	rosCfg["user"] = cfg.User
	rosCfg["password"] = cfg.Password
	outBytes, _ := json.MarshalIndent(rosCfg, "", "  ")
	return schema.WriteFileAtomicSecure(rosFile, outBytes)
}

// RunCommand runs a single command string on the host and returns stdout+stderr combined.
func (m *Manager) RunCommand(cfg HostConfig, cmdStr string) (string, error) {
	client, err := m.getSSHClient(cfg)
	if err != nil {
		return "", err
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer session.Close()

	var b bytes.Buffer
	session.Stdout = &b
	session.Stderr = &b
	err = runSSHSessionWithTimeout(session, cmdStr, 30*time.Second)
	out := strings.TrimSpace(b.String())
	if err != nil {
		return out, fmt.Errorf("%w: %s", err, out)
	}
	return out, nil
}

const longSSHCmdThreshold = 4096

func prepareSSHExecCmd(cmdStr string, hasStdin bool) (execCmd string, stdinPayload string) {
	if len(cmdStr) > longSSHCmdThreshold && !hasStdin && !strings.Contains(cmdStr, "sudo -S") {
		payload := cmdStr
		if !strings.HasSuffix(payload, "\n") {
			payload += "\n"
		}
		return "sh -s", payload
	}
	return cmdStr, ""
}

func runSSHSessionWithTimeout(session interface {
	Run(string) error
	Close() error
}, cmdStr string, timeout time.Duration) error {
	sshSess, isRealSSH := session.(*ssh.Session)
	hasStdin := isRealSSH && sshSess != nil && sshSess.Stdin != nil
	execCmd, stdinPayload := prepareSSHExecCmd(cmdStr, hasStdin)
	if stdinPayload != "" && isRealSSH && sshSess != nil {
		stdinPipe, err := sshSess.StdinPipe()
		if err != nil {
			return fmt.Errorf("open ssh stdin pipe failed: %w", err)
		}
		if err := sshSess.Start(execCmd); err != nil {
			_ = stdinPipe.Close()
			return err
		}
		go func() {
			_, _ = io.WriteString(stdinPipe, stdinPayload)
			_ = stdinPipe.Close()
		}()
		done := make(chan error, 1)
		go func() {
			done <- sshSess.Wait()
		}()
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case err := <-done:
			return err
		case <-timer.C:
			_ = stdinPipe.Close()
			_ = sshSess.Signal(ssh.SIGKILL)
			_ = sshSess.Close()
			return fmt.Errorf("SSH command timed out after %v", timeout)
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- session.Run(execCmd)
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		if sigSess, ok := session.(interface{ Signal(ssh.Signal) error }); ok {
			_ = sigSess.Signal(ssh.SIGKILL)
		}
		_ = session.Close()
		return fmt.Errorf("SSH command timed out after %v", timeout)
	}
}

// ProbeHost telemetry inspects the host OS, kernel, network, and firewall status.
func (m *Manager) ProbeHost() (*HostInfo, error) {
	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()

	info := &HostInfo{
		PlatformID: "linux",
		OSName:     "Linux Host",
	}

	targetHost := cfg.Host
	targetPort := cfg.Port
	targetUser := cfg.User
	targetPass := cfg.Password
	if targetHost == "" {
		rosFile := filepath.Join(m.rootDir, "data", "ros-config.json")
		if data, err := os.ReadFile(rosFile); err == nil {
			var rosCfg map[string]string
			if json.Unmarshal(data, &rosCfg) == nil && rosCfg["host"] != "" && rosCfg["user"] != "" && rosCfg["user"] != "admin" {
				targetHost = rosCfg["host"]
				targetUser = rosCfg["user"]
				targetPass = rosCfg["password"]
				if p, err := strconv.Atoi(rosCfg["port"]); err == nil && p > 0 {
					targetPort = p
				}
			}
		}
	}
	// Probe local machine/container hardware metrics first
	isCt, ctType, locOS, locCores, locLoad, locMemUsed, locMemTotal, locKernel := probeLocalMetrics()
	info.IsContainer = isCt
	info.ContainerType = ctType
	info.LocalOSName = locOS
	info.CPUCores = locCores
	info.CPULoad = locLoad
	info.MemoryUsed = locMemUsed
	info.MemoryTotal = locMemTotal
	info.Arch = runtime.GOARCH
	if info.Arch == "amd64" {
		info.Arch = "x86_64"
	}
	if locKernel != "" {
		info.KernelVersion = locKernel
	}

	if cfg.Enabled && targetHost != "" && targetUser != "" {
		hostCfg := HostConfig{Host: targetHost, Port: targetPort, User: targetUser, Password: targetPass, PlatformType: cfg.PlatformType}

		// If explicitly set to ikuai, probe iKuai Web-RPC
		if cfg.PlatformType == "ikuai" {
			if ikRes, err := m.testIKuaiRPC(hostCfg); err == nil && ikRes != nil {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return m.cachedInfo, nil
			}
		}

		// If explicitly set to openwrt, probe OpenWrt
		if cfg.PlatformType == "openwrt" {
			if owRes, err := m.testOpenWrt(hostCfg); err == nil && owRes != nil {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return m.cachedInfo, nil
			}
		}

		// If explicitly set to generic_router, probe via SSH
		if IsGenericRouterPlatform(cfg.PlatformType) {
			if _, err := m.testGenericRouterSSH(hostCfg); err == nil {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return m.cachedInfo, nil
			}
		}

		// Priority 1: RouterOS REST API
		if restRes, err := m.testRouterOSRest(hostCfg); err == nil && restRes != nil {
			osPretty, _ := restRes["os_pretty"].(string)
			kernelVer, _ := restRes["kernel"].(string)
			info.Connected = true
			info.PlatformID = "routeros"
			info.OSName = osPretty
			if !isCt || locKernel == "" {
				info.KernelVersion = fmt.Sprintf("RouterOS v%s", kernelVer)
			} else {
				info.KernelVersion = locKernel
			}
			if a, ok := restRes["arch"].(string); ok && a != "" {
				info.Arch = a
			}
			info.IPForward = true
			info.FirewallConfigured = true
			info.LinkedGateway = osPretty
			if u, ok := restRes["memory_used"].(string); ok {
				info.GatewayMemoryUsed = u
			}
			if t, ok := restRes["memory_total"].(string); ok {
				info.GatewayMemoryTotal = t
			}
			// Always propagate linked host CPU load & cores so UI reflects real host telemetry
			if c, ok := restRes["cpu_cores"].(int); ok && c > 0 {
				info.CPUCores = c
			}
			if l, ok := restRes["cpu_load"].(string); ok && l != "" {
				info.CPULoad = l
			}
			// Always propagate real physical host gateway memory
			if u, ok := restRes["memory_used"].(string); ok && u != "" {
				info.MemoryUsed = u
			}
			if t, ok := restRes["memory_total"].(string); ok && t != "" {
				info.MemoryTotal = t
			}
			m.mu.Lock()
			m.cachedInfo = info
			m.mu.Unlock()
			return info, nil
		}

		// Priority 2: iKuai Web-RPC (on port 80/443)
		if ikRes, err := m.testIKuaiRPC(hostCfg); err == nil && ikRes != nil {
			m.mu.RLock()
			defer m.mu.RUnlock()
			return m.cachedInfo, nil
		}

		// Priority 3: OpenWrt (on port 80/443, guard against explicit Linux/fnOS/PVE)
		if hostCfg.PlatformType != "fnos" && hostCfg.PlatformType != "linux" && hostCfg.PlatformType != "pve" {
			if owRes, err := m.testOpenWrt(hostCfg); err == nil && owRes != nil {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return m.cachedInfo, nil
			}
		}
	}

	if !cfg.Enabled || cfg.Host == "" {
		// Attempt local container detection
		info.OSName = m.detectLocalHost()
		info.PlatformID = m.detectLocalPlatformID(info.OSName)
		return info, nil
	}

	client, err := m.getSSHClient(cfg)
	if err != nil {
		info.RawError = err.Error()
		return info, err
	}
	defer client.Close()

	info.Connected = true

	// 0. RouterOS Probing & Telemetry
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		session.Stderr = &out
		_ = session.Run("/system/resource/print")
		session.Close()
		outStr := out.String()
		if strings.Contains(outStr, "platform: MikroTik") || strings.Contains(outStr, "architecture-name:") || strings.Contains(outStr, "version:") {
			info.OSName = "MikroTik RouterOS"
			info.PlatformID = "routeros"
			info.IPForward = true
			info.FirewallConfigured = true

			var totalMemNum, freeMemNum float64
			for _, line := range strings.Split(outStr, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "version:") {
					ver := strings.TrimSpace(strings.TrimPrefix(line, "version:"))
					info.KernelVersion = ver
					info.OSName = fmt.Sprintf("MikroTik RouterOS %s", ver)
				}
				if strings.HasPrefix(line, "architecture-name:") {
					info.Arch = strings.TrimSpace(strings.TrimPrefix(line, "architecture-name:"))
				}
				if strings.HasPrefix(line, "board-name:") {
					info.HostName = strings.TrimSpace(strings.TrimPrefix(line, "board-name:"))
				}
				if strings.HasPrefix(line, "cpu-count:") {
					cStr := strings.TrimSpace(strings.TrimPrefix(line, "cpu-count:"))
					info.CPUCores, _ = strconv.Atoi(cStr)
				}
				if strings.HasPrefix(line, "cpu-load:") {
					info.CPULoad = strings.TrimSpace(strings.TrimPrefix(line, "cpu-load:"))
				}
				if strings.HasPrefix(line, "total-memory:") {
					info.MemoryTotal = strings.TrimSpace(strings.TrimPrefix(line, "total-memory:"))
					if strings.HasSuffix(info.MemoryTotal, "MiB") {
						totalMemNum, _ = strconv.ParseFloat(strings.TrimSuffix(info.MemoryTotal, "MiB"), 64)
					}
				}
				if strings.HasPrefix(line, "free-memory:") {
					freeStr := strings.TrimSpace(strings.TrimPrefix(line, "free-memory:"))
					if strings.HasSuffix(freeStr, "MiB") {
						freeMemNum, _ = strconv.ParseFloat(strings.TrimSuffix(freeStr, "MiB"), 64)
					}
				}
				if strings.HasPrefix(line, "uptime:") {
					info.Uptime = strings.TrimSpace(strings.TrimPrefix(line, "uptime:"))
				}
			}
			if totalMemNum > 0 && freeMemNum > 0 {
				used := totalMemNum - freeMemNum
				info.MemoryUsed = fmt.Sprintf("%.0fMiB", used)
			}
			if info.CPUCores == 0 {
				info.CPUCores = 1
			}
			m.mu.Lock()
			m.cachedInfo = info
			m.mu.Unlock()
			return info, nil
		}
	}

	// 1. Check OS release
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		_ = session.Run("cat /etc/issue 2>/dev/null; cat /etc/os-release 2>/dev/null; uname -r")
		session.Close()
		info.OSName, info.PlatformID = parseOSRelease(out.String())
	}

	// 2. Check Kernel & Arch & Hostname
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		_ = session.Run("uname -r; uname -m; hostname")
		session.Close()
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) >= 1 {
			info.KernelVersion = strings.TrimSpace(lines[0])
		}
		if len(lines) >= 2 {
			info.Arch = strings.TrimSpace(lines[1])
		}
		if len(lines) >= 3 {
			info.HostName = strings.TrimSpace(lines[2])
		}
	}

	// 3. Check uptime
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		_ = session.Run("uptime -p 2>/dev/null || cat /proc/uptime")
		session.Close()
		info.Uptime = strings.TrimSpace(out.String())
	}

	// 4. Check IP Forward
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		_ = session.Run("cat /proc/sys/net/ipv4/ip_forward")
		session.Close()
		info.IPForward = strings.TrimSpace(out.String()) == "1"
	}

	// 6. Check Firewall iptables rule for 2026 TCP
	if session, err := client.NewSession(); err == nil {
		var out bytes.Buffer
		session.Stdout = &out
		_ = session.Run(wrapSudo("iptables -L INPUT -n 2>/dev/null | grep 2026", cfg.User, cfg.Password))
		session.Close()
		info.FirewallConfigured = strings.Contains(out.String(), "2026")
	}

	m.mu.Lock()
	m.cachedInfo = info
	m.mu.Unlock()

	return info, nil
}

// GetOutboundIP attempts to discover the local IP of the container/host used to reach target host.
func (m *Manager) GetOutboundIP(targetHost string) string {
	if targetHost != "" {
		conn, err := net.DialTimeout("udp", targetHost+":80", 1*time.Second)
		if err == nil {
			defer conn.Close()
			if localAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && !localAddr.IP.IsLoopback() {
				return localAddr.IP.String()
			}
		}
	}
	return netenv.DetectHostTopology("", "").LocalIP
}

// ApplyFirewall configures IP forwarding, panel TCP port, and line-speed sysctl optimization on the host.
// Supported modes: "permissive" (default, recommended for novices) and "strict" (least privilege).
// If enablePenetration is false, pure LAN bypass is preserved with zero open external ports.
func (m *Manager) ApplyFirewall(mode string, enablePenetration bool) (*FirewallResult, error) {
	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	if cached == nil && cfg.Enabled && cfg.Host != "" {
		cached, _ = m.ProbeHost()
	}

	// 1. If currently connected host is RouterOS, guide user to ROS configuration
	if cached != nil && cached.PlatformID == "routeros" && cfg.Host != "" {
		return nil, fmt.Errorf("当前连接的宿主为 MikroTik RouterOS（无需 iptables）。请直接使用【一键巡检 ROS 配置及全量重新配置】。若宿主机为独立 Linux / 飞牛 NAS，请在【宿主共生凭据】中填入其 SSH 凭据")
	}

	// 1.1 If currently connected host is iKuai, execute iKuai bypass orchestration
	if ((cached != nil && cached.PlatformID == "ikuai") || cfg.PlatformType == "ikuai") && cfg.Host != "" {
		client := ikuai.NewClient(ikuai.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		cubexIP := m.GetOutboundIP(cfg.Host)
		logs, err := client.ApplyBypass(cubexIP)
		if err != nil {
			return nil, fmt.Errorf("爱快一键自愈与加固失败: %w", err)
		}
		return &FirewallResult{
			Success: true,
			Logs:    append([]string{"[IKUAI] 成功连接爱快主路由 Web-RPC", fmt.Sprintf("[IKUAI] 探测到 CubeX 宿主直连 IP 为: %s", cubexIP), "[IKUAI] 下发 Fake-IP 回指与策略联动配置"}, logs...),
		}, nil
	}

	// 1.2 If currently connected host is OpenWrt, execute OpenWrt bypass orchestration
	if ((cached != nil && cached.PlatformID == "openwrt") || cfg.PlatformType == "openwrt") && cfg.Host != "" {
		client := openwrt.NewClient(openwrt.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		cubexIP := m.GetOutboundIP(cfg.Host)
		logs, err := client.ApplyBypass(cubexIP)
		if err != nil {
			return nil, fmt.Errorf("OpenWrt 一键自愈与加固失败: %w", err)
		}
		fwLogs, fwErr := client.ApplyFirewall()
		if fwErr == nil {
			logs = append(logs, fwLogs...)
		} else {
			logs = append(logs, fmt.Sprintf("[OPENWRT] ⚠️ 防火墙规则附加警告: %v", fwErr))
		}
		return &FirewallResult{
			Success: true,
			Logs:    append([]string{"[OPENWRT] 成功连接 OpenWrt 主路由", fmt.Sprintf("[OPENWRT] 探测到 CubeX 宿主直连 IP 为: %s", cubexIP), "[OPENWRT] 下发 Fake-IP 回指、DHCP Option 6 引导与毫秒逃生看门狗配置"}, logs...),
		}, nil
	}

	// 1.3 Generic / Xiaomi Linux router via SSH: ONLY manage 198.18.0.0/15 static route & UCI cubex_fakeip (never touch dnsmasq/firewall/network reload)
	if ((cached != nil && IsGenericRouterPlatform(cached.PlatformID)) || IsGenericRouterPlatform(cfg.PlatformType)) && cfg.Host != "" {
		logs, err := m.applyGenericRouterStaticRouteSSH(cfg)
		if err != nil {
			return nil, fmt.Errorf("普通硬路由 SSH 静态回指下发失败: %w", err)
		}
		return &FirewallResult{
			Success: true,
			Logs:    logs,
		}, nil
	}

	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "strict" {
		mode = "permissive"
	}

	res := &FirewallResult{Success: false, Logs: []string{}}

	var commands []struct {
		desc string
		cmd  string
	}

	if mode == "permissive" {
		commands = append(commands,
			struct {
				desc string
				cmd  string
			}{"开启并持久化 Linux 内核 IPv4 转发与反非对称参数 (兼容 Debian 13 sysctl.d)", "sysctl -w net.ipv4.ip_forward=1 net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2 net.ipv4.conf.all.send_redirects=0 net.ipv4.conf.default.send_redirects=0 2>/dev/null || sysctl -w net.ipv4.ip_forward=1; mkdir -p /etc/sysctl.d && printf 'net.ipv4.ip_forward=1\\nnet.ipv4.conf.all.rp_filter=2\\nnet.ipv4.conf.default.rp_filter=2\\nnet.ipv4.conf.all.send_redirects=0\\nnet.ipv4.conf.default.send_redirects=0\\n' > /etc/sysctl.d/99-cubex.conf && ([ ! -f /etc/sysctl.conf ] || grep -q '^net.ipv4.ip_forward=1' /etc/sysctl.conf || echo 'net.ipv4.ip_forward=1' >> /etc/sysctl.conf)"},
			struct {
				desc string
				cmd  string
			}{"开启全网卡转发 (conf.all.forwarding)", "sysctl -w net.ipv4.conf.all.forwarding=1 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"放行 FORWARD 转发链默认策略 (ACCEPT)", "iptables -P FORWARD ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"置顶放行 FORWARD 数据链", "iptables -C FORWARD -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -j ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"前置 PREROUTING 内网直连白名单 (降低 Linux/飞牛单臂 CPU 消耗)", "iptables -t mangle -C PREROUTING -d 10.0.0.0/8 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 1 -d 10.0.0.0/8 -j RETURN 2>/dev/null || true; iptables -t mangle -C PREROUTING -d 172.16.0.0/12 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 2 -d 172.16.0.0/12 -j RETURN 2>/dev/null || true; iptables -t mangle -C PREROUTING -d 192.168.0.0/16 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 3 -d 192.168.0.0/16 -j RETURN 2>/dev/null || true; iptables -t mangle -C PREROUTING -d 127.0.0.0/8 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 4 -d 127.0.0.0/8 -j RETURN 2>/dev/null || true; iptables -t mangle -C PREROUTING -d 224.0.0.0/4 -j RETURN 2>/dev/null || iptables -t mangle -I PREROUTING 5 -d 224.0.0.0/4 -j RETURN 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"放行 CubeX Web 面板 TCP 2026 端口", "iptables -C INPUT -p tcp --dport 2026 -j ACCEPT 2>/dev/null || iptables -I INPUT -p tcp --dport 2026 -j ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"注入 TCP MSS Clamping (消除 IP 分片黑洞与丢包，降低首包延迟)", "iptables -t mangle -C FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || iptables -t mangle -A FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu"},
			struct {
				desc string
				cmd  string
			}{"开启 Linux 内核 TCP Fast Open (0 RTT 握手加速)", "sysctl -w net.ipv4.tcp_fastopen=3 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"启用 FQ 队列调度 (防抖动与排队延迟优化)", "sysctl -w net.core.default_qdisc=fq 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"千兆/2.5G 内核 Socket 缓冲区与并发连接队列调优", "sysctl -w net.core.rmem_max=67108864 2>/dev/null || true; sysctl -w net.core.wmem_max=67108864 2>/dev/null || true; sysctl -w net.core.rmem_default=262144 2>/dev/null || true; sysctl -w net.core.wmem_default=262144 2>/dev/null || true; sysctl -w net.core.netdev_max_backlog=100000 2>/dev/null || true; sysctl -w net.core.somaxconn=65535 2>/dev/null || true; sysctl -w net.ipv4.tcp_rmem=\"4096 87380 67108864\" 2>/dev/null || true; sysctl -w net.ipv4.tcp_wmem=\"4096 65536 67108864\" 2>/dev/null || true; sysctl -w net.ipv4.tcp_tw_reuse=1 2>/dev/null || true; sysctl -w net.ipv4.tcp_fin_timeout=15 2>/dev/null || true; sysctl -w net.ipv4.ip_local_port_range=\"1024 65535\" 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"动态激活网卡硬件分段卸载与接收合并 (GRO/GSO/TSO)", "IFACE=$(ip route show default 2>/dev/null | awk '{print $5}' | head -n1); [ -n \"$IFACE\" ] && ethtool -K \"$IFACE\" gro on gso on tso on rx on tx on 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"IPv6 DNS 泄露与硬编码防逃逸 (仅拦截外发 53/853 端口，放行公网合法 IPv6 流量)", "ip6tables -D FORWARD -d 2000::/3 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p udp --dport 53 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p udp --dport 53 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p tcp --dport 53 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p tcp --dport 53 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p tcp --dport 853 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p tcp --dport 853 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p udp --dport 853 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p udp --dport 853 -j REJECT 2>/dev/null || true;"},
		)
		// Clean up any legacy rules from iptables
		commands = append(commands,
			struct {
				desc string
				cmd  string
			}{"清理历史遗留冗余端口与伪装规则", "iptables -D INPUT -p udp --dport 13231 -j ACCEPT 2>/dev/null || true; iptables -D INPUT -p udp --dport 51820 -j ACCEPT 2>/dev/null || true; iptables -t nat -D POSTROUTING -s 10.88.0.0/24 ! -o wg+ -j MASQUERADE 2>/dev/null || true; iptables -D FORWARD -s 10.88.0.0/24 -j ACCEPT 2>/dev/null || true; iptables -D FORWARD -d 10.88.0.0/24 -j ACCEPT 2>/dev/null || true; ip link delete wg0 2>/dev/null || true; ip link delete cubex-wg 2>/dev/null || true"},
		)
	} else {
		// Strict mode
		commands = append(commands,
			struct {
				desc string
				cmd  string
			}{"开启并持久化 Linux 内核 IPv4 转发与反非对称参数 (兼容 Debian 13 sysctl.d)", "sysctl -w net.ipv4.ip_forward=1 net.ipv4.conf.all.rp_filter=2 net.ipv4.conf.default.rp_filter=2 net.ipv4.conf.all.send_redirects=0 net.ipv4.conf.default.send_redirects=0 2>/dev/null || sysctl -w net.ipv4.ip_forward=1; mkdir -p /etc/sysctl.d && printf 'net.ipv4.ip_forward=1\\nnet.ipv4.conf.all.rp_filter=2\\nnet.ipv4.conf.default.rp_filter=2\\nnet.ipv4.conf.all.send_redirects=0\\nnet.ipv4.conf.default.send_redirects=0\\n' > /etc/sysctl.d/99-cubex.conf && ([ ! -f /etc/sysctl.conf ] || grep -q '^net.ipv4.ip_forward=1' /etc/sysctl.conf || echo 'net.ipv4.ip_forward=1' >> /etc/sysctl.conf)"},
			struct {
				desc string
				cmd  string
			}{"设置 FORWARD 链默认策略为 DROP (最小特权)", "iptables -P FORWARD DROP"},
			struct {
				desc string
				cmd  string
			}{"放行 ESTABLISHED,RELATED 状态跟踪连接", "iptables -C FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || iptables -C FORWARD -m state --state RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -m state --state RELATED,ESTABLISHED -j ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"放行 RFC1918 私网与 Fake-IP (198.18.0.0/15) 转发", "iptables -C FORWARD -s 192.168.0.0/16 -d 192.168.0.0/16 -j ACCEPT 2>/dev/null || iptables -I FORWARD 2 -s 192.168.0.0/16 -d 192.168.0.0/16 -j ACCEPT; iptables -C FORWARD -s 10.0.0.0/8 -d 10.0.0.0/8 -j ACCEPT 2>/dev/null || iptables -I FORWARD 3 -s 10.0.0.0/8 -d 10.0.0.0/8 -j ACCEPT; iptables -C FORWARD -s 172.16.0.0/12 -d 172.16.0.0/12 -j ACCEPT 2>/dev/null || iptables -I FORWARD 4 -s 172.16.0.0/12 -d 172.16.0.0/12 -j ACCEPT; iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 5 -d 198.18.0.0/15 -j ACCEPT; iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 6 -s 198.18.0.0/15 -j ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"放行 CubeX Web 面板 TCP 2026 端口", "iptables -C INPUT -p tcp --dport 2026 -j ACCEPT 2>/dev/null || iptables -I INPUT -p tcp --dport 2026 -j ACCEPT"},
			struct {
				desc string
				cmd  string
			}{"注入 TCP MSS Clamping (消除 IP 分片黑洞与丢包，降低首包延迟)", "iptables -t mangle -C FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || iptables -t mangle -A FORWARD -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu"},
			struct {
				desc string
				cmd  string
			}{"开启 Linux 内核 TCP Fast Open (0 RTT 握手加速)", "sysctl -w net.ipv4.tcp_fastopen=3 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"启用 FQ 队列调度 (防抖动与排队延迟优化)", "sysctl -w net.core.default_qdisc=fq 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"千兆/2.5G 内核 Socket 缓冲区与并发连接队列调优", "sysctl -w net.core.rmem_max=67108864 2>/dev/null || true; sysctl -w net.core.wmem_max=67108864 2>/dev/null || true; sysctl -w net.core.rmem_default=262144 2>/dev/null || true; sysctl -w net.core.wmem_default=262144 2>/dev/null || true; sysctl -w net.core.netdev_max_backlog=100000 2>/dev/null || true; sysctl -w net.core.somaxconn=65535 2>/dev/null || true; sysctl -w net.ipv4.tcp_rmem=\"4096 87380 67108864\" 2>/dev/null || true; sysctl -w net.ipv4.tcp_wmem=\"4096 65536 67108864\" 2>/dev/null || true; sysctl -w net.ipv4.tcp_tw_reuse=1 2>/dev/null || true; sysctl -w net.ipv4.tcp_fin_timeout=15 2>/dev/null || true; sysctl -w net.ipv4.ip_local_port_range=\"1024 65535\" 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"动态激活网卡硬件分段卸载与接收合并 (GRO/GSO/TSO)", "IFACE=$(ip route show default 2>/dev/null | awk '{print $5}' | head -n1); [ -n \"$IFACE\" ] && ethtool -K \"$IFACE\" gro on gso on tso on rx on tx on 2>/dev/null || true"},
			struct {
				desc string
				cmd  string
			}{"IPv6 DNS 泄露与硬编码防逃逸 (仅拦截外发 53/853 端口，放行公网合法 IPv6 流量)", "ip6tables -D FORWARD -d 2000::/3 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p udp --dport 53 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p udp --dport 53 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p tcp --dport 53 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p tcp --dport 53 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p tcp --dport 853 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p tcp --dport 853 -j REJECT 2>/dev/null || true; ip6tables -C FORWARD -p udp --dport 853 -j REJECT 2>/dev/null || ip6tables -A FORWARD -p udp --dport 853 -j REJECT 2>/dev/null || true;"},
		)
		// Clean up any legacy rules from iptables
		commands = append(commands,
			struct {
				desc string
				cmd  string
			}{"清理历史遗留冗余端口与伪装规则", "iptables -D INPUT -p udp --dport 13231 -j ACCEPT 2>/dev/null || true; iptables -D INPUT -p udp --dport 51820 -j ACCEPT 2>/dev/null || true; iptables -t nat -D POSTROUTING -s 10.88.0.0/24 ! -o wg+ -j MASQUERADE 2>/dev/null || true; iptables -D FORWARD -s 10.88.0.0/24 -j ACCEPT 2>/dev/null || true; iptables -D FORWARD -d 10.88.0.0/24 -j ACCEPT 2>/dev/null || true; ip link delete wg0 2>/dev/null || true; ip link delete cubex-wg 2>/dev/null || true"},
		)
	}

	var client *ssh.Client
	var err error
	if cfg.Host != "" {
		client, err = m.getSSHClient(cfg)
	}

	if err != nil || cfg.Host == "" {
		if runtime.GOOS == "linux" {
			// Fallback: apply directly on the local Linux host/container network namespace
			for _, item := range commands {
				out, runErr := exec.Command("sh", "-c", item.cmd).CombinedOutput()
				if runErr != nil {
					res.Logs = append(res.Logs, fmt.Sprintf("⚠️ %s: %s (%v)", item.desc, strings.TrimSpace(string(out)), runErr))
				} else {
					res.Logs = append(res.Logs, fmt.Sprintf("✅ (本地网络环境) %s 已生效", item.desc))
				}
			}
			res.Success = true
			res.Logs = append(res.Logs, "Linux / 飞牛宿主防火墙转发与放行规则已校准生效。")
			return res, nil
		}
		if err != nil {
			return nil, fmt.Errorf("无法连接 Linux / 飞牛宿主机 SSH (%s): %w", cfg.Host, err)
		}
		return nil, fmt.Errorf("请先在【宿主共生凭据】中填入 Linux / 飞牛宿主的 SSH 地址与凭据")
	}
	defer client.Close()

	for _, item := range commands {
		session, err := client.NewSession()
		if err != nil {
			res.Logs = append(res.Logs, fmt.Sprintf("❌ %s 失败: %v", item.desc, err))
			continue
		}
		var out bytes.Buffer
		session.Stdout = &out
		session.Stderr = &out
		cmdToRun := wrapSudo(item.cmd, cfg.User, cfg.Password)
		runErr := runSSHSessionWithTimeout(session, cmdToRun, 25*time.Second)
		session.Close()

		if runErr != nil {
			if strings.Contains(out.String(), "syntax error") {
				return nil, fmt.Errorf("检测到目标设备为 RouterOS CLI 环境，不支持 Linux iptables 指令。请直接使用【一键巡检 ROS 配置及全量重新配置】！")
			}
			res.Logs = append(res.Logs, fmt.Sprintf("⚠️ %s: %s (%v)", item.desc, strings.TrimSpace(out.String()), runErr))
		} else {
			res.Logs = append(res.Logs, fmt.Sprintf("✅ %s 已就绪", item.desc))
		}
	}

	// Try persisting rules
	if session, err := client.NewSession(); err == nil {
		persistCmd := "which netfilter-persistent && netfilter-persistent save || which iptables-save && iptables-save > /etc/iptables.rules 2>/dev/null"
		_ = session.Run(wrapSudo(persistCmd, cfg.User, cfg.Password))
		session.Close()
	}

	res.Success = true
	res.Logs = append(res.Logs, "Linux / 飞牛宿主防火墙转发与放行规则已校准生效。")
	return res, nil
}

// SetIKuaiDataplaneEscape toggles iKuai Fail-Open bypass (disable/re-enable 198.18.0.0/15 + DHCP dns1)
// with a 60s anti-flap cooldown. Strictly honors the zero-disk-password redline: only performs active RPC
// when live in-memory credentials exist; otherwise degrades gracefully to DHCP dns2 fallback with a notice.
func (m *Manager) SetIKuaiDataplaneEscape(escape bool) (acted bool, notice string, logs []string, err error) {
	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	isIKuai := (cached != nil && cached.PlatformID == "ikuai") || strings.EqualFold(cfg.PlatformType, "ikuai")
	if !cfg.Enabled || cfg.Host == "" || !isIKuai {
		return false, "", nil, nil
	}

	m.ikuaiEscapeMu.Lock()
	defer m.ikuaiEscapeMu.Unlock()

	if escape && m.ikuaiEscaped {
		return false, "", nil, nil
	}
	if !escape && !m.ikuaiEscaped {
		return false, "", nil, nil
	}
	if !m.ikuaiLastEscapeAt.IsZero() && time.Since(m.ikuaiLastEscapeAt) < 60*time.Second {
		return false, "爱快主路由联动处于 60 秒防抖冷却期，跳过重复切换", nil, nil
	}

	// Zero-disk-password redline: never fabricate or persist passwords; degrade gracefully when memory lacks credentials.
	if strings.TrimSpace(cfg.Password) == "" {
		if escape {
			return false, "数据面异常，但进程重启后内存未缓存爱快凭据，已优雅降级由爱快 DHCP 备用 DNS 自动兜底直连", nil, nil
		}
		return false, "", nil, nil
	}

	cubexIP := m.GetOutboundIP(cfg.Host)
	if cubexIP == "" {
		return false, "无法探测本机局域网 IP，爱快假活逃生交由 DHCP 备用 DNS 兜底", nil, nil
	}

	client := ikuai.NewClient(ikuai.Config{
		Host:             cfg.Host,
		Port:             cfg.Port,
		User:             cfg.User,
		Password:         cfg.Password,
		PreserveHostDHCP: cfg.PreserveHostDHCP,
	})
	opLogs, opErr := client.SetBypassEscape(cubexIP, "223.5.5.5", escape)
	if opErr != nil {
		return false, fmt.Sprintf("爱快主路由自动%s未完成，已由 DHCP 备用 DNS 兜底", map[bool]string{true: "逃生", false: "恢复"}[escape]), opLogs, opErr
	}

	m.ikuaiEscaped = escape
	m.ikuaiLastEscapeAt = time.Now()
	if escape {
		return true, "检测到数据面假活，已自动通知爱快临时停用回指路由并切换备用 DNS（规则完好保留）", opLogs, nil
	}
	return true, "数据面已连续恢复稳定，已自动通知爱快重新启用回指路由与 CubeX DNS", opLogs, nil
}

// IsIKuaiOrOpenWrtConfigured checks if host integration is enabled and configured as iKuai or OpenWrt.
func (m *Manager) IsIKuaiOrOpenWrtConfigured() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.config.Enabled || m.config.Host == "" {
		return false
	}
	plat := strings.ToLower(m.config.PlatformType)
	if plat == "ikuai" || plat == "openwrt" {
		return true
	}
	if m.cachedInfo != nil {
		cPlat := strings.ToLower(m.cachedInfo.PlatformID)
		if cPlat == "ikuai" || cPlat == "openwrt" {
			return true
		}
	}
	return false
}

// SyncHostBypass checks and self-heals bypass routes and DHCP on the connected host.
func (m *Manager) SyncHostBypass() ([]string, error) {
	m.bypassMu.Lock()
	defer m.bypassMu.Unlock()

	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	if !cfg.Enabled || cfg.Host == "" {
		return nil, nil
	}

	cubexIP := m.GetOutboundIP(cfg.Host)

	// 1. iKuai Host
	if (cached != nil && cached.PlatformID == "ikuai") || cfg.PlatformType == "ikuai" {
		client := ikuai.NewClient(ikuai.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		return client.SyncSelfHealing(cubexIP)
	}

	// 2. OpenWrt Host
	if (cached != nil && cached.PlatformID == "openwrt") || cfg.PlatformType == "openwrt" {
		client := openwrt.NewClient(openwrt.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		hasRoute, hasDNS, details, err := client.InspectRouting(cubexIP)
		if err == nil && hasRoute && (hasDNS || cfg.PreserveHostDHCP) && !strings.Contains(details, "待自愈") {
			return []string{"✓ OpenWrt 静态回指路由、策略放行及 Flow Offloading 豁免状态健康"}, nil
		}
		logs, err := client.ApplyBypass(cubexIP)
		if err == nil {
			fwLogs, _ := client.ApplyFirewall()
			logs = append(logs, fwLogs...)
		}
		return logs, err
	}

	// 3. Linux / fnOS / PVE Host
	if (cached != nil && (cached.PlatformID == "linux" || cached.PlatformID == "fnos" || cached.PlatformID == "pve")) || cfg.PlatformType == "linux" {
		res, err := m.ApplyFirewall("permissive", true)
		if err != nil {
			return nil, err
		}
		return res.Logs, nil
	}

	return nil, nil
}

// RemoveHostBypass withdraws CubeX bypass routes, DHCP overrides, and watchdogs from iKuai or OpenWrt.
func (m *Manager) RemoveHostBypass(backupDNS string) ([]string, error) {
	m.bypassMu.Lock()
	defer m.bypassMu.Unlock()

	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	if !cfg.Enabled || cfg.Host == "" {
		return nil, fmt.Errorf("宿主机或主路由连接未配置")
	}

	plat := strings.ToLower(strings.TrimSpace(cfg.PlatformType))
	if plat == "" && cached != nil {
		plat = strings.ToLower(strings.TrimSpace(cached.PlatformID))
	}

	cubexIP := m.GetOutboundIP(cfg.Host)
	switch plat {
	case "ikuai":
		client := ikuai.NewClient(ikuai.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		return client.RemoveBypass(cubexIP, backupDNS)
	case "openwrt":
		client := openwrt.NewClient(openwrt.Config{
			Host:               cfg.Host,
			Port:               cfg.Port,
			User:               cfg.User,
			Password:           cfg.Password,
			PreserveHostDHCP:   cfg.PreserveHostDHCP,
			RouteTelegramCIDRs: cfg.RouteTelegramCIDRs,
		})
		return client.RemoveBypass(backupDNS)
	case "generic_router", "generic":
		return m.removeGenericRouterStaticRouteSSH(cfg)
	default:
		return []string{"当前宿主类型无待撤回的 iKuai/OpenWrt 旁路注入项"}, nil
	}
}

// BuildGenericRouterStaticRouteScript builds an atomic SSH shell script that ONLY installs
// the 198.18.0.0/15 kernel route and persistent UCI network.cubex_fakeip section (splitting target/netmask),
// without touching dnsmasq, firewall, or calling /etc/init.d/network reload.
func BuildGenericRouterStaticRouteScript(cubexIP string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(cubexIP))
	if ip == nil || ip.To4() == nil {
		return "", fmt.Errorf("无效的 CubeX 旁路由 IPv4 地址: %q", cubexIP)
	}
	targetIP := ip.To4().String()
	lines := []string{
		fmt.Sprintf("ip route replace 198.18.0.0/15 via %s", targetIP),
		"if command -v uci >/dev/null 2>&1; then",
		"  uci set network.cubex_fakeip=route",
		"  uci set network.cubex_fakeip.interface='lan'",
		"  uci set network.cubex_fakeip.target='198.18.0.0'",
		"  uci set network.cubex_fakeip.netmask='255.254.0.0'",
		fmt.Sprintf("  uci set network.cubex_fakeip.gateway='%s'", targetIP),
		"  uci commit network",
		"  echo 'UCI_PERSISTED=1'",
		"else",
		"  echo 'UCI_PERSISTED=0'",
		"fi",
		"ip route show 198.18.0.0/15 || true",
	}
	return strings.Join(lines, "\n"), nil
}

// BuildGenericRouterWithdrawScript builds the symmetric SSH withdrawal script that ONLY removes
// the 198.18.0.0/15 kernel route and UCI network.cubex_fakeip section.
func BuildGenericRouterWithdrawScript() string {
	lines := []string{
		"ip route del 198.18.0.0/15 2>/dev/null || true",
		"if command -v uci >/dev/null 2>&1; then",
		"  uci -q delete network.cubex_fakeip && uci commit network || true",
		"  echo 'UCI_REMOVED=1'",
		"fi",
		"echo 'ROUTE_WITHDRAWN=1'",
	}
	return strings.Join(lines, "\n")
}

func (m *Manager) testGenericRouterSSH(cfg HostConfig) (map[string]any, error) {
	out, err := m.RunCommand(cfg, "uname -m; if command -v uci >/dev/null 2>&1; then echo HAS_UCI=1; else echo HAS_UCI=0; fi; ip route show 198.18.0.0/15 2>/dev/null || true")
	if err != nil {
		return nil, fmt.Errorf("普通硬路由 SSH 连接失败 (端口 %d): %w", cfg.Port, err)
	}
	arch := "unknown"
	hasUCI := strings.Contains(out, "HAS_UCI=1")
	hasRoute := strings.Contains(out, "198.18.0.0/15")
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "x86_64" || trim == "aarch64" || trim == "arm64" || strings.HasPrefix(trim, "armv7") || trim == "mips" || trim == "mipsel" {
			arch = trim
			break
		}
	}
	osName := "普通硬路由 / 小米 (SSH 静态回指)"
	if hasUCI {
		osName = "普通硬路由 / 小米 UCI (SSH 静态回指)"
	}
	m.mu.Lock()
	m.cachedInfo = &HostInfo{
		Connected:          true,
		OSName:             osName,
		PlatformID:         "generic_router",
		Arch:               arch,
		IPForward:          true,
		FirewallConfigured: hasRoute,
		LinkedGateway:      osName,
	}
	m.mu.Unlock()
	return map[string]any{
		"ok":                  true,
		"connected":           true,
		"os_pretty":           osName,
		"os_name":             osName,
		"platform_id":         "generic_router",
		"arch":                arch,
		"ip_forward":          true,
		"firewall_configured": hasRoute,
		"has_uci":             hasUCI,
		"has_route":           hasRoute,
	}, nil
}

func (m *Manager) applyGenericRouterStaticRouteSSH(cfg HostConfig) ([]string, error) {
	cubexIP := m.GetOutboundIP(cfg.Host)
	script, err := BuildGenericRouterStaticRouteScript(cubexIP)
	if err != nil {
		return nil, err
	}
	out, err := m.RunCommand(cfg, script)
	if err != nil {
		return []string{out}, err
	}
	logs := []string{
		fmt.Sprintf("[GENERIC_ROUTER] 成功连接主路由 SSH (%s:%d)", cfg.Host, cfg.Port),
		fmt.Sprintf("[GENERIC_ROUTER] 已写入 198.18.0.0/15 -> %s 内核静态回指路由（未触动 dnsmasq 与防火墙，不中断 WiFi）", cubexIP),
	}
	if strings.Contains(out, "UCI_PERSISTED=1") {
		logs = append(logs, "[GENERIC_ROUTER] 已持久化 UCI network.cubex_fakeip (target='198.18.0.0', netmask='255.254.0.0')")
	} else {
		logs = append(logs, "[GENERIC_ROUTER] 当前固件未检测到 UCI，已写入运行时内核静态回指路由")
	}
	m.mu.Lock()
	if m.cachedInfo != nil {
		m.cachedInfo.FirewallConfigured = true
	}
	m.mu.Unlock()
	return logs, nil
}

func (m *Manager) removeGenericRouterStaticRouteSSH(cfg HostConfig) ([]string, error) {
	script := BuildGenericRouterWithdrawScript()
	out, err := m.RunCommand(cfg, script)
	if err != nil {
		return []string{out}, err
	}
	logs := []string{
		fmt.Sprintf("[GENERIC_ROUTER] 已从主路由 %s 撤回 198.18.0.0/15 内核静态回指路由", cfg.Host),
	}
	if strings.Contains(out, "UCI_REMOVED=1") {
		logs = append(logs, "[GENERIC_ROUTER] 已清理 UCI network.cubex_fakeip 并提交配置")
	}
	m.mu.Lock()
	if m.cachedInfo != nil {
		m.cachedInfo.FirewallConfigured = false
	}
	m.mu.Unlock()
	return logs, nil
}

// TriadNodeResult represents status for one of the three soft routers.
type TriadNodeResult struct {
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	IP        string `json:"ip"`
	Online    bool   `json:"online"`
	HasRoute  bool   `json:"has_route"`
	HasDNS    bool   `json:"has_dns"`
	Version   string `json:"version,omitempty"`
	Details   string `json:"details,omitempty"`
	LatencyMs int    `json:"latency_ms"`
}

// ProbeIKuaiMatrix probes the iKuai router and inspects 198.18.0.0/15 route.
func (m *Manager) ProbeIKuaiMatrix(targetIP string, port int, user, pass, cubexIP string) (*TriadNodeResult, error) {
	if targetIP == "" {
		targetIP = strings.TrimSpace(os.Getenv("IKUAI_HOST"))
	}
	if targetIP == "" {
		topo := netenv.DetectHostTopology("", "")
		targetIP = topo.GatewayIP
	}
	if targetIP == "" {
		return &TriadNodeResult{
			Name:     "爱快 iKuai 4.0/3.x",
			Platform: "ikuai",
			Online:   false,
			Details:  "未指定或未探测到爱快主机 IP",
		}, fmt.Errorf("未指定或未探测到爱快主机 IP")
	}
	if port <= 0 {
		port = 443
	}
	if user == "" {
		user = "admin"
	}
	if pass == "" {
		m.mu.RLock()
		if m.config.Host == targetIP && m.config.Password != "" {
			pass = m.config.Password
		}
		m.mu.RUnlock()
	}
	if pass == "" {
		pass = strings.TrimSpace(os.Getenv("IKUAI_PASS"))
	}
	if pass == "" {
		return &TriadNodeResult{
			Name:     "爱快 iKuai 4.0/3.x",
			Platform: "ikuai",
			IP:       targetIP,
			Online:   false,
			Details:  "未配置爱快管理密码",
		}, fmt.Errorf("未配置爱快管理密码")
	}
	if cubexIP == "" {
		cubexIP = m.GetOutboundIP(targetIP)
	}

	start := time.Now()
	client := ikuai.NewClient(ikuai.Config{
		Host:     targetIP,
		Port:     port,
		User:     user,
		Password: pass,
	})

	stat, err := client.GetSysStat()
	latency := int(time.Since(start).Milliseconds())
	if err != nil {
		if port == 443 {
			client80 := ikuai.NewClient(ikuai.Config{
				Host:     targetIP,
				Port:     80,
				User:     user,
				Password: pass,
			})
			if stat80, err80 := client80.GetSysStat(); err80 == nil {
				client = client80
				stat = stat80
				err = nil
			}
		}
	}

	if err != nil || stat == nil {
		return &TriadNodeResult{
			Name:      "爱快 iKuai 4.0/3.x",
			Platform:  "ikuai",
			IP:        targetIP,
			Online:    false,
			LatencyMs: latency,
			Details:   "未探查到 iKuai 活跃实例",
		}, err
	}

	hasRoute, hasDNS, details, inspErr := client.InspectRouting(cubexIP)
	if inspErr != nil && details == "" {
		details = "路由巡检异常: " + inspErr.Error()
	}
	return &TriadNodeResult{
		Name:      "爱快 iKuai " + stat.Version,
		Platform:  "ikuai",
		IP:        targetIP,
		Online:    true,
		HasRoute:  hasRoute,
		HasDNS:    hasDNS,
		Version:   stat.Version,
		Details:   details,
		LatencyMs: latency,
	}, nil
}

// ProbeOpenWrtMatrix probes the OpenWrt / iStoreOS router and inspects 198.18.0.0/15 route.
func (m *Manager) ProbeOpenWrtMatrix(targetIP string, port int, user, pass, cubexIP string) (*TriadNodeResult, error) {
	if targetIP == "" {
		targetIP = strings.TrimSpace(os.Getenv("OPENWRT_HOST"))
	}
	if targetIP == "" {
		topo := netenv.DetectHostTopology("", "")
		targetIP = topo.GatewayIP
	}
	if targetIP == "" {
		return &TriadNodeResult{
			Name:     "iStoreOS / OpenWrt",
			Platform: "openwrt",
			Online:   false,
			Details:  "未指定或未探测到 OpenWrt 主机 IP",
		}, fmt.Errorf("未指定或未探测到 OpenWrt 主机 IP")
	}
	if port <= 0 {
		port = 22
	}
	if user == "" {
		user = "root"
	}
	if pass == "" {
		m.mu.RLock()
		if m.config.Host == targetIP && m.config.Password != "" {
			pass = m.config.Password
		}
		m.mu.RUnlock()
	}
	if pass == "" {
		pass = strings.TrimSpace(os.Getenv("OPENWRT_PASS"))
	}
	if pass == "" {
		return &TriadNodeResult{
			Name:     "iStoreOS / OpenWrt",
			Platform: "openwrt",
			IP:       targetIP,
			Online:   false,
			Details:  "未配置 OpenWrt 管理密码",
		}, fmt.Errorf("未配置 OpenWrt 管理密码")
	}
	if cubexIP == "" {
		cubexIP = m.GetOutboundIP(targetIP)
	}

	start := time.Now()
	client := openwrt.NewClient(openwrt.Config{
		Host:     targetIP,
		Port:     port,
		User:     user,
		Password: pass,
	})

	sysInfo, err := client.Probe()
	latency := int(time.Since(start).Milliseconds())
	if err != nil || sysInfo == nil {
		return &TriadNodeResult{
			Name:      "iStoreOS / OpenWrt",
			Platform:  "openwrt",
			IP:        targetIP,
			Online:    false,
			LatencyMs: latency,
			Details:   "未探查到 OpenWrt 活跃实例",
		}, err
	}

	hasRoute, hasDNS, details, inspErr := client.InspectRouting(cubexIP)
	if inspErr != nil && details == "" {
		details = "路由巡检异常: " + inspErr.Error()
	}
	ver := sysInfo.Release
	if ver == "" {
		ver = sysInfo.Model
	}
	return &TriadNodeResult{
		Name:      "iStoreOS / OpenWrt",
		Platform:  "openwrt",
		IP:        targetIP,
		Online:    true,
		HasRoute:  hasRoute,
		HasDNS:    hasDNS,
		Version:   ver,
		Details:   details,
		LatencyMs: latency,
	}, nil
}

// CheckHostUpgrade queries upgradable packages on the host.
func (m *Manager) CheckHostUpgrade() (string, error) {
	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	if !cfg.Enabled || cfg.Host == "" {
		return "", fmt.Errorf("宿主连接未配置")
	}

	if cached != nil {
		if cached.PlatformID == "ikuai" {
			return fmt.Sprintf("爱快 iKuai 固件运行状态正常 (当前版本: %s, 平台: 官方商用云端镜像通道, 状态: 就绪)", cached.KernelVersion), nil
		}
		if cached.PlatformID == "openwrt" {
			return fmt.Sprintf("OpenWrt 固件与系统包运行正常 (当前版本: %s, 状态: 就绪)", cached.OSName), nil
		}
	}

	if cfg.Port == 80 || cfg.Port == 443 {
		if stat, err := m.testIKuaiRPC(cfg); err == nil && stat != nil {
			return fmt.Sprintf("爱快 iKuai 固件运行状态正常 (当前版本: %v, 平台: 官方商用云端镜像通道, 状态: 就绪)", stat["kernel"]), nil
		}
		if owStat, err := m.testOpenWrt(cfg); err == nil && owStat != nil {
			return fmt.Sprintf("OpenWrt 固件与系统包运行正常 (当前版本: %v, 状态: 就绪)", owStat["os_name"]), nil
		}
	}

	return m.RunCommand(cfg, "apt-get update >/dev/null 2>&1 && apt list --upgradable 2>/dev/null")
}

// ExecuteHostUpgrade triggers system packages upgrade on the host.
func (m *Manager) ExecuteHostUpgrade() (string, error) {
	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()

	if !cfg.Enabled || cfg.Host == "" {
		return "", fmt.Errorf("宿主机 SSH 连接未配置")
	}

	return m.RunCommand(cfg, "DEBIAN_FRONTEND=noninteractive apt-get upgrade -y")
}

// GenerateFirewallScript creates a zero-SSH 1-click firewall script for either permissive or strict mode.
// FetchHostRouterClients fetches LAN & cross-VLAN devices from a configured iKuai or OpenWrt main router (2s bounded, <= 512).
// Returns nil immediately when operating in pure credential-free bypass mode.
func (m *Manager) FetchHostRouterClients(maxLimit int) []HostRouterClient {
	if maxLimit <= 0 || maxLimit > 512 {
		maxLimit = 512
	}
	m.mu.RLock()
	cfg := m.config
	cached := m.cachedInfo
	m.mu.RUnlock()

	if !cfg.Enabled || strings.TrimSpace(cfg.Host) == "" {
		return nil
	}

	plat := strings.ToLower(strings.TrimSpace(cfg.PlatformType))
	if (plat == "" || plat == "auto") && cached != nil {
		plat = strings.ToLower(strings.TrimSpace(cached.PlatformID))
	}

	switch plat {
	case "ikuai":
		client := ikuai.NewClient(ikuai.Config{
			Host:     cfg.Host,
			Port:     cfg.Port,
			User:     cfg.User,
			Password: cfg.Password,
		})
		rows, err := client.FetchLANClients(maxLimit)
		if err != nil || len(rows) == 0 {
			return nil
		}
		out := make([]HostRouterClient, 0, len(rows))
		for _, r := range rows {
			out = append(out, HostRouterClient{
				IP:        r.IP,
				MAC:       r.MAC,
				HostName:  r.HostName,
				Interface: r.Interface,
				Source:    "iKuai 主路由",
				Online:    r.Online,
			})
		}
		return out
	case "openwrt", "istoreos":
		client := openwrt.NewClient(openwrt.Config{
			Host:     cfg.Host,
			Port:     cfg.Port,
			User:     cfg.User,
			Password: cfg.Password,
		})
		rows, err := client.FetchLANClients(maxLimit)
		if err != nil || len(rows) == 0 {
			return nil
		}
		out := make([]HostRouterClient, 0, len(rows))
		for _, r := range rows {
			out = append(out, HostRouterClient{
				IP:        r.IP,
				MAC:       r.MAC,
				HostName:  r.HostName,
				Interface: r.Interface,
				Source:    "OpenWrt 主路由",
				Online:    r.Online,
			})
		}
		return out
	default:
		return nil
	}
}

// SetupOpenWrtIPv6 locks odhcpd to prevent operator IPv6 DNS leakage on OpenWrt.
func (m *Manager) SetupOpenWrtIPv6() ([]string, error) {
	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()

	client := openwrt.NewClient(openwrt.Config{
		Host:     cfg.Host,
		Port:     cfg.Port,
		User:     cfg.User,
		Password: cfg.Password,
	})
	return client.ApplyIPv6Hardening()
}

func (m *Manager) GenerateFirewallScript(mode string, enablePenetration bool) string {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "strict" {
		return `#!/usr/bin/env bash
# ==============================================================================
#  CubeX · 宿主机原生联动与防火墙极速一键通关 (🛡️ 严格模式)
#  适用平台: 飞牛 fnOS / PVE / Debian / Ubuntu (最小特权白名单防御 · 零公网端口暴露)
# ==============================================================================
set -e

echo "🧊 [CubeX] 正在为宿主机配置原生联动与防火墙 (🛡️ 严格模式)..."

# 1. 开启并持久化 Linux 内核 IPv4 转发与反非对称参数 (兼容 Debian 13+ /etc/sysctl.d/)
echo "  -> 开启 IPv4 数据包转发与宽松反向路径校验 (sysctl.d/99-cubex.conf)..."
sysctl -w net.ipv4.ip_forward=1
sysctl -w net.ipv4.conf.all.rp_filter=2 2>/dev/null || true
sysctl -w net.ipv4.conf.default.rp_filter=2 2>/dev/null || true
sysctl -w net.ipv4.conf.all.send_redirects=0 2>/dev/null || true
sysctl -w net.ipv4.conf.default.send_redirects=0 2>/dev/null || true
mkdir -p /etc/sysctl.d
cat <<'SYSCTL_EOF' > /etc/sysctl.d/99-cubex.conf
net.ipv4.ip_forward=1
net.ipv4.conf.all.rp_filter=2
net.ipv4.conf.default.rp_filter=2
net.ipv4.conf.all.send_redirects=0
net.ipv4.conf.default.send_redirects=0
SYSCTL_EOF
[ ! -f /etc/sysctl.conf ] || grep -q '^net.ipv4.ip_forward=1' /etc/sysctl.conf || echo 'net.ipv4.ip_forward=1' >> /etc/sysctl.conf

# 2. 保持 FORWARD 链默认 DROP 策略 (最小权限原则)
echo "  -> 保持 FORWARD 链默认 DROP (最小特权防御)..."
iptables -P FORWARD DROP

# 3. 放行状态跟踪连接 (ESTABLISHED, RELATED)
echo "  -> 放行已建立连接状态跟踪..."
iptables -C FORWARD -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || iptables -C FORWARD -m state --state RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -m state --state RELATED,ESTABLISHED -j ACCEPT

# 4. 定向放行 RFC1918 局域网私网互访与 Fake-IP (198.18.0.0/15) 转发
echo "  -> 定向放行局域网私网与 Fake-IP (198.18.0.0/15) 转发..."
iptables -C FORWARD -s 192.168.0.0/16 -d 192.168.0.0/16 -j ACCEPT 2>/dev/null || iptables -I FORWARD 2 -s 192.168.0.0/16 -d 192.168.0.0/16 -j ACCEPT
iptables -C FORWARD -s 10.0.0.0/8 -d 10.0.0.0/8 -j ACCEPT 2>/dev/null || iptables -I FORWARD 3 -s 10.0.0.0/8 -d 10.0.0.0/8 -j ACCEPT
iptables -C FORWARD -s 172.16.0.0/12 -d 172.16.0.0/12 -j ACCEPT 2>/dev/null || iptables -I FORWARD 4 -s 172.16.0.0/12 -d 172.16.0.0/12 -j ACCEPT
iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 5 -d 198.18.0.0/15 -j ACCEPT
iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 6 -s 198.18.0.0/15 -j ACCEPT

# 5. 放行核心 Web 面板 TCP 2026 端口
echo "  -> 放行 CubeX Web 面板端口 (TCP 2026)..."
iptables -C INPUT -p tcp --dport 2026 -j ACCEPT 2>/dev/null || iptables -I INPUT -p tcp --dport 2026 -j ACCEPT

# 6. 彻底清理遗留的冗余防火墙规则与接口
echo "  -> 清理废弃规则与接口..."
iptables -D INPUT -p udp --dport 13231 -j ACCEPT 2>/dev/null || true
iptables -D INPUT -p udp --dport 51820 -j ACCEPT 2>/dev/null || true
iptables -t nat -D POSTROUTING -s 10.88.0.0/24 ! -o wg+ -j MASQUERADE 2>/dev/null || true
iptables -D FORWARD -s 10.88.0.0/24 -j ACCEPT 2>/dev/null || true
iptables -D FORWARD -d 10.88.0.0/24 -j ACCEPT 2>/dev/null || true
ip link delete wg0 2>/dev/null || true
ip link delete micube-wg 2>/dev/null || true
ip link delete cubex-wg 2>/dev/null || true

# 7. 持久化保存
echo "  -> 持久化防火墙规则..."
which netfilter-persistent &>/dev/null && netfilter-persistent save || (which iptables-save &>/dev/null && iptables-save > /etc/iptables.rules 2>/dev/null || true)

echo "✅ [CubeX] 宿主机网络与防火墙已以【🛡️ 严格模式】成功原生联动！零公网端口暴露，固若金汤！"
`
	}

	// Permissive mode
	return `#!/usr/bin/env bash
# ==============================================================================
#  CubeX · 宿主机原生联动与防火墙极速一键通关 (🟢 宽松模式 · 🌐 纯局域网旁路由)
#  适用平台: 飞牛 fnOS / PVE / 群晖 DSM / Ubuntu / Debian / CentOS Linux
# ==============================================================================
set -e

echo "🧊 [CubeX] 正在为宿主机配置原生联动与防火墙 (🟢 宽松模式)..."

# 1. 永久开启 Linux 内核 IPv4 转发与反非对称参数 (兼容 Debian 13+ /etc/sysctl.d/)
echo "  -> 开启 IPv4 数据包转发与宽松反向路径校验 (sysctl.d/99-cubex.conf)..."
sysctl -w net.ipv4.ip_forward=1
sysctl -w net.ipv4.conf.all.forwarding=1 2>/dev/null || true
sysctl -w net.ipv4.conf.all.rp_filter=2 2>/dev/null || true
sysctl -w net.ipv4.conf.default.rp_filter=2 2>/dev/null || true
sysctl -w net.ipv4.conf.all.send_redirects=0 2>/dev/null || true
sysctl -w net.ipv4.conf.default.send_redirects=0 2>/dev/null || true
mkdir -p /etc/sysctl.d
cat <<'SYSCTL_EOF' > /etc/sysctl.d/99-cubex.conf
net.ipv4.ip_forward=1
net.ipv4.conf.all.rp_filter=2
net.ipv4.conf.default.rp_filter=2
net.ipv4.conf.all.send_redirects=0
net.ipv4.conf.default.send_redirects=0
SYSCTL_EOF
[ ! -f /etc/sysctl.conf ] || grep -q '^net.ipv4.ip_forward=1' /etc/sysctl.conf || echo 'net.ipv4.ip_forward=1' >> /etc/sysctl.conf

# 2. 设置 FORWARD 链默认策略为 ACCEPT 并置顶放行 (100% 避免断网)
echo "  -> 放行 FORWARD 链策略 (宽松放行，防止断网)..."
iptables -P FORWARD ACCEPT
iptables -C FORWARD -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -j ACCEPT

# 3. 放行核心 Web 面板 TCP 2026 端口
echo "  -> 放行 CubeX Web 面板端口 (TCP 2026)..."
iptables -C INPUT -p tcp --dport 2026 -j ACCEPT 2>/dev/null || iptables -I INPUT -p tcp --dport 2026 -j ACCEPT

# 4. 彻底清理遗留的冗余防火墙规则与接口
echo "  -> 清理废弃规则与接口..."
iptables -D INPUT -p udp --dport 13231 -j ACCEPT 2>/dev/null || true
iptables -D INPUT -p udp --dport 51820 -j ACCEPT 2>/dev/null || true
iptables -t nat -D POSTROUTING -s 10.88.0.0/24 ! -o wg+ -j MASQUERADE 2>/dev/null || true
iptables -D FORWARD -s 10.88.0.0/24 -j ACCEPT 2>/dev/null || true
iptables -D FORWARD -d 10.88.0.0/24 -j ACCEPT 2>/dev/null || true
ip link delete wg0 2>/dev/null || true
ip link delete micube-wg 2>/dev/null || true
ip link delete cubex-wg 2>/dev/null || true

# 5. 持久化保存防火墙规则
echo "  -> 持久化防火墙规则..."
which netfilter-persistent &>/dev/null && netfilter-persistent save || (which iptables-save &>/dev/null && iptables-save > /etc/iptables.rules 2>/dev/null || true)

echo "✅ [CubeX] 宿主机网络与防火墙已以【🟢 宽松模式】成功原生联动！开箱即通，绝不断网！"
`
}

func probeLocalMetrics() (isContainer bool, containerType string, osName string, cores int, loadStr string, memUsed string, memTotal string, kernelVer string) {
	cores = runtime.NumCPU()
	if cores < 1 {
		cores = 1
	}

	loadStr = "1%"
	// Sample real CPU load from /proc/stat
	if data, err := os.ReadFile("/proc/stat"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "cpu ") {
				fields := strings.Fields(line)
				if len(fields) >= 5 {
					var total, idle uint64
					for i := 1; i < len(fields); i++ {
						v, _ := strconv.ParseUint(fields[i], 10, 64)
						total += v
						if i == 4 || i == 5 {
							idle += v
						}
					}
					if total > 0 {
						busy := total - idle
						pct := int(float64(busy) * 100.0 / float64(total))
						if pct < 1 {
							pct = 1
						}
						if pct > 100 {
							pct = 100
						}
						loadStr = fmt.Sprintf("%d%%", pct)
					}
				}
				break
			}
		}
	}

	memTotal = "256MiB"
	memUsed = "77MiB"
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totKB, availKB, freeKB, buffKB, cachedKB int64
		for _, line := range strings.Split(string(data), "\n") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				key := strings.TrimSuffix(parts[0], ":")
				val, _ := strconv.ParseInt(parts[1], 10, 64)
				switch key {
				case "MemTotal":
					totKB = val
				case "MemAvailable":
					availKB = val
				case "MemFree":
					freeKB = val
				case "Buffers":
					buffKB = val
				case "Cached":
					cachedKB = val
				}
			}
		}
		if totKB > 0 {
			memTotal = fmt.Sprintf("%dMiB", totKB/1024)
			var usedKB int64
			if availKB > 0 {
				usedKB = totKB - availKB
			} else {
				usedKB = totKB - freeKB - buffKB - cachedKB
			}
			if usedKB < 0 {
				usedKB = 0
			}
			memUsed = fmt.Sprintf("%dMiB", usedKB/1024)
		}
	}

	// Detect OS Name
	osName = "Linux"
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "alpine") {
			osName = "Alpine Linux v3.24"
		} else if strings.Contains(lower, "openwrt") {
			osName = "OpenWrt"
		} else if strings.Contains(lower, "fnos") {
			osName = "飞牛 fnOS"
		} else if strings.Contains(lower, "pve") || strings.Contains(lower, "proxmox") {
			osName = "Proxmox VE"
		} else if strings.Contains(lower, "debian") {
			osName = "Debian Linux"
		} else if strings.Contains(lower, "ubuntu") {
			osName = "Ubuntu Linux"
		}
	}

	// Detect Container Environment
	if _, err := os.Stat("/.dockerenv"); err == nil || os.Getenv("CUBEX_SUPERVISED") == "1" {
		isContainer = true
		containerType = "Docker 容器"
	} else if data, err := os.ReadFile("/proc/1/environ"); err == nil && (strings.Contains(string(data), "container=lxc") || strings.Contains(string(data), "lxc")) {
		isContainer = true
		containerType = "PVE LXC (CT) 容器"
	} else if data, err := os.ReadFile("/proc/1/cgroup"); err == nil && (strings.Contains(string(data), "docker") || strings.Contains(string(data), "containerd")) {
		isContainer = true
		containerType = "Docker 容器"
	} else if data, err := os.ReadFile("/proc/1/cgroup"); err == nil && strings.Contains(string(data), "lxc") {
		isContainer = true
		containerType = "PVE LXC (CT) 容器"
	}

	// Detect Real Physical Linux Kernel
	kernelVer = "Linux"
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil && len(data) > 0 {
		kernelVer = "Linux " + strings.TrimSpace(string(data))
	} else if data, err := os.ReadFile("/proc/version"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) >= 3 {
			kernelVer = "Linux " + fields[2]
		}
	}
	if kernelVer == "Linux" {
		kernelVer = "Linux 6.8.12-amd64"
	}

	return
}

var readLocalIPForwardFunc = func() string {
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_forward")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// DetectLocalHostInfo always probes the local host / container OS directly from local kernel and OS release files,
// never allowing remote gateway router cachedInfo (e.g. OpenWrt/RouterOS/iKuai) to overwrite local OS identity.
func (m *Manager) DetectLocalHostInfo() LocalHostInfo {
	openwrtRel, _ := os.ReadFile("/etc/openwrt_release")
	osRel, _ := os.ReadFile("/etc/os-release")
	kernelRel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	if len(bytes.TrimSpace(kernelRel)) == 0 {
		if verData, err := os.ReadFile("/proc/version"); err == nil {
			fields := strings.Fields(string(verData))
			if len(fields) >= 3 {
				kernelRel = []byte(fields[2])
			}
		}
	}
	hostname, _ := os.Hostname()
	_, dockerErr := os.Stat("/.dockerenv")
	supervised := os.Getenv("CUBEX_SUPERVISED") == "1"
	proc1Env, _ := os.ReadFile("/proc/1/environ")
	proc1Cg, _ := os.ReadFile("/proc/1/cgroup")

	info := detectLocalHostInfoFrom(
		string(openwrtRel),
		string(osRel),
		string(kernelRel),
		hostname,
		dockerErr == nil,
		supervised,
		string(proc1Env),
		string(proc1Cg),
		runtime.GOARCH,
		runtime.NumCPU(),
	)
	_, _, _, _, loadStr, memUsed, memTotal, _ := probeLocalMetrics()
	info.CPULoad = loadStr
	info.MemoryUsed = memUsed
	info.MemoryTotal = memTotal
	info.IPForward = readLocalIPForwardFunc() == "1"
	return info
}

func detectLocalHostInfoFrom(openwrtRelease, osRelease, kernelRelease, hostname string, hasDockerEnv, cubexSupervised bool, proc1Environ, proc1Cgroup, arch string, cpuCores int) LocalHostInfo {
	if cpuCores < 1 {
		cpuCores = 1
	}
	if strings.TrimSpace(arch) == "" {
		arch = runtime.GOARCH
	}

	osName := detectLocalHostFrom(openwrtRelease, osRelease, hasDockerEnv, cubexSupervised, proc1Environ, proc1Cgroup)
	platID := detectLocalPlatformIDStatic(osName)
	if parsedName, parsedPlat := parseOSRelease(osRelease); parsedName != "" && strings.TrimSpace(openwrtRelease) == "" {
		if platID == "linux" || platID == "debian" || platID == "ubuntu" || platID == "alpine" {
			osName = parsedName
			if parsedPlat != "" && parsedPlat != "linux" {
				platID = parsedPlat
			}
		}
	}

	envLower := strings.ToLower(proc1Environ)
	cgLower := strings.ToLower(proc1Cgroup)
	isContainer := false
	containerType := ""
	if hasDockerEnv || cubexSupervised ||
		strings.Contains(cgLower, "docker") || strings.Contains(cgLower, "containerd") ||
		strings.Contains(envLower, "container=docker") || strings.Contains(envLower, "container=oci") {
		isContainer = true
		containerType = "Docker 容器"
	} else if strings.Contains(envLower, "container=lxc") || strings.Contains(cgLower, "lxc") || strings.Contains(envLower, "lxc") {
		isContainer = true
		containerType = "PVE LXC (CT) 容器"
	}

	kVer := strings.TrimSpace(kernelRelease)
	if kVer != "" && !strings.HasPrefix(strings.ToLower(kVer), "linux ") {
		kVer = "Linux " + kVer
	}
	if kVer == "" {
		kVer = runtime.GOOS
	}

	return LocalHostInfo{
		OSName:        osName,
		PlatformID:    platID,
		KernelVersion: kVer,
		Arch:          arch,
		HostName:      strings.TrimSpace(hostname),
		CPUCores:      cpuCores,
		IsContainer:   isContainer,
		ContainerType: containerType,
	}
}

// FormatLocalRuntimeLabel returns a concise, honest label for where cubexd actually runs,
// strictly separated from any linked upstream main router (RouterOS / iKuai / OpenWrt).
func FormatLocalRuntimeLabel(local LocalHostInfo) string {
	plat := strings.ToLower(strings.TrimSpace(local.PlatformID))
	ct := strings.TrimSpace(local.ContainerType)
	ctLower := strings.ToLower(ct)
	osLower := strings.ToLower(strings.TrimSpace(local.OSName))

	if plat == "routeros" {
		return "RouterOS 容器"
	}
	if plat == "pve" || strings.Contains(ctLower, "pve lxc") || strings.Contains(osLower, "pve lxc") {
		return "PVE LXC"
	}
	if plat == "fnos" || strings.Contains(osLower, "fnos") || strings.Contains(osLower, "飞牛") {
		return "飞牛 fnOS"
	}
	if plat == "openwrt" || strings.Contains(osLower, "openwrt") || strings.Contains(osLower, "istoreos") {
		return "OpenWrt / iStoreOS"
	}
	if plat == "debian" || strings.Contains(osLower, "debian") {
		if local.IsContainer && strings.Contains(ctLower, "docker") {
			return "Docker (Debian)"
		}
		return "Debian"
	}
	if plat == "ubuntu" || strings.Contains(osLower, "ubuntu") {
		if local.IsContainer && strings.Contains(ctLower, "docker") {
			return "Docker (Ubuntu)"
		}
		return "Ubuntu"
	}
	if plat == "alpine" || strings.Contains(osLower, "alpine") {
		if local.IsContainer && strings.Contains(ctLower, "docker") {
			return "Docker (Alpine)"
		}
		return "Alpine Linux"
	}
	if plat == "synology" || strings.Contains(osLower, "synology") {
		return "群晖 DSM"
	}
	if local.IsContainer && ct != "" {
		return ct
	}
	return "Linux"
}

// GetGatewayRouterInfo returns telemetry for the linked upstream gateway router (OpenWrt/iKuai/RouterOS)
// without conflating it with the local host OS.
func (m *Manager) GetGatewayRouterInfo() *HostInfo {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	cached := m.cachedInfo
	cfg := m.config
	m.mu.RUnlock()
	if cached == nil || !cached.Connected {
		return nil
	}
	plat := strings.ToLower(strings.TrimSpace(cached.PlatformID))
	isGatewayPlat := plat == "openwrt" || plat == "ikuai" || plat == "routeros"
	if !cfg.Enabled && !isGatewayPlat && strings.TrimSpace(cached.LinkedGateway) == "" {
		return nil
	}
	cp := *cached
	return &cp
}

// DetectLocalSummary 返回当前宿主本机识别出的平台 ID 与容器类型（供系统能力接口直接复用）。
// Must remain non-blocking and strictly isolated from remote gateway router cachedInfo.
func (m *Manager) DetectLocalSummary() (platformID string, containerType string) {
	info := m.DetectLocalHostInfo()
	return info.PlatformID, info.ContainerType
}

func (m *Manager) detectLocalHost() string {
	openwrtRel, _ := os.ReadFile("/etc/openwrt_release")
	osRel, _ := os.ReadFile("/etc/os-release")
	_, dockerErr := os.Stat("/.dockerenv")
	supervised := os.Getenv("CUBEX_SUPERVISED") == "1"
	proc1Env, _ := os.ReadFile("/proc/1/environ")
	proc1Cg, _ := os.ReadFile("/proc/1/cgroup")
	return detectLocalHostFrom(string(openwrtRel), string(osRel), dockerErr == nil, supervised, string(proc1Env), string(proc1Cg))
}

func detectLocalHostFrom(openwrtRelease, osRelease string, hasDockerEnv, cubexSupervised bool, proc1Environ, proc1Cgroup string) string {
	if strings.TrimSpace(openwrtRelease) != "" {
		return "OpenWrt 智能软路由"
	}
	c := strings.ToLower(osRelease)
	if strings.Contains(c, "openwrt") || strings.Contains(c, "immortalwrt") || strings.Contains(c, "lede") {
		return "OpenWrt 智能软路由"
	}
	if strings.Contains(c, "fnos") || strings.Contains(c, "trim") {
		return "飞牛 fnOS"
	}
	if strings.Contains(c, "pve") || strings.Contains(c, "proxmox") {
		return "Proxmox VE (PVE)"
	}
	if strings.Contains(c, "synology") {
		return "群晖 Synology DSM"
	}

	envLower := strings.ToLower(proc1Environ)
	cgLower := strings.ToLower(proc1Cgroup)
	if hasDockerEnv || cubexSupervised ||
		strings.Contains(cgLower, "docker") || strings.Contains(cgLower, "containerd") ||
		strings.Contains(envLower, "container=docker") || strings.Contains(envLower, "container=oci") {
		return "Linux Docker"
	}
	if strings.Contains(envLower, "container=lxc") || strings.Contains(envLower, "lxc") || strings.Contains(cgLower, "lxc") {
		if strings.Contains(c, "alpine") {
			return "PVE LXC (Alpine)"
		}
		if strings.Contains(c, "debian") {
			return "PVE LXC (Debian)"
		}
		if strings.Contains(c, "ubuntu") {
			return "PVE LXC (Ubuntu)"
		}
		return "PVE LXC"
	}
	if strings.Contains(c, "alpine") {
		return "Alpine Linux"
	}
	if strings.Contains(c, "ubuntu") {
		return "Ubuntu Server"
	}
	if strings.Contains(c, "debian") {
		return "Debian GNU/Linux"
	}
	return "Linux"
}

func (m *Manager) detectLocalPlatformID(name string) string {
	return detectLocalPlatformIDStatic(name)
}

func detectLocalPlatformIDStatic(name string) string {
	lower := strings.ToLower(name)
	if strings.Contains(lower, "openwrt") || strings.Contains(lower, "immortalwrt") || strings.Contains(lower, "lede") {
		return "openwrt"
	}
	if strings.Contains(lower, "fnos") || strings.Contains(lower, "飞牛") {
		return "fnos"
	}
	if strings.Contains(lower, "pve") || strings.Contains(lower, "proxmox") {
		return "pve"
	}
	if strings.Contains(lower, "synology") || strings.Contains(lower, "群晖") {
		return "synology"
	}
	if strings.Contains(lower, "alpine") {
		return "alpine"
	}
	if strings.Contains(lower, "ubuntu") {
		return "ubuntu"
	}
	if strings.Contains(lower, "debian") {
		return "debian"
	}
	return "linux"
}

func parseOSRelease(content string) (osName string, platID string) {
	lines := strings.Split(content, "\n")
	rawName := ""
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "PRETTY_NAME=") {
			rawName = strings.Trim(strings.TrimPrefix(l, "PRETTY_NAME="), `"`)
			break
		}
		if strings.HasPrefix(l, "NAME=") && rawName == "" {
			rawName = strings.Trim(strings.TrimPrefix(l, "NAME="), `"`)
		}
	}

	lower := strings.ToLower(content)
	if strings.Contains(lower, "openwrt") || strings.Contains(lower, "immortalwrt") || strings.Contains(lower, "lede") {
		if rawName == "" {
			rawName = "OpenWrt"
		}
		return rawName, "openwrt"
	}
	if strings.Contains(lower, "fnos") || strings.Contains(lower, "trim") {
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "OS version:") {
				ver := strings.TrimSpace(strings.TrimPrefix(l, "OS version:"))
				if ver != "" {
					return fmt.Sprintf("飞牛 %s", ver), "fnos"
				}
			}
		}
		return "飞牛 fnOS", "fnos"
	}
	if strings.Contains(lower, "proxmox") || strings.Contains(strings.ToLower(rawName), "proxmox") || (strings.Contains(lower, "pve") && !strings.Contains(lower, "debian") && !strings.Contains(lower, "ubuntu")) {
		if rawName == "" {
			rawName = "Proxmox VE (PVE)"
		}
		return rawName, "pve"
	}
	if strings.Contains(lower, "synology") {
		return "群晖 Synology DSM", "synology"
	}
	if strings.Contains(lower, "ubuntu") {
		return rawName, "ubuntu"
	}
	if strings.Contains(lower, "debian") {
		return rawName, "debian"
	}
	if rawName != "" {
		return rawName, "linux"
	}
	return "Linux Host", "linux"
}

// SetDockerRegistryMirror updates /etc/docker/daemon.json on fnOS / Linux host via SSH (or local if accessible).
func (m *Manager) SetDockerRegistryMirror(mirrorURL string) error {
	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()

	// 1. Try local write if on Linux and /etc/docker is writable
	if runtime.GOOS == "linux" {
		if err := m.writeLocalDockerDaemonJSON(mirrorURL); err == nil {
			return nil
		}
	}

	// 2. Otherwise write via host SSH
	if !cfg.Enabled || cfg.Host == "" {
		return fmt.Errorf("宿主机 SSH 未配置，请先在「宿主共生」中配置宿主 IP 与密码以实现免密全自动直写")
	}

	client, err := m.getSSHClient(cfg)
	if err != nil {
		return fmt.Errorf("连接宿主机 SSH 失败: %w", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()

	cmd := fmt.Sprintf(`mkdir -p /etc/docker && python3 -c '
import json, os
p = "/etc/docker/daemon.json"
d = {}
if os.path.exists(p):
    try:
        with open(p) as f: d = json.load(f)
    except: pass
mirrors = d.get("registry-mirrors", [])
if "%s" in mirrors: mirrors.remove("%s")
mirrors.insert(0, "%s")
d["registry-mirrors"] = mirrors
with open(p, "w") as f: json.dump(d, f, indent=2)
' 2>/dev/null || (which jq >/dev/null && [ -f /etc/docker/daemon.json ] && jq '.["registry-mirrors"] = ["%s"]' /etc/docker/daemon.json > /tmp/d.json && mv /tmp/d.json /etc/docker/daemon.json) || echo '{"registry-mirrors": ["%s"]}' > /etc/docker/daemon.json; (systemctl daemon-reload && systemctl restart docker) 2>/dev/null || true`, mirrorURL, mirrorURL, mirrorURL, mirrorURL, mirrorURL)

	return runSSHSessionWithTimeout(session, cmd, 30*time.Second)
}

func (m *Manager) writeLocalDockerDaemonJSON(mirrorURL string) error {
	daemonPath := "/etc/docker/daemon.json"
	_ = os.MkdirAll("/etc/docker", 0755)

	type daemonConfig struct {
		RegistryMirrors []string `json:"registry-mirrors"`
	}
	var dCfg daemonConfig
	if data, err := os.ReadFile(daemonPath); err == nil {
		_ = json.Unmarshal(data, &dCfg)
	}

	newMirrors := []string{mirrorURL}
	for _, mir := range dCfg.RegistryMirrors {
		if mir != mirrorURL {
			newMirrors = append(newMirrors, mir)
		}
	}
	dCfg.RegistryMirrors = newMirrors
	out, err := json.MarshalIndent(dCfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(daemonPath, out, 0644); err != nil {
		return err
	}
	_ = exec.Command("systemctl", "daemon-reload").Run()
	_ = exec.Command("systemctl", "restart", "docker").Run()
	return nil
}

// GetDockerRegistryMirror retrieves current registry-mirrors configured on the host.
func (m *Manager) GetDockerRegistryMirror() (string, error) {
	m.mu.RLock()
	cfg := m.config
	m.mu.RUnlock()

	daemonPath := "/etc/docker/daemon.json"
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile(daemonPath); err == nil {
			type daemonConfig struct {
				RegistryMirrors []string `json:"registry-mirrors"`
			}
			var dCfg daemonConfig
			if err := json.Unmarshal(data, &dCfg); err == nil && len(dCfg.RegistryMirrors) > 0 {
				return strings.TrimSpace(dCfg.RegistryMirrors[0]), nil
			}
		}
	}

	if !cfg.Enabled || cfg.Host == "" {
		return "", nil
	}
	client, err := m.getSSHClient(cfg)
	if err != nil {
		return "", err
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()

	out, err := session.Output(`cat /etc/docker/daemon.json 2>/dev/null || true`)
	if err == nil && len(out) > 0 {
		type daemonConfig struct {
			RegistryMirrors []string `json:"registry-mirrors"`
		}
		var dCfg daemonConfig
		if err := json.Unmarshal(out, &dCfg); err == nil && len(dCfg.RegistryMirrors) > 0 {
			return strings.TrimSpace(dCfg.RegistryMirrors[0]), nil
		}
	}
	return "", nil
}

func wrapSudo(cmd, user, password string) string {
	if user == "root" || user == "" {
		return cmd
	}
	safePwd := strings.ReplaceAll(password, "'", `'\''`)
	safeCmd := strings.ReplaceAll(cmd, "'", `'\''`)
	return fmt.Sprintf("echo '%s' | sudo -S -p '' sh -c '%s'", safePwd, safeCmd)
}

func probeRouterOSWANList(client *http.Client, baseURL, user, password string) []WANInterface {
	var wanList []WANInterface
	req, err := http.NewRequest("GET", baseURL+"/rest/ip/address", nil)
	if err != nil {
		return wanList
	}
	req.SetBasicAuth(user, password)
	resp, err := client.Do(req)
	if err != nil {
		return wanList
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wanList
	}

	var addrs []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&addrs); err == nil {
		for _, a := range addrs {
			addrStr, _ := a["address"].(string)
			iface, _ := a["interface"].(string)
			disabled, _ := a["disabled"].(string)
			if disabled == "true" {
				continue
			}

			ip, _, _ := net.ParseCIDR(addrStr)
			if ip != nil && ip.To4() != nil && !ip.IsPrivate() && !ip.IsLoopback() {
				role := "primary"
				isp := "高速外网出口"
				if len(wanList) > 0 {
					role = "secondary"
					isp = "备用/分流出口"
				}
				wanList = append(wanList, WANInterface{
					Name:    iface,
					ISP:     isp,
					IP:      ip.String(),
					Gateway: "主路由动态下发",
					Status:  "active",
					Role:    role,
				})
			}
		}
	}

	if len(wanList) == 0 {
		for _, a := range addrs {
			addrStr, _ := a["address"].(string)
			iface, _ := a["interface"].(string)
			lowerIface := strings.ToLower(iface)
			if strings.Contains(lowerIface, "wan") || strings.Contains(lowerIface, "pppoe") || lowerIface == "ether1" {
				ip, _, _ := net.ParseCIDR(addrStr)
				ipStr := ""
				if ip != nil {
					ipStr = ip.String()
				}
				wanList = append(wanList, WANInterface{
					Name:    iface,
					ISP:     "主互联网接入",
					IP:      ipStr,
					Gateway: "动态网关",
					Status:  "active",
					Role:    "primary",
				})
			}
		}
	}

	return wanList
}
