package main

import (
	"context"
	"io"
	"log"
	"reflect"
	"sync"
	"testing"
	"time"
)

type recordingCloud struct {
	mu     *sync.Mutex
	events *[]string
}

func (c recordingCloud) StopLoops() {
	c.mu.Lock()
	*c.events = append(*c.events, "cloud.StopLoops")
	c.mu.Unlock()
}

func (c recordingCloud) Stop() {
	c.mu.Lock()
	*c.events = append(*c.events, "cloud.Stop")
	c.mu.Unlock()
}

type recordingDrainer struct {
	mu        *sync.Mutex
	events    *[]string
	active    int
	waitErr   error
	waitDelay time.Duration
}

func (d *recordingDrainer) ActiveCount() int { return d.active }

func (d *recordingDrainer) WaitAllIdle(ctx context.Context) error {
	d.mu.Lock()
	*d.events = append(*d.events, "turns.WaitAllIdle.start")
	d.mu.Unlock()
	if d.waitDelay > 0 {
		select {
		case <-time.After(d.waitDelay):
		case <-ctx.Done():
			d.mu.Lock()
			*d.events = append(*d.events, "turns.WaitAllIdle.done")
			d.mu.Unlock()
			return ctx.Err()
		}
	}
	d.mu.Lock()
	*d.events = append(*d.events, "turns.WaitAllIdle.done")
	d.mu.Unlock()
	return d.waitErr
}

func (d *recordingDrainer) Shutdown(context.Context) {
	d.mu.Lock()
	*d.events = append(*d.events, "turns.Shutdown")
	d.mu.Unlock()
}

// TON-271: During hot reload, cloudSvc.StopLoops() runs before draining active turns and
// cloudSvc.Stop() runs ONLY AFTER WaitAllIdle (and Shutdown if timed out) finishes.
func TestHotReloadDrainStopsCloudLoopsBeforeTurnsAndCloudStopAfter(t *testing.T) {
	logger := log.New(io.Discard, "", 0)

	t.Run("natural_drain", func(t *testing.T) {
		var mu sync.Mutex
		var events []string
		cloud := recordingCloud{mu: &mu, events: &events}
		turns := &recordingDrainer{mu: &mu, events: &events, active: 2, waitDelay: 30 * time.Millisecond}

		beginCloudDrain(cloud)
		drainTurnsThenStopCloud(turns, cloud, time.Second, nil, logger)

		want := []string{"cloud.StopLoops", "turns.WaitAllIdle.start", "turns.WaitAllIdle.done", "cloud.Stop"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("drain_timeout_forces_shutdown_before_cloud_stop", func(t *testing.T) {
		var mu sync.Mutex
		var events []string
		cloud := recordingCloud{mu: &mu, events: &events}
		turns := &recordingDrainer{mu: &mu, events: &events, active: 1, waitDelay: time.Second}

		beginCloudDrain(cloud)
		drainTurnsThenStopCloud(turns, cloud, 25*time.Millisecond, nil, logger)

		want := []string{"cloud.StopLoops", "turns.WaitAllIdle.start", "turns.WaitAllIdle.done", "turns.Shutdown", "cloud.Stop"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	t.Run("nil_cloud_service_is_safe", func(t *testing.T) {
		var mu sync.Mutex
		var events []string
		turns := &recordingDrainer{mu: &mu, events: &events, active: 0}
		cloud := asCloudLifecycle(nil)
		beginCloudDrain(cloud)
		drainTurnsThenStopCloud(turns, cloud, time.Second, nil, logger)
	})
}
