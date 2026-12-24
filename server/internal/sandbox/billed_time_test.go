package sandbox_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// timedDriver is a provider that says when a sandbox started and paused.
type timedDriver struct {
	*fake.Driver
	started, paused time.Time
	ownTimer        bool
}

func (d timedDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.OwnTimer = d.ownTimer
	return c
}

func (d timedDriver) Info(ctx context.Context, m sandbox.CallMeta, ref string) (sandbox.Info, error) {
	info, err := d.Driver.Info(ctx, m, ref)
	info.StartedAt, info.PausedAt = d.started, d.paused
	return info, err
}

func (timedDriver) StartPTY(context.Context, sandbox.CallMeta, sandbox.Conn, sandbox.PTYSpec) (sandbox.PTYSession, error) {
	return nil, nil
}

func (timedDriver) ConnectPTY(context.Context, sandbox.CallMeta, sandbox.Conn, uint32, string) (sandbox.PTYSession, error) {
	return nil, nil
}

// says is the service with a provider that names these times.
func (e *env) says(started, paused time.Time) *sandbox.Service {
	e.t.Helper()
	return e.serves(func(d *fake.Driver) sandbox.Driver { return timedDriver{d, started, paused, false} })
}

func (e *env) serves(driver func(*fake.Driver) sandbox.Driver) *sandbox.Service {
	e.t.Helper()
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d := e.drivers[row.ID]; d != nil {
				return driver(d), nil
			}
			return nil, sandbox.ErrUnsupported
		}}})
	if err := svc.LoadServices(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	svc.SetWorkSaver(proven)
	return svc
}

// with is a server that starts now and has a provider of this kind with r in it.
func (e *env) with(d *fake.Driver, r db.CloudSandboxRow) *sandbox.Service {
	e.t.Helper()
	e.t.Cleanup(d.Close)
	d.Inject(r.ProviderRef, map[string]string{"ton618.sandbox": r.ID})
	e.drivers[r.ServiceID] = d
	return e.says(time.Time{}, time.Time{})
}

func (e *env) deleteThread(r db.CloudSandboxRow) {
	e.t.Helper()
	gone, err := e.store.DeleteThreadTree(context.Background(), r.ThreadID, []db.CloudDiskUse{e.get(r.ID).Disk()})
	if err != nil {
		e.t.Fatal(err)
	}
	e.svc.EndDeletedThreads(context.Background(), gone.Sandboxes)
}

// Whatever led there, nobody pays for more than the time that a sandbox can have run since its last start (TON-487). Every
// sandbox here was metered five hours ago for the last time, and it started an hour before that.
func TestNobodyPaysForMoreThanTheLastRun(t *testing.T) {
	ctx := context.Background()
	ago := func(d time.Duration) time.Time { return time.Now().Add(-d) }
	// Its server went away: the provider let it run for another 10 minutes at least, and 2 of them count.
	alone := func(e *env, r db.CloudSandboxRow) {
		e.sql(`UPDATE cloud_sandboxes SET expires_at = NOW() - INTERVAL '4 hours 50 minutes' WHERE id = $1`, r.ID)
	}
	// It slept for five hours, and nobody heard the answer to a wake.
	lostWake := func(e *env, r db.CloudSandboxRow) {
		e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() WHERE id = $1`, r.ID)
		e.pauseByHand(r.ID)
		e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', paused_at = NOW() - INTERVAL '5 hours', state = 'resuming', op_until = NOW() - INTERVAL '1 second', run_seconds = 0 WHERE id = $1`, r.ID)
	}
	// A turn held it, and no renewal got through: the provider paused it a minute after the last look.
	ranOut := func(e *env, r db.CloudSandboxRow) (release func(context.Context)) {
		e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() WHERE id = $1`, r.ID)
		st, err := e.ensure()
		if err != nil {
			e.t.Fatal(err)
		}
		if release, err = e.svc.HoldChecked(ctx, st, "turn", ""); err != nil {
			e.t.Fatal(err)
		}
		e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', expires_at = NOW() - INTERVAL '5 hours' + INTERVAL '1 minute 10 seconds', run_seconds = 0 WHERE id = $1`, r.ID)
		e.drivers[r.ServiceID].Expire(r.ProviderRef)
		time.Sleep(60 * time.Millisecond)
		return release
	}
	// Its provider has a timer of its own. The last pass was 3 minutes ago, and it may run for another hour.
	ownTimer := func(e *env, r db.CloudSandboxRow, sleeps bool, since time.Time) {
		e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '3 minutes', expires_at = NOW() + INTERVAL '1 hour' WHERE id = $1`, r.ID)
		if sleeps {
			e.drivers[r.ServiceID].Expire(r.ProviderRef)
			time.Sleep(60 * time.Millisecond)
		}
		e.svc = e.serves(func(d *fake.Driver) sandbox.Driver { return timedDriver{d, time.Time{}, since, true} })
	}
	const all, unseen = 5 * 60, 2
	for name, tc := range map[string]struct {
		do      func(e *env, r db.CloudSandboxRow)
		minutes int64
		state   protocol.CloudSandboxState
	}{
		"it runs, and a pass sees it": {func(e *env, r db.CloudSandboxRow) { e.svc.Reconcile(ctx) }, all, protocol.CloudSandboxRunning},
		"its start was never noted for the bill": {func(e *env, r db.CloudSandboxRow) {
			e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '3 minutes' WHERE id = $1`, r.ID)
			e.svc.Reconcile(ctx)
		}, 3, protocol.CloudSandboxRunning},
		"the provider paused it meanwhile": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.drivers[r.ServiceID].Expire(r.ProviderRef)
			time.Sleep(60 * time.Millisecond)
			e.says(time.Time{}, ago(4*time.Hour+45*time.Minute)).Reconcile(ctx)
		}, 15, protocol.CloudSandboxPaused},
		"the provider paused it and doesn't say when": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.drivers[r.ServiceID].Expire(r.ProviderRef)
			time.Sleep(60 * time.Millisecond)
			e.says(time.Time{}, time.Time{}).Reconcile(ctx)
		}, unseen, protocol.CloudSandboxPaused},
		"the server that paused it went away": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.drivers[r.ServiceID].Expire(r.ProviderRef)
			time.Sleep(60 * time.Millisecond)
			e.sql(`UPDATE cloud_sandboxes SET state = 'pausing', op_until = NOW() - INTERVAL '1 second' WHERE id = $1`, r.ID)
			e.says(time.Time{}, time.Time{}).Reconcile(ctx)
		}, unseen, protocol.CloudSandboxPaused},
		"the provider lost it meanwhile": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.drivers[r.ServiceID].Forget(r.ProviderRef)
			e.svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxKilled},
		"a turn comes before a pass, and it slept": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			if st, err := e.ensure(); err != nil || !st.Reused {
				e.t.Fatal(st, err)
			}
			e.svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxRunning},
		"it runs, long after its date": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.svc.Reconcile(ctx)
		}, all, protocol.CloudSandboxPaused},
		"the server dies while a turn wakes it": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.drivers[r.ServiceID].FailNext("connect", noAnswer())
			if _, err := e.ensure(); err == nil {
				e.t.Fatal("it got an answer")
			}
			e.svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxPaused},
		"somebody opens the terminal, and it slept": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			e.sql(`UPDATE cloud_sandboxes SET access_token = '' WHERE id = $1`, r.ID)
			svc := e.with(fake.New(fake.Options{Record: true, PTY: true}), r)
			if _, err := svc.StartPTY(ctx, e.get(r.ID), sandbox.PTYSpec{}); err != nil {
				e.t.Fatal(err)
			}
			svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxPaused},
		"somebody opens the desktop, and it slept": {func(e *env, r db.CloudSandboxRow) {
			alone(e, r)
			svc := e.with(fake.New(fake.Options{Record: true, Desktop: true, Ports: true}), r)
			if _, err := svc.EnsureDesktop(ctx, r.ID, 0, 0); err != nil {
				e.t.Fatal(err)
			}
			svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxRunning},
		"its lease ran out during a turn, then the next turn": {func(e *env, r db.CloudSandboxRow) {
			ranOut(e, r)(ctx)
			if _, err := e.ensure(); err != nil {
				e.t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}, 1, protocol.CloudSandboxRunning},
		"its lease ran out during a turn, then its thread is deleted": {func(e *env, r db.CloudSandboxRow) {
			ranOut(e, r)(ctx)
			e.deleteThread(r)
		}, 1, protocol.CloudSandboxKilled},
		"its lease ran out, and a terminal is still open": {func(e *env, r db.CloudSandboxRow) {
			ranOut(e, r)
			e.sql(`DELETE FROM cloud_sandbox_holds WHERE sandbox_id = $1`, r.ID)
			if err := e.says(time.Time{}, time.Time{}).TouchInteractive(ctx, r.ID); err != nil {
				e.t.Fatal(err)
			}
			e.deleteThread(r)
		}, 1, protocol.CloudSandboxKilled},
		"its lease ran out, and the pause is refused": {func(e *env, r db.CloudSandboxRow) {
			ranOut(e, r)
			e.sql(`DELETE FROM cloud_sandbox_holds WHERE sandbox_id = $1`, r.ID)
			e.drivers[r.ServiceID].FailNext("pause", &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "no"})
			e.says(time.Time{}, time.Time{}).EndThreadNoSave(ctx, r.ThreadID, protocol.CloudEndRequest)
			if got := e.get(r.ID); got.PauseError == "" || got.State != protocol.CloudSandboxRunning {
				e.t.Fatalf("the pause was not refused: %s", got.State)
			}
			e.deleteThread(r)
		}, 1, protocol.CloudSandboxKilled},
		"its end comes long after the last pass": {func(e *env, r db.CloudSandboxRow) {
			e.sql(`UPDATE cloud_sandboxes SET expires_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, r.ID)
			e.deleteThread(r)
		}, unseen, protocol.CloudSandboxKilled},
		"it slept by its provider's own timer, then the next turn": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, ago(2*time.Minute))
			if _, err := e.ensure(); err != nil {
				e.t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}, 1, protocol.CloudSandboxRunning},
		"it slept by its provider's own timer, then its thread is deleted": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, ago(2*time.Minute))
			e.deleteThread(r)
		}, 1, protocol.CloudSandboxKilled},
		"the provider with its own timer doesn't say since when it sleeps": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, time.Time{})
			e.deleteThread(r)
		}, 0, protocol.CloudSandboxKilled},
		"a pass finds it asleep by its provider's own timer, without a time": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, time.Time{})
			e.svc.Reconcile(ctx)
		}, 0, protocol.CloudSandboxPaused},
		"the provider with its own timer gives no answer before a wake": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, ago(2*time.Minute))
			e.drivers[r.ServiceID].FailNext("info", noAnswer())
			if _, err := e.ensure(); err != nil {
				e.t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}, 0, protocol.CloudSandboxRunning},
		"the provider with its own timer has lost it": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, true, time.Time{})
			e.drivers[r.ServiceID].Forget(r.ProviderRef)
			e.svc.Reconcile(ctx)
		}, 0, protocol.CloudSandboxKilled},
		"it runs at a provider with its own timer, then the next turn": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, false, time.Time{})
			if _, err := e.ensure(); err != nil {
				e.t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}, 3, protocol.CloudSandboxRunning},
		"it runs at a provider with its own timer, then its thread is deleted": {func(e *env, r db.CloudSandboxRow) {
			ownTimer(e, r, false, time.Time{})
			e.deleteThread(r)
		}, 3, protocol.CloudSandboxKilled},
		"its end is confirmed hours later": {func(e *env, r db.CloudSandboxRow) {
			e.drivers[r.ServiceID].FailNext("kill", noAnswer())
			e.sql(`UPDATE cloud_sandboxes SET save_outcome = 'unproven', save_use = use_count, save_tries = 1 WHERE id = $1`, r.ID)
			_, _ = e.end(r.ID)
			alone(e, r)
			e.svc.Reconcile(ctx)
		}, unseen, protocol.CloudSandboxKilled},
		"a wake that got lost never came": {func(e *env, r db.CloudSandboxRow) {
			lostWake(e, r)
			e.says(ago(6*time.Hour), ago(time.Minute)).Reconcile(ctx)
		}, 0, protocol.CloudSandboxPaused},
		"a wake that got lost ran for two minutes": {func(e *env, r db.CloudSandboxRow) {
			lostWake(e, r)
			e.says(ago(10*time.Minute), ago(8*time.Minute)).Reconcile(ctx)
			ev := e.events(r.ID)
			if ms, _ := ev[len(ev)-1].Data["run_ms"].(float64); ms < 119_000 || ms > 121_000 {
				e.t.Errorf("the timeline says %v ms", ev[len(ev)-1].Data)
			}
		}, 2, protocol.CloudSandboxPaused},
		"a wake that got lost, and it can't be paused": {func(e *env, r db.CloudSandboxRow) {
			lostWake(e, r)
			if _, _, _, err := e.drivers[r.ServiceID].Connect(ctx, sandbox.CallMeta{}, r.ProviderRef, time.Hour); err != nil {
				e.t.Fatal(err)
			}
			e.drivers[r.ServiceID].FailNext("pause", &sandbox.ProviderError{Op: "pause sandbox", Status: 400, Message: "no"})
			e.svc.Reconcile(ctx)
			if got := e.get(r.ID); got.PausedAt != nil || time.Since(*got.LastRunningAt) > time.Minute || got.State != protocol.CloudSandboxRunning {
				e.t.Errorf("%s, paused at %v, since %v", got.State, got.PausedAt, got.LastRunningAt)
			}
			e.svc.Reconcile(ctx)
		}, 0, protocol.CloudSandboxPaused},
		"its row had ended, and the disk is still there": {func(e *env, r db.CloudSandboxRow) {
			if _, err := e.store.PermitCloudSandboxEnd(ctx, r.ID, -1, db.CloudPermitGone, db.CloudDiskUse{}, db.CloudSandboxPatch{}, nil); err != nil {
				e.t.Fatal(err)
			}
			if _, err := e.store.KeepCloudDisk(ctx, db.CloudDisk{ServiceID: r.ServiceID, Provider: "fake", Ref: r.ProviderRef, Running: true, SandboxID: r.ID, WorkspaceID: r.WorkspaceID, Kind: "thread"}); err != nil {
				e.t.Fatal(err)
			}
			e.svc.Reconcile(ctx)
		}, 0, protocol.CloudSandboxPaused},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { sevenDays(c); c.IdleAction, c.CircuitAfter = sandbox.IdlePause, 100 }, "a")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', last_running_at = NOW() - INTERVAL '6 hours', run_seconds = 0 WHERE id = $1`, r.ID)
			tc.do(e, r)
			got := e.get(r.ID)
			var seconds, longest int64
			for _, u := range e.bill.usages {
				if u.SandboxID == r.ID && u.Seconds > 30 { // what the setup metered is less
					seconds, longest = seconds+u.Seconds, max(longest, u.Seconds)
				}
			}
			if got.State != tc.state || (seconds+20)/60 != tc.minutes || (got.RunSeconds+20)/60 != tc.minutes {
				t.Errorf("%s, %d seconds were billed, the longest window has %d, the row says %d; want %d minutes and %s", got.State, seconds, longest, got.RunSeconds, tc.minutes, tc.state)
			}
		})
	}
}

// Two servers that meter at the same moment, or a pass with a row that it read before a pause and a wake, bill every stretch once.
func TestAStretchIsBilledOnce(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '5 hours', run_seconds = 0, cost_micros = 0 WHERE id = $1`, st.Row.ID)
	old := e.get(st.Row.ID).MeteredAt
	if err := e.store.SetCloudSandboxMetered(ctx, st.Row.ID, time.Now()); err != nil { // it slept, and woke up
		t.Fatal(err)
	}
	last := e.get(st.Row.ID).MeteredAt
	if err := e.store.SetCloudSandboxMetered(ctx, st.Row.ID, *old); err != nil || !e.get(st.Row.ID).MeteredAt.Equal(*last) {
		t.Fatalf("it goes back to %v: %v", e.get(st.Row.ID).MeteredAt, err)
	}
	if ours, err := e.store.MeterCloudSandbox(ctx, st.Row.ID, old, 18_000, 9, time.Now()); err != nil || ours {
		t.Fatalf("metered from an old moment: %v, %v", ours, err)
	}
	if ours, err := e.store.MeterCloudSandbox(ctx, st.Row.ID, last, 1, 1, time.Now()); err != nil || !ours {
		t.Fatalf("metered from the last moment: %v, %v", ours, err)
	}
	if r := e.get(st.Row.ID); r.RunSeconds != 1 || r.CostMicros != 1 {
		t.Fatalf("%d seconds, %d micros", r.RunSeconds, r.CostMicros)
	}
}
