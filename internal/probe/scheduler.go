package probe

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zyeyefyass/CubeX/internal/clashapi"
)

// SchedulerConfig defines parameters for closed-loop EWMA route arbitration.
type SchedulerConfig struct {
	ClashAPIBase      string        // e.g. "http://127.0.0.1:9090"
	ClashAPISecret    string        // optional Bearer Token
	ProbeTargetURL    string        // default "https://www.gstatic.com/generate_204"
	TickInterval      time.Duration // scheduling cycle, default 12s
	ProbeTimeout      time.Duration // per-node probe timeout, default 2500ms
	MaxConcurrency    int           // maximum concurrent active probes, default 4 (keeps memory ~35MB)
	HotStandbyCount   int           // T1 hot-standby top candidates count, default 3
	ColdBatchSize     int           // T2 cold-pool sweep count per tick, default 2
	SwitchMarginMs    int           // proactive absolute improvement margin, default 25ms
	SwitchMarginRatio float64       // proactive relative improvement ratio, default 0.18 (18%)
	SwitchCooldown    time.Duration // per-group proactive switch cooldown, default 60s
	ManagedGroups     []string      // explicit groups to manage (empty = auto-detect non-excluded URLTest/Fallback groups only)
	EscapeCooldown    time.Duration // cooldown between all-dead region escapes per top-level Selector (default 5m)
	ReadinessCheck    func() bool   // optional startup readiness gate; skips probing cleanly until true
	StartupGrace      time.Duration // grace period suppressing transient startup connection errors (default 30s)
}

// SwitchEvent records an audited closed-loop proxy routing transition.
type SwitchEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Group     string    `json:"group"`
	FromNode  string    `json:"from_node"`
	ToNode    string    `json:"to_node"`
	Reason    string    `json:"reason"`
	Emergency bool      `json:"emergency"`
}

// EWMAScheduler provides microsecond-precision adaptive closed-loop route optimization.
type EWMAScheduler struct {
	cfg              SchedulerConfig
	ewma             *EWMAManager
	api              *clashapi.Client
	sem              chan struct{}
	mu               sync.Mutex
	coldCursors      map[string]int       // tracks ring cursor position per policy group
	groupSwitchAt    map[string]time.Time // tracks last switch timestamp per policy group
	escapeCooldownAt map[string]time.Time // tracks last all-dead region escape timestamp per top-level Selector
	regionDeadStreak map[string]int       // consecutive cycles each regional sub-group was confirmed all-dead
	penalizedUntil   map[string]time.Time // tracks temporary blackhole penalty expiration per node (default 300s)
	pausedUntil      atomic.Int64         // kernel switchover silence barrier timestamp (UnixNano)
	startedAt        time.Time
	consecutiveFails int
	backoffTicks     int
	everSucceeded    bool
	lastErrLogAt     time.Time
	circuitBreaker   *PassiveCircuitBreaker
	triangleEngine   *TriangleEngine
	protectedNodes   func() map[string]bool
	onSwitch         func(ev SwitchEvent)
}

func (s *EWMAScheduler) logErrorThrottled(action string, err error) {
	if err == nil {
		return
	}
	now := time.Now()
	s.mu.Lock()
	shouldLog := s.lastErrLogAt.IsZero() || now.Sub(s.lastErrLogAt) >= 30*time.Second
	if shouldLog {
		s.lastErrLogAt = now
	}
	s.mu.Unlock()
	if shouldLog {
		log.Printf("⚠️ [EWMAScheduler] %s: %v", action, err)
	}
}

// SetCircuitBreaker 注入被动流量遥测熔断器
func (s *EWMAScheduler) SetCircuitBreaker(cb *PassiveCircuitBreaker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.circuitBreaker = cb
}

// SetDegradeHooks injects the composite scoring engine and protected-node lookup
// (chain relays/landings and per-device node bindings must never be silently pruned).
func (s *EWMAScheduler) SetDegradeHooks(te *TriangleEngine, protectedFn func() map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.triangleEngine = te
	s.protectedNodes = protectedFn
}

// NewEWMAScheduler constructs an initialized EWMAScheduler.
func NewEWMAScheduler(cfg SchedulerConfig, ewma *EWMAManager, onSwitch func(SwitchEvent)) *EWMAScheduler {
	if cfg.ProbeTargetURL == "" {
		cfg.ProbeTargetURL = "https://www.gstatic.com/generate_204"
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = 12 * time.Second
	}
	if cfg.ProbeTimeout <= 0 {
		cfg.ProbeTimeout = 2500 * time.Millisecond
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = 4
	}
	if cfg.HotStandbyCount <= 0 {
		cfg.HotStandbyCount = 3
	}
	if cfg.ColdBatchSize <= 0 {
		cfg.ColdBatchSize = 2
	}
	if cfg.SwitchMarginMs <= 0 {
		cfg.SwitchMarginMs = 25
	}
	if cfg.SwitchMarginRatio <= 0 {
		cfg.SwitchMarginRatio = 0.18
	}
	if cfg.SwitchCooldown <= 0 {
		cfg.SwitchCooldown = 60 * time.Second
	}
	if cfg.StartupGrace <= 0 {
		cfg.StartupGrace = 30 * time.Second
	}
	if cfg.EscapeCooldown <= 0 {
		cfg.EscapeCooldown = 5 * time.Minute
	}

	tr := &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	}

	apiClient := clashapi.NewClient(cfg.ClashAPIBase, cfg.ClashAPISecret, &http.Client{
		Transport: tr,
		Timeout:   cfg.ProbeTimeout + 1*time.Second,
	})
	cfg.ClashAPIBase = apiClient.BaseURL

	return &EWMAScheduler{
		cfg:              cfg,
		ewma:             ewma,
		api:              apiClient,
		sem:              make(chan struct{}, cfg.MaxConcurrency),
		coldCursors:      make(map[string]int),
		groupSwitchAt:    make(map[string]time.Time),
		escapeCooldownAt: make(map[string]time.Time),
		regionDeadStreak: make(map[string]int),
		penalizedUntil:   make(map[string]time.Time),
		startedAt:        time.Now(),
		onSwitch:         onSwitch,
	}
}

// NotifyEngineSwitched pauses probing for 5 seconds during dual-engine hot-swap to avoid false alarms.
func (s *EWMAScheduler) NotifyEngineSwitched() {
	s.pausedUntil.Store(time.Now().Add(5 * time.Second).UnixNano())
}

// Run executes the continuous background closed-loop scheduling loop.
func (s *EWMAScheduler) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.TickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if time.Now().UnixNano() < s.pausedUntil.Load() {
				continue
			}
			if s.cfg.ReadinessCheck != nil && !s.cfg.ReadinessCheck() {
				continue
			}
			s.mu.Lock()
			skipTicks := s.backoffTicks
			if skipTicks > 0 {
				s.backoffTicks--
			}
			s.mu.Unlock()
			if skipTicks > 0 {
				continue
			}
			s.runSingleCycle(ctx)
		}
	}
}

type clashProxyItem = clashapi.ProxyEntry

// RunSingleCycle executes a single round of tiered sampling and closed-loop routing evaluation (public for testing).
func (s *EWMAScheduler) RunSingleCycle(ctx context.Context) {
	s.runSingleCycle(ctx)
}

func isTransientStartupConnErr(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "dial tcp") ||
		strings.Contains(lower, "eof") ||
		strings.Contains(lower, "context deadline exceeded")
}

func (s *EWMAScheduler) runSingleCycle(ctx context.Context) {
	if s.cfg.ReadinessCheck != nil && !s.cfg.ReadinessCheck() {
		return
	}

	s.mu.Lock()
	s.sweepPenaltiesLocked(time.Now())
	s.mu.Unlock()

	proxies, err := s.fetchProxiesSnapshot(ctx)
	if err != nil {
		s.mu.Lock()
		s.consecutiveFails++
		fails := s.consecutiveFails
		inStartupGrace := !s.everSucceeded && time.Since(s.startedAt) < s.cfg.StartupGrace
		// Exponential tick backoff: skip 1, 2, or 4 cycles during prolonged unavailability
		switch {
		case fails >= 3:
			s.backoffTicks = 4
		case fails == 2:
			s.backoffTicks = 2
		default:
			s.backoffTicks = 1
		}
		s.mu.Unlock()

		if inStartupGrace && isTransientStartupConnErr(err) {
			return
		}
		s.logErrorThrottled("拉取内核策略组快照失败", err)
		return
	}
	s.mu.Lock()
	s.consecutiveFails = 0
	s.backoffTicks = 0
	s.everSucceeded = true
	s.mu.Unlock()

	if len(proxies) == 0 {
		return
	}

	// Step 1: Collect managed groups and build deduplicated nodes to probe
	targetGroups := s.filterManagedGroups(proxies)
	if len(targetGroups) == 0 {
		return
	}

	nodesToProbe := make(map[string]struct{}, 16)
	allValidNodes := make(map[string]struct{}, len(proxies))

	for name, item := range proxies {
		if !isPolicyGroupType(item.Type) && !isBuiltInNode(name) {
			allValidNodes[name] = struct{}{}
		}
	}
	s.ewma.PruneStaleNodes(allValidNodes)

	for _, grp := range targetGroups {
		candidates := filterRealNodes(grp.All, proxies)
		if len(candidates) <= 1 {
			continue
		}
		batch := s.SelectTieredBatch(grp.Name, grp.Now, candidates)
		for _, nodeName := range batch {
			nodesToProbe[nodeName] = struct{}{}
		}
	}

	// Step 2: Rate-limited concurrent probe execution via semaphore
	var wg sync.WaitGroup
	for nodeName := range nodesToProbe {
		if ctx.Err() != nil || time.Now().UnixNano() < s.pausedUntil.Load() {
			break
		}
		wg.Add(1)
		go func(node string) {
			defer wg.Done()
			select {
			case s.sem <- struct{}{}:
				defer func() { <-s.sem }()
			case <-ctx.Done():
				return
			}

			delayMs, ok := s.probeNodeDelay(ctx, node)
			s.ewma.RecordSample(node, delayMs, ok)
			s.mu.Lock()
			te := s.triangleEngine
			s.mu.Unlock()
			if te != nil {
				te.RecordProbeOutcome(node, ok, delayMs)
			}
		}(nodeName)
	}
	wg.Wait()

	// Step 3: Evaluate dual-mode failover and optimization per switchable group
	// Note: Read-only URLTest / Fallback groups are still sampled in Step 2 above,
	// but Clash API PUT switching is strictly restricted to Selector groups to eliminate HTTP 400 log spam.
	for _, grp := range targetGroups {
		if time.Now().UnixNano() < s.pausedUntil.Load() {
			return
		}
		if !isManualSwitchableGroupType(grp.Type) {
			continue
		}
		candidates := filterRealNodes(grp.All, proxies)
		if len(candidates) <= 1 {
			continue
		}
		s.EvaluateAndSwitchGroup(ctx, grp.Name, grp.Now, candidates)
	}

	// Step 4: Detect regional sub-groups confirmed all-dead for >= 2 consecutive cycles
	// and temporarily fail over affected top-level Selector groups via Clash API runtime state only.
	if time.Now().UnixNano() >= s.pausedUntil.Load() {
		s.evaluateAllDeadRegionEscapeFromSnapshot(ctx, proxies)
	}
}

// SelectTieredBatch builds a T0(Active) + T1(Hot Standby Top-K) + T2(Cold Ring Sweep) batch (public for testing).
func (s *EWMAScheduler) SelectTieredBatch(groupName, activeNode string, candidates []string) []string {
	selected := make([]string, 0, 1+s.cfg.HotStandbyCount+s.cfg.ColdBatchSize)
	seen := make(map[string]struct{}, 8)

	addNode := func(n string) {
		if n == "" {
			return
		}
		if _, ok := seen[n]; !ok {
			seen[n] = struct{}{}
			selected = append(selected, n)
		}
	}

	// [T0 Active Sentinel] Always probe
	addNode(activeNode)

	// [T1 Hot Standby Layer] Top-K candidates by EWMA score
	ranked := s.ewma.RankNodes(candidates)
	for _, r := range ranked {
		if len(selected) >= 1+s.cfg.HotStandbyCount {
			break
		}
		addNode(r.NodeName)
	}

	// [T2 Cold Sweep Layer] Ring-cursor sharding
	s.mu.Lock()
	cursor := s.coldCursors[groupName]
	n := len(candidates)
	addedCold := 0
	if n > 0 {
		for i := 0; i < n && addedCold < s.cfg.ColdBatchSize; i++ {
			idx := (cursor + i) % n
			cand := candidates[idx]
			if _, exists := seen[cand]; !exists {
				addNode(cand)
				addedCold++
			}
		}
		s.coldCursors[groupName] = (cursor + s.cfg.ColdBatchSize) % n
	}
	s.mu.Unlock()

	return selected
}

// EvaluateAndSwitchGroup executes dual-mode switching logic (public for testing).
func (s *EWMAScheduler) EvaluateAndSwitchGroup(ctx context.Context, groupName, currentActive string, candidates []string) {
	effectiveCandidates := candidates
	s.mu.Lock()
	cb := s.circuitBreaker
	te := s.triangleEngine
	protFn := s.protectedNodes
	s.mu.Unlock()

	var protectedMap map[string]bool
	if protFn != nil {
		protectedMap = protFn()
	}

	if cb != nil {
		filtered := make([]string, 0, len(candidates))
		for _, c := range candidates {
			if !cb.IsNodeQuarantined(c) || (protectedMap != nil && protectedMap[c]) {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) > 0 {
			effectiveCandidates = filtered
		} else if len(candidates) > 0 {
			// [All-Tripped Fallback 全军覆没赦免兜底]
			// 遭遇上游闪断全员熔断时，绝不允许候选池为空死锁，强行选取历史 EWMA 评分最佳 Top 1 赦免放行
			effectiveCandidates = candidates
			rankedAll := s.ewma.RankNodes(candidates)
			if len(rankedAll) > 0 {
				cb.ResetNode(rankedAll[0].NodeName)
			}
		}
	}

	if te != nil && len(effectiveCandidates) > 1 {
		effectiveCandidates, _, _ = FilterDegradedCandidates(
			effectiveCandidates,
			func(name string) bool { return te.IsNodeDegraded(name, cb) },
			func(name string) bool { return protectedMap != nil && protectedMap[name] },
			2,
		)
	}

	ranked := s.ewma.RankNodes(effectiveCandidates)
	if len(ranked) == 0 || !ranked[0].HasSample || ranked[0].ConsecutiveFails > 0 {
		return
	}

	best := ranked[0]
	if best.NodeName == currentActive {
		return
	}

	curStat, hasCur := s.ewma.GetNodeSnapshot(currentActive)

	// [Mode A: Fast-Failover Emergency] Active node failed >= 2 times, bypass cooldown immediately
	if !hasCur || curStat.ConsecutiveFails >= 2 {
		reason := fmt.Sprintf("原线路连续多次超时（%d 次），已紧急切往更稳定的低延迟线路「%s」（综合延迟约 %dms）",
			curStat.ConsecutiveFails, best.NodeName, best.EffectiveDelay)
		if err := s.switchClashGroup(ctx, groupName, best.NodeName); err != nil {
			s.logErrorThrottled(fmt.Sprintf("紧急切换策略组 [%s -> %s] 失败", groupName, best.NodeName), err)
		} else {
			s.recordSwitch(groupName, currentActive, best.NodeName, reason, true)
		}
		return
	}

	// [Mode B: Proactive Hysteresis Optimization] Check cooldown and 3-stage threshold
	s.mu.Lock()
	lastSwitched := s.groupSwitchAt[groupName]
	s.mu.Unlock()
	if !lastSwitched.IsZero() && time.Since(lastSwitched) < s.cfg.SwitchCooldown {
		return
	}

	should, reason := s.ewma.ShouldSwitch(
		currentActive,
		best.NodeName,
		s.cfg.SwitchMarginMs,
		s.cfg.SwitchMarginRatio,
		s.cfg.SwitchCooldown,
	)
	if !should {
		return
	}

	if err := s.switchClashGroup(ctx, groupName, best.NodeName); err != nil {
		s.logErrorThrottled(fmt.Sprintf("主动优化切换策略组 [%s -> %s] 失败", groupName, best.NodeName), err)
	} else {
		s.recordSwitch(groupName, currentActive, best.NodeName, reason, false)
	}
}

func (s *EWMAScheduler) recordSwitch(group, from, to, reason string, emergency bool) {
	s.mu.Lock()
	s.groupSwitchAt[group] = time.Now()
	s.mu.Unlock()

	s.ewma.MarkGroupSwitched(to)
	if s.onSwitch != nil {
		s.onSwitch(SwitchEvent{
			Timestamp: time.Now(),
			Group:     group,
			FromNode:  from,
			ToNode:    to,
			Reason:    reason,
			Emergency: emergency,
		})
	}
}

func (s *EWMAScheduler) probeNodeDelay(ctx context.Context, nodeName string) (int, bool) {
	if s.api == nil {
		return 0, false
	}
	return s.api.ProbeNodeDelay(ctx, nodeName, s.cfg.ProbeTargetURL, s.cfg.ProbeTimeout)
}

func (s *EWMAScheduler) switchClashGroup(ctx context.Context, groupName, targetNode string) error {
	if s.api == nil || s.api.BaseURL == "" {
		return nil
	}
	return s.api.SwitchProxy(ctx, groupName, targetNode)
}

func (s *EWMAScheduler) fetchProxiesSnapshot(ctx context.Context) (map[string]clashProxyItem, error) {
	if s.api == nil || s.api.BaseURL == "" {
		return nil, fmt.Errorf("clash api base url is empty")
	}
	return s.api.GetProxies(ctx)
}

func isExcludedFromEWMA(name string) bool {
	if name == "" || name == "GLOBAL" || name == "🎯 国内流量" || name == "🎯 全球直连" || name == "🛑 广告拦截" {
		return true
	}
	return strings.Contains(name, "国内") ||
		strings.Contains(name, "直连") ||
		strings.Contains(name, "容灾") ||
		strings.Contains(name, "广告")
}

func (s *EWMAScheduler) filterManagedGroups(proxies map[string]clashProxyItem) []clashProxyItem {
	managedSet := make(map[string]struct{}, len(s.cfg.ManagedGroups))
	for _, g := range s.cfg.ManagedGroups {
		managedSet[g] = struct{}{}
	}

	out := make([]clashProxyItem, 0, 4)
	for name, item := range proxies {
		if isExcludedFromEWMA(name) {
			continue
		}
		isURLTest := strings.EqualFold(item.Type, "URLTest")
		isFallback := strings.EqualFold(item.Type, "Fallback")
		isSelector := strings.EqualFold(item.Type, "Selector")
		if !isURLTest && !isFallback && !isSelector {
			continue
		}

		if len(managedSet) == 0 {
			// 自动探测模式：仅接管 URLTest / Fallback 组，绝不篡改任何手动 Selector 组
			if !isURLTest && !isFallback {
				continue
			}
		} else {
			if _, ok := managedSet[name]; !ok {
				continue
			}
			// 显式白名单模式：允许 URLTest / Fallback，以及兼容 sing-box 将 *故转 组编译为 Selector 的场景
			if isSelector && !strings.Contains(name, "故转") {
				continue
			}
		}
		if item.Name == "" {
			item.Name = name
		}
		out = append(out, item)
	}
	return out
}

func filterRealNodes(all []string, proxies map[string]clashProxyItem) []string {
	out := make([]string, 0, len(all))
	for _, name := range all {
		if isBuiltInNode(name) {
			continue
		}
		if p, ok := proxies[name]; ok && !isPolicyGroupType(p.Type) {
			out = append(out, name)
		}
	}
	return out
}

func isManualSwitchableGroupType(t string) bool {
	return strings.EqualFold(strings.TrimSpace(t), "Selector")
}

func isRegionPolicySubGroupName(name string) bool {
	return strings.HasSuffix(name, "自动") || strings.HasSuffix(name, "故转")
}

// EvaluateAllDeadRegionEscape fetches a fresh Clash API snapshot and switches top-level Selector groups
// whose currently active regional sub-group is confirmed all-dead for >= 2 consecutive cycles.
func (s *EWMAScheduler) EvaluateAllDeadRegionEscape(ctx context.Context) int {
	if s == nil || time.Now().UnixNano() < s.pausedUntil.Load() {
		return 0
	}
	if s.cfg.ReadinessCheck != nil && !s.cfg.ReadinessCheck() {
		return 0
	}
	proxies, err := s.fetchProxiesSnapshot(ctx)
	if err != nil || len(proxies) == 0 {
		return 0
	}
	return s.evaluateAllDeadRegionEscapeFromSnapshot(ctx, proxies)
}

func (s *EWMAScheduler) isNodeHealthyInSnapshot(nodeName string, entry clashProxyItem) (healthy bool, dead bool) {
	var ewmaHealthy, ewmaDead bool
	if s.ewma != nil {
		if snap, hasSnap := s.ewma.GetNodeSnapshot(nodeName); hasSnap {
			if snap.ConsecutiveFails == 0 {
				ewmaHealthy = true
			} else if snap.ConsecutiveFails >= 1 {
				ewmaDead = true
			}
		}
	}
	apiHealthy := (entry.Alive != nil && *entry.Alive) || (len(entry.History) > 0 && entry.History[len(entry.History)-1].Delay > 0)
	apiDead := (entry.Alive != nil && !*entry.Alive) || (len(entry.History) > 0 && entry.History[len(entry.History)-1].Delay <= 0)
	if ewmaHealthy || apiHealthy {
		return true, false
	}
	if ewmaDead || apiDead {
		return false, true
	}
	return false, false
}

func (s *EWMAScheduler) isRegionGroupAllDead(sub clashProxyItem, proxies map[string]clashProxyItem) bool {
	realMembers := filterRealNodes(sub.All, proxies)
	if len(realMembers) == 0 {
		return false
	}
	for _, member := range realMembers {
		healthy, dead := s.isNodeHealthyInSnapshot(member, proxies[member])
		if healthy || !dead {
			return false
		}
	}
	return true
}

func (s *EWMAScheduler) isEscapeGroupHealthy(grpName string, proxies map[string]clashProxyItem) bool {
	grp, ok := proxies[grpName]
	if !ok {
		return false
	}
	if grp.Alive != nil && !*grp.Alive {
		return false
	}
	realMembers := filterRealNodes(grp.All, proxies)
	if len(realMembers) == 0 {
		return false
	}
	for _, member := range realMembers {
		if healthy, _ := s.isNodeHealthyInSnapshot(member, proxies[member]); healthy {
			return true
		}
	}
	return false
}

func (s *EWMAScheduler) pickHealthyRegionEscapeTarget(currentSub string, allowed []string, proxies map[string]clashProxyItem) string {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, cand := range allowed {
		allowedSet[cand] = struct{}{}
	}
	// 1. Prefer the matching region disaster group if present and healthy
	prefix := strings.TrimSuffix(strings.TrimSuffix(currentSub, "自动"), "故转")
	if prefix != "" {
		disasterName := prefix + "容灾"
		if _, ok := allowedSet[disasterName]; ok && s.isEscapeGroupHealthy(disasterName, proxies) {
			return disasterName
		}
	}
	// 2. Otherwise select best healthy regional auto group according to preference priority
	priorityTokens := [][]string{
		{"🇯🇵", "日本"},
		{"🇸🇬", "新加坡"},
		{"🇺🇸", "美国"},
		{"🏠", "自建"},
	}
	for _, tokens := range priorityTokens {
		for _, cand := range allowed {
			if cand == currentSub || isExcludedFromEWMA(cand) || !strings.HasSuffix(cand, "自动") {
				continue
			}
			for _, tok := range tokens {
				if strings.Contains(cand, tok) && s.isEscapeGroupHealthy(cand, proxies) {
					return cand
				}
			}
		}
	}
	for _, cand := range allowed {
		if cand == currentSub || isExcludedFromEWMA(cand) || !strings.HasSuffix(cand, "自动") {
			continue
		}
		if s.isEscapeGroupHealthy(cand, proxies) {
			return cand
		}
	}
	return ""
}

func (s *EWMAScheduler) evaluateAllDeadRegionEscapeFromSnapshot(ctx context.Context, proxies map[string]clashProxyItem) int {
	allDeadReady := make(map[string]bool)
	s.mu.Lock()
	if s.regionDeadStreak == nil {
		s.regionDeadStreak = make(map[string]int)
	}
	if s.escapeCooldownAt == nil {
		s.escapeCooldownAt = make(map[string]time.Time)
	}
	seenSub := make(map[string]struct{})
	for name, item := range proxies {
		if !isPolicyGroupType(item.Type) || !isRegionPolicySubGroupName(name) || isExcludedFromEWMA(name) {
			continue
		}
		seenSub[name] = struct{}{}
		if s.isRegionGroupAllDead(item, proxies) {
			if s.regionDeadStreak[name] < 100 {
				s.regionDeadStreak[name]++
			}
			if s.regionDeadStreak[name] >= 2 {
				allDeadReady[name] = true
			}
		} else {
			s.regionDeadStreak[name] = 0
		}
	}
	for k := range s.regionDeadStreak {
		if _, ok := seenSub[k]; !ok {
			delete(s.regionDeadStreak, k)
		}
	}
	s.mu.Unlock()

	if len(allDeadReady) == 0 {
		return 0
	}

	escapeCooldown := s.cfg.EscapeCooldown
	if escapeCooldown <= 0 {
		escapeCooldown = 5 * time.Minute
	}

	escaped := 0
	for name, item := range proxies {
		if ctx.Err() != nil {
			break
		}
		if !strings.EqualFold(item.Type, "Selector") || isExcludedFromEWMA(name) || isRegionPolicySubGroupName(name) {
			continue
		}
		currentSub := item.Now
		if currentSub == "" || !allDeadReady[currentSub] {
			continue
		}

		s.mu.Lock()
		lastEsc := s.escapeCooldownAt[name]
		s.mu.Unlock()
		if !lastEsc.IsZero() && time.Since(lastEsc) < escapeCooldown {
			continue
		}

		target := s.pickHealthyRegionEscapeTarget(currentSub, item.All, proxies)
		if target == "" || target == currentSub {
			continue
		}

		reason := fmt.Sprintf("所选地区组「%s」全部节点连续不可达，已临时跨区切换至健康备选「%s」（不覆盖已保存的默认地区偏好）", currentSub, target)
		if err := s.switchClashGroup(ctx, name, target); err != nil {
			s.logErrorThrottled(fmt.Sprintf("地区全灭跨区逃生 [%s: %s -> %s] 失败", name, currentSub, target), err)
			continue
		}

		s.mu.Lock()
		s.escapeCooldownAt[name] = time.Now()
		s.mu.Unlock()
		s.recordSwitch(name, currentSub, target, reason, true)
		escaped++
	}
	return escaped
}

func isPolicyGroupType(t string) bool {
	switch strings.ToLower(t) {
	case "selector", "urltest", "fallback", "loadbalance", "relay":
		return true
	default:
		return false
	}
}

func isBuiltInNode(name string) bool {
	switch strings.ToUpper(name) {
	case "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL":
		return true
	default:
		return false
	}
}

// sweepPenaltiesLocked clears expired node penalties and restores their candidate eligibility in EWMA.
func (s *EWMAScheduler) sweepPenaltiesLocked(now time.Time) {
	if s.penalizedUntil == nil {
		return
	}
	for node, until := range s.penalizedUntil {
		if now.After(until) {
			delete(s.penalizedUntil, node)
			if s.ewma != nil {
				s.ewma.ResetPenalty(node)
			}
		}
	}
}

// IsNodePenalized checks if a node is currently under temporary blackhole quarantine.
func (s *EWMAScheduler) IsNodePenalized(nodeName string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepPenaltiesLocked(time.Now())
	if s.penalizedUntil == nil {
		return false
	}
	_, penalized := s.penalizedUntil[nodeName]
	return penalized
}

// SetNodePenalizedForTest configures a custom penalty expiration timestamp for testing.
func (s *EWMAScheduler) SetNodePenalizedForTest(nodeName string, until time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.penalizedUntil == nil {
		s.penalizedUntil = make(map[string]time.Time)
	}
	s.penalizedUntil[nodeName] = until
}

// PenalizeAndRotateNode penalizes a specific failing node across all managed groups currently selecting it
// and immediately rotates to the best non-quarantined backup node. If every candidate is under cooldown,
// it halts rotation cleanly to prevent all-down ping-pong storms.
func (s *EWMAScheduler) PenalizeAndRotateNode(nodeName, reason string, cooldown time.Duration) (rotatedGroups []string, nextNode string) {
	if nodeName == "" {
		return nil, ""
	}
	if cooldown <= 0 {
		cooldown = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	proxies, err := s.fetchProxiesSnapshot(ctx)
	if err != nil {
		s.logErrorThrottled("被动熔断轮换拉取内核节点快照失败", err)
		return nil, ""
	}
	groups := s.filterManagedGroups(proxies)
	if len(groups) == 0 {
		return nil, ""
	}

	now := time.Now()
	s.mu.Lock()
	s.sweepPenaltiesLocked(now)
	if s.penalizedUntil == nil {
		s.penalizedUntil = make(map[string]time.Time)
	}
	s.penalizedUntil[nodeName] = now.Add(cooldown)
	s.mu.Unlock()

	if s.ewma != nil {
		s.ewma.RecordSample(nodeName, 9999, false)
		s.ewma.RecordSample(nodeName, 9999, false)
	}

	isCandidateBlocked := func(cand string) bool {
		if cand == nodeName {
			return true
		}
		if s.circuitBreaker != nil && s.circuitBreaker.IsNodeQuarantined(cand) {
			return true
		}
		s.mu.Lock()
		until, ok := s.penalizedUntil[cand]
		s.mu.Unlock()
		return ok && time.Now().Before(until)
	}

	for _, g := range groups {
		if !isManualSwitchableGroupType(g.Type) {
			continue
		}
		if g.Now != nodeName || len(g.All) <= 1 {
			continue
		}
		realCandidates := filterRealNodes(g.All, proxies)
		if len(realCandidates) <= 1 {
			continue
		}

		chosen := ""
		if s.ewma != nil {
			for _, cand := range s.ewma.RankNodes(realCandidates) {
				if !isCandidateBlocked(cand.NodeName) {
					chosen = cand.NodeName
					break
				}
			}
		}
		if chosen == "" {
			for _, cand := range realCandidates {
				if !isCandidateBlocked(cand) {
					chosen = cand
					break
				}
			}
		}
		if chosen == "" {
			// All candidates are quarantined/cooling: stop rotating to prevent ping-pong storm.
			continue
		}

		if err := s.switchClashGroup(ctx, g.Name, chosen); err != nil {
			s.logErrorThrottled(fmt.Sprintf("被动熔断切换策略组 [%s -> %s] 失败", g.Name, chosen), err)
			continue
		}
		s.recordSwitch(g.Name, nodeName, chosen, reason, true)
		rotatedGroups = append(rotatedGroups, g.Name)
		if nextNode == "" {
			nextNode = chosen
		}
	}
	return rotatedGroups, nextNode
}

// PenalizeAndRotateActive applies an immediate failure penalty to the active node in managed groups
// and rotates to the best backup node to break out of a silent blackhole.
// The penalized node is placed under a 300-second cooling window after which candidate eligibility is restored.
func (s *EWMAScheduler) PenalizeAndRotateActive(reason string) (prevNode, nextNode string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	proxies, err := s.fetchProxiesSnapshot(ctx)
	if err != nil {
		s.logErrorThrottled("黑洞惩罚轮换拉取内核节点快照失败", err)
		return "", ""
	}
	groups := s.filterManagedGroups(proxies)
	if len(groups) == 0 {
		return "", ""
	}

	now := time.Now()
	s.mu.Lock()
	s.sweepPenaltiesLocked(now)
	s.mu.Unlock()

	for _, g := range groups {
		if !isManualSwitchableGroupType(g.Type) {
			continue
		}
		if g.Now == "" || len(g.All) <= 1 {
			continue
		}
		realCandidates := filterRealNodes(g.All, proxies)
		if len(realCandidates) <= 1 {
			continue
		}

		prevNode = g.Now
		// Penalize current active node heavily (consecutive fails and high penalty delay)
		if s.ewma != nil {
			s.ewma.RecordSample(g.Now, 9999, false)
			s.ewma.RecordSample(g.Now, 9999, false)
		}

		// Register 300-second automatic decay cooling window to prevent infinite blacklisting
		s.mu.Lock()
		if s.penalizedUntil == nil {
			s.penalizedUntil = make(map[string]time.Time)
		}
		s.penalizedUntil[g.Now] = time.Now().Add(300 * time.Second)
		s.mu.Unlock()

		var ranked []CandidateRank
		if s.ewma != nil {
			ranked = s.ewma.RankNodes(realCandidates)
		}

		// 仅在锁内筛选目标节点，锁外执行 HTTP 切换，避免持锁期间发生网络 IO 阻塞
		s.mu.Lock()
		for _, cand := range ranked {
			if cand.NodeName != g.Now {
				if until, ok := s.penalizedUntil[cand.NodeName]; ok && time.Now().Before(until) {
					continue // skip candidate in penalty cooling window
				}
				nextNode = cand.NodeName
				break
			}
		}

		// Fallback to first alternate node if EWMA ranking returned nothing
		if nextNode == "" {
			for _, cand := range realCandidates {
				if cand != g.Now {
					if until, ok := s.penalizedUntil[cand]; ok && time.Now().Before(until) {
						continue
					}
					nextNode = cand
					break
				}
			}
		}
		s.mu.Unlock()

		if nextNode != "" {
			if err := s.switchClashGroup(ctx, g.Name, nextNode); err != nil {
				s.logErrorThrottled(fmt.Sprintf("黑洞惩罚切换策略组 [%s -> %s] 失败", g.Name, nextNode), err)
			} else {
				s.recordSwitch(g.Name, g.Now, nextNode, reason, true)
			}
			break
		}
	}
	return prevNode, nextNode
}

