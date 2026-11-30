package deployer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type mockDriver struct {
	platform      PlatformType
	blockers      int
	execErr       error
	panicOnExec   bool
	rollbackErr   error
	rolledBack    bool
}

func (m *mockDriver) Platform() PlatformType { return m.platform }

func (m *mockDriver) Preflight(_ context.Context, _ TargetSpec) (*PreflightReport, error) {
	checks := []PreflightCheckItem{
		{ID: "tun", Title: "TUN 设备检查", Severity: SeverityOK, Summary: "/dev/net/tun 就绪"},
	}
	for i := 0; i < m.blockers; i++ {
		checks = append(checks, PreflightCheckItem{
			ID:       "blocker",
			Title:    "端口冲突阻断",
			Severity: SeverityBlocker,
			Summary:  "目标端口已被占用",
		})
	}
	return &PreflightReport{
		Platform:     m.platform,
		DetectedArch: "amd64",
		DetectedOS:   "linux",
		Checks:       checks,
	}, nil
}

func (m *mockDriver) BuildPlan(_ context.Context, spec TargetSpec, _ *PreflightReport) (*DeployPlan, error) {
	return &DeployPlan{
		Platform: m.platform,
		Target:   spec.Redacted(),
		Actions: []PlanAction{
			{StepID: "provision-store", Phase: PhaseProvisioning, Title: "初始化 /app/store 单卷目录", Reversible: true},
			{StepID: "link-router", Phase: PhaseLinkingHost, Title: "注入 198.18.0.0/15 回指路由", Reversible: true},
		},
	}, nil
}

func (m *mockDriver) Execute(_ context.Context, spec TargetSpec, _ *DeployPlan, sink EventSink) (*ExecutionReceipt, error) {
	sink.OnStepStart("provision-store", "初始化 /app/store 单卷目录")
	sink.Logf("info", "connecting with password=%s", spec.Password)
	sink.SetProgress(45)
	if m.panicOnExec {
		panic("simulated unexpected driver crash")
	}
	if m.execErr != nil {
		sink.OnStepFailed("provision-store", m.execErr)
		return &ExecutionReceipt{Platform: m.platform, CreatedPaths: []string{"/opt/cubex"}}, m.execErr
	}
	sink.OnStepDone("provision-store", "单卷目录已就绪")

	sink.OnPhase(PhaseLinkingHost, "正在联动主路由...")
	sink.OnStepStart("link-router", "注入 198.18.0.0/15 回指路由")
	sink.OnStepDone("link-router", "主路由回指就绪")
	sink.SetProgress(80)
	return &ExecutionReceipt{
		Platform:         m.platform,
		InstallDir:       "/opt/cubex",
		AppliedHostRules: []string{"198.18.0.0/15"},
	}, nil
}

func (m *mockDriver) Rollback(_ context.Context, _ TargetSpec, _ *ExecutionReceipt, sink EventSink) error {
	if m.rollbackErr != nil {
		return m.rollbackErr
	}
	m.rolledBack = true
	sink.Logf("info", "已清理 198.18.0.0/15 回指与临时目录")
	return nil
}

func (m *mockDriver) Verify(_ context.Context, _ TargetSpec, _ EventSink) (*ThreeLightReport, error) {
	return &ThreeLightReport{
		CheckedAt:     time.Now().UTC(),
		AllGreen:      true,
		DomesticLight: LightProbeItem{Name: "domestic", Passed: true, LatencyMs: 12, Detail: "国内直连正常"},
		ProxyLight:    LightProbeItem{Name: "engine", Passed: true, LatencyMs: 28, Detail: "双核守护就绪"},
		DNSLight:      LightProbeItem{Name: "dns", Passed: true, LatencyMs: 4, Detail: "198.18.0.0/15 Fake-IP 正常"},
		HostLinkLight: LightProbeItem{Name: "host_link", Passed: true, Detail: "主路由策略回指生效"},
	}, nil
}

func waitForTerminalJob(t *testing.T, orch *Orchestrator, timeout time.Duration) *JobSnapshot {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		snap := orch.CurrentJob()
		if snap != nil && snap.Phase.IsTerminal() {
			return snap
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job terminal phase, current=%s", orch.Phase())
	return nil
}

func TestOrchestrator_HappyPath_SecretRedaction_And_SSEReplay(t *testing.T) {
	workDir := t.TempDir()
	t.Setenv("CUBEX_STORE_DIR", filepath.Join(workDir, "store"))

	reg := NewRegistry()
	drv := &mockDriver{platform: PlatformFnOS}
	reg.Register(drv)

	orch := NewOrchestrator(workDir, "v10.0-test", reg)
	spec := TargetSpec{
		Platform:       PlatformFnOS,
		LocalMode:      true,
		Username:       "admin",
		Password:       "SuperSecretPass!2026",
		EnableHostLink: true,
	}

	report, err := orch.RunPreflight(context.Background(), spec)
	if err != nil || !report.Ready {
		t.Fatalf("RunPreflight failed: err=%v report=%+v", err, report)
	}

	plan, err := orch.BuildPlan(context.Background(), spec)
	if err != nil {
		t.Fatalf("BuildPlan failed: %v", err)
	}
	if plan.Target.Password != RedactedPlaceholder {
		t.Fatalf("expected plan password redacted, got %q", plan.Target.Password)
	}

	snap, err := orch.StartJob(spec, plan)
	if err != nil {
		t.Fatalf("StartJob failed: %v", err)
	}

	finalSnap := waitForTerminalJob(t, orch, 3*time.Second)
	if finalSnap.Phase != PhaseCompleted {
		t.Fatalf("expected completed phase, got %s (err=%s)", finalSnap.Phase, finalSnap.LastError)
	}
	if finalSnap.Verification == nil || !finalSnap.Verification.AllGreen {
		t.Fatalf("expected all-green verification, got %+v", finalSnap.Verification)
	}

	// Verify SSE replay via Last-Event-ID (afterSeq=2) and zero plaintext password leak
	events := orch.Events().Replay(snap.JobID, 0)
	if len(events) < 4 {
		t.Fatalf("expected >=4 lifecycle events, got %d", len(events))
	}
	for _, ev := range events {
		if strings.Contains(ev.Message, "SuperSecretPass!2026") {
			t.Fatalf("SECURITY VIOLATION: secret leaked in SSE event: %+v", ev)
		}
	}
	replayed := orch.Events().Replay(snap.JobID, events[1].SeqID)
	if len(replayed) != len(events)-2 {
		t.Fatalf("unexpected Last-Event-ID replay count: want %d, got %d", len(events)-2, len(replayed))
	}

	// Verify checkpoint file on disk has zero plaintext secrets
	cpRaw, err := os.ReadFile(filepath.Join(workDir, "store", "data", jobCheckpointFile))
	if err != nil {
		t.Fatalf("expected persisted checkpoint file: %v", err)
	}
	if strings.Contains(string(cpRaw), "SuperSecretPass!2026") {
		t.Fatalf("SECURITY VIOLATION: secret persisted to disk checkpoint!")
	}
}

func TestOrchestrator_FailureAndSymmetricRollback(t *testing.T) {
	workDir := t.TempDir()
	reg := NewRegistry()
	drv := &mockDriver{
		platform: PlatformRouterOS,
		execErr:  errors.New("routeros container import failed"),
	}
	reg.Register(drv)

	orch := NewOrchestrator(workDir, "v10.0-test", reg)
	spec := TargetSpec{Platform: PlatformRouterOS, Username: "admin", Password: "pw"}

	plan, err := orch.BuildPlan(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	job, err := orch.StartJob(spec, plan)
	if err != nil {
		t.Fatal(err)
	}

	failedSnap := waitForTerminalJob(t, orch, 3*time.Second)
	if failedSnap.Phase != PhaseFailed {
		t.Fatalf("expected failed phase, got %s", failedSnap.Phase)
	}

	if _, err := orch.StartRollback(job.JobID, spec); err != nil {
		t.Fatalf("StartRollback failed: %v", err)
	}
	rbSnap := waitForTerminalJob(t, orch, 3*time.Second)
	if rbSnap.Phase != PhaseRolledBack || !drv.rolledBack {
		t.Fatalf("expected rolled_back phase and driver rollback executed, got phase=%s rolledBack=%v", rbSnap.Phase, drv.rolledBack)
	}
}

func TestOrchestrator_PanicIsolationRecovery(t *testing.T) {
	workDir := t.TempDir()
	reg := NewRegistry()
	reg.Register(&mockDriver{platform: PlatformIKuai, panicOnExec: true})

	orch := NewOrchestrator(workDir, "v10.0-test", reg)
	spec := TargetSpec{Platform: PlatformIKuai}
	plan, err := orch.BuildPlan(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.StartJob(spec, plan); err != nil {
		t.Fatal(err)
	}

	snap := waitForTerminalJob(t, orch, 3*time.Second)
	if snap.Phase != PhaseFailed || !strings.Contains(snap.LastError, "panic recovered") {
		t.Fatalf("expected panic to be safely isolated into failed phase, got %+v", snap)
	}
}

func TestOrchestrator_PreflightBlockerPreventsPlan(t *testing.T) {
	reg := NewRegistry()
	reg.Register(&mockDriver{platform: PlatformOpenWrt, blockers: 1})
	orch := NewOrchestrator(t.TempDir(), "v10.0-test", reg)

	_, err := orch.BuildPlan(context.Background(), TargetSpec{Platform: PlatformOpenWrt})
	if !errors.Is(err, ErrPreflightBlocked) {
		t.Fatalf("expected ErrPreflightBlocked, got %v", err)
	}
}

func TestTokenGuard_ConstantTimeAuthAndSessionCookie(t *testing.T) {
	guard, err := NewTokenGuard("")
	if err != nil {
		t.Fatal(err)
	}
	if len(guard.BootToken()) != 64 {
		t.Fatalf("expected 64-char hex boot token, got %d", len(guard.BootToken()))
	}
	if guard.VerifyBootToken("wrong") {
		t.Fatal("unexpected pass for wrong token")
	}

	sid, _, ok := guard.IssueSession(guard.BootToken())
	if !ok || sid == "" {
		t.Fatal("expected valid session issuance")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/deployer/jobs/1/stream", nil)
	if guard.AuthenticateRequest(req) {
		t.Fatal("unauthenticated request should be rejected")
	}
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: sid})
	if !guard.AuthenticateRequest(req) {
		t.Fatal("session cookie request should be authenticated")
	}
}

func TestOrchestrator_RedactsHostCredentialsInStepsCheckpointsAndSSE(t *testing.T) {
	workDir := t.TempDir()
	reg := NewRegistry()
	errSecret := "InlineStepSecret999"
	drv := &mockDriver{
		platform: PlatformLinux,
		execErr:  errors.New("dial tcp: address https://admin:" + errSecret + "@192.0.2.77:2222: too many colons"),
	}
	reg.Register(drv)

	orch := NewOrchestrator(workDir, "v10.0-test", reg)
	spec := TargetSpec{
		Platform: PlatformLinux,
		Host:     "https://admin:" + errSecret + "@192.0.2.77",
		Password: "ExplicitPassSecret999",
		ExtraOptions: map[string]string{
			"note": "https://user:ExtraSecret999@example.com",
		},
	}
	plan, err := orch.BuildPlan(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plan.Target.Host, errSecret) {
		t.Fatalf("Host secret leaked in BuildPlan: %s", plan.Target.Host)
	}
	job, err := orch.StartJob(spec, plan)
	if err != nil {
		t.Fatal(err)
	}
	snap := waitForTerminalJob(t, orch, 3*time.Second)
	rawSnap, _ := json.Marshal(snap)
	cpRaw, _ := os.ReadFile(filepath.Join(workDir, "store", "data", jobCheckpointFile))
	evs := orch.Events().Replay(job.JobID, 0)
	evRaw, _ := json.Marshal(evs)

	for _, sec := range []string{errSecret, "ExplicitPassSecret999", "ExtraSecret999"} {
		for name, blob := range map[string]string{
			"snapshot":   string(rawSnap),
			"checkpoint": string(cpRaw),
			"events":     string(evRaw),
		} {
			if strings.Contains(blob, sec) {
				t.Fatalf("secret %q leaked in %s: %s", sec, name, blob)
			}
		}
	}
}
