package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/compiler"
	"github.com/zyeyefyass/CubeX/internal/config"
	"github.com/zyeyefyass/CubeX/internal/device"
	"github.com/zyeyefyass/CubeX/internal/engine"
	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1010_DeviceVerifyInspectsBothMihomoAndSingboxMediaRules(t *testing.T) {
	dir := t.TempDir()
	layout := config.ResolveStorageLayout(dir)
	_ = os.MkdirAll(layout.EtcDir, 0755)
	_ = os.MkdirAll(layout.DataDir, 0755)

	ir := schema.NewDefaultIR()
	ir.Proxies = []schema.ProxyNode{
		{Name: "SG-Node", Type: "trojan", Server: "sg.example.net", Port: 443, Password: "pw"},
	}
	schema.SyncAllStrategyGroups(ir)
	ir.DevicePolicies = []schema.DevicePolicy{{IP: "192.168.60.50", Mode: "media"}}

	mhBytes, err := compiler.BuildMihomo(ir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(layout.EtcDir, "config.yaml"), mhBytes, 0644)

	sbBytes, err := compiler.BuildSingBox(ir)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(layout.EtcDir, "config.json"), sbBytes, 0644)

	devMgr := device.NewManager(dir, nil, "http://127.0.0.1:1")
	_ = devMgr.SetDeviceMode("192.168.60.50", "AA:BB:CC:DD:EE:01", "media")

	engMgr := engine.NewManager(dir, ir)
	srv := &Server{
		workDir:   dir,
		devMgr:    devMgr,
		engMgr:    engMgr,
		logBuffer: NewRingLogBuffer(32),
	}

	// Verify Mihomo active config inspection
	req := httptest.NewRequest(http.MethodGet, "/api/v1/devices/verify?ip=192.168.60.50", nil)
	rec := httptest.NewRecorder()
	srv.handleDeviceVerify(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var mhRep deviceVerifyReport
	if err := json.Unmarshal(rec.Body.Bytes(), &mhRep); err != nil {
		t.Fatal(err)
	}
	if !mhRep.OK || mhRep.MediaAccelRuleCount < 10 || !mhRep.DirectFallbackFound {
		t.Fatalf("expected valid Mihomo media verify report, got %+v", mhRep)
	}

	// Verify sing-box inspection helper directly
	var sbRep deviceVerifyReport
	srv.inspectSingboxDeviceRules(sbBytes, "192.168.60.50/32", &sbRep)
	if sbRep.MediaAccelRuleCount != 2 || !sbRep.DirectFallbackFound {
		t.Fatalf("expected 2 split sing-box media accel rules (keyword + suffix) + 1 direct fallback, got %+v", sbRep)
	}
}

func TestV1010_FamilyScenesSchemeAConservativeIoTAndNewDevicesDirect(t *testing.T) {
	dir := t.TempDir()
	layout := config.ResolveStorageLayout(dir)
	_ = os.MkdirAll(layout.DataDir, 0755)
	_ = os.MkdirAll(layout.EtcDir, 0755)

	devMgr := device.NewManager(dir, nil, "http://127.0.0.1:1")
	// Pre-populate 1 PC (proxy), 1 IoT camera (proxy), 1 NAS (proxy)
	_ = devMgr.SetAlias("192.168.60.10", "00:1A:2B:00:00:10", "My-MacBook")
	_ = devMgr.SetDeviceMode("192.168.60.10", "00:1A:2B:00:00:10", "proxy")
	_ = devMgr.SetAlias("192.168.60.20", "64:90:C1:00:00:20", "客厅摄像头")
	_ = devMgr.SetDeviceMode("192.168.60.20", "64:90:C1:00:00:20", "proxy")
	_ = devMgr.SetAlias("192.168.60.30", "00:11:32:00:00:30", "飞牛NAS")
	_ = devMgr.SetDeviceMode("192.168.60.30", "00:11:32:00:00:30", "proxy")

	ir := schema.NewDefaultIR()
	srv := &Server{
		workDir:     dir,
		devMgr:      devMgr,
		engMgr:      engine.NewManager(dir, ir),
		iotGuardMgr: device.NewIoTBehaviorGuard(layout.DataDir),
		logBuffer:   NewRingLogBuffer(32),
	}

	payload, _ := json.Marshal(schema.FamilyScenesConfig{
		IoTDirectUmbrella:       true,
		NewDevicesDefaultDirect: true,
		NASMediaPTGuard:         true,
		GamingLowLatency:        true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/profile/family-scenes", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	srv.handleFamilyScenes(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	policies := devMgr.GetPolicies()
	// Scheme A: PC remains proxy, IoT camera switched to bypass, NAS switched to media
	if policies["192.168.60.10"].Mode != "proxy" {
		t.Fatalf("Scheme A violation: PC mode changed from proxy to %q", policies["192.168.60.10"].Mode)
	}
	if policies["192.168.60.20"].Mode != "bypass" {
		t.Fatalf("expected IoT camera switched to bypass, got %q", policies["192.168.60.20"].Mode)
	}
	if policies["192.168.60.30"].Mode != "media" {
		t.Fatalf("expected NAS switched to media, got %q", policies["192.168.60.30"].Mode)
	}
}
