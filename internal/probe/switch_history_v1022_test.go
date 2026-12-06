package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestV1022_SwitchHistoryRingAndPlainReasons(t *testing.T) {
	ring := NewSwitchHistoryRing(64)
	for i := 1; i <= 70; i++ {
		ring.Record(SwitchEvent{
			Timestamp: time.Now().Add(time.Duration(i) * time.Second),
			Group:     "⚡ 自动优选",
			FromNode:  fmt.Sprintf("Node-A-%02d", i),
			ToNode:    fmt.Sprintf("Node-B-%02d", i),
			Reason:    fmt.Sprintf("fast-failover: active node Node-A-%02d consecutive_fails=3, switch to Node-B-%02d (eff=45ms)", i, i),
			Emergency: true,
		})
	}

	if ring.Count() != 64 {
		t.Fatalf("expected fixed ring capacity 64, got %d", ring.Count())
	}

	list := ring.ListNewestFirst(5)
	if len(list) != 5 {
		t.Fatalf("expected 5 newest records, got %d", len(list))
	}
	if list[0].ToNode != "Node-B-70" || list[4].ToNode != "Node-B-66" {
		t.Fatalf("expected newest-first order Node-B-70..Node-B-66, got first=%s last=%s", list[0].ToNode, list[4].ToNode)
	}
	if strings.Contains(strings.ToLower(list[0].Reason), "consecutive_fails") || strings.Contains(strings.ToLower(list[0].Reason), "fast-failover") {
		t.Fatalf("expected plain Chinese switch reason without raw jargon, got: %s", list[0].Reason)
	}
	if !strings.Contains(list[0].Reason, "多次") {
		t.Fatalf("expected readable Chinese explanation, got: %s", list[0].Reason)
	}
}
