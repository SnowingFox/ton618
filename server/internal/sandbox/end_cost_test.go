package sandbox_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// billed is what was sent to the billing for a sandbox.
func (e *env) billed(id string) (seconds, micros int64) {
	e.bill.mu.Lock()
	defer e.bill.mu.Unlock()
	for _, u := range e.bill.usages {
		if u.SandboxID == id {
			seconds, micros = seconds+u.Seconds, micros+u.Micros
		}
	}
	return seconds, micros
}

// Nobody pays for the time that a sandbox slept before its end, however it ends. One that ran is paid until its end.
func TestTheEndOfASleepingSandboxCostsNothing(t *testing.T) {
	ctx := context.Background()
	unsaved := func(e *env, r db.CloudSandboxRow) error {
		e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'unproven', save_use = use_count, save_tries = 1 WHERE id = $1`, r.ID)
		_, err := e.end(r.ID)
		return err
	}
	for name, tc := range map[string]struct {
		runs bool
		end  func(e *env, r db.CloudSandboxRow) error
	}{
		"a person ends it, saved first": {false, func(e *env, r db.CloudSandboxRow) error { _, err := e.end(r.ID); return err }},
		"a person ends it unsaved":      {false, unsaved},
		"its thread is deleted": {false, func(e *env, r db.CloudSandboxRow) error {
			gone, err := e.store.DeleteThreadTree(ctx, r.ThreadID, []db.CloudDiskUse{r.Disk()})
			if err == nil {
				e.svc.EndDeletedThreads(ctx, gone.Sandboxes)
			}
			return err
		}},
		"the provider confirms the end late": {false, func(e *env, r db.CloudSandboxRow) error {
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			_ = unsaved(e, r)
			e.svc.Reconcile(ctx)
			return nil
		}},
		"nobody ever used it": {false, func(e *env, r db.CloudSandboxRow) error {
			e.sql(`UPDATE cloud_sandboxes SET use_count = 0, expires_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, r.ID)
			e.svc.Reconcile(ctx)
			return nil
		}},
		"it runs": {true, unsaved},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { sevenDays(c); c.IdleAction, c.CircuitAfter = sandbox.IdlePause, 100 }, "a")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', last_running_at = NOW() - INTERVAL '6 hours', run_seconds = 0 WHERE id = $1`, r.ID)
			if tc.runs { // a pass saw it 100 seconds ago
				e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '100 seconds' WHERE id = $1`, r.ID)
			} else {
				e.pauseByHand(r.ID)
				e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', paused_at = NOW() - INTERVAL '5 hours', run_seconds = 0 WHERE id = $1`, r.ID)
			}
			before, _ := e.billed(r.ID)
			if err := tc.end(e, e.get(r.ID)); err != nil {
				t.Fatal(err)
			}
			after, _ := e.billed(r.ID)
			got := e.get(r.ID)
			if got.State != protocol.CloudSandboxKilled || got.RunSeconds != after-before {
				t.Fatalf("sandbox %s, %d seconds on the row, %d billed", got.State, got.RunSeconds, after-before)
			}
			if ran := (after - before + 20) / 60; ran != map[bool]int64{true: 2, false: 0}[tc.runs] {
				t.Errorf("%d seconds were billed", after-before)
			}
		})
	}
}
