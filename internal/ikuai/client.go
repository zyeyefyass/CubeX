package ikuai

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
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
)

// Config represents connection parameters for iKuai router Web-RPC.
type Config struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	User               string `json:"user"`
	Password           string `json:"password"`
	PreserveHostDHCP   bool   `json:"preserve_host_dhcp,omitempty"`
	RouteTelegramCIDRs *bool  `json:"route_telegram_cidrs,omitempty"`
}

// ShouldRouteTelegramCIDRs reports whether iKuai sync should inject static return routes
// for Telegram official direct-IP CIDRs (default true).
func (c Config) ShouldRouteTelegramCIDRs() bool {
	return c.RouteTelegramCIDRs == nil || *c.RouteTelegramCIDRs
}

// LANClient represents a discovered LAN/VLAN client from iKuai DHCP leases or ARP tables.
type LANClient struct {
	IP        string
	MAC       string
	HostName  string
	Interface string
	Online    bool
}

// Client interacts with iKuai's HTTP JSON-RPC API (/Action/call and /Action/login).
type Client struct {
	cfg        Config
	mu         sync.Mutex
	authMu     sync.Mutex
	httpClient *http.Client
	sessKey    string
	lastLogin  time.Time
	isV4       bool
	useHTTPS   bool

	// 🛡️ 师父防雷补丁 4: 熔断器与失败计数 (防止高并发雪崩与挂起)
	failCount        int
	circuitOpenUntil time.Time
}

// RPCRequest matches iKuai's JSON-RPC standard request body.
type RPCRequest struct {
	FuncName string `json:"func_name"`
	Action   string `json:"action"`
	Param    any    `json:"param,omitempty"`
}

// RPCResponse matches iKuai's response envelope (supporting both 3.x and 4.0+).
type RPCResponse struct {
	// 3.x envelope fields
	Result int             `json:"Result"`
	ErrMsg string          `json:"ErrMsg"`
	Data   json.RawMessage `json:"Data,omitempty"`

	// 4.0+ envelope fields
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Results json.RawMessage `json:"results,omitempty"`
	RowID   any             `json:"rowid,omitempty"`
}

// IsSuccess checks if the response indicates success across 3.x and 4.0+.
func (r *RPCResponse) IsSuccess() bool {
	return r.Result == 10000 || r.Result == 30000 || r.Code == 0 || r.Code == 20000
}

// ErrorMessage returns the error description from 3.x or 4.0+.
func (r *RPCResponse) ErrorMessage() string {
	if r.ErrMsg != "" {
		return r.ErrMsg
	}
	if r.Message != "" {
		return r.Message
	}
	if r.Code != 0 {
		return fmt.Sprintf("错误码 %d", r.Code)
	}
	return fmt.Sprintf("错误码 %d", r.Result)
}

// Payload returns the data payload (4.0+ results or 3.x Data).
func (r *RPCResponse) Payload() json.RawMessage {
	if len(r.Results) > 0 && string(r.Results) != "null" {
		return r.Results
	}
	return r.Data
}

// NewClient initializes a new iKuai API client.
func NewClient(cfg Config) *Client {
	if cfg.Port <= 0 {
		cfg.Port = 80
	}
	if cfg.User == "" {
		cfg.User = "admin"
	}
	return &Client{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				// Don't auto follow redirect across methods/protocols to prevent POST->GET stripping
				return http.ErrUseLastResponse
			},
		},
	}
}

func md5Str(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func base64Str(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

func isASCIIIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

// sanitizeIKuaiJSONNil 在引号状态机保护下，将爱快 4.0 部分接口吐出的裸 nil token 安全清洗为合法 JSON null，绝不误伤字符串内容。
func sanitizeIKuaiJSONNil(body []byte) []byte {
	n := len(body)
	if n < 3 {
		return body
	}
	out := make([]byte, 0, n+8)
	inString := false
	changed := false
	for i := 0; i < n; i++ {
		c := body[i]
		if c == '\\' && inString && i+1 < n {
			out = append(out, c, body[i+1])
			i++
			continue
		}
		if c == '"' {
			inString = !inString
			out = append(out, c)
			continue
		}
		if inString {
			out = append(out, c)
			continue
		}
		if c == 'n' && i+2 < n && body[i+1] == 'i' && body[i+2] == 'l' {
			prevOK := i == 0 || !isASCIIIdentByte(body[i-1])
			nextOK := i+3 >= n || !isASCIIIdentByte(body[i+3])
			if prevOK && nextOK {
				out = append(out, 'n', 'u', 'l', 'l')
				i += 2
				changed = true
				continue
			}
		}
		out = append(out, c)
	}
	if !changed {
		return body
	}
	return out
}

// sanitizeIKuaiEditPayload 在 edit 回写前剥离爱快 4.0 只读 *_int 派生字段，防止严格校验固件报参数不合法。
func sanitizeIKuaiEditPayload(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		if strings.HasSuffix(k, "_int") {
			continue
		}
		out[k] = v
	}
	return out
}

func (c *Client) getBaseURLLocked() string {
	scheme := "http"
	if c.useHTTPS || c.cfg.Port == 443 || c.cfg.Port == 8443 {
		scheme = "https"
	}
	port := c.cfg.Port
	if port <= 0 {
		port = 80
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(c.cfg.Host, strconv.Itoa(port)))
}

func (c *Client) getBaseURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getBaseURLLocked()
}

// executeLoginAttempt posts a login payload, correctly following 301/302 redirects with POST.
func (c *Client) executeLoginAttempt(targetURL string, payload any) (*RPCResponse, string, string, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, "", "", err
	}

	currentURL := targetURL
	for redirectCount := 0; redirectCount < 3; redirectCount++ {
		req, err := http.NewRequest(http.MethodPost, currentURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, "", "", err
		}
		req.Header.Set("Content-Type", "application/json;charset=utf-8")
		req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
		req.Header.Set("User-Agent", "CubeX-Host-Symbiosis/1.0")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, "", "", err
		}

		if resp.StatusCode == http.StatusMovedPermanently || resp.StatusCode == http.StatusFound ||
			resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusPermanentRedirect {
			loc := resp.Header.Get("Location")
			resp.Body.Close()
			if loc != "" {
				if !strings.Contains(loc, "/Action/login") {
					if strings.HasSuffix(loc, "/") {
						loc = loc + "Action/login"
					} else {
						loc = loc + "/Action/login"
					}
				}
				currentURL = loc
				continue
			}
		}

		respBytes, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, "", "", err
		}

		var rpcResp RPCResponse
		if err := json.Unmarshal(sanitizeIKuaiJSONNil(respBytes), &rpcResp); err != nil {
			return nil, "", "", fmt.Errorf("解析爱快响应异常: %w (响应内容: %s)", err, string(respBytes))
		}

		sessKey := ""
		for _, cookie := range resp.Cookies() {
			if cookie.Name == "sess_key" && cookie.Value != "" {
				sessKey = cookie.Value
				break
			}
		}
		if sessKey == "" && len(rpcResp.Payload()) > 0 {
			var dataMap map[string]any
			if err := json.Unmarshal(rpcResp.Payload(), &dataMap); err == nil {
				if sk, ok := dataMap["sess_key"].(string); ok && sk != "" {
					sessKey = sk
				}
			}
		}

		return &rpcResp, sessKey, currentURL, nil
	}

	return nil, "", "", fmt.Errorf("爱快鉴权重定向过多")
}

func (c *Client) recordSuccess() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failCount = 0
}

func (c *Client) recordFailure() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failCount++
	if c.failCount >= 3 {
		c.circuitOpenUntil = time.Now().Add(30 * time.Second)
	}
}

// Login authenticates with iKuai Web interface and obtains sess_key.
// Seamlessly adapts to iKuai 4.0+ (flat JSON with salt_11), 3.x (RPC envelope), and HTTP->HTTPS redirects.
func (c *Client) Login() error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	return c.loginLocked()
}

func (c *Client) loginLocked() error {
	c.mu.Lock()
	cfg := c.cfg
	baseURL := c.getBaseURLLocked()
	c.mu.Unlock()

	// Candidate URLs (auto-resolving port 80 HTTP to 443 HTTPS redirect, plus custom HTTPS port fallback on 4.0.310+)
	candidateURLs := []string{baseURL + "/Action/login"}
	if cfg.Port == 80 {
		candidateURLs = append(candidateURLs, fmt.Sprintf("https://%s/Action/login", net.JoinHostPort(cfg.Host, "443")))
	} else if cfg.Port == 443 {
		candidateURLs = append(candidateURLs, fmt.Sprintf("http://%s/Action/login", net.JoinHostPort(cfg.Host, "80")))
	} else {
		altScheme := "https"
		if strings.HasPrefix(baseURL, "https://") {
			altScheme = "http"
		}
		candidateURLs = append(candidateURLs, fmt.Sprintf("%s://%s/Action/login", altScheme, net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))))
	}

	login4 := map[string]string{
		"username": cfg.User,
		"passwd":   md5Str(cfg.Password),
		"pass":     base64Str("salt_11" + cfg.Password),
	}

	login3 := RPCRequest{
		FuncName: "login",
		Action:   "show",
		Param: map[string]string{
			"username":          cfg.User,
			"passwd":            md5Str(cfg.Password),
			"pass":              base64Str(cfg.Password),
			"remember_password": "",
		},
	}

	var lastErr error
	for _, candURL := range candidateURLs {
		// 1. Try iKuai 4.0+ modern flat login with salt_11
		rpcResp4, sessKey4, finalURL4, err4 := c.executeLoginAttempt(candURL, login4)
		if err4 == nil && rpcResp4.IsSuccess() && sessKey4 != "" {
			c.mu.Lock()
			c.sessKey = sessKey4
			c.isV4 = true
			c.useHTTPS = strings.HasPrefix(finalURL4, "https://")
			c.lastLogin = time.Now()
			c.failCount = 0
			if strings.HasPrefix(finalURL4, "https://") && cfg.Port == 80 {
				c.cfg.Port = 443
			}
			c.mu.Unlock()
			return nil
		}
		if err4 != nil {
			lastErr = err4
		} else if !rpcResp4.IsSuccess() {
			lastErr = fmt.Errorf("%s", rpcResp4.ErrorMessage())
		}

		// 2. Try iKuai 3.x standard RPC login
		rpcResp3, sessKey3, finalURL3, err3 := c.executeLoginAttempt(candURL, login3)
		if err3 == nil && rpcResp3.IsSuccess() && sessKey3 != "" {
			c.mu.Lock()
			c.sessKey = sessKey3
			c.isV4 = false
			c.useHTTPS = strings.HasPrefix(finalURL3, "https://")
			c.lastLogin = time.Now()
			c.failCount = 0
			if strings.HasPrefix(finalURL3, "https://") && cfg.Port == 80 {
				c.cfg.Port = 443
			}
			c.mu.Unlock()
			return nil
		}
		if err3 != nil {
			lastErr = err3
		} else if !rpcResp3.IsSuccess() {
			lastErr = fmt.Errorf("%s", rpcResp3.ErrorMessage())
		}
	}

	return fmt.Errorf("爱快鉴权失败: %v (请检查管理员账号与密码)", lastErr)
}

// 🛡️ 师父防雷补丁 4: 双检锁 (Double-Checked Locking) 保证并发下只有 1 个协程刷新 Token，杜绝并发重登雪崩
func (c *Client) ensureValidSession() (string, error) {
	c.mu.Lock()
	if c.sessKey != "" && time.Since(c.lastLogin) < 15*time.Minute {
		sess := c.sessKey
		c.mu.Unlock()
		return sess, nil
	}
	c.mu.Unlock()

	c.authMu.Lock()
	defer c.authMu.Unlock()

	c.mu.Lock()
	if c.sessKey != "" && time.Since(c.lastLogin) < 15*time.Minute {
		sess := c.sessKey
		c.mu.Unlock()
		return sess, nil
	}
	c.mu.Unlock()

	if err := c.loginLocked(); err != nil {
		return "", err
	}

	c.mu.Lock()
	sess := c.sessKey
	c.mu.Unlock()
	return sess, nil
}

// 🛡️ 师父防雷补丁 4: 会话失效时的重登双检，如果已被同行协程刷新则复用新 Session
func (c *Client) forceRelogin(failedSess string) (string, error) {
	c.mu.Lock()
	if c.sessKey != "" && c.sessKey != failedSess && time.Since(c.lastLogin) < 15*time.Minute {
		sess := c.sessKey
		c.mu.Unlock()
		return sess, nil
	}
	c.mu.Unlock()

	c.authMu.Lock()
	defer c.authMu.Unlock()

	c.mu.Lock()
	if c.sessKey != "" && c.sessKey != failedSess && time.Since(c.lastLogin) < 15*time.Minute {
		sess := c.sessKey
		c.mu.Unlock()
		return sess, nil
	}
	c.mu.Unlock()

	if err := c.loginLocked(); err != nil {
		return "", err
	}

	c.mu.Lock()
	sess := c.sessKey
	c.mu.Unlock()
	return sess, nil
}

// Call sends a JSON-RPC request to iKuai with session cookie.
func (c *Client) Call(funcName, action string, param any) (*RPCResponse, error) {
	return c.callWithTimeout(funcName, action, param, 3*time.Second)
}

func (c *Client) callWithTimeout(funcName, action string, param any, timeout time.Duration) (*RPCResponse, error) {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	// 1. 熔断保护检查 (Circuit Breaker)
	c.mu.Lock()
	if time.Now().Before(c.circuitOpenUntil) {
		rem := time.Until(c.circuitOpenUntil).Round(time.Second)
		c.mu.Unlock()
		return nil, fmt.Errorf("爱快管理中枢服务熔断保护中 (将在 %v 后重试)", rem)
	}
	c.mu.Unlock()

	// 2. 双检锁获取有效 Session
	sess, err := c.ensureValidSession()
	if err != nil {
		c.recordFailure()
		return nil, err
	}

	reqBody := RPCRequest{
		FuncName: funcName,
		Action:   action,
		Param:    param,
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	url := c.getBaseURL() + "/Action/call"
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json;charset=utf-8")
	req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
	req.Header.Set("User-Agent", "CubeX-Host-Symbiosis/1.0")
	if sess != "" {
		req.AddCookie(&http.Cookie{Name: "sess_key", Value: sess})
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.recordFailure()
		return nil, fmt.Errorf("爱快接口请求失败: %w", err)
	}
	respBytes, readErr := io.ReadAll(resp.Body)
	statusCode := resp.StatusCode
	resp.Body.Close()
	if readErr != nil {
		c.recordFailure()
		return nil, readErr
	}

	var rpcResp RPCResponse
	unmarshalErr := json.Unmarshal(sanitizeIKuaiJSONNil(respBytes), &rpcResp)

	// 3. 🛡️ 师父防雷补丁 4: 会话失效自动单飞重登重试 (HTTP 401/403、非 JSON 登录跳转或 10001/10003)
	needRelogin := statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || unmarshalErr != nil ||
		rpcResp.Result == 10001 || rpcResp.Result == 10003 || rpcResp.Code == 10001 || rpcResp.Code == 10003 ||
		strings.Contains(rpcResp.ErrorMessage(), "登录") || strings.Contains(rpcResp.ErrorMessage(), "authentication")
	if needRelogin {
		newSess, errRelogin := c.forceRelogin(sess)
		if errRelogin == nil && newSess != "" {
			ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel2()
			req2, req2Err := http.NewRequestWithContext(ctx2, http.MethodPost, url, bytes.NewReader(bodyBytes))
			if req2Err == nil {
				req2.Header.Set("Content-Type", "application/json;charset=utf-8")
				req2.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
				req2.Header.Set("User-Agent", "CubeX-Host-Symbiosis/1.0")
				req2.AddCookie(&http.Cookie{Name: "sess_key", Value: newSess})
				resp2, err2 := c.httpClient.Do(req2)
				if err2 == nil {
					resp2Bytes, readErr2 := io.ReadAll(resp2.Body)
					resp2.Body.Close()
					if readErr2 == nil {
						var rpcResp2 RPCResponse
						if errDecode := json.Unmarshal(sanitizeIKuaiJSONNil(resp2Bytes), &rpcResp2); errDecode == nil {
							if rpcResp2.IsSuccess() {
								c.recordSuccess()
							}
							return &rpcResp2, nil
						}
					}
				}
			}
		}
	}

	if unmarshalErr != nil {
		c.recordFailure()
		return nil, fmt.Errorf("解析响应失败 (HTTP %d): %w", statusCode, unmarshalErr)
	}

	if rpcResp.IsSuccess() {
		c.recordSuccess()
	}
	return &rpcResp, nil
}

// SysStatInfo holds system telemetry from iKuai.
type SysStatInfo struct {
	SysName    string `json:"sysname"`
	Version    string `json:"version"`
	Arch       string `json:"arch"`
	CPULoad    string `json:"cpu_load"`
	MemoryUsed string `json:"memory_used"`
	MemoryTot  string `json:"memory_total"`
	Uptime     string `json:"uptime"`
}

// GetSysStat queries iKuai sysstat (supports both 3.x and 4.0+ formats).
func (c *Client) GetSysStat() (*SysStatInfo, error) {
	resp, err := c.Call("sysstat", "show", map[string]string{
		"TYPE": "verinfo,cpu,memory,uptime",
	})
	if err != nil {
		return nil, err
	}
	if !resp.IsSuccess() {
		return nil, fmt.Errorf("查询系统状态失败: %s", resp.ErrorMessage())
	}

	info := &SysStatInfo{
		SysName: "爱快 iKuai 路由系统",
		Version: "4.x",
		Arch:    "x86_64",
	}

	payload := resp.Payload()
	if len(payload) == 0 {
		return info, nil
	}

	var dataMap map[string]any
	if err := json.Unmarshal(payload, &dataMap); err == nil {
		if ver, ok := dataMap["verinfo"].(map[string]any); ok {
			if vs, ok := ver["verstring"].(string); ok && vs != "" {
				info.Version = vs
			} else if v, ok := ver["version"].(string); ok && v != "" {
				info.Version = v
			}
			if s, ok := ver["sysname"].(string); ok && s != "" {
				info.SysName = s
			} else if m, ok := ver["modelname"].(string); ok && m != "" {
				info.SysName = m
			}
			if b, ok := ver["sysbit"].(string); ok && b != "" {
				info.Arch = b
			} else if a, ok := ver["arch"].(string); ok && a != "" {
				info.Arch = a
			}
		}

		// CPU load handling: 3.x object {"load": "2%"} or 4.0 array ["0.50%", "1.98%"]
		if cpuObj, ok := dataMap["cpu"].(map[string]any); ok {
			if load, ok := cpuObj["load"].(string); ok {
				info.CPULoad = load
			}
		} else if cpuList, ok := dataMap["cpu"].([]any); ok && len(cpuList) > 0 {
			if firstStr, ok := cpuList[0].(string); ok {
				info.CPULoad = firstStr
			} else if firstMap, ok := cpuList[0].(map[string]any); ok {
				if load, ok := firstMap["load"].(string); ok {
					info.CPULoad = load
				}
			}
		}

		// Memory: {"used": "512MB", "total": "4096MB"} or {"used": "22%", "total": 1902852 (kB)}
		if mem, ok := dataMap["memory"].(map[string]any); ok {
			if used, ok := mem["used"].(string); ok {
				info.MemoryUsed = used
			}
			if total, ok := mem["total"].(string); ok {
				info.MemoryTot = total
			} else if totalNum, ok := mem["total"].(float64); ok {
				if totalNum > 1024*1024*10 { // bytes
					info.MemoryTot = fmt.Sprintf("%.0fMB", totalNum/(1024*1024))
				} else { // kB
					info.MemoryTot = fmt.Sprintf("%.0fMB", totalNum/1024)
				}
			}
		}

		// Uptime: "120h" or seconds integer (e.g. 3309)
		if up, ok := dataMap["uptime"].(string); ok {
			info.Uptime = up
		} else if upSec, ok := dataMap["uptime"].(float64); ok {
			s := int(upSec)
			if s < 60 {
				info.Uptime = fmt.Sprintf("%ds", s)
			} else if s < 3600 {
				info.Uptime = fmt.Sprintf("%dm", s/60)
			} else {
				info.Uptime = fmt.Sprintf("%dh%dm", s/3600, (s%3600)/60)
			}
		}
	}

	return info, nil
}

// getDHCPConfig queries DHCP settings, dynamically supporting modern iKuai 3.7+/4.0 (dhcp_server) and legacy (dhcp).
func (c *Client) getDHCPConfig() (string, []map[string]any, error) {
	// 1. Try modern iKuai 3.7+ / 4.0 func_name: dhcp_server
	resp, err := c.Call("dhcp_server", "show", map[string]string{
		"TYPE":  "data,total",
		"limit": "0,50",
	})
	if err == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
		var dData struct {
			Data []map[string]any `json:"data"`
		}
		if jsonErr := json.Unmarshal(resp.Payload(), &dData); jsonErr == nil && len(dData.Data) > 0 {
			return "dhcp_server", dData.Data, nil
		}
	}

	// 2. Fallback to legacy func_name: dhcp
	resp, err = c.Call("dhcp", "show", map[string]string{
		"TYPE":  "data,total",
		"limit": "0,50",
	})
	if err == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
		var dData struct {
			Data []map[string]any `json:"data"`
		}
		_ = json.Unmarshal(resp.Payload(), &dData)
		return "dhcp", dData.Data, nil
	}

	return "", nil, fmt.Errorf("无法查询爱快 DHCP 服务配置")
}

// InspectDHCPOption6 queries custom DHCP options to check if Option 6 (Domain Name Server) is configured.
func (c *Client) InspectDHCPOption6(cubexIP string) (hasOpt6 bool, opt6Val string, err error) {
	funcs := []string{"dhcp_option", "dhcp_opts"}
	for _, fn := range funcs {
		resp, callErr := c.Call(fn, "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,50",
		})
		if callErr == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
			var optData struct {
				Data []map[string]any `json:"data"`
			}
			if jsonErr := json.Unmarshal(resp.Payload(), &optData); jsonErr == nil && len(optData.Data) > 0 {
				for _, item := range optData.Data {
					optCode := fmt.Sprintf("%v", item["opt"])
					if optCode == "<nil>" || optCode == "" {
						optCode = fmt.Sprintf("%v", item["code"])
					}
					if optCode == "6" {
						val := fmt.Sprintf("%v", item["ip"])
						if val == "" || val == "<nil>" {
							val = fmt.Sprintf("%v", item["content"])
						}
						if val == "" || val == "<nil>" {
							val = fmt.Sprintf("%v", item["val"])
						}
						if cubexIP == "" || val == cubexIP {
							return true, val, nil
						}
						return false, val, nil
					}
				}
			}
		}
	}
	return false, "", nil
}

// ApplyDHCPOption6 ensures custom DHCP Option 6 is configured to point to cubexIP.
func (c *Client) ApplyDHCPOption6(cubexIP, lanIf string) ([]string, error) {
	logs := []string{}
	funcs := []string{"dhcp_option", "dhcp_opts", "dhcp_custom"}
	for _, fn := range funcs {
		resp, err := c.Call(fn, "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,50",
		})
		if err == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
			var optData struct {
				Data []map[string]any `json:"data"`
			}
			if uErr := json.Unmarshal(resp.Payload(), &optData); uErr != nil {
				return logs, fmt.Errorf("解析爱快 %s 响应失败: %w", fn, uErr)
			}
			found := false
			for _, item := range optData.Data {
				optCode := fmt.Sprintf("%v", item["opt"])
				if optCode == "<nil>" || optCode == "" {
					optCode = fmt.Sprintf("%v", item["code"])
				}
				if optCode == "6" {
					found = true
					var val string
					for _, k := range []string{"ip", "content", "val"} {
						if s, ok := item[k].(string); ok && strings.TrimSpace(s) != "" {
							val = strings.TrimSpace(s)
							break
						}
					}
					if val == cubexIP {
						logs = append(logs, fmt.Sprintf("爱快自定义 DHCP Option 6 已正确指向 CubeX (%s)", cubexIP))
					} else {
						editPayload := sanitizeIKuaiEditPayload(item)
						editPayload["ip"] = cubexIP
						editPayload["content"] = cubexIP
						editPayload["val"] = cubexIP
						editResp, editErr := c.Call(fn, "edit", editPayload)
						if editErr == nil && editResp.IsSuccess() {
							logs = append(logs, fmt.Sprintf("成功修正爱快 DHCP Option 6 指向: %s (原值: %s)", cubexIP, val))
						} else {
							return logs, fmt.Errorf("修正爱快 DHCP Option 6 (%s) 失败: err=%v resp=%v", fn, editErr, editResp)
						}
					}
					break
				}
			}
			if !found {
				addPayload := map[string]any{
					"enabled":   "yes",
					"opt":       "6",
					"code":      6,
					"ip":        cubexIP,
					"content":   cubexIP,
					"val":       cubexIP,
					"interface": lanIf,
					"comment":   "CubeX-DNS-Option6",
				}
				addResp, addErr := c.Call(fn, "add", addPayload)
				if addErr == nil && addResp.IsSuccess() {
					logs = append(logs, fmt.Sprintf("成功下发爱快自定义 DHCP Option 6 -> %s (接口: %s)", cubexIP, lanIf))
				} else {
					return logs, fmt.Errorf("下发爱快 DHCP Option 6 (%s) 失败: err=%v resp=%v", fn, addErr, addResp)
				}
			}
			return logs, nil
		}
	}
	return logs, nil
}

// InspectRouting checks if 198.18.0.0/15 static route and DHCP DNS are configured.
// Automatically adapts to iKuai 4.0+ (static_rt) and 3.x (route_static).
func (c *Client) InspectRouting(cubexIP string) (hasRoute bool, hasDNS bool, details string, err error) {
	// 1. Check static route based on detected firmware version
	checkV4 := func() bool {
		routeResp, err := c.Call("static_rt", "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,100",
		})
		if err == nil && routeResp.IsSuccess() {
			var rData struct {
				Data []struct {
					RowID     any    `json:"rowid"`
					DstAddr   string `json:"dst_addr"`
					Netmask   string `json:"netmask"`
					Gateway   string `json:"gateway"`
					Interface string `json:"interface"`
					IPType    string `json:"ip_type"`
					TagName   string `json:"tagname"`
				} `json:"data"`
			}
			if json.Unmarshal(routeResp.Payload(), &rData) == nil && len(rData.Data) > 0 {
				has15 := false
				has18 := false
				has19 := false
				for _, r := range rData.Data {
					if cubexIP != "" && r.Gateway != cubexIP {
						continue
					}
					if r.DstAddr == "198.18.0.0/15" || (r.DstAddr == "198.18.0.0" && (r.Netmask == "255.254.0.0" || r.Netmask == "15")) {
						has15 = true
					}
					if r.DstAddr == "198.18.0.0/16" || (r.DstAddr == "198.18.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16" || r.Netmask == "")) {
						has18 = true
					}
					if r.DstAddr == "198.19.0.0/16" || (r.DstAddr == "198.19.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16" || r.Netmask == "")) {
						has19 = true
					}
				}
				if has15 || (has18 && has19) {
					return true
				}
			}
		}
		return false
	}

	checkV3 := func() bool {
		routeResp3, err3 := c.Call("route_static", "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,100",
		})
		if err3 == nil && routeResp3.IsSuccess() {
			var rData struct {
				Data []struct {
					ID        any    `json:"id"`
					IP        string `json:"ip"`
					Netmask   string `json:"netmask"`
					Gateway   string `json:"gateway"`
					Interface string `json:"interface"`
				} `json:"data"`
			}
			if json.Unmarshal(routeResp3.Payload(), &rData) == nil && len(rData.Data) > 0 {
				has15 := false
				has18 := false
				has19 := false
				for _, r := range rData.Data {
					if cubexIP != "" && r.Gateway != cubexIP {
						continue
					}
					if r.IP == "198.18.0.0" && (r.Netmask == "255.254.0.0" || r.Netmask == "15") {
						has15 = true
					}
					if r.IP == "198.18.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16") {
						has18 = true
					}
					if r.IP == "198.19.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16") {
						has19 = true
					}
				}
				if has15 || (has18 && has19) {
					return true
				}
			}
		}
		return false
	}

	c.mu.Lock()
	isV4 := c.isV4
	c.mu.Unlock()

	if isV4 {
		hasRoute = checkV4()
		if !hasRoute {
			hasRoute = checkV3()
		}
	} else {
		hasRoute = checkV3()
		if !hasRoute {
			hasRoute = checkV4()
		}
	}

	// 2. Check DHCP server DNS
	_, dhcpList, errDHCP := c.getDHCPConfig()
	if errDHCP == nil {
		for _, d := range dhcpList {
			currDNS1, _ := d["dns1"].(string)
			if currDNS1 == cubexIP && cubexIP != "" {
				hasDNS = true
				break
			}
		}
	}

	msgParts := []string{}
	if hasRoute {
		msgParts = append(msgParts, "静态路由 198.18.0.0/15 就绪")
	} else {
		msgParts = append(msgParts, "未发现 198.18.0.0/15 回指路由")
	}
	if hasDNS {
		msgParts = append(msgParts, fmt.Sprintf("DHCP DNS1 已指向 CubeX (%s)", cubexIP))
	} else {
		msgParts = append(msgParts, "DHCP 首选 DNS 尚未指向 CubeX")
	}
	if hasOpt6, opt6Val, _ := c.InspectDHCPOption6(cubexIP); hasOpt6 {
		msgParts = append(msgParts, fmt.Sprintf("DHCP Option 6 联动就绪 (%s)", opt6Val))
	}
	if mwInfo, errMW := c.InspectMultiWANPolicy(cubexIP); errMW == nil && mwInfo.HasMultiWAN {
		msgParts = append(msgParts, mwInfo.Details)
	}
	details = strings.Join(msgParts, " · ")

	return hasRoute, hasDNS, details, nil
}

// parseIPv4Mask parses a dotted-decimal mask ("255.255.255.0") or CIDR length ("24").
func parseIPv4Mask(maskStr string) net.IPMask {
	maskIP := net.ParseIP(maskStr)
	if maskIP != nil {
		if ip4 := maskIP.To4(); ip4 != nil {
			return net.IPv4Mask(ip4[0], ip4[1], ip4[2], ip4[3])
		}
	}
	var bits int
	if _, err := fmt.Sscanf(maskStr, "%d", &bits); err == nil && bits >= 0 && bits <= 32 {
		return net.CIDRMask(bits, 32)
	}
	return net.CIDRMask(24, 32)
}

// DetectLANInterface dynamically finds which iKuai LAN interface contains targetIP.
// If multiple LANs exist (e.g., lan1, lan2, vlan1), it performs CIDR subnet containment check.
// Falls back to "lan1" if dynamic detection cannot find a matching subnet.
func (c *Client) DetectLANInterface(targetIP string) string {
	if targetIP == "" {
		return "lan1"
	}
	parsedTarget := net.ParseIP(targetIP)
	if parsedTarget == nil {
		return "lan1"
	}

	// 1. Try querying "lan" show (standard iKuai 3.x/4.x LAN interface list)
	resp, err := c.Call("lan", "show", map[string]string{
		"TYPE":  "data,total",
		"limit": "0,50",
	})
	if err == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
		var lanData struct {
			Data []map[string]any `json:"data"`
		}
		if jsonErr := json.Unmarshal(resp.Payload(), &lanData); jsonErr == nil && len(lanData.Data) > 0 {
			for _, item := range lanData.Data {
				iface := fmt.Sprintf("%v", item["interface"])
				if iface == "" || iface == "<nil>" {
					iface = fmt.Sprintf("%v", item["name"])
				}
				ipStr := fmt.Sprintf("%v", item["ip_addr"])
				maskStr := fmt.Sprintf("%v", item["netmask"])
				if (ipStr == "" || ipStr == "<nil>") && item["ip_mask"] != nil {
					if parts := strings.Split(fmt.Sprintf("%v", item["ip_mask"]), "/"); len(parts) == 2 {
						ipStr = parts[0]
						maskStr = parts[1]
					}
				}
				if iface != "" && iface != "<nil>" && ipStr != "" && ipStr != "<nil>" && maskStr != "" && maskStr != "<nil>" {
					ip := net.ParseIP(ipStr)
					mask := parseIPv4Mask(maskStr)
					if ip != nil && mask != nil {
						ipNet := &net.IPNet{IP: ip.Mask(mask), Mask: mask}
						if ipNet.Contains(parsedTarget) {
							return iface
						}
					}
				}
			}
		}
	}

	// 2. Fallback to DHCP server configs
	_, dhcpList, errDHCP := c.getDHCPConfig()
	if errDHCP == nil && len(dhcpList) > 0 {
		for _, d := range dhcpList {
			iface, _ := d["interface"].(string)
			gw, _ := d["gateway"].(string)
			maskStr, _ := d["netmask"].(string)
			if maskStr == "" {
				maskStr = "255.255.255.0"
			}
			if iface != "" && gw != "" {
				gwIP := net.ParseIP(gw)
				mask := parseIPv4Mask(maskStr)
				if gwIP != nil && mask != nil {
					ipNet := &net.IPNet{IP: gwIP.Mask(mask), Mask: mask}
					if ipNet.Contains(parsedTarget) {
						return iface
					}
				}
			}
		}
	}

	// 3. Fallback to VLAN interface configs (vlan show)
	respVlan, errVlan := c.Call("vlan", "show", map[string]string{
		"TYPE":  "data,total",
		"limit": "0,50",
	})
	if errVlan == nil && respVlan.IsSuccess() && len(respVlan.Payload()) > 0 {
		var vlanData struct {
			Data []map[string]any `json:"data"`
		}
		if jsonErr := json.Unmarshal(respVlan.Payload(), &vlanData); jsonErr == nil && len(vlanData.Data) > 0 {
			for _, item := range vlanData.Data {
				iface := fmt.Sprintf("%v", item["interface"])
				if iface == "" || iface == "<nil>" {
					iface = fmt.Sprintf("%v", item["vlan_name"])
				}
				ipStr := fmt.Sprintf("%v", item["ip_addr"])
				maskStr := fmt.Sprintf("%v", item["netmask"])
				if iface != "" && iface != "<nil>" && ipStr != "" && maskStr != "" {
					ip := net.ParseIP(ipStr)
					mask := parseIPv4Mask(maskStr)
					if ip != nil && mask != nil {
						ipNet := &net.IPNet{IP: ip.Mask(mask), Mask: mask}
						if ipNet.Contains(parsedTarget) {
							return iface
						}
					}
				}
			}
		}
	}

	return "lan1"
}

// ApplyBypass automatically injects 198.18.0.0/15 static route and updates DHCP DNS in iKuai.
// Fully compatible with both iKuai 4.0+ (static_rt) and 3.x (route_static).
func (c *Client) ApplyBypass(cubexIP string) ([]string, error) {
	cubexIP = strings.TrimSpace(cubexIP)
	parsedIP := net.ParseIP(cubexIP)
	hostIsLoopback := net.ParseIP(strings.TrimSpace(c.cfg.Host)) != nil && net.ParseIP(strings.TrimSpace(c.cfg.Host)).IsLoopback()
	if cubexIP == "" || parsedIP == nil || parsedIP.To4() == nil || (parsedIP.IsLoopback() && !hostIsLoopback) {
		return nil, fmt.Errorf("CubeX IP 无效 (%q)，无法配置爱快静态路由下一跳", cubexIP)
	}

	logs := []string{}
	// Dynamically discover which LAN interface contains CubeX IP (prevents multi-LAN / VLAN packet loss)
	routeLanIf := c.DetectLANInterface(cubexIP)
	logs = append(logs, fmt.Sprintf("动态匹配 CubeX (%s) 所属爱快 LAN 接口: %s", cubexIP, routeLanIf))

	// 1. Inspect DHCP server & Option 6 (unless PreserveHostDHCP is enabled)
	optLanIf := routeLanIf
	if c.cfg.PreserveHostDHCP {
		logs = append(logs, "✓ [爱快] 已开启「跳过主路由 DHCP 修改」：保留主路由原生 DHCP 首选/备选 DNS 与 Option 6，仅注入 198.18.0.0/15 静态回指路由")
	} else {
		fnDHCP, dhcpList, errDHCP := c.getDHCPConfig()
		if errDHCP == nil && len(dhcpList) > 0 {
			for _, d := range dhcpList {
				entryLanIf := routeLanIf
				if iface, ok := d["interface"].(string); ok && iface != "" {
					entryLanIf = iface
					if len(dhcpList) == 1 {
						optLanIf = iface
					}
				}
				idVal := d["id"]
				currDNS1, _ := d["dns1"].(string)
				currDNS2, _ := d["dns2"].(string)
				gw, _ := d["gateway"].(string)

				if (currDNS1 != cubexIP || currDNS2 != "") && idVal != nil {
					// Never populate dns2 during active CubeX takeover to prevent dual-DNS race bypassing Fake-IP.
					clearedBackup := currDNS2
					editPayload := sanitizeIKuaiEditPayload(d)
					editPayload["dns1"] = cubexIP
					editPayload["dns2"] = ""
					editResp, editErr := c.Call(fnDHCP, "edit", editPayload)
					if editErr == nil && editResp.IsSuccess() {
						if clearedBackup != "" {
							logs = append(logs, fmt.Sprintf("成功更新爱快 DHCP 首选 DNS 为 CubeX (%s)，并清空原备用 DNS (%s) 防终端抢答绕过 Fake-IP (网关: %s, 接口: %s)", cubexIP, clearedBackup, gw, entryLanIf))
						} else {
							logs = append(logs, fmt.Sprintf("成功更新爱快 DHCP 首选 DNS 为 CubeX 独立 IP: %s (备用DNS保持留空防抢答, 网关: %s, 接口: %s)", cubexIP, gw, entryLanIf))
						}
					} else {
						errMsg := "未知错误"
						if editErr != nil {
							errMsg = editErr.Error()
						} else if editResp != nil {
							errMsg = editResp.ErrorMessage()
						}
						logs = append(logs, fmt.Sprintf("更新爱快 DHCP (%s) 失败: %s", entryLanIf, errMsg))
					}
				} else if currDNS1 == cubexIP {
					logs = append(logs, fmt.Sprintf("爱快 DHCP 首选 DNS 已是 CubeX IP (%s)，备用DNS已留空防抢答，接口: %s，状态健康", cubexIP, entryLanIf))
				}
			}
		}

		// 1.1 Custom DHCP Option 6 synchronization
		opt6Logs, opt6Err := c.ApplyDHCPOption6(cubexIP, optLanIf)
		if len(opt6Logs) > 0 {
			logs = append(logs, opt6Logs...)
		}
		if opt6Err != nil {
			logs = append(logs, fmt.Sprintf("⚠️ 爱快 DHCP Option 6 同步告警: %v", opt6Err))
		}
	}

	// 2. Static route injection: Try 4.0 static_rt first
	route4Resp, err4 := c.Call("static_rt", "show", map[string]string{
		"TYPE":  "data,total",
		"limit": "0,100",
	})
	v4ErrDetail := ""
	if err4 != nil {
		v4ErrDetail = strings.TrimSpace(err4.Error())
	} else if route4Resp == nil {
		v4ErrDetail = "空响应"
	} else if !route4Resp.IsSuccess() {
		v4ErrDetail = strings.TrimSpace(route4Resp.ErrorMessage())
	} else if len(route4Resp.Payload()) == 0 {
		v4ErrDetail = "响应数据为空"
	}

	routeHandledV4 := false
	if err4 == nil && route4Resp.IsSuccess() && len(route4Resp.Payload()) > 0 {
		routeHandledV4 = true
		// 爱快 4.0+ 静态路由处理
		var rData struct {
			Data []struct {
				ID      any    `json:"id"`
				RowID   any    `json:"rowid"`
				DstAddr string `json:"dst_addr"`
				Netmask string `json:"netmask"`
				Gateway string `json:"gateway"`
			} `json:"data"`
		}
		if uErr := json.Unmarshal(route4Resp.Payload(), &rData); uErr != nil {
			return logs, fmt.Errorf("解析爱快 4.0 静态路由响应失败: %w", uErr)
		}

		delV4Route := func(id, rowID any) {
			if id != nil {
				_, _ = c.Call("static_rt", "del", map[string]any{"id": id})
			} else if rowID != nil {
				_, _ = c.Call("static_rt", "del", map[string]any{"rowid": rowID})
			}
		}

		has15 := false
		has18 := false
		has19 := false
		var incompleteIDs [][2]any
		for _, r := range rData.Data {
			is15 := r.DstAddr == "198.18.0.0/15" || (r.DstAddr == "198.18.0.0" && (r.Netmask == "255.254.0.0" || r.Netmask == "15"))
			is18 := r.DstAddr == "198.18.0.0/16" || (r.DstAddr == "198.18.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16" || r.Netmask == ""))
			is19 := r.DstAddr == "198.19.0.0/16" || (r.DstAddr == "198.19.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16" || r.Netmask == ""))
			if is15 || is18 || is19 || strings.HasPrefix(r.DstAddr, "198.18.0.0") || strings.HasPrefix(r.DstAddr, "198.19.0.0") {
				if r.Gateway == cubexIP {
					if is15 {
						has15 = true
					} else if is18 {
						has18 = true
						incompleteIDs = append(incompleteIDs, [2]any{r.ID, r.RowID})
					} else if is19 {
						has19 = true
						incompleteIDs = append(incompleteIDs, [2]any{r.ID, r.RowID})
					}
				} else {
					// Gateway mismatched, delete old (4.0.317 uses "id", older builds use "rowid")
					delV4Route(r.ID, r.RowID)
					logs = append(logs, fmt.Sprintf("清理指向错误网关 (%s) 的旧爱快 4.0 静态路由", r.Gateway))
				}
			}
		}

		hasRoute := has15 || (has18 && has19)
		if hasRoute {
			logs = append(logs, fmt.Sprintf("爱快 4.0 完整 Fake-IP 静态路由 (198.18.0.0/15) -> %s 已存在，无需重复添加", cubexIP))
		} else if len(incompleteIDs) > 0 {
			// Legacy single /16 route would blackhole the peer core's /16 Fake-IP pool; upgrade cleanly to /15.
			for _, pair := range incompleteIDs {
				delV4Route(pair[0], pair[1])
			}
			logs = append(logs, "清理残缺旧版单 /16 爱快 4.0 静态路由，升级为完整 198.18.0.0/15 双核覆盖")
		}

		if !hasRoute {
			// Note: iKuai 4.0.317 strictly validates tagname length (<= 15 chars)
			addResp, addErr := c.Call("static_rt", "add", map[string]any{
				"enabled":   "yes",
				"ip_type":   "4",
				"tagname":   "CubeX-Bypass",
				"comment":   "CubeX-FakeIP",
				"prio":      1,
				"dst_addr":  "198.18.0.0",
				"netmask":   "255.254.0.0",
				"gateway":   cubexIP,
				"interface": routeLanIf,
			})
			if addErr == nil && addResp.IsSuccess() {
				logs = append(logs, fmt.Sprintf("成功在爱快 4.0 中创建静态回指路由: 198.18.0.0/15 -> %s (接口 %s)", cubexIP, routeLanIf))
			} else {
				// Fallback: dual /16 routes in case /15 mask validation fails on certain 4.0 builds
				r1, e1 := c.Call("static_rt", "add", map[string]any{
					"enabled": "yes", "ip_type": "4", "tagname": "CubeX-Bypass-1", "comment": "CubeX-FakeIP-1",
					"prio": 1, "dst_addr": "198.18.0.0", "netmask": "255.255.0.0",
					"gateway": cubexIP, "interface": routeLanIf,
				})
				r2, e2 := c.Call("static_rt", "add", map[string]any{
					"enabled": "yes", "ip_type": "4", "tagname": "CubeX-Bypass-2", "comment": "CubeX-FakeIP-2",
					"prio": 1, "dst_addr": "198.19.0.0", "netmask": "255.255.0.0",
					"gateway": cubexIP, "interface": routeLanIf,
				})
				if e1 == nil && r1.IsSuccess() && e2 == nil && r2.IsSuccess() {
					logs = append(logs, fmt.Sprintf("成功在爱快 4.0 中创建双 /16 静态回指路由: 198.18.0.0/16 & 198.19.0.0/16 -> %s (接口 %s)", cubexIP, routeLanIf))
				} else {
					errMsg := "未知错误"
					if addErr != nil {
						errMsg = addErr.Error()
					} else if addResp != nil {
						errMsg = addResp.ErrorMessage()
					}
					logs = append(logs, fmt.Sprintf("爱快 4.0 添加静态路由失败: %s", errMsg))
					return logs, fmt.Errorf("爱快 4.0 添加静态路由失败: %s", errMsg)
				}
			}
		}
	}

	if !routeHandledV4 {
		// Fallback to iKuai 3.x route_static
		routeResp, err := c.Call("route_static", "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,100",
		})
		if err != nil {
			v3ErrDetail := strings.TrimSpace(err.Error())
			if v4ErrDetail != "" {
				return nil, fmt.Errorf("查询爱快静态路由失败（static_rt: %s；route_static: %s）", v4ErrDetail, v3ErrDetail)
			}
			return nil, fmt.Errorf("查询爱快静态路由失败（route_static: %s）", v3ErrDetail)
		}
		if routeResp != nil && !routeResp.IsSuccess() {
			v3ErrDetail := strings.TrimSpace(routeResp.ErrorMessage())
			if v4ErrDetail != "" {
				return nil, fmt.Errorf("查询爱快静态路由失败（static_rt: %s；route_static: %s）", v4ErrDetail, v3ErrDetail)
			}
			return nil, fmt.Errorf("查询爱快静态路由失败（route_static: %s）", v3ErrDetail)
		}

		var rData struct {
			Data []struct {
				ID      any    `json:"id"`
				IP      string `json:"ip"`
				Netmask string `json:"netmask"`
				Gateway string `json:"gateway"`
			} `json:"data"`
		}
		if len(routeResp.Payload()) > 0 {
			if uErr := json.Unmarshal(routeResp.Payload(), &rData); uErr != nil {
				return logs, fmt.Errorf("解析爱快 3.x 静态路由响应失败: %w", uErr)
			}
		}

		has15 := false
		has18 := false
		has19 := false
		var incompleteV3IDs []string
		for _, r := range rData.Data {
			is15 := r.IP == "198.18.0.0" && (r.Netmask == "255.254.0.0" || r.Netmask == "15")
			is18 := r.IP == "198.18.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16")
			is19 := r.IP == "198.19.0.0" && (r.Netmask == "255.255.0.0" || r.Netmask == "16")
			if is15 || is18 || is19 {
				if r.Gateway == cubexIP {
					if is15 {
						has15 = true
					} else if is18 {
						has18 = true
						if r.ID != nil {
							incompleteV3IDs = append(incompleteV3IDs, fmt.Sprintf("%v", r.ID))
						}
					} else if is19 {
						has19 = true
						if r.ID != nil {
							incompleteV3IDs = append(incompleteV3IDs, fmt.Sprintf("%v", r.ID))
						}
					}
				} else {
					idStr := fmt.Sprintf("%v", r.ID)
					_, _ = c.Call("route_static", "del", map[string]string{"id": idStr})
					logs = append(logs, fmt.Sprintf("清理指向错误网关 (%s) 的旧静态路由", r.Gateway))
				}
			}
		}

		hasRoute := has15 || (has18 && has19)
		if hasRoute {
			logs = append(logs, fmt.Sprintf("静态路由 198.18.0.0/15 -> %s 已存在，无需重复添加", cubexIP))
		} else if len(incompleteV3IDs) > 0 {
			for _, idStr := range incompleteV3IDs {
				_, _ = c.Call("route_static", "del", map[string]string{"id": idStr})
			}
			logs = append(logs, "清理残缺旧版单 /16 爱快 3.x 静态路由，升级为完整 198.18.0.0/15 双核覆盖")
		}

		if !hasRoute {
			addResp, err := c.Call("route_static", "add", map[string]string{
				"ip":        "198.18.0.0",
				"netmask":   "255.254.0.0",
				"gateway":   cubexIP,
				"interface": routeLanIf,
				"comment":   "CubeX-FakeIP-Bypass",
				"enabled":   "yes",
			})
			if err == nil && addResp.IsSuccess() {
				logs = append(logs, fmt.Sprintf("成功在爱快 3.x 中创建静态回指路由: 198.18.0.0/15 -> %s (接口 %s)", cubexIP, routeLanIf))
			} else {
				r1, e1 := c.Call("route_static", "add", map[string]string{
					"ip":        "198.18.0.0",
					"netmask":   "255.255.0.0",
					"gateway":   cubexIP,
					"interface": routeLanIf,
					"comment":   "CubeX-FakeIP-Bypass-1",
					"enabled":   "yes",
				})
				r2, e2 := c.Call("route_static", "add", map[string]string{
					"ip":        "198.19.0.0",
					"netmask":   "255.255.0.0",
					"gateway":   cubexIP,
					"interface": routeLanIf,
					"comment":   "CubeX-FakeIP-Bypass-2",
					"enabled":   "yes",
				})
				if e1 == nil && r1.IsSuccess() && e2 == nil && r2.IsSuccess() {
					logs = append(logs, fmt.Sprintf("成功在爱快 3.x 中创建双 /16 静态回指路由: 198.18.0.0/16 & 198.19.0.0/16 -> %s (接口 %s)", cubexIP, routeLanIf))
				} else {
					errMsg := "未知错误"
					if err != nil {
						errMsg = err.Error()
					} else if addResp != nil {
						errMsg = addResp.ErrorMessage()
					}
					return logs, fmt.Errorf("爱快 3.x 添加静态路由失败: %s", errMsg)
				}
			}
		}
	}

	tgLogs := c.syncIKuaiTelegramRoutes(cubexIP, routeLanIf, routeHandledV4)
	logs = append(logs, tgLogs...)

	// 3. Multi-WAN policy anti-hijack exemption (both iKuai 4.0+ and 3.x)
	mwLogs, mwErr := c.ApplyMultiWANExemption(cubexIP, routeLanIf)
	if len(mwLogs) > 0 {
		logs = append(logs, mwLogs...)
	}
	if mwErr != nil {
		logs = append(logs, fmt.Sprintf("⚠️ 多线流控豁免同步告警: %v", mwErr))
	}

	return logs, nil
}

// MultiWANPolicyInfo represents iKuai Multi-WAN stream and load balancing status.
type MultiWANPolicyInfo struct {
	HasMultiWAN     bool     `json:"has_multi_wan"`
	RuleCount       int      `json:"rule_count"`
	FakeIPProtected bool     `json:"fake_ip_protected"`
	WANInterfaces   []string `json:"wan_interfaces"`
	Details         string   `json:"details"`
}

// matchIKuaiMultiWANAddr 匹配字符串或爱快 4.0 {"custom":[...],"object":[...]} 地址块中的目标子串。
func matchIKuaiMultiWANAddr(raw any, substr string) bool {
	if raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return strings.Contains(v, substr)
	case map[string]any:
		for _, subKey := range []string{"custom", "object"} {
			if arr, ok := v[subKey].([]any); ok {
				for _, item := range arr {
					if strings.Contains(fmt.Sprintf("%v", item), substr) {
						return true
					}
				}
			}
		}
		return false
	default:
		return strings.Contains(fmt.Sprintf("%v", v), substr)
	}
}

func isCubeXMultiWANRecord(r map[string]any) bool {
	comment := fmt.Sprintf("%v", r["comment"])
	tagname := fmt.Sprintf("%v", r["tagname"])
	return matchIKuaiMultiWANAddr(r["dst_ip"], "198.18.0.0") ||
		matchIKuaiMultiWANAddr(r["dst_addr"], "198.18.0.0") ||
		strings.Contains(comment, "CubeX-MultiWAN") ||
		strings.Contains(tagname, "CubeX-MultiWAN") ||
		strings.Contains(comment, "CubeX-TG") ||
		strings.Contains(tagname, "CubeX-TG")
}

func cidrToIPv4AndMask(cidr string) (string, string, bool) {
	ip, ipNet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ip == nil || ip.To4() == nil || ipNet == nil {
		return "", "", false
	}
	maskIP := net.IP(ipNet.Mask).To4()
	if maskIP == nil {
		return "", "", false
	}
	return ipNet.IP.To4().String(), maskIP.String(), true
}

func (c *Client) syncIKuaiTelegramRoutes(cubexIP, routeLanIf string, useV4 bool) []string {
	var logs []string
	enableTG := c.cfg.ShouldRouteTelegramCIDRs()
	tgIPMask := make(map[string]string, len(schema.TelegramOfficialIPv4CIDRs))
	for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
		if ip, mask, ok := cidrToIPv4AndMask(cidr); ok {
			tgIPMask[ip] = mask
		}
	}

	if !enableTG {
		removed := 0
		if useV4 {
			if r4, e4 := c.Call("static_rt", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e4 == nil && r4.IsSuccess() {
				var rData struct {
					Data []struct {
						ID      any    `json:"id"`
						RowID   any    `json:"rowid"`
						DstAddr string `json:"dst_addr"`
						TagName string `json:"tagname"`
					} `json:"data"`
				}
				if json.Unmarshal(r4.Payload(), &rData) == nil {
					for _, r := range rData.Data {
						if strings.HasPrefix(r.TagName, "CubeX-TG") {
							param := map[string]any{"id": r.ID}
							if r.ID == nil {
								param = map[string]any{"rowid": fmt.Sprintf("%v", r.RowID)}
							}
							if dr, de := c.Call("static_rt", "del", param); de == nil && dr.IsSuccess() {
								removed++
							}
						}
					}
				}
			}
		} else {
			if r3, e3 := c.Call("route_static", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e3 == nil && r3.IsSuccess() {
				var rData struct {
					Data []struct {
						ID      any    `json:"id"`
						Comment string `json:"comment"`
					} `json:"data"`
				}
				if json.Unmarshal(r3.Payload(), &rData) == nil {
					for _, r := range rData.Data {
						if strings.Contains(r.Comment, "CubeX-TG") && r.ID != nil {
							if dr, de := c.Call("route_static", "del", map[string]string{"id": fmt.Sprintf("%v", r.ID)}); de == nil && dr.IsSuccess() {
								removed++
							}
						}
					}
				}
			}
		}
		if removed > 0 {
			logs = append(logs, fmt.Sprintf("✓ [爱快] 已清理 %d 条 Telegram 裸 IP 静态回指路由", removed))
		}
		return logs
	}

	created := 0
	if useV4 {
		existing := make(map[string]bool)
		if r4, e4 := c.Call("static_rt", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e4 == nil && r4.IsSuccess() {
			var rData struct {
				Data []struct {
					ID      any    `json:"id"`
					RowID   any    `json:"rowid"`
					DstAddr string `json:"dst_addr"`
					Netmask string `json:"netmask"`
					Gateway string `json:"gateway"`
					TagName string `json:"tagname"`
				} `json:"data"`
			}
			if json.Unmarshal(r4.Payload(), &rData) == nil {
				for _, r := range rData.Data {
					if wantMask, ok := tgIPMask[r.DstAddr]; ok && (r.Netmask == wantMask || strings.HasPrefix(r.TagName, "CubeX-TG")) {
						if r.Gateway == cubexIP {
							existing[r.DstAddr] = true
						} else {
							param := map[string]any{"id": r.ID}
							if r.ID == nil {
								param = map[string]any{"rowid": fmt.Sprintf("%v", r.RowID)}
							}
							_, _ = c.Call("static_rt", "del", param)
						}
					}
				}
			}
		}
		for idx, cidr := range schema.TelegramOfficialIPv4CIDRs {
			ip, mask, ok := cidrToIPv4AndMask(cidr)
			if !ok || existing[ip] {
				continue
			}
			resp, err := c.Call("static_rt", "add", map[string]any{
				"enabled":   "yes",
				"ip_type":   "4",
				"tagname":   fmt.Sprintf("CubeX-TG-%d", idx),
				"comment":   "CubeX-TG-Bypass",
				"prio":      1,
				"dst_addr":  ip,
				"netmask":   mask,
				"gateway":   cubexIP,
				"interface": routeLanIf,
			})
			if err == nil && resp.IsSuccess() {
				created++
			}
		}
	} else {
		existing := make(map[string]bool)
		if r3, e3 := c.Call("route_static", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e3 == nil && r3.IsSuccess() {
			var rData struct {
				Data []struct {
					ID      any    `json:"id"`
					IP      string `json:"ip"`
					Netmask string `json:"netmask"`
					Gateway string `json:"gateway"`
					Comment string `json:"comment"`
				} `json:"data"`
			}
			if json.Unmarshal(r3.Payload(), &rData) == nil {
				for _, r := range rData.Data {
					if wantMask, ok := tgIPMask[r.IP]; ok && (r.Netmask == wantMask || strings.Contains(r.Comment, "CubeX-TG")) {
						if r.Gateway == cubexIP {
							existing[r.IP] = true
						} else if r.ID != nil {
							_, _ = c.Call("route_static", "del", map[string]string{"id": fmt.Sprintf("%v", r.ID)})
						}
					}
				}
			}
		}
		for _, cidr := range schema.TelegramOfficialIPv4CIDRs {
			ip, mask, ok := cidrToIPv4AndMask(cidr)
			if !ok || existing[ip] {
				continue
			}
			resp, err := c.Call("route_static", "add", map[string]string{
				"ip":        ip,
				"netmask":   mask,
				"gateway":   cubexIP,
				"interface": routeLanIf,
				"comment":   "CubeX-TG-Bypass",
				"enabled":   "yes",
			})
			if err == nil && resp.IsSuccess() {
				created++
			}
		}
	}
	if created > 0 {
		logs = append(logs, fmt.Sprintf("✓ [爱快] 已协同注入 %d 条 Telegram 官方裸 IP 静态回指路由 -> %s", created, cubexIP))
	} else {
		logs = append(logs, fmt.Sprintf("爱快 Telegram 官方裸 IP 静态回指路由 (%d 段 -> %s) 已就绪", len(schema.TelegramOfficialIPv4CIDRs), cubexIP))
	}
	return logs
}

// InspectMultiWANPolicy queries iKuai multi-WAN stream rules (stream_ip, stream_port, stream_ipport).
func (c *Client) InspectMultiWANPolicy(cubexIP string) (*MultiWANPolicyInfo, error) {
	info := &MultiWANPolicyInfo{
		WANInterfaces: make([]string, 0),
	}

	inspectTable := func(fn string) {
		resp, err := c.Call(fn, "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,100",
		})
		if err != nil || resp == nil || !resp.IsSuccess() || len(resp.Payload()) == 0 {
			return
		}
		var sData struct {
			Data []map[string]any `json:"data"`
		}
		if jsonErr := json.Unmarshal(resp.Payload(), &sData); jsonErr == nil && len(sData.Data) > 0 {
			info.HasMultiWAN = true
			info.RuleCount += len(sData.Data)
			for _, r := range sData.Data {
				iface := fmt.Sprintf("%v", r["interface"])
				if iface != "" && iface != "<nil>" && !strSliceContains(info.WANInterfaces, iface) {
					info.WANInterfaces = append(info.WANInterfaces, iface)
				}
				if isCubeXMultiWANRecord(r) {
					info.FakeIPProtected = true
				}
			}
		}
	}

	// 1. Query stream_ip (多线负载与IP分流) 及 4.0 stream_ipport (五元组/端口分流)
	inspectTable("stream_ip")
	inspectTable("stream_ipport")

	// 2. Fallback query stream_port if neither stream_ip nor stream_ipport had rules
	if !info.HasMultiWAN {
		inspectTable("stream_port")
	}

	if info.HasMultiWAN {
		if info.FakeIPProtected {
			info.Details = fmt.Sprintf("已检测到多线负载 (%d条分流规则)，Fake-IP 豁免保护已就绪", info.RuleCount)
		} else {
			info.Details = fmt.Sprintf("检测到多线负载 (%d条分流规则)，尚未配置 Fake-IP 豁免规则", info.RuleCount)
		}
	} else {
		info.Details = "单线或未配置多线分流规则"
	}

	return info, nil
}

// ApplyMultiWANExemption ensures iKuai's multi-WAN policy routing does not hijack Fake-IP packets to public WAN.
// 🛡️ 师父防雷补丁 3: 严格去重与幂等处理，防止重复条目堆积；兼顾 3.x/4.0 stream_ip 与 4.0.210+ stream_ipport
func (c *Client) ApplyMultiWANExemption(cubexIP, lanIf string) ([]string, error) {
	logs := []string{}
	mwInfo, err := c.InspectMultiWANPolicy(cubexIP)
	if err != nil || !mwInfo.HasMultiWAN {
		return logs, nil
	}

	if lanIf == "" {
		lanIf = c.DetectLANInterface(cubexIP)
	}

	alreadyConfigured := false
	dedupTable := func(fn string) (tableSupported bool) {
		respShow, errShow := c.Call(fn, "show", map[string]string{
			"TYPE":  "data,total",
			"limit": "0,100",
		})
		if errShow != nil || respShow == nil || !respShow.IsSuccess() || len(respShow.Payload()) == 0 {
			return false
		}
		var sData struct {
			Data []map[string]any `json:"data"`
		}
		if json.Unmarshal(respShow.Payload(), &sData) != nil {
			return false
		}
		for _, r := range sData.Data {
			currIf := fmt.Sprintf("%v", r["interface"])
			idVal := r["id"]
			if idVal == nil {
				idVal = r["rowid"]
			}
			if isCubeXMultiWANRecord(r) {
				if currIf == lanIf && !alreadyConfigured {
					alreadyConfigured = true
					logs = append(logs, fmt.Sprintf("爱快多线分流 Fake-IP 豁免策略已就绪 (表: %s, 接口: %s)，无需重复配置", fn, lanIf))
				} else if idVal != nil {
					_, _ = c.Call(fn, "del", map[string]any{"id": idVal})
					logs = append(logs, fmt.Sprintf("已自动清理爱快多线流控中的冗余/冲突规则 (表: %s, ID: %v, 原接口: %s)", fn, idVal, currIf))
				}
			}
		}
		return true
	}

	// 1. 深度扫描 stream_ip 与 4.0 stream_ipport 去重与冲突清理
	_ = dedupTable("stream_ip")
	hasIPPortTable := dedupTable("stream_ipport")

	if alreadyConfigured {
		return logs, nil
	}

	// 2. 优先注入 stream_ip；若固件不支持 stream_ip 则回退写入 4.0 stream_ipport (mode=0，规避 >=4.0.210 移除 mode=5)
	payload := map[string]any{
		"enabled":   "yes",
		"comment":   "CubeX-MultiWAN-Exempt",
		"dst_ip":    "198.18.0.0/15",
		"interface": lanIf,
	}
	addResp, addErr := c.Call("stream_ip", "add", payload)
	if addErr == nil && addResp != nil && addResp.IsSuccess() {
		logs = append(logs, fmt.Sprintf("成功在爱快多线流控中注入 Fake-IP 豁免规则: 198.18.0.0/15 锁定回指 %s (避免多 WAN 丢包)", lanIf))
		return logs, nil
	}
	if hasIPPortTable {
		emptyAddr := map[string]any{"custom": []any{}, "object": []any{}}
		payload4 := map[string]any{
			"enabled":      "yes",
			"tagname":      "CubeX-MultiWAN",
			"comment":      "CubeX-MultiWAN-Exempt",
			"interface":    lanIf,
			"type":         0,
			"mode":         0,
			"prio":         1,
			"iface_band":   0,
			"src_addr_inv": 0,
			"dst_addr_inv": 0,
			"protocol":     "any",
			"src_addr":     emptyAddr,
			"dst_addr":     map[string]any{"custom": []any{"198.18.0.0/15"}, "object": []any{}},
			"src_port":     emptyAddr,
			"dst_port":     emptyAddr,
		}
		addResp4, addErr4 := c.Call("stream_ipport", "add", payload4)
		if addErr4 == nil && addResp4 != nil && addResp4.IsSuccess() {
			logs = append(logs, fmt.Sprintf("成功在爱快 4.0 端口/五元组分流 (stream_ipport) 中注入 Fake-IP 豁免规则: 198.18.0.0/15 -> %s", lanIf))
		}
	}

	return logs, nil
}

func strSliceContains(slice []string, val string) bool {
	for _, s := range slice {
		if s == val {
			return true
		}
	}
	return false
}

// SyncSelfHealing verifies and auto-repairs iKuai's static route 198.18.0.0/15, DHCP DNS, and Option 6.
func (c *Client) SyncSelfHealing(cubexIP string) ([]string, error) {
	hasRoute, hasDNS, details, err := c.InspectRouting(cubexIP)
	if err != nil {
		return nil, fmt.Errorf("爱快状态自愈巡检失败: %w", err)
	}
	hasOpt6, _, _ := c.InspectDHCPOption6(cubexIP)
	if c.cfg.PreserveHostDHCP {
		if hasRoute {
			return []string{fmt.Sprintf("✓ 爱快 Web-RPC 联动巡检正常（跳过 DHCP 模式，仅校验回指路由）: %s", details)}, nil
		}
	} else if hasRoute && hasDNS && hasOpt6 {
		return []string{fmt.Sprintf("✓ 爱快 Web-RPC 联动巡检正常: %s", details)}, nil
	}
	// Anomaly detected, auto-reheal
	logs, applyErr := c.ApplyBypass(cubexIP)
	if applyErr != nil {
		return nil, fmt.Errorf("爱快自愈修复失败: %w", applyErr)
	}
	return append([]string{fmt.Sprintf("⚠️ 检测到爱快旁路配置漂移 (%s)，已触发自动自愈加固：", details)}, logs...), nil
}

// SetBypassEscape temporarily disables or restores CubeX Fake-IP static route and DHCP primary DNS on iKuai
// WITHOUT deleting any user/CubeX rules. Used for Fail-Open data-plane false-alive escape and auto-recovery.
func (c *Client) SetBypassEscape(cubexIP, backupDNS string, escape bool) ([]string, error) {
	cubexIP = strings.TrimSpace(cubexIP)
	if cubexIP == "" {
		return nil, fmt.Errorf("cubexIP is empty")
	}
	backupDNS = strings.TrimSpace(backupDNS)
	if backupDNS == "" {
		backupDNS = "223.5.5.5"
	}

	var logs []string
	var errs []string

	// 1. Toggle Fake-IP static route enabled state (4.0 static_rt -> fallback 3.x route_static), never deleting rules
	targetEnabled := "yes"
	actionLabel := "恢复启用"
	if escape {
		targetEnabled = "no"
		actionLabel = "临时停用"
	}

	toggleRouteTable := func(funcName string) (handled bool, toggled int) {
		resp, err := c.Call(funcName, "show", map[string]string{"TYPE": "data,total", "limit": "0,100"})
		if err != nil || resp == nil || !resp.IsSuccess() || len(resp.Payload()) == 0 {
			return false, 0
		}
		var rData struct {
			Data []map[string]any `json:"data"`
		}
		if json.Unmarshal(resp.Payload(), &rData) != nil {
			return false, 0
		}
		for _, r := range rData.Data {
			dst, _ := r["dst_addr"].(string)
			gw, _ := r["gateway"].(string)
			comment, _ := r["comment"].(string)
			isFakeIP := strings.HasPrefix(dst, "198.18.0.0") || strings.HasPrefix(dst, "198.19.0.0") || strings.Contains(comment, "CubeX")
			if !isFakeIP || gw != cubexIP {
				continue
			}
			curEnabled, _ := r["enabled"].(string)
			if strings.EqualFold(curEnabled, targetEnabled) {
				continue
			}
			editPayload := sanitizeIKuaiEditPayload(r)
			editPayload["enabled"] = targetEnabled
			if eResp, eErr := c.Call(funcName, "edit", editPayload); eErr == nil && eResp != nil && eResp.IsSuccess() {
				toggled++
			} else if eErr != nil {
				errs = append(errs, fmt.Sprintf("%s edit err: %v", funcName, eErr))
			}
		}
		return true, toggled
	}

	if ok4, cnt4 := toggleRouteTable("static_rt"); ok4 {
		if cnt4 > 0 {
			logs = append(logs, fmt.Sprintf("爱快 4.0 静态回指路由 198.18.0.0/15 已%s (%d 条，规则完好保留)", actionLabel, cnt4))
		}
	} else if ok3, cnt3 := toggleRouteTable("route_static"); ok3 {
		if cnt3 > 0 {
			logs = append(logs, fmt.Sprintf("爱快 3.x 静态回指路由 198.18.0.0/15 已%s (%d 条，规则完好保留)", actionLabel, cnt3))
		}
	}

	// 2. Switch DHCP primary DNS safely (skipped when PreserveHostDHCP is active)
	if !c.cfg.PreserveHostDHCP {
		if fnDHCP, dhcpList, errDHCP := c.getDHCPConfig(); errDHCP == nil && len(dhcpList) > 0 {
		for _, d := range dhcpList {
			if d["id"] == nil {
				continue
			}
			currDNS1, _ := d["dns1"].(string)
			currDNS2, _ := d["dns2"].(string)
			if escape {
				if currDNS1 != cubexIP {
					continue
				}
				fb := backupDNS
				if currDNS2 != "" && currDNS2 != cubexIP {
					fb = currDNS2
				}
				editPayload := sanitizeIKuaiEditPayload(d)
				editPayload["dns1"] = fb
				if eResp, eErr := c.Call(fnDHCP, "edit", editPayload); eErr == nil && eResp != nil && eResp.IsSuccess() {
					logs = append(logs, fmt.Sprintf("爱快 DHCP 首选 DNS 已临时切换为宽带直连备用 DNS (%s)", fb))
				} else if eErr != nil {
					errs = append(errs, fmt.Sprintf("dhcp escape err: %v", eErr))
				}
			} else {
				if currDNS1 == cubexIP && currDNS2 == "" {
					continue
				}
				editPayload := sanitizeIKuaiEditPayload(d)
				editPayload["dns1"] = cubexIP
				editPayload["dns2"] = ""
				if eResp, eErr := c.Call(fnDHCP, "edit", editPayload); eErr == nil && eResp != nil && eResp.IsSuccess() {
					logs = append(logs, fmt.Sprintf("爱快 DHCP 首选 DNS 已自动恢复指向 CubeX (%s) 且备用DNS保持留空", cubexIP))
				} else if eErr != nil {
					errs = append(errs, fmt.Sprintf("dhcp restore err: %v", eErr))
				}
			}
		}
		} else if errDHCP != nil {
			errs = append(errs, fmt.Sprintf("getDHCPConfig err: %v", errDHCP))
		}
	}

	if len(errs) > 0 && len(logs) == 0 {
		return logs, fmt.Errorf("iKuai SetBypassEscape(%v) failed: %s", escape, strings.Join(errs, "; "))
	}
	return logs, nil
}

// RemoveBypass cleanly withdraws CubeX static routes, Multi-WAN exemptions, DHCP DNS, and Option 6 from iKuai.
func (c *Client) RemoveBypass(cubexIP, backupDNS string) ([]string, error) {
	if strings.TrimSpace(backupDNS) == "" {
		backupDNS = "223.5.5.5"
	}
	logs := []string{}
	var firstErr error
	recordErr := func(e error) {
		if e != nil && firstErr == nil {
			firstErr = e
		}
	}

	cubexIP = strings.TrimSpace(cubexIP)
	// When cubexIP is empty, infer historic CubeX gateway from existing 198.18.0.0/15 static routes first
	// so we never accidentally overwrite an unrelated DHCP primary DNS.
	inferredCubexIP := cubexIP
	if inferredCubexIP == "" {
		if r4, e4 := c.Call("static_rt", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e4 == nil && r4.IsSuccess() {
			var rData struct {
				Data []struct {
					DstAddr string `json:"dst_addr"`
					Gateway string `json:"gateway"`
					TagName string `json:"tagname"`
				} `json:"data"`
			}
			if json.Unmarshal(r4.Payload(), &rData) == nil {
				for _, r := range rData.Data {
					if (strings.HasPrefix(r.DstAddr, "198.18.0.0") || strings.Contains(r.TagName, "CubeX")) && strings.TrimSpace(r.Gateway) != "" {
						inferredCubexIP = strings.TrimSpace(r.Gateway)
						break
					}
				}
			}
		}
		if inferredCubexIP == "" {
			if r3, e3 := c.Call("route_static", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); e3 == nil && r3.IsSuccess() {
				var rData struct {
					Data []struct {
						IP      string `json:"ip"`
						Gateway string `json:"gateway"`
						Comment string `json:"comment"`
					} `json:"data"`
				}
				if json.Unmarshal(r3.Payload(), &rData) == nil {
					for _, r := range rData.Data {
						if (r.IP == "198.18.0.0" || strings.Contains(r.Comment, "CubeX")) && strings.TrimSpace(r.Gateway) != "" {
							inferredCubexIP = strings.TrimSpace(r.Gateway)
							break
						}
					}
				}
			}
		}
	}

	// 1. Restore DHCP server dns1 only when CubeX actually points to inferredCubexIP
	dhcpTouched := false
	fnDHCP, dhcpList, errDHCP := c.getDHCPConfig()
	if errDHCP != nil {
		if !c.cfg.PreserveHostDHCP {
			recordErr(errDHCP)
		}
	} else if len(dhcpList) > 0 {
		for _, d := range dhcpList {
			currDNS1, _ := d["dns1"].(string)
			currDNS2, _ := d["dns2"].(string)
			if currDNS1 != "" && inferredCubexIP != "" && currDNS1 == inferredCubexIP {
				dhcpTouched = true
				targetDNS := backupDNS
				if currDNS2 != "" && currDNS2 != inferredCubexIP {
					targetDNS = currDNS2
				}
				editPayload := sanitizeIKuaiEditPayload(d)
				editPayload["dns1"] = targetDNS
				if editResp, err := c.Call(fnDHCP, "edit", editPayload); err == nil && editResp.IsSuccess() {
					logs = append(logs, fmt.Sprintf("✓ [爱快] 已撤回 DHCP 首选 DNS 并恢复为: %s", targetDNS))
				} else {
					recordErr(fmt.Errorf("恢复爱快 DHCP DNS 失败: err=%v resp=%v", err, editResp))
				}
			}
		}
	}
	if c.cfg.PreserveHostDHCP && !dhcpTouched {
		logs = append(logs, "✓ [爱快] 跳过 DHCP DNS 改动（未由 CubeX 托管，已保留主路由原生 DHCP 设置）")
	}

	// 2. Remove CubeX DHCP Option 6 (across all iKuai option tables)
	for _, fn := range []string{"dhcp_option", "dhcp_opts", "dhcp_custom"} {
		resp, err := c.Call(fn, "show", map[string]string{"TYPE": "data,total", "limit": "0,50"})
		if err == nil && resp.IsSuccess() && len(resp.Payload()) > 0 {
			var optData struct {
				Data []map[string]any `json:"data"`
			}
			if json.Unmarshal(resp.Payload(), &optData) == nil {
				for _, item := range optData.Data {
					comment := fmt.Sprintf("%v", item["comment"])
					var val string
					for _, k := range []string{"ip", "content", "val"} {
						if s, ok := item[k].(string); ok && strings.TrimSpace(s) != "" {
							val = strings.TrimSpace(s)
							break
						}
					}
					if strings.Contains(comment, "CubeX") || (inferredCubexIP != "" && val == inferredCubexIP) {
						idVal := item["id"]
						if idVal == nil {
							idVal = item["rowid"]
						}
						if idVal != nil {
							if delResp, delErr := c.Call(fn, "del", map[string]any{"id": idVal}); delErr == nil && delResp.IsSuccess() {
								logs = append(logs, fmt.Sprintf("✓ [爱快] 已清理自定义 DHCP Option 6 (表: %s, ID: %v)", fn, idVal))
							} else {
								recordErr(fmt.Errorf("清理爱快 Option 6 (%s, id=%v) 失败: err=%v resp=%v", fn, idVal, delErr, delResp))
							}
						}
					}
				}
			}
		}
	}

	// 3. Remove 4.0 static_rt CubeX routes
	if route4Resp, err4 := c.Call("static_rt", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); err4 == nil && route4Resp.IsSuccess() {
		var rData struct {
			Data []struct {
				ID      any    `json:"id"`
				RowID   any    `json:"rowid"`
				DstAddr string `json:"dst_addr"`
				TagName string `json:"tagname"`
			} `json:"data"`
		}
		if json.Unmarshal(route4Resp.Payload(), &rData) == nil {
			for _, r := range rData.Data {
				if strings.HasPrefix(r.DstAddr, "198.18.0.0") || strings.HasPrefix(r.DstAddr, "198.19.0.0") || strings.Contains(r.TagName, "CubeX") {
					delParam := map[string]any{"rowid": fmt.Sprintf("%v", r.RowID)}
					keyID := r.RowID
					if r.ID != nil {
						delParam = map[string]any{"id": r.ID}
						keyID = r.ID
					}
					if delResp, delErr := c.Call("static_rt", "del", delParam); delErr == nil && delResp.IsSuccess() {
						logs = append(logs, fmt.Sprintf("✓ [爱快 4.0] 已撤回静态回指路由 %s (id=%v)", r.DstAddr, keyID))
					} else {
						recordErr(fmt.Errorf("撤回爱快 4.0 静态路由 (%v) 失败: err=%v resp=%v", keyID, delErr, delResp))
					}
				}
			}
		}
	}

	// 4. Remove 3.x route_static CubeX routes
	if route3Resp, err3 := c.Call("route_static", "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); err3 == nil && route3Resp.IsSuccess() {
		var rData struct {
			Data []struct {
				ID      any    `json:"id"`
				IP      string `json:"ip"`
				Comment string `json:"comment"`
			} `json:"data"`
		}
		if json.Unmarshal(route3Resp.Payload(), &rData) == nil {
			for _, r := range rData.Data {
				if r.IP == "198.18.0.0" || r.IP == "198.19.0.0" || strings.Contains(r.Comment, "CubeX") {
					if delResp, delErr := c.Call("route_static", "del", map[string]string{"id": fmt.Sprintf("%v", r.ID)}); delErr == nil && delResp.IsSuccess() {
						logs = append(logs, fmt.Sprintf("✓ [爱快 3.x] 已撤回静态回指路由 %s (id=%v)", r.IP, r.ID))
					} else {
						recordErr(fmt.Errorf("撤回爱快 3.x 静态路由 (%v) 失败: err=%v resp=%v", r.ID, delErr, delResp))
					}
				}
			}
		}
	}

	// 5. Remove Multi-WAN exemptions (stream_ip & 4.0 stream_ipport)
	for _, mwFn := range []string{"stream_ip", "stream_ipport"} {
		if mwResp, mwErr := c.Call(mwFn, "show", map[string]string{"TYPE": "data,total", "limit": "0,100"}); mwErr == nil && mwResp.IsSuccess() {
			var sData struct {
				Data []map[string]any `json:"data"`
			}
			if json.Unmarshal(mwResp.Payload(), &sData) == nil {
				for _, r := range sData.Data {
					comment := fmt.Sprintf("%v", r["comment"])
					if (isCubeXMultiWANRecord(r) || strings.Contains(comment, "CubeX")) && r["id"] != nil {
						if delResp, delErr := c.Call(mwFn, "del", map[string]any{"id": r["id"]}); delErr == nil && delResp.IsSuccess() {
							logs = append(logs, fmt.Sprintf("✓ [爱快] 已撤回多线豁免策略 (表: %s, ID: %v)", mwFn, r["id"]))
						} else {
							recordErr(fmt.Errorf("撤回爱快多线豁免策略 (%s, %v) 失败: err=%v resp=%v", mwFn, r["id"], delErr, delResp))
						}
					}
				}
			}
		}
	}

	if len(logs) == 0 && firstErr == nil {
		logs = append(logs, "✓ [爱快] 未发现残留 CubeX 旁路配置，状态已纯净")
	}
	return logs, firstErr
}

// FetchLANClients queries iKuai's DHCP lease & ARP tables across all LAN/VLAN interfaces (2s bounded, <= maxLimit entries).
func (c *Client) FetchLANClients(maxLimit int) ([]LANClient, error) {
	if maxLimit <= 0 || maxLimit > 512 {
		maxLimit = 512
	}
	limitParam := fmt.Sprintf("0,%d", maxLimit)
	byIP := make(map[string]LANClient)
	addClient := func(ip, mac, hostname, iface string, online bool) {
		ip = strings.TrimSpace(ip)
		if net.ParseIP(ip) == nil || net.ParseIP(ip).To4() == nil {
			return
		}
		mac = strings.ToUpper(strings.TrimSpace(mac))
		hostname = strings.TrimSpace(hostname)
		iface = strings.TrimSpace(iface)
		if prev, ok := byIP[ip]; ok {
			if prev.MAC == "" {
				prev.MAC = mac
			}
			if prev.HostName == "" {
				prev.HostName = hostname
			}
			if prev.Interface == "" {
				prev.Interface = iface
			}
			prev.Online = prev.Online || online
			byIP[ip] = prev
			return
		}
		if len(byIP) >= maxLimit {
			return
		}
		byIP[ip] = LANClient{
			IP:        ip,
			MAC:       mac,
			HostName:  hostname,
			Interface: iface,
			Online:    online,
		}
	}

	var firstErr error
	for _, fn := range []string{"dhcp_lease", "dhcp_host"} {
		resp, err := c.callWithTimeout(fn, "show", map[string]string{"TYPE": "data", "limit": limitParam}, 2*time.Second)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if resp == nil || !resp.IsSuccess() || len(resp.Payload()) == 0 {
			continue
		}
		var list struct {
			Data []map[string]any `json:"data"`
		}
		if json.Unmarshal(resp.Payload(), &list) == nil && len(list.Data) > 0 {
			for _, row := range list.Data {
				ipStr := firstNonEmptyString(row["ip_addr"], row["ip"])
				macStr := firstNonEmptyString(row["mac"], row["mac_addr"])
				hostStr := firstNonEmptyString(row["hostname"], row["host_name"], row["client_name"])
				ifStr := firstNonEmptyString(row["interface"], row["iface"], row["lan"])
				addClient(ipStr, macStr, hostStr, ifStr, true)
			}
			break
		}
	}

	if arpResp, err := c.callWithTimeout("arp", "show", map[string]string{"TYPE": "data", "limit": limitParam}, 2*time.Second); err == nil && arpResp != nil && arpResp.IsSuccess() && len(arpResp.Payload()) > 0 {
		var list struct {
			Data []map[string]any `json:"data"`
		}
		if json.Unmarshal(arpResp.Payload(), &list) == nil {
			for _, row := range list.Data {
				ipStr := firstNonEmptyString(row["ip_addr"], row["ip"])
				macStr := firstNonEmptyString(row["mac"], row["mac_addr"])
				hostStr := firstNonEmptyString(row["hostname"], row["host_name"])
				ifStr := firstNonEmptyString(row["interface"], row["iface"])
				addClient(ipStr, macStr, hostStr, ifStr, true)
			}
		}
	} else if err != nil && firstErr == nil && len(byIP) == 0 {
		firstErr = err
	}

	out := make([]LANClient, 0, len(byIP))
	for _, item := range byIP {
		out = append(out, item)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func firstNonEmptyString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}
