package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Sandbox is the persisted record of one sandbox. Running and paused sandboxes
// live here; killed ones are removed.
type Sandbox struct {
	ID          string            `json:"id"`
	TemplateID  string            `json:"templateID"` // what the caller asked for (template alias or snapshot id)
	Alias       string            `json:"alias,omitempty"`
	Hostname    string            `json:"hostname,omitempty"`
	Image       string            `json:"image"` // docker image the container runs
	ContainerID string            `json:"containerID"`
	State       string            `json:"state"` // running | paused
	CPU         int               `json:"cpu"`
	MemMB       int               `json:"memMB"`
	DiskMB      int               `json:"diskMB"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	EnvVars     map[string]string `json:"envVars,omitempty"`
	EnvdToken   string            `json:"envdToken"`
	TrafficTok  string            `json:"trafficToken,omitempty"`
	Internet    bool              `json:"internet"`
	AutoPause   bool              `json:"autoPause"`
	AutoResume  bool              `json:"autoResume"`
	Retention   int64             `json:"pausedRetentionSeconds,omitempty"` // 0 = default
	StartedAt   time.Time         `json:"startedAt"`                        // start of the current run
	CreatedAt   time.Time         `json:"createdAt"`                        // first create
	EndAt       time.Time         `json:"endAt"`                            // when the current run times out
	PausedAt    time.Time         `json:"pausedAt,omitempty"`
	IP          string            `json:"ip,omitempty"`
	IdemKey     string            `json:"idempotencyKey,omitempty"`
	IdemHash    string            `json:"idempotencyHash,omitempty"`
	Execution   int               `json:"execution"`
}

// Snapshot is one snapshot build (a docker image). Builds under the same name
// are tags of one "snapshot template".
type Snapshot struct {
	TemplateID string    `json:"templateID"` // stable id of the snapshot template
	Name       string    `json:"name,omitempty"`
	Tag        string    `json:"tag"`
	BuildID    string    `json:"buildID"`
	Image      string    `json:"image"` // e2b-snap/<templateID>:<buildID>
	ImageID    string    `json:"imageID"`
	SourceID   string    `json:"sourceSandboxID"`
	CPU        int       `json:"cpu"`
	MemMB      int       `json:"memMB"`
	DiskMB     int       `json:"diskMB"`
	SizeBytes  int64     `json:"sizeBytes"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

type persisted struct {
	Sandboxes map[string]*Sandbox  `json:"sandboxes"`
	Snapshots map[string]*Snapshot `json:"snapshots"` // key: templateID + ":" + tag
	Evicted   map[string]time.Time `json:"evicted,omitempty"`
}

type Store struct {
	mu   sync.Mutex
	path string
	data persisted
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "state.json")}
	s.data = persisted{
		Sandboxes: map[string]*Sandbox{},
		Snapshots: map[string]*Snapshot{},
		Evicted:   map[string]time.Time{},
	}
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(b, &s.data); err != nil {
			return nil, err
		}
		if s.data.Sandboxes == nil {
			s.data.Sandboxes = map[string]*Sandbox{}
		}
		if s.data.Snapshots == nil {
			s.data.Snapshots = map[string]*Snapshot{}
		}
		if s.data.Evicted == nil {
			s.data.Evicted = map[string]time.Time{}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

// saveLocked writes the state atomically. Caller holds s.mu.
func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.data, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
