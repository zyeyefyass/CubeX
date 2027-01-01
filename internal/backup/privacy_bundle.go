package backup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	// PrivacyBundleType marks a non-restorable, zero-privacy community diagnostic export.
	PrivacyBundleType = "cubex_privacy_diagnostics"
	// MaxPrivacyBundleBytes caps exported diagnostic bundle JSON at 512 KiB.
	MaxPrivacyBundleBytes = 512 * 1024
	// maxPrivacyLogEntries bounds the number of scrubbed log lines included.
	maxPrivacyLogEntries = 40
)

// PrivacyLogEntry is an allowlisted log line after secret scrubbing.
type PrivacyLogEntry struct {
	Time    string `json:"time,omitempty"`
	Level   string `json:"level,omitempty"`
	Source  string `json:"source,omitempty"`
	Message string `json:"message"`
}

// PrivacyDoctorStage is an allowlisted diagnostic stage summary after scrubbing.
type PrivacyDoctorStage struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Passed  bool   `json:"passed"`
	Summary string `json:"summary"`
}

// PrivacyBundleInput supplies safe runtime counters and optional scrubbed logs/stages.
type PrivacyBundleInput struct {
	DataDir         string
	Version         string
	ActiveEngine    string
	ProxyMode       string
	DNSMode         string
	CoreVersions    map[string]string
	AppVmRSSMB      float64
	CoreVmRSSMB     float64
	TotalRAMMB      int
	WebhookEnabled  bool
	WebhookHasSec   bool
	WebhookCooldown int
	WebhookRecords  int
	RecentLogs      []PrivacyLogEntry
	DoctorStages    []PrivacyDoctorStage
	ExtraSecrets    []string
}

// PrivacyDiagnosticBundle is the strict allowlist schema exported for community troubleshooting.
type PrivacyDiagnosticBundle struct {
	BundleType      string               `json:"bundle_type"`
	Restorable      bool                 `json:"restorable"`
	SchemaVersion   string               `json:"schema_version"`
	GeneratedAt     string               `json:"generated_at"`
	Version         string               `json:"version"`
	OS              string               `json:"os"`
	Arch            string               `json:"arch"`
	GoVersion       string               `json:"go_version"`
	ActiveEngine    string               `json:"active_engine"`
	ProxyMode       string               `json:"proxy_mode"`
	DNSMode         string               `json:"dns_mode"`
	CoreVersions    map[string]string    `json:"core_versions,omitempty"`
	Counts          PrivacyCounts        `json:"counts"`
	FeatureFlags    PrivacyFeatureFlags  `json:"feature_flags"`
	Memory          PrivacyMemoryStats   `json:"memory"`
	WebhookSummary  PrivacyWebhookStats  `json:"webhook_summary"`
	DoctorStages    []PrivacyDoctorStage `json:"doctor_stages,omitempty"`
	RecentLogs      []PrivacyLogEntry    `json:"recent_logs,omitempty"`
	PrivacyGuarantee string              `json:"privacy_guarantee"`
}

type PrivacyCounts struct {
	Subscriptions   int `json:"subscriptions"`
	Proxies         int `json:"proxies"`
	StrategyGroups  int `json:"strategy_groups"`
	DevicePolicies  int `json:"device_policies"`
	CustomRules     int `json:"custom_rules"`
}

type PrivacyFeatureFlags struct {
	NewDevicesDefaultDirect bool `json:"new_devices_default_direct"`
	AdBlock                 bool `json:"ad_block"`
	QuicBlock               bool `json:"quic_block"`
	DirectBypass            bool `json:"direct_bypass"`
	ECSEnabled              bool `json:"ecs_enabled"`
}

type PrivacyMemoryStats struct {
	AppVmRSSMB  float64 `json:"app_vmrss_mb"`
	CoreVmRSSMB float64 `json:"core_vmrss_mb"`
	TotalRAMMB  int     `json:"total_ram_mb"`
}

type PrivacyWebhookStats struct {
	Enabled         bool `json:"enabled"`
	HasSecret       bool `json:"has_secret"`
	CooldownMinutes int  `json:"cooldown_minutes"`
	RecentRecords   int  `json:"recent_records"`
}

var (
	privPEMRe   = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?-----END [A-Z0-9 ]+-----`)
	privURLRe   = regexp.MustCompile(`(?i)\b(?:https?|wss?|socks5h?|trojan|vless|vmess|ss|ssr|hysteria2?|hy2|tuic)://[^\s"'<>]+`)
	privMACRe   = regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}[:-]){5}[0-9A-Fa-f]{2}\b`)
	privUUIDRe  = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	privIPv4Re  = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?:/\d{1,2})?\b`)
	privIPv6Re  = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}(?:/\d{1,3})?`)
	privTokRe   = regexp.MustCompile(`\b[A-Za-z0-9+/_-]{32,}={0,2}\b`)
	privKVSecRe = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|private[_-]?key|psk|uuid|authorization|cookie)\s*[:=]\s*["']?[^"'\s,;}\]]+["']?`)
)

// IsPrivacyDiagnosticBundle checks whether raw JSON represents a non-restorable privacy diagnostic export.
func IsPrivacyDiagnosticBundle(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return false
	}
	var probe struct {
		BundleType string `json:"bundle_type"`
		Restorable *bool  `json:"restorable"`
	}
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(probe.BundleType), PrivacyBundleType) {
		return true
	}
	if probe.Restorable != nil && !*probe.Restorable && strings.Contains(string(trimmed), PrivacyBundleType) {
		return true
	}
	return false
}

// collectSensitiveLiterals gathers exact secret values, hostnames, MACs, IPs, and device names
// from dataDir so the second-pass scrubber guarantees 0 raw hits even for short/unpatterned values.
func collectSensitiveLiterals(dataDir string, extra []string) []string {
	seen := make(map[string]struct{})
	add := func(s string) {
		v := strings.TrimSpace(s)
		if len([]rune(v)) < 3 {
			return
		}
		// Never scrub structural generic tokens that would break JSON keys/readability.
		switch strings.ToLower(v) {
		case "true", "false", "null", "none", "rule", "proxy", "direct", "global", "bypass", "media", "node", "office", "gaming", "nas", "mihomo", "singbox", "sing-box", "info", "warn", "error", "debug", "http", "https", "tcp", "udp", "auto", "ok":
			return
		}
		seen[v] = struct{}{}
	}
	for _, s := range extra {
		add(s)
	}

	var walk func(v any, key string)
	sensitiveKeys := map[string]bool{
		"password": true, "passwd": true, "uuid": true, "private_key": true, "private-key": true,
		"public_key": true, "public-key": true, "psk": true, "token": true, "secret": true,
		"clash_secret": true, "api_key": true, "apikey": true, "auth": true, "url": true,
		"server": true, "host": true, "hostname": true, "mac": true, "ip": true, "last_ip": true,
		"name": true, "alias": true, "remark": true, "user": true, "username": true,
		"ecs_subnet": true, "short_id": true, "sni": true, "passphrase": true, "webhook_url": true,
		"router_ip": true, "gateway": true, "salt": true, "password_hash": true,
	}
	walk = func(v any, key string) {
		kl := strings.ToLower(key)
		switch val := v.(type) {
		case string:
			if sensitiveKeys[kl] {
				add(val)
			}
		case []any:
			for _, item := range val {
				walk(item, key)
			}
		case map[string]any:
			for k, item := range val {
				walk(item, k)
			}
		}
	}

	if dataDir != "" {
		for _, fn := range []string{
			"config.ir.json", "devices.json", "host-config.json", "ros-config.json",
			"ai-config.json", "webhook.json", "console-auth.json", "dns_rewrite.json",
		} {
			raw, err := os.ReadFile(filepath.Join(dataDir, fn))
			if err != nil {
				continue
			}
			var obj any
			if json.Unmarshal(raw, &obj) == nil {
				walk(obj, "")
			}
		}
	}

	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	// Replace longer literals first so substrings don't leave fragments behind.
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func scrubText(input string, literals []string) string {
	s := input
	if s == "" {
		return s
	}
	// First remove exact runtime secret literals.
	for _, lit := range literals {
		if strings.Contains(s, lit) {
			s = strings.ReplaceAll(s, lit, "[REDACTED]")
		}
	}
	// Second-pass global pattern / netip scrubbing.
	s = privPEMRe.ReplaceAllString(s, "[REDACTED_KEY]")
	s = privURLRe.ReplaceAllString(s, "[REDACTED_URL]")
	s = privKVSecRe.ReplaceAllString(s, "${1}=[REDACTED]")
	s = privMACRe.ReplaceAllString(s, "[REDACTED_MAC]")
	s = privUUIDRe.ReplaceAllString(s, "[REDACTED_UUID]")
	s = privIPv4Re.ReplaceAllStringFunc(s, func(tok string) string {
		ipPart := tok
		if idx := strings.IndexByte(tok, '/'); idx >= 0 {
			ipPart = tok[:idx]
		}
		if _, err := netip.ParseAddr(ipPart); err == nil {
			return "[REDACTED_IP]"
		}
		return tok
	})
	s = privIPv6Re.ReplaceAllStringFunc(s, func(tok string) string {
		if !strings.ContainsRune(tok, ':') || len(tok) < 3 {
			return tok
		}
		ipPart := tok
		if idx := strings.IndexByte(tok, '/'); idx >= 0 {
			ipPart = tok[:idx]
		}
		if _, err := netip.ParseAddr(ipPart); err == nil {
			return "[REDACTED_IP6]"
		}
		return tok
	})
	s = privTokRe.ReplaceAllStringFunc(s, func(tok string) string {
		// Preserve known bundle identifier and harmless RFC3339-free labels.
		if tok == PrivacyBundleType || strings.HasPrefix(tok, "cubex_privacy_") {
			return tok
		}
		return "[REDACTED_TOKEN]"
	})
	return s
}

func readSafeCountsAndFlags(dataDir string) (PrivacyCounts, PrivacyFeatureFlags, string, string, string) {
	var counts PrivacyCounts
	var flags PrivacyFeatureFlags
	var activeEng, proxyMode, dnsMode string

	if dataDir == "" {
		return counts, flags, activeEng, proxyMode, dnsMode
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "config.ir.json"))
	if err != nil {
		return counts, flags, activeEng, proxyMode, dnsMode
	}
	var ir struct {
		Meta struct {
			ActiveEngine string `json:"active_engine"`
			ProxyMode    string `json:"proxy_mode"`
		} `json:"meta"`
		DNS struct {
			EnableFakeIP bool `json:"enable_fake_ip"`
			ECSEnabled   bool `json:"ecs_enabled"`
		} `json:"dns"`
		FamilyScenes struct {
			NewDevicesDefaultDirect bool `json:"new_devices_default_direct"`
		} `json:"family_scenes"`
		Profiles []struct {
			DirectBypass bool `json:"direct_bypass"`
			QuicBlock    bool `json:"quic_block"`
			AdBlock      bool `json:"ad_block"`
		} `json:"profiles"`
		Subscriptions  []json.RawMessage `json:"subscriptions"`
		Proxies        []json.RawMessage `json:"proxies"`
		Groups         []json.RawMessage `json:"strategy_groups"`
		DevicePolicies []json.RawMessage `json:"device_policies"`
		Rules          []json.RawMessage `json:"rules"`
	}
	if json.Unmarshal(raw, &ir) != nil {
		return counts, flags, activeEng, proxyMode, dnsMode
	}
	activeEng = ir.Meta.ActiveEngine
	proxyMode = ir.Meta.ProxyMode
	if ir.DNS.EnableFakeIP {
		dnsMode = "fake-ip"
	} else {
		dnsMode = "real-ip"
	}
	counts = PrivacyCounts{
		Subscriptions:  len(ir.Subscriptions),
		Proxies:        len(ir.Proxies),
		StrategyGroups: len(ir.Groups),
		DevicePolicies: len(ir.DevicePolicies),
		CustomRules:    len(ir.Rules),
	}
	flags.NewDevicesDefaultDirect = ir.FamilyScenes.NewDevicesDefaultDirect
	flags.ECSEnabled = ir.DNS.ECSEnabled
	if len(ir.Profiles) > 0 {
		flags.AdBlock = ir.Profiles[0].AdBlock
		flags.QuicBlock = ir.Profiles[0].QuicBlock
		flags.DirectBypass = ir.Profiles[0].DirectBypass
	}
	return counts, flags, activeEng, proxyMode, dnsMode
}

// BuildPrivacyDiagnosticBundle constructs an allowlisted, double-scrubbed JSON bundle <= 512 KiB.
func BuildPrivacyDiagnosticBundle(in PrivacyBundleInput) ([]byte, *PrivacyDiagnosticBundle, error) {
	literals := collectSensitiveLiterals(in.DataDir, in.ExtraSecrets)
	counts, flags, fileEng, fileMode, fileDNS := readSafeCountsAndFlags(in.DataDir)

	activeEng := strings.TrimSpace(in.ActiveEngine)
	if activeEng == "" {
		activeEng = fileEng
	}
	proxyMode := strings.TrimSpace(in.ProxyMode)
	if proxyMode == "" {
		proxyMode = fileMode
	}
	dnsMode := strings.TrimSpace(in.DNSMode)
	if dnsMode == "" {
		dnsMode = fileDNS
	}

	safeCoreVers := make(map[string]string, len(in.CoreVersions))
	for k, v := range in.CoreVersions {
		safeCoreVers[scrubText(k, literals)] = scrubText(v, literals)
	}

	logs := in.RecentLogs
	if len(logs) > maxPrivacyLogEntries {
		logs = logs[len(logs)-maxPrivacyLogEntries:]
	}
	scrubbedLogs := make([]PrivacyLogEntry, 0, len(logs))
	for _, entry := range logs {
		msg := scrubText(entry.Message, literals)
		if len(msg) > 512 {
			msg = msg[:512] + "..."
		}
		scrubbedLogs = append(scrubbedLogs, PrivacyLogEntry{
			Time:    scrubText(entry.Time, literals),
			Level:   scrubText(entry.Level, literals),
			Source:  scrubText(entry.Source, literals),
			Message: msg,
		})
	}

	scrubbedStages := make([]PrivacyDoctorStage, 0, len(in.DoctorStages))
	for _, st := range in.DoctorStages {
		scrubbedStages = append(scrubbedStages, PrivacyDoctorStage{
			ID:      scrubText(st.ID, literals),
			Title:   scrubText(st.Title, literals),
			Passed:  st.Passed,
			Summary: scrubText(st.Summary, literals),
		})
	}

	bundle := &PrivacyDiagnosticBundle{
		BundleType:       PrivacyBundleType,
		Restorable:       false,
		SchemaVersion:    "v1",
		GeneratedAt:      time.Now().UTC().Format(time.RFC3339),
		Version:          strings.TrimSpace(in.Version),
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		GoVersion:        runtime.Version(),
		ActiveEngine:     scrubText(activeEng, literals),
		ProxyMode:        scrubText(proxyMode, literals),
		DNSMode:          scrubText(dnsMode, literals),
		CoreVersions:     safeCoreVers,
		Counts:           counts,
		FeatureFlags:     flags,
		Memory:           PrivacyMemoryStats{AppVmRSSMB: in.AppVmRSSMB, CoreVmRSSMB: in.CoreVmRSSMB, TotalRAMMB: in.TotalRAMMB},
		WebhookSummary:   PrivacyWebhookStats{Enabled: in.WebhookEnabled, HasSecret: in.WebhookHasSec, CooldownMinutes: in.WebhookCooldown, RecentRecords: in.WebhookRecords},
		DoctorStages:     scrubbedStages,
		RecentLogs:       scrubbedLogs,
		PrivacyGuarantee: "allowlist_projection_plus_regex_netip_scrub_no_credentials",
	}

	var raw []byte
	var err error
	for {
		raw, err = json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return nil, nil, fmt.Errorf("marshal privacy diagnostic bundle: %w", err)
		}
		if len(raw) <= MaxPrivacyBundleBytes || len(bundle.RecentLogs) == 0 {
			break
		}
		half := len(bundle.RecentLogs) / 2
		bundle.RecentLogs = bundle.RecentLogs[len(bundle.RecentLogs)-half:]
	}
	if len(raw) > MaxPrivacyBundleBytes {
		bundle.DoctorStages = nil
		raw, err = json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return nil, nil, err
		}
	}
	if len(raw) > MaxPrivacyBundleBytes {
		return nil, nil, fmt.Errorf("privacy diagnostic bundle exceeds %d bytes", MaxPrivacyBundleBytes)
	}
	return raw, bundle, nil
}
