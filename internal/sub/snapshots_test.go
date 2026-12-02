package sub

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

func TestV1015_SnapshotStoreRollingCapAndDelete(t *testing.T) {
	dir := t.TempDir()
	store := NewSnapshotStore(dir)

	subMeta := schema.Subscription{
		ID:        "sub_test_1",
		Name:      "DemoSub",
		URL:       "https://sub.example.com/feed",
		UpdatedAt: time.Now(),
	}

	makeNodes := func(tag string, n int) []schema.ProxyNode {
		out := make([]schema.ProxyNode, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, schema.ProxyNode{
				Name:   fmt.Sprintf("%s-%d", tag, i+1),
				Type:   "vless",
				Server: fmt.Sprintf("%s-%d.example.com", tag, i+1),
				Port:   443,
				SubID:  subMeta.ID,
			})
		}
		return out
	}

	// Empty nodes should never create a snapshot
	if saved, err := store.SaveIfChanged(subMeta, nil, "empty"); err != nil || saved {
		t.Fatalf("expected empty nodes not saved, saved=%v err=%v", saved, err)
	}

	// Save 4 distinct revisions -> cap at MaxSnapshotsPerSub (3)
	n1 := makeNodes("v1", 2)
	if saved, err := store.SaveIfChanged(subMeta, n1, "rev1"); err != nil || !saved {
		t.Fatalf("rev1 save failed: saved=%v err=%v", saved, err)
	}
	// Duplicate digest must skip write
	if saved, err := store.SaveIfChanged(subMeta, n1, "rev1-dup"); err != nil || saved {
		t.Fatalf("duplicate digest should be skipped, saved=%v err=%v", saved, err)
	}

	time.Sleep(2 * time.Millisecond)
	if saved, err := store.SaveIfChanged(subMeta, makeNodes("v2", 3), "rev2"); err != nil || !saved {
		t.Fatalf("rev2 save failed: saved=%v err=%v", saved, err)
	}
	time.Sleep(2 * time.Millisecond)
	if saved, err := store.SaveIfChanged(subMeta, makeNodes("v3", 4), "rev3"); err != nil || !saved {
		t.Fatalf("rev3 save failed: saved=%v err=%v", saved, err)
	}
	time.Sleep(2 * time.Millisecond)
	if saved, err := store.SaveIfChanged(subMeta, makeNodes("v4", 5), "rev4"); err != nil || !saved {
		t.Fatalf("rev4 save failed: saved=%v err=%v", saved, err)
	}

	sums, err := store.ListSummaries(subMeta.ID)
	if err != nil {
		t.Fatalf("ListSummaries failed: %v", err)
	}
	if len(sums) != MaxSnapshotsPerSub {
		t.Fatalf("expected %d capped snapshots, got %d", MaxSnapshotsPerSub, len(sums))
	}
	if sums[0].Reason != "rev4" || sums[0].NodeCount != 5 || sums[2].Reason != "rev2" {
		t.Fatalf("unexpected rolling snapshot order: %+v", sums)
	}

	counts := store.ListAllCounts()
	if counts[subMeta.ID] != MaxSnapshotsPerSub {
		t.Fatalf("expected count=%d, got %+v", MaxSnapshotsPerSub, counts)
	}

	snap, err := store.GetSnapshot(subMeta.ID, sums[1].SnapshotID)
	if err != nil || snap.NodeCount != 4 || len(snap.Nodes) != 4 {
		t.Fatalf("GetSnapshot mismatch: snap=%+v err=%v", snap, err)
	}

	if err := store.DeleteSubSnapshots(subMeta.ID); err != nil {
		t.Fatalf("DeleteSubSnapshots failed: %v", err)
	}
	if sumsAfter, _ := store.ListSummaries(subMeta.ID); len(sumsAfter) != 0 {
		t.Fatalf("expected 0 snapshots after delete, got %d", len(sumsAfter))
	}
	if entries, _ := os.ReadDir(store.dir); len(entries) != 0 {
		t.Fatalf("expected 0 orphan snapshot files left on disk, got %d", len(entries))
	}
}
