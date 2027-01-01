package probe

import (
	"testing"
	"time"
)

func TestV1039_HysteresisDegradeAndRecover(t *testing.T) {
	te := NewTriangleEngine(0.40, 0.30, 0.30)
	te.RecordProbeOutcome("Node-A", true, 40)

	// 2 consecutive failures must NOT degrade yet
	te.RecordProbeOutcome("Node-A", false, 0)
	te.RecordProbeOutcome("Node-A", false, 0)
	if st := te.EvaluateCompositeScore("Node-A", nil, false); st.Degraded {
		t.Fatalf("expected not degraded after 2 failures, got %+v", st)
	}

	// 3rd consecutive failure triggers degraded flag and caps score
	te.RecordProbeOutcome("Node-A", false, 0)
	st := te.EvaluateCompositeScore("Node-A", nil, false)
	if !st.Degraded || st.TotalScore > 55.0 {
		t.Fatalf("expected degraded and capped score <= 55 after 3 failures, got %+v", st)
	}

	// 2 consecutive successes must NOT recover yet (hysteresis)
	te.RecordProbeOutcome("Node-A", true, 45)
	te.RecordProbeOutcome("Node-A", true, 45)
	if st = te.EvaluateCompositeScore("Node-A", nil, false); !st.Degraded {
		t.Fatalf("expected still degraded after only 2 successes, got %+v", st)
	}

	// 3rd consecutive success clears degraded flag
	te.RecordProbeOutcome("Node-A", true, 45)
	if st = te.EvaluateCompositeScore("Node-A", nil, false); st.Degraded {
		t.Fatalf("expected recovered after 3 consecutive successes, got %+v", st)
	}
}

func TestV1039_CompositeScoreWithCircuitBreaker(t *testing.T) {
	te := NewTriangleEngine(0.40, 0.30, 0.30)
	te.RecordProbeOutcome("Node-CB", true, 30)

	cb := NewPassiveCircuitBreaker(2, 5*time.Minute, nil, nil)
	cb.RecordFailure("Node-CB", "timeout")
	stClosed := te.EvaluateCompositeScore("Node-CB", cb, false)
	if stClosed.CircuitState != "closed" || stClosed.ConsecutiveFails != 1 {
		t.Fatalf("expected closed with 1 fail, got %+v", stClosed)
	}

	cb.RecordFailure("Node-CB", "timeout")
	stOpen := te.EvaluateCompositeScore("Node-CB", cb, true)
	if stOpen.CircuitState != "open" || !stOpen.Degraded || stOpen.TotalScore > 35.0 || !stOpen.ProtectedRef {
		t.Fatalf("expected open+degraded+score<=35+protected, got %+v", stOpen)
	}
}

func TestV1039_FilterDegradedCandidatesFloorAndProtection(t *testing.T) {
	candidates := []string{"n1", "n2", "n3", "relay"}

	// Case 1: relay is degraded but protected -> MUST remain; n1 degraded -> filtered; n2, n3 healthy
	eff, filt, fallbackAll := FilterDegradedCandidates(
		candidates,
		func(n string) bool { return n == "n1" || n == "relay" },
		func(n string) bool { return n == "relay" },
		2,
	)
	if fallbackAll || len(filt) != 1 || filt[0] != "n1" || len(eff) != 3 {
		t.Fatalf("unexpected filter result: eff=%v filt=%v fallback=%v", eff, filt, fallbackAll)
	}

	// Case 2: all degraded -> fallbackAll=true, never empty
	effAll, _, fb := FilterDegradedCandidates(
		candidates,
		func(string) bool { return true },
		nil,
		2,
	)
	if !fb || len(effAll) != len(candidates) {
		t.Fatalf("expected full fallback when all degraded: eff=%v fb=%v", effAll, fb)
	}

	// Case 3: only 1 healthy out of 4 with minFloor=2 -> restores 1 degraded to maintain floor=2
	effFloor, _, fbFloor := FilterDegradedCandidates(
		candidates,
		func(n string) bool { return n != "n1" },
		nil,
		2,
	)
	if fbFloor || len(effFloor) != 2 {
		t.Fatalf("expected minFloor=2 preserved, got eff=%v fb=%v", effFloor, fbFloor)
	}
}
