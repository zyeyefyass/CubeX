package sub

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/zyeyefyass/CubeX/internal/schema"
)

// MaxSnapshotsPerSub caps per-subscription rolling snapshots to guard flash and RAM on 256MB devices.
const MaxSnapshotsPerSub = 3

// SnapshotSummary describes a saved pre-update revision of one subscription without node payloads.
type SnapshotSummary struct {
	SnapshotID  string `json:"snapshot_id"`
	SavedAt     string `json:"saved_at"`
	SavedAtUnix int64  `json:"saved_at_unix"`
	NodeCount   int    `json:"node_count"`
	Reason      string `json:"reason"`
}

// SubSnapshot stores a complete recoverable revision for a single subscription.
type SubSnapshot struct {
	SnapshotID  string             `json:"snapshot_id"`
	SubID       string             `json:"sub_id"`
	SubName     string             `json:"sub_name"`
	SubURL      string             `json:"sub_url"`
	UsedBytes   int64              `json:"used_bytes,omitempty"`
	TotalBytes  int64              `json:"total_bytes,omitempty"`
	ExpireAt    int64              `json:"expire_at,omitempty"`
	UpdatedAt   time.Time          `json:"updated_at"`
	SavedAt     string             `json:"saved_at"`
	SavedAtUnix int64              `json:"saved_at_unix"`
	NodeCount   int                `json:"node_count"`
	NodesDigest string             `json:"nodes_digest"`
	Reason      string             `json:"reason"`
	Nodes       []schema.ProxyNode `json:"nodes"`
}

// SnapshotStore manages per-subscription rolling snapshots in <dataDir>/sub_snapshots.
type SnapshotStore struct {
	mu  sync.Mutex
	dir string
}

// NewSnapshotStore creates a rolling subscription snapshot store under dataDir/sub_snapshots.
func NewSnapshotStore(dataDir string) *SnapshotStore {
	return &SnapshotStore{
		dir: filepath.Join(filepath.Clean(dataDir), "sub_snapshots"),
	}
}

func (s *SnapshotStore) filePath(subID string) (string, error) {
	id := strings.TrimSpace(subID)
	if id == "" || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("invalid subscription id")
	}
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	clean := b.String()
	if clean == "" {
		return "", fmt.Errorf("invalid subscription id")
	}
	return filepath.Join(s.dir, clean+".json"), nil
}

func (s *SnapshotStore) loadLocked(path string) ([]SubSnapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var snaps []SubSnapshot
	if err := json.Unmarshal(raw, &snaps); err != nil {
		return nil, err
	}
	return snaps, nil
}

func (s *SnapshotStore) saveLocked(path string, snaps []SubSnapshot) error {
	if err := os.MkdirAll(s.dir, 0755); err != nil {
		return err
	}
	data, err := json.Marshal(snaps)
	if err != nil {
		return err
	}
	tmpPath := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmpPath, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// SaveIfChanged persists oldNodes for sub when non-empty and different from the latest snapshot.
// Keeps at most MaxSnapshotsPerSub (3) snapshots per subscription.
func (s *SnapshotStore) SaveIfChanged(subMeta schema.Subscription, oldNodes []schema.ProxyNode, reason string) (bool, error) {
	if s == nil || len(oldNodes) == 0 {
		return false, nil
	}
	path, err := s.filePath(subMeta.ID)
	if err != nil {
		return false, err
	}

	digest := computeValidNodesDigest(oldNodes)
	copiedNodes := make([]schema.ProxyNode, len(oldNodes))
	copy(copiedNodes, oldNodes)

	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := s.loadLocked(path)
	if err != nil {
		existing = nil
	}
	if len(existing) > 0 && existing[0].NodesDigest == digest && existing[0].SubURL == subMeta.URL {
		return false, nil
	}

	now := time.Now()
	if reason == "" {
		reason = "更新前自动备份"
	}
	snap := SubSnapshot{
		SnapshotID:  fmt.Sprintf("snap_%d", now.UnixNano()),
		SubID:       subMeta.ID,
		SubName:     subMeta.Name,
		SubURL:      subMeta.URL,
		UsedBytes:   subMeta.UsedBytes,
		TotalBytes:  subMeta.TotalBytes,
		ExpireAt:    subMeta.ExpireAt,
		UpdatedAt:   subMeta.UpdatedAt,
		SavedAt:     now.Format("2006-01-02 15:04:05"),
		SavedAtUnix: now.Unix(),
		NodeCount:   len(copiedNodes),
		NodesDigest: digest,
		Reason:      reason,
		Nodes:       copiedNodes,
	}

	next := make([]SubSnapshot, 0, MaxSnapshotsPerSub)
	next = append(next, snap)
	for _, old := range existing {
		if len(next) >= MaxSnapshotsPerSub {
			break
		}
		next = append(next, old)
	}
	if err := s.saveLocked(path, next); err != nil {
		return false, err
	}
	return true, nil
}

// ListSummaries returns lightweight metadata summaries for all saved revisions of subID.
func (s *SnapshotStore) ListSummaries(subID string) ([]SnapshotSummary, error) {
	if s == nil {
		return nil, nil
	}
	path, err := s.filePath(subID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	snaps, err := s.loadLocked(path)
	if err != nil {
		return nil, err
	}
	out := make([]SnapshotSummary, 0, len(snaps))
	for _, sn := range snaps {
		out = append(out, SnapshotSummary{
			SnapshotID:  sn.SnapshotID,
			SavedAt:     sn.SavedAt,
			SavedAtUnix: sn.SavedAtUnix,
			NodeCount:   sn.NodeCount,
			Reason:      sn.Reason,
		})
	}
	return out, nil
}

// ListAllCounts returns a map of subID -> available snapshot count for quick UI badge rendering.
func (s *SnapshotStore) ListAllCounts() map[string]int {
	counts := make(map[string]int)
	if s == nil {
		return counts
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return counts
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		snaps, lErr := s.loadLocked(filepath.Join(s.dir, e.Name()))
		if lErr == nil && len(snaps) > 0 && snaps[0].SubID != "" {
			counts[snaps[0].SubID] = len(snaps)
		}
	}
	return counts
}

// GetSnapshot loads a specific snapshot (or the latest one when snapshotID is empty).
func (s *SnapshotStore) GetSnapshot(subID, snapshotID string) (*SubSnapshot, error) {
	if s == nil {
		return nil, fmt.Errorf("snapshot store not initialized")
	}
	path, err := s.filePath(subID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	snaps, err := s.loadLocked(path)
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 {
		return nil, fmt.Errorf("未找到该订阅的历史可用快照")
	}
	if strings.TrimSpace(snapshotID) == "" {
		cp := snaps[0]
		return &cp, nil
	}
	for _, sn := range snaps {
		if sn.SnapshotID == snapshotID {
			cp := sn
			return &cp, nil
		}
	}
	return nil, fmt.Errorf("指定快照 %s 不存在或已滚动淘汰", snapshotID)
}

// DeleteSubSnapshots removes all saved snapshot revisions for subID when the subscription is deleted.
func (s *SnapshotStore) DeleteSubSnapshots(subID string) error {
	if s == nil {
		return nil
	}
	path, err := s.filePath(subID)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
