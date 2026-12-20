package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMetricsInterval = 10 * time.Second
	defaultMetricsCap      = 60
	defaultMetricsTimeout  = 4 * time.Second
	defaultMetricsWorkers  = 8
)

// MetricSample is one E2B sandbox metrics point.
type MetricSample struct {
	Timestamp     string  `json:"timestamp"`
	TimestampUnix int64   `json:"timestampUnix"`
	CPUCount      int     `json:"cpuCount"`
	CPUUsedPct    float64 `json:"cpuUsedPct"`
	MemUsed       uint64  `json:"memUsed"`
	MemTotal      int64   `json:"memTotal"`
	MemCache      uint64  `json:"memCache"`
	DiskUsed      int64   `json:"diskUsed"`
	DiskTotal     int64   `json:"diskTotal"`
}

type metricRing struct {
	buf   []MetricSample
	write int
	count int
}

func (r *metricRing) add(s MetricSample) {
	n := len(r.buf)
	if n == 0 {
		return
	}
	if r.count > 0 {
		last := (r.write - 1 + n) % n
		if r.buf[last].TimestampUnix == s.TimestampUnix {
			r.buf[last] = s
			return
		}
		if s.TimestampUnix < r.buf[last].TimestampUnix {
			return
		}
	}
	r.buf[r.write] = s
	r.write = (r.write + 1) % n
	if r.count < n {
		r.count++
	}
}

func (r *metricRing) query(start, end int64, hasStart, hasEnd bool) ([]MetricSample, int64, bool) {
	if r.count == 0 {
		return []MetricSample{}, 0, false
	}
	n := len(r.buf)
	oldest := 0
	if r.count == n {
		oldest = r.write
	}
	latest := r.buf[(r.write-1+n)%n].TimestampUnix
	out := make([]MetricSample, 0, r.count)
	for i := 0; i < r.count; i++ {
		p := r.buf[(oldest+i)%n]
		if hasStart && p.TimestampUnix < start {
			continue
		}
		if hasEnd && p.TimestampUnix > end {
			continue
		}
		out = append(out, p)
	}
	return out, latest, true
}

func (r *metricRing) latest() (MetricSample, bool) {
	if r.count == 0 {
		return MetricSample{}, false
	}
	n := len(r.buf)
	return r.buf[(r.write-1+n)%n], true
}

// MetricStore holds per-sandbox in-memory ring buffers of recent samples.
type MetricStore struct {
	mu    sync.Mutex
	cap   int
	rings map[string]*metricRing
}

func NewMetricStore(capacity int) *MetricStore {
	if capacity <= 0 {
		capacity = defaultMetricsCap
	}
	return &MetricStore{
		cap:   capacity,
		rings: map[string]*metricRing{},
	}
}

func (ms *MetricStore) Add(id string, s MetricSample) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	r, ok := ms.rings[id]
	if !ok {
		r = &metricRing{buf: make([]MetricSample, ms.cap)}
		ms.rings[id] = r
	}
	r.add(s)
}

func (ms *MetricStore) Query(id string, start, end int64, hasStart, hasEnd bool) ([]MetricSample, int64, bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	r, ok := ms.rings[id]
	if !ok {
		return []MetricSample{}, 0, false
	}
	return r.query(start, end, hasStart, hasEnd)
}

func (ms *MetricStore) Latest(id string) (MetricSample, bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	r, ok := ms.rings[id]
	if !ok {
		return MetricSample{}, false
	}
	return r.latest()
}

func (ms *MetricStore) Delete(id string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	delete(ms.rings, id)
}

func (ms *MetricStore) Prune(keep map[string]bool) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	for id := range ms.rings {
		if !keep[id] {
			delete(ms.rings, id)
		}
	}
}

func (ms *MetricStore) Count() int {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return len(ms.rings)
}

func parseUnixParam(v string) (int64, bool, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false, nil
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return n, true, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.Unix(), true, nil
	}
	return 0, false, fmt.Errorf("invalid timestamp %q", v)
}

func (m *Manager) SampleMetric(ctx context.Context, sb *Sandbox) (MetricSample, error) {
	if m.sampleFn != nil {
		return m.sampleFn(ctx, sb)
	}
	return m.dockerMetric(ctx, sb)
}

func (m *Manager) dockerMetric(ctx context.Context, sb *Sandbox) (MetricSample, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	st, err := m.docker.Stats(ctx, sb.ContainerID)
	if err != nil {
		return MetricSample{}, err
	}
	pct := 0.0
	if st.CPUStats.CPUUsage.TotalUsage >= st.PreCPUStats.CPUUsage.TotalUsage &&
		st.CPUStats.SystemUsage > st.PreCPUStats.SystemUsage &&
		st.CPUStats.OnlineCPUs > 0 {
		cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
		sysDelta := float64(st.CPUStats.SystemUsage - st.PreCPUStats.SystemUsage)
		// Percent of the sandbox's own vCPUs.
		pct = cpuDelta / sysDelta * float64(st.CPUStats.OnlineCPUs) * 100 / float64(max(1, sb.CPU))
	}
	cache := st.MemoryStats.Stats["cache"]
	used := st.MemoryStats.Usage
	if used > cache {
		used -= cache
	}
	disk, err := m.docker.SizeRw(ctx, sb.ContainerID)
	if err != nil {
		if ctx.Err() != nil || IsDockerStatus(err, http.StatusNotFound) {
			return MetricSample{}, err
		}
		disk = 0
	}
	now := time.Now().UTC()
	return MetricSample{
		Timestamp:     now.Format(time.RFC3339),
		TimestampUnix: now.Unix(),
		CPUCount:      sb.CPU,
		CPUUsedPct:    pct,
		MemUsed:       used,
		MemTotal:      int64(sb.MemMB) << 20,
		MemCache:      cache,
		DiskUsed:      disk,
		DiskTotal:     int64(sb.DiskMB) << 20,
	}, nil
}

// recordMetric stores a sample only if the sandbox is still running in the same execution.
// Lock order is always store.mu -> metrics.mu, matching Kill/Pause so a sample can never
// repopulate a deleted ring buffer after a pause or kill.
func (m *Manager) recordMetric(sb *Sandbox, mt MetricSample) {
	m.store.mu.Lock()
	defer m.store.mu.Unlock()
	cur, ok := m.store.data.Sandboxes[sb.ID]
	if !ok || cur.State != "running" || cur.Execution != sb.Execution {
		return
	}
	m.metrics.Add(sb.ID, mt)
}

func (m *Manager) sampleOne(ctx context.Context, sb *Sandbox) {
	timeout := m.metricsTimeout
	if timeout <= 0 {
		timeout = defaultMetricsTimeout
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	mt, err := m.SampleMetric(sctx, sb)
	if err != nil {
		if ctx.Err() == nil {
			if cur, ok := m.Get(sb.ID); ok && cur.State == "running" && cur.Execution == sb.Execution {
				log.Printf("metrics: sandbox=%s: %v", sb.ID, err)
			}
		}
		return
	}
	m.recordMetric(sb, mt)
}

// sampleAsync kicks off an initial background sample for a newly started or resumed sandbox.
// It uses a non-blocking semaphore acquire so burst creates never pile up on dockerd.
func (m *Manager) sampleAsync(sb *Sandbox) {
	if m.metricsSem == nil {
		return
	}
	cp := *sb
	select {
	case m.metricsSem <- struct{}{}:
		go func() {
			defer func() { <-m.metricsSem }()
			m.sampleOne(context.Background(), &cp)
		}()
	default:
	}
}

func (m *Manager) sampleAll(ctx context.Context) {
	var running []*Sandbox
	keep := map[string]bool{}
	m.store.mu.Lock()
	for id, s := range m.store.data.Sandboxes {
		if s.State == "running" {
			cp := *s
			running = append(running, &cp)
			keep[id] = true
		}
	}
	m.metrics.Prune(keep)
	m.store.mu.Unlock()

	if len(running) == 0 {
		return
	}
	budget := m.metricsInterval - time.Second
	if budget < m.metricsTimeout {
		budget = m.metricsTimeout
	}
	if budget <= 0 {
		budget = defaultMetricsTimeout
	}
	tickCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	var wg sync.WaitGroup
	for _, sb := range running {
		select {
		case m.metricsSem <- struct{}{}:
		case <-tickCtx.Done():
			wg.Wait()
			return
		}
		wg.Add(1)
		go func(sb *Sandbox) {
			defer wg.Done()
			defer func() { <-m.metricsSem }()
			m.sampleOne(tickCtx, sb)
		}(sb)
	}
	wg.Wait()
}

func (m *Manager) runMetricsSampler(ctx context.Context) {
	interval := m.metricsInterval
	if interval <= 0 {
		interval = defaultMetricsInterval
	}
	m.sampleAll(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.sampleAll(ctx)
		}
	}
}
