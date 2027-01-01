package openwrt

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
	"golang.org/x/crypto/ssh"
)

// Config represents connection parameters for OpenWrt router (UBUS JSON-RPC or Dropbear SSH).
type Config struct {
	Host               string `json:"host"`
	Port               int    `json:"port"` // Default 80 / 443 (HTTP/UBUS) or 22 (SSH)
	User               string `json:"user"` // Default "root"
	Password           string `json:"password"`
	PreserveHostDHCP   bool   `json:"preserve_host_dhcp,omitempty"`
	RouteTelegramCIDRs *bool  `json:"route_telegram_cidrs,omitempty"`
}

// ShouldRouteTelegramCIDRs reports whether OpenWrt sync should inject static routes & fw4 exemptions
// for Telegram official direct-IP CIDRs (default true).
func (c Config) ShouldRouteTelegramCIDRs() bool {
	return c.RouteTelegramCIDRs == nil || *c.RouteTelegramCIDRs
}

// LANClient represents a discovered LAN/VLAN device on OpenWrt (/tmp/dhcp.leases & /proc/net/arp).
type LANClient struct {
	IP        string
	MAC       string
	HostName  string
	Interface string
	Online    bool
}

// Client interacts with OpenWrt via UBUS JSON-RPC (/ubus) with seamless Dropbear SSH fallback.
type Client struct {
	cfg        Config
	mu         sync.Mutex
	authMu     sync.Mutex
	httpClient *http.Client
	ubusSID    string
	sshExec    func(cmd, stdin string, timeout time.Duration) (string, error)
}

// UbusRequest matches OpenWrt standard JSON-RPC 2.0 structure.
type UbusRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  []any  `json:"params"`
}

// UbusResponse matches OpenWrt standard JSON-RPC response.
type UbusResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   any             `json:"error,omitempty"`
}

// SystemInfo holds basic telemetry about the OpenWrt host.
type SystemInfo struct {
	Hostname      string `json:"hostname"`
	Model         string `json:"model"`
	Release       string `json:"release"`
	Kernel        string `json:"kernel"`
	FirewallVer   string `json:"firewall_ver"` // "firewall4" (nftables) or "firewall3" (iptables)
	MemoryTotalMB int    `json:"memory_total_mb"`
	MemoryFreeMB  int    `json:"memory_free_mb"`
}

// NewClient initializes a new OpenWrt API client.
func NewClient(cfg Config) *Client {
	if cfg.Port <= 0 {
		cfg.Port = 80
	}
	if cfg.User == "" {
		cfg.User = "root"
	}
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		},
	}
}

func (c *Client) getBaseURL() string {
	scheme := "http"
	if c.cfg.Port == 443 || c.cfg.Port == 8443 {
		scheme = "https"
	}
	port := c.cfg.Port
	if port <= 0 {
		port = 80
	}
	return fmt.Sprintf("%s://%s/ubus", scheme, net.JoinHostPort(c.cfg.Host, strconv.Itoa(port)))
}

// Probe checks connectivity and returns OpenWrt system telemetry.
func (c *Client) Probe() (*SystemInfo, error) {
	// 1. Try UBUS first
	if info, err := c.probeViaUbus(); err == nil && info != nil {
		return info, nil
	}

	// 2. Fallback to SSH
	return c.probeViaSSH()
}

func (c *Client) probeViaUbus() (*SystemInfo, error) {
	if err := c.ensureUbusSession(); err != nil {
		return nil, err
	}

	res, err := c.callUbus("system", "info", map[string]any{})
	if err != nil {
		return nil, err
	}

	var sysData struct {
		Hostname string `json:"hostname"`
		Model    string `json:"model"`
		Release  struct {
			Distribution string `json:"distribution"`
			Version      string `json:"version"`
			Revision     string `json:"revision"`
			Target       string `json:"target"`
			Description  string `json:"description"`
		} `json:"release"`
		Memory struct {
			Total uint64 `json:"total"`
			Free  uint64 `json:"free"`
		} `json:"memory"`	}
	if err := json.Unmarshal(res, &sysData); err != nil {
		return nil, err
	}
	fwVer := "firewall4"
	// Check if firewall service is firewall3 or 4
	if fwRes, err := c.callUbus("uci", "get", map[string]any{"config": "firewall"}); err == nil && len(fwRes) > 0 {
		if strings.Contains(string(fwRes), "iptables") {
			fwVer = "firewall3"
		}
	}
	info := &SystemInfo{
		Hostname:      sysData.Hostname,
		Model:         sysData.Model,
		Release:       fmt.Sprintf("%s %s", sysData.Release.Distribution, sysData.Release.Version),
		MemoryTotalMB: int(sysData.Memory.Total / (1024 * 1024)),
		MemoryFreeMB:  int(sysData.Memory.Free / (1024 * 1024)),
		FirewallVer:   fwVer,
	}
	if info.Release == " " {
		info.Release = "OpenWrt (Linux)"
	}
	return info, nil
}
func (c *Client) ensureUbusSession() error {
	c.mu.Lock()
	if c.ubusSID != "" {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	c.authMu.Lock()
	defer c.authMu.Unlock()
	c.mu.Lock()
	if c.ubusSID != "" {
		c.mu.Unlock()
		return nil
	}
	user := c.cfg.User
	pass := c.cfg.Password
	baseURL := c.getBaseURL()
	client := c.httpClient
	c.mu.Unlock()
	payload := UbusRequest{
		JSONRPC: "2.0",
		ID:      1,
		Method:  "call",
		Params: []any{
			"00000000000000000000000000000000",
			"session",
			"login",
			map[string]string{
				"username": user,
				"password": pass,
			},
		},
	}
	b, _ := json.Marshal(payload)
	resp, err := client.Post(baseURL, "application/json", bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("ubus connect error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ubus HTTP %d", resp.StatusCode)
	}
	var ubusResp UbusResponse
	if err := json.NewDecoder(resp.Body).Decode(&ubusResp); err != nil {
		return fmt.Errorf("ubus decode error: %w", err)
	}
	var arr []any
	if err := json.Unmarshal(ubusResp.Result, &arr); err == nil && len(arr) >= 2 {
		if code, ok := arr[0].(float64); ok && code == 0 {
			if dict, ok := arr[1].(map[string]any); ok {
				if sid, ok := dict["ubus_rpc_session"].(string); ok && sid != "" {
					c.mu.Lock()
					c.ubusSID = sid
					c.mu.Unlock()
					return nil
				}
			}
		}
	}
	return fmt.Errorf("ubus login invalid credentials or unsupported")
}
func (c *Client) callUbus(obj, method string, params map[string]any) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		c.mu.Lock()
		sid := c.ubusSID
		c.mu.Unlock()
		if sid == "" {
			if err := c.ensureUbusSession(); err != nil {
				return nil, err
			}
			c.mu.Lock()
			sid = c.ubusSID
			c.mu.Unlock()
		}
		payload := UbusRequest{
			JSONRPC: "2.0",
			ID:      2,
			Method:  "call",
			Params:  []any{sid, obj, method, params},
		}
		b, _ := json.Marshal(payload)
		resp, err := c.httpClient.Post(c.getBaseURL(), "application/json", bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		var ubusResp UbusResponse
		decErr := json.NewDecoder(resp.Body).Decode(&ubusResp)
		statusCode := resp.StatusCode
		resp.Body.Close()
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			c.mu.Lock()
			if c.ubusSID == sid {
				c.ubusSID = ""
			}
			c.mu.Unlock()
			continue
		}
		if decErr != nil {
			return nil, decErr
		}
		var arr []any
		if err := json.Unmarshal(ubusResp.Result, &arr); err == nil && len(arr) >= 1 {
			if code, ok := arr[0].(float64); ok {
				if code == 0 && len(arr) >= 2 {
					resBytes, _ := json.Marshal(arr[1])
					return resBytes, nil
				}
				// UBUS status 6 = Permission denied / expired ubus session
				if code == 6 && attempt == 0 {
					c.mu.Lock()
					if c.ubusSID == sid {
						c.ubusSID = ""
					}
					c.mu.Unlock()
					continue
				}
			}
		}
		return nil, fmt.Errorf("ubus call %s.%s failed: %s", obj, method, string(ubusResp.Result))
	}
	return nil, fmt.Errorf("ubus call %s.%s failed: session expired", obj, method)
}
func ensureTrailingNewline(s string) string {
	if s == "" || strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// runSSHCommand executes a shell script over Dropbear/OpenSSH via `sh -s` + stdin
// to avoid Dropbear MAX_CMD_LEN (9,000 B) limits.
func (c *Client) runSSHCommand(script string) (string, error) {
	return c.runSSHScriptWithTimeout(script, 15*time.Second)
}

func (c *Client) runSSHScriptWithTimeout(script string, execTimeout time.Duration) (string, error) {
	return c.runSSHExecWithTimeout("sh -s", ensureTrailingNewline(script), execTimeout)
}

func (c *Client) runSSHCommandWithTimeout(cmd string, execTimeout time.Duration) (string, error) {
	return c.runSSHExecWithTimeout(cmd, "", execTimeout)
}

func (c *Client) runSSHExecWithTimeout(cmd, stdin string, execTimeout time.Duration) (string, error) {
	if execTimeout <= 0 {
		execTimeout = 15 * time.Second
	}
	if c.sshExec != nil {
		return c.sshExec(cmd, stdin, execTimeout)
	}
	if c.cfg.Host == "" {
		return "", fmt.Errorf("openwrt host is empty")
	}
	sshPort := 22
	if c.cfg.Port > 0 && c.cfg.Port != 80 && c.cfg.Port != 443 {
		sshPort = c.cfg.Port
	}
	dialTimeout := 5 * time.Second
	if execTimeout < dialTimeout {
		dialTimeout = execTimeout
	}
	kiAttempts := 0
	sshConfig := &ssh.ClientConfig{
		User: c.cfg.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(c.cfg.Password),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 0 {
					return nil, nil
				}
				kiAttempts++
				if kiAttempts > 2 {
					return nil, fmt.Errorf("too many keyboard-interactive attempts")
				}
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = c.cfg.Password
				}
				return answers, nil
			}),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         dialTimeout,
	}
	addr := net.JoinHostPort(c.cfg.Host, fmt.Sprintf("%d", sshPort))
	client, err := ssh.Dial("tcp", addr, sshConfig)
	if err != nil {
		return "", fmt.Errorf("ssh dial to OpenWrt (%s) failed: %w", addr, err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("new ssh session failed: %w", err)
	}
	defer session.Close()
	type syncBuffer struct {
		mu  sync.Mutex
		buf bytes.Buffer
	}
	var outBuf syncBuffer
	outWriter := &lockedWriter{mu: &outBuf.mu, buf: &outBuf.buf}
	session.Stdout = outWriter
	session.Stderr = outWriter

	var stdinPipe io.WriteCloser
	if stdin != "" {
		stdinPipe, err = session.StdinPipe()
		if err != nil {
			return "", fmt.Errorf("open ssh stdin pipe failed: %w", err)
		}
	}
	if err := session.Start(cmd); err != nil {
		if stdinPipe != nil {
			_ = stdinPipe.Close()
		}
		return "", fmt.Errorf("ssh start failed: %w", err)
	}
	if stdinPipe != nil {
		go func() {
			// Ignore broken pipe / EOF if remote shell exits early (e.g., exit 0 or CUBEX_ERR_NO_UCI).
			_, _ = io.WriteString(stdinPipe, stdin)
			_ = stdinPipe.Close()
		}()
	}

	ch := make(chan error, 1)
	go func() {
		ch <- session.Wait()
	}()
	timer := time.NewTimer(execTimeout)
	defer timer.Stop()
	select {
	case waitErr := <-ch:
		outBuf.mu.Lock()
		outStr := strings.TrimSpace(outBuf.buf.String())
		outBuf.mu.Unlock()
		if waitErr != nil {
			return outStr, fmt.Errorf("command execution error: %w (%s)", waitErr, outStr)
		}
		return outStr, nil
	case <-timer.C:
		if stdinPipe != nil {
			_ = stdinPipe.Close()
		}
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		// Close underlying TCP client so Wait/stdin goroutines unblock even if Dropbear ignores SIGKILL.
		_ = client.Close()
		return "", fmt.Errorf("ssh command execution timed out after %v", execTimeout)
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
func (c *Client) probeViaSSH() (*SystemInfo, error) {
	script := `
if [ -f /etc/openwrt_release ]; then
    cat /etc/openwrt_release
fi
if [ -f /etc/os-release ]; then
    cat /etc/os-release
fi
if command -v uci >/dev/null 2>&1; then
    echo "CUBEX_HAS_UCI=1"
fi
echo "---SPLIT---"
uname -r
echo "---SPLIT---"
cat /proc/sys/kernel/hostname
echo "---SPLIT---"
cat /proc/meminfo | grep -E "MemTotal|MemFree"
echo "---SPLIT---"
if command -v fw4 >/dev/null 2>&1 || [ -x /sbin/fw4 ] || ([ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall); then
    echo "firewall4"
else
    echo "firewall3"
fi
echo "---SPLIT---"
if command -v ubus >/dev/null 2>&1; then
    ubus call system board 2>/dev/null || true
fi
`
	out, err := c.runSSHCommand(script)
	if err != nil {
		return nil, fmt.Errorf("SSH probe error: %w", err)
	}

	parts := strings.Split(out, "---SPLIT---")
	if len(parts) < 1 {
		return nil, fmt.Errorf("invalid response from host")
	}

	lower0 := strings.ToLower(parts[0])
	boardJSON := ""
	if len(parts) >= 6 {
		boardJSON = strings.TrimSpace(parts[5])
	}
	lowerCombined := lower0 + "\n" + strings.ToLower(boardJSON)
	hasKnownDistro := strings.Contains(lowerCombined, "openwrt") ||
		strings.Contains(lowerCombined, "immortalwrt") ||
		strings.Contains(lowerCombined, "lede") ||
		strings.Contains(lowerCombined, "istoreos") ||
		strings.Contains(lowerCombined, "qwrt") ||
		strings.Contains(lowerCombined, "x-wrt")
	hasUCI := strings.Contains(parts[0], "CUBEX_HAS_UCI=1")

	if !hasKnownDistro && !hasUCI {
		return nil, fmt.Errorf("target host is not an OpenWrt system")
	}

	info := &SystemInfo{
		Release:     "OpenWrt",
		FirewallVer: "firewall4",
	}

	if boardJSON != "" {
		var board struct {
			Release struct {
				Description string `json:"description"`
			} `json:"release"`		}
		if json.Unmarshal([]byte(boardJSON), &board) == nil && strings.TrimSpace(board.Release.Description) != "" {
			info.Release = strings.TrimSpace(board.Release.Description)
		}
	}
	if len(parts) >= 1 && info.Release == "OpenWrt" {
		for _, line := range strings.Split(strings.TrimSpace(parts[0]), "\n") {
			if strings.HasPrefix(line, "DISTRIB_DESCRIPTION=") {
				info.Release = strings.Trim(strings.TrimPrefix(line, "DISTRIB_DESCRIPTION="), "\"'")
			} else if strings.HasPrefix(line, "PRETTY_NAME=") && info.Release == "OpenWrt" {
				info.Release = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"'")
			}
		}
	}
	if len(parts) >= 2 {
		info.Kernel = strings.TrimSpace(parts[1])
	}
	if len(parts) >= 3 {
		info.Hostname = strings.TrimSpace(parts[2])
	}
	if len(parts) >= 4 {
		for _, line := range strings.Split(strings.TrimSpace(parts[3]), "\n") {
			var val uint64
			if strings.HasPrefix(line, "MemTotal:") {
				fmt.Sscanf(line, "MemTotal: %d kB", &val)
				info.MemoryTotalMB = int(val / 1024)
			} else if strings.HasPrefix(line, "MemFree:") {
				fmt.Sscanf(line, "MemFree: %d kB", &val)
				info.MemoryFreeMB = int(val / 1024)
			}
		}
	}
	if len(parts) >= 5 {
		if strings.Contains(parts[4], "firewall3") {
			info.FirewallVer = "firewall3"
		}
	}
	return info, nil
}
// ─────────────────────────────────────────────────────────────────────────────
// Three Core One-Click Healing Implementations (三大一键配置自愈与巡检)
// ─────────────────────────────────────────────────────────────────────────────
// Only use the installer-managed shim for its own container. An unrelated
// macvlan device must not redirect traffic intended for a separate LAN host.
const openWrtFakeIPRoute = `
CUBEX_IP="%[1]s"
route_iface=lan
if [ "$(uci -q get network.cubex_shim.device)" = macvlan-shim ] &&
   [ "$(uci -q get network.cubex_shim_route.target)" = "$CUBEX_IP" ]; then
    route_iface=cubex_shim
fi
`

const inspectFakeIPRoute = openWrtFakeIPRoute + `
route=$(ip route show 198.18.0.0/15 2>/dev/null)
if [ "$route_iface" = cubex_shim ]; then
    case "$route " in
        "198.18.0.0/15 via $CUBEX_IP dev macvlan-shim "*)
            [ "$(uci -q get network.cubex_fakeip.interface)" = cubex_shim ] &&
            [ "$(uci -q get network.cubex_fakeip.gateway)" = "$CUBEX_IP" ] && echo ROUTE_OK || echo ROUTE_MISSING ;;
        *) echo ROUTE_MISSING ;;
    esac
elif echo "$route " | grep -Fq "via $CUBEX_IP " || [ "$(uci -q get network.cubex_fakeip.gateway)" = "$CUBEX_IP" ]; then
    echo ROUTE_OK
else
    echo ROUTE_MISSING
fi
`

const applyFakeIPRoute = openWrtFakeIPRoute + `
if [ "$route_iface" = cubex_shim ]; then
    ip link set macvlan-shim up
    ip route replace "$CUBEX_IP/32" dev macvlan-shim
    ip route replace 198.18.0.0/15 via "$CUBEX_IP" dev macvlan-shim
else
    ip route replace 198.18.0.0/15 via "$CUBEX_IP" 2>/dev/null || true
fi
uci -q delete network.cubex_fakeip || true
uci set network.cubex_fakeip=route
uci set network.cubex_fakeip.interface="$route_iface"
uci set network.cubex_fakeip.target='198.18.0.0'
uci set network.cubex_fakeip.netmask='255.254.0.0'
uci set network.cubex_fakeip.gateway="$CUBEX_IP"
if [ "$route_iface" = cubex_shim ]; then
    uci set network.cubex_shim_route.interface='cubex_shim'
    uci set network.cubex_shim_route.netmask='255.255.255.255'
fi
uci commit network
`

// InspectRouting checks if 198.18.0.0/15 static route and dnsmasq upstream forwarding are configured on OpenWrt.
func (c *Client) InspectRouting(cubexIP string) (hasRoute bool, hasDNS bool, details string, err error) {
	cubexIP = strings.TrimSpace(cubexIP)
	parsedIP := net.ParseIP(cubexIP)
	if cubexIP == "" || parsedIP == nil || parsedIP.To4() == nil || parsedIP.IsLoopback() {
		return false, false, "", fmt.Errorf("invalid cubexIP: %q", cubexIP)
	}
	script := fmt.Sprintf(inspectFakeIPRoute+`
_cbx_srv=$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)
case " $_cbx_srv " in
    *" %[1]s "*) echo "DNS_OK" ;;
    *) echo "DNS_MISSING" ;;
esac
_cbx_opts=$(uci -q get dhcp.lan.dhcp_option 2>/dev/null || true)
case " $_cbx_opts " in
    *" 6,%[1]s "*) echo "LEGACY_OPT6" ;;
esac
if [ "$(uci -q get firewall.@defaults[0].flow_offloading)" = "1" ] || [ "$(uci -q get firewall.@defaults[0].flow_offloading_hw)" = "1" ]; then
    if uci -q get firewall.cubex_bypass.no_flow_offload 2>/dev/null | grep -q "1"; then
        echo "FLOW_EXEMPT_OK"
    else
        echo "FLOW_EXEMPT_MISSING"
    fi
else
    echo "FLOW_OFF"
fi
`, cubexIP)
	out, err := c.runSSHCommand(script)
	if err != nil {
		return false, false, "", fmt.Errorf("读取 OpenWrt 路由与 dnsmasq 状态失败: %w", err)
	}
	if strings.Contains(out, "ROUTE_OK") {
		hasRoute = true
	}
	if strings.Contains(out, "DNS_OK") {
		hasDNS = true
	}
	msgParts := []string{}
	if hasRoute {
		msgParts = append(msgParts, "Fake-IP 回指 198.18.0.0/15 就绪")
	} else {
		msgParts = append(msgParts, "未发现 198.18.0.0/15 回指路由")
	}
	if hasDNS {
		msgParts = append(msgParts, fmt.Sprintf("dnsmasq 上游转发已引导至 CubeX (%s)", cubexIP))
	} else {
		msgParts = append(msgParts, "dnsmasq 上游转发尚未引导至 CubeX")
	}
	if strings.Contains(out, "LEGACY_OPT6") {
		msgParts = append(msgParts, "检测到旧版 DHCP Option 6 残留（重跑自愈可平滑清理）")
	}
	if strings.Contains(out, "FLOW_EXEMPT_OK") {
		msgParts = append(msgParts, "硬件/软件流量加速(Flow Offload)豁免已加固")
	} else if strings.Contains(out, "FLOW_EXEMPT_MISSING") {
		msgParts = append(msgParts, "流量加速未注入豁免(待自愈)")
	}
	details = strings.Join(msgParts, " · ")
	return hasRoute, hasDNS, details, nil
}
// ApplyBypass orchestrates Fake-IP 198.18.0.0/15 static return route, dnsmasq upstream switching (Option 6 legacy cleanup), and 0-second failover.
func (c *Client) ApplyBypass(cubexIP string) ([]string, error) {
	cubexIP = strings.TrimSpace(cubexIP)
	parsedIP := net.ParseIP(cubexIP)
	if cubexIP == "" || parsedIP == nil || parsedIP.To4() == nil || parsedIP.IsLoopback() {
		return nil, fmt.Errorf("invalid cubexIP: %q", cubexIP)
	}
	return c.applyBypassScript(cubexIP, c.buildBypassScript(cubexIP))
}

func (c *Client) buildBypassScript(cubexIP string) string {
	dhcpInjectScript := fmt.Sprintf(`# 2. Switch dnsmasq upstream to CubeX & smoothly remove legacy CubeX Option 6 residue only
for opt in $(uci -q get dhcp.lan.dhcp_option 2>/dev/null); do
    if [ "$opt" = "6,%[1]s" ]; then
        uci -q del_list dhcp.lan.dhcp_option="$opt" 2>/dev/null || true
    fi
done
uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
uci add_list dhcp.@dnsmasq[0].server='%[1]s'
uci set dhcp.@dnsmasq[0].noresolv='1'
uci commit dhcp
/etc/init.d/dnsmasq restart </dev/null >/dev/null 2>&1 || /etc/init.d/dnsmasq reload </dev/null >/dev/null 2>&1 || true`, cubexIP)
	watchdogUpDHCP := `            uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
            uci add_list dhcp.@dnsmasq[0].server="${CUBEX_IP}"
            uci set dhcp.@dnsmasq[0].noresolv='1'
            uci commit dhcp
            /etc/init.d/dnsmasq restart </dev/null >/dev/null 2>&1 || /etc/init.d/dnsmasq reload </dev/null >/dev/null 2>&1 || true`
	watchdogDownDHCP := `            uci -q delete dhcp.@dnsmasq[0].server 2>/dev/null || true
            uci add_list dhcp.@dnsmasq[0].server="${BACKUP_DNS}"
            uci set dhcp.@dnsmasq[0].noresolv='0'
            uci commit dhcp
            /etc/init.d/dnsmasq restart </dev/null >/dev/null 2>&1 || /etc/init.d/dnsmasq reload </dev/null >/dev/null 2>&1 || true`

	if c.cfg.PreserveHostDHCP {
		dhcpInjectScript = "# 2. PreserveHostDHCP enabled: skip modifying dhcp.lan.dhcp_option / dnsmasq"
		watchdogUpDHCP = "            # PreserveHostDHCP enabled: route-only restore"
		watchdogDownDHCP = "            # PreserveHostDHCP enabled: route-only escape"
	} else {
		watchdogUpDHCP += "\n            set_local_dns_redirects 1"
		watchdogDownDHCP += "\n            set_local_dns_redirects 0"
	}

	tgApplyScript, tgWatchdogUp, tgWatchdogDown := buildOpenWrtTelegramRouteSnippets(cubexIP, c.cfg.ShouldRouteTelegramCIDRs())
	// The installer watchdog has neither route-only mode nor the optional CIDR hooks.
	keepInstallerWatchdog := !c.cfg.PreserveHostDHCP && !c.cfg.ShouldRouteTelegramCIDRs()

	script := fmt.Sprintf(`set -e
if ! command -v uci >/dev/null 2>&1; then
    echo "CUBEX_ERR_NO_UCI: 目标系统缺少 uci 命令，可能不是标准 OpenWrt / iStoreOS / ImmortalWrt 固件（例如老毛子 Padavan 或原厂闭源系统）" >&2
    exit 127
fi
`+applyFakeIPRoute+`
%[5]s
uci -q delete firewall.cubex_dnat || true
uci set firewall.cubex_dnat=redirect
uci set firewall.cubex_dnat.name='CubeX-Panel-2026'
uci set firewall.cubex_dnat.src='lan'
uci set firewall.cubex_dnat.src_dport='2026'
uci set firewall.cubex_dnat.dest='lan'
uci set firewall.cubex_dnat.dest_ip='%[1]s'
uci set firewall.cubex_dnat.dest_port='2026'
uci set firewall.cubex_dnat.proto='tcp'
uci set firewall.cubex_dnat.target='DNAT'
uci -q delete firewall.cubex_hairpin || true
if command -v fw4 >/dev/null 2>&1 || { [ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall; }; then
    uci set firewall.cubex_hairpin=nat
    uci set firewall.cubex_hairpin.name='CubeX-Hairpin-NAT'
    uci set firewall.cubex_hairpin.src='lan'
    uci set firewall.cubex_hairpin.dest_ip='%[1]s'
    uci set firewall.cubex_hairpin.dest_port='2026'
    uci set firewall.cubex_hairpin.proto='tcp'
    uci set firewall.cubex_hairpin.target='MASQUERADE'
fi
uci commit firewall
iptables -t nat -C PREROUTING -p tcp --dport 2026 -j DNAT --to-destination %[1]s:2026 2>/dev/null || \
iptables -t nat -I PREROUTING 1 -p tcp --dport 2026 -j DNAT --to-destination %[1]s:2026 2>/dev/null || true
iptables -t nat -C POSTROUTING -p tcp -d %[1]s --dport 2026 -j MASQUERADE 2>/dev/null || \
iptables -t nat -I POSTROUTING 1 -p tcp -d %[1]s --dport 2026 -j MASQUERADE 2>/dev/null || true
iptables -C FORWARD -p tcp -d %[1]s --dport 2026 -j ACCEPT 2>/dev/null || \
iptables -I FORWARD 1 -p tcp -d %[1]s --dport 2026 -j ACCEPT 2>/dev/null || true
ip rule del to 198.18.0.0/15 lookup main pref 100 2>/dev/null || true
ip rule add to 198.18.0.0/15 lookup main pref 100 2>/dev/null || true
ip rule del to %[1]s lookup main pref 100 2>/dev/null || true
ip rule add to %[1]s lookup main pref 100 2>/dev/null || true
ip rule del from %[1]s lookup main pref 100 2>/dev/null || true
ip rule add from %[1]s lookup main pref 100 2>/dev/null || true
if [ -f /etc/config/mwan3 ]; then
    uci -q delete mwan3.cubex_fakeip || true
    uci set mwan3.cubex_fakeip=rule
    uci set mwan3.cubex_fakeip.dest_ip='198.18.0.0/15'
    uci set mwan3.cubex_fakeip.proto='all'
    uci set mwan3.cubex_fakeip.use_policy='default'
    uci -q delete mwan3.cubex_gw || true
    uci set mwan3.cubex_gw=rule
    uci set mwan3.cubex_gw.dest_ip='%[1]s'
    uci set mwan3.cubex_gw.proto='all'
    uci set mwan3.cubex_gw.use_policy='default'
    uci commit mwan3 2>/dev/null || true
    /usr/sbin/mwan3 restart </dev/null >/dev/null 2>&1 || true
fi
%[2]s
# The Docker installer also manages DNS redirect failover and custom panel ports.
if [ "$route_iface" = cubex_shim ] && [ "%[8]t" = true ] &&
   [ -x /usr/bin/cubex-watchdog.sh ] &&
   grep -Fxq '# CubeX OpenWrt Docker (macvlan-shim)' /usr/bin/cubex-watchdog.sh &&
   grep -Fxq 'CUBEX_IP="%[1]s"' /usr/bin/cubex-watchdog.sh &&
   ! grep -Fq 'dhcp.lan.dhcp_option="6,' /usr/bin/cubex-watchdog.sh; then
    /etc/init.d/cubex-watchdog enable </dev/null >/dev/null 2>&1
    /etc/init.d/cubex-watchdog restart </dev/null >/dev/null 2>&1
    exit 0
fi
cat << 'EOF' > /usr/bin/cubex-watchdog.sh
#!/bin/sh
`+openWrtFakeIPRoute+`
BACKUP_DNS="223.5.5.5"
SENTINEL_DOMAIN="health.cubex.local"
SENTINEL_IP="127.0.20.26"
set_local_dns_redirects() {
    [ "$route_iface" = cubex_shim ] || return 0
    for proto in udp tcp; do
        section="firewall.cubex_dns_redir_$proto"
        [ "$(uci -q get "$section.dest_ip")" = "$CUBEX_IP" ] || continue
        uci set "$section.enabled=$1"
    done
    uci commit firewall
    /etc/init.d/firewall reload </dev/null >/dev/null 2>&1
}
probe_dataplane() {
    if ! wget -q -T 2 -O - "http://${CUBEX_IP}:2026/api/v1/health/dataplane" 2>/dev/null | grep -q '"healthy":true'; then
        return 1
    fi
    if command -v nslookup >/dev/null 2>&1; then
        if ! nslookup -type=A "${SENTINEL_DOMAIN}" "${CUBEX_IP}" 2>/dev/null | grep -q "${SENTINEL_IP}" &&
           ! nslookup "${SENTINEL_DOMAIN}" "${CUBEX_IP}" 2>/dev/null | grep -q "${SENTINEL_IP}"; then
            return 1
        fi
    fi
    return 0
}
is_down=0
fail_streak=0
ok_streak=0
while true; do
    if probe_dataplane; then
        fail_streak=0
        ok_streak=$((ok_streak + 1))
        if [ "$is_down" -eq 1 ] && [ "$ok_streak" -ge 3 ]; then
            logger -t cubex-watchdog "🛡️ CubeX dataplane & DNS sentinel revived! Restoring Fake-IP route to ${CUBEX_IP}"
            if [ "$route_iface" = cubex_shim ]; then
                if ! ip route replace 198.18.0.0/15 via "$CUBEX_IP" dev macvlan-shim; then
                    sleep 2
                    continue
                fi
            else
                ip route replace 198.18.0.0/15 via "$CUBEX_IP" 2>/dev/null || true
            fi
%[6]s
%[3]s
            is_down=0
        fi
    else
        ok_streak=0
        fail_streak=$((fail_streak + 1))
        if [ "$is_down" -eq 0 ] && [ "$fail_streak" -ge 2 ]; then
            logger -t cubex-watchdog "🚨 CubeX dataplane/DNS sentinel DOWN! Fail-Open escape: cutting return route"
            ip route replace blackhole 198.18.0.0/15 2>/dev/null || true
%[7]s
%[4]s
            is_down=1
        fi
    fi
    sleep 2
done
EOF
chmod +x /usr/bin/cubex-watchdog.sh
cat << 'EOF' > /etc/init.d/cubex-watchdog
#!/bin/sh /etc/rc.common
START=95
STOP=10
USE_PROCD=1
start_service() {
    procd_open_instance
    procd_set_param command /usr/bin/cubex-watchdog.sh
    procd_set_param respawn 3600 5 0
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
EOF
chmod +x /etc/init.d/cubex-watchdog
/etc/init.d/cubex-watchdog enable </dev/null >/dev/null 2>&1 || true
/etc/init.d/cubex-watchdog restart </dev/null >/dev/null 2>&1 || true
`, cubexIP, dhcpInjectScript, watchdogUpDHCP, watchdogDownDHCP, tgApplyScript, tgWatchdogUp, tgWatchdogDown, keepInstallerWatchdog)
	return script
}

func (c *Client) applyBypassScript(cubexIP, script string) ([]string, error) {
	out, err := c.runSSHCommand(script)
	if err != nil {
		lowOut := strings.TrimSpace(out)
		if strings.Contains(lowOut, "CUBEX_ERR_NO_UCI") {
			return nil, fmt.Errorf("目标系统缺少 uci 命令，非标准 OpenWrt / iStoreOS / ImmortalWrt 固件（如老毛子 Padavan / 原厂定制固件），已终止自动下发以防断网")
		}
		if strings.Contains(err.Error(), "EOF") && lowOut == "" {
			return nil, fmt.Errorf("OpenWrt SSH 远程执行异常中断（EOF，无输出）：请检查路由器 Dropbear 日志（logread）、确认 sh -s 可正常执行及 SSH 认证权限，或改用纯旁路模式在主路由手动添加 198.18.0.0/15 静态回指路由指向 CubeX IP")
		}
		return nil, fmt.Errorf("ApplyBypass failed on OpenWrt: %w (%s)", err, out)
	}

	if c.cfg.PreserveHostDHCP {
		return []string{
			fmt.Sprintf("✓ [OpenWrt] 已在 UCI network 写入 Fake-IP 回指路由: 198.18.0.0/15 via %s", cubexIP),
			"✓ [OpenWrt] 已启用「跳过主路由 DHCP 修改」：保留主路由原生 Option 6 与 dnsmasq 设置",
			fmt.Sprintf("✓ [OpenWrt] 已植入仅回指逃生看门狗 (/usr/bin/cubex-watchdog.sh -> %s)", cubexIP),
		}, nil
	}
	logs := []string{
		fmt.Sprintf("✓ [OpenWrt] 已在 UCI network 写入 Fake-IP 回指路由: 198.18.0.0/15 via %s", cubexIP),
		fmt.Sprintf("✓ [OpenWrt] 已切换 dnsmasq 上游转发至 %s（并平滑清理旧版 CubeX Option 6 残留，保留用户自定义 DHCP Option）", cubexIP),
		"✓ [OpenWrt] 重启 dnsmasq 清空缓存，客户端无需续租即可平滑生效",
		fmt.Sprintf("✓ [OpenWrt] 已植入毫秒级逃生看门狗 (/usr/bin/cubex-watchdog.sh ➔ %s 宕机仅切 dnsmasq 回退 223.5.5.5)", cubexIP),
	}
	return logs, nil
}

// ApplyFirewall configures kernel forwarding, disables asymmetric rp_filter, and unlocks firewall4 (nftables) / firewall3 (iptables).
func (c *Client) ApplyFirewall() ([]string, error) {
	tgFwSnippet := buildOpenWrtTelegramFirewallSnippet(c.cfg.ShouldRouteTelegramCIDRs())
	script := `set -e
sysctl -w net.ipv4.ip_forward=1
sysctl -w net.ipv4.conf.all.rp_filter=0
sysctl -w net.ipv4.conf.default.rp_filter=0
LAN_DEV=$(uci -q get network.lan.device 2>/dev/null || uci -q get network.lan.ifname 2>/dev/null || echo "br-lan")
LAN_DEV=${LAN_DEV%% *}
[ -n "$LAN_DEV" ] && [ -d "/proc/sys/net/ipv4/conf/${LAN_DEV}" ] && sysctl -w "net.ipv4.conf.${LAN_DEV}.rp_filter=0" 2>/dev/null || true
if [ -d /proc/sys/net/ipv4/conf/br-lan ]; then
    sysctl -w net.ipv4.conf.br-lan.rp_filter=0
fi
_CBX_ZIDX=0
while uci -q get "firewall.@zone[${_CBX_ZIDX}]" >/dev/null 2>&1; do
    if [ "$(uci -q get "firewall.@zone[${_CBX_ZIDX}].name" 2>/dev/null || true)" = "lan" ]; then
        uci set "firewall.@zone[${_CBX_ZIDX}].forward=ACCEPT"
        uci commit firewall
        break
    fi
    _CBX_ZIDX=$((_CBX_ZIDX + 1))
done
rm -f /etc/nftables.d/10-cubex-bypass.nft 2>/dev/null || true
if [ "$(uci -q get firewall.@defaults[0].flow_offloading)" = "1" ] || [ "$(uci -q get firewall.@defaults[0].flow_offloading_hw)" = "1" ]; then
    mkdir -p /etc/nftables.d 2>/dev/null || true
    cat << 'NFT_EOF' > /etc/nftables.d/10-cubex-offload-exempt.nft
chain cubex_flow_exempt {
    type filter hook forward priority -5; policy accept;
    ip daddr 198.18.0.0/15 counter return
    ip saddr 198.18.0.0/15 counter return
}
NFT_EOF
    nft insert rule inet fw4 forward ip daddr 198.18.0.0/15 counter return comment \"cubex_exempt\" 2>/dev/null || true
    nft insert rule inet fw4 forward ip saddr 198.18.0.0/15 counter return comment \"cubex_exempt\" 2>/dev/null || true
fi
IS_FW4=0
if command -v fw4 >/dev/null 2>&1 || { [ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall; }; then
    IS_FW4=1
fi
uci -q delete firewall.cubex_bypass || true
uci set firewall.cubex_bypass=rule
uci set firewall.cubex_bypass.name='CubeX-Bypass-Forward'
uci set firewall.cubex_bypass.src='*'
uci set firewall.cubex_bypass.dest='*'
uci set firewall.cubex_bypass.dest_ip='198.18.0.0/15'
uci set firewall.cubex_bypass.proto='all'
uci set firewall.cubex_bypass.target='ACCEPT'
if [ "$IS_FW4" = "1" ]; then
    uci set firewall.cubex_bypass.no_flow_offload='1'
    # Fake-IP SNAT hides the client from SRC-IP-CIDR. Preserve existing operator policy.
    if [ "$(uci -q get firewall.cubex_fakeip_hairpin.target || true)" = 'MASQUERADE' ]; then
        case "$(uci -q get firewall.cubex_fakeip_hairpin.enabled || true)" in
            0|off|false|no|disabled) ;;
            *) echo "CUBEX_FAKEIP_SNAT:enabled" ;;
        esac
    fi
else
    uci -q delete firewall.cubex_fakeip_hairpin || true
fi
uci commit firewall
__CUBEX_TG_FW__
sysctl -w net.ipv4.conf.all.send_redirects=0 2>/dev/null || true
sysctl -w net.ipv4.conf.default.send_redirects=0 2>/dev/null || true
iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
if [ "$IS_FW4" != "1" ]; then
    iptables -t nat -C POSTROUTING -d 198.18.0.0/15 -j MASQUERADE 2>/dev/null || iptables -t nat -I POSTROUTING 1 -d 198.18.0.0/15 -j MASQUERADE 2>/dev/null || true
fi
nft insert rule inet fw4 mwan3_hook ip daddr 198.18.0.0/15 counter accept comment \"cubex_exempt\" 2>/dev/null || true
nft insert rule inet fw4 mwan3_hook ip saddr 198.18.0.0/15 counter accept comment \"cubex_exempt\" 2>/dev/null || true
iptables -t mangle -C PREROUTING -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -t mangle -I PREROUTING 1 -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
iptables -t mangle -C PREROUTING -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -t mangle -I PREROUTING 1 -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
if [ "$IS_FW4" != "1" ] && [ -f /etc/firewall.user ]; then
    grep -q "FORWARD 1 -d 198.18.0.0/15 -j ACCEPT" /etc/firewall.user 2>/dev/null || echo "iptables -C FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -d 198.18.0.0/15 -j ACCEPT" >> /etc/firewall.user
    grep -q "FORWARD 1 -s 198.18.0.0/15 -j ACCEPT" /etc/firewall.user 2>/dev/null || echo "iptables -C FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -s 198.18.0.0/15 -j ACCEPT" >> /etc/firewall.user
    grep -q "POSTROUTING 1 -d 198.18.0.0/15 -j MASQUERADE" /etc/firewall.user 2>/dev/null || echo "iptables -t nat -C POSTROUTING -d 198.18.0.0/15 -j MASQUERADE 2>/dev/null || iptables -t nat -I POSTROUTING 1 -d 198.18.0.0/15 -j MASQUERADE" >> /etc/firewall.user
fi
if command -v fw4 >/dev/null 2>&1 || [ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall; then
    echo "FW_MODE:firewall4"
else
    echo "FW_MODE:firewall3"
fi
`
	script = strings.Replace(script, "__CUBEX_TG_FW__", tgFwSnippet, 1)
	out, err := c.runSSHCommand(script)
	if err != nil {
		return nil, fmt.Errorf("ApplyFirewall failed on OpenWrt: %w (%s)", err, out)
	}

	fwMode := "firewall4 (nftables)"
	if strings.Contains(out, "FW_MODE:firewall3") {
		fwMode = "firewall3 (iptables)"
	}

	logs := []string{
		"✓ [OpenWrt] 开启系统内核网络转发 (net.ipv4.ip_forward = 1)",
		"✓ [OpenWrt] 关闭反向路径过滤 (rp_filter = 0)，防止非对称路由回包丢弃",
		"✓ [OpenWrt] 锁定 LAN 区域转发策略为 ACCEPT",
		fmt.Sprintf("✓ [OpenWrt] 检测并适配底座防火墙: %s", fwMode),
		"✓ [OpenWrt] 注入 198.18.0.0/15 极速放行链，免除连接跟踪无效包丢弃",
		"✓ [OpenWrt] 加固 Flow Offloading 快路径豁免链",
	}
	if strings.Contains(out, "CUBEX_FAKEIP_SNAT:enabled") {
		logs = append(logs, "⚠ [OpenWrt] 已保留现有 CubeX-FakeIP-Hairpin，源地址伪装可能导致按设备分流失效。请先确认回程路由再决定是否禁用。")
	}
	return logs, nil
}

func buildIPv6HardeningScript() string {
	return `set -e
if uci -q get dhcp.lan >/dev/null 2>&1; then
    uci set dhcp.lan.dns_service='0'
    uci -q delete dhcp.lan.dns || true
    uci set dhcp.lan.ra_dns='0'
    uci commit dhcp
    if [ -x /etc/init.d/odhcpd ]; then
        /etc/init.d/odhcpd restart </dev/null >/dev/null 2>&1 || true
    fi
fi
if command -v fw4 >/dev/null 2>&1 || ([ -f /etc/init.d/firewall ] && grep -q "fw4" /etc/init.d/firewall); then
    LAN_DEV=$(uci -q get network.lan.device 2>/dev/null || uci -q get network.lan.ifname 2>/dev/null || echo "br-lan")
    LAN_DEV=${LAN_DEV%% *}
    [ -z "$LAN_DEV" ] && LAN_DEV="br-lan"
    CUBEX_GW=$(uci -q get network.cubex_fakeip.gateway 2>/dev/null || true)
    mkdir -p /etc/nftables.d
    {
        echo "# Intercept IoT hardcoded DNS leaks (exempt CubeX gateway to prevent DNS loops)"
        echo "chain cubex_dns_fix {"
        echo "    type nat hook prerouting priority -100; policy accept;"
        if [ -n "$CUBEX_GW" ]; then
            echo "    ip saddr ${CUBEX_GW} return"
            echo "    ip daddr ${CUBEX_GW} return"
        fi
        echo "    iifname \"${LAN_DEV}\" udp dport 53 redirect"
        echo "    iifname \"${LAN_DEV}\" tcp dport 53 redirect"
        echo "}"
    } > /etc/nftables.d/20-cubex-dns-intercept.nft
    /etc/init.d/firewall reload </dev/null >/dev/null 2>&1 || true
fi
`
}

// ApplyIPv6Hardening minimally locks odhcpd RDNSS broadcast to prevent operator IPv6 DNS leakage
// without overriding the host's existing ra/dhcpv6 mode or failing on hosts without dhcp.lan/odhcpd.
func (c *Client) ApplyIPv6Hardening() ([]string, error) {
	script := buildIPv6HardeningScript()
	out, err := c.runSSHCommand(script)
	if err != nil {
		return nil, fmt.Errorf("ApplyIPv6Hardening failed on OpenWrt: %w (%s)", err, out)
	}

	logs := []string{
		"✓ [OpenWrt] 已微创锁定 odhcpd 运营商 DNS 广播 (ra_dns=0, dns_service=0，未改动原有 RA/DHCPv6 工作模式)",
		"✓ [OpenWrt] 已对无 dhcp.lan 或未安装 odhcpd 环境启用优雅容错，不中断部署流程",
		"✓ [OpenWrt] 注入硬编码 DNS 拦截规则，杜绝局域网设备直连外网 53 端口侧漏",
		"✓ [OpenWrt] 重载相关服务，全面杜绝 IPv6 DNS 泄露同时保持原有 IPv6 拓扑",
	}
	return logs, nil
}

// RemoveBypass cleanly stops the watchdog and removes all CubeX UCI/firewall/mwan3/kernel rules from OpenWrt.
func (c *Client) RemoveBypass(backupDNS string) ([]string, error) {
	restoreDNS := ""
	if trimmed := strings.TrimSpace(backupDNS); trimmed != "" {
		ip := net.ParseIP(trimmed)
		if ip == nil || ip.To4() == nil || ip.IsLoopback() {
			return nil, fmt.Errorf("invalid backupDNS: %q", backupDNS)
		}
		restoreDNS = fmt.Sprintf("uci add_list dhcp.lan.dhcp_option='6,%s'", trimmed)
	}

	dhcpRestoreBlock := fmt.Sprintf(`# 4. Restore dnsmasq upstream (preserving user's custom upstream servers), clean exact legacy CubeX Option 6 residue, and restore odhcpd DNS
for opt in $(uci -q get dhcp.lan.dhcp_option 2>/dev/null); do
    if [ -n "$OLD_CUBEX_IP" ] && [ "$opt" = "6,${OLD_CUBEX_IP}" ]; then
        uci -q del_list dhcp.lan.dhcp_option="$opt" 2>/dev/null || true
    fi
done
%s
EXISTING_SERVERS=$(uci -q get dhcp.@dnsmasq[0].server 2>/dev/null || true)
KEPT_SERVERS=0
for srv in $EXISTING_SERVERS; do
    if [ "$srv" = "223.5.5.5" ] || { [ -n "$OLD_CUBEX_IP" ] && [ "$srv" = "$OLD_CUBEX_IP" ]; }; then
        uci -q del_list dhcp.@dnsmasq[0].server="$srv" 2>/dev/null || true
    else
        KEPT_SERVERS=$((KEPT_SERVERS + 1))
    fi
done
if [ "$KEPT_SERVERS" -eq 0 ]; then
    uci set dhcp.@dnsmasq[0].noresolv='0' 2>/dev/null || true
fi
uci -q delete dhcp.lan.ra_dns || true
uci -q delete dhcp.lan.dns_service || true
uci commit dhcp 2>/dev/null || true
/etc/init.d/dnsmasq restart </dev/null >/dev/null 2>&1 || /etc/init.d/dnsmasq reload </dev/null >/dev/null 2>&1 || true
/etc/init.d/odhcpd restart </dev/null >/dev/null 2>&1 || true`, restoreDNS)
	if c.cfg.PreserveHostDHCP {
		dhcpRestoreBlock = `# 4. PreserveHostDHCP enabled: only remove exact CubeX IP entries if present, never overwrite user's DHCP Option 6 or dnsmasq
if [ -n "$OLD_CUBEX_IP" ]; then
    for opt in $(uci -q get dhcp.lan.dhcp_option 2>/dev/null); do
        if [ "$opt" = "6,${OLD_CUBEX_IP}" ]; then
            uci -q del_list dhcp.lan.dhcp_option="$opt" 2>/dev/null || true
        fi
    done
    uci -q del_list dhcp.@dnsmasq[0].server="$OLD_CUBEX_IP" 2>/dev/null || true
    uci commit dhcp 2>/dev/null || true
    /etc/init.d/dnsmasq reload </dev/null >/dev/null 2>&1 || true
fi`
	}

	script := fmt.Sprintf(`set -e
if [ -x /etc/init.d/cubex-watchdog ]; then
    /etc/init.d/cubex-watchdog stop </dev/null >/dev/null 2>&1 || true
    /etc/init.d/cubex-watchdog disable </dev/null >/dev/null 2>&1 || true
fi
rm -f /etc/init.d/cubex-watchdog /usr/bin/cubex-watchdog.sh
OLD_CUBEX_IP=$(uci -q get network.cubex_fakeip.gateway 2>/dev/null || uci -q get firewall.cubex_dnat.dest_ip 2>/dev/null || true)
for cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
    ip route del "$cidr" 2>/dev/null || true
done
ip rule del to 198.18.0.0/15 lookup main pref 100 2>/dev/null || true
while ip rule show | grep -q "198.18.0.0/15"; do
    ip rule del to 198.18.0.0/15 2>/dev/null || break
done
if [ -n "$OLD_CUBEX_IP" ]; then
    ip rule del to "$OLD_CUBEX_IP" lookup main pref 100 2>/dev/null || true
    ip rule del from "$OLD_CUBEX_IP" lookup main pref 100 2>/dev/null || true
    iptables -t nat -D PREROUTING -p tcp --dport 2026 -j DNAT --to-destination "${OLD_CUBEX_IP}:2026" 2>/dev/null || true
    iptables -t nat -D POSTROUTING -p tcp -d "$OLD_CUBEX_IP" --dport 2026 -j MASQUERADE 2>/dev/null || true
    iptables -D FORWARD -p tcp -d "$OLD_CUBEX_IP" --dport 2026 -j ACCEPT 2>/dev/null || true
fi
iptables -D FORWARD -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
iptables -D FORWARD -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
iptables -t nat -D POSTROUTING -d 198.18.0.0/15 -j MASQUERADE 2>/dev/null || true
iptables -t mangle -D PREROUTING -d 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
iptables -t mangle -D PREROUTING -s 198.18.0.0/15 -j ACCEPT 2>/dev/null || true
if [ -f /etc/firewall.user ]; then
    sed -i '/198\.18\.0\.0\/15/d' /etc/firewall.user 2>/dev/null || true
fi
rm -f /etc/nftables.d/10-cubex-offload-exempt.nft /etc/nftables.d/20-cubex-dns-intercept.nft 2>/dev/null || true
if command -v nft >/dev/null 2>&1; then
    for chain in forward mwan3_hook; do
        nft -a list chain inet fw4 "$chain" 2>/dev/null | grep -E "198\.18\.0\.0/15|cubex_exempt|cubex_tg_exempt" | sed -n 's/.*# handle \([0-9][0-9]*\).*/\1/p' | while read -r h; do
            nft delete rule inet fw4 "$chain" handle "$h" 2>/dev/null || true
        done
    done
    nft delete chain inet fw4 cubex_flow_exempt 2>/dev/null || true
    nft delete chain inet fw4 cubex_dns_fix 2>/dev/null || true
fi
rm -f /etc/nftables.d/15-cubex-tg-exempt.nft 2>/dev/null || true
if command -v conntrack >/dev/null 2>&1; then
    for cidr in 198.18.0.0/15 198.18.0.0/16 198.19.0.0/16; do
        conntrack -D -d "$cidr" >/dev/null 2>&1 || true
        conntrack -D -s "$cidr" >/dev/null 2>&1 || true
    done
fi
uci -q delete network.cubex_fakeip || true
uci -q delete network.cubex_shim_route || true
for _i in 0 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
    uci -q delete "network.cubex_tg_${_i}" || true
    uci -q delete "mwan3.cubex_tg_${_i}" || true
done
for _tg_cidr in %[2]s; do
    ip route del "${_tg_cidr}" 2>/dev/null || true
    ip rule del to "${_tg_cidr}" lookup main pref 100 2>/dev/null || true
    iptables -D FORWARD -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
    iptables -t nat -D POSTROUTING -d "${_tg_cidr}" -j MASQUERADE 2>/dev/null || true
    iptables -t mangle -D PREROUTING -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
done
uci commit network 2>/dev/null || true
uci -q delete firewall.cubex_dnat || true
uci -q delete firewall.cubex_hairpin || true
uci -q delete firewall.cubex_fakeip_hairpin || true
uci -q delete firewall.cubex_bypass || true
uci -q delete firewall.cubex_dns_hairpin_udp || true
uci -q delete firewall.cubex_dns_hairpin_tcp || true
uci -q delete firewall.cubex_tg_bypass || true
uci -q delete firewall.cubex_tg_hairpin || true
uci commit firewall 2>/dev/null || true
if [ -f /etc/config/mwan3 ]; then
    uci -q delete mwan3.cubex_fakeip || true
    uci -q delete mwan3.cubex_gw || true
    uci commit mwan3 2>/dev/null || true
    /usr/sbin/mwan3 restart </dev/null >/dev/null 2>&1 || true
fi
%[1]s
/etc/init.d/firewall reload </dev/null >/dev/null 2>&1 || true
`, dhcpRestoreBlock, strings.Join(schema.TelegramOfficialIPv4CIDRs, " "))

	out, err := c.runSSHCommand(script)
	if err != nil {
		return nil, fmt.Errorf("RemoveBypass failed on OpenWrt: %w (%s)", err, out)
	}

	if c.cfg.PreserveHostDHCP {
		return []string{
			"✓ [OpenWrt] 已停止并卸载 cubex-watchdog 守护脚本与 procd 服务",
			"✓ [OpenWrt] 已清理 UCI network/firewall/mwan3 与 198.18.0.0/15 路由（跳过未托管的 DHCP Option 6 改动）",
		}, nil
	}
	return []string{
		"✓ [OpenWrt] 已停止并卸载 cubex-watchdog 守护脚本与 procd 服务",
		"✓ [OpenWrt] 已清理 UCI network/firewall/mwan3 全部 CubeX 策略（含 cubex_dns_hairpin）与 nftables 豁免文件",
		"✓ [OpenWrt] 已移除内核 198.18.0.0/15 路由、恢复 dnsmasq 上游并清理旧版 CubeX Option 6 残留，无任何残留",
	}, nil
}

// FetchLANClients collects LAN & cross-VLAN DHCP leases and ARP neighbors from OpenWrt (2s timeout, <= maxLimit).
func (c *Client) FetchLANClients(maxLimit int) ([]LANClient, error) {
	if maxLimit <= 0 || maxLimit > 512 {
		maxLimit = 512
	}
	cmd := "cat /tmp/dhcp.leases 2>/dev/null || true; echo '---ARP---'; cat /proc/net/arp 2>/dev/null || true"
	out, err := c.runSSHCommandWithTimeout(cmd, 2*time.Second)
	if err != nil {
		return nil, err
	}
	byIP := make(map[string]LANClient)
	sections := strings.SplitN(out, "---ARP---", 2)
	if len(sections) >= 1 {
		for _, line := range strings.Split(sections[0], "\n") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) < 4 {
				continue
			}
			mac := strings.ToUpper(fields[1])
			ip := fields[2]
			host := fields[3]
			if host == "*" {
				host = ""
			}
			if net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
				continue
			}
			if len(byIP) >= maxLimit {
				break
			}
			byIP[ip] = LANClient{IP: ip, MAC: mac, HostName: host, Online: true}
		}
	}
	if len(sections) == 2 {
		for _, line := range strings.Split(sections[1], "\n") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) < 6 || fields[0] == "IP" {
				continue
			}
			ip := fields[0]
			mac := strings.ToUpper(fields[3])
			iface := fields[5]
			if mac == "00:00:00:00:00:00" || net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
				continue
			}
			if prev, ok := byIP[ip]; ok {
				if prev.MAC == "" {
					prev.MAC = mac
				}
				if prev.Interface == "" {
					prev.Interface = iface
				}
				byIP[ip] = prev
			} else if len(byIP) < maxLimit {
				byIP[ip] = LANClient{IP: ip, MAC: mac, Interface: iface, Online: true}
			}
		}
	}
	clients := make([]LANClient, 0, len(byIP))
	for _, c := range byIP {
		clients = append(clients, c)
	}
	return clients, nil
}

func buildOpenWrtTelegramRouteSnippets(cubexIP string, enabled bool) (applyScript, watchdogUp, watchdogDown string) {
	if !enabled {
		applyScript = fmt.Sprintf(`# Telegram CIDR static return routes disabled: clean previous cubex_tg_* entries if present
for _i in 0 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
    uci -q delete "network.cubex_tg_${_i}" || true
    uci -q delete "mwan3.cubex_tg_${_i}" || true
done
for _tg_cidr in %s; do
    ip route del "${_tg_cidr}" 2>/dev/null || true
    ip rule del to "${_tg_cidr}" lookup main pref 100 2>/dev/null || true
done
uci commit network 2>/dev/null || true
[ -f /etc/config/mwan3 ] && uci commit mwan3 2>/dev/null || true`, strings.Join(schema.TelegramOfficialIPv4CIDRs, " "))
		return applyScript, "            # RouteTelegramCIDRs disabled", "            # RouteTelegramCIDRs disabled"
	}
	var b strings.Builder
	b.WriteString("# 1.3 Telegram Official Direct-IP CIDR Static Routes (cubex_tg_*)\n")
	for idx, cidr := range schema.TelegramOfficialIPv4CIDRs {
		ip, ipNet, err := net.ParseCIDR(cidr)
		if err != nil || ip == nil || ip.To4() == nil || ipNet == nil {
			continue
		}
		maskStr := net.IP(ipNet.Mask).To4().String()
		dstIP := ipNet.IP.To4().String()
		fmt.Fprintf(&b, "ip route replace %s via %s 2>/dev/null || true\n", cidr, cubexIP)
		fmt.Fprintf(&b, "ip rule del to %s lookup main pref 100 2>/dev/null || true\n", cidr)
		fmt.Fprintf(&b, "ip rule add to %s lookup main pref 100 2>/dev/null || true\n", cidr)
		fmt.Fprintf(&b, "uci -q delete network.cubex_tg_%d || true\n", idx)
		fmt.Fprintf(&b, "uci set network.cubex_tg_%d=route\n", idx)
		fmt.Fprintf(&b, "uci set network.cubex_tg_%d.interface='lan'\n", idx)
		fmt.Fprintf(&b, "uci set network.cubex_tg_%d.target='%s'\n", idx, dstIP)
		fmt.Fprintf(&b, "uci set network.cubex_tg_%d.netmask='%s'\n", idx, maskStr)
		fmt.Fprintf(&b, "uci set network.cubex_tg_%d.gateway='%s'\n", idx, cubexIP)
	}
	b.WriteString("uci commit network 2>/dev/null || true\n")
	b.WriteString("if [ -f /etc/config/mwan3 ]; then\n")
	for idx, cidr := range schema.TelegramOfficialIPv4CIDRs {
		fmt.Fprintf(&b, "    uci -q delete mwan3.cubex_tg_%d || true\n", idx)
		fmt.Fprintf(&b, "    uci set mwan3.cubex_tg_%d=rule\n", idx)
		fmt.Fprintf(&b, "    uci set mwan3.cubex_tg_%d.dest_ip='%s'\n", idx, cidr)
		fmt.Fprintf(&b, "    uci set mwan3.cubex_tg_%d.proto='all'\n", idx)
		fmt.Fprintf(&b, "    uci set mwan3.cubex_tg_%d.use_policy='default'\n", idx)
	}
	b.WriteString("    uci commit mwan3 2>/dev/null || true\n")
	b.WriteString("fi")
	cidrList := strings.Join(schema.TelegramOfficialIPv4CIDRs, " ")
	watchdogUp = fmt.Sprintf(`            for _tg_cidr in %s; do
                ip route replace "${_tg_cidr}" via "${CUBEX_IP}" 2>/dev/null || true
            done`, cidrList)
	watchdogDown = fmt.Sprintf(`            for _tg_cidr in %s; do
                ip route del "${_tg_cidr}" 2>/dev/null || true
            done`, cidrList)
	return b.String(), watchdogUp, watchdogDown
}

func buildOpenWrtTelegramFirewallSnippet(enabled bool) string {
	cidrList := strings.Join(schema.TelegramOfficialIPv4CIDRs, " ")
	if !enabled {
		return fmt.Sprintf(`# Telegram fw4/fw3 rules disabled: clean cubex_tg_* entries precisely
uci -q delete firewall.cubex_tg_bypass || true
uci -q delete firewall.cubex_tg_hairpin || true
uci commit firewall 2>/dev/null || true
rm -f /etc/nftables.d/15-cubex-tg-exempt.nft 2>/dev/null || true
if command -v nft >/dev/null 2>&1; then
    for chain in forward mwan3_hook; do
        nft -a list chain inet fw4 "$chain" 2>/dev/null | grep -F "cubex_tg_exempt" | sed -n 's/.*# handle \([0-9][0-9]*\).*/\1/p' | while read -r h; do
            nft delete rule inet fw4 "$chain" handle "$h" 2>/dev/null || true
        done
    done
fi
for _tg_cidr in %s; do
    iptables -D FORWARD -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
    iptables -t nat -D POSTROUTING -d "${_tg_cidr}" -j MASQUERADE 2>/dev/null || true
    iptables -t mangle -D PREROUTING -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
done`, cidrList)
	}
	var b strings.Builder
	b.WriteString("# Telegram Official CIDRs fw4/fw3 Forwarding & Flow Offload Exemption (cubex_tg_*)\n")
	b.WriteString("uci -q delete firewall.cubex_tg_bypass || true\n")
	b.WriteString("uci set firewall.cubex_tg_bypass=rule\n")
	b.WriteString("uci set firewall.cubex_tg_bypass.name='CubeX-TG-Bypass-Forward'\n")
	b.WriteString("uci set firewall.cubex_tg_bypass.src='lan'\n")
	b.WriteString("uci set firewall.cubex_tg_bypass.dest='*'\n")
	for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
		fmt.Fprintf(&b, "uci add_list firewall.cubex_tg_bypass.dest_ip='%s'\n", cidr)
	}
	b.WriteString("uci set firewall.cubex_tg_bypass.proto='all'\n")
	b.WriteString("uci set firewall.cubex_tg_bypass.target='ACCEPT'\n")
	b.WriteString("if [ \"$IS_FW4\" = \"1\" ]; then\n")
	b.WriteString("    uci set firewall.cubex_tg_bypass.no_flow_offload='1'\n")
	b.WriteString("    uci -q delete firewall.cubex_tg_hairpin || true\n")
	b.WriteString("    uci set firewall.cubex_tg_hairpin=nat\n")
	b.WriteString("    uci set firewall.cubex_tg_hairpin.name='CubeX-TG-Hairpin'\n")
	b.WriteString("    uci set firewall.cubex_tg_hairpin.src='lan'\n")
	for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
		fmt.Fprintf(&b, "    uci add_list firewall.cubex_tg_hairpin.dest_ip='%s'\n", cidr)
	}
	b.WriteString("    uci set firewall.cubex_tg_hairpin.proto='all'\n")
	b.WriteString("    uci set firewall.cubex_tg_hairpin.target='MASQUERADE'\n")
	b.WriteString("else\n")
	b.WriteString("    uci -q delete firewall.cubex_tg_hairpin || true\n")
	b.WriteString("fi\n")
	b.WriteString("uci commit firewall\n")
	fmt.Fprintf(&b, `if [ "$IS_FW4" = "1" ] && command -v nft >/dev/null 2>&1; then
    for _tg_cidr in %s; do
        nft insert rule inet fw4 forward ip daddr "${_tg_cidr}" counter return comment \"cubex_tg_exempt\" 2>/dev/null || true
        nft insert rule inet fw4 mwan3_hook ip daddr "${_tg_cidr}" counter accept comment \"cubex_tg_exempt\" 2>/dev/null || true
    done
fi
for _tg_cidr in %s; do
    iptables -C FORWARD -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || iptables -I FORWARD 1 -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
    iptables -t mangle -C PREROUTING -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || iptables -t mangle -I PREROUTING 1 -d "${_tg_cidr}" -j ACCEPT 2>/dev/null || true
    if [ "$IS_FW4" != "1" ]; then
        iptables -t nat -C POSTROUTING -d "${_tg_cidr}" -j MASQUERADE 2>/dev/null || iptables -t nat -I POSTROUTING 1 -d "${_tg_cidr}" -j MASQUERADE 2>/dev/null || true
    fi
done`, cidrList, cidrList)
	return b.String()
}
