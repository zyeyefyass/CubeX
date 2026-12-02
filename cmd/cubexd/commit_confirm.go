package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

// DefaultCommitConfirmTTL 20 秒防失联确认窗口（兼容软路由 / OpenWrt 网络重载耗时）
const DefaultCommitConfirmTTL = 20 * time.Second

// CommitConfirmState 防失联自动回滚状态机
type CommitConfirmState string

const (
	CommitStateIdle           CommitConfirmState = "idle"
	CommitStatePendingConfirm CommitConfirmState = "pending_confirm"
	CommitStateConfirmed      CommitConfirmState = "confirmed"
	CommitStateRollingBack    CommitConfirmState = "rolling_back"
	CommitStateRolledBack     CommitConfirmState = "rolled_back"
)

// CommitConfirmTx 持久化落盘的待确认高危事务快照，防 cubexd 进程重启后失忆无法回滚
type CommitConfirmTx struct {
	TxID                 string             `json:"tx_id"`
	Action               string             `json:"action"`
	State                CommitConfirmState `json:"state"`
	StartedAt            time.Time          `json:"started_at"`
	ExpiresAt            time.Time          `json:"expires_at"`
	TTLSeconds           int                `json:"ttl_seconds"`
	UndoKind             string             `json:"undo_kind,omitempty"` // ir_only | host_firewall | ros_bypass | host_bypass
	TargetIP             string             `json:"target_ip,omitempty"`
	IRSnapshotJSON       json.RawMessage    `json:"ir_snapshot_json,omitempty"`
	IptablesSnapshotPath string             `json:"iptables_snapshot_path,omitempty"`
	LastError            string             `json:"last_error,omitempty"`
	Message              string             `json:"message,omitempty"`
	UpdatedAt            time.Time          `json:"updated_at"`
}

// CommitConfirmStatus 返回给前端横幅与监控轮询的安全状态视图
type CommitConfirmStatus struct {
	State               CommitConfirmState `json:"state"`
	TxID                string             `json:"tx_id,omitempty"`
	Action              string             `json:"action,omitempty"`
	TTLSeconds          int                `json:"ttl_seconds,omitempty"`
	RemainingSeconds    int                `json:"remaining_seconds"`
	ExpiresAt           string             `json:"expires_at,omitempty"`
	GatewayHealthy      bool               `json:"gateway_healthy"`
	HealthDetail        string             `json:"health_detail,omitempty"`
	AutoConfirmEligible bool               `json:"auto_confirm_eligible"`
	LastError           string             `json:"last_error,omitempty"`
	Message             string             `json:"message,omitempty"`
}

// CommitConfirmManager 管理高危网络变更的 20 秒防失联确认与自动回滚生命周期
type CommitConfirmManager struct {
	mu          sync.Mutex
	storePath   string
	backupDir   string
	tx          CommitConfirmTx
	timer       *time.Timer
	onRollback  func(tx CommitConfirmTx) error
	healthCheck func() (bool, string)
	closed      bool
}

// NewCommitConfirmManager 初始化防失联状态机并从 store/data/commit_confirm.json 恢复未决事务
func NewCommitConfirmManager(workDir string, onRollback func(tx CommitConfirmTx) error, healthCheck func() (bool, string)) *CommitConfirmManager {
	layout := config.ResolveStorageLayout(workDir)
	m := &CommitConfirmManager{
		storePath:   filepath.Join(layout.DataDir, "commit_confirm.json"),
		backupDir:   filepath.Join(layout.DataDir, "backups", "commit_confirm"),
		tx:          CommitConfirmTx{State: CommitStateIdle},
		onRollback:  onRollback,
		healthCheck: healthCheck,
	}
	if m.healthCheck == nil {
		m.healthCheck = defaultCommitHealthCheck
	}
	m.restorePersistedState()
	return m
}

func defaultCommitHealthCheck() (bool, string) {
	topo := netenv.DetectHostTopology("", "")
	if runtime.GOOS == "linux" {
		if topo.GatewayIP == "" {
			return false, "未检测到宿主机默认路由网关"
		}
		// 快速探活本地 DNS :53 或默认网关连通性
		c, err := net.DialTimeout("udp", "127.0.0.1:53", 350*time.Millisecond)
		if err != nil {
			return false, fmt.Sprintf("本地 DNS 探针异常: %v", err)
		}
		_ = c.Close()
		return true, fmt.Sprintf("默认网关 %s 与本地 DNS 通道健康", topo.GatewayIP)
	}
	return true, "控制面连通正常"
}

func (m *CommitConfirmManager) restorePersistedState() {
	raw, err := os.ReadFile(m.storePath)
	if err != nil || len(raw) == 0 {
		return
	}
	var saved CommitConfirmTx
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	if saved.State == "" {
		saved.State = CommitStateIdle
	}
	m.tx = saved
	if saved.State != CommitStatePendingConfirm {
		return
	}
	remaining := time.Until(saved.ExpiresAt)
	if remaining <= 0 {
		log.Printf("⚠️ [Commit-Confirm] 重启恢复检测到已超时未确认事务 %s (%s)，立即执行防失联自动回滚！", saved.TxID, saved.Action)
		txID := saved.TxID
		SafeGo("CommitConfirmRecoverRollback", func() {
			_, _ = m.RollbackNow(txID, "进程重启后检测到高危变更超时未确认，已自动回滚还原")
		})
		return
	}
	txID := saved.TxID
	m.timer = time.AfterFunc(remaining, func() {
		_, _ = m.RollbackNow(txID, "20 秒确认倒计时超时未收到确认，已自动回滚至变更前安全快照")
	})
	log.Printf("🛡️ [Commit-Confirm] 重启恢复未决事务 %s (%s)，剩余 %.1fs 未确认将自动回滚", saved.TxID, saved.Action, remaining.Seconds())
}

func (m *CommitConfirmManager) persistLocked() {
	if strings.TrimSpace(m.storePath) == "" {
		return
	}
	m.tx.UpdatedAt = time.Now()
	if b, err := json.MarshalIndent(m.tx, "", "  "); err == nil {
		_ = schema.WriteFileAtomicSecure(m.storePath, b)
	}
}

func (m *CommitConfirmManager) captureHostIptablesSnapshot(txID string) string {
	if runtime.GOOS != "linux" || strings.TrimSpace(m.backupDir) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "iptables-save").CombinedOutput()
	if err != nil || len(out) == 0 {
		return ""
	}
	_ = os.MkdirAll(m.backupDir, 0700)
	dest := filepath.Join(m.backupDir, txID+".iptables")
	if schema.WriteFileAtomicSecure(dest, out) == nil {
		return dest
	}
	return ""
}

// Begin 开启一项带 20 秒防失联倒计时的高危变更事务，并持久化回滚快照
func (m *CommitConfirmManager) Begin(action, undoKind, targetIP string, prevIRJSON []byte, ttl time.Duration) CommitConfirmStatus {
	if ttl <= 0 {
		ttl = DefaultCommitConfirmTTL
	}
	if ttl < 2*time.Second {
		ttl = 2 * time.Second
	}
	if ttl > 60*time.Second {
		ttl = 60 * time.Second
	}

	now := time.Now()
	txID := fmt.Sprintf("cc-%d", now.UnixNano())
	var iptablesSnap string
	if undoKind == "host_firewall" {
		iptablesSnap = m.captureHostIptablesSnapshot(txID)
	}

	m.mu.Lock()
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.tx = CommitConfirmTx{
		TxID:                 txID,
		Action:               action,
		State:                CommitStatePendingConfirm,
		StartedAt:            now,
		ExpiresAt:            now.Add(ttl),
		TTLSeconds:           int(ttl.Seconds()),
		UndoKind:             undoKind,
		TargetIP:             targetIP,
		IRSnapshotJSON:       append([]byte(nil), prevIRJSON...),
		IptablesSnapshotPath: iptablesSnap,
		Message:              fmt.Sprintf("已启用 %d 秒防失联保护：如失联或未确认将自动回滚。", int(ttl.Seconds())),
		UpdatedAt:            now,
	}
	m.persistLocked()
	if !m.closed {
		m.timer = time.AfterFunc(ttl, func() {
			_, _ = m.RollbackNow(txID, fmt.Sprintf("%d 秒倒计时内未收到确认，已自动回滚至变更前状态", int(ttl.Seconds())))
		})
	}
	status := m.buildStatusLocked()
	m.mu.Unlock()
	return status
}

// Confirm 确认当前高危变更生效并解除回滚定时器
func (m *CommitConfirmManager) Confirm(txID string) (CommitConfirmStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.tx.State != CommitStatePendingConfirm {
		return m.buildStatusLocked(), nil
	}
	if strings.TrimSpace(txID) != "" && m.tx.TxID != strings.TrimSpace(txID) {
		return m.buildStatusLocked(), fmt.Errorf("tx_id 不匹配（当前待确认事务为 %s）", m.tx.TxID)
	}
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.tx.State = CommitStateConfirmed
	m.tx.LastError = ""
	m.tx.Message = "变更已确认生效，防失联回滚定时器已安全解除。"
	m.persistLocked()
	return m.buildStatusLocked(), nil
}

// RollbackNow 立即触发回滚（超时自动触发或用户点击横幅「立即回退」）
func (m *CommitConfirmManager) RollbackNow(txID, reason string) (CommitConfirmStatus, error) {
	m.mu.Lock()
	if m.tx.State != CommitStatePendingConfirm {
		st := m.buildStatusLocked()
		m.mu.Unlock()
		return st, nil
	}
	if strings.TrimSpace(txID) != "" && m.tx.TxID != strings.TrimSpace(txID) {
		st := m.buildStatusLocked()
		m.mu.Unlock()
		return st, fmt.Errorf("tx_id 不匹配（当前待确认事务为 %s）", m.tx.TxID)
	}
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.tx.State = CommitStateRollingBack
	m.tx.Message = reason
	snapshotTx := m.tx
	m.persistLocked()
	m.mu.Unlock()

	var rbErr error
	if m.onRollback != nil {
		rbErr = m.onRollback(snapshotTx)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.tx.State = CommitStateRolledBack
	if rbErr != nil {
		m.tx.LastError = rbErr.Error()
		m.tx.Message = fmt.Sprintf("%s（部分还原提示：%v）", reason, rbErr)
	} else {
		m.tx.LastError = ""
		m.tx.Message = reason
	}
	m.persistLocked()
	return m.buildStatusLocked(), rbErr
}

// Status 返回当前事务实时状态与本机网关/DNS 自检健康状态
func (m *CommitConfirmManager) Status() CommitConfirmStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buildStatusLocked()
}

func (m *CommitConfirmManager) buildStatusLocked() CommitConfirmStatus {
	st := CommitConfirmStatus{
		State:      m.tx.State,
		TxID:       m.tx.TxID,
		Action:     m.tx.Action,
		TTLSeconds: m.tx.TTLSeconds,
		LastError:  m.tx.LastError,
		Message:    m.tx.Message,
	}
	if m.tx.State == CommitStatePendingConfirm {
		rem := int(time.Until(m.tx.ExpiresAt).Seconds())
		if rem < 0 {
			rem = 0
		}
		st.RemainingSeconds = rem
		st.ExpiresAt = m.tx.ExpiresAt.Format(time.RFC3339)
		healthy, detail := m.healthCheck()
		st.GatewayHealthy = healthy
		st.HealthDetail = detail
		st.AutoConfirmEligible = healthy
	}
	return st
}

// Close 停止定时器，不破坏持久化文件（若仍在 pending_confirm，重启后可继续兜底回滚）
func (m *CommitConfirmManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
}

// shouldUseCommitConfirm 解析请求是否启用 20 秒防失联自动回滚（兼容 immediate 与 X-CubeX-Auto-Confirm: 1）
func shouldUseCommitConfirm(r *http.Request, bodyConfirmMode string) bool {
	if r != nil {
		if strings.TrimSpace(r.Header.Get("X-CubeX-Auto-Confirm")) == "1" {
			return false
		}
		qMode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("confirm_mode")))
		if qMode == "immediate" {
			return false
		}
		if qMode == "commit_confirm" {
			return true
		}
	}
	bMode := strings.ToLower(strings.TrimSpace(bodyConfirmMode))
	if bMode == "immediate" {
		return false
	}
	return true
}

func (s *Server) snapshotCurrentIRJSON() []byte {
	if s.engMgr == nil {
		return nil
	}
	ir := s.engMgr.GetIR()
	if ir == nil {
		return nil
	}
	b, err := json.Marshal(ir)
	if err != nil {
		return nil
	}
	return b
}

func (s *Server) armCommitConfirm(r *http.Request, bodyConfirmMode, action, undoKind, targetIP string, prevIRJSON []byte, ttlSeconds int) *CommitConfirmStatus {
	if s.commitConfirmMgr == nil || !shouldUseCommitConfirm(r, bodyConfirmMode) {
		return nil
	}
	ttl := DefaultCommitConfirmTTL
	if ttlSeconds >= 2 && ttlSeconds <= 60 {
		ttl = time.Duration(ttlSeconds) * time.Second
	}
	st := s.commitConfirmMgr.Begin(action, undoKind, targetIP, prevIRJSON, ttl)
	if s.logBuffer != nil {
		s.logBuffer.Add("INFO", "COMMIT_CONFIRM", fmt.Sprintf("已启动 %ds 防失联保护 [%s]: %s", st.TTLSeconds, st.TxID, action))
	}
	return &st
}

func (s *Server) executeCommitConfirmRollback(tx CommitConfirmTx) error {
	var errs []string
	// 1. 还原变更前 IR 配置并重载引擎
	if len(tx.IRSnapshotJSON) > 0 && s.engMgr != nil {
		var prevIR schema.ConfigIR
		if err := json.Unmarshal(tx.IRSnapshotJSON, &prevIR); err == nil {
			if uErr := s.engMgr.UpdateIRWithErr(&prevIR); uErr != nil {
				errs = append(errs, "IR还原失败: "+uErr.Error())
			} else {
				s.syncKernelFastPath(&prevIR)
				if prevIR.Meta.ActiveEngine != "" {
					if _, swErr := s.engMgr.SwitchEngine(prevIR.Meta.ActiveEngine); swErr != nil {
						errs = append(errs, "引擎热还原提示: "+swErr.Error())
					}
				}
			}
		}
	}
	// 2. 还原宿主机 iptables 防火墙快照
	if tx.IptablesSnapshotPath != "" && runtime.GOOS == "linux" {
		if raw, err := os.ReadFile(tx.IptablesSnapshotPath); err == nil && len(raw) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cmd := exec.CommandContext(ctx, "iptables-restore")
			cmd.Stdin = strings.NewReader(string(raw))
			if rErr := cmd.Run(); rErr != nil {
				errs = append(errs, "iptables还原提示: "+rErr.Error())
			}
			cancel()
		}
	}
	// 3. 撤回主路由旁路下发
	switch tx.UndoKind {
	case "ros_bypass":
		if s.rosMgr != nil {
			if _, rErr := s.rosMgr.RemoveBypass(tx.TargetIP, ""); rErr != nil {
				errs = append(errs, "RouterOS旁路撤回提示: "+rErr.Error())
			}
		}
	case "host_bypass":
		if s.hostMgr != nil {
			if _, rErr := s.hostMgr.RemoveHostBypass(""); rErr != nil {
				errs = append(errs, "主路由旁路撤回提示: "+rErr.Error())
			}
		}
	}
	if s.logBuffer != nil {
		s.logBuffer.Add("WARN", "COMMIT_CONFIRM", fmt.Sprintf("防失联自动回滚已执行 [%s] (%s): %s", tx.TxID, tx.Action, tx.Message))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (s *Server) handleCommitConfirmStatus(w http.ResponseWriter, r *http.Request) {
	if s.commitConfirmMgr == nil {
		sendJSON(w, map[string]any{"code": 0, "data": CommitConfirmStatus{State: CommitStateIdle}})
		return
	}
	sendJSON(w, map[string]any{"code": 0, "data": s.commitConfirmMgr.Status()})
}

func (s *Server) handleCommitConfirm(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.commitConfirmMgr == nil {
		sendJSON(w, map[string]any{"code": 0, "ok": true, "data": CommitConfirmStatus{State: CommitStateIdle}})
		return
	}
	var req struct {
		TxID string `json:"tx_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	st, err := s.commitConfirmMgr.Confirm(req.TxID)
	if err != nil {
		w.WriteHeader(http.StatusConflict)
		sendJSON(w, map[string]any{"code": 1, "ok": false, "error": err.Error(), "data": st})
		return
	}
	sendJSON(w, map[string]any{"code": 0, "ok": true, "data": st})
}

func (s *Server) handleCommitRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.commitConfirmMgr == nil {
		sendJSON(w, map[string]any{"code": 0, "ok": true, "data": CommitConfirmStatus{State: CommitStateIdle}})
		return
	}
	var req struct {
		TxID   string `json:"tx_id"`
		Reason string `json:"reason"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "用户主动触发立即回退，已还原至变更前状态"
	}
	st, err := s.commitConfirmMgr.RollbackNow(req.TxID, reason)
	if err != nil {
		sendJSON(w, map[string]any{"code": 1, "ok": false, "error": err.Error(), "data": st})
		return
	}
	sendJSON(w, map[string]any{"code": 0, "ok": true, "data": st})
}
