package membership

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"example.edu/6cc545/cw1/internal/config"
)

var ErrNotImplemented = errors.New("TODO W10: membership not implemented")
var ErrReplay = errors.New("stale incarnation or sequence")
var ErrIdentity = errors.New("advertised identity differs from authenticated transport")
var ErrCapacity = errors.New("peer watermark capacity reached")

type Announcement struct {
	ID          string `json:"id"`
	Address     string `json:"address"`
	GRPCAddress string `json:"grpc_address"`
	Incarnation uint64 `json:"incarnation"`
	Sequence    uint64 `json:"sequence"`
}

type Peer struct {
	Announcement
	LastSeen time.Time `json:"-"`
}

type Table struct {
	mu              sync.RWMutex
	max             int
	ttl             time.Duration
	peers           map[string]Peer
	watermarks      map[string][2]uint64
	persistencePath string
	incarnation     uint64
	localSequence   uint64
}

func New(max int, ttl time.Duration) (*Table, error) {
	if max < 1 || max > 128 || ttl <= 0 {
		return nil, errors.New("max 1..128 and positive TTL required")
	}

	return &Table{
		max:        max,
		ttl:        ttl,
		peers:      make(map[string]Peer),
		watermarks: make(map[string][2]uint64),
	}, nil
}

// OpenPersistent restores peer watermarks and advances the local incarnation.
// Both files must exist on subsequent startups.
func OpenPersistent(max int, ttl time.Duration, path string) (*Table, error) {
	if path == "" {
		return nil, errors.New("watermark file path is required")
	}

	table, err := New(max, ttl)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(path)
	counterPath := filepath.Join(dir, "incarnation.json")

	_, err = os.Stat(dir)
	firstStart := errors.Is(err, os.ErrNotExist)

	if err != nil && !firstStart {
		return nil, fmt.Errorf("check membership directory: %w", err)
	}

	if firstStart {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, fmt.Errorf("create membership directory: %w", err)
		}

		if err := writeWatermarks(path, table.Watermarks()); err != nil {
			return nil, fmt.Errorf("create watermark file: %w", err)
		}

		// The first incarnation must be durable before the node can announce.
		table.incarnation = 1

		if err := writeIncarnation(counterPath, table.incarnation); err != nil {
			return nil, fmt.Errorf("create incarnation counter: %w", err)
		}
	} else {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read watermark file: %w", err)
		}

		var saved map[string][2]uint64
		if err := json.Unmarshal(data, &saved); err != nil {
			return nil, fmt.Errorf("decode watermark file: %w", err)
		}

		if saved == nil {
			return nil, errors.New("watermark file contains no valid snapshot")
		}

		if err := table.Restore(saved); err != nil {
			return nil, fmt.Errorf("restore watermarks: %w", err)
		}

		// An existing membership directory must contain a valid counter.
		data, err = os.ReadFile(counterPath)
		if err != nil {
			return nil, fmt.Errorf("read incarnation counter: %w", err)
		}

		var previous uint64
		if err := json.Unmarshal(data, &previous); err != nil {
			return nil, fmt.Errorf("decode incarnation counter: %w", err)
		}

		if previous == 0 {
			return nil, errors.New("incarnation counter must be nonzero")
		}

		if previous == ^uint64(0) {
			return nil, errors.New("incarnation counter exhausted")
		}

		table.incarnation = previous + 1

		// Persist the increment before returning the table to application startup.
		if err := writeIncarnation(counterPath, table.incarnation); err != nil {
			return nil, fmt.Errorf("persist new incarnation: %w", err)
		}
	}

	table.persistencePath = path
	return table, nil
}

// Incarnation returns the durable local incarnation assigned at startup.
func (t *Table) Incarnation() uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.incarnation
}

// NextSequence returns the next announcement sequence for this incarnation.
func (t *Table) NextSequence() (uint64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.incarnation == 0 {
		return 0, errors.New("local incarnation is not initialized")
	}

	if t.localSequence == ^uint64(0) {
		return 0, errors.New("local announcement sequence exhausted")
	}

	t.localSequence++
	return t.localSequence, nil
}

// writeIncarnation atomically replaces the local incarnation counter.
func writeIncarnation(path string, incarnation uint64) error {
	if incarnation == 0 {
		return errors.New("incarnation must be nonzero")
	}

	data, err := json.Marshal(incarnation)
	if err != nil {
		return err
	}

	return writeAtomic(path, data, ".incarnation-*")
}

// writeWatermarks saves a detached snapshot.
func writeWatermarks(path string, saved map[string][2]uint64) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}

	return writeAtomic(path, data, ".watermarks-*")
}

// writeAtomic writes and syncs a temporary file before replacing the destination.
func writeAtomic(path string, data []byte, pattern string) error {
	dir := filepath.Dir(path)

	temp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return err
	}

	tempName := temp.Name()
	defer os.Remove(tempName)

	if err := temp.Chmod(0600); err != nil {
		_ = temp.Close()
		return err
	}

	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}

	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}

	if err := temp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tempName, path); err != nil {
		return err
	}

	return nil
}

func (t *Table) Accept(a Announcement, authenticatedID string, now time.Time) error {
	if a.ID != authenticatedID {
		return ErrIdentity
	}

	if !config.ValidID(a.ID) || !config.ValidID(authenticatedID) {
		return errors.New("invalid peer identity")
	}

	if !config.ValidHTTPSPeerAddress(a.Address) {
		return errors.New("invalid HTTPS peer address")
	}

	if a.Incarnation == 0 || a.Sequence == 0 {
		return errors.New("incarnation and sequence must be nonzero")
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	previous, exists := t.watermarks[a.ID]

	if exists {
		if a.Incarnation < previous[0] ||
			(a.Incarnation == previous[0] && a.Sequence <= previous[1]) {
			return ErrReplay
		}
	} else if len(t.watermarks) >= t.max {
		return ErrCapacity
	}

	next := make(map[string][2]uint64, len(t.watermarks)+1)

	for id, watermark := range t.watermarks {
		next[id] = watermark
	}

	next[a.ID] = [2]uint64{a.Incarnation, a.Sequence}

	if t.persistencePath != "" {
		if err := writeWatermarks(t.persistencePath, next); err != nil {
			return fmt.Errorf("save membership watermarks: %w", err)
		}
	}

	t.watermarks = next
	t.peers[a.ID] = Peer{
		Announcement: a,
		LastSeen:     now,
	}

	return nil
}

func (t *Table) Expire(now time.Time) []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	expired := make([]string, 0)

	for id, peer := range t.peers {
		if now.Sub(peer.LastSeen) >= t.ttl {
			delete(t.peers, id)
			expired = append(expired, id)
		}
	}

	sort.Strings(expired)
	return expired
}

func (t *Table) Snapshot() []Peer {
	t.mu.RLock()
	defer t.mu.RUnlock()

	snapshot := make([]Peer, 0, len(t.peers))

	for _, peer := range t.peers {
		snapshot = append(snapshot, peer)
	}

	sort.Slice(snapshot, func(i, j int) bool {
		return snapshot[i].ID < snapshot[j].ID
	})

	return snapshot
}

func (t *Table) Watermarks() map[string][2]uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()

	snapshot := make(map[string][2]uint64, len(t.watermarks))

	for id, watermark := range t.watermarks {
		snapshot[id] = watermark
	}

	return snapshot
}

func (t *Table) Restore(saved map[string][2]uint64) error {
	if len(saved) > t.max {
		return ErrCapacity
	}

	for id, watermark := range saved {
		if !config.ValidID(id) {
			return errors.New("invalid peer identity in watermark snapshot")
		}

		if watermark[0] == 0 || watermark[1] == 0 {
			return errors.New("invalid zero watermark")
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	merged := make(map[string][2]uint64, len(t.watermarks)+len(saved))

	for id, watermark := range t.watermarks {
		merged[id] = watermark
	}

	for id, watermark := range saved {
		current, exists := merged[id]

		if !exists ||
			watermark[0] > current[0] ||
			(watermark[0] == current[0] && watermark[1] > current[1]) {
			merged[id] = watermark
		}
	}

	if len(merged) > t.max {
		return ErrCapacity
	}

	if t.persistencePath != "" {
		if err := writeWatermarks(t.persistencePath, merged); err != nil {
			return fmt.Errorf("save restored watermarks: %w", err)
		}
	}

	t.watermarks = merged
	return nil
}
