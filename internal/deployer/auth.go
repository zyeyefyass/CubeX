package deployer

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	SessionCookieName = "cubex_deployer_sid"
	defaultSessionTTL = 12 * time.Hour
)

// TokenGuard 为独立 Deployer 模式提供一次性高熵启动令牌与 HttpOnly 会话 Cookie 鉴权
type TokenGuard struct {
	mu           sync.RWMutex
	bootToken    string
	sessions     map[string]time.Time
	sessionTTL   time.Duration
}

// NewTokenGuard 创建高熵鉴权守卫；若 presetToken 为空则使用 crypto/rand 生成 64 位十六进制令牌
func NewTokenGuard(presetToken string) (*TokenGuard, error) {
	tok := strings.TrimSpace(presetToken)
	if tok == "" {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		tok = hex.EncodeToString(raw)
	}
	return &TokenGuard{
		bootToken:  tok,
		sessions:   make(map[string]time.Time),
		sessionTTL: defaultSessionTTL,
	}, nil
}

// BootToken 返回启动令牌（仅用于守护进程本地控制台打印引导链接，绝不通过未鉴权 API 暴露）
func (g *TokenGuard) BootToken() string {
	return g.bootToken
}

// VerifyBootToken 使用常量时间比对校验一次性启动令牌
func (g *TokenGuard) VerifyBootToken(candidate string) bool {
	cand := strings.TrimSpace(candidate)
	if len(cand) == 0 || len(cand) != len(g.bootToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cand), []byte(g.bootToken)) == 1
}

// IssueSession 校验启动令牌后签发短期随机 Session ID，供浏览器 SSE EventSource 免 URL 暴露鉴权
func (g *TokenGuard) IssueSession(candidate string) (string, time.Time, bool) {
	if !g.VerifyBootToken(candidate) {
		return "", time.Time{}, false
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, false
	}
	sid := hex.EncodeToString(raw)
	exp := time.Now().UTC().Add(g.sessionTTL)

	g.mu.Lock()
	g.pruneExpiredLocked(time.Now().UTC())
	g.sessions[sid] = exp
	g.mu.Unlock()
	return sid, exp, true
}

// AuthenticateRequest 校验 HTTP 请求中的 Authorization Bearer 或 HttpOnly Session Cookie
func (g *TokenGuard) AuthenticateRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		bearer := strings.TrimSpace(authHeader[7:])
		if g.VerifyBootToken(bearer) || g.verifySessionID(bearer) {
			return true
		}
	}
	if tok := strings.TrimSpace(r.Header.Get("X-Deployer-Token")); tok != "" {
		if g.VerifyBootToken(tok) {
			return true
		}
	}
	if c, err := r.Cookie(SessionCookieName); err == nil && c != nil {
		if g.verifySessionID(c.Value) {
			return true
		}
	}
	return false
}

func (g *TokenGuard) verifySessionID(sid string) bool {
	sid = strings.TrimSpace(sid)
	if sid == "" {
		return false
	}
	now := time.Now().UTC()
	g.mu.RLock()
	exp, ok := g.sessions[sid]
	g.mu.RUnlock()
	if !ok {
		return false
	}
	if now.After(exp) {
		g.mu.Lock()
		delete(g.sessions, sid)
		g.mu.Unlock()
		return false
	}
	return true
}

func (g *TokenGuard) pruneExpiredLocked(now time.Time) {
	for k, exp := range g.sessions {
		if now.After(exp) {
			delete(g.sessions, k)
		}
	}
}
