package deployer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netutil"
)

var (
	ErrInvalidTransition = errors.New("invalid deployer state transition")
	ErrJobAlreadyRunning = errors.New("another deployment or rollback job is currently running")
	ErrJobNotFound       = errors.New("deployment job not found")
	ErrPreflightBlocked  = errors.New("preflight checks contain unresolved blockers")
)

const jobCheckpointFile = "deployer-job.json"

var allowedPhaseTransitions = map[JobPhase]map[JobPhase]bool{
	PhaseIdle: {
		PhasePreflight: true,
	},
	PhasePreflight: {
		PhasePreflight: true,
		PhasePlanned:   true,
		PhaseFailed:    true,
		PhaseIdle:      true,
	},
	PhasePlanned: {
		PhasePreflight:    true,
		PhasePlanned:      true,
		PhaseProvisioning: true,
		PhaseIdle:         true,
	},
	PhaseProvisioning: {
		PhaseLinkingHost: true,
		PhaseVerifying:   true,
		PhaseCompleted:   true,
		PhaseFailed:      true,
	},
	PhaseLinkingHost: {
		PhaseVerifying: true,
		PhaseCompleted: true,
		PhaseFailed:    true,
	},
	PhaseVerifying: {
		PhaseCompleted: true,
		PhaseFailed:    true,
	},
	PhaseFailed: {
		PhaseRollingBack: true,
		PhasePreflight:   true,
		PhaseIdle:        true,
	},
	PhaseRollingBack: {
		PhaseRolledBack: true,
		PhaseFailed:     true,
	},
	PhaseRolledBack: {
		PhasePreflight: true,
		PhaseIdle:      true,
	},
	PhaseCompleted: {
		PhasePreflight: true,
		PhaseIdle:      true,
	},
}

// CanTransition 判断从 from 阶段迁移至 to 阶段是否符合确定性状态机约束
func CanTransition(from, to JobPhase) bool {
	nextMap, ok := allowedPhaseTransitions[from]
	if !ok {
		return false
	}
	return nextMap[to]
}

// Orchestrator 统筹管理 Deployer 状态机、Driver 调度、原子检查点落盘与 SSE 事件广播
type Orchestrator struct {
	mu          sync.RWMutex
	version     string
	workDir     string
	storeLayout config.StoreLayout
	registry    *Registry
	events      *EventHub
	phase       JobPhase
	lastReport  *PreflightReport
	lastPlan    *DeployPlan
	currentJob  *JobSnapshot
	cancelFn    context.CancelFunc
}

// NewOrchestrator 初始化 Deployer 编排中枢并恢复上次持久化的脱敏作业检查点（若存在）
func NewOrchestrator(workDir, version string, registry *Registry) *Orchestrator {
	if registry == nil {
		registry = NewRegistry()
	}
	layout := config.ResolveStorageLayout(workDir)
	orch := &Orchestrator{
		version:     version,
		workDir:     layout.WorkDir,
		storeLayout: layout,
		registry:    registry,
		events:      NewEventHub(defaultRingCapacity),
		phase:       PhaseIdle,
	}
	orch.restoreCheckpoint()
	return orch
}

// Events 返回 SSE 事件中心实例
func (o *Orchestrator) Events() *EventHub {
	return o.events
}

// Registry 返回底层平台驱动注册表
func (o *Orchestrator) Registry() *Registry {
	return o.registry
}

// Phase 返回当前编排器所处阶段
func (o *Orchestrator) Phase() JobPhase {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.phase
}

// CurrentJob 返回当前或最近一次部署作业的深拷贝快照
func (o *Orchestrator) CurrentJob() *JobSnapshot {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return cloneJobSnapshot(o.currentJob)
}

// Bootstrap 构建首次打开部署向导时的零硬编码动态环境画像
func (o *Orchestrator) Bootstrap() BootstrapInfo {
	layout := config.ResolveStorageLayout(o.workDir)
	sbVer, mhVer := config.MetaCoreVersions(filepath.Join(o.workDir, "meta.json"))
	topo := netenv.DetectHostTopology("", "")

	var existing *config.InstallManifest
	if m, err := config.LoadInstallManifest(layout.ManifestPath); err == nil {
		existing = m
	}

	o.mu.RLock()
	activeJob := cloneJobSnapshot(o.currentJob)
	o.mu.RUnlock()

	fp := netenv.DetectRouterFingerprint(topo.GatewayIP, true)
	return BootstrapInfo{
		Version: o.version,
		CoreVersions: map[string]string{
			"sing_box": sbVer,
			"mihomo":   mhVer,
		},
		OS:                runtime.GOOS,
		Arch:              runtime.GOARCH,
		TopologyReady:     topo.Ready,
		TopologyWarning:   topo.DiagnosticWarning,
		LocalIP:           topo.LocalIP,
		GatewayIP:         topo.GatewayIP,
		SubnetCIDR:        detectLocalSubnetCIDR(topo.LocalIP),
		FakeIPCIDR:        topo.FakeIPCIDR,
		InterfaceName:     topo.Interface,
		CubexLocalURL:     "http://cubex.local:2026",
		RouterFingerprint: &fp,
		StorageLayout:     layout,
		ExistingManifest:  existing,
		RegisteredDrivers: o.registry.Platforms(),
		ActiveJob:         activeJob,
	}
}

// RunPreflight 执行目标底座只读预检并更新状态机
func (o *Orchestrator) RunPreflight(ctx context.Context, spec TargetSpec) (*PreflightReport, error) {
	o.mu.Lock()
	if !o.phase.IsTerminal() {
		o.mu.Unlock()
		return nil, ErrJobAlreadyRunning
	}
	if !CanTransition(o.phase, PhasePreflight) {
		o.mu.Unlock()
		return nil, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.phase, PhasePreflight)
	}
	o.mu.Unlock()

	drv, err := o.registry.Get(spec.Platform)
	if err != nil {
		return nil, err
	}

	report, err := drv.Preflight(ctx, spec)
	if err != nil {
		return nil, err
	}
	if report.CheckedAt.IsZero() {
		report.CheckedAt = time.Now().UTC()
	}
	blockers, warnings := 0, 0
	for _, c := range report.Checks {
		switch c.Severity {
		case SeverityBlocker:
			blockers++
		case SeverityWarning:
			warnings++
		}
	}
	report.BlockerCount = blockers
	report.WarningCount = warnings
	report.Ready = blockers == 0

	o.mu.Lock()
	o.phase = PhasePreflight
	o.lastReport = report
	o.mu.Unlock()
	return report, nil
}

// BuildPlan 基于预检结果生成供用户审阅的 Dry-Run 执行计划
func (o *Orchestrator) BuildPlan(ctx context.Context, spec TargetSpec) (*DeployPlan, error) {
	o.mu.RLock()
	if !o.phase.IsTerminal() {
		o.mu.Unlock()
		return nil, ErrJobAlreadyRunning
	}
	preflight := o.lastReport
	o.mu.RUnlock()

	if preflight == nil || preflight.Platform != spec.Platform {
		var err error
		preflight, err = o.RunPreflight(ctx, spec)
		if err != nil {
			return nil, err
		}
	}
	if !preflight.Ready || preflight.BlockerCount > 0 {
		return nil, ErrPreflightBlocked
	}

	drv, err := o.registry.Get(spec.Platform)
	if err != nil {
		return nil, err
	}

	plan, err := drv.BuildPlan(ctx, spec, preflight)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(plan.PlanID) == "" {
		plan.PlanID = newShortID("plan")
	}
	if plan.CreatedAt.IsZero() {
		plan.CreatedAt = time.Now().UTC()
	}
	if plan.StorageMode == "" {
		plan.StorageMode = config.StorageModeSingleStore
	}
	plan.Target = spec.Redacted()

	o.mu.Lock()
	if !CanTransition(o.phase, PhasePlanned) {
		o.mu.Unlock()
		return nil, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.phase, PhasePlanned)
	}
	o.phase = PhasePlanned
	o.lastPlan = plan
	o.mu.Unlock()
	return plan, nil
}

// StartJob 启动异步编排作业（全程受 SafeGo 守护 + 原子落盘检查点 + 实时 SSE 广播）
func (o *Orchestrator) StartJob(spec TargetSpec, plan *DeployPlan) (*JobSnapshot, error) {
	drv, err := o.registry.Get(spec.Platform)
	if err != nil {
		return nil, err
	}

	o.mu.Lock()
	if !o.phase.IsTerminal() {
		o.mu.Unlock()
		return nil, ErrJobAlreadyRunning
	}
	if plan == nil {
		plan = o.lastPlan
	}
	if plan == nil || plan.Platform != spec.Platform {
		o.mu.Unlock()
		return nil, errors.New("deploy plan is required before starting job")
	}
	if !CanTransition(o.phase, PhaseProvisioning) && o.phase != PhaseIdle && o.phase != PhaseFailed && o.phase != PhaseRolledBack && o.phase != PhaseCompleted {
		o.mu.Unlock()
		return nil, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.phase, PhaseProvisioning)
	}

	now := time.Now().UTC()
	steps := make([]StepState, 0, len(plan.Actions))
	for _, act := range plan.Actions {
		steps = append(steps, StepState{
			StepID: act.StepID,
			Title:  act.Title,
			Phase:  act.Phase,
			Status: StepPending,
		})
	}

	job := &JobSnapshot{
		JobID:       newShortID("job"),
		PlanID:      plan.PlanID,
		Platform:    spec.Platform,
		Phase:       PhaseProvisioning,
		ProgressPct: 2,
		Target:      spec.Redacted(),
		Steps:       steps,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	o.phase = PhaseProvisioning
	o.currentJob = job
	o.cancelFn = cancel
	snap := cloneJobSnapshot(job)
	o.mu.Unlock()

	o.events.RegisterSecrets(spec.Secrets()...)
	o.saveCheckpoint(snap)

	sink := &jobEventSink{
		orch:  o,
		jobID: job.JobID,
	}
	sink.OnPhase(PhaseProvisioning, fmt.Sprintf("开始执行 %s 底座编排作业 (%s)", spec.Platform, job.JobID))

	netutil.SafeGo("deployer-job-"+job.JobID, func() {
		o.runJobLifecycle(jobCtx, drv, spec, plan, sink, job.JobID)
	})

	return snap, nil
}

func (o *Orchestrator) runJobLifecycle(ctx context.Context, drv Driver, spec TargetSpec, plan *DeployPlan, sink *jobEventSink, jobID string) {
	defer func() {
		o.events.ClearSecrets()
		if r := recover(); r != nil {
			errMsg := fmt.Sprintf("internal driver panic recovered: %v", r)
			o.failJob(jobID, errMsg)
		}
	}()

	receipt, execErr := drv.Execute(ctx, spec, plan, sink)
	if receipt != nil {
		o.mu.Lock()
		if o.currentJob != nil && o.currentJob.JobID == jobID {
			o.currentJob.Receipt = receipt
			o.currentJob.UpdatedAt = time.Now().UTC()
			o.saveCheckpoint(cloneJobSnapshot(o.currentJob))
		}
		o.mu.Unlock()
	}
	if execErr != nil {
		o.failJob(jobID, execErr.Error())
		return
	}

	// 进入三灯闭环验收阶段
	if err := o.transitionActiveJob(jobID, PhaseVerifying, 85); err == nil {
		sink.OnPhase(PhaseVerifying, "编排下发完成，正在执行三灯闭环验收...")
	}

	verifyReport, verifyErr := drv.Verify(ctx, spec, sink)
	if verifyReport != nil {
		o.mu.Lock()
		if o.currentJob != nil && o.currentJob.JobID == jobID {
			o.currentJob.Verification = verifyReport
			o.currentJob.UpdatedAt = time.Now().UTC()
		}
		o.mu.Unlock()
		o.events.Publish(Event{
			JobID:   jobID,
			Type:    EventVerify,
			Phase:   PhaseVerifying,
			Message: "三灯闭环探测已完成",
			Payload: verifyReport,
		})
	}
	if verifyErr != nil {
		o.failJob(jobID, verifyErr.Error())
		return
	}

	if spec.LocalMode {
		o.writeLocalInstallManifest(spec)
	}

	o.mu.Lock()
	var finalSnap *JobSnapshot
	if o.currentJob != nil && o.currentJob.JobID == jobID {
		o.phase = PhaseCompleted
		o.currentJob.Phase = PhaseCompleted
		o.currentJob.ProgressPct = 100
		o.currentJob.UpdatedAt = time.Now().UTC()
		o.cancelFn = nil
		finalSnap = cloneJobSnapshot(o.currentJob)
		o.saveCheckpoint(finalSnap)
	}
	o.mu.Unlock()

	if finalSnap != nil {
		o.events.Publish(Event{
			JobID:       jobID,
			Type:        EventDone,
			Phase:       PhaseCompleted,
			ProgressPct: 100,
			Message:     "部署与宿主共生验收全部通过",
			Payload:     finalSnap,
		})
	}
}

// StartRollback 对处于 failed 状态的作业执行对称无残留回滚
func (o *Orchestrator) StartRollback(jobID string, spec TargetSpec) (*JobSnapshot, error) {
	o.mu.Lock()
	if o.currentJob == nil || (jobID != "" && o.currentJob.JobID != jobID) {
		o.mu.Unlock()
		return nil, ErrJobNotFound
	}
	if !CanTransition(o.phase, PhaseRollingBack) {
		o.mu.Unlock()
		return nil, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.phase, PhaseRollingBack)
	}
	targetJobID := o.currentJob.JobID
	platform := o.currentJob.Platform
	receipt := o.currentJob.Receipt
	if spec.Platform == "" {
		spec.Platform = platform
	}

	drv, err := o.registry.Get(platform)
	if err != nil {
		o.mu.Unlock()
		return nil, err
	}

	rbCtx, cancel := context.WithCancel(context.Background())
	o.phase = PhaseRollingBack
	o.currentJob.Phase = PhaseRollingBack
	o.currentJob.LastError = ""
	o.currentJob.UpdatedAt = time.Now().UTC()
	o.cancelFn = cancel
	snap := cloneJobSnapshot(o.currentJob)
	o.mu.Unlock()

	o.events.RegisterSecrets(spec.Secrets()...)
	o.saveCheckpoint(snap)

	sink := &jobEventSink{
		orch:  o,
		jobID: targetJobID,
	}
	sink.OnPhase(PhaseRollingBack, "正在对称撤回已下发的变更与路由规则...")

	netutil.SafeGo("deployer-rollback-"+targetJobID, func() {
		defer func() {
			o.events.ClearSecrets()
			if r := recover(); r != nil {
				o.failJob(targetJobID, fmt.Sprintf("rollback panic recovered: %v", r))
			}
		}()

		if rbErr := drv.Rollback(rbCtx, spec, receipt, sink); rbErr != nil {
			o.failJob(targetJobID, fmt.Sprintf("回滚未完全成功: %v", rbErr))
			return
		}

		o.mu.Lock()
		var doneSnap *JobSnapshot
		if o.currentJob != nil && o.currentJob.JobID == targetJobID {
			o.phase = PhaseRolledBack
			o.currentJob.Phase = PhaseRolledBack
			o.currentJob.ProgressPct = 0
			for i := range o.currentJob.Steps {
				if o.currentJob.Steps[i].Status == StepSucceeded || o.currentJob.Steps[i].Status == StepFailed {
					o.currentJob.Steps[i].Status = StepRolledBack
				}
			}
			o.currentJob.UpdatedAt = time.Now().UTC()
			o.cancelFn = nil
			doneSnap = cloneJobSnapshot(o.currentJob)
			o.saveCheckpoint(doneSnap)
		}
		o.mu.Unlock()

		if doneSnap != nil {
			o.events.Publish(Event{
				JobID:   targetJobID,
				Type:    EventDone,
				Phase:   PhaseRolledBack,
				Message: "已对称撤回变更，宿主环境恢复原状",
				Payload: doneSnap,
			})
		}
	})

	return snap, nil
}

func (o *Orchestrator) transitionActiveJob(jobID string, next JobPhase, progress int) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.currentJob == nil || o.currentJob.JobID != jobID {
		return ErrJobNotFound
	}
	if o.phase != next && !CanTransition(o.phase, next) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, o.phase, next)
	}
	o.phase = next
	o.currentJob.Phase = next
	if progress > o.currentJob.ProgressPct {
		o.currentJob.ProgressPct = progress
	}
	o.currentJob.UpdatedAt = time.Now().UTC()
	return nil
}

func (o *Orchestrator) failJob(jobID, reason string) {
	reason = o.events.Scrub(reason)
	o.mu.Lock()
	var snap *JobSnapshot
	if o.currentJob != nil && o.currentJob.JobID == jobID {
		o.phase = PhaseFailed
		o.currentJob.Phase = PhaseFailed
		o.currentJob.LastError = reason
		now := time.Now().UTC()
		for i := range o.currentJob.Steps {
			if o.currentJob.Steps[i].Status == StepRunning {
				o.currentJob.Steps[i].Status = StepFailed
				o.currentJob.Steps[i].Message = reason
				o.currentJob.Steps[i].FinishedAt = &now
				if o.currentJob.Steps[i].StartedAt != nil {
					o.currentJob.Steps[i].DurationMs = now.Sub(*o.currentJob.Steps[i].StartedAt).Milliseconds()
				}
			}
		}
		o.currentJob.UpdatedAt = now
		o.cancelFn = nil
		snap = cloneJobSnapshot(o.currentJob)
		o.saveCheckpoint(snap)
	}
	o.mu.Unlock()

	if snap != nil {
		o.events.Publish(Event{
			JobID:   jobID,
			Type:    EventError,
			Phase:   PhaseFailed,
			Level:   "error",
			Message: reason,
			Payload: snap,
		})
	}
}

func (o *Orchestrator) writeLocalInstallManifest(spec TargetSpec) {
	layout, err := config.EnsureStoreLayout(o.workDir)
	if err != nil {
		return
	}
	port := spec.ListenPort
	if port <= 0 {
		port = config.DefaultPort
	}
	_ = config.SaveInstallManifest(layout.ManifestPath, &config.InstallManifest{
		Version:      o.version,
		PlatformID:   string(spec.Platform),
		DeployMethod: "deployer",
		InstallDir:   layout.WorkDir,
		StorageMode:  layout.Mode,
		StoreDir:     layout.StoreDir,
		DataDir:      layout.DataDir,
		EtcDir:       layout.EtcDir,
		ListenPort:   port,
	})
}

func (o *Orchestrator) checkpointPath() string {
	return filepath.Join(o.storeLayout.DataDir, jobCheckpointFile)
}

func (o *Orchestrator) saveCheckpoint(snap *JobSnapshot) {
	if snap == nil {
		return
	}
	snapCopy := cloneJobSnapshot(snap)
	snapCopy.Target = snapCopy.Target.Redacted()
	raw, err := json.MarshalIndent(snapCopy, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	_ = config.WriteFileAtomic(o.checkpointPath(), raw, 0644)
}

func (o *Orchestrator) restoreCheckpoint() {
	raw, err := os.ReadFile(o.checkpointPath())
	if err != nil {
		return
	}
	var snap JobSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return
	}
	snap.Target = snap.Target.Redacted()
	// 若上次进程在编排中途异常中断，恢复时收敛为 failed 以便用户重试或对称回滚
	if !snap.Phase.IsTerminal() {
		snap.Phase = PhaseFailed
		if snap.LastError == "" {
			snap.LastError = "守护进程在部署执行期间重启，已安全中断，可重试或执行回滚"
		}
	}
	o.currentJob = &snap
	o.phase = snap.Phase
}

type jobEventSink struct {
	orch  *Orchestrator
	jobID string
}

func (s *jobEventSink) OnPhase(phase JobPhase, message string) {
	_ = s.orch.transitionActiveJob(s.jobID, phase, -1)
	s.orch.events.Publish(Event{
		JobID:   s.jobID,
		Type:    EventPhase,
		Phase:   phase,
		Level:   "info",
		Message: message,
	})
}

func (s *jobEventSink) OnStepStart(stepID, title string) {
	now := time.Now().UTC()
	s.orch.mu.Lock()
	if s.orch.currentJob != nil && s.orch.currentJob.JobID == s.jobID {
		found := false
		for i := range s.orch.currentJob.Steps {
			if s.orch.currentJob.Steps[i].StepID == stepID {
				s.orch.currentJob.Steps[i].Status = StepRunning
				if title != "" {
					s.orch.currentJob.Steps[i].Title = title
				}
				s.orch.currentJob.Steps[i].StartedAt = &now
				found = true
				break
			}
		}
		if !found {
			s.orch.currentJob.Steps = append(s.orch.currentJob.Steps, StepState{
				StepID:    stepID,
				Title:     title,
				Phase:     s.orch.phase,
				Status:    StepRunning,
				StartedAt: &now,
			})
		}
		s.orch.currentJob.UpdatedAt = now
	}
	s.orch.mu.Unlock()

	s.orch.events.Publish(Event{
		JobID:      s.jobID,
		Type:       EventStep,
		StepID:     stepID,
		StepStatus: StepRunning,
		Level:      "info",
		Message:    title,
	})
}

func (s *jobEventSink) OnStepDone(stepID, message string) {
	s.finishStep(stepID, StepSucceeded, message)
}

func (s *jobEventSink) OnStepSkipped(stepID, reason string) {
	s.finishStep(stepID, StepSkipped, reason)
}

func (s *jobEventSink) OnStepFailed(stepID string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	s.finishStep(stepID, StepFailed, msg)
}

func (s *jobEventSink) finishStep(stepID string, status StepStatus, message string) {
	message = s.orch.events.Scrub(message)
	now := time.Now().UTC()
	s.orch.mu.Lock()
	if s.orch.currentJob != nil && s.orch.currentJob.JobID == s.jobID {
		for i := range s.orch.currentJob.Steps {
			if s.orch.currentJob.Steps[i].StepID == stepID {
				s.orch.currentJob.Steps[i].Status = status
				s.orch.currentJob.Steps[i].Message = message
				s.orch.currentJob.Steps[i].FinishedAt = &now
				if s.orch.currentJob.Steps[i].StartedAt != nil {
					s.orch.currentJob.Steps[i].DurationMs = now.Sub(*s.orch.currentJob.Steps[i].StartedAt).Milliseconds()
				}
				break
			}
		}
		s.orch.currentJob.UpdatedAt = now
	}
	s.orch.mu.Unlock()

	lvl := "info"
	if status == StepFailed {
		lvl = "error"
	}
	s.orch.events.Publish(Event{
		JobID:      s.jobID,
		Type:       EventStep,
		StepID:     stepID,
		StepStatus: status,
		Level:      lvl,
		Message:    message,
	})
}

func (s *jobEventSink) Logf(level, format string, args ...any) {
	if level == "" {
		level = "info"
	}
	s.orch.events.Publish(Event{
		JobID:   s.jobID,
		Type:    EventLog,
		Level:   level,
		Message: fmt.Sprintf(format, args...),
	})
}

func (s *jobEventSink) SetProgress(pct int) {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	s.orch.mu.Lock()
	if s.orch.currentJob != nil && s.orch.currentJob.JobID == s.jobID {
		s.orch.currentJob.ProgressPct = pct
		s.orch.currentJob.UpdatedAt = time.Now().UTC()
	}
	s.orch.mu.Unlock()

	s.orch.events.Publish(Event{
		JobID:       s.jobID,
		Type:        EventProgress,
		ProgressPct: pct,
	})
}

func cloneJobSnapshot(src *JobSnapshot) *JobSnapshot {
	if src == nil {
		return nil
	}
	cp := *src
	cp.Target = src.Target.Redacted()
	cp.LastError = ScrubSensitiveText(cp.LastError)
	if len(src.Steps) > 0 {
		cp.Steps = make([]StepState, len(src.Steps))
		for i, st := range src.Steps {
			st.Message = ScrubSensitiveText(st.Message)
			cp.Steps[i] = st
		}
	}
	if src.Receipt != nil {
		rcp := *src.Receipt
		rcp.PanelURL = ScrubSensitiveText(rcp.PanelURL)
		if len(src.Receipt.CreatedPaths) > 0 {
			rcp.CreatedPaths = append([]string{}, src.Receipt.CreatedPaths...)
		}
		if len(src.Receipt.AppliedHostRules) > 0 {
			rcp.AppliedHostRules = append([]string{}, src.Receipt.AppliedHostRules...)
		}
		if len(src.Receipt.Metadata) > 0 {
			rcp.Metadata = make(map[string]string, len(src.Receipt.Metadata))
			for k, v := range src.Receipt.Metadata {
				rcp.Metadata[k] = v
			}
		}
		cp.Receipt = &rcp
	}
	if src.Verification != nil {
		vr := *src.Verification
		cp.Verification = &vr
	}
	return &cp
}

func detectLocalSubnetCIDR(localIP string) string {
	ip := net.ParseIP(strings.TrimSpace(localIP))
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		if ipNet.IP.Equal(v4) {
			network := v4.Mask(ipNet.Mask)
			ones, bits := ipNet.Mask.Size()
			if ones > 0 && bits == 32 {
				return fmt.Sprintf("%s/%d", network.String(), ones)
			}
		}
	}
	return ""
}

func newShortID(prefix string) string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "-" + hex.EncodeToString(b)
}
