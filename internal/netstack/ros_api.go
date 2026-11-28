package netstack

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// RosConfig represents RouterOS connection settings.
type RosConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	CubeXIP  string `json:"cubex_ip"`
}

// RosClient interacts directly with RouterOS v7 REST API.
type RosClient struct {
	cfg        RosConfig
	httpClient *http.Client
}

// NewRosClient initializes a RouterOS REST client.
func NewRosClient(cfg RosConfig) *RosClient {
	if cfg.Port == 0 {
		cfg.Port = 80
	}
	if cfg.CubeXIP == "" {
		cfg.CubeXIP = "127.0.0.1"
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	return &RosClient{
		cfg:        cfg,
		httpClient: &http.Client{Transport: tr, Timeout: 5 * time.Second},
	}
}

// SetCubeXIP dynamically updates the CubeX gateway IP for WinBox script generation.
func (r *RosClient) SetCubeXIP(ip string) {
	if ip != "" {
		r.cfg.CubeXIP = ip
	}
}

// Ping tests connection to RouterOS REST API.
func (r *RosClient) Ping() (bool, string, error) {
	if r.cfg.Host == "" {
		return false, "", fmt.Errorf("host not specified")
	}
	scheme := "http"
	if r.cfg.Port == 443 {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:%d/rest/system/resource", scheme, r.cfg.Host, r.cfg.Port)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return false, "", err
	}
	req.SetBasicAuth(r.cfg.Username, r.cfg.Password)

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return true, string(body), nil
	}
	return false, "", fmt.Errorf("http error %d", resp.StatusCode)
}

// GenerateWinBoxScript generates an idempotent RouterOS v7 script with Netwatch 0-second failover.
// Deprecated: prefer internal/ros.Manager.GenerateWinBoxScript for the authoritative full script.
func (r *RosClient) GenerateWinBoxScript() string {
	ip := r.cfg.CubeXIP
	if ip == "" {
		ip = "127.0.0.1"
	}

	return fmt.Sprintf(`# ════════════════════════════════════════════════════════════════════
# 🌌 CubeX 官方 RouterOS v7 高可用策略路由与 Netwatch 0秒逃生脚本
# ════════════════════════════════════════════════════════════════════

# 1. 创建专用路由表 table cubex
/routing table add fib name=cubex comment="CubeX Secondary Gateway Table"

# 2. 指向 CubeX 旁路网关 IP
/ip route add dst-address=0.0.0.0/0 gateway=%s routing-table=cubex comment="CubeX Gateway Route"
/ip route add dst-address=198.18.0.0/15 gateway=%s check-gateway=ping distance=1 comment="CubeX-FakeIP-Backtrack"

# 3. 局域网分流地址列表
/ip firewall address-list add list=CUBEX_BYPASS address=%s comment="CubeX Self Outbound Bypass"

# 4. Mangle 策略标记 (DNS 劫持放行与数据分流重定向)
/ip firewall mangle add chain=prerouting action=mark-routing new-routing-mark=cubex src-address-list=!CUBEX_BYPASS dst-address-type=!local comment="CubeX Policy Routing"

# 5. Netwatch 毫秒级心跳高可用逃生 (旁路由重启时全网自动 0秒直连)
/tool netwatch add host=%s interval=3s timeout=900ms \
  up-script="/ip firewall mangle enable [find comment=\"CubeX Policy Routing\"]" \
  down-script="/ip firewall mangle disable [find comment=\"CubeX Policy Routing\"]" \
  comment="CubeX HA Auto-Failover"
`, ip, ip, ip, ip)
}

// CleanWinBoxScript returns clean-up commands to revert RouterOS to pure direct mode.
// Deprecated: prefer internal/ros.Manager.CleanWinBoxScript.
func (r *RosClient) CleanWinBoxScript() string {
	return strings.TrimSpace(`
# ── 清除 CubeX 策略路由与 Mangle 标记 ──
/tool netwatch remove [find comment~"CubeX"]
/ip firewall mangle remove [find comment~"CubeX"]
/ip firewall address-list remove [find list=CUBEX_BYPASS]
/ip route remove [find comment~"CubeX"]
/routing table remove [find name=cubex]
`)
}
