package diagnostics

import (
	"context"
	"strings"
	"testing"
)

func TestRunDoctorCardWithWorkDirAndGenerateCard(t *testing.T) {
	dir := t.TempDir()
	rep := RunDoctorCardWithWorkDir(context.Background(), "", 2026, "198.18.0.0/15", dir)
	if rep == nil {
		t.Fatal("expected non-nil DoctorCardReport")
	}
	if len(rep.Checks) == 0 {
		t.Fatal("expected diagnostic checks to be populated")
	}
	card := rep.GenerateDesensitizedCard("v9.995", "sing-box")
	if !strings.Contains(card, "Doctor Diagnostic Card") || !strings.Contains(card, "v9.995") {
		t.Fatalf("unexpected diagnostic card output: %s", card)
	}
}

func TestDoctorPersistSingleStoreAndDesensitize(t *testing.T) {
	storeDir := t.TempDir()
	mountInfo := "36 25 8:1 / " + strings.ReplaceAll(storeDir, "\\", "/") + " rw,relatime - ext4 /dev/sda1 rw\n"
	st := checkPersistMountWithStore(storeDir, storeDir+"/etc", storeDir+"/data", mountInfo, true)
	if !st.Passed {
		t.Fatalf("expected single-store mountpoint to pass persist_mount check, got %+v", st)
	}

	rep := &DoctorCardReport{
		DetectedArch: "amd64",
		CubeXHostIP:  "192.168.50.88",
		ControlPort:  2026,
		FakeIPSubnet: "198.18.0.0/15",
		Checks: []CheckItemStatus{
			{
				ID:     "sub_test",
				Title:  "测试脱敏",
				Passed: true,
				Detail: "nameserver 192.168.50.1 sub=https://example.com/sub?token=secret123",
			},
		},
	}
	md := rep.GenerateDesensitizedCard("v10.0", "sing-box")
	if strings.Contains(md, "192.168.50.88") || strings.Contains(md, "192.168.50.1") || strings.Contains(md, "secret123") {
		t.Fatalf("desensitized card leaked private IP or subscription token: %s", md)
	}
}
