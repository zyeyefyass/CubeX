package sub

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	maxSubResponseBytes  = 15 * 1024 * 1024
	defaultUABackoff     = 650 * time.Millisecond
	proxyReadyDialWindow = 80 * time.Millisecond
)

var urlSanitizeRegexp = regexp.MustCompile(`https?://[^\s"'<>()]+`)

// FetchError 为订阅拉取提供结构化失败归因，严格只保留域名（脱敏隐藏路径与 token）。
type FetchError struct {
	Category        string `json:"category"`                // dns_failed | connect_timeout | tls_failed | http_status | empty_body | html_challenge | body_too_large | parse_failed | invalid_url | network_error
	Domain          string `json:"domain"`                  // desensitized host only
	UsedProxy       bool   `json:"used_proxy"`              // whether local mixed-port fallback was attempted
	HTTPStatus      int    `json:"http_status,omitempty"`   // non-200 HTTP status code when available
	AttemptedUAs    int    `json:"attempted_uas,omitempty"` // number of client UAs attempted in this channel
	Hint            string `json:"hint,omitempty"`          // plain-Chinese troubleshooting suggestion
	Message         string `json:"message"`
	Err             error  `json:"-"`
	ExplicitRefusal bool   `json:"-"` // true on 401/403(auth)/404/410/429 to stop UA polling & proxy retries immediately
}

func (e *FetchError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *FetchError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ClassifyFetchError 提取订阅拉取错误的归因分类、域名与代理回退标记。
func ClassifyFetchError(err error) (category, domain string, usedProxy bool) {
	cat, dom, via, _, _ := ClassifyFetchErrorDetails(err)
	return cat, dom, via
}

// ClassifyFetchErrorDetails 提取完整的订阅拉取错误归因（含 HTTP 状态码与通俗排障建议）。
func ClassifyFetchErrorDetails(err error) (category, domain string, usedProxy bool, httpStatus int, hint string) {
	if err == nil {
		return "", "", false, 0, ""
	}
	var fe *FetchError
	if errors.As(err, &fe) {
		h := fe.Hint
		if h == "" {
			h = SuggestFetchHint(fe.Category, fe.HTTPStatus, fe.Message)
		}
		return fe.Category, fe.Domain, fe.UsedProxy, fe.HTTPStatus, h
	}
	cat := classifyRawErrorString(err)
	return cat, "", false, 0, SuggestFetchHint(cat, 0, err.Error())
}

// SuggestFetchHint 根据错误分类、HTTP 状态码或原始报错返回大白话排障建议。
func SuggestFetchHint(category string, httpStatus int, msg string) string {
	low := strings.ToLower(msg)
	switch category {
	case "dns_failed":
		return "无法解析订阅域名，请检查主路由/本机 DNS 设置或确认订阅域名未被污染失效"
	case "connect_timeout":
		return "连接订阅服务器超时，可先确认本机外网畅通，或开启有效代理节点后再点「更新」走代理回退"
	case "tls_failed":
		if strings.Contains(low, "x509") || strings.Contains(low, "certificate") || strings.Contains(low, "expired") {
			return "TLS 证书校验异常，请确认本机系统时间准确，或检查链接是否被本地劫持"
		}
		return "TLS 握手被重置或中断，常见于运营商 SNI 拦截，建议有可用节点时重试点更新走本地代理回退"
	case "http_status":
		switch httpStatus {
		case 401, 403:
			return fmt.Sprintf("订阅源拒绝访问或鉴权失效 (HTTP %d)，请核对订阅链接/Token 是否过期、受限或被服务商禁用", httpStatus)
		case 404, 410:
			return fmt.Sprintf("订阅链接不存在或已失效 (HTTP %d)，请在服务商后台重置并重新复制新订阅地址", httpStatus)
		case 406, 415:
			return fmt.Sprintf("订阅格式与客户端请求头不匹配 (HTTP %d)，已克制轮询标准客户端标识仍未放行，请检查链接类型", httpStatus)
		case 429:
			return "拉取请求过于频繁被限流 (HTTP 429)，已立即停止重试，请等待数分钟后再更新"
		default:
			if httpStatus >= 500 {
				return fmt.Sprintf("订阅源服务器内部故障 (HTTP %d)，属于上游服务商临时异常，请稍后再试", httpStatus)
			}
			return "订阅服务器返回异常状态码，请核实订阅链接是否有效"
		}
	case "empty_body":
		return "订阅接口返回了 0 字节空白内容，请检查订阅是否到期或流量已用尽"
	case "html_challenge":
		return "订阅地址返回了网页/防护验证页而非节点配置，请用浏览器打开链接确认状态"
	case "body_too_large":
		return "订阅文件超过 15MB 体积保护上限，请精简不必要分组后重试"
	case "parse_failed":
		return "无法从返回内容中识别有效节点，请确认链接为 Clash / sing-box / Base64 通用订阅"
	case "invalid_url":
		return "订阅链接格式不合法，请检查是否漏掉 http:// 或 https:// 协议头"
	default:
		return "网络请求异常，请检查本机与订阅地址间的连通性后重试"
	}
}

func sanitizeNetworkErrDetail(err error, rawURL, domain string) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	msg := err.Error()
	if errors.As(err, &ue) && ue.Err != nil {
		msg = ue.Err.Error()
	}
	safeHost := domain
	if safeHost == "" {
		safeHost = "<redacted>"
	}
	if rawURL != "" && strings.Contains(msg, rawURL) {
		msg = strings.ReplaceAll(msg, rawURL, safeHost)
	}
	// Strip any residual URL paths/query tokens inside nested HTTP/TLS/dialer errors
	msg = urlSanitizeRegexp.ReplaceAllStringFunc(msg, func(matched string) string {
		if h := extractDesensitizedDomain(matched); h != "" {
			return h
		}
		return safeHost
	})
	return msg
}

func extractDesensitizedDomain(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func classifyRawErrorString(err error) string {
	if err == nil {
		return ""
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "dns_failed"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "connect_timeout"
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "no such host") || strings.Contains(low, "lookup "):
		return "dns_failed"
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline exceeded"):
		return "connect_timeout"
	case strings.Contains(low, "tls") || strings.Contains(low, "x509") || strings.Contains(low, "certificate") || strings.Contains(low, "handshake") || strings.Contains(low, "unexpected eof"):
		return "tls_failed"
	case strings.Contains(low, "http status"):
		return "http_status"
	case strings.Contains(low, "exceeds 15mb") || strings.Contains(low, "body too large"):
		return "body_too_large"
	case strings.Contains(low, "empty subscription"):
		return "empty_body"
	case strings.Contains(low, "parse") || strings.Contains(low, "no valid") || strings.Contains(low, "unmarshal") || strings.Contains(low, "empty"):
		return "parse_failed"
	default:
		return "network_error"
	}
}

// CreateFastDualStackDialer returns a dial function that prioritizes IPv4 addresses,
// preventing hanging on unreachable IPv6 routes when DNS returns AAAA records (Happy Eyeballs fast fallback).
func CreateFastDualStackDialer() func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:       8 * time.Second,
		KeepAlive:     30 * time.Second,
		FallbackDelay: 150 * time.Millisecond,
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return dialer.DialContext(ctx, network, addr)
		}
		// Resolve IPs and prioritize IPv4 to eliminate timeout delays on unreachable IPv6 routes
		ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
		if err == nil && len(ips) > 0 {
			var v4s []net.IP
			var v6s []net.IP
			for _, ip := range ips {
				if ip.To4() != nil {
					v4s = append(v4s, ip)
				} else {
					v6s = append(v6s, ip)
				}
			}
			sortedIPs := append(v4s, v6s...)
			var lastErr error
			for _, ip := range sortedIPs {
				targetAddr := net.JoinHostPort(ip.String(), port)
				conn, err := dialer.DialContext(ctx, network, targetAddr)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr != nil {
				return nil, lastErr
			}
		}
		return dialer.DialContext(ctx, network, addr)
	}
}

// FetchOptions 控制订阅拉取器的本地代理先验校验与退避策略。
type FetchOptions struct {
	// ProxyReadyCheck 在直连失败后先验核查当前活跃内核与本地混合代理端口是否真实就绪。
	// 若返回 ready=false，Fetch 将直接返回直连错误归因，避免无效阻塞超时。
	ProxyReadyCheck func(ctx context.Context) (proxyURL string, ready bool)
	// UABackoff 定义克制式多 UA 切换间的退避等待时长（默认 650ms）。
	UABackoff time.Duration
}

// Fetcher downloads and synchronizes subscription nodes.
type Fetcher struct {
	client          *http.Client
	proxyReadyCheck func(ctx context.Context) (string, bool)
	uaBackoff       time.Duration
}

// NewFetcher creates a subscription fetcher with high-speed timeout, IPv4-first dialing and TLS configuration.
func NewFetcher() *Fetcher {
	return NewFetcherWithOptions(FetchOptions{})
}

// NewFetcherWithOptions creates a subscription fetcher configured with custom proxy readiness probe and backoff.
func NewFetcherWithOptions(opts FetchOptions) *Fetcher {
	tr := &http.Transport{
		DialContext:     CreateFastDualStackDialer(),
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	backoff := opts.UABackoff
	if backoff <= 0 {
		backoff = defaultUABackoff
	}
	readyCheck := opts.ProxyReadyCheck
	if readyCheck == nil {
		readyCheck = defaultLocalMixedProxyReadyCheck
	}
	return &Fetcher{
		client:          &http.Client{Transport: tr, Timeout: 30 * time.Second},
		proxyReadyCheck: readyCheck,
		uaBackoff:       backoff,
	}
}

func defaultLocalMixedProxyReadyCheck(ctx context.Context) (string, bool) {
	addr := config.ResolveMixedProxyAddr(0)
	if addr == "" {
		return "", false
	}
	d := net.Dialer{Timeout: proxyReadyDialWindow}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", false
	}
	_ = conn.Close()
	return config.ResolveMixedProxyURL(0), true
}

func subscriptionUserAgents() []string {
	singboxVer, _ := config.MetaCoreVersions()
	cleanSB := strings.TrimPrefix(strings.TrimSpace(singboxVer), "v")
	if cleanSB == "" {
		cleanSB = "1.14.10"
	}
	// 克制 3 档生态标准 UA：首选高兼容通用标识，最多回退 2 个备选通用客户端 UA（严禁浏览器 UA 防登录页干扰）
	return []string{
		"clash-verge/v2.2.3",
		fmt.Sprintf("sing-box/%s", cleanSB),
		"ClashMetaForAndroid/2.11.5",
	}
}

// FetchResult contains extracted subscription nodes and quota telemetry.
type FetchResult struct {
	Nodes      []schema.ProxyNode `json:"nodes"`
	Upload     int64              `json:"upload"`
	Download   int64              `json:"download"`
	Total      int64              `json:"total"`
	Expire     int64              `json:"expire"`
	NodeCount  int                `json:"node_count"`
	DurationMs int64              `json:"duration_ms"`
}

// Fetch downloads subscription content from a URL and extracts standard ProxyNodes.
func (f *Fetcher) Fetch(urlStr string) (*FetchResult, error) {
	return f.FetchWithContext(context.Background(), urlStr)
}

// FetchWithContext downloads subscription content with context cancellation, restrained multi-UA fallback,
// explicit auth/rate refusal circuit-breaking, and prior local proxy readiness checks.
func (f *Fetcher) FetchWithContext(ctx context.Context, urlStr string) (*FetchResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	domain := extractDesensitizedDomain(urlStr)
	res, err := f.doFetchWithFallback(ctx, urlStr, f.client)
	if err == nil {
		return res, nil
	}

	var directFE *FetchError
	if errors.As(err, &directFE) {
		// 明确拒收、体积/语法/参数/客户端鉴权限流等场景严禁盲目走代理重拉，立即透传归因
		if directFE.ExplicitRefusal {
			return nil, directFE
		}
		switch directFE.Category {
		case "empty_body", "body_too_large", "invalid_url":
			return nil, directFE
		case "parse_failed":
			// 仅当直连遭遇 HTML 防护挑战（而非纯模板解析失败）且本地代理就绪时，才允许走代理兜底
			if !strings.Contains(strings.ToLower(directFE.Message), "html page") {
				return nil, directFE
			}
		case "http_status":
			if directFE.HTTPStatus == 401 || directFE.HTTPStatus == 404 || directFE.HTTPStatus == 410 || directFE.HTTPStatus == 429 {
				return nil, directFE
			}
		}
	}

	// 先验确认活跃核心与本地 mixed-port 真实监听就绪后再借道，彻底杜绝核心未就绪/冷启动时的无效超时阻塞
	if f.proxyReadyCheck == nil {
		return nil, err
	}
	mixedAddr, ready := f.proxyReadyCheck(ctx)
	if !ready || mixedAddr == "" {
		return nil, err
	}

	proxyURL, pErr := url.Parse(mixedAddr)
	if pErr == nil {
		proxyTr := &http.Transport{
			Proxy:           http.ProxyURL(proxyURL),
			DialContext:     CreateFastDualStackDialer(),
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}
		defer proxyTr.CloseIdleConnections()
		proxyClient := &http.Client{
			Transport: proxyTr,
			Timeout:   20 * time.Second,
		}
		resProxy, errProxy := f.doFetchWithFallback(ctx, urlStr, proxyClient)
		if errProxy == nil {
			return resProxy, nil
		}
		var proxyFE *FetchError
		if errors.As(errProxy, &proxyFE) {
			proxyFE.UsedProxy = true
			if proxyFE.Domain == "" {
				proxyFE.Domain = domain
			}
			lowProxyMsg := strings.ToLower(proxyFE.Message)
			proxyUnavailable := strings.Contains(lowProxyMsg, "connection refused") ||
				strings.Contains(lowProxyMsg, "actively refused") ||
				strings.Contains(lowProxyMsg, "proxyconnect")
			// Keep direct error category if local mixed proxy itself dropped mid-flight
			if directFE != nil && (proxyUnavailable || (directFE.Category == "http_status" && proxyFE.Category == "network_error")) {
				directFE.UsedProxy = true
				return nil, directFE
			}
			return nil, proxyFE
		}
	}

	if directFE != nil {
		return nil, directFE
	}
	return nil, err
}

func (f *Fetcher) doFetch(urlStr string, client *http.Client) (*FetchResult, error) {
	uas := subscriptionUserAgents()
	res, _, err := f.doFetchSingleUA(context.Background(), urlStr, client, uas[0])
	return res, err
}

func (f *Fetcher) doFetchWithFallback(ctx context.Context, urlStr string, client *http.Client) (*FetchResult, error) {
	uas := subscriptionUserAgents()
	var lastErr error
	attempts := 0

	for idx, ua := range uas {
		if ctx.Err() != nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, ctx.Err()
		}
		if idx > 0 {
			backoff := f.uaBackoff
			if backoff <= 0 {
				backoff = defaultUABackoff
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				if lastErr != nil {
					return nil, lastErr
				}
				return nil, ctx.Err()
			case <-timer.C:
			}
		}

		attempts++
		res, allowFallback, err := f.doFetchSingleUA(ctx, urlStr, client, ua)
		if err == nil {
			return res, nil
		}
		lastErr = err
		var fe *FetchError
		if errors.As(err, &fe) {
			fe.AttemptedUAs = attempts
			if fe.ExplicitRefusal {
				return nil, fe
			}
		}
		if !allowFallback {
			return nil, err
		}
	}
	return nil, lastErr
}

func classifyHTTP403Snippet(contentType, retryAfter, snippet string) (explicitAuthRefusal bool, allowUAFallback bool) {
	lowBody := strings.ToLower(strings.TrimSpace(snippet))
	lowCT := strings.ToLower(contentType)

	// 明确限流或含鉴权/Token 拒绝特征一律立即熔断
	if strings.TrimSpace(retryAfter) != "" || strings.Contains(lowCT, "application/json") {
		return true, false
	}
	authDenyKeywords := []string{
		"invalid token", "token expired", "expired", "unauthorized",
		"access denied", "invalid auth", "banned", "disabled", "quota",
	}
	for _, kw := range authDenyKeywords {
		if strings.Contains(lowBody, kw) {
			return true, false
		}
	}
	// 仅在明确提示 UA/客户端不兼容且无鉴权拒绝时允许至多 1 次备选 UA 尝试
	uaHintKeywords := []string{
		"unsupported client", "user-agent", "client not supported",
		"please use clash", "use clash", "unsupported ua",
	}
	for _, kw := range uaHintKeywords {
		if strings.Contains(lowBody, kw) {
			return false, true
		}
	}
	// Cloudflare / WAF HTML 挑战页面非账号鉴权失效，允许停止同通道多余 UA 后转由可用代理回退
	if (strings.Contains(lowBody, "<!doctype") || strings.Contains(lowBody, "<html")) &&
		(strings.Contains(lowBody, "cloudflare") || strings.Contains(lowBody, "cf-browser") || strings.Contains(lowBody, "attention required")) {
		return false, false
	}
	// 其余 403（如空响应体或普通 Forbidden）按明确鉴权拒绝立即熔断
	return true, false
}

func (f *Fetcher) doFetchSingleUA(ctx context.Context, urlStr string, client *http.Client, userAgent string) (*FetchResult, bool, error) {
	startTime := time.Now()
	domain := extractDesensitizedDomain(urlStr)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, urlStr, nil)
	if err != nil {
		return nil, false, &FetchError{
			Category:        "invalid_url",
			Domain:          domain,
			ExplicitRefusal: true,
			Message:         fmt.Sprintf("invalid subscription url: %s", sanitizeNetworkErrDetail(err, urlStr, domain)),
			Err:             err,
		}
	}

	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		cat := classifyRawErrorString(err)
		msg := fmt.Sprintf("network request failed (%s) for host %s: %s", cat, domain, sanitizeNetworkErrDetail(err, urlStr, domain))
		return nil, false, &FetchError{
			Category: cat,
			Domain:   domain,
			Hint:     SuggestFetchHint(cat, 0, msg),
			Message:  msg,
			Err:      err,
		}
	}
	defer netutil.DrainAndCloseBody(resp)

	if resp.StatusCode != http.StatusOK {
		explicitRefusal := false
		allowFallback := false

		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusNotFound, http.StatusGone, http.StatusTooManyRequests:
			explicitRefusal = true
			allowFallback = false
		case http.StatusForbidden:
			peekBuf, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			explicitRefusal, allowFallback = classifyHTTP403Snippet(
				resp.Header.Get("Content-Type"),
				resp.Header.Get("Retry-After"),
				string(peekBuf),
			)
		case http.StatusNotAcceptable, http.StatusUnsupportedMediaType:
			allowFallback = true
		}

		return nil, allowFallback, &FetchError{
			Category:        "http_status",
			Domain:          domain,
			HTTPStatus:      resp.StatusCode,
			ExplicitRefusal: explicitRefusal,
			Hint:            SuggestFetchHint("http_status", resp.StatusCode, ""),
			Message:         fmt.Sprintf("subscription server returned HTTP status %d", resp.StatusCode),
		}
	}

	// Guard against memory explosion with 15MB limit reader (+1 byte overflow sentinel)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubResponseBytes+1))
	if err != nil {
		return nil, false, &FetchError{
			Category: classifyRawErrorString(err),
			Domain:   domain,
			Message:  fmt.Sprintf("failed to read response body for host %s: %s", domain, sanitizeNetworkErrDetail(err, urlStr, domain)),
			Err:      err,
		}
	}
	if len(body) > maxSubResponseBytes {
		return nil, false, &FetchError{
			Category:        "body_too_large",
			Domain:          domain,
			ExplicitRefusal: true,
			Message:         "subscription response exceeds 15MB limit (body_too_large)",
		}
	}

	res := &FetchResult{
		DurationMs: time.Since(startTime).Milliseconds(),
	}

	// Parse subscription userinfo header (e.g. upload=1234; download=5678; total=99999; expire=1700000000)
	userinfo := resp.Header.Get("Subscription-Userinfo")
	if userinfo != "" {
		parts := strings.Split(userinfo, ";")
		for _, part := range parts {
			kv := strings.Split(strings.TrimSpace(part), "=")
			if len(kv) == 2 {
				k := strings.ToLower(kv[0])
				v, _ := strconv.ParseInt(kv[1], 10, 64)
				switch k {
				case "upload":
					res.Upload = v
				case "download":
					res.Download = v
				case "total":
					res.Total = v
				case "expire":
					res.Expire = v
				}
			}
		}
	}

	trimmedBody := strings.TrimSpace(string(body))
	if trimmedBody == "" {
		return nil, true, &FetchError{
			Category: "empty_body",
			Domain:   domain,
			Hint:     SuggestFetchHint("empty_body", 0, ""),
			Message:  "subscription response body is empty (0 valid nodes)",
		}
	}
	lowTrimmed := strings.ToLower(trimmedBody)
	if strings.HasPrefix(lowTrimmed, "<!doctype") || strings.HasPrefix(lowTrimmed, "<html") ||
		(strings.Contains(lowTrimmed, "<html") && strings.Contains(lowTrimmed, "</body>")) {
		return nil, true, &FetchError{
			Category: "parse_failed",
			Domain:   domain,
			Hint:     SuggestFetchHint("html_challenge", 0, ""),
			Message:  "subscription server returned HTML page instead of proxy nodes",
		}
	}

	nodes, err := ParseSubscription(body)
	if err != nil {
		return nil, true, &FetchError{
			Category: "parse_failed",
			Domain:   domain,
			Hint:     SuggestFetchHint("parse_failed", 0, err.Error()),
			Message:  fmt.Sprintf("subscription parse failed: %v", err),
			Err:      err,
		}
	}

	res.Nodes = nodes
	res.NodeCount = len(nodes)
	return res, false, nil
}
