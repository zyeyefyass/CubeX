package sub

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	portableTokenBytes        = 32
	portableMaxTrackedIPs     = 1024
	portableMaxConsecFailures = 5
	portableFailureWindow     = 10 * time.Minute
	portableBaseCooldown      = 5 * time.Minute
	portableMaxCooldown       = 15 * time.Minute
)

// PortableExportConfig 存储随身同源导出开关与随机高熵令牌。
type PortableExportConfig struct {
	Enabled   bool      `json:"enabled"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
	RotatedAt time.Time `json:"rotated_at"`
}

// RateLimitDecision 描述单次随身导出请求鉴权与限流判定结果。
type RateLimitDecision struct {
	Allowed       bool
	StatusCode    int
	RetryAfterSec int
	Reason        string
}

type failRecord struct {
	count       int
	firstFail   time.Time
	lastSeen    time.Time
	lockedUntil time.Time
	lockRounds  int
}

// PortableAuthGuard 管理随身导出持久化 Token 及防爆破滑窗冷却限流器。
type PortableAuthGuard struct {
	mu       sync.Mutex
	filePath string
	cfg      PortableExportConfig
	attempts map[string]*failRecord
}

// NewPortableAuthGuard 创建并加载持久化随机令牌管理器（workDir 为空时退回纯内存高熵令牌）。
func NewPortableAuthGuard(workDir string) *PortableAuthGuard {
	g := &PortableAuthGuard{
		attempts: make(map[string]*failRecord, 64),
	}
	if strings.TrimSpace(workDir) != "" {
		g.filePath = filepath.Join(workDir, "data", "portable_export.json")
	}
	g.loadOrInit()
	return g
}

func generateCompactHighEntropyToken() (string, error) {
	buf := make([]byte, portableTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (g *PortableAuthGuard) loadOrInit() {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.filePath != "" {
		if raw, err := os.ReadFile(g.filePath); err == nil {
			var loaded PortableExportConfig
			if json.Unmarshal(raw, &loaded) == nil && strings.TrimSpace(loaded.Token) != "" {
				g.cfg = loaded
				return
			}
		}
	}

	tok, err := generateCompactHighEntropyToken()
	if err != nil {
		tok = fmt.Sprintf("cbx_%d", time.Now().UnixNano())
	}
	now := time.Now().UTC()
	g.cfg = PortableExportConfig{
		Enabled:   true,
		Token:     tok,
		CreatedAt: now,
		RotatedAt: now,
	}
	_ = g.saveLocked()
}

func (g *PortableAuthGuard) saveLocked() error {
	if g.filePath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(g.filePath), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(g.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := g.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, g.filePath)
}

// Snapshot 返回当前随身导出配置副本。
func (g *PortableAuthGuard) Snapshot() PortableExportConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// RotateToken 轮换随身导出高熵随机 Token 并立即作废旧令牌、清空历史失败计数。
func (g *PortableAuthGuard) RotateToken() (PortableExportConfig, error) {
	tok, err := generateCompactHighEntropyToken()
	if err != nil {
		return PortableExportConfig{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now().UTC()
	if g.cfg.CreatedAt.IsZero() {
		g.cfg.CreatedAt = now
	}
	g.cfg.Token = tok
	g.cfg.RotatedAt = now
	g.attempts = make(map[string]*failRecord, 64)
	if err := g.saveLocked(); err != nil {
		return PortableExportConfig{}, err
	}
	return g.cfg, nil
}

// SetEnabled 启用或停用随身导出总开关。
func (g *PortableAuthGuard) SetEnabled(enabled bool) (PortableExportConfig, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.Enabled = enabled
	if err := g.saveLocked(); err != nil {
		return PortableExportConfig{}, err
	}
	return g.cfg, nil
}

func isTrustedProxyAddr(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

// extractClientIPForRateLimit 提取来源 IP；仅当直连来源为本地/私网受信任反代时才解析转发头，防止公网伪造 X-Forwarded-For 绕过限流。
func extractClientIPForRateLimit(r *http.Request) string {
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	if !isTrustedProxyAddr(r.RemoteAddr) {
		if host == "" {
			return "unknown"
		}
		return host
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		// 从右向左跳过受信任反代，定位首个公网客户真实源 IP
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if cand == "" {
				continue
			}
			if ip := net.ParseIP(cand); ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() {
				return cand
			}
		}
		if first := strings.TrimSpace(parts[0]); first != "" && net.ParseIP(first) != nil {
			return first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" && net.ParseIP(xri) != nil {
		return xri
	}
	if host == "" {
		return "unknown"
	}
	return host
}

func extractBearerOrQueryToken(r *http.Request) string {
	if q := strings.TrimSpace(r.URL.Query().Get("token")); q != "" {
		return q
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}

// VerifyRequest 使用常量时间比较与防爆破有界滑窗校验随身导出请求（严格不在日志输出任何明文 Token）。
func (g *PortableAuthGuard) VerifyRequest(r *http.Request) RateLimitDecision {
	return g.verifyWithClock(r, time.Now())
}

func (g *PortableAuthGuard) verifyWithClock(r *http.Request, now time.Time) RateLimitDecision {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.cfg.Enabled {
		return RateLimitDecision{
			Allowed:    false,
			StatusCode: http.StatusForbidden,
			Reason:     "随身同源配置导出已在控制台停用",
		}
	}

	clientIP := extractClientIPForRateLimit(r)
	if rec, ok := g.attempts[clientIP]; ok {
		if now.Before(rec.lockedUntil) {
			retrySec := int(rec.lockedUntil.Sub(now).Seconds()) + 1
			if retrySec < 1 {
				retrySec = 1
			}
			return RateLimitDecision{
				Allowed:       false,
				StatusCode:    http.StatusTooManyRequests,
				RetryAfterSec: retrySec,
				Reason:        fmt.Sprintf("令牌验证连续失败次数过多，已触发冷却保护（请 %d 秒后重试）", retrySec),
			}
		}
	}

	provided := extractBearerOrQueryToken(r)
	stored := g.cfg.Token
	if provided != "" && stored != "" {
		hGot := sha256.Sum256([]byte(provided))
		hExp := sha256.Sum256([]byte(stored))
		if subtle.ConstantTimeCompare(hGot[:], hExp[:]) == 1 {
			delete(g.attempts, clientIP)
			return RateLimitDecision{
				Allowed:    true,
				StatusCode: http.StatusOK,
			}
		}
	}

	// 记录失败次数并严格保证追踪表上限 <= portableMaxTrackedIPs
	rec, exists := g.attempts[clientIP]
	if !exists {
		if len(g.attempts) >= portableMaxTrackedIPs {
			for k, v := range g.attempts {
				if now.After(v.lockedUntil) && now.Sub(v.lastSeen) > portableFailureWindow {
					delete(g.attempts, k)
				}
			}
			for len(g.attempts) >= portableMaxTrackedIPs {
				var oldestK string
				var oldestT time.Time
				first := true
				for k, v := range g.attempts {
					if first || v.lastSeen.Before(oldestT) {
						first = false
						oldestK = k
						oldestT = v.lastSeen
					}
				}
				if oldestK == "" {
					break
				}
				delete(g.attempts, oldestK)
			}
		}
		rec = &failRecord{firstFail: now}
		g.attempts[clientIP] = rec
	} else if now.Sub(rec.firstFail) > portableFailureWindow && now.After(rec.lockedUntil) {
		rec.count = 0
		rec.firstFail = now
	}

	rec.count++
	rec.lastSeen = now
	if rec.count >= portableMaxConsecFailures {
		shift := rec.lockRounds
		if shift > 2 {
			shift = 2
		}
		cooldown := portableBaseCooldown * time.Duration(1<<shift)
		if cooldown > portableMaxCooldown {
			cooldown = portableMaxCooldown
		}
		rec.lockedUntil = now.Add(cooldown)
		rec.lockRounds++
		rec.count = 0
		retrySec := int(cooldown.Seconds())
		log.Printf("[PortableAuth] 客户端 IP=%s 连续 %d 次随身令牌错误，已触发 %ds 防爆破冷却", clientIP, portableMaxConsecFailures, retrySec)
		return RateLimitDecision{
			Allowed:       false,
			StatusCode:    http.StatusTooManyRequests,
			RetryAfterSec: retrySec,
			Reason:        fmt.Sprintf("令牌验证连续失败已触发冷却锁定（请 %d 秒后重试）", retrySec),
		}
	}

	if provided == "" {
		return RateLimitDecision{
			Allowed:    false,
			StatusCode: http.StatusUnauthorized,
			Reason:     "缺少随身配置导出令牌 (token)",
		}
	}
	return RateLimitDecision{
		Allowed:    false,
		StatusCode: http.StatusForbidden,
		Reason:     "随身配置导出令牌无效或已轮换作废",
	}
}

// TrackedFailureCount 返回当前限流器内存记录条目数（用于单测验证容量硬上限）。
func (g *PortableAuthGuard) TrackedFailureCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.attempts)
}

// ResolveRequestSchemeAndHost 提取本次请求的外部访问协议与清洗后的 Host。
func ResolveRequestSchemeAndHost(r *http.Request) (scheme string, host string) {
	scheme = "http"
	if r.TLS != nil {
		scheme = "https"
	} else if isTrustedProxyAddr(r.RemoteAddr) {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); strings.EqualFold(proto, "https") {
			scheme = "https"
		}
	}
	h := strings.TrimSpace(r.Host)
	if strings.ContainsAny(h, "\r\n<>\"'\\ ") {
		h = ""
	}
	return scheme, h
}

// IsNonLANPlainHTTPRequest 判断当前请求是否经由非局域网公网域名/公网 IP 的明文 HTTP 访问。
func IsNonLANPlainHTTPRequest(r *http.Request) bool {
	scheme, rawHost := ResolveRequestSchemeAndHost(r)
	if scheme == "https" || rawHost == "" {
		return false
	}
	host := rawHost
	if h, _, err := net.SplitHostPort(rawHost); err == nil && h != "" {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), "]"), "[")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".lan") || strings.HasSuffix(host, ".internal") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return false
		}
		return true
	}
	// 非常规单标签内网名之外的完整域名（如公网 DDNS）走明文 HTTP 即高危提醒
	return strings.Contains(host, ".")
}
