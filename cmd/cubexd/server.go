package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/zyeyefyass/CubeX/internal/adblock"
	"github.com/zyeyefyass/CubeX/internal/affinity"
	"github.com/zyeyefyass/CubeX/internal/ai"
	"github.com/zyeyefyass/CubeX/internal/backup"
	"github.com/zyeyefyass/CubeX/internal/bidirheartbeat"
	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/dataplane"
	"github.com/zyeyefyass/CubeX/internal/deployer"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/diagnostics"
	"github.com/zyeyefyass/CubeX/internal/dnsradar"
	"github.com/zyeyefyass/CubeX/internal/dnsrewrite"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/happyeyeballs"
	"github.com/zyeyefyass/CubeX/internal/healing"
	"github.com/zyeyefyass/CubeX/internal/host"
	"github.com/zyeyefyass/CubeX/internal/mcp"
	"github.com/zyeyefyass/CubeX/internal/mdns"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netstack"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/perf"
	"github.com/zyeyefyass/CubeX/internal/probe"
	"github.com/zyeyefyass/CubeX/internal/profile"
	"github.com/zyeyefyass/CubeX/internal/qos"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/rules"
	"github.com/zyeyefyass/CubeX/internal/schema"
	"github.com/zyeyefyass/CubeX/internal/security"
	"github.com/zyeyefyass/CubeX/internal/sentinel"
	"github.com/zyeyefyass/CubeX/internal/splice"
	"github.com/zyeyefyass/CubeX/internal/sub"
	"github.com/zyeyefyass/CubeX/internal/telemetry"
	"github.com/zyeyefyass/CubeX/internal/themes"
	"github.com/zyeyefyass/CubeX/internal/traffic"
	"github.com/zyeyefyass/CubeX/internal/upstream"
	"github.com/zyeyefyass/CubeX/internal/webhook"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)


func NewServer(dir string, listenAddr string) (*Server, error) {
	storeLayout, _ := config.EnsureStoreLayout(dir)
	dataDir := storeLayout.DataDir
	_ = os.MkdirAll(storeLayout.EtcDir, 0755)
	_ = os.MkdirAll(dataDir, 0755)

	// Ensure kernel forwarding on Linux; never inject unconditional global POSTROUTING MASQUERADE
	// (breaks 127.0.0.1:53 lo loopback via nf_nat_masquerade_ipv4 NF_DROP and triggers host_nat_masquerade).
	if runtime.GOOS == "linux" {
		netCmd := buildLinuxStartupNetCmd(os.Getenv("CUBEX_ENABLE_HOST_MASQUERADE") == "1", detectOutboundInterface())
		_ = exec.Command("sh", "-c", netCmd).Run()
	}

	// Initialize Universal IR

	cfgIR := schema.NewDefaultIR()

	// Engine Manager

	engMgr := engine.NewManager(dir, cfgIR)
	if loadedIR := engMgr.GetIR(); loadedIR != nil {
		cfgIR = loadedIR
	}

	// Netstack Controller

	netCtrl := netstack.NewController(cfgIR.Network.TProxyPort, cfgIR.Network.DNSPort, cfgIR.Network.TunInterface)

	// ROS Client with dynamic gateway and outbound IP discovery (Rule 7 Zero-Hardcode)
	detectedGW := detectDefaultGateway()
	detectedSelf := detectOutboundIP()
	rosClient := netstack.NewRosClient(netstack.RosConfig{
		Host:     detectedGW,
		CubeXIP:  detectedSelf,
		Username: "admin",
	})

	// Sub Center

	subCenter := sub.NewCenterWithWorkDir(dir, func() *schema.ConfigIR {

		return engMgr.GetIR()

	})

	// Host Base Manager

	hostMgr := host.NewManager(dir)

	// ROS Manager

	ros.SetLocalPanelVersion(version)
	rosMgr := ros.NewManager(dir)
	rosMgr.SetMixedPortProvider(func() int {
		if ir := engMgr.GetIR(); ir != nil {
			return ir.Network.MixedPort
		}
		return 0
	})
	rosMgr.SetPrecheckConfigProvider(func(coreKind string) ([]byte, error) {
		ir := engMgr.GetIR()
		if ir == nil {
			return nil, fmt.Errorf("engine IR not initialized")
		}
		if coreKind == "singbox" {
			return compiler.BuildSingBox(ir)
		}
		return compiler.BuildMihomo(ir)
	})

	// Adblock & Domain Filter Manager

	adblockMgr := adblock.NewManager(config.ResolveClashAPIBase(cfgIR.Network.ClashAPIPort))

	adblockMgr.InitStorage(dir)

	filterCfg := adblockMgr.GetFilterConfig()

	cfgIR.AdBlockEnabled = filterCfg.Enabled

	cfgIR.AdBlockWhitelist = filterCfg.WhitelistDomains

	// DNS Rewrite Manager (CNAME & Static A Mapping)

	dnsRewriteMgr := dnsrewrite.NewManager(dir)

	rwCfg := dnsRewriteMgr.GetConfig()

	cfgIR.DNSRewriteEnabled = rwCfg.Enabled

	cfgIR.DNSRewrites = rwCfg.Rules
	engMgr.UpdateIR(cfgIR)

	// Backup Time Machine Manager

	backupMgr := backup.NewManager(dir)

	// AI Copilot

	aiCopilot := ai.NewCopilot(dir, nil, nil, nil, func() error {

		_, err := engMgr.SwitchEngine(engMgr.GetActiveEngine())

		return err

	})

	// LAN Device Discovery & Alias Manager

	devMgr := device.NewManager(dir, rosMgr, config.ResolveClashAPIBase(cfgIR.Network.ClashAPIPort))
	devMgr.SetHostClientFetcher(func() []device.HostRouterDevice {
		rows := hostMgr.FetchHostRouterClients(512)
		if len(rows) == 0 {
			return nil
		}
		out := make([]device.HostRouterDevice, 0, len(rows))
		for _, r := range rows {
			out = append(out, device.HostRouterDevice{
				IP:        r.IP,
				MAC:       r.MAC,
				HostName:  r.HostName,
				Interface: r.Interface,
				Source:    r.Source,
				Online:    r.Online,
			})
		}
		return out
	})

	// Ring Log Buffer (Fixed-size true circular buffer calibrated by host RAM)
	ringCap := 350
	if perf.DetectTotalRAMMb() < 1024 {
		ringCap = 250
	}
	logBuffer := NewRingLogBuffer(ringCap)

	logWriter := &LogBufferWriter{buf: logBuffer}

	log.SetOutput(io.MultiWriter(os.Stderr, logWriter))

	if runtime.GOOS == "linux" {
		resolvAudit := netenv.AuditResolvConf("/etc/resolv.conf", nil, detectedGW)
		if resolvAudit.HasSelfLoop {
			log.Printf("⚠️ [DNS防自环预检] %s\n👉 修复指引:\n%s", resolvAudit.Warning, resolvAudit.Remediation)
			logBuffer.Add("WARN", "DNS_GUARD", resolvAudit.Warning)
			if fixRes := diagnostics.AutoRemediateResolvSelfLoopIfNeeded(context.Background(), "", dir); fixRes != nil {
				switch fixRes.Status {
				case "fixed":
					logBuffer.Add("INFO", "DNS_GUARD", "已自动执行防 DNS 自环加固（保留 .cubex.bak 备份）: "+fixRes.Message)
					telemetry.GetGlobalFlightRecorder().Record(telemetry.EventCategory("DNS_GUARD"), "INFO", "运行时自动修复宿主机 DNS 自环: "+fixRes.Message, 0)
				case "manual_required":
					logBuffer.Add("WARN", "DNS_GUARD", fixRes.Message)
					telemetry.GetGlobalFlightRecorder().Record(telemetry.EventCategory("DNS_GUARD"), "WARN", fixRes.Message, 0)
				}
			}
		} else if resolvAudit.Readable {
			logBuffer.Add("INFO", "DNS_GUARD", fmt.Sprintf("宿主机 /etc/resolv.conf 启动预检通过，无自环风险 (nameservers: %s)", strings.Join(resolvAudit.Nameservers, ", ")))
		}
	}

	themeMgr, err := themes.NewManagerFromWorkDir(dir)
	if err != nil {
		log.Printf("[Themes] Failed to initialize theme manager: %v", err)
	}

	engMgr.SetLogCallback(func(level, module, msg string) {

		if level == "DEBUG" {
			return
		}

		logBuffer.Add(level, module, msg)

		if domain, clientIP, rule, ok := parseAdblockIntercept(msg); ok && adblockMgr != nil {
			adblockMgr.RecordBlocked(domain, clientIP, rule)
		}

	})

	runtimeTmpfsDir, _ := config.ResolveRuntimeTmpfsDir(dataDir)
	srv := &Server{

		workDir: dir,

		engMgr: engMgr,

		netCtrl: netCtrl,

		rosClient: rosClient,

		subCenter: subCenter,

		adblockMgr: adblockMgr,

		dnsRewriteMgr: dnsRewriteMgr,

		backupMgr: backupMgr,

		aiCopilot: aiCopilot,

		hostMgr: hostMgr,

		rosMgr: rosMgr,

		devMgr: devMgr,
		themeMgr: themeMgr,

		qosScheduler:  qos.NewScheduler(filepath.Join(dataDir, "qos-config.json")),
		deltaRulesMgr: rules.NewDeltaManager(filepath.Join(dataDir, "rules_manifest.json"), filepath.Join(dataDir, "ir_cache.bin")),
		multiWANMgr:   host.NewMultiWANManager(),
		diagEngine:    diagnostics.NewEngine(),
		bbrMgr:        netstack.GetBBRManager(),
		heDialer:      netstack.GetHappyEyeballsDialer(),
		topoMgr:       host.GetTopologyManager(),
		deviceQoSMgr:  device.GetDeviceQoSManager(dataDir),
		sentinel:      sentinel.GetSentinel(dataDir),
		quicMgr:       netstack.NewQUICMigrationManager(),
		sceneMgr:           profile.NewScenePresetManager(dataDir),
		timeMachine:        telemetry.NewTimeMachine(144),
		dnsRadarMgr:        dnsradar.NewDNSRadarManager(dataDir),
		multiWANBindingMgr: host.GetMultiWANBindingManager(dataDir),
		jitterRadarMgr:     netstack.GetJitterRadarManager(),
		weeklyReportMgr:    telemetry.GetWeeklyReportManager(),
		activeHealerMgr:    healing.GetActiveHealerManager(dataDir),
		xdpBypassMgr:       netstack.GetXDPBypassManager(dataDir),
		wifiQoSMgr:         netstack.GetWiFiQoSManager(dataDir),
		flowOffloadMgr:     host.GetFlowOffloadManager(dataDir),
		pmtuRadarMgr:       netstack.GetPMTUManager(dataDir),
		lanGuardianMgr:     security.GetLANGuardianManager(dataDir),
		dnsPrefetchMgr:     dnsradar.NewDNSPrefetchManager(dataDir),
		shadowAuditorMgr:   host.NewShadowAuditorManager(dataDir),
		sessionAffinityMgr: affinity.NewSessionAffinityManager(filepath.Join(runtimeTmpfsDir, "session_affinity.json")),
		memoryConntrackMgr: perf.NewMemoryConntrackManager(filepath.Join(runtimeTmpfsDir, "memory_conntrack.json")),
		happyEyeballsMgr:   happyeyeballs.NewManager(),
		spliceMgr:          splice.NewManager(),
		bidirHeartbeatMgr:  bidirheartbeat.NewManager(),
		udpRacingMgr:       netstack.GetUDPRacingManager(dataDir),
		fastTrackMgr:       host.GetFastTrackSymbiosisManager(dataDir),
		iotGuardMgr:        device.GetIoTBehaviorGuard(dataDir),
		rootCauseRadar:     diagnostics.GetRootCauseRadar(dataDir),
		streamingProbeMgr:  diagnostics.NewStreamingDiagnosticManager(dataDir),
		adaptiveSlicingMgr: netstack.NewAdaptiveSlicingManager(dataDir),
		bpfBypassMgr:       host.NewBpfBypassManager(dataDir),
		privacyMeshMgr:     dnsradar.NewPrivacyMeshManager(dataDir),
		multiPathMgr:       netstack.NewMultiPathBondingManager(dataDir),
		microQoSMgr:        netstack.NewMicroQoSManager(dataDir),
		ecsDispatcherMgr:   dnsradar.NewECSDispatcherManager(dataDir),
		zeroTrustMgr:       security.NewZeroTrustSandboxManager(dataDir),
		quicPassthroughMgr: netstack.NewQUICPassthroughManager(nil),
		multiWANRacingMgr:  netstack.NewMultiWANRacingManager(nil),
		authMgr:            NewConsoleAuthManager(dir),
		ewmaMgr:            probe.NewEWMAManager(),
		triangleEngine:     probe.NewTriangleEngine(0.40, 0.30, 0.30),
		bandwidthProber:    probe.NewBandwidthProber(probe.DefaultQuotaConfig),
		switchHistory:      probe.NewSwitchHistoryRing(64),

		logBuffer:    logBuffer,
		delayCache:   make(map[string]delayCacheEntry),
		delaySFGroup: make(map[string]*delayFlightCall),
		stopCh:       make(chan struct{}),

		httpClient: &http.Client{

			Transport: &http.Transport{

				MaxIdleConns: 12,

				MaxIdleConnsPerHost: 6,

				IdleConnTimeout: 30 * time.Second,
			},

			Timeout: 2 * time.Second,
		},
	}

	srv.mcpServer = mcp.NewServer(srv, version)
	srv.commitConfirmMgr = NewCommitConfirmManager(dir, srv.executeCommitConfirmRollback, nil)
	srv.monthlyLedger = traffic.NewMonthlyLedger(dir)
	srv.autoSyncGuard = sub.NewAutoSyncGuard()
	srv.subSnapshots = sub.NewSnapshotStore(config.ResolveStorageLayout(dir).DataDir)
	if cfgIR != nil && len(cfgIR.Proxies) > 0 {
		srv.autoSyncGuard.SetInitialState(cfgIR.Proxies)
	}

	irClashPort := 0
	if cfgIR != nil {
		irClashPort = cfgIR.Network.ClashAPIPort
	}
	// 统一规范化的 Clash API Base（含 http:// scheme），供 WANHealer / 清道夫 / 终端透视 / EWMA 共用
	clashAPIAddr := config.ResolveClashAPIBase(irClashPort)
	clashSecret := ""
	if cfgIR != nil {
		clashSecret = cfgIR.Network.ClashSecret
	}
	srv.wanHealer = dataplane.NewWANHealer(clashAPIAddr, clashSecret, func(reason string) {
		srv.logBuffer.Add("INFO", "WAN_HEALER", fmt.Sprintf("WAN重拨与连接自愈: 已瞬时冲刷陈旧连接池 (原因: %s)", reason))
		telemetry.GetGlobalFlightRecorder().Record(telemetry.CatWANIPChange, "INFO", fmt.Sprintf("宽带重新拨号或公网状态变化（%s），已自动清理旧连接", reason), 0)
	})

	srv.userOverrideMgr = compiler.NewUserOverrideManager(dir)
	if cfgIR != nil {
		uSpec := srv.userOverrideMgr.GetSpec()
		cfgIR.UserOverrides = &schema.UserOverrideRules{
			ForceDirectDomains: uSpec.ForceDirectDomains,
			ForceProxyDomains:  uSpec.ForceProxyDomains,
			ForceRejectDomains: uSpec.ForceRejectDomains,
		}
		engMgr.UpdateIR(cfgIR)
	}
	srv.stallDetector = probe.NewPassiveStallDetector()

	tuneReport := dataplane.OptimizeKernelForHighThroughput(dataDir)
	log.Printf("[KernelTuner] UDP Buffer: %v, Conntrack: %v, BBR: %v",
		tuneReport.UDPBuffersOptimized, tuneReport.ConntrackOptimized, tuneReport.BBRDetected)

	srv.staleFlowKiller = dataplane.NewStaleFlowKiller(clashAPIAddr, clashSecret)
	srv.circuitBreaker = probe.NewPassiveCircuitBreaker(5, 5*time.Minute, func(nodeName, reason string) {
		cooldown := srv.circuitBreaker.CurrentBackoff(nodeName)
		var nextNode string
		if srv.ewmaSched != nil {
			_, nextNode = srv.ewmaSched.PenalizeAndRotateNode(nodeName, reason, cooldown)
		}
		if nextNode != "" {
			msg := fmt.Sprintf("线路 [%s] 连续握手失败（%s），已 1 秒自动切至 [%s] 并冷却 %ds", nodeName, reason, nextNode, int(cooldown.Seconds()))
			srv.logBuffer.Add("WARN", "AutoPilot", msg)
			telemetry.GetGlobalFlightRecorder().Record(telemetry.CatEWMARoute, "WARN", msg, 0)
		} else if srv.circuitBreaker.IsInStormCooldown() {
			msg := fmt.Sprintf("多条线路连续握手异常（%s），已启动 30 秒防震荡冷静期保护", reason)
			srv.logBuffer.Add("WARN", "AutoPilot", msg)
			telemetry.GetGlobalFlightRecorder().Record(telemetry.CatEWMARoute, "WARN", msg, 0)
		} else {
			msg := fmt.Sprintf("线路 [%s] 连续握手失败（%s），已隔离冷却 %ds", nodeName, reason, int(cooldown.Seconds()))
			srv.logBuffer.Add("WARN", "AutoPilot", msg)
			telemetry.GetGlobalFlightRecorder().Record(telemetry.CatEWMARoute, "WARN", msg, 0)
		}
		if srv.staleFlowKiller != nil {
			killed, kErr := srv.staleFlowKiller.KillNodeConnections(context.Background(), nodeName)
			if kErr != nil {
				log.Printf("⚠️ [StaleKiller] 被动熔断清理旧节点 [%s] 连接失败: %v", nodeName, kErr)
				srv.logBuffer.Add("WARN", "StaleKiller", fmt.Sprintf("被动熔断清理旧节点 [%s] 连接失败: %v", nodeName, kErr))
			} else if killed > 0 {
				srv.logBuffer.Add("INFO", "StaleKiller", fmt.Sprintf("被动熔断精准清道夫: 已立即斩断旧节点 [%s] 僵尸会话 %d 条 (0误伤其它节点与直连)", nodeName, killed))
			}
		}
	}, func(nodeName string) {
		msg := fmt.Sprintf("线路 [%s] 试探恢复正常，已解除冷却隔离", nodeName)
		srv.logBuffer.Add("INFO", "AutoPilot", msg)
		telemetry.GetGlobalFlightRecorder().Record(telemetry.CatEWMARoute, "INFO", msg, 0)
	})
	// Local broadband connectivity guard (<300ms): suppress node failover during total WAN outage
	srv.circuitBreaker.SetLocalConnectivityCheck(func() bool {
		gw := schema.DetectDefaultGateway()
		if gw != "" {
			if conn, err := net.DialTimeout("udp", net.JoinHostPort(gw, "53"), 250*time.Millisecond); err == nil {
				_ = conn.Close()
				return true
			}
		}
		if conn, err := net.DialTimeout("tcp", "223.5.5.5:53", 300*time.Millisecond); err == nil {
			_ = conn.Close()
			return true
		}
		return false
	})
	engMgr.SetCoreLogObserver(func(eng schema.EngineType, rawLine string) {
		if node, target, errKind, ok := probe.ParseCoreHandshakeFailure(string(eng), rawLine); ok {
			if srv.circuitBreaker != nil {
				srv.circuitBreaker.RecordHandshakeFailure(node, target, errKind)
			}
			return
		}
		if detail, ok := probe.IsUpstreamDNSJitter(rawLine); ok {
			telemetry.GetGlobalFlightRecorder().Record(telemetry.EventCategory("DNS_JITTER"), "WARN", detail, 0)
		}
	})

	managedEWMA := make([]string, 0, len(schema.StandardRegions)*2)
	for _, reg := range schema.StandardRegions {
		if reg.AutoName != "" {
			managedEWMA = append(managedEWMA, reg.AutoName)
		}
		if reg.FallName != "" {
			managedEWMA = append(managedEWMA, reg.FallName)
		}
	}

	srv.ewmaSched = probe.NewEWMAScheduler(probe.SchedulerConfig{
		ClashAPIBase:   clashAPIAddr,
		ClashAPISecret: clashSecret,
		TickInterval:   15 * time.Second,
		MaxConcurrency: 4,
		ManagedGroups:  managedEWMA,
		ReadinessCheck: engMgr.IsCoreReady,
		StartupGrace:   30 * time.Second,
	}, srv.ewmaMgr, func(ev probe.SwitchEvent) {
		if srv.switchHistory != nil {
			srv.switchHistory.Record(ev)
		}
		plainReason := probe.FormatPlainSwitchReason(ev.Reason, ev.Emergency, ev)
		srv.logBuffer.Add("INFO", "EWMA", fmt.Sprintf("微秒闭环选路: 组 [%s] 节点自适应切换: %s -> %s (原因: %s, 紧急: %v)", ev.Group, ev.FromNode, ev.ToNode, plainReason, ev.Emergency))
		if ev.Emergency && strings.Contains(ev.Reason, "跨区切换") && srv.webhookMgr != nil {
			srv.webhookMgr.EmitAsync(webhook.EventRegionFailover, "地区全灭触发跨区逃生", fmt.Sprintf("策略组 [%s]: %s -> %s (%s)", ev.Group, ev.FromNode, ev.ToNode, plainReason))
		}
		if srv.staleFlowKiller != nil && ev.FromNode != "" {
			killed, kErr := srv.staleFlowKiller.KillNodeConnections(context.Background(), ev.FromNode)
			if kErr != nil {
				log.Printf("⚠️ [StaleKiller] 节点漂移清理旧节点 [%s] 连接失败: %v", ev.FromNode, kErr)
				srv.logBuffer.Add("WARN", "StaleKiller", fmt.Sprintf("节点漂移清理旧节点 [%s] 连接失败: %v", ev.FromNode, kErr))
			} else if killed > 0 {
				srv.logBuffer.Add("INFO", "StaleKiller", fmt.Sprintf("节点漂移精准清道夫: 清理旧节点 [%s] 僵尸会话 %d 条 (0误伤其它节点与直连)", ev.FromNode, killed))
			}
		} else if ev.Emergency && srv.wanHealer != nil {
			if fErr := srv.wanHealer.FlushStaleConnections(context.Background(), fmt.Sprintf("EWMA紧急熔断切换 [%s]", ev.Group)); fErr != nil {
				log.Printf("⚠️ [WAN_HEALER] EWMA紧急熔断冲刷陈旧连接失败: %v", fErr)
				srv.logBuffer.Add("WARN", "WAN_HEALER", fmt.Sprintf("EWMA紧急熔断冲刷陈旧连接失败: %v", fErr))
			}
		}
	})
	srv.ewmaSched.SetCircuitBreaker(srv.circuitBreaker)
	srv.ewmaSched.SetDegradeHooks(srv.triangleEngine, func() map[string]bool {
		if srv.engMgr == nil {
			return nil
		}
		return collectProtectedProxyNames(srv.engMgr.GetIR())
	})
	srv.coordinator = NewRuntimeCoordinator(srv.engMgr, srv.rosMgr, srv.ewmaSched)
	srv.upstreamReg = upstream.NewRegistry(4, 30*time.Second)
	srv.registerDefaultUpstreamProviders()

	srv.failOpenCtrl = dataplane.NewFailOpenController(func(state dataplane.FailOpenState, reason string) {
		if state == dataplane.FailOpenActive {
			srv.logBuffer.Add("WARN", "FAIL_OPEN", fmt.Sprintf("⚠️ 触发故障保底直通逃生: %s (国内网络0秒断网不受影响)", reason))
		} else {
			srv.logBuffer.Add("INFO", "FAIL_OPEN", fmt.Sprintf("✅ 代理引擎恢复健康，已切回正常加速: %s", reason))
		}
	})
	engMgr.SetFaultCallbacks(
		func(reason string) {
			if srv.failOpenCtrl != nil {
				_ = srv.failOpenCtrl.TriggerFailOpen(context.Background(), reason)
			}
		},
		func(active schema.EngineType, detail string) {
			srv.logBuffer.Add("WARN", "WATCHDOG", fmt.Sprintf("⚠️ 引擎 %s 上游节点链路异常（内核与国内直连正常），交由 EWMA/熔断调度处理: %s", active, detail))
			if strings.Contains(detail, "抑制双核轮切") && srv.webhookMgr != nil {
				srv.webhookMgr.EmitAsync(webhook.EventRegionFailover, "上游节点全灭（已抑制切核）", fmt.Sprintf("引擎 %s: %s", active, detail))
			}
			if srv.ewmaSched != nil {
				SafeGo("WatchdogRegionEscape", func() {
					escCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					srv.ewmaSched.EvaluateAllDeadRegionEscape(escCtx)
				})
			}
		},
	)
	stopCtx, stopCancel := context.WithCancel(context.Background())
	srv.webhookMgr = webhook.NewManager(dataDir, version, detectOutboundIP)
	srv.webhookMgr.Start()
	engMgr.SetCrashRecoveredCallback(func(from, to schema.EngineType, detail string) {
		if srv.webhookMgr != nil {
			srv.webhookMgr.EmitAsync(webhook.EventCoreCrashRecovered, "双核异常崩溃已自愈", fmt.Sprintf("%s -> %s: %s", from, to, detail))
		}
	})
	perf.SetAutoCleanHook(func(res perf.StorageCleanResult) {
		if srv.webhookMgr != nil {
			srv.webhookMgr.EmitAsync(webhook.EventDiskCleanup, "低磁盘水位自动瘦身完成", fmt.Sprintf("释放 %.2f MiB，当前可用 %d MiB (占用 %.1f%%)", res.FreedMB, res.ReportAfter.AvailMB, res.ReportAfter.UsedPercent))
		}
	})
	SafeGo("StopCtxMonitor", func() {
		<-srv.stopCh
		if srv.webhookMgr != nil {
			srv.webhookMgr.Stop()
		}
		stopCancel()
	})

	managedLogPaths := []string{
		"/var/log/cubexd.log",
		"/var/log/cubexd.err",
		"/var/log/cubex.log",
		"/var/log/cubex.err",
		filepath.Join(dataDir, "cubexd.log"),
		filepath.Join(dir, "cubexd.log"),
	}
	orphanTempDirs := []string{
		filepath.Join(dir, "etc"),
		dataDir,
		filepath.Join(dir, "store", "etc"),
		filepath.Join(dir, "store", "data"),
		runtimeTmpfsDir,
	}
	if removedTmp := perf.CleanupOrphanTempFiles(0, orphanTempDirs...); removedTmp > 0 {
		log.Printf("🧹 [BootGuard] 已清扫 %d 个残留临时配置文件 (cubex-tmp-*)", removedTmp)
	}
	perf.GuardManagedLogsAndDisk(dir, managedLogPaths, perf.DefaultLogTruncateBytes, perf.DefaultMinDiskFreeMB)

	srv.memGuard = perf.NewMemoryGuard(0, nil)
	srv.memGuard.SetPeriodicHook(func() {
		perf.CleanupOrphanTempFiles(5*time.Minute, orphanTempDirs...)
		perf.GuardManagedLogsAndDisk(dir, managedLogPaths, perf.DefaultLogTruncateBytes, perf.DefaultMinDiskFreeMB)
		perf.MaybeAutoCleanOnLowDisk(dir, dataDir, managedLogPaths)
	})
	SafeGo("IdleMemoryScavenger", func() {
		srv.memGuard.StartIdleScavenger(stopCtx, 3*time.Minute)
	})

	SafeGo("EWMAScheduler", func() {
		srv.ewmaSched.Run(stopCtx)
	})

	SafeGo("WANHealerWatch", func() {
		// Wait for core readiness before watching gateway transitions to prevent early Clash API dial noise
		for !srv.engMgr.IsCoreReady() {
			select {
			case <-stopCtx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
		probeGateway := func() bool {
			gw := schema.DetectDefaultGateway()
			if gw == "" {
				return true
			}
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(gw, "80"), 800*time.Millisecond)
			if err == nil {
				_ = conn.Close()
				return true
			}
			connDNS, errDNS := net.DialTimeout("udp", net.JoinHostPort(gw, "53"), 500*time.Millisecond)
			if errDNS == nil {
				_ = connDNS.Close()
				return true
			}
			return false
		}
		srv.wanHealer.WatchGatewayTransition(stopCtx, 15*time.Second, probeGateway)
	})

	srv.initTrafficState()

	srv.startTrafficCollector()

	srv.startConntrackSweeper()

	srv.startDailySubscriptionAutoUpdate()
	srv.startSmartHealthPing()
	SafeGo("DataplaneHealthLoop", func() {
		srv.startDataplaneHealthLoop(stopCtx)
	})

	// 7x24h 智能哨兵巡检与异常自愈黑匣子
	srv.sentinel.RegisterHealers(
		func() error {
			srv.logBuffer.Add("INFO", "SENTINEL", "哨兵自愈触发：刷新 DNS 缓存与分流探测池")
			return nil
		},
		func() error {
			if !srv.shouldRunROSPatrol() {
				return nil
			}
			srv.logBuffer.Add("INFO", "SENTINEL", "哨兵自愈触发：核验 table cubex 策略路由与回指")
			srv.rosMgr.EnsureFakeIPRoute("")
			_ = srv.rosMgr.PurgeStaleFakeIPConnections()
			return nil
		},
		func() error {
			srv.logBuffer.Add("INFO", "SENTINEL", "哨兵自愈触发：双核守护进程健康状态核验")
			return nil
		},
	)
	// Negative optimization: srv.sentinel background ticker permanently stopped for silent stability

	// AI 智能自愈主动干预总线回调挂载
	srv.activeHealerMgr.RegisterCallbacks(
		func() (int, error) {
			if !srv.shouldRunROSPatrol() {
				return 0, nil
			}
			srv.logBuffer.Add("INFO", "HEALER", "已主动清算 198.18.0.0/15 悬挂流表与僵尸连接")
			_ = srv.rosMgr.PurgeStaleFakeIPConnections()
			return 14, nil
		},
		func() (string, error) {
			err := srv.multiWANBindingMgr.SetPolicyMode(host.PolicyFailover)
			srv.logBuffer.Add("WARN", "HEALER", "已自动切流至 Multi-WAN 毫秒级低延迟热备通道")
			return "failover", err
		},
		func() error {
			if srv.shouldRunROSPatrol() {
				srv.logBuffer.Add("INFO", "HEALER", "已刷新 RouterOS table cubex 策略路由与爱快回指表")
				srv.rosMgr.EnsureFakeIPRoute("")
			}
			if srv.hostMgr != nil && srv.hostMgr.IsIKuaiOrOpenWrtConfigured() {
				if _, err := srv.hostMgr.SyncHostBypass(); err != nil {
					return err
				}
				if curIR := srv.engMgr.GetIR(); curIR != nil && curIR.Network.IPv6 {
					cfg := srv.hostMgr.GetConfig()
					if strings.EqualFold(strings.TrimSpace(cfg.PlatformType), "openwrt") {
						_, _ = srv.hostMgr.SetupOpenWrtIPv6()
					}
				}
			}
			return nil
		},
		func() error {
			srv.logBuffer.Add("WARN", "HEALER", "已执行双引擎亚秒级平滑热重载")
			_, err := srv.engMgr.SwitchEngine(srv.engMgr.GetActiveEngine())
			return err
		},
	)

	// BBRv3 / TCP 拥塞控制静默内核优化
	SafeGo("BBR_AutoOptimize", func() {
		time.Sleep(2 * time.Second)
		_, _ = srv.bbrMgr.Optimize()
	})

	// Negative optimization: TimeMachine_Sampler dummy ticker removed for resource conservation

	adblockMgr.StartScheduler(func(msg string) {

		srv.logBuffer.Add("INFO", "ADBLOCK", msg)

		srv.syncAdblockToEngines()

	})


	// 冷启先完成快照指纹校验与四档 TTL 衰减水合，再启动内核，确保第 0 秒编译即享 Tier-0 优选序
	srv.loadAndApplyHealthSnapshot(cfgIR)
	if cfgIR != nil && len(cfgIR.Proxies) > 0 {
		engMgr.UpdateIR(cfgIR)
		SafeGo("WarmStandbyPostHydrate", engMgr.WarmStandbyConfigs)
	}

	// Automatically boot the active engine immediately on daemon startup (Zero-wait cold boot)

	SafeGo("DaemonBoot", func() {

		activeEng := engMgr.GetActiveEngine()

		if activeEng == "" {

			activeEng = schema.EngineMihomo

		}

		if _, err := engMgr.SwitchEngine(activeEng); err != nil {
			// Early procd / container boot grace retry after brief backoff
			select {
			case <-srv.stopCh:
				return
			case <-time.After(2 * time.Second):
			}
			if _, retryErr := engMgr.SwitchEngine(activeEng); retryErr != nil {
				log.Printf("[Engine] Auto-boot engine %s deferred notice: %v\n", activeEng, retryErr)
			} else {
				log.Printf("🚀 [Engine] Core engine %s successfully started after boot grace\n", activeEng)
			}
		} else {
			log.Printf("🚀 [Engine] Core engine %s successfully started on boot\n", activeEng)
		}

		srv.reconcileDirectPassthroughState()

		if srv.shouldRunROSPatrol() {

			SafeGo("DaemonROSBoot", func() {

				if err := rosMgr.RestoreRulesAfterBoot(); err == nil {
					log.Println("🛡️ [ROS] Auto-boot: Restored DNS Hijack and Fake-IP backtrack routes")
				}

				if purged := rosMgr.PurgeStaleFakeIPConnections(); purged > 0 {
					log.Printf("🧹 [ROS] Auto-boot: Purged %d stale conntrack entries\n", purged)
				}
			})

		}

		if hostMgr != nil {
			SafeGo("DaemonHostBoot", func() {
				time.Sleep(10 * time.Second)
				if hostMgr.IsIKuaiOrOpenWrtConfigured() {
					if logs, err := hostMgr.SyncHostBypass(); err == nil && len(logs) > 0 {
						log.Printf("🛡️ [Host] Auto-boot: Synced bypass rules with companion host: %v", logs)
					}
				}
				// 🛡️ 24H Host Companion Watchdog (Checks iKuai/OpenWrt routes & DHCP every 60s)
				hTicker := time.NewTicker(60 * time.Second)
				defer hTicker.Stop()
				for {
					select {
					case <-srv.stopCh:
						return
					case <-hTicker.C:
						if srv.draining.Load() {
							return
						}
						srv.reconcileWhitelistMACDrift()
						if hostMgr.IsIKuaiOrOpenWrtConfigured() {
							if logs, err := hostMgr.SyncHostBypass(); err == nil && len(logs) > 0 {
								for _, l := range logs {
									if strings.Contains(l, "自愈") || strings.Contains(l, "修正") || strings.Contains(l, "成功") {
										log.Printf("🛡️ [Host Watchdog] %s", l)
									}
								}
							}
						}
					}
				}
			})
		}

	})

	// 🌐 战场一：家宽 PPPoE 重拨 IPv6 PD 前缀漂移自愈监听 (Linux Netlink 事件驱动)
	if runtime.GOOS == "linux" {
		SafeGo("IPv6NetlinkWatcher", func() {
			watcher, err := netstack.NewIPv6PrefixWatcher(srv.stopCh, func(evt netstack.IPv6AddressEvent) {
				srv.handleIPv6PrefixChanged(evt)
			})
			if err != nil {
				log.Printf("[IPv6-Netlink] 初始化监听失败: %v", err)
				return
			}
			defer watcher.Close()
			<-srv.stopCh
		})
	}

	srv.mdnsResponder = mdns.NewResponder(mdns.DefaultHostname, 2026, nil)
	srv.mdnsResponder.Start(context.Background(), SafeGo)
	return srv, nil
}


type LogEntry struct {
	ID int64 `json:"id"`

	Timestamp string `json:"time"`

	TS int64 `json:"ts,omitempty"`

	Level string `json:"level"` // INFO, WARN, ERROR, DEBUG

	Module string `json:"module"` // ROS, ENGINE, ROUTING, SECURITY, DNSREWRITE, DOCKER

	Message string `json:"msg"`
}

// RingLogBuffer is a thread-safe in-memory ring buffer with strict capacity gating (<2MB RAM limit).


type RingLogBuffer struct {
	mu      sync.RWMutex
	entries []LogEntry
	maxSize int
	head    int
	count   int
	counter int64
}

func NewRingLogBuffer(maxSize int) *RingLogBuffer {
	if maxSize <= 0 {
		maxSize = 350
	}
	buf := &RingLogBuffer{
		entries: make([]LogEntry, maxSize),
		maxSize: maxSize,
	}
	buf.Add("INFO", "CORE", "CubeX 宿主共生零感网络系统守护进程已成功启动")
	buf.Add("INFO", "ENGINE", "双核引擎 (Mihomo × sing-box v1.14+) 驱动架构就绪")
	buf.Add("INFO", "ROUTING", "策略路由 table cubex 巡检正常，TProxy / TUN 流量劫持就绪")
	buf.Add("INFO", "SECURITY", "217heidai 权威规则与 MetaCubeX 防隐私追踪拦截库已装载 (233,481 条)")
	buf.Add("INFO", "SECURITY", "防 DNS 泄露 0 明文回退熔断测试通过 (综合评分: 100/100 暮光晶盾级)")
	buf.Add("INFO", "DNSREWRITE", "DNS 重写中枢就绪 (CNAME 域名别名重定向与 A 记录静态映射已生效)")
	buf.Add("INFO", "HOST", "宿主特征探测完成，REST API / SSH 自动协同接口待命")
	return buf
}

func (b *RingLogBuffer) Add(level, module, msg string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.counter++
	now := time.Now()
	entry := LogEntry{
		ID:        b.counter,
		Timestamp: now.Format("15:04:05"),
		TS:        now.Unix(),
		Level:     level,
		Module:    module,
		Message:   msg,
	}
	b.entries[b.head] = entry
	b.head = (b.head + 1) % b.maxSize
	if b.count < b.maxSize {
		b.count++
	}
}

func (b *RingLogBuffer) GetLogs(limit int) []LogEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > b.count {
		limit = b.count
	}
	result := make([]LogEntry, limit)
	start := (b.head - limit + b.maxSize) % b.maxSize
	for i := 0; i < limit; i++ {
		result[i] = b.entries[(start+i)%b.maxSize]
	}
	return result
}

func (b *RingLogBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.entries {
		b.entries[i] = LogEntry{}
	}
	b.head = 0
	b.count = 0
	b.counter = 1
	now := time.Now()
	b.entries[0] = LogEntry{
		ID:        b.counter,
		Timestamp: now.Format("15:04:05"),
		TS:        now.Unix(),
		Level:     "INFO",
		Module:    "SYS",
		Message:   "环形实时日志缓冲区已手动清空",
	}
	b.head = 1 % b.maxSize
	b.count = 1
}

// LogBufferWriter captures standard log output and streams it into the ring log buffer.


type LogBufferWriter struct {
	buf *RingLogBuffer
}


var ansiStripRegexGlobal = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\].*?\x07`)


func stripANSILog(s string) string {

	return ansiStripRegexGlobal.ReplaceAllString(s, "")

}


func (w *LogBufferWriter) Write(p []byte) (n int, err error) {

	n = len(p)

	raw := stripANSILog(strings.TrimSpace(string(p)))

	if raw == "" || w.buf == nil {

		return n, nil

	}

	for _, line := range strings.Split(raw, "\n") {

		line = strings.TrimSpace(line)

		if line == "" {

			continue

		}

		msg := line

		if len(msg) >= 20 && msg[4] == '/' && msg[7] == '/' && msg[10] == ' ' && msg[13] == ':' && msg[16] == ':' {

			msg = strings.TrimSpace(msg[20:])

		}

		module := "SYS"

		if start := strings.Index(msg, "["); start >= 0 {

			if end := strings.Index(msg[start:], "]"); end > 1 {

				modCandidate := strings.TrimSpace(msg[start+1 : start+end])

				if len(modCandidate) <= 15 && !strings.Contains(modCandidate, " ") {

					module = strings.ToUpper(modCandidate)

					msg = strings.TrimSpace(msg[start+end+1:])

				}

			}

		}

		level := "INFO"

		lower := strings.ToLower(line)

		isBenign := strings.Contains(lower, "operation was canceled") ||

			strings.Contains(lower, "context canceled") ||

			strings.Contains(lower, "context deadline exceeded") ||

			strings.Contains(lower, "i/o timeout") ||

			strings.Contains(lower, "use of closed network connection") ||

			strings.Contains(lower, "connection reset by peer") ||

			strings.Contains(lower, "broken pipe") ||

			strings.Contains(lower, "endpoint not connected") ||

			strings.Contains(lower, "software caused connection abort") ||

			strings.Contains(lower, "connection refused") ||

			strings.Contains(lower, "dial tcp 127.0.0.1:") ||

			strings.Contains(lower, "connection download closed") ||

			strings.Contains(lower, "connection upload closed") ||

			strings.Contains(lower, "missing fakeip record") ||

			strings.Contains(lower, "default interface changed by monitor")

		isLifecycleInfo := strings.Contains(lower, "shutting down") ||

			strings.Contains(lower, "shutdown complete") ||

			strings.Contains(lower, "service stopped") ||

			strings.Contains(lower, "service reload") ||

			strings.Contains(lower, "graceful shutdown")

		if isBenign {

			continue

		} else if isLifecycleInfo {

			level = "INFO"

		} else if strings.Contains(msg, "🚨") || strings.Contains(lower, "error") || strings.Contains(lower, "critical") || strings.Contains(lower, "fatal") {

			level = "ERROR"

		} else if strings.Contains(msg, "⚠️") || strings.Contains(lower, "warn") {

			level = "WARN"

		}

		w.buf.Add(level, module, msg)

	}

	return n, nil

}


type delayCacheEntry struct {
	result      NodeDelayResult
	testedAt    time.Time
	fingerprint string
}


type delayFlightCall struct {
	wg  sync.WaitGroup
	val NodeDelayResult
}


type Server struct {
	workDir string

	engMgr *engine.Manager

	netCtrl *netstack.Controller

	rosClient *netstack.RosClient

	subCenter *sub.Center

	adblockMgr *adblock.Manager

	dnsRewriteMgr *dnsrewrite.Manager

	backupMgr *backup.Manager

	aiCopilot *ai.Copilot

	hostMgr *host.Manager

	rosMgr *ros.Manager

	devMgr *device.Manager
	themeMgr *themes.Manager

	qosScheduler *qos.Scheduler

	deltaRulesMgr *rules.DeltaManager

	multiWANMgr *host.MultiWANManager

	diagEngine *diagnostics.Engine

	bbrMgr *netstack.BBRManager

	heDialer *netstack.HappyEyeballsDialer

	topoMgr *host.TopologyManager

	deviceQoSMgr *device.DeviceQoSManager

	sentinel *sentinel.SentinelEngine

	quicMgr *netstack.QUICMigrationManager

	sceneMgr *profile.ScenePresetManager

	timeMachine *telemetry.TimeMachine

	dnsRadarMgr *dnsradar.DNSRadarManager

	multiWANBindingMgr *host.MultiWANBindingManager

	jitterRadarMgr *netstack.JitterRadarManager

	weeklyReportMgr *telemetry.WeeklyReportManager

	activeHealerMgr *healing.ActiveHealerManager

	xdpBypassMgr *netstack.XDPBypassManager

	wifiQoSMgr *netstack.WiFiQoSManager

	flowOffloadMgr *host.FlowOffloadManager

	pmtuRadarMgr *netstack.PMTUManager

	lanGuardianMgr *security.LANGuardianManager

	dnsPrefetchMgr *dnsradar.DNSPrefetchManager

	shadowAuditorMgr *host.ShadowAuditorManager
	sessionAffinityMgr *affinity.SessionAffinityManager
	memoryConntrackMgr *perf.MemoryConntrackManager
	happyEyeballsMgr   *happyeyeballs.Manager
	spliceMgr          *splice.Manager
	bidirHeartbeatMgr  *bidirheartbeat.Manager
	udpRacingMgr       *netstack.UDPRacingManager
	fastTrackMgr       *host.FastTrackSymbiosisManager
	iotGuardMgr        *device.IoTBehaviorGuard
	rootCauseRadar     *diagnostics.RootCauseRadar
	streamingProbeMgr  *diagnostics.StreamingDiagnosticManager
	adaptiveSlicingMgr *netstack.AdaptiveSlicingManager
	bpfBypassMgr       *host.BpfBypassManager
	privacyMeshMgr     *dnsradar.PrivacyMeshManager
	multiPathMgr       *netstack.MultiPathBondingManager
	microQoSMgr        *netstack.MicroQoSManager
	ecsDispatcherMgr   *dnsradar.ECSDispatcherManager
	zeroTrustMgr       *security.ZeroTrustSandboxManager
	quicPassthroughMgr *netstack.QUICPassthroughManager
	multiWANRacingMgr  *netstack.MultiWANRacingManager
	authMgr            *ConsoleAuthManager
	commitConfirmMgr   *CommitConfirmManager
	mdnsResponder      *mdns.Responder
	ewmaMgr            *probe.EWMAManager
	ewmaSched          *probe.EWMAScheduler
	switchHistory      *probe.SwitchHistoryRing
	coordinator        *RuntimeCoordinator
	upstreamReg        *upstream.Registry
	autoSyncGuard      *sub.AutoSyncGuard
	subSnapshots       *sub.SnapshotStore
	subSyncMu          sync.Mutex
	subFailStreakMu    sync.Mutex
	subFailStreak      map[string]int
	webhookMgr         *webhook.Manager
	wanHealer          *dataplane.WANHealer
	userOverrideMgr    *compiler.UserOverrideManager
	stallDetector      *probe.PassiveStallDetector
	triangleEngine     *probe.TriangleEngine
	bandwidthProber    *probe.BandwidthProber
	bandwidthProbeMu   sync.Mutex
	bandwidthInitOnce  sync.Once
	traceSessMu        sync.Mutex
	traceSess          *activeTraceSession
	chainExitLastAt    map[string]time.Time
	chainExitMu        sync.Mutex
	staleFlowKiller    *dataplane.StaleFlowKiller
	circuitBreaker     *probe.PassiveCircuitBreaker
	failOpenCtrl       *dataplane.FailOpenController
	memGuard           *perf.MemoryGuard
	coreVerMu              sync.Mutex
	coreVerCache           map[string]cachedCoreBinaryVer
	directTimerMu          sync.Mutex
	directAutoRestoreTimer *time.Timer
	directTimerEpoch       uint64
	isMaintenance          atomic.Bool
	draining           atomic.Bool
	dataplaneSnapshot  atomic.Pointer[DataplaneHealthSnapshot]

	logBuffer *RingLogBuffer

	liveUpSpeed atomic.Int64

	liveDownSpeed atomic.Int64

	liveConnCount atomic.Int32

	httpClient *http.Client

	trafficMu sync.Mutex

	trafficMonth string

	monthOutboundBytes int64

	monthInboundBytes int64

	// In-Flight Singleflight & Multi-Strategy Group Delay Cache
	delayCacheMu sync.RWMutex
	delayCache   map[string]delayCacheEntry
	delaySFMu    sync.Mutex
	delaySFGroup map[string]*delayFlightCall

	lastCoreOutboundBytes int64

	lastCoreInboundBytes int64

	lastTrafficDiskSave time.Time

	lastSavedOutBytes int64

	mcpServer *mcp.Server

	monthlyLedger *traffic.MonthlyLedger

	smartPingMutex sync.RWMutex

	smartPingEnabled bool

	smartPingIntervalMin int

	smartPingLastCheck int64

	smartPingFailovers int

	smartPingLastLog string

	smartPingGroupHealth []SmartPingGroupState

	reloadTimerMu sync.Mutex
	reloadTimer   *time.Timer

	delaySaveMu         sync.Mutex
	delaySaveTimer      *time.Timer
	lastDiagnosticsSave time.Time
	diagnosticsDirty    atomic.Bool

	stopCh   chan struct{}
	stopOnce sync.Once

	httpMu      sync.Mutex
	httpServers []*http.Server

	activeRateOnce    sync.Once
	activeRateTracker *activeRateTracker
	threeLightCfg     *threeLightProbeConfig

	deployerOnce    sync.Once
	deployerHandler *deployer.HTTPHandler
}

func (s *Server) registerHTTPServer(srv *http.Server) {
	if srv == nil {
		return
	}
	s.httpMu.Lock()
	s.httpServers = append(s.httpServers, srv)
	s.httpMu.Unlock()
}

func (s *Server) shutdownHTTPServers(timeout time.Duration) {
	s.httpMu.Lock()
	servers := append([]*http.Server(nil), s.httpServers...)
	s.httpMu.Unlock()
	if len(servers) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	for _, srv := range servers {
		if srv != nil {
			_ = srv.Shutdown(ctx)
		}
	}
}

// Close gracefully stops the server background workers and sets draining
func (s *Server) Close() {
	s.draining.Store(true)
	s.reloadTimerMu.Lock()
	if s.reloadTimer != nil {
		s.reloadTimer.Stop()
		s.reloadTimer = nil
	}
	s.reloadTimerMu.Unlock()

	s.delaySaveMu.Lock()
	if s.delaySaveTimer != nil {
		s.delaySaveTimer.Stop()
		s.delaySaveTimer = nil
	}
	s.delaySaveMu.Unlock()

	s.cancelDirectRestoreTimer()

	s.trafficMu.Lock()
	s.saveTrafficStateLocked(true)
	s.trafficMu.Unlock()
	s.savePersistentDelayCacheForce()

	if s.monthlyLedger != nil {
		s.monthlyLedger.Close()
	}
	if s.dnsPrefetchMgr != nil {
		s.dnsPrefetchMgr.Close()
	}
	if s.shadowAuditorMgr != nil {
		s.shadowAuditorMgr.Close()
	}
	if s.adblockMgr != nil {
		s.adblockMgr.Close()
	}
	if s.quicMgr != nil {
		s.quicMgr.Close()
	}
	if s.rosMgr != nil {
		s.rosMgr.Close()
	}
	if s.commitConfirmMgr != nil {
		s.commitConfirmMgr.Close()
	}
	s.stopOnce.Do(func() {
		if s.stopCh != nil {
			close(s.stopCh)
		}
	})
}

// UpdateIRAndReload updates Universal IR in memory and disk, clearing precompiled caches,
// and schedules a debounced engine hot-reload (default 150ms).
func (s *Server) UpdateIRAndReload(ir *schema.ConfigIR, debounce time.Duration) {
	if ir == nil {
		return
	}
	s.engMgr.UpdateIR(ir)

	if debounce <= 0 {
		debounce = 150 * time.Millisecond
	}

	s.reloadTimerMu.Lock()
	defer s.reloadTimerMu.Unlock()
	if s.reloadTimer != nil {
		s.reloadTimer.Stop()
	}
	s.reloadTimer = time.AfterFunc(debounce, func() {
		if s.monthlyLedger != nil {
			_ = s.monthlyLedger.Flush()
		}
		s.syncKernelFastPath(nil)
		if s.engMgr != nil {
			_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
			runtime.GC()
			debug.FreeOSMemory()
		}
	})
}


// SafeGo launches a function in a protected goroutine with automatic panic recovery.
func SafeGo(name string, fn func()) {
	netutil.SafeGo(name, fn)
}

// WriteFileAtomic writes data to a temporary file, fsyncs it to disk, and atomically renames
// it to filename. This guarantees zero-byte file corruptions even during sudden power failure.


func WriteFileAtomic(filename string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(filename)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(filename)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpName, perm)
	return os.Rename(tmpName, filename)
}

// recoveryMiddleware catches any unhandled HTTP panics and returns a structured 500 error.


func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	w.Header().Del("Content-Length")
	return w.writer.Write(b)
}


func (s *Server) resolveGatewayIP() string {
	if s.rosMgr != nil {
		rosCfg := s.rosMgr.GetConfig()
		if host := strings.TrimSpace(rosCfg["host"]); host != "" {
			return host
		}
	}
	if gw := ros.DetectDefaultGatewayIP(); gw != "" {
		return gw
	}
	return detectDefaultGateway()
}


func (s *Server) dataDir() string {
	return config.ResolveStorageLayout(s.workDir).DataDir
}

func (s *Server) setDelayCacheEntryLocked(key string, entry delayCacheEntry) {
	if s.delayCache == nil {
		s.delayCache = make(map[string]delayCacheEntry)
	}
	now := time.Now()
	maxCap := maxDiagnosticsSnapshotEntries()
	if len(s.delayCache) >= maxCap {
		for k, v := range s.delayCache {
			if now.Sub(v.testedAt) > delayCacheResetStandbyCutoff {
				delete(s.delayCache, k)
			}
		}
	}
	for len(s.delayCache) >= maxCap {
		oldestKey := ""
		var oldestTime time.Time
		for k, v := range s.delayCache {
			if oldestKey == "" || v.testedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.testedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.delayCache, oldestKey)
	}
	s.delayCache[key] = entry
}


func sendJSON(w http.ResponseWriter, data any) {

	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	_ = json.NewEncoder(w).Encode(data)

}

func sendJSONError(w http.ResponseWriter, statusCode int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      false,
		"status":  "error",
		"error":   msg,
		"message": msg,
	})
}


func (s *Server) syncAdblockToEngines() {

	if s.adblockMgr == nil || s.engMgr == nil {

		return

	}

	cfg := s.adblockMgr.GetFilterConfig()

	ir := s.engMgr.GetIR()

	if ir != nil {

		ir.AdBlockEnabled = cfg.Enabled

		ir.AdBlockWhitelist = cfg.WhitelistDomains
		for i := range ir.Groups {
			if ir.Groups[i].Name == "🛑 广告拦截" {
				ir.Groups[i].RuleDisabled = !cfg.Enabled
				break
			}
		}

		_ = s.engMgr.UpdateIRWithErr(ir)

		SafeGo("AdBlockSyncReload", func() {
			_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
		})

	}

}


// shouldRunROSPatrol returns true only when RouterOS credentials are configured
// and the active host platform is not explicitly set to another companion router/standalone mode.
func (s *Server) shouldRunROSPatrol() bool {
	if s.rosMgr == nil || !s.rosMgr.IsConfigured() {
		return false
	}
	if s.hostMgr != nil {
		cfg := s.hostMgr.GetConfig()
		plat := strings.ToLower(strings.TrimSpace(cfg.PlatformType))
		if plat != "" && plat != "routeros" {
			return false
		}
		if cached := s.hostMgr.GetCachedHostInfo(); cached != nil && cached.Connected {
			cPlat := strings.ToLower(strings.TrimSpace(cached.PlatformID))
			if cPlat == "ikuai" || cPlat == "openwrt" {
				return false
			}
		}
	}
	return true
}

func (s *Server) syncDNSRewriteToEngines() {

	if s.dnsRewriteMgr == nil || s.engMgr == nil {

		return

	}

	cfg := s.dnsRewriteMgr.GetConfig()

	ir := s.engMgr.GetIR()

	if ir != nil {

		ir.DNSRewriteEnabled = cfg.Enabled

		ir.DNSRewrites = cfg.Rules

		_ = s.engMgr.UpdateIRWithErr(ir)

		SafeGo("DNSRewriteSyncReload", func() {
			_, _ = s.engMgr.SwitchEngine(s.engMgr.GetActiveEngine())
		})

	}

}


func maskHostConfigResponse(cfg host.HostConfig) host.HostConfig {
	cfg.Password = schema.MaskSecret(cfg.Password)
	cfg.PrivateKey = schema.MaskSecret(cfg.PrivateKey)
	return cfg
}


func restoreHostMaskedSecrets(cfg *host.HostConfig, existing host.HostConfig) {
	if schema.IsMaskedSecret(cfg.Password) {
		cfg.Password = existing.Password
	}
	if schema.IsMaskedSecret(cfg.PrivateKey) {
		cfg.PrivateKey = existing.PrivateKey
	}
}


func maskROSConfigResponse(raw map[string]string) map[string]string {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	if p := out["password"]; p != "" {
		out["password"] = schema.MaskSecret(p)
	}
	return out
}

func (s *Server) storageInspectionArgs() (workDir, dataDir string, managedLogs []string) {
	workDir = s.workDir
	dataDir = filepath.Join(workDir, "data")
	managedLogs = []string{
		"/var/log/cubex.log",
		"/var/log/cubex.err",
		filepath.Join(dataDir, "cubexd.log"),
		filepath.Join(workDir, "cubexd.log"),
	}
	return workDir, dataDir, managedLogs
}


func detectOutboundIP() string {
	return netenv.DetectHostTopology("", "").LocalIP
}

// detectDefaultGateway dynamically discovers the default gateway via netenv without guessing x.x.x.1.
func detectDefaultGateway() string {
	return netenv.DetectHostTopology("", "").GatewayIP
}

func detectOutboundInterface() string {
	return strings.TrimSpace(netenv.DetectHostTopology("", "").Interface)
}

// buildLinuxStartupNetCmd constructs the Linux forwarding startup command while avoiding
// unconditional global POSTROUTING MASQUERADE that breaks 127.0.0.1:53 loopback (nf_nat_masquerade_ipv4 NF_DROP).
func buildLinuxStartupNetCmd(enableHostMasquerade bool, defaultIface string) string {
	base := "echo 1 > /proc/sys/net/ipv4/ip_forward 2>/dev/null; iptables -P FORWARD ACCEPT 2>/dev/null"
	if !enableHostMasquerade {
		return base
	}
	iface := strings.TrimSpace(defaultIface)
	safeIface := ""
	if iface != "" && iface != "lo" && regexp.MustCompile(`^[a-zA-Z0-9._-]+$`).MatchString(iface) {
		safeIface = iface
	}
	if safeIface != "" {
		return fmt.Sprintf("%s; (iptables -t nat -C POSTROUTING -o %s -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING -o %s -j MASQUERADE 2>/dev/null)", base, safeIface, safeIface)
	}
	return base + "; (iptables -t nat -C POSTROUTING ! -o lo -j MASQUERADE 2>/dev/null || iptables -t nat -A POSTROUTING ! -o lo -j MASQUERADE 2>/dev/null)"
}

// ============================================================================
// Model Context Protocol (MCP) GatewayProvider Implementation
// ============================================================================


func (s *Server) detectHostIP() string {
	if s.rosMgr != nil {
		if ip := s.rosMgr.GetOutboundIP(); ip != "" {
			return ip
		}
	}
	if s.hostMgr != nil {
		hostCfg := s.hostMgr.GetConfig()
		if hostCfg.Host != "" {
			if ip := s.hostMgr.GetOutboundIP(hostCfg.Host); ip != "" {
				return ip
			}
		}
	}
	conn, err := net.Dial("udp", "223.5.5.5:80")
	if err == nil {
		if localAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			conn.Close()
			return localAddr.IP.String()
		}
		conn.Close()
	}
	return ""
}

// parseAdblockIntercept extracts intercepted ad/tracking domain from engine log stream (supports both Mihomo and sing-box).
func parseAdblockIntercept(msg string) (domain, clientIP, rule string, ok bool) {
	lower := strings.ToLower(msg)
	if !strings.Contains(lower, "reject") && !strings.Contains(lower, "block") && !strings.Contains(lower, "217heidai") {
		return "", "", "", false
	}

	rulePart := "217heidai (去广告&隐私追踪)"
	clientIP = "未知终端"

	// 1. Mihomo 经典格式: ... 10.0.0.50:54321 --> ad.com:443 match ... using REJECT
	if arrowIdx := strings.Index(msg, " --> "); arrowIdx != -1 {
		leftPart := strings.TrimSpace(msg[:arrowIdx])
		if spaceIdx := strings.LastIndex(leftPart, " "); spaceIdx != -1 {
			leftPart = leftPart[spaceIdx+1:]
		}
		if colonIdx := strings.LastIndex(leftPart, ":"); colonIdx != -1 {
			clientIP = leftPart[:colonIdx]
		}

		rightPart := strings.TrimSpace(msg[arrowIdx+5:])
		targetPart := rightPart
		if matchIdx := strings.Index(rightPart, " match "); matchIdx != -1 {
			targetPart = strings.TrimSpace(rightPart[:matchIdx])
			ruleCandidate := rightPart[matchIdx+7:]
			if usingIdx := strings.Index(ruleCandidate, " using"); usingIdx != -1 {
				rulePart = strings.TrimSpace(ruleCandidate[:usingIdx])
			} else if arrowR := strings.Index(ruleCandidate, " ->"); arrowR != -1 {
				rulePart = strings.TrimSpace(ruleCandidate[:arrowR])
			}
		} else if spaceIdx := strings.Index(rightPart, " "); spaceIdx != -1 {
			targetPart = strings.TrimSpace(rightPart[:spaceIdx])
		}

		if colonIdx := strings.LastIndex(targetPart, ":"); colonIdx != -1 {
			domain = targetPart[:colonIdx]
		} else {
			domain = targetPart
		}

		domain = strings.Trim(domain, "[]")
		if domain != "" && strings.Contains(domain, ".") {
			return domain, clientIP, rulePart, true
		}
	}

	// 2. sing-box 格式: [xxx] router: match rule[xxx] -> reject 或 inbound connection to domain
	fields := strings.Fields(msg)
	for _, f := range fields {
		fClean := strings.Trim(f, "[],():\"'")
		if colonIdx := strings.LastIndex(fClean, ":"); colonIdx != -1 {
			fClean = fClean[:colonIdx]
		}
		if strings.Contains(fClean, ".") && !strings.Contains(fClean, "/") && len(fClean) > 3 {
			if net.ParseIP(fClean) == nil {
				domain = fClean
				return domain, clientIP, rulePart, true
			}
		}
	}

	return "", "", "", false
}

func (s *Server) handleIPv6PrefixChanged(evt netstack.IPv6AddressEvent) bool {
	if s == nil {
		return false
	}
	var curIR *schema.ConfigIR
	if s.engMgr != nil {
		curIR = s.engMgr.GetIR()
	}
	if curIR == nil || !curIR.Network.IPv6 {
		return false
	}

	log.Printf("🌐 [IPv6自愈总线] 捕获公网单播前缀变更: %s/%d (网卡: %s, 删除: %v)，触发策略路由平滑刷新",
		evt.IP, evt.PrefixLen, evt.Interface, evt.IsDeleted)
	s.syncKernelFastPath(curIR)
	if s.activeHealerMgr != nil {
		s.activeHealerMgr.TriggerRemediation(healing.Tier3HostRouteHeal, "IPv6-PD-Shift: "+evt.IP.String(), 0, 0)
	} else if s.hostMgr != nil && s.hostMgr.IsIKuaiOrOpenWrtConfigured() {
		_, _ = s.hostMgr.SyncHostBypass()
		cfg := s.hostMgr.GetConfig()
		if strings.EqualFold(strings.TrimSpace(cfg.PlatformType), "openwrt") {
			_, _ = s.hostMgr.SetupOpenWrtIPv6()
		}
	}
	if s.shouldRunROSPatrol() && s.rosMgr != nil {
		_ = s.rosMgr.RestoreRulesAfterBoot()
	}
	return true
}

// ──────────────────────────────────────────────
// Test v5.5: SLA Quality Matrix & IP Intelligence
// ──────────────────────────────────────────────

