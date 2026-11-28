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
