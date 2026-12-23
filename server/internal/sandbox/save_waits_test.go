package sandbox_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

var errNoAccount = sandbox.NoAccess(errors.New("not pushed: connect GitHub. Until then, everything that changed is only in this sandbox"))

// sevenDays is longLived with the real date.
func sevenDays(c *sandbox.Config) {
	longLived(c)
	c.PausedRetention, c.SaveRetryGap = 7*24*time.Hour, time.Millisecond
}

// knownForDays is a person who was warned four days ago, about a save before that.
func (e *env) knownForDays(id string) {
	e.t.Helper()
	e.warned(id)
	e.sql(`UPDATE cloud_sandboxes SET save_until = warned_at - INTERVAL '1 hour' WHERE id = $1`, id)
}

// needsOperator reports whether an operator should look at this sandbox. The package shares one database, so the number
// of all of them depends on what other tests left.
func (e *env) needsOperator(id string) bool {
	e.t.Helper()
	kept, err := e.svc.KeptOverview(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return slices.ContainsFunc(slices.Concat(kept.CantPause, kept.CantSave, kept.Leftovers), func(r db.CloudSandboxRow) bool { return r.ID == id })
}

// The person has no Git account. The sandbox has the usual end (TON-419): its date, and 72 hours after they saw the
// warning. Nobody wakes it before that, and one more save looks whether they connected an account since.
func TestNoAccessEndsAtTheDate(t *testing.T) {
	ctx := context.Background()
	for name, connected := range map[string]bool{"still no account": false, "connected since": true} {
		t.Run(name, func(t *testing.T) {
			e, sv, d, r := newFailingSaves(t, errNoAccount)
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
			e.wantTries(sv, 1, "a refusal is not tried again")
			if got := e.get(r.ID); got.SaveOutcome != db.CloudSaveRefused || got.StateReason != protocol.CloudStateNotPushed {
				t.Fatalf("outcome %q, reason %q", got.SaveOutcome, got.StateReason)
			}
			e.setDate(r.ID, "-20 days")
			runs := e.get(r.ID).ExecutionSeq
			passes(e.svc, 4)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.ExecutionSeq != runs || e.needsOperator(r.ID) {
				t.Fatalf("nobody saw the warning: sandbox %s, woken %d times, operator %v", got.State, got.ExecutionSeq-runs, e.needsOperator(r.ID))
			}
			e.knownForDays(r.ID)
			if connected {
				sv.works()
			}
			passes(e.svc, 3)
			e.wantTries(sv, 2, "one more save before the end")
			got, want := e.get(r.ID), db.CloudSaveRefused
			if connected {
				want = db.CloudSaveSaved
			}
			if got.State != protocol.CloudSandboxKilled || got.EndPermit != db.CloudPermitDate || got.SaveOutcome != want || d.State(r.ProviderRef) != "" {
				t.Errorf("sandbox %s, permit %q, outcome %q, want %q", got.State, got.EndPermit, got.SaveOutcome, want)
			}
		})
	}
}

// The save before the end finds another reason than the one the person saw. That one needs its own warning.
func TestAnotherReasonBeforeTheEndNeedsItsOwnWarning(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newFailingSaves(t, errNoAccount)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.setDate(r.ID, "-20 days")
	e.knownForDays(r.ID)
	sv.mu.Lock()
	sv.err = sandbox.SecretsInCommits([]string{".env"})
	sv.mu.Unlock()
	passes(e.svc, 4)
	e.wantTries(sv, 2, "one more save")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.WarnedAt != nil || d.State(r.ProviderRef) == "" {
		t.Fatalf("sandbox %s, warned %v", got.State, got.WarnedAt)
	}
	e.knownForDays(r.ID)
	passes(e.svc, 3)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled {
		t.Fatalf("after that warning: sandbox %s", got.State)
	}
}

// Nobody answers. The last save waits longer each time, wakes the sandbox at most 10 times, and then an operator has
// to look. A use starts the count again.
func TestLastSavesWaitLongerAndStop(t *testing.T) {
	ctx := context.Background()
	for name, wakes := range map[string]bool{"the save fails": true, "the wake fails": false} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { sevenDays(c); c.CircuitAfter = 1000 }, "a")
			sv := &countingSaver{err: errNoAgent}
			e.svc.SetWorkSaver(sv)
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r, d := e.use(st), e.drivers[st.Row.ServiceID]
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
			e.wantTries(sv, 3, "before the pause")
			e.setDate(r.ID, "-1 day")
			day := 24 * time.Hour
			for n, want := range []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour, day, day, day, day, day, day, day} {
				if !wakes {
					d.FailNext("connect", errors.New("no answer"))
				}
				passes(e.svc, 3)
				var wait float64
				if err := e.store.Pool().QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM save_until - clock_timestamp())::float8 FROM cloud_sandboxes WHERE id = $1`, r.ID).Scan(&wait); err != nil {
					t.Fatal(err)
				}
				if off := time.Duration(wait*float64(time.Second)) - want; off.Abs() > time.Minute {
					t.Fatalf("after last save %d the next one waits %s, want %s", n+1, time.Duration(wait*float64(time.Second)).Round(time.Second), want)
				}
				if got := e.get(r.ID); got.SaveTries != 3+n+1 || got.State != protocol.CloudSandboxPaused {
					t.Fatalf("after last save %d: %d counted, sandbox %s", n+1, got.SaveTries-3, got.State)
				}
				e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
			}
			ran := sv.count()
			runs := e.get(r.ID).ExecutionSeq
			passes(e.svc, 4)
			if got := e.get(r.ID); sv.count() != ran || got.ExecutionSeq != runs || got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused || !e.needsOperator(r.ID) {
				t.Fatalf("after 10: %d more saves, woken %d times, sandbox %s, operator %v", sv.count()-ran, got.ExecutionSeq-runs, got.State, e.needsOperator(r.ID))
			}
			if st, err = e.ensure(); err != nil {
				t.Fatal(err)
			}
			if e.use(st); e.get(r.ID).SaveTries != 0 {
				t.Errorf("a use keeps %d tries", e.get(r.ID).SaveTries)
			}
		})
	}
}

// The wait for the next last save is not a save that runs: a person who opened the sandbox can still end it, and it can
// be paused again.
func TestTheWaitForALastSaveBlocksNobody(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, sevenDays, "a")
	sv := &countingSaver{err: errNoAgent}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.setDate(r.ID, "-1 day")
	e.svc.Reconcile(ctx) // the last save fails, the next one waits
	if !e.get(r.ID).SaveWaits {
		t.Fatal("setup: no wait")
	}
	if _, err := e.ensure(); err != nil { // somebody opens it
		t.Fatal(err)
	}
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("idle again: sandbox %s", got.State)
	}
	if _, err := e.ensure(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Kill(ctx, r.ID, seenNow(t, e.store, r.ID), person, protocol.CloudEndRequest); err != nil {
		t.Fatalf("the person ends it: %v", err)
	}
}

// A full disk is said in plain words. It is the last word only when it was full on three different days.
func TestAFullDiskIsFinalAfterThreeDays(t *testing.T) {
	ctx := context.Background()
	full := sandbox.DiskFull(errors.New("the disk of this sandbox is full"))
	e := newEnv(t, sevenDays, "a")
	sv := &countingSaver{err: full}
	e.svc.SetWorkSaver(sv)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.SaveOutcome != db.CloudSaveNoResult || got.Error != "Not saved: "+full.Error() {
		t.Fatalf("the first day: outcome %q, text %q", got.SaveOutcome, got.Error)
	}
	e.setDate(r.ID, "-1 day")
	next := func() db.CloudSandboxRow { // a day later
		e.sql(`UPDATE cloud_sandbox_events SET at = at - INTERVAL '1 day' WHERE sandbox_id = $1`, r.ID)
		e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
		passes(e.svc, 2)
		return e.get(r.ID)
	}
	if got := next(); got.SaveOutcome != db.CloudSaveNoResult {
		t.Fatalf("the second day: outcome %q", got.SaveOutcome)
	}
	if got := next(); got.SaveOutcome != db.CloudSaveRefused || got.State != protocol.CloudSandboxPaused {
		t.Fatalf("the third day: outcome %q, sandbox %s", got.SaveOutcome, got.State)
	}
	runs := e.get(r.ID).ExecutionSeq
	if got := next(); got.ExecutionSeq != runs || got.State != protocol.CloudSandboxPaused {
		t.Fatalf("nobody saw the warning: woken %d times, sandbox %s", got.ExecutionSeq-runs, got.State)
	}
	e.knownForDays(r.ID)
	passes(e.svc, 3)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled {
		t.Fatalf("after the warning: sandbox %s", got.State)
	}
}
