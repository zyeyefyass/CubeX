package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func linkOrCopyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	if err := os.Link(src, dst); err == nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		t.Fatalf("copy %s -> %s: %v", src, dst, err)
	}
	_ = out.Close()
}

func locateRealCoreBinary(repoRoot, name string) string {
	if runtime.GOOS == "windows" {
		for _, p := range []string{
			filepath.Join(repoRoot, "bin", "windows", name+".exe"),
			filepath.Join(repoRoot, "bin", name+".exe"),
		} {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
		return ""
	}
	for _, p := range []string{
		filepath.Join(repoRoot, "bin", runtime.GOARCH, name),
		filepath.Join(repoRoot, "bin", name),
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func setupRealDualCoreSingleStoreSandbox(t *testing.T) (workDir string, layout config.StoreLayout) {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repoRoot: %v", err)
	}

	mihomoSrc := locateRealCoreBinary(repoRoot, "mihomo")
	singboxSrc := locateRealCoreBinary(repoRoot, "sing-box")
	if mihomoSrc == "" || singboxSrc == "" {
		if os.Getenv("CUBEX_REQUIRE_REAL_CORES") == "1" {
			t.Fatalf("real dual-core binaries missing (mihomo=%q, sing-box=%q)", mihomoSrc, singboxSrc)
		}
		t.Skipf("real dual-core binaries not present in worktree bin/ (set CUBEX_REQUIRE_REAL_CORES=1 to enforce): mihomo=%q, sing-box=%q", mihomoSrc, singboxSrc)
	}

	workDir = t.TempDir()
	storeDir := filepath.Join(workDir, "store")
	if err := os.MkdirAll(filepath.Join(storeDir, "data"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(storeDir, "etc", "rules"), 0755); err != nil {
		t.Fatal(err)
	}
	manifest := config.InstallManifest{
		SchemaVersion: config.ManifestSchemaVersion,
		Version:       "v10.0",
		PlatformID:    "linux_generic",
		DeployMethod:  "docker",
		InstallDir:    workDir,
		StorageMode:   config.StorageModeSingleStore,
		StoreDir:      storeDir,
		DataDir:       filepath.Join(storeDir, "data"),
		EtcDir:        filepath.Join(storeDir, "etc"),
		ListenPort:    2026,
	}
	if err := config.SaveInstallManifest(filepath.Join(storeDir, config.ManifestFileName), &manifest); err != nil {
		t.Fatalf("save manifest: %v", err)
	}

	layout = config.ResolveStorageLayout(workDir)
	if layout.Mode != config.StorageModeSingleStore {
		t.Fatalf("expected single_store layout, got %s", layout.Mode)
	}

	// Stage real binaries into sandbox bin/
	if runtime.GOOS == "windows" {
		linkOrCopyFile(t, mihomoSrc, filepath.Join(workDir, "bin", "windows", "mihomo.exe"))
		linkOrCopyFile(t, singboxSrc, filepath.Join(workDir, "bin", "windows", "sing-box.exe"))
	} else {
		linkOrCopyFile(t, mihomoSrc, filepath.Join(workDir, "bin", runtime.GOARCH, "mihomo"))
		linkOrCopyFile(t, singboxSrc, filepath.Join(workDir, "bin", runtime.GOARCH, "sing-box"))
	}

	// Stage offline geodata and MRS/SRS rule sets into store/etc/
	repoEtc := filepath.Join(repoRoot, "etc")
	for _, geo := range []string{"GeoIP.dat", "geoip.metadb", "geosite.dat"} {
		src := filepath.Join(repoEtc, geo)
		if st, sErr := os.Stat(src); sErr == nil && !st.IsDir() {
			linkOrCopyFile(t, src, filepath.Join(layout.EtcDir, geo))
		}
	}
	rulesSrcDir := filepath.Join(repoEtc, "rules")
	entries, err := os.ReadDir(rulesSrcDir)
	if err != nil {
		t.Fatalf("read etc/rules: %v", err)
	}
	linkedRules := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasSuffix(name, ".mrs") || strings.HasSuffix(name, ".srs") {
			linkOrCopyFile(t, filepath.Join(rulesSrcDir, name), filepath.Join(layout.EtcDir, "rules", name))
			linkedRules++
		}
	}
	if linkedRules == 0 {
		t.Fatal("expected MRS/SRS rule files in etc/rules, found 0")
	}

	return workDir, layout
}

func reserveFreeTCPAndUDPPort(t *testing.T) int {
	t.Helper()
	for i := 0; i < 16; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve tcp port: %v", err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		if port == 53 || port == 1053 {
			continue
		}
		udpConn, uErr := net.ListenPacket("udp", fmt.Sprintf("127.0.0.1:%d", port))
		if uErr == nil {
			_ = udpConn.Close()
			return port
		}
	}
	t.Fatal("failed to reserve free TCP+UDP port")
	return 0
}

func isPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if runtime.GOOS == "windows" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "tasklist", "/FI", fmt.Sprintf("PID eq %d", pid), "/FO", "CSV", "/NH").Output()
		if err != nil {
			return false
		}
		s := strings.TrimSpace(string(out))
		return strings.Contains(s, fmt.Sprintf("\"%d\"", pid))
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func verifyClashAPIVersionAndProxyForward(t *testing.T, clashPort, mixedPort int, wantEngine schema.EngineType, targetEchoURL string) string {
	t.Helper()
	httpCli := &http.Client{Timeout: 2 * time.Second}

	// 1. Verify Clash API /version matches target engine persona
	verResp, err := httpCli.Get(fmt.Sprintf("http://127.0.0.1:%d/version", clashPort))
	if err != nil {
		t.Fatalf("GET Clash API /version for %s failed: %v", wantEngine, err)
	}
	defer verResp.Body.Close()
	if verResp.StatusCode != http.StatusOK {
		t.Fatalf("Clash API /version status=%d, want 200", verResp.StatusCode)
	}
	var verPayload struct {
		Meta    bool   `json:"meta"`
		Premium bool   `json:"premium"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(verResp.Body).Decode(&verPayload); err != nil {
		t.Fatalf("decode /version: %v", err)
	}
	lowVer := strings.ToLower(verPayload.Version)
	if wantEngine == schema.EngineMihomo && (!verPayload.Meta || strings.Contains(lowVer, "sing-box")) {
		t.Fatalf("expected Mihomo Clash API, got %+v", verPayload)
	}
	if wantEngine == schema.EngineSingbox && !strings.Contains(lowVer, "sing-box") {
		t.Fatalf("expected sing-box Clash API (version containing 'sing-box'), got %+v", verPayload)
	}

	// 2. Verify MixedPort HTTP proxy forwards traffic to local target server with 0 external network dependency
	proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixedPort))
	if err != nil {
		t.Fatal(err)
	}
	proxyTransport := &http.Transport{
		Proxy:             http.ProxyURL(proxyURL),
		DisableKeepAlives: true,
	}
	defer proxyTransport.CloseIdleConnections()
	proxyCli := &http.Client{
		Transport: proxyTransport,
		Timeout:   3 * time.Second,
	}

	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		resp, reqErr := proxyCli.Get(targetEchoURL)
		if reqErr == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == "cubex-v10-dataplane-ok" {
				return verPayload.Version
			}
			lastErr = fmt.Errorf("unexpected status=%d body=%q", resp.StatusCode, string(body))
		} else {
			lastErr = reqErr
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatalf("MixedPort (%d) proxy forwarding check failed on %s: %v", mixedPort, wantEngine, lastErr)
	return ""
}

func containsLifecycleState(states []CoreLifecycleState, want CoreLifecycleState) bool {
	for _, s := range states {
		if s == want {
			return true
		}
	}
	return false
}

// TestPhase5_RealDualCoreFourRoundtripHotSwapAndLKGRollback drives real sing-box v1.14.7 and Mihomo v1.19.34
// binaries inside an isolated no-proxy single_store sandbox to verify DoD #2 & #5 end-to-end.
func TestPhase5_RealDualCoreFourRoundtripHotSwapAndLKGRollback(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")
	t.Setenv("CUBEX_DISABLE_TUN", "1")

	origProbe := tunProbeFunc
	defer func() { tunProbeFunc = origProbe }()
	tunProbeFunc = func() (bool, string) { return true, "sandbox tun disabled" }

	workDir, layout := setupRealDualCoreSingleStoreSandbox(t)

	// Local loopback target server for zero-internet MixedPort forwarding verification
	echoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("cubex-v10-dataplane-ok"))
	}))
	defer echoSrv.Close()

	_, clashPort := reserveFreeTCPAddr(t)
	_, mixedPort := reserveFreeTCPAddr(t)
	dnsPort := reserveFreeTCPAndUDPPort(t)

	ir := schema.NewDefaultIR()
	ir.Meta.ActiveEngine = schema.EngineMihomo
	ir.Meta.ProxyMode = schema.ModeDirect
	ir.Network.ClashAPIPort = clashPort
	ir.Network.MixedPort = mixedPort
	ir.Network.RedirPort = 0
	ir.Network.TProxyPort = 0
	ir.Network.DNSPort = dnsPort
	ir.Network.IPv6 = false
	ir.Proxies = []schema.ProxyNode{
		{
			Name:     "Sandbox-SS-Node",
			Type:     "ss",
			Server:   "203.0.113.10",
			Port:     18388,
			Cipher:   "aes-128-gcm",
			Password: "cubex-v10-test-password",
		},
	}
	schema.SyncAllStrategyGroups(ir)

	mgr := NewManager(workDir, ir)
	seenPIDs := make([]int, 0, 8)
	defer func() {
		mgr.Stop()
	}()

	if got := mgr.GetLifecycleState(); got != LifecycleStopped {
		t.Fatalf("initial lifecycle state = %q, want %q", got, LifecycleStopped)
	}

	// 1. Cold boot Mihomo & verify immediate LKG persistence + single_store isolation
	bootRes, err := mgr.SwitchEngine(schema.EngineMihomo)
	if err != nil || !bootRes.Success {
		t.Fatalf("cold boot Mihomo failed: err=%v res=%+v", err, bootRes)
	}
	if mgr.GetLifecycleState() != LifecycleRunning {
		t.Fatalf("lifecycle after cold boot = %q, want %q", mgr.GetLifecycleState(), LifecycleRunning)
	}
	mhVer := verifyClashAPIVersionAndProxyForward(t, clashPort, mixedPort, schema.EngineMihomo, echoSrv.URL)
	bootPID := mgr.GetCurrentProcPID()
	if bootPID <= 0 {
		t.Fatalf("expected positive PID for Mihomo, got %d", bootPID)
	}
	seenPIDs = append(seenPIDs, bootPID)

	// Verify immediate LKG files in store/data & store/etc (no 60s wait) and zero legacy leak
	lkgPath := filepath.Join(layout.DataDir, "config.last-known-good.json")
	if _, err := os.Stat(lkgPath); err != nil {
		t.Fatalf("expected immediate LKG snapshot at %s: %v", lkgPath, err)
	}
	if _, err := os.Stat(filepath.Join(layout.EtcDir, "config.yaml.bak")); err != nil {
		t.Fatalf("expected Mihomo LKG config backup at store/etc/config.yaml.bak: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workDir, "data")); !os.IsNotExist(err) {
		t.Fatalf("unexpected legacy workDir/data directory created in single_store mode")
	}

	// 2. Execute 2 full round-trips (4 consecutive hot-swaps): Mihomo -> sing-box -> Mihomo -> sing-box -> Mihomo -> sing-box
	swapSequence := []schema.EngineType{
		schema.EngineSingbox, // Hop 1: Mihomo -> sing-box
		schema.EngineMihomo,  // Hop 2: sing-box -> Mihomo (Round 1 complete)
		schema.EngineSingbox, // Hop 3: Mihomo -> sing-box
		schema.EngineMihomo,  // Hop 4: sing-box -> Mihomo (Round 2 complete)
		schema.EngineSingbox, // Bonus Hop: verify Mihomo -> sing-box -> Mihomo -> sing-box chain ends clean on sing-box too
	}
	var sbVer string
	prevPID := bootPID
	for idx, target := range swapSequence {
		res, sErr := mgr.SwitchEngine(target)
		if sErr != nil || !res.Success {
			t.Fatalf("hot-swap #%d to %s failed: err=%v res=%+v", idx+1, target, sErr, res)
		}
		if mgr.GetActiveEngine() != target {
			t.Fatalf("hot-swap #%d activeEngine=%s, want %s", idx+1, mgr.GetActiveEngine(), target)
		}
		if mgr.GetLifecycleState() != LifecycleRunning || res.LifecycleState != LifecycleRunning {
			t.Fatalf("hot-swap #%d lifecycle=%s/%s, want running", idx+1, mgr.GetLifecycleState(), res.LifecycleState)
		}
		ver := verifyClashAPIVersionAndProxyForward(t, clashPort, mixedPort, target, echoSrv.URL)
		if target == schema.EngineSingbox {
			sbVer = ver
		}
		curPID := mgr.GetCurrentProcPID()
		if curPID <= 0 || curPID == prevPID {
			t.Fatalf("hot-swap #%d expected new PID != %d, got %d", idx+1, prevPID, curPID)
		}
		// Previous core PID must be cleanly terminated
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) && isPIDAlive(prevPID) {
			time.Sleep(25 * time.Millisecond)
		}
		if isPIDAlive(prevPID) {
			t.Fatalf("hot-swap #%d left previous core PID %d alive", idx+1, prevPID)
		}
		seenPIDs = append(seenPIDs, curPID)
		prevPID = curPID
	}
	t.Logf("Verified real dual-core 2-roundtrip hot-swap: Mihomo=%s, sing-box=%s", mhVer, sbVer)
	if config.DefaultSingBoxVersion != "v1.14.10" {
		t.Fatalf("DefaultSingBoxVersion = %q, want v1.14.10", config.DefaultSingBoxVersion)
	}
	if !strings.Contains(sbVer, "1.14.10") {
		t.Fatalf("expected real sing-box Clash API version to contain 1.14.10, got %q", sbVer)
	}

	// 3A. Fault Injection #1 (Pre-flight dry-run on real mihomo.exe -t catches corrupt config & restores LKG IR without dropping active core)
	badIR := mgr.GetIR()
	badIR.Meta.ActiveProfile = "corrupted-attempt"
	if err := mgr.UpdateIRWithErr(badIR); err != nil {
		t.Fatalf("UpdateIRWithErr(badIR) failed: %v", err)
	}
	// Inject corrupt YAML into precompiled cache so real `mihomo.exe -t` executes and rejects it during LifecycleValidating
	mgr.precompiledMu.Lock()
	mgr.precompiledConfig[schema.EngineMihomo] = []byte("mixed-port: [unclosed-corrupt-yaml\n")
	mgr.precompiledMu.Unlock()

	preDryPID := mgr.GetCurrentProcPID()
	failRes1, failErr1 := mgr.SwitchEngine(schema.EngineMihomo)
	if failErr1 == nil || failRes1 == nil || failRes1.Success {
		t.Fatalf("expected SwitchEngine with corrupt YAML to fail real mihomo -t dry-run, got err=%v res=%+v", failErr1, failRes1)
	}
	if !strings.Contains(failRes1.ErrorMessage, "dry-run") {
		t.Fatalf("expected dry-run error message, got %q", failRes1.ErrorMessage)
	}
	if !failRes1.RolledBack || mgr.GetLifecycleState() != LifecycleRunning {
		t.Fatalf("expected dry-run failure to rollback IR and stay running, got res=%+v state=%s", failRes1, mgr.GetLifecycleState())
	}
	if mgr.GetCurrentProcPID() != preDryPID {
		t.Fatalf("expected active sing-box PID %d to survive dry-run rejection uninterrupted, got %d", preDryPID, mgr.GetCurrentProcPID())
	}
	if gotProfile := mgr.GetIR().Meta.ActiveProfile; gotProfile != "balanced" {
		t.Fatalf("expected memory ConfigIR ActiveProfile restored to LKG 'balanced', got %q", gotProfile)
	}

	// 3B. Fault Injection #2 (Runtime port collision / startup probe failure triggers process-level rollback to LKG core & IR)
	blockerLn, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen blocker: %v", err)
	}
	blockedClashPort := blockerLn.Addr().(*net.TCPAddr).Port
	defer blockerLn.Close()
	if blockerLo, loErr := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", blockedClashPort)); loErr == nil {
		defer blockerLo.Close()
	}

	runtimeBadIR := mgr.GetIR()
	runtimeBadIR.Network.ClashAPIPort = blockedClashPort // valid syntax for dry-run, but fails bind at runtime!
	if err := mgr.UpdateIRWithErr(runtimeBadIR); err != nil {
		t.Fatalf("UpdateIRWithErr(runtimeBadIR) failed: %v", err)
	}
	failRes2, failErr2 := mgr.SwitchEngine(schema.EngineMihomo)
	if failErr2 == nil || failRes2 == nil || failRes2.Success {
		t.Fatalf("expected runtime bind collision on port %d to fail SwitchEngine, got err=%v res=%+v", blockedClashPort, failErr2, failRes2)
	}
	if !failRes2.RolledBack {
		t.Fatalf("expected process-level rollback to succeed (RolledBack=true), got res=%+v", failRes2)
	}
	snap := mgr.GetLifecycleSnapshot()
	if snap.State != LifecycleRunning || !containsLifecycleState(snap.RecentStates, LifecycleRollingBack) {
		t.Fatalf("expected lifecycle trail to pass through rolling_back -> running, got %+v", snap)
	}
	if mgr.GetActiveEngine() != schema.EngineSingbox {
		t.Fatalf("expected rollback to restore activeEngine=sing-box, got %s", mgr.GetActiveEngine())
	}
	// Verify both memory IR and persisted store/data/config.ir.json rolled back to LKG clashPort (not blockedClashPort!)
	if gotPort := mgr.GetIR().Network.ClashAPIPort; gotPort != clashPort {
		t.Fatalf("expected memory ConfigIR ClashAPIPort restored to LKG %d, got %d", clashPort, gotPort)
	}
	diskRaw, err := os.ReadFile(filepath.Join(layout.DataDir, "config.ir.json"))
	if err != nil {
		t.Fatalf("read restored config.ir.json: %v", err)
	}
	var diskIR schema.ConfigIR
	if err := json.Unmarshal(diskRaw, &diskIR); err != nil {
		t.Fatalf("unmarshal restored config.ir.json: %v", err)
	}
	if diskIR.Network.ClashAPIPort != clashPort || diskIR.Meta.ActiveEngine != schema.EngineSingbox {
		t.Fatalf("disk config.ir.json was not restored to LKG: got port=%d engine=%s, want port=%d engine=sing-box",
			diskIR.Network.ClashAPIPort, diskIR.Meta.ActiveEngine, clashPort)
	}
	verifyClashAPIVersionAndProxyForward(t, clashPort, mixedPort, schema.EngineSingbox, echoSrv.URL)
	seenPIDs = append(seenPIDs, mgr.GetCurrentProcPID())

	// 4. Stop() and verify 0 zombie processes & 0 residual port bindings
	mgr.Stop()
	if mgr.GetLifecycleState() != LifecycleStopped {
		t.Fatalf("expected lifecycle state stopped after Stop(), got %s", mgr.GetLifecycleState())
	}
	if mgr.IsCoreReady() || mgr.GetCurrentProcPID() != 0 {
		t.Fatalf("expected coreReady=false and PID=0 after Stop(), got ready=%v pid=%d", mgr.IsCoreReady(), mgr.GetCurrentProcPID())
	}

	for _, pid := range seenPIDs {
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) && isPIDAlive(pid) {
			time.Sleep(25 * time.Millisecond)
		}
		if isPIDAlive(pid) {
			t.Fatalf("zombie/orphan core process detected after Stop(): PID %d is still alive", pid)
		}
	}
	for _, port := range []int{clashPort, mixedPort, dnsPort} {
		if !isTCPPortFree(port) {
			t.Fatalf("port %d remained occupied after Stop() (expected 100%% port release)", port)
		}
	}
	_ = strconv.Itoa(len(seenPIDs))
}
