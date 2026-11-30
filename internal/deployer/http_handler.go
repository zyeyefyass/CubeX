package deployer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

// HTTPHandler 封装 `/api/v1/deployer/*` 全套 REST 与 SSE 实时流接口
type HTTPHandler struct {
	orch             *Orchestrator
	guard            *TokenGuard
	standalone       bool
	enforceToken     bool
	consoleAuthCheck func() bool
}

// NewHTTPHandler 创建 Deployer HTTP 网关处理器
// standalone=true 表示通过 `cubexd --mode=deployer` 独立启动；enforceToken=true 时强制校验 TokenGuard
func NewHTTPHandler(orch *Orchestrator, guard *TokenGuard, standalone, enforceToken bool) *HTTPHandler {
	return &HTTPHandler{
		orch:         orch,
		guard:        guard,
		standalone:   standalone,
		enforceToken: enforceToken,
	}
}

// SetConsoleAuthChecker 注入集成模式下控制台访问口令启用状态探针，用于在免密模式下拦截高危远程写入
func (h *HTTPHandler) SetConsoleAuthChecker(fn func() bool) {
	h.consoleAuthCheck = fn
}

func (h *HTTPHandler) isPasswordlessRisk(r *http.Request) bool {
	if h.enforceToken || h.consoleAuthCheck == nil {
		return false
	}
	if h.consoleAuthCheck() {
		return false
	}
	return r == nil || strings.TrimSpace(r.Header.Get("X-CubeX-Confirm-Passwordless")) != "1"
}

// RegisterRoutes 将 `/api/v1/deployer/*` 挂载至标准 http.ServeMux
func (h *HTTPHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/deployer/auth/status", h.handleAuthStatus)
	mux.HandleFunc("/api/v1/deployer/auth/session", h.handleAuthSession)
	mux.HandleFunc("/api/v1/deployer/bootstrap", h.withAuth(h.handleBootstrap))
	mux.HandleFunc("/api/v1/deployer/preflight", h.withAuth(h.handlePreflight))
	mux.HandleFunc("/api/v1/deployer/plan", h.withAuth(h.handlePlan))
	mux.HandleFunc("/api/v1/deployer/doctor", h.withAuth(h.handleDoctor))
	mux.HandleFunc("/api/v1/deployer/jobs", h.withAuth(h.handleJobs))
	mux.HandleFunc("/api/v1/deployer/jobs/current", h.withAuth(h.handleJobCurrent))
	mux.HandleFunc("/api/v1/deployer/jobs/rollback", h.withAuth(h.handleJobRollback))
	mux.HandleFunc("/api/v1/deployer/jobs/stream", h.withAuth(h.handleJobStream))
}

func (h *HTTPHandler) isAuthenticated(r *http.Request) bool {
	if !h.enforceToken || h.guard == nil {
		return true
	}
	return h.guard.AuthenticateRequest(r)
}

func (h *HTTPHandler) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.isAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"ok":            false,
				"auth_required": true,
				"error":         "部署向导受一次性启动令牌保护，请先验证启动令牌",
			})
			return
		}
		next(w, r)
	}
}

func (h *HTTPHandler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	mode := "integrated"
	if h.standalone {
		mode = "standalone"
	}
	passwordlessMode := !h.enforceToken && h.consoleAuthCheck != nil && !h.consoleAuthCheck()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"mode":              mode,
		"auth_required":     h.enforceToken && h.guard != nil,
		"authenticated":     h.isAuthenticated(r),
		"passwordless_mode": passwordlessMode,
	})
}

func (h *HTTPHandler) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if !h.enforceToken || h.guard == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "authenticated": true})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid request body"})
		return
	}
	sid, exp, ok := h.guard.IssueSession(req.Token)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "启动令牌无效或已过期"})
		return
	}
	maxAge := int(time.Until(exp).Seconds())
	if maxAge <= 0 {
		maxAge = 3600
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authenticated": true,
		"expires_at":    exp.Format(time.RFC3339),
	})
}

func (h *HTTPHandler) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	info := h.orch.Bootstrap()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"data": info,
	})
}

func (h *HTTPHandler) handlePreflight(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var spec TargetSpec
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid target payload"})
		return
	}
	if !spec.Platform.IsValid() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported platform"})
		return
	}
	report, err := h.orch.RunPreflight(r.Context(), spec)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrJobAlreadyRunning) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": report})
}

func (h *HTTPHandler) handlePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var spec TargetSpec
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid target payload"})
		return
	}
	if !spec.Platform.IsValid() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported platform"})
		return
	}
	plan, err := h.orch.BuildPlan(r.Context(), spec)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrJobAlreadyRunning) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "plan": plan})
}

func (h *HTTPHandler) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	boot := h.orch.Bootstrap()
	rep := diagnostics.RunDoctorCardWithWorkDir(
		r.Context(),
		boot.LocalIP,
		config.DefaultPort,
		netenv.DefaultFakeIPCIDR,
		boot.StorageLayout.WorkDir,
	)
	safeRep := rep.DesensitizedCopy()
	md := rep.GenerateDesensitizedCard(boot.Version, "dual-engine")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"report":   safeRep,
		"markdown": md,
	})
}

func (h *HTTPHandler) handleJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if h.isPasswordlessRisk(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":                 false,
			"passwordless_guard": true,
			"error":              "当前控制台处于免密模式，远程部署属于高危写入操作；请先在控制台设置访问口令，或确认高危放行",
		})
		return
	}
	var req struct {
		Target TargetSpec  `json:"target"`
		Plan   *DeployPlan `json:"plan,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid job request"})
		return
	}
	if !req.Target.Platform.IsValid() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unsupported platform"})
		return
	}
	snap, err := h.orch.StartJob(req.Target, req.Plan)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrJobAlreadyRunning) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": snap})
}

func (h *HTTPHandler) handleJobCurrent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"phase": h.orch.Phase(),
		"job":   h.orch.CurrentJob(),
	})
}

func (h *HTTPHandler) handleJobRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if h.isPasswordlessRisk(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":                 false,
			"passwordless_guard": true,
			"error":              "当前控制台处于免密模式，远程回滚属于高危写入操作；请先在控制台设置访问口令，或确认高危放行",
		})
		return
	}
	var req struct {
		JobID  string     `json:"job_id"`
		Target TargetSpec `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid rollback payload"})
		return
	}
	snap, err := h.orch.StartRollback(req.JobID, req.Target)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrJobNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, ErrJobAlreadyRunning) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "job": snap})
}

func (h *HTTPHandler) handleJobStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "streaming unsupported"})
		return
	}

	jobID := strings.TrimSpace(r.URL.Query().Get("job_id"))
	var afterSeq uint64
	if rawLast := strings.TrimSpace(r.Header.Get("Last-Event-ID")); rawLast != "" {
		if n, err := strconv.ParseUint(rawLast, 10, 64); err == nil {
			afterSeq = n
		}
	} else if rawQuery := strings.TrimSpace(r.URL.Query().Get("after_seq")); rawQuery != "" {
		if n, err := strconv.ParseUint(rawQuery, 10, 64); err == nil {
			afterSeq = n
		}
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, backlog, unsubscribe := h.orch.Events().Subscribe(jobID, afterSeq)
	defer unsubscribe()

	writeSSE := func(ev Event) error {
		b, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		_, wErr := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.SeqID, ev.Type, string(b))
		if wErr != nil {
			return wErr
		}
		flusher.Flush()
		return nil
	}

	// 发送连接握手注释与断线补发事件
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	for _, ev := range backlog {
		if writeSSE(ev) != nil {
			return
		}
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if writeSSE(ev) != nil {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
