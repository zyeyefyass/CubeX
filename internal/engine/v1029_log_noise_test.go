package engine

import "testing"

func TestV1029_ClassifyEngineLogLineNoiseReduction(t *testing.T) {
	// 1. sing-box urltest dead-node probe timeout MUST downgrade to WARN (never spam ERROR)
	lvl, isURLTest, _, drop := ClassifyEngineLogLine(
		`outbound/urltest[tw 自动]: failed to create session: dial tcp 198.51.100.10:55005: i/o timeout`,
		false,
	)
	if drop || !isURLTest || lvl != "WARN" {
		t.Fatalf("expected urltest timeout to classify as WARN noise, got lvl=%q isURLTest=%v drop=%v", lvl, isURLTest, drop)
	}

	// 2. Cold boot 12s window transient UDP 53 timeout downgrades to WARN with boot transition tag
	lvlBoot, _, isBoot, dropBoot := ClassifyEngineLogLine(
		`[tcp] dial mihomo --> 1.1.1.1:443 error: failed to create session: dns resolve failed: all dns requests failed, first error: read udp 192.0.2.10:35471->119.29.29.29:53: i/o timeout`,
		true,
	)
	if dropBoot || !isBoot || lvlBoot != "WARN" {
		t.Fatalf("expected boot-window DNS timeout to classify as WARN boot transition, got lvl=%q isBoot=%v drop=%v", lvlBoot, isBoot, dropBoot)
	}

	// 3. Persistent DNS all-failed outside boot window stays ERROR so real outage is never masked
	lvlReal, _, isBoot2, _ := ClassifyEngineLogLine(
		`[tcp] dial mihomo --> 1.1.1.1:443 error: failed to create session: dns resolve failed: all dns requests failed, first error: read udp 192.0.2.10:35471->119.29.29.29:53: i/o timeout`,
		false,
	)
	if isBoot2 || lvlReal != "ERROR" {
		t.Fatalf("expected sustained DNS total failure outside boot window to stay ERROR, got lvl=%q isBoot=%v", lvlReal, isBoot2)
	}
}
