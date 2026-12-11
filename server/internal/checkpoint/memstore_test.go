package checkpoint_test

import (
	"context"
	"sort"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

// memStore is an in-memory checkpoint.Store.
type memStore struct {
	mu   sync.Mutex
	rows map[string]machines.Checkpoint
	seq  int
	ord  map[string]int
}

func newMemStore() *memStore {
	return &memStore{rows: map[string]machines.Checkpoint{}, ord: map[string]int{}}
}

func (m *memStore) InsertCheckpoint(_ context.Context, cp machines.Checkpoint) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	m.rows[cp.ID] = cp
	m.ord[cp.ID] = m.seq
	return cp, nil
}

func (m *memStore) UpdateCheckpointStatus(_ context.Context, id, status, errMsg string, sizeBytes int64, fileCount int, manifestKey, contentHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp, ok := m.rows[id]
	if !ok {
		return db.ErrNotFound
	}
	cp.Status, cp.Error, cp.SizeBytes, cp.FileCount, cp.ManifestKey, cp.ContentHash = status, errMsg, sizeBytes, fileCount, manifestKey, contentHash
	m.rows[id] = cp
	return nil
}

func (m *memStore) sorted(machineID string) []machines.Checkpoint {
	var out []machines.Checkpoint
	for _, cp := range m.rows {
		if cp.MachineID == machineID {
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return m.ord[out[i].ID] > m.ord[out[j].ID] })
	return out
}

func (m *memStore) ListCheckpoints(_ context.Context, machineID string, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sorted(machineID)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memStore) GetCheckpoint(_ context.Context, id string) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp, ok := m.rows[id]
	if !ok {
		return machines.Checkpoint{}, db.ErrNotFound
	}
	return cp, nil
}

func (m *memStore) LatestCommittedCheckpoint(_ context.Context, machineID string, kind machines.CheckpointKind) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cp := range m.sorted(machineID) {
		if cp.Kind == kind && cp.Status == db.CheckpointCommitted {
			return cp, nil
		}
	}
	return machines.Checkpoint{}, db.ErrNotFound
}

func (m *memStore) sortedThread(threadID string) []machines.Checkpoint {
	var out []machines.Checkpoint
	for _, cp := range m.rows {
		if cp.ThreadID == threadID {
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return m.ord[out[i].ID] > m.ord[out[j].ID] })
	return out
}

func (m *memStore) ListThreadCheckpoints(_ context.Context, threadID string, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sortedThread(threadID)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memStore) LatestThreadCheckpoint(_ context.Context, threadID string) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cp := range m.sortedThread(threadID) {
		if cp.Kind == machines.CheckpointPortable && cp.Status == db.CheckpointCommitted {
			return cp, nil
		}
	}
	return machines.Checkpoint{}, db.ErrNotFound
}
