package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	EventSubUpdateFailed    = "sub_update_failed"
	EventRegionFailover     = "region_failover"
	EventDiskCleanup        = "disk_cleanup"
	EventCoreCrashRecovered = "core_crash_recovered"
	EventTest               = "test"

	DefaultCooldownMinutes = 15
	MaxHistoryRecords      = 20
	MaxResponseReadBytes   = 4096
	RequestTimeout         = 5 * time.Second
	TestCooldown           = 3 * time.Second
	AsyncQueueSize         = 32
	MaskedSecret           = "******"
)

// EventFlags controls per-event delivery switches.
type EventFlags struct {
	SubUpdateFailed    bool `json:"sub_update_failed"`
	RegionFailover     bool `json:"region_failover"`
	DiskCleanup        bool `json:"disk_cleanup"`
	CoreCrashRecovered bool `json:"core_crash_recovered"`
}

func DefaultEventFlags() EventFlags {
	return EventFlags{
		SubUpdateFailed:    true,
		RegionFailover:     true,
		DiskCleanup:        true,
		CoreCrashRecovered: true,
	}
}

// Config is persisted to data/webhook.json.
type Config struct {
	Enabled         bool       `json:"enabled"`
	URL             string     `json:"url"`
	Secret          string     `json:"secret,omitempty"`
	CooldownMinutes int        `json:"cooldown_minutes"`
	Events          EventFlags `json:"events"`
}

// SaveRequest accepts UI updates without clobbering existing secrets when blank/masked.
type SaveRequest struct {
	Enabled         bool       `json:"enabled"`
	URL             string     `json:"url"`
	Secret          string     `json:"secret"`
	ClearSecret     bool       `json:"clear_secret,omitempty"`
	CooldownMinutes int        `json:"cooldown_minutes"`
	Events          EventFlags `json:"events"`
}

// MaskedConfig is returned by GET /api/v1/system/webhook.
type MaskedConfig struct {
	Enabled         bool       `json:"enabled"`
	URL             string     `json:"url"`
	Secret          string     `json:"secret"`
	HasSecret       bool       `json:"has_secret"`
	CooldownMinutes int        `json:"cooldown_minutes"`
	Events          EventFlags `json:"events"`
}

// Record captures one delivery outcome in the local ring buffer.
type Record struct {
	Timestamp  string `json:"timestamp"`
	Event      string `json:"event"`
	Title      string `json:"title"`
	Success    bool   `json:"success"`
	HTTPStatus int    `json:"http_status"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

// Payload is the generic JSON POST body sent to the user-configured Webhook URL.
type Payload struct {
	Event     string `json:"event"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Version   string `json:"version"`
	HostIP    string `json:"host_ip"`
	Timestamp string `json:"timestamp"`
}

var (
	prefixUnspecifiedV4 = netip.MustParsePrefix("0.0.0.0/8")
	prefixUnspecifiedV6 = netip.MustParsePrefix("::/128")
	prefixLinkLocalV4   = netip.MustParsePrefix("169.254.0.0/16")
	prefixLinkLocalV6   = netip.MustParsePrefix("fe80::/10")
)

// IsBlockedIP blocks unspecified, link-local (including cloud metadata 169.254.169.254),
// and multicast addresses while permitting LAN private IPs and loopback for self-hosted receivers.
func IsBlockedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	a := addr.Unmap()
	if prefixUnspecifiedV4.Contains(a) || prefixUnspecifiedV6.Contains(a) {
		return true
	}
	if prefixLinkLocalV4.Contains(a) || prefixLinkLocalV6.Contains(a) {
		return true
	}
	if a.IsMulticast() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() {
		return true
	}
	return false
}

// ValidateWebhookURL validates scheme and rejects blocked literal IPs.
func ValidateWebhookURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return errors.New("Webhook URL 不能为空")
	}
	if len(s) > 1024 {
		return errors.New("Webhook URL 长度超过 1024 字符限制")
	}
	u, err := url.Parse(s)
	if err != nil {
		return fmt.Errorf("Webhook URL 格式无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("Webhook URL 仅支持 http:// 或 https:// 协议")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return errors.New("Webhook URL 缺少有效主机名或 IP")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if IsBlockedIP(addr) {
			return fmt.Errorf("出于安全考虑，禁止推送到受限地址 (%s)", addr.String())
		}
	}
	return nil
}

// SignPayloadHMAC computes `sha256=<hex>` for optional X-CubeX-Signature-256 verification.
func SignPayloadHMAC(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func defaultConfig() Config {
	return Config{
		Enabled:         false,
		CooldownMinutes: DefaultCooldownMinutes,
		Events:          DefaultEventFlags(),
	}
}

func normalizeConfig(c *Config) {
	if c.CooldownMinutes <= 0 {
		c.CooldownMinutes = DefaultCooldownMinutes
	}
	if c.CooldownMinutes > 1440 {
		c.CooldownMinutes = 1440
	}
}

type queuedEvent struct {
	event  string
	title  string
	detail string
}

// Manager manages config persistence, cooldowns, non-blocking async dispatch, and history.
type Manager struct {
	configPath string
	version    string
	hostIPFn   func() string

	mu          sync.RWMutex
	cfg         Config
	history     []Record
	lastSentAt  map[string]time.Time
	lastTestAt  time.Time
	client      *http.Client
	queue       chan queuedEvent
	stopOnce    sync.Once
	stopCh      chan struct{}
	workerStart sync.Once
}

// NewManager creates a generic Webhook manager backed by <dataDir>/webhook.json.
func NewManager(dataDir, version string, hostIPFn func() string) *Manager {
	cfgPath := ""
	if strings.TrimSpace(dataDir) != "" {
		cfgPath = filepath.Join(dataDir, "webhook.json")
	}
	m := &Manager{
		configPath: cfgPath,
		version:    version,
		hostIPFn:   hostIPFn,
		cfg:        defaultConfig(),
		lastSentAt: make(map[string]time.Time),
		queue:      make(chan queuedEvent, AsyncQueueSize),
		stopCh:     make(chan struct{}),
		client:     newSafeHTTPClient(),
	}
	m.Reload()
	return m
}

func newSafeHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 15 * time.Second}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			// Re-verify resolved IPs right before dialing to block DNS rebinding to metadata/unspecified IPs.
			if literal, pErr := netip.ParseAddr(host); pErr == nil {
				if IsBlockedIP(literal) {
					return nil, fmt.Errorf("blocked webhook target IP: %s", literal.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(literal.String(), port))
			}
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				if err == nil {
					err = errors.New("DNS resolved no IP")
				}
				return nil, fmt.Errorf("resolve webhook host %s failed: %w", host, err)
			}
			var safeIP netip.Addr
			for _, ip := range ips {
				if !IsBlockedIP(ip) {
					safeIP = ip
					break
				}
			}
			if !safeIP.IsValid() {
				return nil, fmt.Errorf("all resolved IPs for webhook host %s are blocked", host)
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(safeIP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   RequestTimeout,
		Transport: tr,
		// Strictly reject HTTP 3xx redirects so receivers cannot bounce requests to 169.254.169.254.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Start launches the single background worker goroutine for async non-blocking delivery.
func (m *Manager) Start() {
	if m == nil {
		return
	}
	m.workerStart.Do(func() {
		go func() {
			for {
				select {
				case <-m.stopCh:
					return
				case item := <-m.queue:
					_, _ = m.deliverNow(context.Background(), item.event, item.title, item.detail, false)
				}
			}
		}()
	})
}

// Stop terminates the background worker gracefully.
func (m *Manager) Stop() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
}

// Reload loads webhook.json from disk if present.
func (m *Manager) Reload() {
	if m == nil || m.configPath == "" {
		return
	}
	raw, err := os.ReadFile(m.configPath)
	if err != nil {
		return
	}
	var loaded Config
	if err := json.Unmarshal(raw, &loaded); err != nil {
		log.Printf("⚠️ [Webhook] 读取配置文件失败: %v", err)
		return
	}
	normalizeConfig(&loaded)
	if loaded.URL != "" {
		if err := ValidateWebhookURL(loaded.URL); err != nil {
			log.Printf("⚠️ [Webhook] 配置 URL 未通过安全校验，已自动停用: %v", err)
			loaded.Enabled = false
		}
	}
	m.mu.Lock()
	m.cfg = loaded
	m.mu.Unlock()
}

// GetMaskedConfig returns masked settings safe for API responses.
func (m *Manager) GetMaskedConfig() MaskedConfig {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()
	hasSec := cfg.Secret != ""
	sec := ""
	if hasSec {
		sec = MaskedSecret
	}
	return MaskedConfig{
		Enabled:         cfg.Enabled,
		URL:             cfg.URL,
		Secret:          sec,
		HasSecret:       hasSec,
		CooldownMinutes: cfg.CooldownMinutes,
		Events:          cfg.Events,
	}
}

// GetHistory returns recent delivery records (newest first).
func (m *Manager) GetHistory() []Record {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Record, len(m.history))
	copy(out, m.history)
	return out
}

// SaveConfig validates and persists updated settings while preserving existing secrets when blank or masked.
func (m *Manager) SaveConfig(req SaveRequest) (MaskedConfig, error) {
	trimmedURL := strings.TrimSpace(req.URL)
	if req.Enabled || trimmedURL != "" {
		if err := ValidateWebhookURL(trimmedURL); err != nil {
			return MaskedConfig{}, err
		}
	}
	if req.CooldownMinutes <= 0 {
		req.CooldownMinutes = DefaultCooldownMinutes
	}
	if req.CooldownMinutes > 1440 {
		return MaskedConfig{}, errors.New("冷却时间须在 1 到 1440 分钟之间")
	}

	m.mu.Lock()
	nextSecret := m.cfg.Secret
	if req.ClearSecret {
		nextSecret = ""
	} else {
		inSec := strings.TrimSpace(req.Secret)
		if inSec != "" && inSec != MaskedSecret {
			nextSecret = inSec
		}
	}
	next := Config{
		Enabled:         req.Enabled,
		URL:             trimmedURL,
		Secret:          nextSecret,
		CooldownMinutes: req.CooldownMinutes,
		Events:          req.Events,
	}
	normalizeConfig(&next)

	if m.configPath != "" {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			m.mu.Unlock()
			return MaskedConfig{}, fmt.Errorf("序列化 Webhook 配置失败: %w", err)
		}
		if err := schema.WriteFileAtomicSecure(m.configPath, data); err != nil {
			m.mu.Unlock()
			return MaskedConfig{}, fmt.Errorf("保存 Webhook 配置失败: %w", err)
		}
	}
	m.cfg = next
	m.mu.Unlock()
	return m.GetMaskedConfig(), nil
}

func (c Config) eventEnabled(event string) bool {
	switch event {
	case EventSubUpdateFailed:
		return c.Events.SubUpdateFailed
	case EventRegionFailover:
		return c.Events.RegionFailover
	case EventDiskCleanup:
		return c.Events.DiskCleanup
	case EventCoreCrashRecovered:
		return c.Events.CoreCrashRecovered
	case EventTest:
		return true
	default:
		return false
	}
}

// EmitAsync enqueues a webhook notification without ever blocking hot paths.
func (m *Manager) EmitAsync(event, title, detail string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	enabled := m.cfg.Enabled && m.cfg.URL != "" && m.cfg.eventEnabled(event)
	m.mu.RUnlock()
	if !enabled {
		return false
	}
	m.Start()
	select {
	case m.queue <- queuedEvent{event: event, title: title, detail: detail}:
		return true
	default:
		log.Printf("⚠️ [Webhook] 异步队列已满，已丢弃事件 %s 以免阻塞业务热路径", event)
		return false
	}
}

// SendTest sends a synchronous test notification with short anti-spam cooldown.
func (m *Manager) SendTest(ctx context.Context) (Record, error) {
	m.mu.Lock()
	if m.cfg.URL == "" {
		m.mu.Unlock()
		return Record{}, errors.New("请先填写并保存有效的 Webhook URL")
	}
	if !m.lastTestAt.IsZero() && time.Since(m.lastTestAt) < TestCooldown {
		wait := int(TestCooldown.Seconds() - time.Since(m.lastTestAt).Seconds())
		if wait < 1 {
			wait = 1
		}
		m.mu.Unlock()
		return Record{}, fmt.Errorf("发送过于频繁，请 %d 秒后再试", wait)
	}
	m.lastTestAt = time.Now()
	m.mu.Unlock()

	rec, err := m.deliverNow(ctx, EventTest, "CubeX Webhook 连通性测试", "这是一条来自 CubeX 本地控制台的通用 Webhook 测试消息。", true)
	return rec, err
}

func (m *Manager) recordResult(rec Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.history = append([]Record{rec}, m.history...)
	if len(m.history) > MaxHistoryRecords {
		m.history = m.history[:MaxHistoryRecords]
	}
}

func (m *Manager) deliverNow(ctx context.Context, event, title, detail string, bypassEnabled bool) (Record, error) {
	m.mu.Lock()
	cfg := m.cfg
	if !bypassEnabled {
		if !cfg.Enabled || cfg.URL == "" || !cfg.eventEnabled(event) {
			m.mu.Unlock()
			return Record{}, nil
		}
		cooldown := time.Duration(cfg.CooldownMinutes) * time.Minute
		if last, ok := m.lastSentAt[event]; ok && time.Since(last) < cooldown {
			m.mu.Unlock()
			return Record{}, nil
		}
		m.lastSentAt[event] = time.Now()
	}
	m.mu.Unlock()

	if err := ValidateWebhookURL(cfg.URL); err != nil {
		rec := Record{
			Timestamp: time.Now().Format(time.RFC3339),
			Event:     event,
			Title:     title,
			Success:   false,
			Error:     err.Error(),
		}
		m.recordResult(rec)
		return rec, err
	}

	hostIP := ""
	if m.hostIPFn != nil {
		hostIP = strings.TrimSpace(m.hostIPFn())
	}
	payload := Payload{
		Event:     event,
		Title:     title,
		Detail:    detail,
		Version:   m.version,
		HostIP:    hostIP,
		Timestamp: time.Now().Format(time.RFC3339),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Record{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		rec := Record{
			Timestamp: time.Now().Format(time.RFC3339),
			Event:     event,
			Title:     title,
			Success:   false,
			Error:     err.Error(),
		}
		m.recordResult(rec)
		return rec, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "CubeX-Webhook/1.0")
	if cfg.Secret != "" {
		req.Header.Set("X-CubeX-Signature-256", SignPayloadHMAC(cfg.Secret, body))
	}

	start := time.Now()
	resp, err := m.client.Do(req)
	elapsedMs := time.Since(start).Milliseconds()

	rec := Record{
		Timestamp:  time.Now().Format(time.RFC3339),
		Event:      event,
		Title:      title,
		DurationMs: elapsedMs,
	}
	if err != nil {
		rec.Success = false
		rec.Error = err.Error()
		m.recordResult(rec)
		return rec, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseReadBytes))
	rec.HTTPStatus = resp.StatusCode
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		rec.Success = false
		rec.Error = fmt.Sprintf("禁止重定向跳转 (HTTP %d)", resp.StatusCode)
		m.recordResult(rec)
		return rec, errors.New(rec.Error)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		rec.Success = true
		m.recordResult(rec)
		return rec, nil
	}
	rec.Success = false
	rec.Error = fmt.Sprintf("远端返回 HTTP %d", resp.StatusCode)
	m.recordResult(rec)
	return rec, errors.New(rec.Error)
}
