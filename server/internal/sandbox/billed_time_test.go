package sandbox_test

import (
	"context"
	"errors"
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

// slowWake is a provider whose wake takes two minutes. during runs when it is awake, before the answer.
type slowWake struct {
	timedDriver
	before, during func()
	lost           bool
}

func (d slowWake) Connect(ctx context.Context, m sandbox.CallMeta, ref string, ttl time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.before()
	conn, info, res, err := d.Driver.Connect(ctx, m, ref, ttl)
	d.during()
	if d.lost {
		return sandbox.Conn{}, sandbox.Info{}, res, noAnswer()
	}
	return conn, info, res, err
}

// Nobody pays for the time that a wake takes, whoever looks at the sandbox meanwhile, and whether its answer arrives or not.
// The last pass was three minutes ago. A minute later it fell asleep, or it did so right after the server had asked.
// Without a timer of its own nobody asks, and two of the three minutes count (idleGrace).
func TestAWakeUnderWayCostsNothing(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		other, lost, awake, lease bool
		minutes                   int64
		seen                      bool // a pass saw it run after the bill had ended, and then it fell asleep
	}{
		"a pass of the same server":                                  {false, false, false, false, 1, false},
		"a pass of another server":                                   {true, false, false, false, 1, false},
		"the answer is lost":                                         {false, true, false, false, 1, false},
		"another server, and the answer is lost":                     {true, true, false, false, 1, false},
		"it fell asleep after the question":                          {false, false, true, false, 3, false},
		"it fell asleep then, and another server":                    {true, false, true, false, 3, false},
		"it fell asleep then, and the answer is lost":                {false, true, true, false, 3, false},
		"its lease ran out while the wake was tried again":           {false, false, true, true, 2, false},
		"its lease ran out then, and the answer is lost":             {false, true, true, true, 2, false},
		"a pass of another server sees it run, then it falls asleep": {true, false, true, false, 3, true},
		"that, and the answer is lost":                               {true, true, true, false, 3, true},
		"a pass sees it run, then it falls asleep":                   {false, false, true, false, 3, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, func(c *sandbox.Config) { sevenDays(c); c.IdleAction, c.CircuitAfter = sandbox.IdlePause, 100 }, "a")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			e.sql(`UPDATE cloud_sandboxes SET metered_at = NOW() - INTERVAL '3 minutes', last_running_at = NOW() - INTERVAL '6 hours', expires_at = NOW() + INTERVAL '1 hour', run_seconds = 0 WHERE id = $1`, r.ID)
			if tc.lease { // no timer of its own, but the time that the provider has confirmed ends in a moment
				e.sql(`UPDATE cloud_sandboxes SET expires_at = NOW() + INTERVAL '5 seconds' WHERE id = $1`, r.ID)
			}
			asleep := func() {
				e.drivers[r.ServiceID].Expire(r.ProviderRef)
				time.Sleep(60 * time.Millisecond)
			}
			if !tc.awake {
				asleep()
			}
			looks := e.serves(func(d *fake.Driver) sandbox.Driver { return timedDriver{d, time.Time{}, time.Time{}, !tc.lease} })
			passes := 0
			e.svc = e.serves(func(d *fake.Driver) sandbox.Driver {
				return slowWake{timedDriver{d, time.Time{}, time.Now().Add(-2 * time.Minute), !tc.lease}, func() {
					if tc.seen {
						looks.Reconcile(ctx)
					}
					var last time.Time                                                                                                                                                   // what a version before this one bills from
					if err := e.store.Pool().QueryRow(ctx, `SELECT metered_at FROM cloud_sandboxes WHERE id = $1`, r.ID).Scan(&last); err != nil || time.Since(last) > 150*time.Second { // it was 3 minutes, and what ran since is paid
						t.Errorf("an older server would bill from %v: %v", last, err)
					}
					if tc.awake {
						asleep()
					}
					e.sql(`UPDATE cloud_sandboxes SET metered_at = metered_at - INTERVAL '2 minutes' WHERE id = $1`, r.ID) // so long it takes
				}, func() {
					if passes++; !tc.other {
						looks = e.svc
					}
					looks.Reconcile(ctx)
					if shown := e.svc.View(e.get(r.ID)).MeteredAt; shown == "" {
						t.Error("the clock in the app has no beginning")
					}
				}, tc.lost}
			})
			if _, err := e.ensure(); (err != nil) != tc.lost {
				t.Fatal(err)
			}
			if !tc.lost && e.get(r.ID).MeteredAt == nil {
				t.Error("it runs, and the next stretch has not begun")
			}
			e.svc.Reconcile(ctx)
			var seconds int64
			for _, u := range e.bill.usages {
				if u.SandboxID == r.ID && u.Seconds > 30 {
					seconds += u.Seconds
				}
			}
			got := e.get(r.ID)
			if passes != 1 || (seconds+20)/60 != tc.minutes || (got.RunSeconds+20)/60 != tc.minutes || got.State != protocol.CloudSandboxRunning || got.MeteredAt == nil || time.Since(*got.MeteredAt) > time.Minute {
				t.Errorf("%d passes, %s, %d seconds were billed, the row says %d, metered at %v; want %d minutes", passes, got.State, seconds, got.RunSeconds, got.MeteredAt, tc.minutes)
			}
		})
	}
}

// Two calls can wake a sandbox at once, and a server can die during one. Billing begins again when the last call has ended, or
// when the time of the dead one is over.
func TestWakesOverlap(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	id := st.Row.ID
	begin := func(wake string) {
		t.Helper()
		if _, err := e.store.BeginCloudWake(ctx, id, wake+id, e.get(id).MeteredAt, 0, 0, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	known := func(want bool, when string) {
		t.Helper()
		e.svc.Reconcile(ctx)
		if got := e.get(id).MeteredAt != nil; got != want {
			t.Fatalf("%s: billing goes on is %v", when, got)
		}
	}
	begin("one")
	begin("two")
	if err := e.store.EndCloudWake(ctx, id, "one"+id, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetCloudSandboxMetered(ctx, id, time.Now()); err != nil {
		t.Fatal(err)
	}
	known(false, "one of two has ended")
	if err := e.store.EndCloudWake(ctx, id, "two"+id, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if e.get(id).MeteredAt != nil {
		t.Fatal("a lost answer says since when it runs")
	}
	known(true, "both have ended, and a pass sees it run")
	begin("dead")
	known(false, "its server died")
	e.sql(`UPDATE cloud_sandbox_wakes SET until = NOW() - INTERVAL '1 second' WHERE sandbox_id = $1`, id)
	known(true, "its time is over")
}

// noWakeNote is a database that can't note a wake.
type noWakeNote struct{ *db.DB }

func (noWakeNote) BeginCloudWake(context.Context, string, string, *time.Time, int64, int64, time.Time) (bool, error) {
	return false, errors.New("the database is away")
}

// A wake that the other servers can't know about is not sent: they would bill it.
func TestNoWakeWithoutANote(t *testing.T) {
	ctx := context.Background()
	for name, call := range map[string]func(e *env, r db.CloudSandboxRow) error{
		"a turn": func(e *env, r db.CloudSandboxRow) error { _, err := e.ensure(); return err },
		"a terminal": func(e *env, r db.CloudSandboxRow) error {
			_, err := e.svc.StartPTY(ctx, r, sandbox.PTYSpec{})
			return err
		},
		"a desktop": func(e *env, r db.CloudSandboxRow) error { _, err := e.svc.EnsureDesktop(ctx, r.ID, 0, 0); return err },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, longLived, "a")
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			r := e.use(st)
			e.sql(`UPDATE cloud_sandboxes SET access_token = '' WHERE id = $1`, r.ID)
			d := fake.New(fake.Options{Record: true, PTY: true, Desktop: true, Ports: true})
			t.Cleanup(d.Close)
			d.Inject(r.ProviderRef, map[string]string{"ton618.sandbox": r.ID})
			d.Expire(r.ProviderRef)
			time.Sleep(300 * time.Millisecond)
			e.svc = sandbox.New(sandbox.Options{Store: noWakeNote{e.store}, Config: e.cfg, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope(), ServerWSURL: "ws://test/ws/nodes",
				Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					if row.ID != r.ServiceID {
						return nil, sandbox.ErrUnsupported
					}
					return timedDriver{d, time.Time{}, time.Time{}, false}, nil
				}}})
			if err := e.svc.LoadServices(ctx); err != nil {
				t.Fatal(err)
			}
			if err := call(e, e.get(r.ID)); err == nil || d.State(r.ProviderRef) != sandbox.ProviderPaused {
				t.Fatalf("%v, and the sandbox is %s", err, d.State(r.ProviderRef))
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
