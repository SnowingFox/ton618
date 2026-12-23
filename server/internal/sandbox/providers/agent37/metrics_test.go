package agent37

import (
	"fmt"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A paused sandbox shows its last values, and reading them wakes nothing. Agent37 is asked at most every 30 seconds.
func TestMetrics(t *testing.T) {
	d, s, _ := newDriver(t)
	c := create(t, d, "sbx_1-1")
	base := time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Hour)
	at := func(min int) int64 { return base.Add(time.Duration(min)*time.Minute + 7*time.Second).Unix() }
	s.Set(c.Ref, "metrics", fmt.Sprintf(`{"series":{"cpu_cores":[[%d,0.5],[%d,3],[%d,0.1],[%d,null]],"memory_bytes":[[%d,1073741824],[%d,2147483648]],"disk_bytes":[[%d,1000],[%d,2000],[%d,3000]]},
		"limits":{"cpu_cores":2,"memory_bytes":4294967296,"disk_bytes":8589934592},"hours":3,"step_seconds":60}`, at(0), at(1), at(2), at(3), at(0), at(1), at(0), at(2), at(60)))
	if _, _, err := d.Pause(ctx, meta, c.Ref); err != nil {
		t.Fatal(err)
	}
	read := func(from, to time.Time) []sandbox.Metric {
		t.Helper()
		ms, err := d.Metrics(ctx, meta, c.Ref, from, to)
		if err != nil {
			t.Fatal(err)
		}
		return ms
	}
	paused := base.Add(2 * time.Minute)
	ms := read(paused.Add(-time.Hour), paused)
	want := []sandbox.Metric{
		{At: base, CPUCount: 2, CPUUsedPct: 25, MemUsed: 1 << 30, MemTotal: 4 << 30, DiskUsed: 1000, DiskTotal: 8 << 30},
		{At: base.Add(time.Minute), CPUCount: 2, CPUUsedPct: 100, MemUsed: 2 << 30, MemTotal: 4 << 30, DiskUsed: 1000, DiskTotal: 8 << 30},
	}
	if fmt.Sprint(ms) != fmt.Sprint(want) {
		t.Errorf("samples\n%+v, want\n%+v", ms, want)
	}
	for range 5 {
		read(paused.Add(-time.Hour), paused)
		read(paused.Add(-15*time.Minute), paused)
	}
	if n := len(s.Calls("GET", "/metrics")); n != 1 {
		t.Errorf("Agent37 was asked %d times", n)
	}
	if got := read(base.Add(-time.Hour), base.Add(-30*time.Minute)); len(got) != 0 {
		t.Errorf("before it ran: %+v", got)
	}
	if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != sandbox.ProviderPaused || len(s.Calls("POST", "/start"))+len(s.Calls("POST", "/exec")) != 0 {
		t.Errorf("reading woke it: %s, %v", info.State, err)
	}
	// Their store is away: that is an error. A deleted sandbox has no history, and that says nothing about a disk.
	s.Set(c.Ref, "metrics", nil)
	d.metrics = map[metricsKey]*metricsRead{}
	if _, err := d.Metrics(ctx, meta, c.Ref, base, paused); err == nil {
		t.Error("no error while their store is away")
	}
	s.Remove(c.Ref)
	d.metrics = map[metricsKey]*metricsRead{}
	if ms, err := d.Metrics(ctx, meta, c.Ref, base, paused); err != nil || len(ms) != 0 {
		t.Errorf("a deleted one: %+v, %v", ms, err)
	}
}
