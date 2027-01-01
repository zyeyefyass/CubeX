package device

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/netenv"
	"github.com/zyeyefyass/CubeX/internal/netutil"
	"github.com/zyeyefyass/CubeX/internal/ros"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

const (
	hostClientCacheTTL = 20 * time.Second
	maxDiscoveredHosts = 512
)

// HostRouterDevice represents a sanitized LAN/VLAN device fetched from a companion router.
type HostRouterDevice struct {
	IP        string
	MAC       string
	HostName  string
	Interface string
	Source    string
	Online    bool
}

// DevicePolicy defines the routing strategy for a device.
type DevicePolicy struct {
	Mode          string   `json:"mode"`                      // "rule" | "bypass" | "node" | "media"
	BoundNode     string   `json:"bound_node"`                // specific node or proxy group
	LastIP        string   `json:"last_ip,omitempty"`         // last observed LAN IPv4 for MAC-keyed offline recovery
	IPv6s         []string `json:"ipv6s,omitempty"`           // explicit static IPv6 / ULA bindings
	SceneTag      string   `json:"scene_tag,omitempty"`       // "proxy" | "gaming" | "nas" | "nas_media" | "office"
	BypassAdblock bool     `json:"bypass_adblock,omitempty"`  // true: emit DIRECT rule ahead of all adblock rules
}

// Device represents an identified LAN endpoint.
type Device struct {
	IP            string   `json:"ip"`
	IPv6s         []string `json:"ipv6s,omitempty"`
	MAC           string   `json:"mac"`
	HostName      string `json:"hostname"`
	Name          string `json:"name"` // User custom alias or fallback
	IsCustom      bool   `json:"is_custom"`
	Interface     string `json:"interface"`
	SubnetLabel   string `json:"subnet_label,omitempty"` // Cross-VLAN / interface segment badge
	Source        string `json:"source"`
	Online        bool   `json:"online"`
	LastSeen      int64  `json:"last_seen"`
	Mode          string `json:"mode"` // "proxy" (走旁路加速) | "media" (🎬 影音NAS专属) | "direct" (主路由直连) | "rule" | "bypass" | "node"
	SceneTag      string `json:"scene_tag,omitempty"`
	BypassAdblock bool   `json:"bypass_adblock,omitempty"`
	IsProxied     bool   `json:"is_proxied"` // true: in cubex-clients or proxy active; false: direct
	IsMedia       bool   `json:"is_media"`   // true: 🎬 影音/NAS专属模式 (海报刮削加速 + PT物理直通)
	BoundNode     string `json:"bound_node"` // specific node or proxy group when mode == "node"
}

// DeviceStore stores the persistent aliases and routing policies mapping.
type DeviceStore struct {
	Aliases  map[string]string       `json:"aliases"`  // key can be IP or UPPER(MAC)
	Policies map[string]DevicePolicy `json:"policies"` // key can be IP or UPPER(MAC)
}

// Manager manages LAN device discovery, alias persistence, and RouterOS sync.
type Manager struct {
	rootDir           string
	storeFile         string
	legacyStoreFile   string
	rosMgr            *ros.Manager
	clashURL          string
	mu                sync.RWMutex
	store             DeviceStore
	httpClient        *http.Client
	hostCacheMu       sync.Mutex
	hostClientFetcher func() []HostRouterDevice
	cachedHostClients []HostRouterDevice
	hostCacheAt       time.Time
	whitelistMode     bool
	lastDriftAt       time.Time
}

// SetWhitelistMode updates whether NewDevicesDefaultDirect (strict whitelist) mode is active.
func (m *Manager) SetWhitelistMode(enabled bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.whitelistMode = enabled
	m.mu.Unlock()
}

// isEffectiveProxied computes honest proxy status under blacklist vs strict whitelist mode.
func isEffectiveProxied(mode, boundNode string, bypassAdblock, whitelistMode bool) bool {
	if bypassAdblock {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "proxy", "media":
		return true
	case "node":
		return !strings.EqualFold(strings.TrimSpace(boundNode), "DIRECT")
	case "rule", "":
		return !whitelistMode
	default:
		return false
	}
}

// DetectWhitelistMACDrift checks whether any explicitly whitelisted MAC changed its IPv4 address.
// Enforces a 30s cooldown debounce and ignores empty/"-" IPs to prevent ARP-churn reload storms.
func (m *Manager) DetectWhitelistMACDrift(devices []Device, now time.Time) (bool, string) {
	if m == nil || len(devices) == 0 {
		return false, ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.whitelistMode {
		return false, ""
	}
	if !m.lastDriftAt.IsZero() && now.Sub(m.lastDriftAt) < 30*time.Second {
		return false, ""
	}
	var drifted []string
	for _, d := range devices {
		mac := strings.ToUpper(strings.TrimSpace(d.MAC))
		ip := strings.TrimSpace(d.IP)
		if mac == "" || mac == "-" || ip == "" || ip == "-" || net.ParseIP(ip) == nil {
			continue
		}
		pol, ok := m.store.Policies[mac]
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(pol.SceneTag), "office") || !isEffectiveProxied(pol.Mode, pol.BoundNode, pol.BypassAdblock, true) {
			continue
		}
		oldIP := strings.TrimSpace(pol.LastIP)
		if oldIP == "" || oldIP == "-" || oldIP == ip {
			continue
		}
		pol.LastIP = ip
		m.store.Policies[mac] = pol
		drifted = append(drifted, fmt.Sprintf("%s %s->%s", mac, oldIP, ip))
	}
	if len(drifted) == 0 {
		return false, ""
	}
	m.lastDriftAt = now
	_ = m.saveStoreLocked()
	return true, strings.Join(drifted, ", ")
}

// SetHostClientFetcher registers a companion-router LAN/VLAN client fetcher (cached for 20s under mutex).
func (m *Manager) SetHostClientFetcher(fn func() []HostRouterDevice) {
	if m == nil {
		return
	}
	m.hostCacheMu.Lock()
	m.hostClientFetcher = fn
	m.cachedHostClients = nil
	m.hostCacheAt = time.Time{}
	m.hostCacheMu.Unlock()
}

func (m *Manager) getCachedHostRouterClients() []HostRouterDevice {
	if m == nil {
		return nil
	}
	m.hostCacheMu.Lock()
	defer m.hostCacheMu.Unlock()
	if m.hostClientFetcher == nil {
		return nil
	}
	if !m.hostCacheAt.IsZero() && time.Since(m.hostCacheAt) < hostClientCacheTTL {
		return append([]HostRouterDevice(nil), m.cachedHostClients...)
	}
	fetched := m.hostClientFetcher()
	if len(fetched) > maxDiscoveredHosts {
		fetched = fetched[:maxDiscoveredHosts]
	}
	m.cachedHostClients = append([]HostRouterDevice(nil), fetched...)
	m.hostCacheAt = time.Now()
	return fetched
}

// NewManager creates a new device Manager aligned with the unified storage layout (store/data or legacy data).
func NewManager(rootDir string, rosMgr *ros.Manager, clashURL string) *Manager {
	if clashURL == "" {
		clashURL = config.ResolveClashAPIBase(0)
	}
	layout := config.ResolveStorageLayout(rootDir)
	storeFile := filepath.Join(layout.DataDir, "devices.json")
	legacyStoreFile := filepath.Join(rootDir, "data", "devices.json")
	m := &Manager{
		rootDir:         rootDir,
		storeFile:       storeFile,
		legacyStoreFile: legacyStoreFile,
		rosMgr:          rosMgr,
		clashURL:        clashURL,
		httpClient:      &http.Client{Timeout: 3 * time.Second},
		store:           DeviceStore{Aliases: make(map[string]string), Policies: make(map[string]DevicePolicy)},
	}
	m.loadStore()
	return m
}

func (m *Manager) Reload() {
	m.loadStore()
}

func (m *Manager) loadStore() {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, err := os.ReadFile(m.storeFile)
	if err != nil && m.legacyStoreFile != "" && m.legacyStoreFile != m.storeFile {
		if legacyData, lErr := os.ReadFile(m.legacyStoreFile); lErr == nil {
			data = legacyData
			err = nil
		}
	}
	if err == nil {
		_ = json.Unmarshal(data, &m.store)
	}
	if m.store.Aliases == nil {
		m.store.Aliases = make(map[string]string)
	}
	if m.store.Policies == nil {
		m.store.Policies = make(map[string]DevicePolicy)
	}
}

func (m *Manager) saveStoreLocked() error {
	data, err := json.MarshalIndent(m.store, "", "  ")
	if err != nil {
		return err
	}
	return schema.WriteFileAtomicSecure(m.storeFile, data)
}

// SetAlias updates or deletes a custom name for an IP or MAC address.
func (m *Manager) SetAlias(ip, mac, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	name = strings.TrimSpace(name)
	ip = strings.TrimSpace(ip)
	mac = strings.ToUpper(strings.TrimSpace(mac))

	if name == "" {
		if mac != "" {
			delete(m.store.Aliases, mac)
		}
		if ip != "" {
			delete(m.store.Aliases, ip)
		}
	} else {
		if mac != "" {
			// MAC is authoritative and permanent: prevents alias mismatch when DHCP IP changes
			m.store.Aliases[mac] = name
			if ip != "" {
				delete(m.store.Aliases, ip) // Purge stale IP key to prevent collision
			}
		} else if ip != "" {
			m.store.Aliases[ip] = name
		}
	}

	if err := m.saveStoreLocked(); err != nil {
		return err
	}

	// Try to sync alias back to RouterOS DHCP / ARP comment if connected
	if m.rosMgr != nil && mac != "" {
		go func(targetMAC, aliasName string) {
			// Find lease in RouterOS and patch comment
			if data, err := m.rosMgr.QueryROS("/ip/dhcp-server/lease"); err == nil {
				var leases []map[string]any
				if json.Unmarshal(data, &leases) == nil {
					for _, l := range leases {
						lMac, _ := l["mac-address"].(string)
						lId, _ := l[".id"].(string)
						if strings.EqualFold(lMac, targetMAC) && lId != "" {
							_ = m.rosMgr.PatchROS("/ip/dhcp-server/lease/"+lId, map[string]string{
								"comment": aliasName,
							})
						}
					}
				}
			}
		}(mac, name)
	}

	return nil
}

// ResolveName returns the user custom alias for an IP or MAC, or empty string.
func (m *Manager) ResolveName(ip, mac string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if mac != "" {
		if name, ok := m.store.Aliases[strings.ToUpper(mac)]; ok && name != "" {
			return name
		}
	}
	if ip != "" {
		if name, ok := m.store.Aliases[ip]; ok && name != "" {
			return name
		}
	}
	return ""
}

// SetPolicy updates or creates a routing policy for an IP or MAC address.
func (m *Manager) SetPolicy(ip, mac, mode, boundNode string) error {
	return m.SetPolicyWithScene(ip, mac, mode, boundNode, "", false)
}

// SetPolicyWithScene updates or creates a routing policy including scene preset and adblock bypass metadata.
func (m *Manager) SetPolicyWithScene(ip, mac, mode, boundNode, sceneTag string, bypassAdblock bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	ip = strings.TrimSpace(ip)
	mac = strings.ToUpper(strings.TrimSpace(mac))
	mode = strings.TrimSpace(mode)
	if mode == "" {
		mode = "rule"
	}
	sceneTag = strings.ToLower(strings.TrimSpace(sceneTag))
	if sceneTag == "office" {
		bypassAdblock = true
	}

	if m.store.Policies == nil {
		m.store.Policies = make(map[string]DevicePolicy)
	}

	var prevIPv6s []string
	if ip != "" {
		if old, ok := m.store.Policies[ip]; ok && len(old.IPv6s) > 0 {
			prevIPv6s = append([]string(nil), old.IPv6s...)
		}
	}
	if len(prevIPv6s) == 0 && mac != "" {
		if old, ok := m.store.Policies[mac]; ok && len(old.IPv6s) > 0 {
			prevIPv6s = append([]string(nil), old.IPv6s...)
		}
	}

	policy := DevicePolicy{
		Mode:          mode,
		BoundNode:     boundNode,
		LastIP:        ip,
		IPv6s:         prevIPv6s,
		SceneTag:      sceneTag,
		BypassAdblock: bypassAdblock,
	}

	if ip != "" {
		m.store.Policies[ip] = policy
	}
	if mac != "" {
		m.store.Policies[mac] = policy
	}

	if err := m.saveStoreLocked(); err != nil {
		return err
	}

	// Sync to RouterOS cubex-clients if connected
	if m.rosMgr != nil && ip != "" && ip != "-" {
		enable := (mode == "proxy" || mode == "rule" || mode == "node" || mode == "media")
		aliasName := ""
		if mac != "" {
			aliasName = m.store.Aliases[mac]
		}
		if aliasName == "" {
			aliasName = m.store.Aliases[ip]
		}
		_ = m.rosMgr.SetClientProxy(ip, enable, aliasName)
	}

	return nil
}

// SetDeviceModeWithScene sets routing mode, scene tag, and adblock bypass for a single device.
func (m *Manager) SetDeviceModeWithScene(ip, mac, mode, sceneTag string, bypassAdblock bool) error {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode != "media" && mode != "direct" && mode != "bypass" {
		mode = "proxy"
	}
	if mode == "direct" {
		mode = "bypass"
	}
	return m.SetPolicyWithScene(ip, mac, mode, "", sceneTag, bypassAdblock)
}

// SetDeviceMode sets a specific routing mode for a device: "proxy", "media", or "direct".
func (m *Manager) SetDeviceMode(ip, mac, mode string) error {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode != "media" && mode != "direct" && mode != "bypass" {
		mode = "proxy"
	}
	if mode == "direct" {
		mode = "bypass"
	}
	return m.SetPolicy(ip, mac, mode, "")
}

// SetDeviceIPv6s validates and persists explicit static IPv6/ULA bindings for a device.
// Strictly rejects link-local, loopback, unspecified, multicast, and IPv4 values.
func (m *Manager) SetDeviceIPv6s(ip, mac string, rawIPv6s []string) ([]string, error) {
	seen := make(map[string]struct{}, len(rawIPv6s))
	cleaned := make([]string, 0, len(rawIPv6s))
	for _, raw := range rawIPv6s {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		norm, ok := schema.NormalizeAllowedIPv6CIDR(s)
		if !ok {
			return nil, fmt.Errorf("无效的 IPv6 地址或网段 %q（仅允许全球单播或 fc00::/7 ULA，禁止链路本地/环回/未指定/组播）", s)
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		cleaned = append(cleaned, norm)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	ip = strings.TrimSpace(ip)
	mac = strings.ToUpper(strings.TrimSpace(mac))
	if m.store.Policies == nil {
		m.store.Policies = make(map[string]DevicePolicy)
	}
	update := func(key string) {
		pol := m.store.Policies[key]
		if pol.Mode == "" {
			pol.Mode = "rule"
		}
		if ip != "" && pol.LastIP == "" {
			pol.LastIP = ip
		}
		pol.IPv6s = cleaned
		m.store.Policies[key] = pol
	}
	if ip != "" {
		update(ip)
	}
	if mac != "" && mac != "-" {
		update(mac)
	}
	if err := m.saveStoreLocked(); err != nil {
		return nil, err
	}
	return cleaned, nil
}

// ToggleDeviceProxy switches a single device between CubeX proxy acceleration and router direct.
func (m *Manager) ToggleDeviceProxy(ip, mac string, enable bool) error {
	targetMode := "bypass"
	if enable {
		targetMode = "proxy"
	}
	return m.SetPolicy(ip, mac, targetMode, "")
}

// BatchPolicyResult summarizes an atomic batch policy update across LAN devices.
type BatchPolicyResult struct {
	Updated       int      `json:"updated"`
	SkippedMedia  int      `json:"skipped_media"`
	SkippedLocked int      `json:"skipped_locked"`
	AffectedIPs   []string `json:"affected_ips"`
}

// BatchSetDevicePolicies atomically updates policies for the given IPs (or all discovered devices when ips is empty)
// with a single store write, unified "proxy"/"bypass" semantics, and optional preservation of "media" devices.
func (m *Manager) BatchSetDevicePolicies(ips []string, enable bool, preserveMedia bool) (BatchPolicyResult, error) {
	targetMode := "bypass"
	if enable {
		targetMode = "proxy"
	}

	discovered := m.GetDevices()
	ipToMAC := make(map[string]string, len(discovered))
	for _, d := range discovered {
		if d.IP != "" && d.IP != "-" {
			if d.MAC != "" && d.MAC != "-" {
				ipToMAC[d.IP] = strings.ToUpper(strings.TrimSpace(d.MAC))
			}
		}
	}

	type targetEntry struct {
		ip  string
		mac string
	}
	targets := make([]targetEntry, 0, len(discovered))
	seen := make(map[string]bool)
	if len(ips) > 0 {
		for _, rawIP := range ips {
			ip := strings.TrimSpace(rawIP)
			if ip == "" || ip == "-" || seen[ip] {
				continue
			}
			seen[ip] = true
			targets = append(targets, targetEntry{ip: ip, mac: ipToMAC[ip]})
		}
	} else {
		for _, d := range discovered {
			ip := strings.TrimSpace(d.IP)
			if ip == "" || ip == "-" || seen[ip] {
				continue
			}
			seen[ip] = true
			mac := strings.ToUpper(strings.TrimSpace(d.MAC))
			if mac == "-" {
				mac = ""
			}
			targets = append(targets, targetEntry{ip: ip, mac: mac})
		}
	}

	var res BatchPolicyResult
	type rosSyncItem struct {
		ip    string
		alias string
	}
	rosItems := make([]rosSyncItem, 0, len(targets))

	m.mu.Lock()
	if m.store.Policies == nil {
		m.store.Policies = make(map[string]DevicePolicy)
	}
	for _, t := range targets {
		if preserveMedia {
			existingMode := ""
			if pol, ok := m.store.Policies[t.ip]; ok {
				existingMode = strings.ToLower(strings.TrimSpace(pol.Mode))
			} else if t.mac != "" {
				if pol, ok := m.store.Policies[t.mac]; ok {
					existingMode = strings.ToLower(strings.TrimSpace(pol.Mode))
				}
			}
			if existingMode == "media" {
				res.SkippedMedia++
				continue
			}
			if existingMode == "node" {
				res.SkippedLocked++
				continue
			}
		}
		pol := DevicePolicy{
			Mode:   targetMode,
			LastIP: t.ip,
		}
		m.store.Policies[t.ip] = pol
		if t.mac != "" {
			m.store.Policies[t.mac] = pol
		}
		res.Updated++
		res.AffectedIPs = append(res.AffectedIPs, t.ip)
		aliasName := ""
		if t.mac != "" {
			aliasName = m.store.Aliases[t.mac]
		}
		if aliasName == "" {
			aliasName = m.store.Aliases[t.ip]
		}
		rosItems = append(rosItems, rosSyncItem{ip: t.ip, alias: aliasName})
	}
	var saveErr error
	if res.Updated > 0 {
		saveErr = m.saveStoreLocked()
	}
	rosMgr := m.rosMgr
	m.mu.Unlock()

	if saveErr != nil {
		return res, saveErr
	}

	if rosMgr != nil {
		for _, item := range rosItems {
			_ = rosMgr.SetClientProxy(item.ip, enable, item.alias)
		}
	}
	return res, nil
}

// BatchSetDeviceProxy enables or disables proxy for all discovered devices atomically.
func (m *Manager) BatchSetDeviceProxy(enable bool) error {
	_, err := m.BatchSetDevicePolicies(nil, enable, false)
	return err
}

// GetPolicies returns all stored routing policies.
func (m *Manager) GetPolicies() map[string]DevicePolicy {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make(map[string]DevicePolicy)
	for k, v := range m.store.Policies {
		out[k] = v
	}
	return out
}

// GetDevices returns a comprehensive list of LAN devices discovered across all sources.
func (m *Manager) GetDevices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()

	deviceMap := make(map[string]*Device) // key: IP
	macToIP := make(map[string]string)

	now := time.Now().Unix()

	var rosProxiedClients map[string]bool
	if m.rosMgr != nil {
		if proxiedIPs, err := m.rosMgr.GetProxiedClients(); err == nil {
			rosProxiedClients = make(map[string]bool)
			for _, pIP := range proxiedIPs {
				rosProxiedClients[pIP] = true
			}
		}
	}

	// 1. Fetch from RouterOS DHCP server leases (richest info)
	if m.rosMgr != nil {
		if data, err := m.rosMgr.QueryROS("/ip/dhcp-server/lease"); err == nil {
			var leases []map[string]any
			if json.Unmarshal(data, &leases) == nil {
				for _, l := range leases {
					ip, _ := l["address"].(string)
					mac, _ := l["mac-address"].(string)
					host, _ := l["host-name"].(string)
					comment, _ := l["comment"].(string)
					status, _ := l["status"].(string)
					if ip == "" {
						continue
					}
					macUpper := strings.ToUpper(mac)
					d := &Device{
						IP:        ip,
						MAC:       macUpper,
						HostName:  host,
						Source:    "RouterOS DHCP",
						Online:    status == "bound",
						LastSeen:  now,
						Interface: "bridge",
					}
					if comment != "" {
						d.Name = comment
						d.IsCustom = true
					}
					deviceMap[ip] = d
					if macUpper != "" {
						macToIP[macUpper] = ip
					}
				}
			}
		}

		// 2. Fetch from RouterOS ARP table
		if data, err := m.rosMgr.QueryROS("/ip/arp"); err == nil {
			var arps []map[string]any
			if json.Unmarshal(data, &arps) == nil {
				for _, a := range arps {
					ip, _ := a["address"].(string)
					mac, _ := a["mac-address"].(string)
					comment, _ := a["comment"].(string)
					iface, _ := a["interface"].(string)
					if ip == "" {
						continue
					}
					macUpper := strings.ToUpper(mac)
					if existing, ok := deviceMap[ip]; ok {
						if existing.MAC == "" {
							existing.MAC = macUpper
						}
						if existing.Interface == "" {
							existing.Interface = iface
						}
						if existing.Name == "" && comment != "" {
							existing.Name = comment
							existing.IsCustom = true
						}
					} else if len(deviceMap) < maxDiscoveredHosts {
						d := &Device{
							IP:        ip,
							MAC:       macUpper,
							Interface: iface,
							Source:    "RouterOS ARP",
							Online:    true,
							LastSeen:  now,
						}
						if comment != "" {
							d.Name = comment
							d.IsCustom = true
						}
						deviceMap[ip] = d
						if macUpper != "" {
							macToIP[macUpper] = ip
						}
					}
				}
			}
		}
	}

	// 2b. Merge companion iKuai / OpenWrt LAN & cross-VLAN router clients (cached 20s, bounded <= 512)
	for _, hc := range m.getCachedHostRouterClients() {
		ip := strings.TrimSpace(hc.IP)
		if ip == "" {
			continue
		}
		macUpper := strings.ToUpper(strings.TrimSpace(hc.MAC))
		if existing, ok := deviceMap[ip]; ok {
			if existing.MAC == "" && macUpper != "" {
				existing.MAC = macUpper
			}
			if existing.HostName == "" && hc.HostName != "" {
				existing.HostName = hc.HostName
			}
			if existing.Interface == "" && hc.Interface != "" {
				existing.Interface = hc.Interface
			}
			existing.Online = existing.Online || hc.Online
		} else if len(deviceMap) < maxDiscoveredHosts {
			src := hc.Source
			if src == "" {
				src = "主路由拓扑"
			}
			deviceMap[ip] = &Device{
				IP:        ip,
				MAC:       macUpper,
				HostName:  strings.TrimSpace(hc.HostName),
				Interface: strings.TrimSpace(hc.Interface),
				Source:    src,
				Online:    hc.Online,
				LastSeen:  now,
			}
			if macUpper != "" {
				macToIP[macUpper] = ip
			}
		}
	}

	// 3. Read local Linux /proc/net/arp
	if f, err := os.Open("/proc/net/arp"); err == nil {
		defer f.Close()
		scanner := bufio.NewScanner(f)
		isHeader := true
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if isHeader {
				isHeader = false
				continue
			}
			parts := strings.Fields(line)
			if len(parts) >= 6 {
				ip := parts[0]
				macUpper := strings.ToUpper(parts[3])
				iface := parts[5]
				if macUpper == "00:00:00:00:00:00" || ip == "" {
					continue
				}
				if existing, ok := deviceMap[ip]; ok {
					if existing.MAC == "" {
						existing.MAC = macUpper
					}
					if existing.Interface == "" {
						existing.Interface = iface
					}
				} else {
					deviceMap[ip] = &Device{
						IP:        ip,
						MAC:       macUpper,
						Interface: iface,
						Source:    "Linux ARP",
						Online:    true,
						LastSeen:  now,
					}
					macToIP[macUpper] = ip
				}
			}
		}
	}

	// 4. Inject active connections client IPs from Clash
	req, err := http.NewRequest(http.MethodGet, m.clashURL+"/connections", nil)
	if err == nil {
		if resp, err := m.httpClient.Do(req); err == nil {
			var connData struct {
				Connections []struct {
					Metadata struct {
						SourceIP string `json:"sourceIP"`
					} `json:"metadata"`
				} `json:"connections"`
			}
			if json.NewDecoder(resp.Body).Decode(&connData) == nil {
				for _, c := range connData.Connections {
					srcIP := c.Metadata.SourceIP
					if srcIP != "" && srcIP != "127.0.0.1" && srcIP != "::1" &&
						!strings.HasPrefix(srcIP, "172.17.") &&
						!strings.HasPrefix(srcIP, "172.18.") &&
						!strings.HasPrefix(srcIP, "172.19.") &&
						!strings.HasPrefix(srcIP, "198.18.") &&
						!strings.HasPrefix(srcIP, "198.19.") {
						if existing, ok := deviceMap[srcIP]; ok {
							existing.Online = true
							existing.LastSeen = now
						} else {
							deviceMap[srcIP] = &Device{
								IP:       srcIP,
								Source:   "活跃链路",
								Online:   true,
								LastSeen: now,
							}
						}
					}
				}
			}
			netutil.DrainAndCloseBody(resp)
		}
	}

	localPrefix24 := ipv4Slash24Prefix(netenv.DetectHostTopology("", "").LocalIP)

	// 5. Apply user custom aliases from local store
	var result []Device
	for ip, d := range deviceMap {
		d.SubnetLabel = formatDeviceSubnetLabel(ip, d.Interface, localPrefix24)
		// Priority 1: Check alias by MAC (permanent and authoritative)
		if d.MAC != "" && d.MAC != "-" {
			if alias, ok := m.store.Aliases[d.MAC]; ok && alias != "" {
				d.Name = alias
				d.IsCustom = true
			}
		}
		// Priority 2: Check alias by IP only if MAC is unknown/missing
		if !d.IsCustom && (d.MAC == "" || d.MAC == "-") {
			if alias, ok := m.store.Aliases[ip]; ok && alias != "" {
				d.Name = alias
				d.IsCustom = true
			}
		}
		// Fallback name
		if d.Name == "" {
			if d.HostName != "" {
				d.Name = d.HostName
			} else {
				d.Name = d.IP
			}
		}

		// Populate routing policy
		if pol, ok := m.store.Policies[ip]; ok {
			d.Mode = pol.Mode
			d.BoundNode = pol.BoundNode
			d.SceneTag = pol.SceneTag
			d.IPv6s = append([]string(nil), pol.IPv6s...)
			d.BypassAdblock = pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office")
		} else if d.MAC != "" {
			if pol, ok := m.store.Policies[d.MAC]; ok {
				d.Mode = pol.Mode
				d.BoundNode = pol.BoundNode
				d.SceneTag = pol.SceneTag
				d.IPv6s = append([]string(nil), pol.IPv6s...)
				d.BypassAdblock = pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office")
			}
		}
		if d.Mode == "" {
			d.Mode = "rule"
		}

		// When RouterOS is connected, cubex-clients address list is authoritative for proxy state
		if rosProxiedClients != nil {
			if rosProxiedClients[d.IP] {
				d.IsProxied = true
				if d.Mode != "media" && d.Mode != "node" {
					d.Mode = "proxy"
				}
			} else {
				d.IsProxied = false
				d.Mode = "direct"
			}
		} else {
			d.IsProxied = isEffectiveProxied(d.Mode, d.BoundNode, d.BypassAdblock, m.whitelistMode)
		}
		d.IsMedia = (d.Mode == "media")

		result = append(result, *d)
	}

	// Also add any stored aliases/policies that might not be in ARP currently (offline devices)
	for key, alias := range m.store.Aliases {
		if strings.Contains(key, ":") { // MAC
			if _, exists := macToIP[key]; !exists {
				// Check if an offline device with the exact same alias was already added by IP
				merged := false
				for i := range result {
					if result[i].Name == alias && (result[i].MAC == "-" || result[i].MAC == "") {
						result[i].MAC = key
						merged = true
						break
					}
				}
				if !merged {
					dev := Device{
						IP:       "-",
						MAC:      key,
						Name:     alias,
						IsCustom: true,
						Source:   "已保存离线设备",
						Online:   false,
						LastSeen: 0,
						Mode:     "rule",
					}
					if pol, ok := m.store.Policies[key]; ok {
						dev.Mode = pol.Mode
						dev.BoundNode = pol.BoundNode
						dev.SceneTag = pol.SceneTag
						dev.IPv6s = append([]string(nil), pol.IPv6s...)
						dev.BypassAdblock = pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office")
						if dev.IP == "-" && pol.LastIP != "" && pol.LastIP != "-" {
							dev.IP = pol.LastIP
						}
					}
					dev.IsProxied = isEffectiveProxied(dev.Mode, dev.BoundNode, dev.BypassAdblock, m.whitelistMode)
					dev.IsMedia = (dev.Mode == "media")
					result = append(result, dev)
				}
			}
		} else if strings.Contains(key, ".") { // IP
			if _, exists := deviceMap[key]; !exists {
				// Check if an offline device with the exact same alias was already added by MAC
				merged := false
				for i := range result {
					if result[i].Name == alias && (result[i].IP == "-" || result[i].IP == "") {
						result[i].IP = key
						merged = true
						break
					}
				}
				if !merged {
					dev := Device{
						IP:       key,
						MAC:      "-",
						Name:     alias,
						IsCustom: true,
						Source:   "已保存离线设备",
						Online:   false,
						LastSeen: 0,
						Mode:     "rule",
					}
					if pol, ok := m.store.Policies[key]; ok {
						dev.Mode = pol.Mode
						dev.BoundNode = pol.BoundNode
						dev.SceneTag = pol.SceneTag
						dev.IPv6s = append([]string(nil), pol.IPv6s...)
						dev.BypassAdblock = pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office")
						if dev.IP == "-" && pol.LastIP != "" && pol.LastIP != "-" {
							dev.IP = pol.LastIP
						}
					}
					dev.IsProxied = isEffectiveProxied(dev.Mode, dev.BoundNode, dev.BypassAdblock, m.whitelistMode)
					dev.IsMedia = (dev.Mode == "media")
					result = append(result, dev)
				}
			}
		}
	}

	// Surface any explicitly persisted device policies that were not yet seen in ARP/leases
	if len(result) == 0 && len(m.store.Policies) > 0 {
		for ip, pol := range m.store.Policies {
			name := ip
			isCustom := false
			if alias, ok := m.store.Aliases[ip]; ok && alias != "" {
				name = alias
				isCustom = true
			}
			result = append(result, Device{
				IP:            ip,
				Name:          name,
				HostName:      name,
				Mode:          pol.Mode,
				BoundNode:     pol.BoundNode,
				IPv6s:         append([]string(nil), pol.IPv6s...),
				SceneTag:      pol.SceneTag,
				BypassAdblock: pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office"),
				Source:        "已保存策略",
				IsCustom:      isCustom,
				Online:        false,
				LastSeen:      now,
				IsProxied:     isEffectiveProxied(pol.Mode, pol.BoundNode, pol.BypassAdblock || strings.EqualFold(pol.SceneTag, "office"), m.whitelistMode),
				IsMedia:       pol.Mode == "media",
			})
		}
	}

	// Deterministic ordering prevents UI cards from jumping randomly across refreshes:
	// 1. Online first -> 2. Custom alias or non-default mode first -> 3. IPv4 numeric asc -> 4. MAC lexical -> 5. Name
	sortDevicesDeterministically(result)

	return result
}

func ipv4Slash24Prefix(ipStr string) string {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", v4[0], v4[1], v4[2])
}

func formatDeviceSubnetLabel(ipStr, iface, localPrefix24 string) string {
	devPrefix := ipv4Slash24Prefix(ipStr)
	ifaceClean := strings.TrimSpace(iface)
	isCrossSubnet := localPrefix24 != "" && devPrefix != "" && devPrefix != localPrefix24
	lowerIf := strings.ToLower(ifaceClean)
	hasVlanIf := strings.Contains(lowerIf, "vlan") || strings.Contains(lowerIf, ".")
	if isCrossSubnet {
		if ifaceClean != "" {
			return fmt.Sprintf("跨网段 %s.0/24 (%s)", devPrefix, ifaceClean)
		}
		return fmt.Sprintf("跨网段 %s.0/24", devPrefix)
	}
	if hasVlanIf {
		return "VLAN · " + ifaceClean
	}
	return ""
}

func isCustomOrNonDefaultMode(d Device) bool {
	if d.IsCustom {
		return true
	}
	mode := strings.ToLower(strings.TrimSpace(d.Mode))
	return mode == "media" || mode == "bypass" || mode == "direct" || mode == "node"
}

func ipv4OrderKey(ipStr string) (uint32, bool) {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return 0, false
	}
	v4 := ip.To4()
	if v4 == nil {
		return 0, false
	}
	return binary.BigEndian.Uint32(v4), true
}

func sortDevicesDeterministically(list []Device) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Online != b.Online {
			return a.Online
		}
		aPri := isCustomOrNonDefaultMode(a)
		bPri := isCustomOrNonDefaultMode(b)
		if aPri != bPri {
			return aPri
		}
		aIP, aHasIP := ipv4OrderKey(a.IP)
		bIP, bHasIP := ipv4OrderKey(b.IP)
		if aHasIP != bHasIP {
			return aHasIP
		}
		if aHasIP && aIP != bIP {
			return aIP < bIP
		}
		aMAC := strings.ToUpper(strings.TrimSpace(a.MAC))
		bMAC := strings.ToUpper(strings.TrimSpace(b.MAC))
		if aMAC != bMAC {
			return aMAC < bMAC
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
}
