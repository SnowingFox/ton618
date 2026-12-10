package envs_test

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// memStore is an in-memory envs.Store with the same semantics as the Postgres repo.
type memStore struct {
	mu        sync.Mutex
	projects  map[string]db.ProjectRepoInfo
	targets   map[string]protocol.ExecutionTarget
	envs      map[string]machines.Environment
	versions  map[string][]machines.EnvironmentVersion
	prebuilds map[string]machines.Prebuild
	seq       int
	order     map[string]int
}

func newMemStore() *memStore {
	return &memStore{
		projects: map[string]db.ProjectRepoInfo{}, targets: map[string]protocol.ExecutionTarget{},
		envs: map[string]machines.Environment{}, versions: map[string][]machines.EnvironmentVersion{},
		prebuilds: map[string]machines.Prebuild{}, order: map[string]int{},
	}
}

func clone[T any](v T) T {
	b, _ := json.Marshal(v)
	var out T
	_ = json.Unmarshal(b, &out)
	return out
}

func (m *memStore) GetProjectRepoInfo(_ context.Context, id string) (db.ProjectRepoInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[id]
	if !ok {
		return db.ProjectRepoInfo{}, db.ErrNotFound
	}
	return p, nil
}

func (m *memStore) SetProjectRepoURL(_ context.Context, id, url string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.projects[id]
	p.RepoURL = url
	m.projects[id] = p
	return nil
}

func (m *memStore) GetTarget(_ context.Context, id string) (protocol.ExecutionTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.targets[id]
	if !ok {
		return protocol.ExecutionTarget{}, db.ErrNotFound
	}
	return t, nil
}

func (m *memStore) CreateEnvironment(_ context.Context, env machines.Environment, author, note string) (machines.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.envs {
		if env.ProjectID != "" && e.ProjectID == env.ProjectID {
			return machines.Environment{}, db.ErrConflict
		}
	}
	if env.ID == "" {
		env.ID = uuid.NewString()
	}
	env.CurrentVersion = 1
	env.PrebuildEnabled = env.Spec.Prebuild.Enabled
	env.CreatedAt, env.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	m.envs[env.ID] = clone(env)
	m.versions[env.ID] = []machines.EnvironmentVersion{{EnvironmentID: env.ID, Version: 1, Spec: clone(env.Spec), Author: author, Note: note, CreatedAt: env.CreatedAt}}
	return clone(env), nil
}

func (m *memStore) GetEnvironment(_ context.Context, id string) (machines.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.envs[id]
	if !ok {
		return machines.Environment{}, db.ErrNotFound
	}
	return clone(e), nil
}

func (m *memStore) GetEnvironmentByProject(_ context.Context, pid string) (machines.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.envs {
		if e.ProjectID == pid {
			return clone(e), nil
		}
	}
	return machines.Environment{}, db.ErrNotFound
}

func (m *memStore) AddEnvironmentVersion(_ context.Context, envID string, expected int, spec machines.EnvironmentSpec, source, author, note string) (machines.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.envs[envID]
	if !ok {
		return machines.Environment{}, db.ErrNotFound
	}
	if e.CurrentVersion != expected {
		return machines.Environment{}, db.ErrConflict
	}
	e.CurrentVersion++
	e.Spec = clone(spec)
	e.Source = source
	e.PrebuildEnabled = spec.Prebuild.Enabled
	e.UpdatedAt = time.Now().UTC()
	m.envs[envID] = e
	m.versions[envID] = append(m.versions[envID], machines.EnvironmentVersion{EnvironmentID: envID, Version: e.CurrentVersion, Spec: clone(spec), Author: author, Note: note})
	return clone(e), nil
}

func (m *memStore) ListEnvironmentVersions(_ context.Context, envID string) ([]machines.EnvironmentVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vs := clone(m.versions[envID])
	sort.Slice(vs, func(i, j int) bool { return vs[i].Version > vs[j].Version })
	return vs, nil
}

func (m *memStore) GetEnvironmentVersion(_ context.Context, envID string, v int) (machines.EnvironmentVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ver := range m.versions[envID] {
		if ver.Version == v {
			return clone(ver), nil
		}
	}
	return machines.EnvironmentVersion{}, db.ErrNotFound
}

func (m *memStore) ListPrebuildEnabledEnvironments(context.Context) ([]machines.Environment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []machines.Environment
	for _, e := range m.envs {
		if e.PrebuildEnabled {
			out = append(out, clone(e))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memStore) InsertPrebuild(_ context.Context, p machines.Prebuild) (machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	p.CreatedAt = time.Now().UTC()
	m.prebuilds[p.ID] = clone(p)
	m.order[p.ID] = m.seq
	return clone(p), nil
}

func (m *memStore) GetPrebuild(_ context.Context, id string) (machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.prebuilds[id]
	if !ok {
		return machines.Prebuild{}, db.ErrNotFound
	}
	return clone(p), nil
}

func (m *memStore) sortedLocked(envID string) []machines.Prebuild {
	var out []machines.Prebuild
	for _, p := range m.prebuilds {
		if p.EnvironmentID == envID {
			out = append(out, clone(p))
		}
	}
	sort.Slice(out, func(i, j int) bool { return m.order[out[i].ID] > m.order[out[j].ID] })
	return out
}

func (m *memStore) ListPrebuilds(_ context.Context, envID string, _ int) ([]machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sortedLocked(envID), nil
}

func (m *memStore) ListCurrentPrebuilds(_ context.Context, envID string) ([]machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []machines.Prebuild
	for _, p := range m.sortedLocked(envID) {
		if p.IsCurrent {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memStore) FindActivePrebuild(_ context.Context, envID, key string, test bool) (machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.sortedLocked(envID) {
		if p.BuildKey != key {
			continue
		}
		inFlight := (p.Status == machines.PrebuildQueued || p.Status == machines.PrebuildBuilding) && p.Inputs.Test == test
		if inFlight || (p.Status == machines.PrebuildReady && p.IsCurrent) || (test && p.Status == machines.PrebuildTest) {
			return p, nil
		}
	}
	return machines.Prebuild{}, db.ErrNotFound
}

func (m *memStore) MarkPrebuildBuilding(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.prebuilds[id]
	if p.Status != machines.PrebuildQueued {
		return db.ErrConflict
	}
	now := time.Now().UTC()
	p.Status, p.StartedAt = machines.PrebuildBuilding, &now
	m.prebuilds[id] = p
	return nil
}

func (m *memStore) FinishPrebuild(_ context.Context, id string, status machines.PrebuildStatus, ref, logText, errMsg string, dur int64, activate bool) (machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.prebuilds[id]
	if !ok {
		return machines.Prebuild{}, db.ErrNotFound
	}
	if activate && status == machines.PrebuildReady {
		for oid, o := range m.prebuilds {
			if oid != id && o.EnvironmentID == p.EnvironmentID && o.Provider == p.Provider && o.SizeTier == p.SizeTier && o.IsCurrent {
				o.IsCurrent, o.Status = false, machines.PrebuildSuperseded
				m.prebuilds[oid] = o
			}
		}
	}
	now := time.Now().UTC()
	p.Status, p.NativeRef, p.Log, p.Error, p.DurationMS, p.CompletedAt = status, ref, logText, errMsg, dur, &now
	p.IsCurrent = activate && status == machines.PrebuildReady
	m.prebuilds[id] = p
	return clone(p), nil
}

func (m *memStore) UpdatePrebuildLog(_ context.Context, id, logText string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.prebuilds[id]
	p.Log = logText
	m.prebuilds[id] = p
	return nil
}

func (m *memStore) ListPrunablePrebuilds(_ context.Context, envID string) ([]machines.Prebuild, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []machines.Prebuild
	for _, p := range m.sortedLocked(envID) {
		if !p.IsCurrent && p.NativeRef != "" && (p.Status == machines.PrebuildSuperseded || p.Status == machines.PrebuildTest || p.Status == machines.PrebuildFailed) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *memStore) ClearPrebuildNativeRef(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.prebuilds[id]
	if !p.IsCurrent {
		p.NativeRef = ""
		m.prebuilds[id] = p
	}
	return nil
}

func (m *memStore) FailStalePrebuilds(context.Context, string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, p := range m.prebuilds {
		if p.Status == machines.PrebuildQueued || p.Status == machines.PrebuildBuilding {
			p.Status = machines.PrebuildFailed
			m.prebuilds[id] = p
			n++
		}
	}
	return n, nil
}

func dbProjectInfo(id, repoURL, branch string) db.ProjectRepoInfo {
	return db.ProjectRepoInfo{ProjectID: id, WorkspaceID: "default", Name: id, RepoURL: repoURL, DefaultBranch: branch}
}
