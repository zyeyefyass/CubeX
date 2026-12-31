package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1037_WhitelistToggleReversibleNoDirtyBypassAndGetDevicesHonest(t *testing.T) {
	dir := t.TempDir()
	layout := config.ResolveStorageLayout(dir)
	_ = os.MkdirAll(layout.DataDir, 0755)
	_ = os.MkdirAll(layout.EtcDir, 0755)

	devMgr := device.NewManager(dir, nil, "http://127.0.0.1:1")
	_ = devMgr.SetAlias("192.0.2.10", "00:1A:2B:00:00:10", "Main-PC")
	_ = devMgr.SetDeviceMode("192.0.2.10", "00:1A:2B:00:00:10", "proxy")
	devMgr.SetHostClientFetcher(func() []device.HostRouterDevice {
		return []device.HostRouterDevice{
			{IP: "192.0.2.10", MAC: "00:1A:2B:00:00:10", HostName: "Main-PC", Online: true},
			{IP: "192.0.2.20", MAC: "00:1A:2B:00:00:20", HostName: "Guest-Phone", Online: true},
		}
	})

	ir := schema.NewDefaultIR()
	srv := &Server{
		workDir:   dir,
		devMgr:    devMgr,
		engMgr:    engine.NewManager(dir, ir),
		logBuffer: NewRingLogBuffer(32),
	}

	// Enable whitelist mode
	ir.FamilyScenes = &schema.FamilyScenesConfig{NewDevicesDefaultDirect: true}
	srv.syncDevicePoliciesToIR(ir)

	// Must NOT pollute devMgr store with bypass for Guest-Phone
	pols := devMgr.GetPolicies()
	if _, exists := pols["192.0.2.20"]; exists {
		t.Fatalf("whitelist sync must not auto-write bypass for unknown IP")
	}
	if _, exists := pols["00:1A:2B:00:00:20"]; exists {
		t.Fatalf("whitelist sync must not auto-write bypass for unknown MAC")
	}
	if pols["00:1A:2B:00:00:10"].Mode != "proxy" {
		t.Fatalf("existing proxy device policy must be preserved, got %q", pols["00:1A:2B:00:00:10"].Mode)
	}

	// GetDevices() must honestly report Guest-Phone IsProxied=false under whitelist mode
	devs := devMgr.GetDevices()
	var foundPC, foundGuest bool
	for _, d := range devs {
		if d.IP == "192.0.2.10" {
			foundPC = true
			if !d.IsProxied {
				t.Fatalf("whitelisted PC must report IsProxied=true")
			}
		}
		if d.IP == "192.0.2.20" {
			foundGuest = true
			if d.IsProxied {
				t.Fatalf("unlisted Guest-Phone must report IsProxied=false in whitelist mode")
			}
		}
	}
	if !foundPC || !foundGuest {
		t.Fatalf("expected both devices in GetDevices(), foundPC=%v foundGuest=%v", foundPC, foundGuest)
	}

	// Toggle back to blacklist mode -> Guest-Phone cleanly reverts to IsProxied=true
	ir.FamilyScenes.NewDevicesDefaultDirect = false
	srv.syncDevicePoliciesToIR(ir)
	for _, d := range devMgr.GetDevices() {
		if d.IP == "192.0.2.20" && !d.IsProxied {
			t.Fatalf("reverting to blacklist must restore Guest-Phone IsProxied=true")
		}
	}
}

func TestV1037_WhitelistMACDrift30sDebounce(t *testing.T) {
	dir := t.TempDir()
	devMgr := device.NewManager(dir, nil, "http://127.0.0.1:1")
	devMgr.SetWhitelistMode(true)
	_ = devMgr.SetDeviceMode("192.0.2.10", "AA:BB:CC:DD:EE:10", "proxy")
	_ = devMgr.SetDeviceMode("192.0.2.20", "AA:BB:CC:DD:EE:20", "bypass")

	t0 := time.Now()
	// Empty / "-" IP ignored
	if changed, _ := devMgr.DetectWhitelistMACDrift([]device.Device{{MAC: "AA:BB:CC:DD:EE:10", IP: "-"}}, t0); changed {
		t.Fatalf("must ignore placeholder '-' IP")
	}
	// Bypass device drift ignored
	if changed, _ := devMgr.DetectWhitelistMACDrift([]device.Device{{MAC: "AA:BB:CC:DD:EE:20", IP: "192.0.2.22"}}, t0); changed {
		t.Fatalf("must ignore non-whitelisted bypass device drift")
	}
	// Whitelisted MAC drift triggers refresh
	if changed, detail := devMgr.DetectWhitelistMACDrift([]device.Device{{MAC: "AA:BB:CC:DD:EE:10", IP: "192.0.2.15"}}, t0); !changed || detail == "" {
		t.Fatalf("expected whitelisted MAC drift detection")
	}
	// Second drift within 30s debounced
	if changed, _ := devMgr.DetectWhitelistMACDrift([]device.Device{{MAC: "AA:BB:CC:DD:EE:10", IP: "192.0.2.16"}}, t0.Add(10*time.Second)); changed {
		t.Fatalf("expected drift reload within 30s to be debounced")
	}
	// After 30s triggers again
	if changed, _ := devMgr.DetectWhitelistMACDrift([]device.Device{{MAC: "AA:BB:CC:DD:EE:10", IP: "192.0.2.16"}}, t0.Add(35*time.Second)); !changed {
		t.Fatalf("expected drift reload after 30s cooldown")
	}
}

func TestV1037_TraceAndSessionWhitelistAttribution(t *testing.T) {
	dir := t.TempDir()
	ir := schema.NewDefaultIR()
	ir.FamilyScenes = &schema.FamilyScenesConfig{NewDevicesDefaultDirect: true}
	ir.DevicePolicies = []schema.DevicePolicy{{IP: "192.0.2.10", Mode: "proxy"}}
	srv := &Server{
		workDir:   dir,
		engMgr:    engine.NewManager(dir, ir),
		logBuffer: NewRingLogBuffer(32),
	}

	// Non-whitelisted source IP -> whitelist_default_direct
	body, _ := json.Marshal(map[string]string{"target": "api.github.com", "source_ip": "192.0.2.99"})
	rec := httptest.NewRecorder()
	srv.handleRulesTrace(rec, httptest.NewRequest(http.MethodPost, "/api/v1/rules/trace", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("trace status=%d", rec.Code)
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["match_source"] != "whitelist_default_direct" || out["outbound"] != "DIRECT" {
		t.Fatalf("expected whitelist_default_direct/DIRECT, got %v/%v", out["match_source"], out["outbound"])
	}

	// Whitelisted source IP -> proceeds to core_ruleset
	body2, _ := json.Marshal(map[string]string{"target": "api.github.com", "source_ip": "192.0.2.10"})
	rec2 := httptest.NewRecorder()
	srv.handleRulesTrace(rec2, httptest.NewRequest(http.MethodPost, "/api/v1/rules/trace", bytes.NewReader(body2)))
	var out2 map[string]any
	_ = json.Unmarshal(rec2.Body.Bytes(), &out2)
	if out2["match_source"] == "whitelist_default_direct" {
		t.Fatalf("whitelisted IP must not be marked whitelist_default_direct")
	}

	// Empty whitelist -> even without source_ip returns whitelist_default_direct
	ir.DevicePolicies = nil
	body3, _ := json.Marshal(map[string]string{"target": "api.github.com"})
	rec3 := httptest.NewRecorder()
	srv.handleRulesTrace(rec3, httptest.NewRequest(http.MethodPost, "/api/v1/rules/trace", bytes.NewReader(body3)))
	var out3 map[string]any
	_ = json.Unmarshal(rec3.Body.Bytes(), &out3)
	if out3["match_source"] != "whitelist_default_direct" || out3["dns_mode"] != "real-ip" {
		t.Fatalf("empty whitelist trace got %v/%v", out3["match_source"], out3["dns_mode"])
	}

	// Session trace annotation
	sess := &activeTraceSession{
		active:      true,
		seenConnIDs: make(map[string]struct{}),
		domains:     make(map[string]*sessionDomainEntry),
	}
	srv.recordSessionSnapshot(sess, []engineConnItem{
		{ID: "c1", SrcIP: "192.0.2.99", Host: "example.org", TopGroup: "DIRECT", LeafNode: "DIRECT"},
	})
	entry := sess.domains["example.org"]
	if entry == nil || !entry.WhitelistDirect || entry.Attribution == "" {
		t.Fatalf("expected session trace whitelist_direct annotation, got %+v", entry)
	}
}
