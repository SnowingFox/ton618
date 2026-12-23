package agent37

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// Agent37 measures a running sandbox about once a minute and keeps that for 14 days. Reading it doesn't wake a sleeping one.

const (
	metricsEvery    = 30 * time.Second // a page asks every few seconds, and there is nothing new so often
	metricsMaxHours = 14 * 24
	metricsForget   = 10 * time.Minute
)

type metricsKey struct {
	ref   string
	hours int
}

// metricsRead is the last answer, also when it was an error.
type metricsRead struct {
	mu      sync.Mutex
	at      time.Time
	samples []sandbox.Metric
	step    time.Duration
	err     error
}

// Metrics implements sandbox.MetricsReader.
func (d *Driver) Metrics(ctx context.Context, meta sandbox.CallMeta, ref string, from, to time.Time) ([]sandbox.Metric, error) {
	// Their window ends now. The minute is what passes between the caller's clock and this line.
	hours := min(max(1, int(math.Ceil((time.Since(from)-time.Minute).Hours()))), metricsMaxHours)
	r := d.lastMetrics(metricsKey{ref, hours})
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.at.IsZero() || time.Since(r.at) >= metricsEvery {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // whoever asked may be gone, the next one gets it
		r.samples, r.step, r.err = d.readMetrics(cctx, meta, ref, hours)
		cancel()
		r.at = time.Now()
	}
	var out []sandbox.Metric
	for _, m := range r.samples {
		if !m.At.Before(from.Add(-r.step)) && !m.At.After(to.Add(r.step)) {
			out = append(out, m)
		}
	}
	return out, r.err
}

func (d *Driver) lastMetrics(k metricsKey) *metricsRead {
	d.mu.Lock()
	defer d.mu.Unlock()
	for old, r := range d.metrics {
		if r.mu.TryLock() {
			if !r.at.IsZero() && time.Since(r.at) > metricsForget {
				delete(d.metrics, old)
			}
			r.mu.Unlock()
		}
	}
	r := d.metrics[k]
	if r == nil {
		r = &metricsRead{}
		d.metrics[k] = r
	}
	return r
}

func (d *Driver) readMetrics(ctx context.Context, meta sandbox.CallMeta, ref string, hours int) ([]sandbox.Metric, time.Duration, error) {
	type points [][2]*float64 // seconds, value
	var out struct {
		Series struct {
			CPU    points `json:"cpu_cores"`
			Memory points `json:"memory_bytes"`
			Disk   points `json:"disk_bytes"`
		} `json:"series"`
		Limits struct {
			CPU    float64 `json:"cpu_cores"`
			Memory float64 `json:"memory_bytes"`
			Disk   float64 `json:"disk_bytes"`
		} `json:"limits"`
		Step int `json:"step_seconds"`
	}
	_, _, err := d.send(ctx, meta, call{op: "read metrics", method: http.MethodGet, url: d.url(ref, fmt.Sprintf("metrics?hours=%d", hours)), out: &out}, 0)
	var pe *sandbox.ProviderError
	if errors.As(err, &pe) && pe.Status == http.StatusNotFound {
		return nil, 0, nil // it was deleted, and its history with it. This proves nothing about a disk: gone() does
	}
	if err != nil {
		return nil, 0, err
	}
	at := func(p points) map[int64]float64 {
		m := map[int64]float64{}
		for _, v := range p {
			if v[0] != nil && v[1] != nil {
				m[int64(*v[0])] = *v[1]
			}
		}
		return m
	}
	memory, disk := at(out.Series.Memory), at(out.Series.Disk)
	var res []sandbox.Metric
	var lastDisk float64
	for _, v := range out.Series.CPU {
		if v[0] == nil || v[1] == nil {
			continue
		}
		t := int64(*v[0])
		if n, ok := disk[t]; ok {
			lastDisk = n
		}
		used, ok := memory[t]
		if !ok {
			continue // it was falling asleep. While it sleeps, only the disk goes on
		}
		m := sandbox.Metric{
			At:       time.Unix(t, 0).UTC().Truncate(time.Minute), // their times move with every question: the same minute has to be the same sample
			CPUCount: int(out.Limits.CPU), MemUsed: int64(used), MemTotal: int64(out.Limits.Memory), DiskUsed: int64(lastDisk), DiskTotal: int64(out.Limits.Disk),
		}
		if out.Limits.CPU > 0 {
			m.CPUUsedPct = min(100, 100**v[1]/out.Limits.CPU)
		}
		res = append(res, m)
	}
	return res, max(time.Duration(out.Step)*time.Second, time.Minute), nil
}
