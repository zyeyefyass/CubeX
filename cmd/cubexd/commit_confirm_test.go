package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCommitConfirm_AutoRollbackOnTimeout(t *testing.T) {
	workDir := t.TempDir()
	var rolledBack atomic.Int32
	mgr := NewCommitConfirmManager(workDir, func(tx CommitConfirmTx) error {
		rolledBack.Add(1)
		return nil
	}, func() (bool, string) {
		return true, "ok"
	})
	defer mgr.Close()

	st := mgr.Begin("切换代理模式", "ir_only", "", []byte(`{"meta":{"proxy_mode":"rule"}}`), 2*time.Second)
	if st.State != CommitStatePendingConfirm || st.TxID == "" {
		t.Fatalf("expected pending_confirm, got %+v", st)
	}
	if !st.AutoConfirmEligible {
		t.Fatalf("expected auto_confirm_eligible=true when health check passes")
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if rolledBack.Load() > 0 && mgr.Status().State == CommitStateRolledBack {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if rolledBack.Load() != 1 || mgr.Status().State != CommitStateRolledBack {
		t.Fatalf("expected auto-rollback on timeout, count=%d state=%s", rolledBack.Load(), mgr.Status().State)
	}
}

func TestCommitConfirm_ConfirmCancelsRollbackAndPersistAcrossRestart(t *testing.T) {
	workDir := t.TempDir()
	var rolledBack atomic.Int32
	mgr := NewCommitConfirmManager(workDir, func(tx CommitConfirmTx) error {
		rolledBack.Add(1)
		return nil
	}, func() (bool, string) {
		return true, "ok"
	})

	st := mgr.Begin("主路由旁路下发", "ros_bypass", "10.0.0.10", []byte(`{"meta":{"proxy_mode":"rule"}}`), 3*time.Second)
	// 模拟进程中途退出后重启，未确认事务应从持久化恢复并继续兜底回滚
	mgr.Close()

	mgr2 := NewCommitConfirmManager(workDir, func(tx CommitConfirmTx) error {
		rolledBack.Add(1)
		return nil
	}, func() (bool, string) {
		return true, "ok"
	})
	defer mgr2.Close()

	if mgr2.Status().State != CommitStatePendingConfirm || mgr2.Status().TxID != st.TxID {
		t.Fatalf("expected persisted pending_confirm restored after restart, got %+v", mgr2.Status())
	}

	confirmed, err := mgr2.Confirm(st.TxID)
	if err != nil || confirmed.State != CommitStateConfirmed {
		t.Fatalf("Confirm failed: %v state=%+v", err, confirmed)
	}
	time.Sleep(200 * time.Millisecond)
	if rolledBack.Load() != 0 {
		t.Fatalf("confirmed tx must not roll back")
	}
}

func TestShouldUseCommitConfirm_CompatImmediateAndHeader(t *testing.T) {
	reqDefault := httptest.NewRequest(http.MethodPost, "/api/v1/engine/mode", nil)
	if !shouldUseCommitConfirm(reqDefault, "") {
		t.Fatal("default should enable commit_confirm")
	}
	if shouldUseCommitConfirm(reqDefault, "immediate") {
		t.Fatal("body confirm_mode=immediate must bypass countdown")
	}
	reqHdr := httptest.NewRequest(http.MethodPost, "/api/v1/engine/mode", nil)
	reqHdr.Header.Set("X-CubeX-Auto-Confirm", "1")
	if shouldUseCommitConfirm(reqHdr, "commit_confirm") {
		t.Fatal("X-CubeX-Auto-Confirm: 1 must bypass countdown")
	}
}
