package probe

import (
	"testing"
	"time"
)

func TestV1011_HandshakeParserFiltersQUICAndExtractsBothCores(t *testing.T) {
	// 1. Mihomo TCP handshake timeout
	node, host, kind, ok := ParseCoreHandshakeFailure("mihomo", `[TCP] dial 国际出口(HK-BGP-01) api.github.com:443 error: dial tcp 1.2.3.4:443: i/o timeout`)
	if !ok || node != "HK-BGP-01" || host != "api.github.com" || kind == "" {
		t.Fatalf("failed to parse mihomo tcp failure: ok=%v node=%q host=%q kind=%q", ok, node, host, kind)
	}

	// 2. sing-box outbound handshake timeout
	node2, host2, kind2, ok2 := ParseCoreHandshakeFailure("singbox", `ERROR outbound/vless[JP-Tokyo-02]: connection to www.google.com:443 failed: tls handshake timeout`)
	if !ok2 || node2 != "JP-Tokyo-02" || host2 != "www.google.com" || kind2 == "" {
		t.Fatalf("failed to parse singbox tcp failure: ok=%v node=%q host=%q kind=%q", ok2, node2, host2, kind2)
	}

	// 3. Routine UDP:443 QUIC probes MUST be ignored (anti-false-positive rule #3)
	quicLines := []string{
		`[UDP] dial 国际出口(HK-BGP-01) www.youtube.com:443 error: i/o timeout`,
		`WARN outbound/vless[JP-Tokyo-02]: quic connection to youtube.com:443: i/o timeout`,
		`[TCP] dial DIRECT www.baidu.com:443 error: i/o timeout`,
		`WARN activate health check for HK-BGP-01: context deadline exceeded`,
	}
	for _, l := range quicLines {
		if n, h, _, hit := ParseCoreHandshakeFailure("mihomo", l); hit {
			t.Fatalf("expected line to be ignored, got hit node=%q host=%q line=%q", n, h, l)
		}
	}
}

func TestV1011_PassiveBreakerWindowDistinctTargetsBackoffAndStormGate(t *testing.T) {
	cb := NewPassiveCircuitBreaker(5, 5*time.Minute, nil, nil)
	localAlive := true
	cb.SetLocalConnectivityCheck(func() bool { return localAlive })

	// 1. Single failing target website (6 fails on same host) MUST NOT trip healthy node
	for i := 0; i < 6; i++ {
		if tripped, _ := cb.RecordHandshakeFailure("HK-01", "broken-site.example", "握手超时"); tripped {
			t.Fatal("single bad target host must not trip circuit breaker")
		}
	}

	// 2. Local broadband outage MUST suppress trip even across multiple hosts
	localAlive = false
	for i := 0; i < 4; i++ {
		if tripped, _ := cb.RecordHandshakeFailure("HK-02", "host-a.example", "握手超时"); tripped {
			t.Fatal("WAN outage must suppress trip")
		}
		if tripped, _ := cb.RecordHandshakeFailure("HK-02", "host-b.example", "握手超时"); tripped {
			t.Fatal("WAN outage must suppress trip")
		}
	}
	localAlive = true

	// 3. >= 4 failures across >= 2 distinct hosts within 6s triggers 60s -> 180s -> 600s -> 1800s ladder
	wantBackoffs := []time.Duration{60 * time.Second, 180 * time.Second, 600 * time.Second, 1800 * time.Second}
	for step, want := range wantBackoffs {
		// Clear global storm gate between ladder assertions
		cb.stormCooldownUntil.Store(0)
		cb.globalTripCount = 0

		tr := cb.getOrCreateTracker("SG-01")
		tr.State.Store(int32(StateClosed))
		tr.QuarantineUntil.Store(0)

		var tripped bool
		var got time.Duration
		for i := 0; i < 4; i++ {
			host := "a.example.com"
			if i%2 == 1 {
				host = "b.example.com"
			}
			tripped, got = cb.RecordHandshakeFailure("SG-01", host, "握手超时")
		}
		if !tripped || got != want {
			t.Fatalf("step %d: expected tripped=true backoff=%v, got tripped=%v backoff=%v", step, want, tripped, got)
		}
	}

	// 4. Global 30s anti-ping-pong storm gate: 3 emergency trips within 30s activates 30s storm cooldown
	cbStorm := NewPassiveCircuitBreaker(5, 5*time.Minute, nil, nil)
	cbStorm.SetLocalConnectivityCheck(func() bool { return true })
	for _, n := range []string{"N1", "N2", "N3"} {
		for i := 0; i < 4; i++ {
			h := "x.test"
			if i%2 == 1 {
				h = "y.test"
			}
			cbStorm.RecordHandshakeFailure(n, h, "握手超时")
		}
	}
	if !cbStorm.IsInStormCooldown() {
		t.Fatal("expected 30s storm cooldown after 3 emergency trips in 30s")
	}
	for i := 0; i < 5; i++ {
		h := "x.test"
		if i%2 == 1 {
			h = "y.test"
		}
		if tripped, _ := cbStorm.RecordHandshakeFailure("N4", h, "握手超时"); tripped {
			t.Fatal("expected storm cooldown to block further trips")
		}
	}
}
