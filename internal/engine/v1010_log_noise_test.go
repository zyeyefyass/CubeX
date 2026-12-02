package engine

import (
	"strings"
	"testing"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1010_StreamLogPipeDemotesHealthCheckAndDeduplicatesBurst(t *testing.T) {
	mgr := &Manager{workDir: t.TempDir()}
	type logItem struct {
		level, module, msg string
	}
	var got []logItem
	mgr.SetLogCallback(func(level, module, msg string) {
		got = append(got, logItem{level, module, msg})
	})

	lines := make([]string, 0, 20)
	for i := 0; i < 16; i++ {
		lines = append(lines, `time="2026-12-02T09:23:23Z" level=warning msg="because 台湾自动 failed multiple times, activate health check"`)
	}
	lines = append(lines,
		`time="2026-12-02T09:25:33Z" level=warning msg="[TCP] dial Google (match RuleSet/google_mrs) 192.168.1.10:51935 --> lh3.google.com:443 error: node.example.com:31015 connect error: dial tcp 18.136.86.89:31015: i/o timeout"`,
		`time="2026-12-02T09:25:34Z" level=warning msg="[DNS] dial tcp 1.1.1.1:443: i/o timeout"`,
	)

	mgr.streamLogPipe(schema.EngineMihomo, "stderr", strings.NewReader(strings.Join(lines, "\n")+"\n"))

	if len(got) != 3 {
		t.Fatalf("expected 3 deduplicated logs (1 health-check WARN, 1 node dial timeout WARN, 1 real DNS ERROR), got %d: %+v", len(got), got)
	}
	if got[0].level != "WARN" || !strings.Contains(got[0].msg, "activate health check") {
		t.Fatalf("expected health check trigger demoted to WARN, got %+v", got[0])
	}
	if got[1].level != "WARN" || !strings.Contains(got[1].msg, "lh3.google.com") {
		t.Fatalf("expected routine proxy node dial i/o timeout demoted to WARN, got %+v", got[1])
	}
	if got[2].level != "ERROR" || !strings.Contains(got[2].msg, "[DNS]") {
		t.Fatalf("expected genuine DNS timeout preserved as ERROR, got %+v", got[2])
	}
}
