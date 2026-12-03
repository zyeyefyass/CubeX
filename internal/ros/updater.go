package ros

import (
	"context"

	"archive/tar"

	"archive/zip"

	"bytes"

	"compress/gzip"

	"crypto/tls"

	"encoding/json"

	"fmt"

	"io"

	"log"

	"net"

	"net/http"

	"net/url"

	"os"

	"os/exec"

	"path"

	"path/filepath"

	"runtime"

	"strconv"

	"strings"

	"sync"

	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
)

var injectedPanelVersion string

// SetLocalPanelVersion 允许主控进程注入编译期版本号，避免硬编码兜底漂移。
func SetLocalPanelVersion(v string) {
	injectedPanelVersion = strings.TrimSpace(v)
}

// Manager handles RouterOS connectivity, Mihomo core upgrades,

// CubeX web panel upgrades, and firmware upgrade triggers.

type binaryVersionCacheEntry struct {
	path        string
	modTimeNano int64
	size        int64
	version     string
	valid       bool
}

type Manager struct {
	isUpdatingGeo bool

	geoStatusCache *GeoDataStatus

	geoCacheTime time.Time

	rootDir string

	binDir string

	dataDir string

	metaFile string

	mu        sync.RWMutex
	upgradeMu sync.Mutex
	routingMu sync.Mutex

	config ROSConfig

	configFile string

	// URLOptimizer optionally rewrites download URLs through custom mirror

	URLOptimizer func(rawURL string) string
	urlOptMu     sync.RWMutex

	mixedPortProvider func() int
	mixedPortMu       sync.RWMutex

	lastConnected bool

	lastConnectedAt time.Time

	lastVersion string

	lastFreeHddSpace int64

	lastTotalHddSpace int64

	cachedLatestMihomo string

	cachedLatestSingbox string

	cachedLatestPanel string

	cachedLatestGeoVer string

	cachedLatestGeoRules int

	cachedVerTime time.Time

	lastContainerMem float64

	lastContainerMemAt time.Time

	httpClient   *http.Client
	httpClientMu sync.Mutex
	stopCh       chan struct{}
	stopOnce     sync.Once

	verCacheMu         sync.RWMutex
	singboxVerCache    binaryVersionCacheEntry
	mihomoVerCache     binaryVersionCacheEntry
	localVerExecHook   func(binPath string, args ...string) ([]byte, error)
	latestMihomoVerFn  func() (string, error)
	latestSingboxVerFn func() (string, error)

	lastGeoResult *GeoUpdateResult
	lastGeoError  string
}

func (m *Manager) getHTTPClient() *http.Client {

	m.httpClientMu.Lock()
	defer m.httpClientMu.Unlock()

	if m.httpClient == nil {

		dialer := &net.Dialer{

			Timeout: 10 * time.Second,

			KeepAlive: 30 * time.Second,

			Resolver: &net.Resolver{

				PreferGo: true,

				Dial: func(ctx context.Context, network, address string) (net.Conn, error) {

					d := net.Dialer{Timeout: 3 * time.Second}

					conn, err := d.DialContext(ctx, "udp", "223.5.5.5:53")

					if err != nil {

						conn, err = d.DialContext(ctx, "udp", "119.29.29.29:53")

						if err != nil {

							return d.DialContext(ctx, "udp", "114.114.114.114:53")

						}

					}

					return conn, nil

				},
			},
		}

		tr := &http.Transport{

			Proxy: http.ProxyFromEnvironment,

			DialContext: dialer.DialContext,

			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},

			MaxIdleConns: 10,

			MaxIdleConnsPerHost: 5,

			IdleConnTimeout: 30 * time.Second,
		}

		m.httpClient = &http.Client{

			Transport: tr,

			Timeout: 15 * time.Second,
		}

	}

	return m.httpClient

}

// ROSConfig stores the RouterOS connection settings.

type ROSConfig struct {
	Host string `json:"host"`

	Port string `json:"port"`

	User string `json:"user"`

	Password string `json:"password"`
}

// NewManager initialises the ROS and system upgrade manager.

// DetectDefaultGatewayIP inspects the host's routing table via netenv without guessing x.x.x.1.
func DetectDefaultGatewayIP() string {
	return netenv.DetectHostTopology("", "").GatewayIP
}

func NewManager(rootDir string) *Manager {
	defaultHost := DetectDefaultGatewayIP()

	m := &Manager{
		rootDir:    rootDir,
		binDir:     filepath.Join(rootDir, "bin"),
		dataDir:    filepath.Join(rootDir, "data"),
		metaFile:   filepath.Join(rootDir, "meta.json"),
		configFile: filepath.Join(rootDir, "data", "ros-config.json"),
		config:     ROSConfig{Host: defaultHost, Port: "80", User: "", Password: ""},
		stopCh:     make(chan struct{}),
	}

	m.loadConfig()
	if m.config.Host == "" {
		m.config.Host = defaultHost
	}

	// Launch background worker for periodic non-blocking version checks

	go m.startAsyncVersionWorker()

	return m

}

// SetURLOptimizer sets the URL rewrite hook safely under dedicated mutex.
func (m *Manager) SetURLOptimizer(fn func(rawURL string) string) {
	m.urlOptMu.Lock()
	m.URLOptimizer = fn
	m.urlOptMu.Unlock()
}

func (m *Manager) optimizeURL(rawURL string) string {
	m.urlOptMu.RLock()
	fn := m.URLOptimizer
	m.urlOptMu.RUnlock()
	if fn != nil {
		return fn(rawURL)
	}
	return rawURL
}

// SetMixedPortProvider injects a dynamic provider for the active IR mixed proxy port.
func (m *Manager) SetMixedPortProvider(fn func() int) {
	m.mixedPortMu.Lock()
	m.mixedPortProvider = fn
	m.mixedPortMu.Unlock()
}

func (m *Manager) resolveMixedProxyURL() string {
	irPort := 0
	m.mixedPortMu.RLock()
	fn := m.mixedPortProvider
	m.mixedPortMu.RUnlock()
	if fn != nil {
		irPort = fn()
	}
	if irPort <= 0 && m.dataDir != "" {
		if data, err := os.ReadFile(filepath.Join(m.dataDir, "config.ir.json")); err == nil {
			var ir struct {
				Network struct {
					MixedPort int `json:"mixed_port"`
				} `json:"network"`
			}
			if json.Unmarshal(data, &ir) == nil && ir.Network.MixedPort > 0 {
				irPort = ir.Network.MixedPort
			}
		}
	}
	return config.ResolveMixedProxyURL(irPort)
}

// Close stops background RouterOS manager workers cleanly.
func (m *Manager) Close() {
	m.stopOnce.Do(func() {
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
}

func (m *Manager) startAsyncVersionWorker() {

	select {
	case <-time.After(1 * time.Second):
	case <-m.stopCh:
		return
	}

	m.refreshVersionsAsync()

	ticker := time.NewTicker(2 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.refreshVersionsAsync()
		}
	}

}

func (m *Manager) refreshVersionsAsync() {

	var wg sync.WaitGroup

	var latestMihomo, latestPanel, latestSingbox string

	var latestGeoRules int

	var latestGeoVer string

	wg.Add(4)

	go func() {

		defer wg.Done()

		latestMihomo, _ = m.fetchLatestMihomoVersion()

	}()

	go func() {

		defer wg.Done()

		latestPanel, _ = m.fetchLatestPanelVersion()

	}()

	go func() {

		defer wg.Done()

		latestSingbox, _ = m.fetchLatestSingboxVersion()

	}()

	go func() {

		defer wg.Done()

		latestGeoRules, latestGeoVer = m.fetch217HeidaiMeta()

	}()

	wg.Wait()

	m.mu.Lock()

	defer m.mu.Unlock()

	if latestMihomo != "" {

		m.cachedLatestMihomo = latestMihomo

	}

	if latestPanel != "" {

		m.cachedLatestPanel = latestPanel

	}

	if latestSingbox != "" {

		m.cachedLatestSingbox = latestSingbox

	}

	if latestGeoVer != "" && latestGeoVer != "--" {

		m.cachedLatestGeoVer = latestGeoVer

	}

	if latestGeoRules > 0 {

		m.cachedLatestGeoRules = latestGeoRules

	}

	m.cachedVerTime = time.Now()

}

// ──────────────────────────────────────────────

// Overview

// ──────────────────────────────────────────────

// GetOverview returns system, core, and panel version information.

func (m *Manager) GetOverview() map[string]any {

	mihomoVer := m.getLocalMihomoVersion()

	panelVer := m.getLocalPanelVersion()

	singboxVer := m.getLocalSingboxVersion()

	rosConnected, rosVersion := m.checkROSConnection()

	m.mu.RLock()
	latestMihomo := m.cachedLatestMihomo
	latestPanel := m.cachedLatestPanel
	latestSingbox := m.cachedLatestSingbox
	latestGeo := m.cachedLatestGeoVer
	freeHdd := m.lastFreeHddSpace
	totalHdd := m.lastTotalHddSpace
	m.mu.RUnlock()

	defSingboxVer, defMihomoVer := config.MetaCoreVersions(m.metaFile)

	if latestMihomo == "" {

		latestMihomo = defMihomoVer

	}

	if latestPanel == "" {
		latestPanel = panelVer
	}

	if latestSingbox == "" {

		latestSingbox = defSingboxVer

	}

	panelUpdateAvail := IsVersionNewer(latestPanel, panelVer)

	mihomoUpdateAvail := IsVersionNewer(latestMihomo, mihomoVer)

	singboxUpdateAvail := IsVersionNewer(latestSingbox, singboxVer)

	// Geo rules update detection (dynamically read from local metadata & real files, zero hardcoded dates/counts)
	snap := m.readLocalGeoSnapshot()
	geoVer := snap.Version
	geoUpdateAvail := latestGeo != "" && latestGeo != "--" && geoVer != "" && geoVer != "--" && latestGeo > geoVer
	effectiveLatestGeo := latestGeo
	if effectiveLatestGeo == "" {
		effectiveLatestGeo = geoVer
	}

	result := map[string]any{

		"ros_connected": rosConnected,

		"ros_version": rosVersion,

		"ros_free_hdd_mb": freeHdd / (1024 * 1024),

		"ros_total_hdd_mb": totalHdd / (1024 * 1024),

		"ros_hdd_warning": freeHdd > 0 && (freeHdd < 200*1024*1024),

		"mihomo_curr_version": mihomoVer,

		"mihomo_latest_version": latestMihomo,

		"mihomo_update_avail": mihomoUpdateAvail,

		"singbox_curr_version": singboxVer,

		"singbox_latest_version": latestSingbox,

		"singbox_update_avail": singboxUpdateAvail,

		"panel_curr_version": panelVer,

		"panel_latest_version": latestPanel,

		"panel_update_avail": panelUpdateAvail,

		"geodata_update_avail": geoUpdateAvail,

		"geodata_latest_version": effectiveLatestGeo,

		"update_available": mihomoUpdateAvail || singboxUpdateAvail || panelUpdateAvail || geoUpdateAvail,

		"arch": runtime.GOARCH,

		"geodata": map[string]any{

			"geoip_date": snap.GeoIPDate,

			"geosite_date": snap.GeoSiteDate,

			"adblock_rules": snap.RuleCount,
		},
	}

	return result

}

// ──────────────────────────────────────────────

// Panel Self-Upgrade

// ──────────────────────────────────────────────

// normalizeReleaseArch maps Go runtime.GOARCH to CubeX / upstream release architecture naming.
// Notably Go reports 32-bit ARM as "arm", while upstream Mihomo / sing-box / CubeX assets use "armv7".
func normalizeReleaseArch(goarch string) string {
	switch strings.ToLower(strings.TrimSpace(goarch)) {
	case "amd64", "x86_64":
		return "amd64"
	case "arm64", "aarch64":
		return "arm64"
	case "arm", "armv7", "armv7l", "armhf":
		return "armv7"
	default:
		return strings.ToLower(strings.TrimSpace(goarch))
	}
}

func mihomoAssetNameForArch(goarch, latestTag string) (string, error) {
	switch normalizeReleaseArch(goarch) {
	case "amd64":
		return fmt.Sprintf("mihomo-linux-amd64-compatible-%s.gz", latestTag), nil
	case "arm64":
		return fmt.Sprintf("mihomo-linux-arm64-%s.gz", latestTag), nil
	case "armv7":
		return fmt.Sprintf("mihomo-linux-armv7-%s.gz", latestTag), nil
	default:
		return "", fmt.Errorf("unsupported architecture: %s", goarch)
	}
}

func singboxTargetArchForGOARCH(goarch string) (string, error) {
	switch normalizeReleaseArch(goarch) {
	case "amd64":
		return "amd64", nil
	case "arm64":
		return "arm64", nil
	case "armv7":
		return "armv7", nil
	default:
		return "", fmt.Errorf("unsupported architecture: %s", goarch)
	}
}

func cubexPanelAssetNameForArch(goos, goarch string) string {
	if goos == "windows" {
		return "cubexd.exe"
	}
	return fmt.Sprintf("cubexd-linux-%s", normalizeReleaseArch(goarch))
}

// UpgradePanel downloads the latest cubexd binary and restarts the panel process.

func (m *Manager) UpgradePanel(force bool, restartFn func() error) (string, error) {

	m.upgradeMu.Lock()

	defer m.upgradeMu.Unlock()

	latestTag, err := m.fetchLatestPanelVersion()

	if err != nil {

		return "", fmt.Errorf("cannot check latest panel release: %w", err)

	}

	currTag := m.getEffectiveLocalPanelVersion()

	if allow, reason := ShouldAllowPanelUpgrade(latestTag, currTag, force); !allow {

		return currTag, fmt.Errorf("当前版本 (%s) 已是最新或高于云端版本 (%s)，无需升级 (%s)", currTag, latestTag, reason)

	}

	log.Printf("[Upgrade] Starting CubeX panel upgrade: %s -> %s", currTag, latestTag)

	arch := normalizeReleaseArch(runtime.GOARCH)

	destPath, err := os.Executable()

	if err != nil || destPath == "" {

		serverName := "cubexd"

		if runtime.GOOS == "windows" {

			serverName = "cubexd.exe"

		}

		destPath = filepath.Join(m.binDir, serverName)

	}

	tmpPath := destPath + ".new"

	backupPath := destPath + ".bak"

	effectiveTag := strings.ReplaceAll(latestTag, " ", "-")

	// Try candidate 1: direct binary asset

	assetName := cubexPanelAssetNameForArch(runtime.GOOS, arch)

	customBase := strings.TrimRight(strings.TrimSpace(os.Getenv("CUBEX_PANEL_UPDATE_BASE_URL")), "/")
	binURL := fmt.Sprintf(

		"https://github.com/zyeyefyass/CubeX/releases/download/%s/%s",

		effectiveTag, assetName,
	)

	if customBase != "" {
		binURL = fmt.Sprintf("%s/download/%s/%s", customBase, effectiveTag, assetName)
	} else {
		binURL = m.optimizeURL(binURL)
	}

	downloadErr := m.downloadFile(binURL, tmpPath)

	if downloadErr != nil {

		// Try candidate 2: extract binary from zip release package

		zipPkgName := fmt.Sprintf("CubeX-%s-linux-%s.zip", effectiveTag, arch)

		if runtime.GOOS == "windows" {

			zipPkgName = fmt.Sprintf("CubeX-%s-windows-%s.zip", effectiveTag, arch)

		}

		zipURL := fmt.Sprintf("https://github.com/zyeyefyass/CubeX/releases/download/%s/%s", effectiveTag, zipPkgName)
		if customBase != "" {
			zipURL = fmt.Sprintf("%s/download/%s/%s", customBase, effectiveTag, zipPkgName)
		} else {
			zipURL = m.optimizeURL(zipURL)
		}

		targetBinName := "cubexd"

		if runtime.GOOS == "windows" {

			targetBinName = "cubexd.exe"

		}

		downloadErr = m.downloadAndExtractZip(zipURL, targetBinName, tmpPath)

	}

	if downloadErr != nil {

		return "", fmt.Errorf("download panel binary failed: %w", downloadErr)

	}

	_ = os.Chmod(tmpPath, 0755)

	// Verify new binary by executing quick version test if possible

	if runtime.GOOS != "windows" {

		if out, err := exec.Command(tmpPath, "-help").CombinedOutput(); err != nil && len(out) == 0 {

			_ = os.Remove(tmpPath)

			return "", fmt.Errorf("downloaded binary verification failed: %w", err)

		}

	}

	// Backup current binary

	_ = os.Remove(backupPath)

	_ = os.Rename(destPath, backupPath)

	// Move new binary in place

	if err := os.Rename(tmpPath, destPath); err != nil {

		_ = os.Rename(backupPath, destPath) // Rollback

		return "", fmt.Errorf("replace panel binary failed: %w", err)

	}

	_ = os.Chmod(destPath, 0755)

	// Update meta.json with new version

	m.updateLocalMetaVersion(latestTag)

	// If restart function is provided, call it

	if restartFn != nil {

		go func() {

			time.Sleep(400 * time.Millisecond)

			_ = restartFn()

		}()

	}

	log.Printf("[Upgrade] CubeX panel successfully upgraded to %s", latestTag)

	return latestTag, nil

}

// ──────────────────────────────────────────────

// Mihomo Core Upgrade

// ──────────────────────────────────────────────

func (m *Manager) resolveEtcDir() string {
	if strings.TrimSpace(m.rootDir) != "" {
		layout := config.ResolveStorageLayout(m.rootDir)
		if layout.EtcDir != "" {
			if st, err := os.Stat(layout.EtcDir); err == nil && st.IsDir() {
				return layout.EtcDir
			}
		}
		return filepath.Join(m.rootDir, "etc")
	}
	return config.ResolveStorageLayout("").EtcDir
}

func (m *Manager) coreUpgradePaths(baseName string) (destPath, tmpPath, backupPath string) {
	_ = os.MkdirAll(m.binDir, 0755)
	if runtime.GOOS == "windows" {
		plain := filepath.Join(m.binDir, baseName)
		withExe := plain + ".exe"
		if st, err := os.Stat(plain); err == nil && !st.IsDir() {
			if _, exeErr := os.Stat(withExe); exeErr != nil {
				return plain, plain + ".new.exe", plain + ".bak"
			}
		}
		return withExe, withExe + ".new.exe", filepath.Join(m.binDir, baseName+".bak")
	}
	destPath = filepath.Join(m.binDir, baseName)
	return destPath, destPath + ".new", destPath + ".bak"
}

func (m *Manager) precheckCoreConfig(coreKind, tmpBinPath string) error {
	etcDir := m.resolveEtcDir()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	switch coreKind {
	case "singbox":
		cfgPath := filepath.Join(etcDir, "config.json")
		fi, err := os.Stat(cfgPath)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			return nil
		}
		cmd := exec.CommandContext(ctx, tmpBinPath, "check", "-c", cfgPath, "-D", etcDir)
		cmd.Dir = etcDir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("sing-box config precheck failed (%s): %w (%s)", cfgPath, err, strings.TrimSpace(string(out)))
		}
	case "mihomo":
		cfgPath := filepath.Join(etcDir, "config.yaml")
		fi, err := os.Stat(cfgPath)
		if err != nil || fi.IsDir() || fi.Size() == 0 {
			return nil
		}
		cmd := exec.CommandContext(ctx, tmpBinPath, "-t", "-d", etcDir, "-f", cfgPath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("mihomo config precheck failed (%s): %w (%s)", cfgPath, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

func restoreCoreBackup(destPath, backupPath string, hadExisting bool) error {
	if !hadExisting {
		_ = os.Remove(destPath)
		_ = os.Remove(backupPath)
		return nil
	}
	if err := os.Rename(backupPath, destPath); err != nil {
		_ = os.Remove(destPath)
		if err2 := os.Rename(backupPath, destPath); err2 != nil {
			return err2
		}
	}
	_ = os.Chmod(destPath, 0755)
	return nil
}

// UpgradeMihomoCore downloads the latest mihomo binary, prechecks existing config, and restarts the core with atomic rollback.

func (m *Manager) UpgradeMihomoCore(restartFn func() error) (string, error) {
	m.upgradeMu.Lock()
	defer m.upgradeMu.Unlock()

	latestTag, err := m.fetchLatestMihomoVersion()
	if err != nil {
		return "", fmt.Errorf("cannot fetch latest version: %w", err)
	}

	currentVer := m.getLocalMihomoVersion()
	if latestTag == currentVer {
		return currentVer, fmt.Errorf("already at latest version %s", currentVer)
	}

	log.Printf("[ROS] Upgrading mihomo from %s to %s", currentVer, latestTag)

	assetName, err := mihomoAssetNameForArch(runtime.GOARCH, latestTag)
	if err != nil {
		return "", err
	}

	downloadURL := m.optimizeURL(fmt.Sprintf(
		"https://github.com/MetaCubeX/mihomo/releases/download/%s/%s",
		latestTag, assetName,
	))

	mihomoPath, tmpPath, backupPath := m.coreUpgradePaths("mihomo")
	if err := m.downloadAndDecompress(downloadURL, tmpPath); err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	_ = os.Chmod(tmpPath, 0755)

	verCtx, verCancel := context.WithTimeout(context.Background(), 10*time.Second)
	out, err := exec.CommandContext(verCtx, tmpPath, "-v").CombinedOutput()
	verCancel()
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("downloaded binary verification failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	if err := m.precheckCoreConfig("mihomo", tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	hadExisting := false
	if st, statErr := os.Stat(mihomoPath); statErr == nil && !st.IsDir() {
		hadExisting = true
	}
	_ = os.Remove(backupPath)
	if hadExisting {
		if err := os.Rename(mihomoPath, backupPath); err != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("backup existing mihomo binary failed: %w", err)
		}
	}

	if err := os.Rename(tmpPath, mihomoPath); err != nil {
		_ = os.Remove(tmpPath)
		_ = restoreCoreBackup(mihomoPath, backupPath, hadExisting)
		return "", fmt.Errorf("replace binary failed: %w", err)
	}
	_ = os.Chmod(mihomoPath, 0755)
	m.invalidateLocalCoreVersionCache()

	if restartFn != nil {
		if err := restartFn(); err != nil {
			log.Printf("[ROS] Error: mihomo restart after upgrade to %s failed (%v); restoring backup %s", latestTag, err, backupPath)
			rbErr := restoreCoreBackup(mihomoPath, backupPath, hadExisting)
			m.invalidateLocalCoreVersionCache()
			if rbErr != nil {
				return "", fmt.Errorf("mihomo restart after upgrade failed (%w) and rollback restore failed: %v", err, rbErr)
			}
			if hadExisting {
				if recErr := restartFn(); recErr != nil {
					return "", fmt.Errorf("mihomo restart after upgrade failed (%w); rolled back binary to %s but recovery restart failed: %v", err, currentVer, recErr)
				}
			}
			return "", fmt.Errorf("mihomo restart after upgrade failed; rolled back binary to %s: %w", currentVer, err)
		}
	}

	_ = os.Remove(backupPath)
	log.Printf("[ROS] Mihomo upgraded to %s successfully", latestTag)
	return latestTag, nil
}

// UpgradeSingboxCore downloads the latest sing-box binary, prechecks existing config, and restarts the core with atomic rollback.

func (m *Manager) UpgradeSingboxCore(restartFn func() error) (string, error) {
	m.upgradeMu.Lock()
	defer m.upgradeMu.Unlock()

	latestTag, err := m.fetchLatestSingboxVersion()
	if err != nil {
		return "", fmt.Errorf("cannot fetch latest sing-box version: %w", err)
	}

	currentVer := m.getLocalSingboxVersion()
	if latestTag == currentVer {
		return currentVer, fmt.Errorf("already at latest version %s", currentVer)
	}

	log.Printf("[ROS] Upgrading sing-box from %s to %s", currentVer, latestTag)

	targetArch, err := singboxTargetArchForGOARCH(runtime.GOARCH)
	if err != nil {
		return "", err
	}

	verNum := strings.TrimPrefix(latestTag, "v")

	// Try musl first (mandatory for Alpine Linux in RouterOS container)
	assetMusl := fmt.Sprintf("sing-box-%s-linux-%s-musl.tar.gz", verNum, targetArch)
	downloadURL := m.optimizeURL(fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/%s/%s", latestTag, assetMusl))

	singboxPath, tmpPath, backupPath := m.coreUpgradePaths("sing-box")
	if err := m.downloadAndExtractTarGz(downloadURL, "sing-box", tmpPath); err != nil {
		// Fallback to standard build
		assetStd := fmt.Sprintf("sing-box-%s-linux-%s.tar.gz", verNum, targetArch)
		downloadURL2 := m.optimizeURL(fmt.Sprintf("https://github.com/SagerNet/sing-box/releases/download/%s/%s", latestTag, assetStd))
		if err2 := m.downloadAndExtractTarGz(downloadURL2, "sing-box", tmpPath); err2 != nil {
			return "", fmt.Errorf("download sing-box failed: %w (fallback: %v)", err, err2)
		}
	}
	_ = os.Chmod(tmpPath, 0755)

	verCtx, verCancel := context.WithTimeout(context.Background(), 10*time.Second)
	out, err := exec.CommandContext(verCtx, tmpPath, "version").CombinedOutput()
	verCancel()
	if err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("downloaded binary verification failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	if err := m.precheckCoreConfig("singbox", tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	hadExisting := false
	if st, statErr := os.Stat(singboxPath); statErr == nil && !st.IsDir() {
		hadExisting = true
	}
	_ = os.Remove(backupPath)
	if hadExisting {
		if err := os.Rename(singboxPath, backupPath); err != nil {
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("backup existing sing-box binary failed: %w", err)
		}
	}

	if err := os.Rename(tmpPath, singboxPath); err != nil {
		_ = os.Remove(tmpPath)
		_ = restoreCoreBackup(singboxPath, backupPath, hadExisting)
		return "", fmt.Errorf("replace binary failed: %w", err)
	}
	_ = os.Chmod(singboxPath, 0755)
	m.invalidateLocalCoreVersionCache()

	if restartFn != nil {
		if err := restartFn(); err != nil {
			log.Printf("[ROS] Error: sing-box restart after upgrade to %s failed (%v); restoring backup %s", latestTag, err, backupPath)
			rbErr := restoreCoreBackup(singboxPath, backupPath, hadExisting)
			m.invalidateLocalCoreVersionCache()
			if rbErr != nil {
				return "", fmt.Errorf("sing-box restart after upgrade failed (%w) and rollback restore failed: %v", err, rbErr)
			}
			if hadExisting {
				if recErr := restartFn(); recErr != nil {
					return "", fmt.Errorf("sing-box restart after upgrade failed (%w); rolled back binary to %s but recovery restart failed: %v", err, currentVer, recErr)
				}
			}
			return "", fmt.Errorf("sing-box restart after upgrade failed; rolled back binary to %s: %w", currentVer, err)
		}
	}

	_ = os.Remove(backupPath)
	log.Printf("[ROS] sing-box upgraded to %s successfully", latestTag)
	return latestTag, nil
}

// ──────────────────────────────────────────────

// RouterOS Firmware Upgrade

// ──────────────────────────────────────────────

// ROSFirmwareCheckResult holds parsed RouterOS package update status.

type ROSFirmwareCheckResult struct {
	InstalledVersion string `json:"installed_version"`

	LatestVersion string `json:"latest_version"`

	Channel string `json:"channel"`

	Status string `json:"status"`

	HasUpdate bool `json:"has_update"`

	UpToDate bool `json:"up_to_date"`

	CheckFailed bool `json:"check_failed"`

	ErrorMessage string `json:"error_message,omitempty"`

	Message string `json:"message"`
}

func isROSUpdateStatusError(status string) bool {
	lower := strings.ToLower(strings.TrimSpace(status))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"error",
		"timed out",
		"timeout",
		"could not resolve",
		"failed",
		"connection refused",
		"unreachable",
		"no internet",
		"disconnected",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func formatROSUpdateErrorMessage(status string) string {
	lower := strings.ToLower(strings.TrimSpace(status))
	if strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") {
		return "连接 MikroTik 官方更新服务器超时，暂时无法确认是否有新固件，请检查主路由外网连通性后重试"
	}
	if strings.Contains(lower, "could not resolve") || strings.Contains(lower, "dns") {
		return "主路由暂时无法解析 MikroTik 官方更新服务器地址，请检查主路由外网与 DNS 设置后重试"
	}
	return "连接 MikroTik 官方更新服务器失败，暂时无法确认是否有新固件，请检查主路由外网连通性后重试"
}

func buildROSFirmwareCheckResult(installed, latest, channel, status string) *ROSFirmwareCheckResult {
	if channel == "" {
		channel = "stable"
	}
	if isROSUpdateStatusError(status) {
		msg := formatROSUpdateErrorMessage(status)
		return &ROSFirmwareCheckResult{
			InstalledVersion: installed,
			LatestVersion:    "",
			Channel:          channel,
			Status:           status,
			HasUpdate:        false,
			UpToDate:         false,
			CheckFailed:      true,
			ErrorMessage:     status,
			Message:          msg,
		}
	}

	if status == "" {
		status = "System is already up to date"
	}
	lowerStatus := strings.ToLower(status)
	if latest == "" && installed != "" && (strings.Contains(lowerStatus, "up to date") || strings.Contains(lowerStatus, "already")) {
		latest = installed
	}

	hasUpdate := IsVersionNewer(latest, installed)
	if hasUpdate {
		return &ROSFirmwareCheckResult{
			InstalledVersion: installed,
			LatestVersion:    latest,
			Channel:          channel,
			Status:           status,
			HasUpdate:        true,
			UpToDate:         false,
			CheckFailed:      false,
			Message:          fmt.Sprintf("发现 RouterOS 官方新固件 %s（当前版本 %s，升级通道 %s）", latest, installed, channel),
		}
	}
	if installed != "" && (strings.Contains(lowerStatus, "up to date") || strings.Contains(lowerStatus, "already") || latest != "") {
		if latest == "" {
			latest = installed
		}
		return &ROSFirmwareCheckResult{
			InstalledVersion: installed,
			LatestVersion:    latest,
			Channel:          channel,
			Status:           status,
			HasUpdate:        false,
			UpToDate:         true,
			CheckFailed:      false,
			Message:          fmt.Sprintf("RouterOS 固件已是最新稳定版本（当前版本 %s，升级通道 %s）", installed, channel),
		}
	}
	return &ROSFirmwareCheckResult{
		InstalledVersion: installed,
		LatestVersion:    "",
		Channel:          channel,
		Status:           status,
		HasUpdate:        false,
		UpToDate:         false,
		CheckFailed:      true,
		ErrorMessage:     status,
		Message:          "暂时无法确认 RouterOS 官方最新固件版本，请检查主路由外网连通性后重试",
	}
}

func parseROSUpdateJSON(data []byte) (installed, latest, channel, status string) {

	var arr []map[string]any

	if err := json.Unmarshal(data, &arr); err == nil && len(arr) > 0 {

		last := arr[len(arr)-1]

		if v, ok := last["installed-version"].(string); ok {

			installed = v

		}

		if v, ok := last["latest-version"].(string); ok {

			latest = v

		}

		if v, ok := last["channel"].(string); ok {

			channel = v

		}

		if v, ok := last["status"].(string); ok {

			status = v

		}

		return

	}

	var single map[string]any

	if err := json.Unmarshal(data, &single); err == nil {

		if v, ok := single["installed-version"].(string); ok {

			installed = v

		}

		if v, ok := single["latest-version"].(string); ok {

			latest = v

		}

		if v, ok := single["channel"].(string); ok {

			channel = v

		}

		if v, ok := single["status"].(string); ok {

			status = v

		}

	}

	return

}

// CheckROSFirmwareUpgradeDetails queries RouterOS system package updates and returns structured details.

func (m *Manager) CheckROSFirmwareUpgradeDetails() (*ROSFirmwareCheckResult, error) {

	m.mu.Lock()

	cfg := m.config

	m.mu.Unlock()

	if cfg.Host == "" {

		return nil, fmt.Errorf("RouterOS host not configured")

	}

	checkURL, urlErr := buildROSURLFrom(cfg.Host, cfg.Port, "system/package/update/check-for-updates")
	if urlErr != nil {
		return nil, urlErr
	}
	getURL, _ := buildROSURLFrom(cfg.Host, cfg.Port, "system/package/update")

	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 15 * time.Second}

	checkReq, reqErr := http.NewRequest(http.MethodPost, checkURL, bytes.NewBuffer([]byte("{}")))
	if reqErr != nil {
		return nil, reqErr
	}

	checkReq.SetBasicAuth(cfg.User, cfg.Password)

	checkReq.Header.Set("Content-Type", "application/json")

	var installed, latest, channel, status string

	if resp, err := client.Do(checkReq); err == nil {

		postBody, _ := io.ReadAll(resp.Body)

		resp.Body.Close()

		installed, latest, channel, status = parseROSUpdateJSON(postBody)

	}

	// Poll GET if status is still searching

	for i := 0; i < 5; i++ {

		lowerStatus := strings.ToLower(status)

		if latest != "" && !strings.Contains(lowerStatus, "finding") && !strings.Contains(lowerStatus, "checking") {

			break

		}

		time.Sleep(800 * time.Millisecond)

		getReq, err := http.NewRequest(http.MethodGet, getURL, nil)

		if err != nil {

			break

		}

		getReq.SetBasicAuth(cfg.User, cfg.Password)

		if resp, err := client.Do(getReq); err == nil {

			getBody, _ := io.ReadAll(resp.Body)

			resp.Body.Close()

			inst, lat, ch, st := parseROSUpdateJSON(getBody)

			if inst != "" {

				installed = inst

			}

			if lat != "" {

				latest = lat

			}

			if ch != "" {

				channel = ch

			}

			if st != "" {

				status = st

			}

		}

	}

	return buildROSFirmwareCheckResult(installed, latest, channel, status), nil

}

// CheckROSFirmwareUpgrade queries RouterOS system package updates via REST API.

func (m *Manager) CheckROSFirmwareUpgrade() (string, error) {

	res, err := m.CheckROSFirmwareUpgradeDetails()

	if err != nil {

		return "", err

	}

	return res.Message, nil

}

// TriggerROSFirmwareUpgrade sends an upgrade command to RouterOS via its REST API.

func (m *Manager) TriggerROSFirmwareUpgrade() error {

	// First check whether an update actually exists

	checkRes, err := m.CheckROSFirmwareUpgradeDetails()

	if err == nil && checkRes != nil {

		if !checkRes.HasUpdate && checkRes.InstalledVersion != "" {

			return fmt.Errorf("RouterOS 当前固件已是最新稳定版本 (%s)，无需重复更新", checkRes.InstalledVersion)

		}

	}

	m.mu.Lock()

	cfg := m.config

	m.mu.Unlock()

	if cfg.Host == "" {

		return fmt.Errorf("RouterOS host not configured")

	}

	statusUrl, urlErr := buildROSURLFrom(cfg.Host, cfg.Port, "system/package/update")
	if urlErr != nil {
		return urlErr
	}

	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		Timeout:   120 * time.Second,
	}

	// 1. Check if firmware is already downloaded
	stReq, stReqErr := http.NewRequest(http.MethodGet, statusUrl, nil)
	alreadyDownloaded := false
	if stReqErr == nil {
		stReq.SetBasicAuth(cfg.User, cfg.Password)
		if stResp, stErr := client.Do(stReq); stErr == nil {
			var stObj struct {
				Status string `json:"status"`
			}
			if json.NewDecoder(stResp.Body).Decode(&stObj) == nil {
				if strings.Contains(strings.ToLower(stObj.Status), "downloaded") || strings.Contains(strings.ToLower(stObj.Status), "reboot") {
					alreadyDownloaded = true
				}
			}
			stResp.Body.Close()
		}
	}

	// 2. If not downloaded yet, trigger download first
	if !alreadyDownloaded {
		dlUrl, dlUrlErr := buildROSURLFrom(cfg.Host, cfg.Port, "system/package/update/download")
		if dlUrlErr == nil {
			if dlReq, dlReqErr := http.NewRequest(http.MethodPost, dlUrl, bytes.NewBuffer([]byte("{}"))); dlReqErr == nil {
				dlReq.SetBasicAuth(cfg.User, cfg.Password)
				dlReq.Header.Set("Content-Type", "application/json")
				if dlResp, dlErr := client.Do(dlReq); dlErr == nil {
					dlResp.Body.Close()
				}
			}
		}
	}

	// 3. Trigger install/reboot
	url, _ := buildROSURLFrom(cfg.Host, cfg.Port, "system/package/update/install")
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewBuffer([]byte("{}")))
	if err != nil {
		return err
	}
	req.SetBasicAuth(cfg.User, cfg.Password)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		errStr := strings.ToLower(err.Error())
		if strings.Contains(errStr, "reset") || strings.Contains(errStr, "eof") || strings.Contains(errStr, "broken pipe") {
			log.Printf("[ROS] Firmware installation triggered and RouterOS is rebooting: %v", err)
			return nil
		}
		return fmt.Errorf("RouterOS connection failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("RouterOS returned %d: %s", resp.StatusCode, string(body))
	}
	log.Printf("[ROS] Firmware upgrade triggered on %s", cfg.Host)
	return nil

}

// ──────────────────────────────────────────────

// Helpers & Version Queries

// ──────────────────────────────────────────────

func (m *Manager) getLocalPanelVersion() string {
	return "v10.1.7"

}

func (m *Manager) getEffectiveLocalPanelVersion() string {
	if data, err := os.ReadFile(m.metaFile); err == nil {
		var meta map[string]any
		if json.Unmarshal(data, &meta) == nil {
			if v, ok := meta["version"].(string); ok && strings.TrimSpace(v) != "" {
				v = strings.TrimSpace(v)
				if !strings.HasPrefix(strings.ToLower(v), "v") && !strings.HasPrefix(strings.ToLower(v), "test") {
					v = "v" + v
				}
				return v
			}
		}
	}
	if injectedPanelVersion != "" {
		return injectedPanelVersion
	}
	return m.getLocalPanelVersion()
}

// IsConfigured returns true if RouterOS host and user credentials are non-empty.
func (m *Manager) IsConfigured() bool {
	m.mu.RLock()
	configured := strings.TrimSpace(m.config.Host) != "" && strings.TrimSpace(m.config.User) != ""
	m.mu.RUnlock()
	return configured
}

// IsConnected returns whether the RouterOS host is currently reachable and authenticated.

func (m *Manager) IsConnected() bool {

	m.mu.RLock()
	cached := m.lastConnected && time.Since(m.lastConnectedAt) < 10*time.Second
	m.mu.RUnlock()

	if cached {

		return true

	}

	conn, _ := m.checkROSConnection()

	return conn

}

func (m *Manager) updateLocalMetaVersion(newVer string) {

	data, err := os.ReadFile(m.metaFile)

	if err != nil {

		return

	}

	var meta map[string]any

	if json.Unmarshal(data, &meta) != nil {

		return

	}

	meta["version"] = strings.TrimPrefix(newVer, "v")
	sbVer := strings.TrimSpace(m.GetLocalSingboxVersion())
	if sbVer == "" {
		sbVer = config.DefaultSingBoxVersion
	}
	mhVer := strings.TrimSpace(m.GetLocalMihomoVersion())
	if mhVer == "" {
		mhVer = config.DefaultMihomoVersion
	}
	meta["core_versions"] = map[string]string{
		"sing_box": sbVer,
		"mihomo":   mhVer,
	}
	meta["engines"] = []string{
		"sing-box " + sbVer,
		"mihomo " + mhVer,
	}

	out, _ := json.MarshalIndent(meta, "", "  ")

	_ = os.WriteFile(m.metaFile, out, 0644)

}

func normalizeVersion(v string) string {

	v = strings.ToLower(strings.TrimSpace(v))

	v = strings.TrimPrefix(v, "v")

	v = strings.ReplaceAll(v, " ", "")

	v = strings.ReplaceAll(v, "-", "")

	v = strings.ReplaceAll(v, "_", "")

	return v

}

// extractVersionNumbers parses major, minor, patch, prerelease from strings like "Test v3.9", "Test-v1.4", "v1.19.0".

func extractVersionNumbers(v string) []int {

	v = strings.ToLower(v)

	var b strings.Builder

	for _, r := range v {

		if (r >= '0' && r <= '9') || r == '.' {

			b.WriteRune(r)

		} else {

			b.WriteRune(' ')

		}

	}

	parts := strings.Fields(b.String())

	if len(parts) == 0 {

		return nil

	}

	// Prefer the first segment containing '.' so suffixes like "v9.91-rc1" or "v9.91-fix2" keep "9.91"
	verStr := parts[len(parts)-1]
	for _, p := range parts {
		if strings.Contains(p, ".") {
			verStr = strings.Trim(p, ".")
			break
		}
	}

	segStrs := strings.Split(verStr, ".")

	nums := make([]int, 0, len(segStrs))

	for _, s := range segStrs {

		n, err := strconv.Atoi(s)

		if err == nil {

			nums = append(nums, n)

		}

	}

	return nums

}

// isVersionNewer returns true only if candidate is strictly greater than current.

func IsVersionNewer(candidate, current string) bool {

	candidate = strings.TrimSpace(candidate)

	current = strings.TrimSpace(current)

	if candidate == "" || current == "" {

		return false

	}

	if strings.EqualFold(candidate, current) {

		return false

	}

	cNums := extractVersionNumbers(candidate)

	currNums := extractVersionNumbers(current)

	if len(cNums) == 0 || len(currNums) == 0 {

		return false

	}

	maxLen := len(cNums)

	if len(currNums) > maxLen {

		maxLen = len(currNums)

	}

	for i := 0; i < maxLen; i++ {

		cVal := 0

		if i < len(cNums) {

			cVal = cNums[i]

		}

		currVal := 0

		if i < len(currNums) {

			currVal = currNums[i]

		}

		if cVal > currVal {

			return true

		}

		if cVal < currVal {

			return false

		}

	}

	return false

}

// ShouldAllowPanelUpgrade evaluates whether upgrading from currTag to latestTag should proceed.
// It supports cross-segment releases (e.g., v9.9.9 -> v9.91) and non-semver custom tags,
// rejecting only when normalized tags are identical or currTag is strictly newer than latestTag.
func ShouldAllowPanelUpgrade(latestTag, currTag string, force bool) (bool, string) {
	if force {
		return true, "forced"
	}
	latestTrim := strings.TrimSpace(latestTag)
	currTrim := strings.TrimSpace(currTag)
	if latestTrim == "" {
		return false, "empty_latest"
	}
	if normalizeVersion(latestTrim) == normalizeVersion(currTrim) {
		return false, "already_latest"
	}
	if IsVersionNewer(latestTrim, currTrim) {
		return true, "newer_version"
	}
	if IsVersionNewer(currTrim, latestTrim) {
		return false, "local_is_newer"
	}
	// Cross-format / custom suffix tags where numeric prefix matches or is unparsed
	return true, "custom_or_cross_tag"
}

func fetchGitHubLatestTag(repo string) (string, error) {
	return fetchGitHubLatestTagWithProxy(repo, config.ResolveMixedProxyURL(0))
}

func fetchGitHubLatestTagWithProxy(repo, proxyURLStr string) (string, error) {

	// Tier 0: Direct query via local active proxy port if engine is running

	proxyURL, err := url.Parse(proxyURLStr)

	if err == nil {

		tr := &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()
		pClient := &http.Client{
			Transport: tr,
			Timeout:   4 * time.Second,
		}

		pReq, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)

		if err == nil {

			pReq.Header.Set("User-Agent", "CubeX-Daemon/1.0")

			pReq.Header.Set("Accept", "application/vnd.github.v3+json")

			pResp, err := pClient.Do(pReq)

			if err == nil {
				if pResp.StatusCode == http.StatusOK {
					var rel struct {
						TagName string `json:"tag_name"`
					}
					if json.NewDecoder(pResp.Body).Decode(&rel) == nil && rel.TagName != "" {
						_ = pResp.Body.Close()
						return rel.TagName, nil
					}
				}
				_ = pResp.Body.Close()
			}

		}

	}

	// Tier 1: Web 302 Redirect via verified fast GitHub mirrors

	redirectCandidates := []string{

		"https://ghproxy.net/https://github.com/" + repo + "/releases/latest",

		"https://gh-proxy.com/https://github.com/" + repo + "/releases/latest",

		"https://ghfast.top/https://github.com/" + repo + "/releases/latest",

		"https://github.com/" + repo + "/releases/latest",
	}

	client := &http.Client{

		Timeout: 5 * time.Second,

		CheckRedirect: func(req *http.Request, via []*http.Request) error {

			return http.ErrUseLastResponse

		},
	}

	for _, targetURL := range redirectCandidates {

		req, err := http.NewRequest(http.MethodHead, targetURL, nil)

		if err != nil {

			continue

		}

		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

		resp, err := client.Do(req)

		if err != nil {

			req.Method = http.MethodGet

			resp, err = client.Do(req)

			if err != nil {

				continue

			}

		}

		loc := resp.Header.Get("Location")

		resp.Body.Close()

		if loc != "" && strings.Contains(loc, "/releases/tag/") {

			u, err := url.Parse(loc)

			var targetPath string

			if err == nil {

				targetPath = u.Path

			} else {

				targetPath = loc

			}

			tag := path.Base(targetPath)

			if tag != "" && tag != "." && tag != "/" && tag != "tag" {

				return tag, nil

			}

		}

	}

	// Tier 2: GitHub API fallback (direct)

	apiCandidates := []string{

		"https://api.github.com/repos/" + repo + "/releases/latest",
	}

	apiClient := &http.Client{Timeout: 6 * time.Second}

	var lastErr error

	for _, targetURL := range apiCandidates {

		req, err := http.NewRequest(http.MethodGet, targetURL, nil)

		if err != nil {

			lastErr = err

			continue

		}

		req.Header.Set("User-Agent", "CubeX-Daemon/1.0")

		req.Header.Set("Accept", "application/vnd.github.v3+json")

		resp, err := apiClient.Do(req)

		if err != nil {

			lastErr = err

			continue

		}

		if resp.StatusCode != http.StatusOK {

			resp.Body.Close()

			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, targetURL)

			continue

		}

		var release struct {
			TagName string `json:"tag_name"`
		}

		err = json.NewDecoder(resp.Body).Decode(&release)

		resp.Body.Close()

		if err == nil && release.TagName != "" {

			return release.TagName, nil

		}

	}

	// Tier 3: If repo is CubeX itself, fallback to raw meta.json on main branch

	if strings.Contains(strings.ToLower(repo), "cubex") {

		metaURLs := []string{

			"https://ghfast.top/https://raw.githubusercontent.com/" + repo + "/main/meta.json",

			"https://raw.githubusercontent.com/" + repo + "/main/meta.json",
		}

		for _, mURL := range metaURLs {

			req, err := http.NewRequest(http.MethodGet, mURL, nil)

			if err != nil {

				continue

			}

			req.Header.Set("User-Agent", "CubeX-Daemon/1.0")

			resp, err := client.Do(req)

			if err == nil {
				if resp.StatusCode == http.StatusOK {
					var meta struct {
						Version string `json:"version"`
					}
					if json.NewDecoder(resp.Body).Decode(&meta) == nil && meta.Version != "" {
						_ = resp.Body.Close()
						return meta.Version, nil
					}
				}
				_ = resp.Body.Close()
			}

		}

	}

	return "", lastErr

}

func (m *Manager) fetchLatestPanelVersion() (string, error) {
	if customBase := strings.TrimRight(strings.TrimSpace(os.Getenv("CUBEX_PANEL_UPDATE_BASE_URL")), "/"); customBase != "" {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get(customBase + "/latest")
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					TagName string `json:"tag_name"`
				}
				if json.NewDecoder(resp.Body).Decode(&rel) == nil && rel.TagName != "" {
					return rel.TagName, nil
				}
			}
		}
	}

	tag, err := fetchGitHubLatestTagWithProxy("zyeyefyass/CubeX", m.resolveMixedProxyURL())

	if err != nil || tag == "" {

		return m.getLocalPanelVersion(), nil

	}

	return tag, nil

}

func (m *Manager) invalidateLocalCoreVersionCache() {
	m.verCacheMu.Lock()
	m.singboxVerCache = binaryVersionCacheEntry{}
	m.mihomoVerCache = binaryVersionCacheEntry{}
	m.verCacheMu.Unlock()
}

func (m *Manager) resolveLocalCoreBinary(baseName string) (string, os.FileInfo, error) {
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{
			filepath.Join(m.binDir, baseName+".exe"),
			filepath.Join(m.binDir, baseName),
			filepath.Join(m.binDir, "windows", baseName+".exe"),
		}
	} else {
		normArch := normalizeReleaseArch(runtime.GOARCH)
		candidates = []string{
			filepath.Join(m.binDir, baseName),
			filepath.Join(m.binDir, normArch, baseName),
			filepath.Join(m.binDir, runtime.GOARCH, baseName),
		}
	}
	var lastErr error = os.ErrNotExist
	for _, p := range candidates {
		fi, err := os.Stat(p)
		if err == nil && !fi.IsDir() {
			return p, fi, nil
		}
		if err != nil {
			lastErr = err
		}
	}
	return "", nil, lastErr
}

func (m *Manager) execLocalVersionCmd(binPath string, args ...string) ([]byte, error) {
	if m.localVerExecHook != nil {
		return m.localVerExecHook(binPath, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, binPath, args...).CombinedOutput()
}

// GetLocalMihomoVersion returns the local Mihomo version cached by binary (ModTime, Size).
func (m *Manager) GetLocalMihomoVersion() string {
	return m.getLocalMihomoVersion()
}

func (m *Manager) getLocalMihomoVersion() string {
	_, defMihomoVer := config.MetaCoreVersions(m.metaFile)

	mihomoPath, fi, err := m.resolveLocalCoreBinary("mihomo")
	if err != nil {
		return defMihomoVer
	}

	modNano := fi.ModTime().UnixNano()
	fSize := fi.Size()

	m.verCacheMu.RLock()
	cached := m.mihomoVerCache
	m.verCacheMu.RUnlock()
	if cached.valid && cached.path == mihomoPath && cached.modTimeNano == modNano && cached.size == fSize && cached.version != "" {
		return cached.version
	}

	out, err := m.execLocalVersionCmd(mihomoPath, "-v")
	if err != nil {
		return defMihomoVer
	}

	parsed := ""
	for _, field := range strings.Fields(string(out)) {
		if strings.HasPrefix(field, "v") && strings.Contains(field, ".") {
			parsed = field
			break
		}
	}
	if parsed == "" {
		return defMihomoVer
	}

	m.verCacheMu.Lock()
	m.mihomoVerCache = binaryVersionCacheEntry{
		path:        mihomoPath,
		modTimeNano: modNano,
		size:        fSize,
		version:     parsed,
		valid:       true,
	}
	m.verCacheMu.Unlock()
	return parsed
}

func (m *Manager) fetchLatestMihomoVersion() (string, error) {
	if m.latestMihomoVerFn != nil {
		return m.latestMihomoVerFn()
	}

	tag, _ := fetchGitHubLatestTagWithProxy("MetaCubeX/mihomo", m.resolveMixedProxyURL())
	if tag != "" {
		return tag, nil
	}

	_, defMihomoVer := config.MetaCoreVersions(m.metaFile)
	return defMihomoVer, nil
}

// GetLocalSingboxVersion returns the local sing-box version cached by binary (ModTime, Size).
func (m *Manager) GetLocalSingboxVersion() string {
	return m.getLocalSingboxVersion()
}

func (m *Manager) getLocalSingboxVersion() string {
	defSingboxVer, _ := config.MetaCoreVersions(m.metaFile)

	singboxPath, fi, err := m.resolveLocalCoreBinary("sing-box")
	if err != nil {
		return defSingboxVer
	}

	modNano := fi.ModTime().UnixNano()
	fSize := fi.Size()

	m.verCacheMu.RLock()
	cached := m.singboxVerCache
	m.verCacheMu.RUnlock()
	if cached.valid && cached.path == singboxPath && cached.modTimeNano == modNano && cached.size == fSize && cached.version != "" {
		return cached.version
	}

	out, err := m.execLocalVersionCmd(singboxPath, "version")
	if err != nil {
		return defSingboxVer
	}

	parsed := ""
	fields := strings.Fields(string(out))
	for i, field := range fields {
		if (field == "version" || field == "v") && i+1 < len(fields) {
			ver := fields[i+1]
			if !strings.HasPrefix(ver, "v") {
				ver = "v" + ver
			}
			parsed = ver
			break
		}
		if (strings.HasPrefix(field, "v") || strings.HasPrefix(field, "1.")) && strings.Contains(field, ".") {
			if !strings.HasPrefix(field, "v") {
				parsed = "v" + field
			} else {
				parsed = field
			}
			break
		}
	}
	if parsed == "" {
		return defSingboxVer
	}

	m.verCacheMu.Lock()
	m.singboxVerCache = binaryVersionCacheEntry{
		path:        singboxPath,
		modTimeNano: modNano,
		size:        fSize,
		version:     parsed,
		valid:       true,
	}
	m.verCacheMu.Unlock()
	return parsed
}

func (m *Manager) fetchLatestSingboxVersion() (string, error) {
	if m.latestSingboxVerFn != nil {
		return m.latestSingboxVerFn()
	}

	tag, _ := fetchGitHubLatestTagWithProxy("SagerNet/sing-box", m.resolveMixedProxyURL())
	if tag != "" {
		return tag, nil
	}

	defSingboxVer, _ := config.MetaCoreVersions(m.metaFile)
	return defSingboxVer, nil
}

func (m *Manager) checkROSConnection() (connected bool, version string) {

	m.mu.RLock()
	host := m.config.Host
	port := m.config.Port
	user := m.config.User
	pass := m.config.Password
	m.mu.RUnlock()

	if host == "" || user == "" {

		return false, ""

	}

	ports := []string{port}

	if port == "443" || port == "80" || port == "" || port == "22" || port == "0" {

		ports = []string{"80", "443"}

	}

	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: tr,
	}

	for _, p := range ports {

		url, urlErr := buildROSURLFrom(host, p, "system/resource")
		if urlErr != nil {
			continue
		}

		req, err := http.NewRequest(http.MethodGet, url, nil)

		if err != nil {

			continue

		}

		req.SetBasicAuth(user, pass)

		resp, err := client.Do(req)

		if err != nil || resp.StatusCode != http.StatusOK {

			if resp != nil {

				_ = resp.Body.Close()

			}

			time.Sleep(200 * time.Millisecond)

			resp, err = client.Do(req)

			if err != nil || resp.StatusCode != http.StatusOK {

				if resp != nil {

					_ = resp.Body.Close()

				}

				continue

			}

		}

		var resource struct {
			Version string `json:"version"`

			BoardName string `json:"board-name"`

			FreeHddSpace any `json:"free-hdd-space"`

			TotalHddSpace any `json:"total-hdd-space"`
		}

		decErr := json.NewDecoder(resp.Body).Decode(&resource)
		_ = resp.Body.Close()
		if decErr == nil && resource.Version != "" {

			ver := strings.TrimSpace(resource.Version)

			if !strings.HasPrefix(strings.ToLower(ver), "v") {

				ver = "v" + ver

			}

			if resource.BoardName != "" && !strings.EqualFold(resource.BoardName, "x86") {

				ver = fmt.Sprintf("%s · %s", ver, resource.BoardName)

			}

			parseSpace := func(val any) int64 {

				if val == nil {

					return 0

				}

				switch v := val.(type) {

				case float64:

					return int64(v)

				case string:

					n, _ := strconv.ParseInt(v, 10, 64)

					return n

				}

				return 0

			}

			free := parseSpace(resource.FreeHddSpace)
			total := parseSpace(resource.TotalHddSpace)

			m.mu.Lock()
			m.lastConnected = true
			m.lastConnectedAt = time.Now()
			m.lastVersion = ver
			if free > 0 {
				m.lastFreeHddSpace = free
			}
			if total > 0 {
				m.lastTotalHddSpace = total
			}
			if m.config.Host == host && m.config.User == user && m.config.Port != p {
				m.config.Port = p
				_ = m.saveConfigLocked()
			}
			m.mu.Unlock()

			return true, ver

		}

	}

	m.mu.Lock()
	m.lastConnected = false
	m.lastVersion = ""
	m.mu.Unlock()

	return false, ""

}

// GetFullPlatformInfo returns whether ROS is connected and its formatted platform string.

func (m *Manager) GetFullPlatformInfo() (connected bool, platformName string) {

	conn, ver := m.checkROSConnection()

	if conn && ver != "" {

		return true, "RouterOS " + ver

	}

	m.mu.RLock()
	lastConn := m.lastConnected
	lastVer := m.lastVersion
	m.mu.RUnlock()

	if lastVer != "" {

		return lastConn, "RouterOS " + lastVer

	}

	return false, "RouterOS v7.x"

}

func (m *Manager) downloadFile(rawURL, destPath string) error {
	return m.downloadFileContext(context.Background(), rawURL, destPath)
}

func (m *Manager) downloadFileContext(ctx context.Context, rawURL, destPath string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	cleanGitHubURL := rawURL

	if idx := strings.Index(rawURL, "https://github.com/"); idx >= 0 {

		cleanGitHubURL = rawURL[idx:]

	} else if idx := strings.Index(rawURL, "http://github.com/"); idx >= 0 {

		cleanGitHubURL = "https://" + rawURL[idx+7:]

	}

	isBinaryPackage := strings.Contains(destPath, "cubexd") || strings.Contains(destPath, "cubex") ||

		strings.Contains(destPath, "mihomo") || strings.Contains(destPath, "sing-box") ||

		strings.HasSuffix(destPath, ".zip") || strings.HasSuffix(destPath, ".tar") || strings.HasSuffix(destPath, ".gz")

	isLargeDatabase := strings.Contains(destPath, "geoip.metadb") || strings.Contains(destPath, "geosite.dat") ||

		strings.Contains(destPath, "GeoIP.dat") || strings.Contains(destPath, "GeoSite.dat")

	// Determine dynamic timeout & min file size based on payload type

	timeout := 35 * time.Second

	minSize := int64(100)

	if isBinaryPackage {

		timeout = 300 * time.Second // 5 minutes for large binaries (45MB - 120MB)

		minSize = 5 * 1024 * 1024 // at least 5 MB

	} else if isLargeDatabase {

		timeout = 180 * time.Second // 3 minutes for databases

		minSize = 1000000 // at least 1 MB

	}

	// Helper to stream write and validate without buffering entire file in memory

	streamDownload := func(client *http.Client, reqURL string) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)

		if err != nil {

			return err

		}

		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

		resp, err := client.Do(req)

		if err != nil {

			return err

		}

		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {

			return fmt.Errorf("server returned HTTP %d", resp.StatusCode)

		}

		tmpFile := destPath + ".dl_tmp"

		out, err := os.OpenFile(tmpFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

		if err != nil {

			return fmt.Errorf("create tmp file failed: %w", err)

		}

		written, copyErr := io.Copy(out, resp.Body)

		out.Close()

		if copyErr != nil {

			_ = os.Remove(tmpFile)

			return copyErr

		}

		if written < minSize {

			_ = os.Remove(tmpFile)

			return fmt.Errorf("payload too small (%d bytes, min required: %d)", written, minSize)

		}

		// Inspect the first 512 bytes for HTML / error JSON

		f, err := os.Open(tmpFile)

		if err == nil {

			headBuf := make([]byte, 512)

			n, _ := f.Read(headBuf)

			f.Close()

			headSample := strings.ToLower(string(headBuf[:n]))

			if strings.Contains(headSample, "<!doctype") || strings.Contains(headSample, "<html") ||

				strings.Contains(headSample, "<!--") || strings.Contains(headSample, "{\"message\":\"not found\"") {

				_ = os.Remove(tmpFile)

				return fmt.Errorf("received HTML/error page instead of valid payload")

			}

		}

		// Success: atomically rename to destination

		_ = os.Remove(destPath)

		if err := os.Rename(tmpFile, destPath); err != nil {

			_ = os.Remove(tmpFile)

			return fmt.Errorf("atomic rename failed: %w", err)

		}

		_ = os.Chmod(destPath, 0755)

		return nil

	}

	isJsDelivrURL := strings.Contains(rawURL, "jsdelivr.net")
	isGitHubHost := false
	isLoopbackOrPrivateHost := false
	if parsedRaw, parseErr := url.Parse(cleanGitHubURL); parseErr == nil {
		host := strings.ToLower(parsedRaw.Hostname())
		isGitHubHost = host == "github.com" || strings.HasSuffix(host, ".github.com") || strings.HasSuffix(host, ".githubusercontent.com")
		if host == "localhost" || host == "::1" {
			isLoopbackOrPrivateHost = true
		} else if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			isLoopbackOrPrivateHost = true
		}
	}

	// 1. If local mixed proxy is active and target is public, try download via local proxy first.

	if !isLoopbackOrPrivateHost {
		proxyURL, pErr := url.Parse(m.resolveMixedProxyURL())

		if pErr == nil {

			tr := &http.Transport{
				Proxy:             http.ProxyURL(proxyURL),
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
				DisableKeepAlives: true,
			}
			defer tr.CloseIdleConnections()
			pClient := &http.Client{
				Transport: tr,
				Timeout:   timeout,
			}

			if err := streamDownload(pClient, cleanGitHubURL); err == nil {

				return nil

			}

		}
	}

	// 2. Candidates with fast CDN mirrors (ghproxy.cn excluded due to captive HTML challenge pages)

	var candidates []string

	if isJsDelivrURL {

		candidates = []string{

			rawURL,

			strings.ReplaceAll(rawURL, "gcore.jsdelivr.net", "fastly.jsdelivr.net"),

			strings.ReplaceAll(rawURL, "gcore.jsdelivr.net", "cdn.jsdelivr.net"),
		}

	} else if isGitHubHost {

		candidates = []string{

			"https://ghfast.top/" + cleanGitHubURL,

			"https://ghproxy.net/" + cleanGitHubURL,

			"https://mirror.ghproxy.com/" + cleanGitHubURL,

			cleanGitHubURL,
		}

	} else {

		candidates = []string{rawURL}

	}

	client := &http.Client{Timeout: timeout}

	var lastErr error

	for _, targetURL := range candidates {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}

		if err := streamDownload(client, targetURL); err == nil {

			return nil

		} else {

			lastErr = err

		}

	}

	return fmt.Errorf("download failed: %w", lastErr)

}

func classifyArchiveDownloadTarget(rawURL string) (cleanGitHubURL string, isGitHubHost, isLoopbackOrPrivate bool) {
	cleanGitHubURL = rawURL
	if idx := strings.Index(rawURL, "https://github.com/"); idx >= 0 {
		cleanGitHubURL = rawURL[idx:]
	} else if idx := strings.Index(rawURL, "http://github.com/"); idx >= 0 {
		cleanGitHubURL = "https://" + rawURL[idx+7:]
	}
	if parsed, err := url.Parse(cleanGitHubURL); err == nil {
		host := strings.ToLower(parsed.Hostname())
		isGitHubHost = host == "github.com" || strings.HasSuffix(host, ".github.com") || strings.HasSuffix(host, ".githubusercontent.com")
		if host == "localhost" || host == "::1" {
			isLoopbackOrPrivate = true
		} else if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
			isLoopbackOrPrivate = true
		}
	}
	return cleanGitHubURL, isGitHubHost, isLoopbackOrPrivate
}

// resolveActiveCubexTunIface 动态识别当前 UP 状态的 CubeX TUN 网卡（兼容 cubex-tun / cubex-tun-a / cubex-tun-b）
func resolveActiveCubexTunIface() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "cubex-tun"
	}
	fallback := ""
	for _, iface := range ifaces {
		if strings.HasPrefix(iface.Name, "cubex-tun") {
			if iface.Flags&net.FlagUp != 0 {
				return iface.Name
			}
			if fallback == "" {
				fallback = iface.Name
			}
		}
	}
	return fallback
}

func (m *Manager) downloadAndDecompress(rawURL, destPath string) error {

	if runtime.GOOS == "linux" {
		// 兼容 Make-Before-Break 双槽 TUN 命名 (cubex-tun / cubex-tun-a / cubex-tun-b)，不盲目写死 cubex-tun
		tunDev := resolveActiveCubexTunIface()
		if tunDev != "" {
			_ = exec.Command("ip", "route", "replace", "198.18.0.0/15", "dev", tunDev).Run()
		}
	}

	cleanGitHubURL, isGitHubHost, isLoopbackOrPrivate := classifyArchiveDownloadTarget(rawURL)
	minBytes := int64(5000000)
	if isLoopbackOrPrivate {
		minBytes = 256
	}

	// 1. Try high-speed download through local mixed proxy if active (0-downtime hot download)

	if !isLoopbackOrPrivate {
		if proxyURL, pErr := url.Parse(m.resolveMixedProxyURL()); pErr == nil {

			tr := &http.Transport{
				Proxy:             http.ProxyURL(proxyURL),
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
				DisableKeepAlives: true,
			}
			defer tr.CloseIdleConnections()
			pClient := &http.Client{
				Transport: tr,
				Timeout:   300 * time.Second,
			}

			pReq, err := http.NewRequest(http.MethodGet, cleanGitHubURL, nil)

			if err == nil {

				pReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

				if pResp, err := pClient.Do(pReq); err == nil {
					if pResp.StatusCode != http.StatusOK {
						_ = pResp.Body.Close()
					} else if gzReader, err := gzip.NewReader(pResp.Body); err == nil {

						outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

						if err == nil {

							written, copyErr := io.Copy(outFile, gzReader)

							outFile.Close()

							gzReader.Close()

							pResp.Body.Close()

							if copyErr == nil && written >= minBytes {

								log.Printf("[ROS] Successfully downloaded Mihomo core via local proxy (%d bytes)", written)

								return nil

							}

						} else {

							gzReader.Close()

							pResp.Body.Close()

						}

					} else {

						pResp.Body.Close()

					}

				} else if pResp != nil {

					pResp.Body.Close()

				}

			}

		}
	}

	var candidates []string
	if isGitHubHost {
		candidates = []string{
			"https://ghproxy.net/" + cleanGitHubURL,
			"https://gh-proxy.com/" + cleanGitHubURL,
			"https://gh.ddlc.top/" + cleanGitHubURL,
			"https://ghfast.top/" + cleanGitHubURL,
			"https://mirror.ghproxy.com/" + cleanGitHubURL,
			cleanGitHubURL,
		}
	} else {
		candidates = []string{rawURL}
	}

	client := &http.Client{Timeout: 300 * time.Second}

	var lastErr error

	for _, targetURL := range candidates {

		log.Printf("[ROS] Downloading Mihomo core from: %s", targetURL)

		req, err := http.NewRequest(http.MethodGet, targetURL, nil)

		if err != nil {

			lastErr = err

			continue

		}

		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

		resp, err := client.Do(req)

		if err != nil {

			lastErr = err

			log.Printf("[ROS] Download request failed for %s: %v", targetURL, err)

			continue

		}

		if resp.StatusCode != http.StatusOK {

			resp.Body.Close()

			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, targetURL)

			log.Printf("[ROS] %v", lastErr)

			continue

		}

		gzReader, err := gzip.NewReader(resp.Body)

		if err != nil {

			resp.Body.Close()

			lastErr = fmt.Errorf("gzip header error: %w", err)

			log.Printf("[ROS] %v", lastErr)

			continue

		}

		outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

		if err != nil {

			gzReader.Close()

			resp.Body.Close()

			return fmt.Errorf("create dest file %s failed: %w", destPath, err)

		}

		written, copyErr := io.Copy(outFile, gzReader)

		outFile.Close()

		gzReader.Close()

		resp.Body.Close()

		if copyErr != nil {

			lastErr = copyErr

			_ = os.Remove(destPath)

			log.Printf("[ROS] Decompress write failed: %v", copyErr)

			continue

		}

		if written < minBytes { // Mihomo core is >10MB in production

			_ = os.Remove(destPath)

			lastErr = fmt.Errorf("decompressed size too small (%d bytes)", written)

			log.Printf("[ROS] %v", lastErr)

			continue

		}

		log.Printf("[ROS] Successfully downloaded and decompressed %d bytes to %s", written, destPath)

		return nil

	}

	return fmt.Errorf("all download mirrors failed: %w", lastErr)

}

func (m *Manager) downloadAndExtractTarGz(rawURL, targetBinaryName, destPath string) error {

	cleanGitHubURL, isGitHubHost, isLoopbackOrPrivate := classifyArchiveDownloadTarget(rawURL)

	// 1. Try high-speed download through local mixed proxy if active (0-downtime hot download)

	if !isLoopbackOrPrivate {
		if proxyURL, pErr := url.Parse(m.resolveMixedProxyURL()); pErr == nil {

			tr := &http.Transport{
				Proxy:             http.ProxyURL(proxyURL),
				TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
				DisableKeepAlives: true,
			}
			defer tr.CloseIdleConnections()
			pClient := &http.Client{
				Transport: tr,
				Timeout:   300 * time.Second,
			}

			pReq, err := http.NewRequest(http.MethodGet, cleanGitHubURL, nil)

			if err == nil {

				pReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

				if pResp, err := pClient.Do(pReq); err == nil {
					if pResp.StatusCode != http.StatusOK {
						_ = pResp.Body.Close()
					} else if gzReader, err := gzip.NewReader(pResp.Body); err == nil {

						tarReader := tar.NewReader(gzReader)

						found := false

						for {

							header, err := tarReader.Next()

							if err == io.EOF {

								break

							}

							if err != nil {

								break

							}

							cleanName := path.Base(strings.ReplaceAll(header.Name, "\\", "/"))

							if (cleanName == targetBinaryName || cleanName == targetBinaryName+".exe") && (header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA) {

								out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

								if err == nil {

									_, err = io.Copy(out, tarReader)

									out.Close()

									if err == nil {

										found = true

									}

								}

								break

							}

						}

						gzReader.Close()

						pResp.Body.Close()

						if found {

							log.Printf("[ROS] Core %s successfully downloaded via active proxy!", targetBinaryName)

							return nil

						}

					} else {

						pResp.Body.Close()

					}

				}

			}

		}
	}

	var candidates []string
	if isGitHubHost {
		candidates = []string{
			"https://ghproxy.net/" + cleanGitHubURL,
			"https://gh-proxy.com/" + cleanGitHubURL,
			"https://gh.ddlc.top/" + cleanGitHubURL,
			"https://ghfast.top/" + cleanGitHubURL,
			"https://mirror.ghproxy.com/" + cleanGitHubURL,
			cleanGitHubURL,
		}
	} else {
		candidates = []string{rawURL}
	}

	client := &http.Client{Timeout: 300 * time.Second}

	var lastErr error

	for _, targetURL := range candidates {

		log.Printf("[ROS] Downloading core from: %s", targetURL)

		req, err := http.NewRequest(http.MethodGet, targetURL, nil)

		if err != nil {

			lastErr = err

			continue

		}

		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")

		resp, err := client.Do(req)

		if err != nil {

			lastErr = err

			continue

		}

		if resp.StatusCode != http.StatusOK {

			resp.Body.Close()

			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, targetURL)

			continue

		}

		gzReader, err := gzip.NewReader(resp.Body)

		if err != nil {

			resp.Body.Close()

			lastErr = fmt.Errorf("gzip reader error: %w", err)

			continue

		}

		tarReader := tar.NewReader(gzReader)

		found := false

		for {

			header, err := tarReader.Next()

			if err == io.EOF {

				break

			}

			if err != nil {

				lastErr = fmt.Errorf("tar read error: %w", err)

				break

			}

			base := path.Base(strings.ReplaceAll(header.Name, "\\", "/"))

			if (base == targetBinaryName || base == targetBinaryName+".exe") && (header.Typeflag == tar.TypeReg || header.Typeflag == tar.TypeRegA) {

				outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

				if err != nil {

					lastErr = fmt.Errorf("cannot create destination: %w", err)

					break

				}

				_, copyErr := io.Copy(outFile, tarReader)

				outFile.Close()

				if copyErr != nil {

					lastErr = fmt.Errorf("copy failed: %w", copyErr)

					_ = os.Remove(destPath)

					break

				}

				found = true

				break

			}

		}

		gzReader.Close()

		resp.Body.Close()

		if found {

			log.Printf("[ROS] Successfully extracted %s to %s", targetBinaryName, destPath)

			return nil

		}

	}

	return fmt.Errorf("all download mirrors failed: %w", lastErr)

}

func (m *Manager) downloadAndExtractZip(rawURL, targetBinaryName, destPath string) error {

	tmpZip := destPath + ".dl.zip"

	defer os.Remove(tmpZip)

	if err := m.downloadFile(rawURL, tmpZip); err != nil {

		return err

	}

	zr, err := zip.OpenReader(tmpZip)

	if err != nil {

		return fmt.Errorf("open zip failed: %w", err)

	}

	defer zr.Close()

	for _, f := range zr.File {

		cleanName := strings.ReplaceAll(f.Name, "\\", "/")

		base := path.Base(cleanName)

		if base == targetBinaryName || base == targetBinaryName+".exe" {

			rc, err := f.Open()

			if err != nil {

				return err

			}

			outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)

			if err != nil {

				rc.Close()

				return err

			}

			_, copyErr := io.Copy(outFile, rc)

			outFile.Close()

			rc.Close()

			if copyErr != nil {

				_ = os.Remove(destPath)

				return copyErr

			}

			log.Printf("[Upgrade] Successfully extracted %s from zip to %s", base, destPath)

			return nil

		}

	}

	return fmt.Errorf("target binary %s not found in zip archive", targetBinaryName)

}

func (m *Manager) GetConfig() map[string]string {

	m.mu.Lock()

	defer m.mu.Unlock()

	return map[string]string{

		"host": m.config.Host,

		"port": m.config.Port,

		"user": m.config.User,

		"password": m.config.Password,
	}

}

func (m *Manager) SaveConfig(v any) error {

	m.mu.Lock()

	defer m.mu.Unlock()

	data, err := json.Marshal(v)

	if err != nil {

		return err

	}

	var rawMap map[string]any
	_ = json.Unmarshal(data, &rawMap)

	var cfg ROSConfig

	if err := json.Unmarshal(data, &cfg); err != nil {

		return err

	}

	if p := strings.TrimSpace(cfg.Port); p != "" {
		pNum, pErr := strconv.Atoi(p)
		if pErr != nil || pNum < 0 || pNum > 65535 {
			return fmt.Errorf("无效 RouterOS 端口号: %s", p)
		}
		if p == "22" || pNum == 0 {
			m.config.Port = "80"
		} else {
			m.config.Port = p
		}
	} else if m.config.Port == "" || m.config.Port == "22" || m.config.Port == "0" {
		m.config.Port = "80"
	}

	if _, hasHost := rawMap["host"]; hasHost {
		m.config.Host = strings.TrimSpace(cfg.Host)
	} else if cfg.Host != "" {
		m.config.Host = strings.TrimSpace(cfg.Host)
	}

	if cfg.User != "" {

		m.config.User = cfg.User

	}

	if cfg.Password != "" && cfg.Password != "******" {

		m.config.Password = cfg.Password

	}

	return m.saveConfigLocked()

}

func (m *Manager) loadConfig() {

	data, err := os.ReadFile(m.configFile)

	if err != nil {

		return

	}

	_ = json.Unmarshal(data, &m.config)
	m.config = NormalizeROSConfigDefaults(m.config)

}

// NormalizeROSConfigDefaults ensures persisted ros-config.json fields stay normalized and rejects invalid/SSH ports.
func NormalizeROSConfigDefaults(cfg ROSConfig) ROSConfig {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.User = strings.TrimSpace(cfg.User)
	cfg.Port = sanitizeROSPort(cfg.Port)
	return cfg
}

// ClearConfig clears active RouterOS credentials when the user explicitly switches to a non-RouterOS host platform.
func (m *Manager) ClearConfig() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config = ROSConfig{Port: "80"}
	m.lastConnected = false
	return m.saveConfigLocked()
}

func (m *Manager) saveConfigLocked() error {

	dir := filepath.Dir(m.configFile)

	_ = os.MkdirAll(dir, 0700)

	data, err := json.MarshalIndent(m.config, "", "  ")
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".ros-config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, m.configFile); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil

}

func sanitizeROSPort(port string) string {
	p := strings.TrimSpace(port)
	if p == "" || p == "0" || p == "22" {
		return "80"
	}
	pNum, err := strconv.Atoi(p)
	if err != nil || pNum <= 0 || pNum > 65535 {
		return "80"
	}
	return strconv.Itoa(pNum)
}

func buildROSURLFrom(host, port, apiPath string) (string, error) {
	h := strings.TrimSpace(host)
	if h == "" {
		return "", fmt.Errorf("RouterOS not configured")
	}
	p := strings.TrimSpace(port)
	if p == "22" {
		return "", fmt.Errorf("RouterOS REST API 不能使用 SSH 端口 22，请填写 80 (www) 或 443 (www-ssl)")
	}
	if p == "" || p == "0" {
		p = "80"
	}
	if pNum, err := strconv.Atoi(p); err != nil || pNum < 1 || pNum > 65535 {
		return "", fmt.Errorf("无效 RouterOS 端口: %s", p)
	}
	scheme := "https"
	if p == "80" {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s/rest/%s", scheme, net.JoinHostPort(h, p), strings.TrimPrefix(apiPath, "/")), nil
}

func (m *Manager) buildROSURL(apiPath string) (user, pass, reqURL string, err error) {
	m.mu.RLock()
	host := m.config.Host
	port := m.config.Port
	user = m.config.User
	pass = m.config.Password
	m.mu.RUnlock()

	reqURL, err = buildROSURLFrom(host, port, apiPath)
	return user, pass, reqURL, err
}

func formatROSHTTPError(status int, detail string) error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("RouterOS REST 鉴权失败 (HTTP %d): 请核对主路由管理员账号/密码及 REST/www(ssl) 服务权限", status)
	}
	trimmed := strings.TrimSpace(detail)
	if trimmed != "" {
		return fmt.Errorf("ROS status %d: %s", status, trimmed)
	}
	return fmt.Errorf("ROS returned status %d", status)
}

// QueryROS executes an authenticated GET request against RouterOS REST API.

func (m *Manager) QueryROS(path string) ([]byte, error) {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)

	if err != nil {

		return nil, err

	}

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return nil, err

	}

	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, formatROSHTTPError(resp.StatusCode, string(b))
	}

	return io.ReadAll(resp.Body)

}

// PatchROS executes an authenticated PATCH request against RouterOS REST API.

func (m *Manager) PatchROS(path string, body any) error {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return err
	}

	data, err := json.Marshal(body)

	if err != nil {

		return err

	}

	req, err := http.NewRequest(http.MethodPatch, url, bytes.NewReader(data))

	if err != nil {

		return err

	}

	req.Header.Set("Content-Type", "application/json")

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return err

	}

	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return formatROSHTTPError(resp.StatusCode, string(b))
	}

	return nil

}

// PutROS executes an authenticated PUT request against RouterOS REST API.

// In RouterOS REST API, PUT maps directly to the CLI "add" command to create a new item.

func (m *Manager) PutROS(path string, body any) ([]byte, error) {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return nil, err
	}

	var reader io.Reader

	if body != nil {

		data, err := json.Marshal(body)

		if err != nil {

			return nil, err

		}

		reader = bytes.NewReader(data)

	}

	req, err := http.NewRequest(http.MethodPut, url, reader)

	if err != nil {

		return nil, err

	}

	req.Header.Set("Content-Type", "application/json")

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return nil, err

	}

	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 400 {

		return nil, formatROSHTTPError(resp.StatusCode, string(bodyBytes))

	}

	return bodyBytes, nil

}

// DeleteROS executes an authenticated DELETE request against RouterOS REST API.

func (m *Manager) DeleteROS(path string) error {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodDelete, url, nil)

	if err != nil {

		return err

	}

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return err

	}

	defer resp.Body.Close()

	if resp.StatusCode >= 400 {

		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))

		return formatROSHTTPError(resp.StatusCode, string(b))

	}

	return nil

}

// PostROS executes an authenticated POST command request against RouterOS REST API.

func (m *Manager) PostROS(path string, body any) ([]byte, error) {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return nil, err
	}

	var reader io.Reader

	if body != nil {

		data, err := json.Marshal(body)

		if err != nil {

			return nil, err

		}

		reader = bytes.NewReader(data)

	}

	req, err := http.NewRequest(http.MethodPost, url, reader)

	if err != nil {

		return nil, err

	}

	req.Header.Set("Content-Type", "application/json")

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return nil, err

	}

	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 400 {

		return nil, formatROSHTTPError(resp.StatusCode, string(bodyBytes))

	}

	return bodyBytes, nil

}

// GetROS executes an authenticated GET request against RouterOS REST API.

// GetContainerMemoryCurrent returns the live memory-current (in MB) of the CubeX container as reported by RouterOS.

func (m *Manager) GetContainerMemoryCurrent() (float64, error) {

	m.mu.RLock()

	if time.Since(m.lastContainerMemAt) < 5*time.Second && m.lastContainerMem > 0 {

		cached := m.lastContainerMem

		m.mu.RUnlock()

		return cached, nil

	}

	cached := m.lastContainerMem

	m.mu.RUnlock()

	data, err := m.GetROS("/container")

	if err != nil {

		if cached > 0 {

			return cached, nil

		}

		return 0, err

	}

	var containers []map[string]any

	if err := json.Unmarshal(data, &containers); err != nil {

		if cached > 0 {

			return cached, nil

		}

		return 0, err

	}

	for _, c := range containers {

		name, _ := c["name"].(string)

		comment, _ := c["comment"].(string)

		running, _ := c["running"].(string)

		// Match CubeX container or if only 1 running container

		if strings.Contains(strings.ToLower(name), "cubex") || strings.Contains(strings.ToLower(comment), "cubex") || running == "true" || len(containers) == 1 {

			if memVal, ok := c["memory-current"]; ok {

				var bytesVal float64

				switch v := memVal.(type) {

				case string:

					bytesVal, _ = strconv.ParseFloat(v, 64)

				case float64:

					bytesVal = v

				}

				if bytesVal > 0 {

					memMB := bytesVal / (1024 * 1024)

					m.mu.Lock()

					m.lastContainerMem = memMB

					m.lastContainerMemAt = time.Now()

					m.mu.Unlock()

					return memMB, nil

				}

			}

		}

	}

	if cached > 0 {

		return cached, nil

	}

	return 0, fmt.Errorf("container memory-current not found")

}

func (m *Manager) GetROS(path string) ([]byte, error) {

	user, pass, url, err := m.buildROSURL(path)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)

	if err != nil {

		return nil, err

	}

	req.SetBasicAuth(user, pass)

	client := m.getHTTPClient()

	resp, err := client.Do(req)

	if err != nil {

		return nil, err

	}

	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 400 {

		return nil, formatROSHTTPError(resp.StatusCode, string(bodyBytes))

	}

	return bodyBytes, nil

}

// GetOutboundIP attempts to discover the local IP of the container/host used to reach RouterOS.

func (m *Manager) GetOutboundIP() string {
	m.mu.Lock()
	host := m.config.Host
	m.mu.Unlock()

	if host != "" {
		if conn, err := net.DialTimeout("udp", host+":80", 1*time.Second); err == nil {
			defer conn.Close()
			if localAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && localAddr.IP != nil && !localAddr.IP.IsLoopback() {
				return localAddr.IP.String()
			}
		}
	}
	return netenv.DetectHostTopology("", "").LocalIP
}

// ──────────────────────────────────────────────

// Geo Data & 217heidai MRS/SRS Rule Providers Management

// ──────────────────────────────────────────────

type GeoRuleFile struct {
	Name string `json:"name"`

	Filename string `json:"filename"`

	SizeBytes int64 `json:"size_bytes"`

	SizeStr string `json:"size_str"`

	Category string `json:"category"`

	UpdatedAt string `json:"updated_at"`

	Description string `json:"description"`

	Status string `json:"status"`

	Engine string `json:"engine"` // "Mihomo" | "sing-box" | "双核通用"

	Group string `json:"group"` // 对应策略组

}

type GeoDataStatus struct {
	TotalRules int `json:"total_rules"`

	Version string `json:"version"`

	LatestVersion string `json:"latest_version"`

	HasUpdate bool `json:"has_update"`

	LastUpdated string `json:"last_updated"`

	GeoIPSize int64 `json:"geoip_size"`

	GeoIPSizeStr string `json:"geoip_size_str"`

	GeoIPUpdated string `json:"geoip_updated"`

	GeoSiteSize int64 `json:"geosite_size"`

	GeoSiteSizeStr string `json:"geosite_size_str"`

	GeoSiteUpdated string `json:"geosite_updated"`

	RulesCount int `json:"rules_count"`

	FilesCount int `json:"files_count"`

	Files []GeoRuleFile `json:"files"`

	RecentLogs []string `json:"recent_logs"`

	IsUpdating bool `json:"is_updating"`

	LastError string `json:"last_error,omitempty"`

	LastSuccess bool `json:"last_success"`

	LastResult *GeoUpdateResult `json:"last_result,omitempty"`
}

type GeoUpdateResult struct {
	Success bool `json:"success"`

	TotalRules int `json:"total_rules"`

	Version string `json:"version"`

	FilesUpdated int `json:"files_updated"`

	Logs []string `json:"logs"`

	UpdatedAt string `json:"updated_at"`

	Files []GeoRuleFile `json:"files"`
}

type RulesMeta struct {
	TotalRules int `json:"total_rules"`

	Version string `json:"version"`

	UpdatedAt string `json:"updated_at"`

	RecentLogs []string `json:"recent_logs"`
}

type ruleItemDef struct {
	Name string

	Filename string

	URL string

	Category string

	Description string

	Engine string

	Group string
}

var allGeoRuleDefs = []ruleItemDef{

	{

		Name: "Mihomo 高性能 GeoIP 数据库 (geoip.metadb)",

		Filename: "geoip.metadb",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/geoip.metadb",

		Category: "基础数据库",

		Description: "全球 IP 归属地高精度数据库 (MaxMind 格式，Mihomo 专享)",

		Engine: "Mihomo",

		Group: "双核基础IP库",
	},

	{

		Name: "官方全量 GeoSite 域名分类库 (geosite.dat)",

		Filename: "geosite.dat",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/geosite.dat",

		Category: "基础数据库",

		Description: "全量分类域名数据库，包含国内外各大服务与 CDN 顶级标识",

		Engine: "Mihomo",

		Group: "双核基础域名库",
	},

	{

		Name: "官方全量 GeoIP 数据库 (GeoIP.dat)",

		Filename: "GeoIP.dat",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/release/GeoIP.dat",

		Category: "基础数据库",

		Description: "全量全球 IP 数据库 (MaxMind MMDB 兼容格式)",

		Engine: "双核通用",

		Group: "双核基础IP库",
	},

	{

		Name: "217heidai Mihomo 专享去广告规则 (ads_domain.mrs)",

		Filename: "rules/ads_domain.mrs",

		URL: "https://gcore.jsdelivr.net/gh/217heidai/adblockfilters@main/rules/adblockmihomo.mrs",

		Category: "广告与恶意追踪拦截",

		Description: "Mihomo 专用 MRS 格式 217heidai 全网去广告与恶意追踪过滤",

		Engine: "Mihomo",

		Group: "🛑 全网广告拦截",
	},

	{

		Name: "217heidai sing-box 专享去广告规则 (adblocksingbox.srs)",

		Filename: "rules/adblocksingbox.srs",

		URL: "https://gcore.jsdelivr.net/gh/217heidai/adblockfilters@main/rules/adblocksingbox.srs",

		Category: "广告与恶意追踪拦截",

		Description: "sing-box 1.14+ 专用 SRS 格式 217heidai 全网去广告过滤",

		Engine: "sing-box",

		Group: "🛑 全网广告拦截",
	},

	{

		Name: "局域网与私网保留规则集 (privacy_domain.mrs)",

		Filename: "rules/privacy_domain.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/privacy_domain.mrs",

		Category: "广告与恶意追踪拦截",

		Description: "局域网保留 IP、本地私有子网、mDNS 及路由管理网段直连直出",

		Engine: "Mihomo",

		Group: "🛑 全网广告拦截",
	},

	{

		Name: "局域网反追踪规则集 (privacy.srs)",

		Filename: "rules/privacy.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/privacy.srs",

		Category: "广告与恶意追踪拦截",

		Description: "sing-box 专用反指纹嗅探与本地隐私保护二进制规则",

		Engine: "sing-box",

		Group: "🛑 全网广告拦截",
	},

	{

		Name: "国内直连域名规则集 (cn_domain.mrs)",

		Filename: "rules/cn_domain.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/cn_domain.mrs",

		Category: "基础路由分流",

		Description: "中国大陆各大互联网公司、政企官网、银行及云服务器直连",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "国内直连域名规则集 (cn_domain.srs)",

		Filename: "rules/cn_domain.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/cn_domain.srs",

		Category: "基础路由分流",

		Description: "中国大陆各大互联网公司、政企官网直连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "国内 IP 分流规则集 (cn_ip.mrs)",

		Filename: "rules/cn_ip.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/rules/cn_ip.mrs",

		Category: "基础路由分流",

		Description: "中国电信/联通/移动/广电真实公网 IP 地址段零延迟物理直连",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "国内 IP 分流规则集 (cn_ip.srs)",

		Filename: "rules/cn_ip.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/rules/cn_ip.srs",

		Category: "基础路由分流",

		Description: "中国电信/联通/移动/广电真实公网 IP 地址段物理直连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "国外加速域名规则集 (cn_not_domain.mrs)",

		Filename: "rules/cn_not_domain.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/cn_not_domain.mrs",

		Category: "基础路由分流",

		Description: "非国内境外网站与全球互联网节点加速分流",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "国外加速域名规则集 (cn_not_domain.srs)",

		Filename: "rules/cn_not_domain.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/cn_not_domain.srs",

		Category: "基础路由分流",

		Description: "非国内境外网站与全球互联网节点加速分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "GFW 拦截域名规则集 (gfw_domain.mrs)",

		Filename: "rules/gfw_domain.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/gfw_domain.mrs",

		Category: "基础路由分流",

		Description: "GFW 精准匹配走代理出站，确保敏感受限网站秒级穿透",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "GFW 拦截域名规则集 (gfw.srs)",

		Filename: "rules/gfw.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/gfw.srs",

		Category: "基础路由分流",

		Description: "GFW 精准匹配走代理出站 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "Telegram 全球专有 IP 段 (telegram_ip.mrs)",

		Filename: "rules/telegram_ip.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geoip/rules/telegram_ip.mrs",

		Category: "基础路由分流",

		Description: "Telegram 官方 DC1~DC5 全球数据中心专有网段秒级路由",

		Engine: "Mihomo",

		Group: "Telegram",
	},

	{

		Name: "Telegram 全球专有 IP 段 (telegram_ip.srs)",

		Filename: "rules/telegram_ip.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/rules/telegram_ip.srs",

		Category: "基础路由分流",

		Description: "Telegram 官方 DC1~DC5 全球数据中心专有网段 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Telegram",
	},

	{

		Name: "OpenAI / ChatGPT (openai.mrs)",

		Filename: "rules/openai.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/openai.mrs",

		Category: "应用专线分流",

		Description: "ChatGPT、Codex、Sora 及 OpenAI 官方 API 智能分流",

		Engine: "Mihomo",

		Group: "AI",
	},

	{

		Name: "OpenAI / ChatGPT (openai.srs)",

		Filename: "rules/openai.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/openai.srs",

		Category: "应用专线分流",

		Description: "ChatGPT、Codex、Sora 及 OpenAI 官方 API 智能分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "AI",
	},

	{

		Name: "Google Gemini (google-gemini.mrs)",

		Filename: "rules/google-gemini.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/google-gemini.mrs",

		Category: "应用专线分流",

		Description: "Google Gemini 对话界面、多模态与核心大模型分流",

		Engine: "Mihomo",

		Group: "Gemini & Antigravity",
	},

	{

		Name: "Google Gemini (google-gemini.srs)",

		Filename: "rules/google-gemini.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/google-gemini.srs",

		Category: "应用专线分流",

		Description: "Google Gemini 对话界面、多模态与核心大模型分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Gemini & Antigravity",
	},

	{

		Name: "Google DeepMind & Antigravity (google-deepmind.mrs)",

		Filename: "rules/google-deepmind.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/google-deepmind.mrs",

		Category: "应用专线分流",

		Description: "Antigravity、AI Studio、MakerSuite 与 DeepMind API 极速专线",

		Engine: "Mihomo",

		Group: "Gemini & Antigravity",
	},

	{

		Name: "Google DeepMind & Antigravity (google-deepmind.srs)",

		Filename: "rules/google-deepmind.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/google-deepmind.srs",

		Category: "应用专线分流",

		Description: "Antigravity、AI Studio、MakerSuite 与 DeepMind API 极速专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Gemini & Antigravity",
	},

	{

		Name: "YouTube 视频流 (youtube.mrs)",

		Filename: "rules/youtube.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/youtube.mrs",

		Category: "应用专线分流",

		Description: "YouTube 官方主站、Googlevideo 4K/8K 视频分流",

		Engine: "Mihomo",

		Group: "YouTube",
	},

	{

		Name: "YouTube 视频流 (youtube.srs)",

		Filename: "rules/youtube.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/youtube.srs",

		Category: "应用专线分流",

		Description: "YouTube 官方主站、Googlevideo 4K/8K 视频分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "YouTube",
	},

	{

		Name: "Google 核心服务 (google.mrs)",

		Filename: "rules/google.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/google.mrs",

		Category: "应用专线分流",

		Description: "Google 搜索、Gmail、Play 商店及全球基础设施分流",

		Engine: "Mihomo",

		Group: "Google",
	},

	{

		Name: "Google 核心服务 (google.srs)",

		Filename: "rules/google.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/google.srs",

		Category: "应用专线分流",

		Description: "Google 搜索、Gmail、Play 商店及全球基础设施分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Google",
	},

	{

		Name: "Apple 官方服务 (apple.mrs)",

		Filename: "rules/apple.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/apple.mrs",

		Category: "应用专线分流",

		Description: "Apple 固件更新、iCloud 同步与 App Store 官方分流",

		Engine: "Mihomo",

		Group: "Apple 服务",
	},

	{

		Name: "Apple 官方服务 (apple.srs)",

		Filename: "rules/apple.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/apple.srs",

		Category: "应用专线分流",

		Description: "Apple 固件更新、iCloud 同步与 App Store 官方分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Apple 服务",
	},

	{

		Name: "Microsoft 微软 (microsoft.mrs)",

		Filename: "rules/microsoft.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/microsoft.mrs",

		Category: "应用专线分流",

		Description: "Windows Update、Office 365 及 Azure 云服务分流",

		Engine: "Mihomo",

		Group: "Microsoft",
	},

	{

		Name: "Microsoft 微软 (microsoft.srs)",

		Filename: "rules/microsoft.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/microsoft.srs",

		Category: "应用专线分流",

		Description: "Windows Update、Office 365 及 Azure 云服务分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Microsoft",
	},

	{

		Name: "OneDrive 云盘 (onedrive.mrs)",

		Filename: "rules/onedrive.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/onedrive.mrs",

		Category: "应用专线分流",

		Description: "微软 OneDrive 个人与企业版大文件极速同步分流",

		Engine: "Mihomo",

		Group: "Microsoft",
	},

	{

		Name: "OneDrive 云盘 (onedrive.srs)",

		Filename: "rules/onedrive.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/onedrive.srs",

		Category: "应用专线分流",

		Description: "微软 OneDrive 个人与企业版大文件极速同步分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Microsoft",
	},

	{

		Name: "GitHub 开发协同 (github.mrs)",

		Filename: "rules/github.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/github.mrs",

		Category: "应用专线分流",

		Description: "GitHub 代码托管、Git Clone、Releases 极速加速",

		Engine: "Mihomo",

		Group: "GitHub & Docker",
	},

	{

		Name: "GitHub 开发协同 (github.srs)",

		Filename: "rules/github.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/github.srs",

		Category: "应用专线分流",

		Description: "GitHub 代码托管、Git Clone、Releases 极速加速 (sing-box 专享)",

		Engine: "sing-box",

		Group: "GitHub & Docker",
	},

	{

		Name: "Telegram 官方域名 (telegram.mrs)",

		Filename: "rules/telegram.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/telegram.mrs",

		Category: "应用专线分流",

		Description: "Telegram 官方网页端、API 节点及文件直连分流",

		Engine: "Mihomo",

		Group: "Telegram",
	},

	{

		Name: "Telegram 官方域名 (telegram.srs)",

		Filename: "rules/telegram.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/telegram.srs",

		Category: "应用专线分流",

		Description: "Telegram 官方网页端、API 节点及文件直连分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Telegram",
	},

	{

		Name: "Twitter / X (twitter.mrs)",

		Filename: "rules/twitter.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/twitter.mrs",

		Category: "应用专线分流",

		Description: "Twitter 社交平台、X 媒体流及 Twimg 资源加速分流",

		Engine: "Mihomo",

		Group: "Twitter (X)",
	},

	{

		Name: "Twitter / X (twitter.srs)",

		Filename: "rules/twitter.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/twitter.srs",

		Category: "应用专线分流",

		Description: "Twitter 社交平台、X 媒体流及 Twimg 资源加速分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Twitter (X)",
	},

	{

		Name: "Netflix 流媒体 (netflix.mrs)",

		Filename: "rules/netflix.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/netflix.mrs",

		Category: "应用专线分流",

		Description: "奈飞全球原生流媒体与 CDN 节点定向解锁分流",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Netflix 流媒体 (netflix.srs)",

		Filename: "rules/netflix.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/netflix.srs",

		Category: "应用专线分流",

		Description: "奈飞全球原生流媒体与 CDN 节点定向解锁分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Disney+ 流媒体 (disney.mrs)",

		Filename: "rules/disney.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/disney.mrs",

		Category: "应用专线分流",

		Description: "迪士尼 Disney+、Star+ 全球专线加速分流",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Disney+ 流媒体 (disney.srs)",

		Filename: "rules/disney.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/disney.srs",

		Category: "应用专线分流",

		Description: "迪士尼 Disney+、Star+ 全球专线加速分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Spotify 音乐 (spotify.mrs)",

		Filename: "rules/spotify.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/spotify.mrs",

		Category: "应用专线分流",

		Description: "Spotify 高品质流媒体音乐与歌曲数据加载分流",

		Engine: "Mihomo",

		Group: "Spotify",
	},

	{

		Name: "Spotify 音乐 (spotify.srs)",

		Filename: "rules/spotify.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/spotify.srs",

		Category: "应用专线分流",

		Description: "Spotify 高品质流媒体音乐与歌曲数据加载分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Spotify",
	},

	{

		Name: "Steam 游戏平台 (steam.mrs)",

		Filename: "rules/steam.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/steam.mrs",

		Category: "应用专线分流",

		Description: "Steam 商店、社区讨论区及游戏下载 CDN 分流",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "Steam 游戏平台 (steam.srs)",

		Filename: "rules/steam.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/steam.srs",

		Category: "应用专线分流",

		Description: "Steam 商店、社区讨论区及游戏下载 CDN 分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "Epic Games (epicgames.mrs)",

		Filename: "rules/epicgames.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/epicgames.mrs",

		Category: "应用专线分流",

		Description: "Epic 游戏平台、虚幻引擎商城领取代连",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "Epic Games (epicgames.srs)",

		Filename: "rules/epicgames.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/epicgames.srs",

		Category: "应用专线分流",

		Description: "Epic 游戏平台、虚幻引擎商城领取代连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "腾讯生态 / 微信 / QQ (tencent.mrs)",

		Filename: "rules/tencent.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/tencent.mrs",

		Category: "常用生态与自定义扩展",

		Description: "微信、QQ、腾讯会议、腾讯视频及腾讯云直连分流",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "腾讯生态 / 微信 / QQ (tencent.srs)",

		Filename: "rules/tencent.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/tencent.srs",

		Category: "常用生态与自定义扩展",

		Description: "微信、QQ、腾讯会议、腾讯视频及腾讯云直连分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "阿里生态 / 淘宝 / 支付宝 (alibaba.mrs)",

		Filename: "rules/alibaba.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/alibaba.mrs",

		Category: "常用生态与自定义扩展",

		Description: "淘宝、天猫、支付宝、阿里云及高德地图服务直连",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "阿里生态 / 淘宝 / 支付宝 (alibaba.srs)",

		Filename: "rules/alibaba.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/alibaba.srs",

		Category: "常用生态与自定义扩展",

		Description: "淘宝、天猫、支付宝、阿里云及高德地图服务直连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "百度服务 / 百度网盘 (baidu.mrs)",

		Filename: "rules/baidu.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/baidu.mrs",

		Category: "常用生态与自定义扩展",

		Description: "百度搜索、百度网盘下载加速与百度智能云直连",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "百度服务 / 百度网盘 (baidu.srs)",

		Filename: "rules/baidu.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/baidu.srs",

		Category: "常用生态与自定义扩展",

		Description: "百度搜索、百度网盘下载加速与百度智能云直连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "字节跳动 / 抖音 / 飞书 (bytedance.mrs)",

		Filename: "rules/bytedance.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/bytedance.mrs",

		Category: "常用生态与自定义扩展",

		Description: "抖音、今日头条、飞书协作及火山引擎加速分流",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "字节跳动 / 抖音 / 飞书 (bytedance.srs)",

		Filename: "rules/bytedance.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/bytedance.srs",

		Category: "常用生态与自定义扩展",

		Description: "抖音、今日头条、飞书协作及火山引擎加速分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "网易云音乐 / 网易游戏 (netease.mrs)",

		Filename: "rules/netease.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/netease.mrs",

		Category: "常用生态与自定义扩展",

		Description: "网易云音乐无损音频、有道词典与网易游戏直连",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "网易云音乐 / 网易游戏 (netease.srs)",

		Filename: "rules/netease.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/netease.srs",

		Category: "常用生态与自定义扩展",

		Description: "网易云音乐无损音频、有道词典与网易游戏直连 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "Bilibili 哔哩哔哩 (bilibili.mrs)",

		Filename: "rules/bilibili.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/bilibili.mrs",

		Category: "常用生态与自定义扩展",

		Description: "哔哩哔哩视频流与海外番剧解锁分流",

		Engine: "Mihomo",

		Group: "🎯 国内流量",
	},

	{

		Name: "Bilibili 哔哩哔哩 (bilibili.srs)",

		Filename: "rules/bilibili.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/bilibili.srs",

		Category: "常用生态与自定义扩展",

		Description: "哔哩哔哩视频流与海外番剧解锁分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🎯 国内流量",
	},

	{

		Name: "Discord 语音与社群 (discord.mrs)",

		Filename: "rules/discord.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/discord.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Discord 极客社群、语音频道与 Bot 机器人高速分流",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "Discord 语音与社群 (discord.srs)",

		Filename: "rules/discord.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/discord.srs",

		Category: "常用生态与自定义扩展",

		Description: "Discord 极客社群、语音频道与 Bot 机器人高速分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "WhatsApp 通讯 (whatsapp.mrs)",

		Filename: "rules/whatsapp.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/whatsapp.mrs",

		Category: "常用生态与自定义扩展",

		Description: "WhatsApp 即时文字、高清语音与视频通话专线",

		Engine: "Mihomo",

		Group: "Telegram",
	},

	{

		Name: "WhatsApp 通讯 (whatsapp.srs)",

		Filename: "rules/whatsapp.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/whatsapp.srs",

		Category: "常用生态与自定义扩展",

		Description: "WhatsApp 即时文字、高清语音与视频通话专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Telegram",
	},

	{

		Name: "LINE 通讯服务 (line.mrs)",

		Filename: "rules/line.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/line.mrs",

		Category: "常用生态与自定义扩展",

		Description: "LINE 亚洲流行即时通讯与表情包加载专线",

		Engine: "Mihomo",

		Group: "Telegram",
	},

	{

		Name: "LINE 通讯服务 (line.srs)",

		Filename: "rules/line.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/line.srs",

		Category: "常用生态与自定义扩展",

		Description: "LINE 亚洲流行即时通讯与表情包加载专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Telegram",
	},

	{

		Name: "Signal 加密通讯 (signal.mrs)",

		Filename: "rules/signal.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/signal.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Signal 端到端强加密隐私通讯低延迟专线",

		Engine: "Mihomo",

		Group: "Telegram",
	},

	{

		Name: "Signal 加密通讯 (signal.srs)",

		Filename: "rules/signal.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/signal.srs",

		Category: "常用生态与自定义扩展",

		Description: "Signal 端到端强加密隐私通讯低延迟专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Telegram",
	},

	{

		Name: "Amazon Prime Video (primevideo.mrs)",

		Filename: "rules/primevideo.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/primevideo.mrs",

		Category: "常用生态与自定义扩展",

		Description: "亚马逊 Prime Video 原生流媒体与 4K 超清影视专线",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Amazon Prime Video (primevideo.srs)",

		Filename: "rules/primevideo.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/primevideo.srs",

		Category: "常用生态与自定义扩展",

		Description: "亚马逊 Prime Video 原生流媒体与 4K 超清影视专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "HBO Max / Max (hbo.mrs)",

		Filename: "rules/hbo.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/hbo.mrs",

		Category: "常用生态与自定义扩展",

		Description: "HBO Max 原创美剧与华纳影视极速解锁分流",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "HBO Max / Max (hbo.srs)",

		Filename: "rules/hbo.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/hbo.srs",

		Category: "常用生态与自定义扩展",

		Description: "HBO Max 原创美剧与华纳影视极速解锁分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Twitch 游戏直播 (twitch.mrs)",

		Filename: "rules/twitch.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/twitch.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Twitch 全球游戏电竞赛事与互动直播流畅分流",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "Twitch 游戏直播 (twitch.srs)",

		Filename: "rules/twitch.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/twitch.srs",

		Category: "常用生态与自定义扩展",

		Description: "Twitch 全球游戏电竞赛事与互动直播流畅分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "巴哈姆特动画疯 (bahamut.mrs)",

		Filename: "rules/bahamut.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/bahamut.mrs",

		Category: "常用生态与自定义扩展",

		Description: "巴哈姆特动画疯台湾地区独占番剧解锁分流",

		Engine: "Mihomo",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "巴哈姆特动画疯 (bahamut.srs)",

		Filename: "rules/bahamut.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/bahamut.srs",

		Category: "常用生态与自定义扩展",

		Description: "巴哈姆特动画疯台湾地区独占番剧解锁分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Netflix & 流媒体",
	},

	{

		Name: "PlayStation / PSN (playstation.mrs)",

		Filename: "rules/playstation.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/playstation.mrs",

		Category: "常用生态与自定义扩展",

		Description: "索尼 PS4/PS5 商店下载、联机对战与 PSN 会员专线",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "PlayStation / PSN (playstation.srs)",

		Filename: "rules/playstation.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/playstation.srs",

		Category: "常用生态与自定义扩展",

		Description: "索尼 PS4/PS5 商店下载、联机对战与 PSN 会员专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "Nintendo 任天堂 (nintendo.mrs)",

		Filename: "rules/nintendo.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/nintendo.mrs",

		Category: "常用生态与自定义扩展",

		Description: "任天堂 Switch eShop 商店下载与 NSO 联机专线",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "Nintendo 任天堂 (nintendo.srs)",

		Filename: "rules/nintendo.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/nintendo.srs",

		Category: "常用生态与自定义扩展",

		Description: "任天堂 Switch eShop 商店下载与 NSO 联机专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "EA 艺电平台 (ea.mrs)",

		Filename: "rules/ea.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/ea.mrs",

		Category: "常用生态与自定义扩展",

		Description: "EA App / Origin 战地、Apex 英雄联机专线",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "EA 艺电平台 (ea.srs)",

		Filename: "rules/ea.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/ea.srs",

		Category: "常用生态与自定义扩展",

		Description: "EA App / Origin 战地、Apex 英雄联机专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "暴雪战网 / Battle.net (blizzard.mrs)",

		Filename: "rules/blizzard.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/blizzard.mrs",

		Category: "常用生态与自定义扩展",

		Description: "暴雪战网国服/外服魔兽、暗黑4、守望先锋专线",

		Engine: "Mihomo",

		Group: "Steam 游戏",
	},

	{

		Name: "暴雪战网 / Battle.net (blizzard.srs)",

		Filename: "rules/blizzard.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/blizzard.srs",

		Category: "常用生态与自定义扩展",

		Description: "暴雪战网国服/外服魔兽、暗黑4、守望先锋专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Steam 游戏",
	},

	{

		Name: "币安 Binance (binance.mrs)",

		Filename: "rules/binance.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/binance.mrs",

		Category: "常用生态与自定义扩展",

		Description: "全球最大加密货币交易所 Web/App 与 API 毫秒交易专线",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "币安 Binance (binance.srs)",

		Filename: "rules/binance.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/binance.srs",

		Category: "常用生态与自定义扩展",

		Description: "全球最大加密货币交易所 Web/App 与 API 毫秒交易专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "欧易 OKX (okx.mrs)",

		Filename: "rules/okx.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/okx.mrs",

		Category: "常用生态与自定义扩展",

		Description: "OKX 欧易交易平台与 Web3 钱包极速连接专线",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "欧易 OKX (okx.srs)",

		Filename: "rules/okx.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/okx.srs",

		Category: "常用生态与自定义扩展",

		Description: "OKX 欧易交易平台与 Web3 钱包极速连接专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "PayPal 贝宝 (paypal.mrs)",

		Filename: "rules/paypal.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/paypal.mrs",

		Category: "常用生态与自定义扩展",

		Description: "PayPal 全球跨境支付与电商结账安全直通",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "PayPal 贝宝 (paypal.srs)",

		Filename: "rules/paypal.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/paypal.srs",

		Category: "常用生态与自定义扩展",

		Description: "PayPal 全球跨境支付与电商结账安全直通 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "GitLab 源码托管 (gitlab.mrs)",

		Filename: "rules/gitlab.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/gitlab.mrs",

		Category: "常用生态与自定义扩展",

		Description: "GitLab 企业与个人自建/官方代码仓库极速同步",

		Engine: "Mihomo",

		Group: "GitHub & Docker",
	},

	{

		Name: "GitLab 源码托管 (gitlab.srs)",

		Filename: "rules/gitlab.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/gitlab.srs",

		Category: "常用生态与自定义扩展",

		Description: "GitLab 企业与个人自建/官方代码仓库极速同步 (sing-box 专享)",

		Engine: "sing-box",

		Group: "GitHub & Docker",
	},

	{

		Name: "Notion 笔记协作 (notion.mrs)",

		Filename: "rules/notion.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/notion.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Notion 全球云端知识库与协作看板低延迟分流",

		Engine: "Mihomo",

		Group: "Microsoft",
	},

	{

		Name: "Notion 笔记协作 (notion.srs)",

		Filename: "rules/notion.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/notion.srs",

		Category: "常用生态与自定义扩展",

		Description: "Notion 全球云端知识库与协作看板低延迟分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Microsoft",
	},

	{

		Name: "Zoom 视频会议 (zoom.mrs)",

		Filename: "rules/zoom.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/zoom.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Zoom 全球音视频跨国会议与屏幕共享分流",

		Engine: "Mihomo",

		Group: "Microsoft",
	},

	{

		Name: "Zoom 视频会议 (zoom.srs)",

		Filename: "rules/zoom.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/zoom.srs",

		Category: "常用生态与自定义扩展",

		Description: "Zoom 全球音视频跨国会议与屏幕共享分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "Microsoft",
	},

	{

		Name: "Amazon / AWS 云服务 (amazon.mrs)",

		Filename: "rules/amazon.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/amazon.mrs",

		Category: "常用生态与自定义扩展",

		Description: "AWS 云控制台、S3 存储桶与亚马逊全球电商专线",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "Amazon / AWS 云服务 (amazon.srs)",

		Filename: "rules/amazon.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/amazon.srs",

		Category: "常用生态与自定义扩展",

		Description: "AWS 云控制台、S3 存储桶与亚马逊全球电商专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "Speedtest 测速节点 (speedtest.mrs)",

		Filename: "rules/speedtest.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/speedtest.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Ookla Speedtest 全球网络测速服务器分流",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "Speedtest 测速节点 (speedtest.srs)",

		Filename: "rules/speedtest.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/speedtest.srs",

		Category: "常用生态与自定义扩展",

		Description: "Ookla Speedtest 全球网络测速服务器分流 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "TikTok 国际版 (tiktok.mrs)",

		Filename: "rules/tiktok.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/tiktok.mrs",

		Category: "常用生态与自定义扩展",

		Description: "字节跳动 TikTok 全球短视频与电商专线",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "TikTok 国际版 (tiktok.srs)",

		Filename: "rules/tiktok.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/tiktok.srs",

		Category: "常用生态与自定义扩展",

		Description: "字节跳动 TikTok 全球短视频与电商专线 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},

	{

		Name: "Reddit 极客社区 (reddit.mrs)",

		Filename: "rules/reddit.mrs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/rules/reddit.mrs",

		Category: "常用生态与自定义扩展",

		Description: "Reddit 极客社区讨论区与媒体流高速加载",

		Engine: "Mihomo",

		Group: "🌐 国外流量",
	},

	{

		Name: "Reddit 极客社区 (reddit.srs)",

		Filename: "rules/reddit.srs",

		URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/rules/reddit.srs",

		Category: "常用生态与自定义扩展",

		Description: "Reddit 极客社区讨论区与媒体流高速加载 (sing-box 专享)",

		Engine: "sing-box",

		Group: "🌐 国外流量",
	},
}

func formatBytes(b int64) string {

	const unit = 1024

	if b < unit {

		return fmt.Sprintf("%d B", b)

	}

	div, exp := int64(unit), 0

	for n := b / unit; n >= unit; n /= unit {

		div *= unit

		exp++

	}

	return fmt.Sprintf("%.2f %cB", float64(b)/float64(div), "KMGTPE"[exp])

}

type localGeoSnapshot struct {
	EtcDir         string
	Version        string
	GeoIPDate      string
	GeoIPUpdated   string
	GeoIPSize      int64
	GeoSiteDate    string
	GeoSiteUpdated string
	GeoSiteSize    int64
	LastUpdated    string
	RuleCount      int
	RecentLogs     []string
}

func countPlainRuleEntries(path string) int {
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return 0
	}
	count := 0
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# Blocked domains:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "# Blocked domains:"))
			if n, nErr := strconv.Atoi(val); nErr == nil && n > 0 {
				return n
			}
			continue
		}
		if strings.HasPrefix(line, "#") || line == "payload:" || strings.HasPrefix(line, "rules:") {
			continue
		}
		count++
	}
	return count
}

func (m *Manager) readLocalGeoSnapshot() localGeoSnapshot {
	etcDir := m.resolveEtcDir()
	snap := localGeoSnapshot{
		EtcDir:         etcDir,
		Version:        "--",
		GeoIPDate:      "--",
		GeoIPUpdated:   "--",
		GeoSiteDate:    "--",
		GeoSiteUpdated: "--",
		LastUpdated:    "--",
		RuleCount:      0,
		RecentLogs:     make([]string, 0),
	}

	var newestMod time.Time
	trackNewest := func(t time.Time) {
		if t.After(newestMod) {
			newestMod = t
		}
	}

	// 1. Inspect GeoIP files (GeoIP.dat / geoip.metadb / Country.mmdb)
	var newestGeoIP time.Time
	for _, name := range []string{"GeoIP.dat", "geoip.metadb", "Country.mmdb"} {
		if fi, err := os.Stat(filepath.Join(etcDir, name)); err == nil && !fi.IsDir() && fi.Size() > 0 {
			trackNewest(fi.ModTime())
			if newestGeoIP.IsZero() || fi.ModTime().After(newestGeoIP) {
				newestGeoIP = fi.ModTime()
				snap.GeoIPSize = fi.Size()
			}
		}
	}
	if !newestGeoIP.IsZero() {
		snap.GeoIPDate = newestGeoIP.Format("2006-01-02")
		snap.GeoIPUpdated = newestGeoIP.Format("2006-01-02 15:04:05")
	}

	// 2. Inspect GeoSite files (geosite.dat / GeoSite.dat)
	var newestGeoSite time.Time
	for _, name := range []string{"geosite.dat", "GeoSite.dat"} {
		if fi, err := os.Stat(filepath.Join(etcDir, name)); err == nil && !fi.IsDir() && fi.Size() > 0 {
			trackNewest(fi.ModTime())
			if newestGeoSite.IsZero() || fi.ModTime().After(newestGeoSite) {
				newestGeoSite = fi.ModTime()
				snap.GeoSiteSize = fi.Size()
			}
		}
	}
	if !newestGeoSite.IsZero() {
		snap.GeoSiteDate = newestGeoSite.Format("2006-01-02")
		snap.GeoSiteUpdated = newestGeoSite.Format("2006-01-02 15:04:05")
	}

	// 3. Inspect etc/rules/ directory for actual rule-set files and entries
	rulesDir := filepath.Join(etcDir, "rules")
	plainEntries := 0
	binaryRuleSets := 0
	if entries, err := os.ReadDir(rulesDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			fullPath := filepath.Join(rulesDir, entry.Name())
			fi, sErr := entry.Info()
			if sErr != nil || fi.Size() == 0 {
				continue
			}
			trackNewest(fi.ModTime())
			lower := strings.ToLower(entry.Name())
			switch {
			case strings.HasSuffix(lower, ".mrs") || strings.HasSuffix(lower, ".srs"):
				binaryRuleSets++
			case strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".list"):
				plainEntries += countPlainRuleEntries(fullPath)
			}
		}
	}

	// 4. Read etc/rules_meta.json if present (authoritative synced count & version)
	if data, err := os.ReadFile(filepath.Join(etcDir, "rules_meta.json")); err == nil {
		var meta RulesMeta
		if json.Unmarshal(data, &meta) == nil {
			if meta.TotalRules > 0 {
				snap.RuleCount = meta.TotalRules
			}
			if v := strings.TrimSpace(meta.Version); v != "" && v != "--" {
				snap.Version = v
			}
			if u := strings.TrimSpace(meta.UpdatedAt); u != "" {
				snap.LastUpdated = u
			}
			if len(meta.RecentLogs) > 0 {
				snap.RecentLogs = meta.RecentLogs
			}
		}
	}

	// 5. Fallback to actual local file counts / modification dates when rules_meta.json is absent
	if snap.RuleCount == 0 {
		if plainEntries > 0 {
			snap.RuleCount = plainEntries
		} else if binaryRuleSets > 0 {
			snap.RuleCount = binaryRuleSets
		}
	}
	if snap.Version == "--" && !newestMod.IsZero() {
		snap.Version = newestMod.Format("20060102")
	}
	if snap.LastUpdated == "--" && !newestMod.IsZero() {
		snap.LastUpdated = newestMod.Format("2006-01-02 15:04:05")
	}

	return snap
}

// GetGeoDataStatus returns the file sizes, modification timestamps, total rules, and full file list.

func (m *Manager) GetGeoDataStatus() *GeoDataStatus {
	m.mu.Lock()
	isUp := m.isUpdatingGeo
	lastErr := m.lastGeoError
	lastRes := m.lastGeoResult
	m.mu.Unlock()

	snap := m.readLocalGeoSnapshot()
	etcDir := snap.EtcDir

	st := &GeoDataStatus{
		TotalRules:     snap.RuleCount,
		Version:        snap.Version,
		LastUpdated:    snap.LastUpdated,
		GeoIPSize:      snap.GeoIPSize,
		GeoIPUpdated:   snap.GeoIPUpdated,
		GeoSiteSize:    snap.GeoSiteSize,
		GeoSiteUpdated: snap.GeoSiteUpdated,
		IsUpdating:     isUp,
		LastError:      lastErr,
		LastSuccess:    lastRes != nil && lastRes.Success,
		LastResult:     lastRes,
		Files:          make([]GeoRuleFile, 0, len(allGeoRuleDefs)),
		RecentLogs:     snap.RecentLogs,
	}
	if st.GeoIPSize > 0 {
		st.GeoIPSizeStr = formatBytes(st.GeoIPSize)
	}
	if st.GeoSiteSize > 0 {
		st.GeoSiteSizeStr = formatBytes(st.GeoSiteSize)
	}

	// Inspect each rule file
	installedCount := 0
	for _, def := range allGeoRuleDefs {
		targetPath := filepath.Join(etcDir, def.Filename)
		rf := GeoRuleFile{
			Name:        def.Name,
			Filename:    filepath.Base(def.Filename),
			Category:    def.Category,
			Description: def.Description,
			Engine:      def.Engine,
			Group:       def.Group,
		}
		if fi, err := os.Stat(targetPath); err == nil && !fi.IsDir() {
			rf.SizeBytes = fi.Size()
			rf.SizeStr = formatBytes(fi.Size())
			rf.UpdatedAt = fi.ModTime().Format("2006-01-02 15:04:05")
			rf.Status = "已装载生效"
			installedCount++
		} else {
			rf.SizeStr = "未装载"
			rf.Status = "未装载"
		}
		st.Files = append(st.Files, rf)
	}

	st.RulesCount = len(allGeoRuleDefs)
	st.FilesCount = installedCount

	m.mu.Lock()
	cachedGeoVer := m.cachedLatestGeoVer
	cachedGeoRules := m.cachedLatestGeoRules
	m.mu.Unlock()

	st.LatestVersion = cachedGeoVer
	if st.LatestVersion == "" {
		st.LatestVersion = st.Version
	}

	if cachedGeoVer != "" && cachedGeoVer != "--" && st.Version != "" && st.Version != "--" && cachedGeoVer > st.Version {
		st.HasUpdate = true
	} else if cachedGeoRules > 0 && st.TotalRules > 0 && cachedGeoRules != st.TotalRules {
		st.HasUpdate = true
	}

	return st
}

// CheckGeoDataUpdate queries upstream metadata and updates cache

func (m *Manager) CheckGeoDataUpdate() (bool, string, int) {
	totalRules, ruleVer := m.fetch217HeidaiMeta()

	m.mu.Lock()
	if ruleVer != "" && ruleVer != "--" {
		m.cachedLatestGeoVer = ruleVer
	}
	if totalRules > 0 {
		m.cachedLatestGeoRules = totalRules
	}
	m.mu.Unlock()

	st := m.GetGeoDataStatus()
	hasUpdate := false
	if ruleVer != "" && ruleVer != "--" && st.Version != "" && st.Version != "--" && ruleVer > st.Version {
		hasUpdate = true
	} else if totalRules > 0 && st.TotalRules > 0 && totalRules != st.TotalRules {
		hasUpdate = true
	}

	return hasUpdate, ruleVer, totalRules
}

// fetch217HeidaiMeta attempts to read Blocked domains and Version from 217heidai rules header,
// falling back to local dynamic rule metadata when offline (zero hardcoded dates/counts).

func (m *Manager) fetch217HeidaiMeta() (int, string) {
	urls := []string{
		"https://gcore.jsdelivr.net/gh/217heidai/adblockfilters@main/rules/adblockmihomo.yaml",
		"https://raw.githubusercontent.com/217heidai/adblockfilters/main/rules/adblockmihomo.yaml",
	}

	client := &http.Client{Timeout: 6 * time.Second}

	for _, u := range urls {
		targetURL := m.optimizeURL(u)
		req, err := http.NewRequest(http.MethodGet, targetURL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("Range", "bytes=0-2048")
		req.Header.Set("User-Agent", "CubeX-Gateway/1.5")

		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			continue
		}

		content := string(body)
		totalRules := 0
		version := ""
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "# Blocked domains:") {
				val := strings.TrimSpace(strings.TrimPrefix(line, "# Blocked domains:"))
				if n, err := strconv.Atoi(val); err == nil && n > 0 {
					totalRules = n
				}
			} else if strings.HasPrefix(line, "# Version:") {
				version = strings.TrimSpace(strings.TrimPrefix(line, "# Version:"))
			}
		}

		if totalRules > 0 {
			if version == "" {
				version = time.Now().Format("20060102")
			}
			return totalRules, version
		}
	}

	snap := m.readLocalGeoSnapshot()
	return snap.RuleCount, snap.Version
}

// UpdateGeoData downloads the latest GeoIP, GeoSite, and 39 217heidai MRS/SRS rules, saves metadata, and reloads core.

func (m *Manager) claimGeoUpdateSlot() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.isUpdatingGeo {
		return false
	}
	m.isUpdatingGeo = true
	m.lastGeoError = ""
	m.lastGeoResult = nil
	return true
}

// StartGeoDataUpdateAsync launches a detached background Geo/rule sync under singleflight protection.
func (m *Manager) StartGeoDataUpdateAsync(reloadCoreFn func() error, onComplete func(*GeoUpdateResult, error)) (started bool, alreadyRunning bool) {
	if !m.claimGeoUpdateSlot() {
		return false, true
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		res, err := m.executeGeoDataUpdateLocked(ctx, reloadCoreFn)
		if onComplete != nil {
			onComplete(res, err)
		}
	}()
	return true, false
}

func (m *Manager) UpdateGeoData(reloadCoreFn func() error) (*GeoUpdateResult, error) {
	if !m.claimGeoUpdateSlot() {
		return nil, fmt.Errorf("规则库正在全速同步中，请稍候...")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	return m.executeGeoDataUpdateLocked(ctx, reloadCoreFn)
}

func (m *Manager) executeGeoDataUpdateLocked(ctx context.Context, reloadCoreFn func() error) (finalRes *GeoUpdateResult, finalErr error) {
	defer func() {
		m.mu.Lock()
		m.isUpdatingGeo = false
		if finalErr != nil {
			m.lastGeoError = finalErr.Error()
		} else {
			m.lastGeoError = ""
		}
		m.lastGeoResult = finalRes
		m.mu.Unlock()
	}()

	res := &GeoUpdateResult{

		Success: false,

		Logs: make([]string, 0),

		Files: make([]GeoRuleFile, 0),
	}

	etcDir := m.resolveEtcDir()

	rulesDir := filepath.Join(etcDir, "rules")

	_ = os.MkdirAll(rulesDir, 0755)

	// Step 1: Probe 217heidai upstream metadata

	totalRules, ruleVer := m.fetch217HeidaiMeta()

	res.TotalRules = totalRules

	res.Version = ruleVer

	res.Logs = append(res.Logs, fmt.Sprintf("📡 连线 217heidai 权威规则源成功 (版本: %s, 规则总计: %d 条)", ruleVer, totalRules))

	// Step 2: Download queue

	type downloadJob struct {
		def ruleItemDef

		dest string
	}

	jobs := make(chan downloadJob, len(allGeoRuleDefs))

	for _, def := range allGeoRuleDefs {

		jobs <- downloadJob{

			def: def,

			dest: filepath.Join(etcDir, def.Filename),
		}

	}

	close(jobs)

	var wg sync.WaitGroup

	var mu sync.Mutex

	successCount := 0

	workerCount := 5

	for w := 0; w < workerCount; w++ {

		wg.Add(1)

		go func() {

			defer wg.Done()

			for job := range jobs {
				if ctx.Err() != nil {
					mu.Lock()
					res.Logs = append(res.Logs, fmt.Sprintf("⚠️ %s 同步中止: 总体更新超时", job.def.Name))
					mu.Unlock()
					continue
				}

				tmpPath := job.dest + ".tmp"

				targetURL := m.optimizeURL(job.def.URL)

				if err := m.downloadFileContext(ctx, targetURL, tmpPath); err != nil {

					mu.Lock()

					res.Logs = append(res.Logs, fmt.Sprintf("⚠️ %s 同步失败: %v", job.def.Name, err))

					mu.Unlock()

					_ = os.Remove(tmpPath)

					continue

				}

				_ = os.Rename(tmpPath, job.dest)

				fi, statErr := os.Stat(job.dest)

				sizeStr := ""

				if statErr == nil {

					sizeStr = formatBytes(fi.Size())

				}

				mu.Lock()

				successCount++

				res.Logs = append(res.Logs, fmt.Sprintf("✅ %s (%s) 已同步", job.def.Name, sizeStr))

				mu.Unlock()

			}

		}()

	}

	wg.Wait()

	nowStr := time.Now().Format("2006-01-02 15:04:05")

	res.FilesUpdated = successCount

	res.UpdatedAt = nowStr

	if successCount > 0 {
		if ruleVer == "" || ruleVer == "--" {
			ruleVer = time.Now().Format("20060102")
			res.Version = ruleVer
		}
		meta := RulesMeta{
			TotalRules: totalRules,
			Version:    ruleVer,
			UpdatedAt:  nowStr,
			RecentLogs: res.Logs,
		}
		if metaBytes, err := json.MarshalIndent(meta, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(etcDir, "rules_meta.json"), metaBytes, 0644)
		}

		res.Success = true

		if reloadCoreFn != nil {

			if err := reloadCoreFn(); err != nil {

				res.Logs = append(res.Logs, fmt.Sprintf("⚠️ 路由内核热重载提示: %v", err))

			} else {

				res.Logs = append(res.Logs, "✨ 路由内核已热重载最新 Geo 数据库与 217heidai 规则体系！")

			}

		}

	} else {

		return res, fmt.Errorf("所有规则数据包下载均未成功，请检查外网连接或代理节点状态")

	}

	// Update live status for response

	st := m.GetGeoDataStatus()

	res.Files = st.Files

	return res, nil

}
