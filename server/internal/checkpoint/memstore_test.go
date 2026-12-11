package checkpoint_test

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

// memStore is an in-memory checkpoint.Store. threads holds each known thread's last activity
// (a thread missing from it counts as deleted for retention).
type memStore struct {
	mu      sync.Mutex
	rows    map[string]machines.Checkpoint
	seq     int
	ord     map[string]int
	threads map[string]time.Time
	expiry  map[string]*time.Time
}

func newMemStore() *memStore {
	return &memStore{rows: map[string]machines.Checkpoint{}, ord: map[string]int{}, threads: map[string]time.Time{}, expiry: map[string]*time.Time{}}
}

func (m *memStore) setThread(id string, lastActivity time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.threads[id] = lastActivity
}

func (m *memStore) deleteThread(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.threads, id)
}

func (m *memStore) row(id string) machines.Checkpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rows[id]
}

func (m *memStore) put(cp machines.Checkpoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[cp.ID]; !ok {
		m.seq++
		m.ord[cp.ID] = m.seq
	}
	m.rows[cp.ID] = cp
}

func (m *memStore) threadExpiry(id string) *time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.expiry[id]
}

func (m *memStore) InsertCheckpoint(_ context.Context, cp machines.Checkpoint) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cp.Format == 0 {
		cp.Format = 1
	}
	m.seq++
	m.rows[cp.ID] = cp
	m.ord[cp.ID] = m.seq
	return cp, nil
}

func (m *memStore) CommitCheckpoint(_ context.Context, cp machines.Checkpoint) (machines.Checkpoint, []machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.rows[cp.ID]
	if !ok {
		return machines.Checkpoint{}, nil, db.ErrNotFound
	}
	cur.Status, cur.Error = db.CheckpointCommitted, ""
	cur.Format, cur.ObjectKey, cur.ManifestKey, cur.ContentHash = cp.Format, cp.ObjectKey, cp.ManifestKey, cp.ContentHash
	cur.BaseCommit, cur.EnvVersion, cur.Summary, cur.SizeBytes, cur.FileCount = cp.BaseCommit, cp.EnvVersion, cp.Summary, cp.SizeBytes, cp.FileCount
	m.rows[cp.ID] = cur
	var superseded []machines.Checkpoint
	if cur.ThreadID != "" {
		now := time.Now().UTC()
		for id, r := range m.rows {
			if r.ThreadID == cur.ThreadID && id != cur.ID && r.Status == db.CheckpointCommitted && r.Kind == machines.CheckpointPortable {
				r.Status, r.SupersededAt = db.CheckpointSuperseded, &now
				m.rows[id] = r
				superseded = append(superseded, r)
			}
		}
	}
	return cur, superseded, nil
}

func (m *memStore) FailCheckpoint(_ context.Context, id, errMsg string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp, ok := m.rows[id]
	if !ok {
		return db.ErrNotFound
	}
	cp.Status, cp.Error = db.CheckpointFailed, errMsg
	m.rows[id] = cp
	return nil
}

func (m *memStore) sorted(match func(machines.Checkpoint) bool) []machines.Checkpoint {
	var out []machines.Checkpoint
	for _, cp := range m.rows {
		if match(cp) {
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return m.ord[out[i].ID] > m.ord[out[j].ID] })
	return out
}

// ListCheckpoints lists a machine's checkpoints (the docker end-to-end test).
func (m *memStore) ListCheckpoints(_ context.Context, machineID string, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sorted(func(cp machines.Checkpoint) bool { return cp.MachineID == machineID })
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

func (m *memStore) ListThreadCheckpoints(_ context.Context, threadID string, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sorted(func(cp machines.Checkpoint) bool { return cp.ThreadID == threadID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memStore) LatestThreadCheckpoint(_ context.Context, threadID string) (machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, cp := range m.sorted(func(cp machines.Checkpoint) bool { return cp.ThreadID == threadID }) {
		if cp.Kind == machines.CheckpointPortable && cp.Status == db.CheckpointCommitted {
			return cp, nil
		}
	}
	return machines.Checkpoint{}, db.ErrNotFound
}

// ExpiredThreadCheckpoints mirrors the SQL in db.ExpiredThreadCheckpoints.
func (m *memStore) ExpiredThreadCheckpoints(_ context.Context, cutoff, deletedCutoff time.Time, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sorted(func(cp machines.Checkpoint) bool {
		if cp.ThreadID == "" || cp.Kind != machines.CheckpointPortable {
			return false
		}
		switch cp.Status {
		case db.CheckpointCommitted, db.CheckpointSuperseded, db.CheckpointFailed, db.CheckpointPending:
		default:
			return false
		}
		last, known := m.threads[cp.ThreadID]
		if !known {
			return cp.CreatedAt.Before(deletedCutoff)
		}
		return last.Before(cutoff)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memStore) SupersededCheckpoints(_ context.Context, before time.Time, limit int) ([]machines.Checkpoint, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.sorted(func(cp machines.Checkpoint) bool {
		return (cp.Status == db.CheckpointSuperseded || cp.Status == db.CheckpointFailed) &&
			(cp.ObjectKey != "" || cp.ManifestKey != "") && cp.CreatedAt.Before(before)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memStore) MarkCheckpointExpired(_ context.Context, id string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.rows[id]
	cp.Status, cp.ExpiredAt, cp.ObjectKey, cp.ManifestKey = db.CheckpointExpired, &now, "", ""
	m.rows[id] = cp
	return nil
}

func (m *memStore) ClearCheckpointObject(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.rows[id]
	cp.ObjectKey, cp.ManifestKey = "", ""
	m.rows[id] = cp
	return nil
}

func (m *memStore) LiveCheckpointKeys(context.Context) (map[string]struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]struct{}{}
	for _, cp := range m.rows {
		if cp.ObjectKey != "" {
			out[cp.ObjectKey] = struct{}{}
		}
		if cp.ManifestKey != "" {
			out[cp.ManifestKey] = struct{}{}
		}
	}
	return out, nil
}

func (m *memStore) SetThreadCheckpointExpiry(_ context.Context, threadID string, at *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expiry[threadID] = at
	return nil
}
