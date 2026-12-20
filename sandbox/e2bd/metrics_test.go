package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestMetricStoreRingAndFilter(t *testing.T) {
	ms := NewMetricStore(3)
	// Empty query returns empty non-nil slice.
	out, latest, ok := ms.Query("s1", 0, 0, false, false)
	if ok || latest != 0 || out == nil || len(out) != 0 {
		t.Fatalf("empty query = (%v, %d, %v), want ([], 0, false)", out, latest, ok)
	}

	for _, ts := range []int64{100, 110, 120, 130, 140} {
		ms.Add("s1", MetricSample{TimestampUnix: ts, CPUCount: 4, CPUUsedPct: float64(ts - 100)})
	}
	// Capacity 3 -> keeps 120, 130, 140 in order.
	out, latest, ok = ms.Query("s1", 0, 0, false, false)
	if !ok || latest != 140 || len(out) != 3 {
		t.Fatalf("ring after wrap = (%d pts, latest=%d, ok=%v)", len(out), latest, ok)
	}
	if out[0].TimestampUnix != 120 || out[1].TimestampUnix != 130 || out[2].TimestampUnix != 140 {
		t.Fatalf("unexpected timestamps: %+v", out)
	}

	// Same-second overwrites latest; older out-of-order is ignored.
	ms.Add("s1", MetricSample{TimestampUnix: 140, CPUCount: 4, CPUUsedPct: 99})
	ms.Add("s1", MetricSample{TimestampUnix: 135, CPUCount: 4, CPUUsedPct: 50})
	out, _, _ = ms.Query("s1", 0, 0, false, false)
	if len(out) != 3 || out[2].CPUUsedPct != 99 || out[1].TimestampUnix != 130 {
		t.Fatalf("dedup/out-of-order failed: %+v", out)
	}

	// Range filtering [125, 135] -> [130].
	out, _, _ = ms.Query("s1", 125, 135, true, true)
	if len(out) != 1 || out[0].TimestampUnix != 130 {
		t.Fatalf("range [125,135] = %+v, want [130]", out)
	}
	// Start-only [130, inf) -> [130, 140].
	out, _, _ = ms.Query("s1", 130, 0, true, false)
	if len(out) != 2 || out[0].TimestampUnix != 130 || out[1].TimestampUnix != 140 {
		t.Fatalf("start-only [130,) = %+v", out)
	}
	// End-only (-inf, 130] -> [120, 130].
	out, _, _ = ms.Query("s1", 0, 130, false, true)
	if len(out) != 2 || out[0].TimestampUnix != 120 || out[1].TimestampUnix != 130 {
		t.Fatalf("end-only (,130] = %+v", out)
	}

	// Delete frees ring.
	ms.Delete("s1")
	if ms.Count() != 0 {
		t.Fatalf("Count after Delete = %d, want 0", ms.Count())
	}

	// Prune keeps only running set.
	ms.Add("a", MetricSample{TimestampUnix: 1})
	ms.Add("b", MetricSample{TimestampUnix: 1})
	ms.Prune(map[string]bool{"b": true})
	if ms.Count() != 1 {
		t.Fatalf("Count after Prune = %d, want 1", ms.Count())
	}
	if _, ok := ms.Latest("a"); ok {
		t.Fatal("a should have been pruned")
	}
	if _, ok := ms.Latest("b"); !ok {
		t.Fatal("b should have been kept")
	}
}

func TestMetricStoreCapacity60(t *testing.T) {
	ms := NewMetricStore(defaultMetricsCap)
	for i := int64(1); i <= 75; i++ {
		ms.Add("sb1", MetricSample{TimestampUnix: i * 10})
	}
	out, latest, ok := ms.Query("sb1", 0, 0, false, false)
	if !ok || len(out) != 60 || latest != 750 || out[0].TimestampUnix != 160 || out[59].TimestampUnix != 750 {
		t.Fatalf("cap 60 check failed: len=%d first=%d last=%d latest=%d", len(out), out[0].TimestampUnix, out[len(out)-1].TimestampUnix, latest)
	}
}

func newTestServer(t *testing.T, fn func(context.Context, *Sandbox) (MetricSample, error)) (*Server, *Manager, string) {
	t.Helper()
	dir := t.TempDir()
	keysFile := filepath.Join(dir, "keys")
	if err := os.WriteFile(keysFile, []byte("e2b_testkey\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{KeysFile: keysFile, Domain: "example.test", Passthrough: map[string]string{}}
	m := NewManager(cfg, NewDocker("/nonexistent"), store, nil)
	m.sampleFn = fn
	return NewServer(cfg, m), m, "e2b_testkey"
}

func TestMetricsSamplerSlowContainerDoesNotStall(t *testing.T) {
	_, m, _ := newTestServer(t, nil)
	m.metricsTimeout = 100 * time.Millisecond
	m.metricsInterval = 300 * time.Millisecond
	m.store.data.Sandboxes["fast"] = &Sandbox{ID: "fast", State: "running", CPU: 4, MemMB: 8192, DiskMB: 40960, Execution: 1}
	m.store.data.Sandboxes["slow"] = &Sandbox{ID: "slow", State: "running", CPU: 4, MemMB: 8192, DiskMB: 40960, Execution: 1}
	m.store.data.Sandboxes["paused"] = &Sandbox{ID: "paused", State: "paused", CPU: 4, MemMB: 8192, DiskMB: 40960, Execution: 1}

	var pausedCalls atomic.Int32
	m.sampleFn = func(ctx context.Context, sb *Sandbox) (MetricSample, error) {
		switch sb.ID {
		case "paused":
			pausedCalls.Add(1)
		case "slow":
			<-ctx.Done()
			return MetricSample{}, ctx.Err()
		}
		now := time.Now().UTC()
		return MetricSample{
			Timestamp: now.Format(time.RFC3339), TimestampUnix: now.Unix(),
			CPUCount: sb.CPU, CPUUsedPct: 5.5, MemUsed: 100, MemTotal: int64(sb.MemMB) << 20,
			DiskUsed: 200, DiskTotal: int64(sb.DiskMB) << 20,
		}, nil
	}

	start := time.Now()
	m.sampleAll(context.Background())
	dur := time.Since(start)
	if dur > 500*time.Millisecond {
		t.Fatalf("sampleAll stalled: took %s", dur)
	}
	if pausedCalls.Load() != 0 {
		t.Fatalf("paused sandbox should not be sampled, got %d calls", pausedCalls.Load())
	}
	out, _, ok := m.metrics.Query("fast", 0, 0, false, false)
	if !ok || len(out) != 1 {
		t.Fatalf("fast sandbox should have 1 sample, got %d", len(out))
	}
	if _, ok := m.metrics.Latest("slow"); ok {
		t.Fatal("timed-out slow sandbox should not have a sample")
	}

	// Simulate kill/pause race: recordMetric must ignore sample once sandbox is paused/gone.
	m.store.mu.Lock()
	m.store.data.Sandboxes["fast"].State = "paused"
	m.metrics.Delete("fast")
	m.store.mu.Unlock()
	m.recordMetric(&Sandbox{ID: "fast", Execution: 1}, MetricSample{TimestampUnix: time.Now().Unix() + 1})
	if m.metrics.Count() != 0 {
		t.Fatalf("paused sandbox buffer was repopulated: count=%d", m.metrics.Count())
	}
}

func TestMetricsHTTPEndpoint(t *testing.T) {
	var calls atomic.Int32
	var freshTS atomic.Int64
	srv, m, key := newTestServer(t, func(ctx context.Context, sb *Sandbox) (MetricSample, error) {
		calls.Add(1)
		ts := freshTS.Load()
		if ts == 0 {
			ts = time.Now().Unix()
		}
		return MetricSample{
			Timestamp:     time.Unix(ts, 0).UTC().Format(time.RFC3339),
			TimestampUnix: ts,
			CPUCount:      sb.CPU,
			CPUUsedPct:    12.5,
			MemUsed:       512 << 20,
			MemTotal:      int64(sb.MemMB) << 20,
			MemCache:      64 << 20,
			DiskUsed:      1024 << 20,
			DiskTotal:     int64(sb.DiskMB) << 20,
		}, nil
	})
	m.store.data.Sandboxes["sb1"] = &Sandbox{ID: "sb1", State: "running", CPU: 4, MemMB: 8192, DiskMB: 40960, Execution: 1}
	m.store.data.Sandboxes["sb2"] = &Sandbox{ID: "sb2", State: "paused", CPU: 4, MemMB: 8192, DiskMB: 40960, Execution: 1}

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-API-Key", key)
		rw := httptest.NewRecorder()
		srv.ServeHTTP(rw, req)
		return rw
	}

	// 1. Empty buffer + end=now (and fresh sample lands at end+1 due to 1s stats duration).
	now := time.Now().Unix()
	freshTS.Store(now + 1)
	rw := get("/sandboxes/sb1/metrics?start=" + strconv.FormatInt(now-900, 10) + "&end=" + strconv.FormatInt(now, 10))
	if rw.Code != 200 {
		t.Fatalf("status=%d body=%s", rw.Code, rw.Body.String())
	}
	var raw []map[string]any
	if err := json.Unmarshal(rw.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) != 1 || calls.Load() != 1 {
		t.Fatalf("expected 1 fresh sample and 1 call, got len=%d calls=%d", len(raw), calls.Load())
	}
	for _, field := range []string{"timestampUnix", "cpuCount", "cpuUsedPct", "memUsed", "memTotal", "diskUsed", "diskTotal"} {
		if _, exists := raw[0][field]; !exists {
			t.Fatalf("missing E2B JSON field %q in %v", field, raw[0])
		}
	}

	// 2. Buffer has fresh sample (<=10s old): must NOT trigger a new sample.
	rw = get("/sandboxes/sb1/metrics")
	if rw.Code != 200 || calls.Load() != 1 {
		t.Fatalf("expected cached response without fresh sample: status=%d calls=%d", rw.Code, calls.Load())
	}

	// 3. Stale buffer (>10s old): appends a fresh sample and filters by [start, end].
	m.metrics.Delete("sb1")
	m.metrics.Add("sb1", MetricSample{TimestampUnix: now - 30, CPUCount: 4})
	m.metrics.Add("sb1", MetricSample{TimestampUnix: now - 20, CPUCount: 4})
	freshTS.Store(now)
	rw = get("/sandboxes/sb1/metrics?start=" + strconv.FormatInt(now-25, 10) + "&end=" + strconv.FormatInt(now, 10))
	var pts []MetricSample
	if err := json.Unmarshal(rw.Body.Bytes(), &pts); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || len(pts) != 2 || pts[0].TimestampUnix != now-20 || pts[1].TimestampUnix != now {
		t.Fatalf("stale refresh + range failed: calls=%d pts=%+v", calls.Load(), pts)
	}

	// 4. Paused returns 200 [], missing returns 404, invalid start returns 400.
	rw = get("/sandboxes/sb2/metrics")
	if rw.Code != 200 || rw.Body.String() != "[]\n" {
		t.Fatalf("paused = %d %q, want 200 []", rw.Code, rw.Body.String())
	}
	if rw := get("/sandboxes/missing/metrics"); rw.Code != 404 {
		t.Fatalf("missing = %d, want 404", rw.Code)
	}
	if rw := get("/sandboxes/sb1/metrics?start=notanumber"); rw.Code != 400 {
		t.Fatalf("bad start = %d, want 400", rw.Code)
	}
}
