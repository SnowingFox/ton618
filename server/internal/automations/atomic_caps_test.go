package automations_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-304: concurrent Launch calls serialize on the parent automations row FOR UPDATE so
// max_runs_per_day cannot be overshot under contention.
func TestConcurrentLaunchRespectsMaxRunsPerDay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	const capRuns = 2
	const workers = 12

	a := f.automation(t, db.AutomationRow{MaxRunsPerDay: capRuns}, db.AutomationTriggerRow{Kind: "manual"})

	start := make(chan struct{})
	var (
		wg      sync.WaitGroup
		running atomic.Int32
		skipped atomic.Int32
		errs    = make(chan error, workers)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			run, err := f.svc.Launch(ctx, a, automations.LaunchInput{TriggerKind: "manual"})
			if err != nil {
				errs <- err
				return
			}
			switch run.Status {
			case string(protocol.AutomationRunRunning):
				running.Add(1)
			case string(protocol.AutomationRunSkipped):
				if run.Reason != automations.SkipReasonCap(capRuns) {
					errs <- fmt.Errorf("unexpected skip reason %q", run.Reason)
					return
				}
				skipped.Add(1)
			default:
				errs <- fmt.Errorf("unexpected run status %q (%q)", run.Status, run.Reason)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent launch error: %v", err)
	}
	if running.Load() != capRuns || skipped.Load() != workers-capRuns {
		t.Fatalf("running=%d skipped=%d, want running=%d skipped=%d", running.Load(), skipped.Load(), capRuns, workers-capRuns)
	}
	if f.send.count() != capRuns {
		t.Fatalf("deliveries=%d, want %d", f.send.count(), capRuns)
	}
	runs, err := f.store.ListAutomationRuns(ctx, a.ID, 50)
	if err != nil {
		t.Fatalf("ListAutomationRuns: %v", err)
	}
	if len(runs) != workers {
		t.Fatalf("stored runs=%d, want %d", len(runs), workers)
	}
}

// TON-304: concurrent ScheduleWakeup calls lock the parent thread row FOR UPDATE so
// MaxPendingWakeupsPerThread is strictly enforced and DB errors are never swallowed.
func TestConcurrentScheduleWakeupRespectsCapAndPropagatesErrors(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// Pre-populate 15 pending wake-ups, leaving 5 slots before MaxPendingWakeupsPerThread (20).
	const prefill = automations.MaxPendingWakeupsPerThread - 5
	for i := 0; i < prefill; i++ {
		if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{
			WorkspaceID: db.DefaultWorkspaceID,
			ThreadID:    f.captain.ID,
			FireAt:      f.clock.Add(time.Duration(i+1) * time.Hour),
			Message:     fmt.Sprintf("prefill %d", i),
		}); err != nil {
			t.Fatalf("prefill %d: %v", i, err)
		}
	}

	const workers = 12
	start := make(chan struct{})
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		capped    atomic.Int32
		errs      = make(chan error, workers)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{
				WorkspaceID: db.DefaultWorkspaceID,
				ThreadID:    f.captain.ID,
				FireAt:      f.clock.Add(time.Duration(prefill+idx+1) * time.Hour),
				Message:     fmt.Sprintf("race %d", idx),
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, db.ErrTooManyPendingWakeups):
				capped.Add(1)
			default:
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("unexpected ScheduleWakeup error: %v", err)
	}
	if succeeded.Load() != 5 || capped.Load() != workers-5 {
		t.Fatalf("succeeded=%d capped=%d, want succeeded=5 capped=%d", succeeded.Load(), capped.Load(), workers-5)
	}
	n, err := f.store.CountPendingWakeups(ctx, f.captain.ID)
	if err != nil {
		t.Fatalf("CountPendingWakeups: %v", err)
	}
	if n != automations.MaxPendingWakeupsPerThread {
		t.Fatalf("pending wakeups = %d, want %d", n, automations.MaxPendingWakeupsPerThread)
	}

	// DB errors (e.g. cancelled context or missing thread) must propagate, never silently bypass cap.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.ScheduleWakeup(cancelled, automations.WakeupInput{
		WorkspaceID: db.DefaultWorkspaceID,
		ThreadID:    f.captain.ID,
		FireAt:      f.clock.Add(2 * time.Hour),
		Message:     "should fail on cancelled ctx",
	}); err == nil {
		t.Fatal("ScheduleWakeup with cancelled context must fail")
	}
	if _, err := f.svc.ScheduleWakeup(ctx, automations.WakeupInput{
		WorkspaceID: db.DefaultWorkspaceID,
		ThreadID:    "nonexistent-thread-id",
		FireAt:      f.clock.Add(2 * time.Hour),
		Message:     "should fail on missing thread",
	}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("ScheduleWakeup with missing thread = %v, want ErrNotFound", err)
	}
}
