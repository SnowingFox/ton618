package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"syscall"
	"time"
)

const (
	envdPort      = 49983
	defaultUser   = "user"
	defaultWorkdr = "/home/user"
	clientID      = "6532622b"
	teamSlug      = "sandbox"
	labelSandbox  = "e2b.sandbox"
	labelManaged  = "e2b.managed"
	labelSnapshot = "e2b.snapshot"
)

type APIError struct {
	Code      int
	Message   string
	ErrorCode string
}

func (e *APIError) Error() string { return e.Message }

func apiErr(code int, msg string, a ...any) *APIError {
	return &APIError{Code: code, Message: fmt.Sprintf(msg, a...)}
}

type Manager struct {
	cfg    *Config
	docker *Docker
	store  *Store
	fw     *Firewall
	envd   *http.Client

	// Per-sandbox operation locks (create/pause/resume/kill/snapshot).
	opMu  sync.Mutex
	opLks map[string]*sync.Mutex

	// Admission reservations not yet persisted in the store.
	resMu    sync.Mutex
	reserved map[string]reservation

	pendingGC sync.Map // image ref -> struct{} (deleted snapshots still in use)

	metrics         *MetricStore
	metricsInterval time.Duration
	metricsTimeout  time.Duration
	metricsSem      chan struct{}
	sampleFn        func(context.Context, *Sandbox) (MetricSample, error)
}

type reservation struct{ cpu, mem int }

func NewManager(cfg *Config, d *Docker, s *Store, fw *Firewall) *Manager {
	interval := envDur("E2BD_METRICS_INTERVAL", defaultMetricsInterval)
	if interval <= 0 {
		interval = defaultMetricsInterval
	}
	timeout := envDur("E2BD_METRICS_TIMEOUT", defaultMetricsTimeout)
	if timeout <= 0 {
		timeout = defaultMetricsTimeout
	}
	return &Manager{
		cfg: cfg, docker: d, store: s, fw: fw,
		envd:            &http.Client{Timeout: 15 * time.Second},
		opLks:           map[string]*sync.Mutex{},
		reserved:        map[string]reservation{},
		metrics:         NewMetricStore(envInt("E2BD_METRICS_CAPACITY", defaultMetricsCap)),
		metricsInterval: interval,
		metricsTimeout:  timeout,
		metricsSem:      make(chan struct{}, defaultMetricsWorkers),
	}
}

func (m *Manager) lock(id string) func() {
	m.opMu.Lock()
	l, ok := m.opLks[id]
	if !ok {
		l = &sync.Mutex{}
		m.opLks[id] = l
	}
	m.opMu.Unlock()
	l.Lock()
	return l.Unlock
}

func randID() string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	const alnum = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	out := make([]byte, 20)
	out[0] = letters[int(b[0])%len(letters)]
	for i := 1; i < 20; i++ {
		out[i] = alnum[int(b[i])%len(alnum)]
	}
	return string(out)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashBody(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Capacity reports current host allocations, snapshot usage, and admission state.
type Capacity struct {
	Running        int     `json:"running"`
	Paused         int     `json:"paused"`
	MaxRunning     int     `json:"maxRunning"`
	CPUUsed        int     `json:"cpuAllocated"`
	CPUBudget      int     `json:"cpuBudget"`
	MemUsedMB      int     `json:"memoryAllocatedMB"`
	MemBudgetMB    int     `json:"memoryBudgetMB"`
	DiskFreePct    float64 `json:"diskFreePct"`
	SnapshotBytes  int64   `json:"snapshotBytes"`
	SnapshotCap    int64   `json:"snapshotCapBytes"`
	Snapshots      int     `json:"snapshots"`
	FreeLargeSlots int     `json:"freeDefaultSlots"`
	Full           bool    `json:"full"`
}

func diskFreePct(path string) float64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 100
	}
	if st.Blocks == 0 {
		return 100
	}
	return float64(st.Bavail) * 100 / float64(st.Blocks)
}

func (m *Manager) capacityLocked() Capacity {
	c := Capacity{
		MaxRunning:  m.cfg.MaxRunning,
		CPUBudget:   m.cfg.CPUBudget,
		MemBudgetMB: m.cfg.MemBudgetMB,
		SnapshotCap: m.cfg.SnapshotCapBytes,
	}
	for _, s := range m.store.data.Sandboxes {
		if s.State == "running" {
			c.Running++
			c.CPUUsed += s.CPU
			c.MemUsedMB += s.MemMB
		} else {
			c.Paused++
		}
	}
	m.resMu.Lock()
	for _, r := range m.reserved {
		c.Running++
		c.CPUUsed += r.cpu
		c.MemUsedMB += r.mem
	}
	m.resMu.Unlock()
	for _, sn := range m.store.data.Snapshots {
		c.SnapshotBytes += sn.SizeBytes
		c.Snapshots++
	}
	c.DiskFreePct = diskFreePct(m.cfg.DataPath)
	slots := m.cfg.MaxRunning - c.Running
	if v := (m.cfg.CPUBudget - c.CPUUsed) / max(1, m.cfg.DefaultCPU); v < slots {
		slots = v
	}
	if v := (m.cfg.MemBudgetMB - c.MemUsedMB) / max(1, m.cfg.DefaultMemMB); v < slots {
		slots = v
	}
	if c.DiskFreePct < m.cfg.MinFreePct {
		slots = 0
	}
	c.FreeLargeSlots = max(0, slots)
	c.Full = c.FreeLargeSlots == 0
	return c
}

func (m *Manager) Capacity() Capacity {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	return m.capacityLocked()
}

// admit reserves resources for a new or resumed sandbox.
func (m *Manager) admit(key string, cpu, mem int) (func(), *APIError) {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	c := m.capacityLocked()
	if c.Running+1 > m.cfg.MaxRunning {
		return nil, &APIError{
			Code:      http.StatusTooManyRequests,
			ErrorCode: "sandbox_capacity_unavailable",
			Message: fmt.Sprintf(
				"you have reached the maximum number of concurrent E2B sandboxes (%d). Kill or pause a sandbox and retry.",
				m.cfg.MaxRunning,
			),
		}
	}
	if c.CPUUsed+cpu > m.cfg.CPUBudget || c.MemUsedMB+mem > m.cfg.MemBudgetMB {
		return nil, &APIError{
			Code:      http.StatusServiceUnavailable,
			ErrorCode: "sandbox_capacity_unavailable",
			Message: fmt.Sprintf(
				"no capacity for a sandbox with %d vCPU / %d MiB right now (allocated %d/%d vCPU, %d/%d MiB). Retry later.",
				cpu, mem, c.CPUUsed, m.cfg.CPUBudget, c.MemUsedMB, m.cfg.MemBudgetMB,
			),
		}
	}
	if c.DiskFreePct < m.cfg.MinFreePct {
		return nil, &APIError{
			Code:      http.StatusServiceUnavailable,
			ErrorCode: "sandbox_capacity_unavailable",
			Message:   "the sandbox host is low on disk. Retry later.",
		}
	}
	m.resMu.Lock()
	m.reserved[key] = reservation{cpu, mem}
	m.resMu.Unlock()
	return func() {
		m.resMu.Lock()
		delete(m.reserved, key)
		m.resMu.Unlock()
	}, nil
}
