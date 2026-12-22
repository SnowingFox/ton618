package sandbox_test

import (
	"context"
	"errors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A wake that the provider refuses without a clear answer (503: its host is low on disk) is no use and no new pause.
// The provider goes on counting from the old one, so the date must not move.
func TestAFailedWakeDoesNotMoveTheDate(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction, c.CircuitAfter = sandbox.IdlePause, 100 }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r, d := e.use(st), e.drivers[st.Row.ServiceID]
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	e.setDate(r.ID, "20 minutes")
	date := *e.get(r.ID).KeepUntil
	for range 3 {
		d.FailNext("connect", &sandbox.ProviderError{Op: "resume", Status: 503, Kind: sandbox.ErrRetryable})
		if _, err := e.ensure(); err == nil {
			t.Fatal("the wake worked")
		}
		e.svc.Reconcile(ctx)
		if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || !got.KeepUntil.Equal(date) {
			t.Fatalf("sandbox %s, kept until %s, want %s", got.State, got.KeepUntil.Format(time.RFC3339), date.Format(time.RFC3339))
		}
	}
}

// After its date no shell, edit or turn gets in, also beside a turn that still runs and when the date passes during a start.
func TestNothingNewAfterTheDate(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"use", "secondTurn", "crossDuringStart"} {
		t.Run(name, func(t *testing.T) {
			e, _, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			st, err := e.ensure()
			if err != nil {
				t.Fatal(err)
			}
			if name == "secondTurn" {
				release, err := e.svc.HoldChecked(ctx, st, "first", "first")
				if err != nil {
					t.Fatal(err)
				}
				defer release(ctx)
			}
			e.setDate(r.ID, "-1 minute")
			if name == "use" {
				if err = e.svc.Use(ctx, r.ID); err == nil {
					t.Errorf("interactive use admitted, uses=%d", e.get(r.ID).UseCount)
				}
				return
			}
			if name == "secondTurn" {
				st, err = e.ensure()
				if err != nil || st.Row.ID != r.ID {
					return
				}
			}
			release, err := e.svc.HoldChecked(ctx, st, "next", "next")
			if err == nil {
				release(ctx)
				t.Errorf("new turn admitted on expired disk, uses=%d", e.get(r.ID).UseCount)
			}
		})
	}
}

// Nor does a person wake it.
func TestNoWakeAfterTheDate(t *testing.T) {
	ctx := context.Background()
	e, _, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	if _, err := e.svc.Pause(ctx, r.ID, person, "manual"); err != nil {
		t.Fatal(err)
	}
	e.setDate(r.ID, "-1 minute")
	got, err := e.svc.Resume(ctx, r.ID, person)
	if err == nil && got.State == protocol.CloudSandboxRunning {
		t.Errorf("resumed expired disk, keep until=%v", got.KeepUntil)
	}
}

// Opening a thread wakes its sandbox. The date counts from the last use, so it stays.
func TestOpeningAThreadDoesNotMoveTheDate(t *testing.T) {
	ctx := context.Background()
	e, _, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	if _, err := e.svc.Pause(ctx, r.ID, person, "manual"); err != nil {
		t.Fatal(err)
	}
	e.setDate(r.ID, "10 minutes")
	prior := e.get(r.ID)
	if _, err := e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}, person); err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.Pause(ctx, r.ID, person, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if out.UseCount == prior.UseCount && out.KeepUntil.After(*prior.KeepUntil) {
		t.Errorf("opening only, use count %d, date moved by %v", out.UseCount, out.KeepUntil.Sub(*prior.KeepUntil))
	}
}

// The push at the end of a turn failed, for whatever reason: the thread shows that and the date at once.
func TestAnyFailedPushSetsTheDate(t *testing.T) {
	ctx := context.Background()
	e, _, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	e.svc.NotePush(ctx, r.ID, r.UseCount, "topic", nil, false, errors.New("remote unavailable"))
	cur := e.get(r.ID)
	if cur.StateReason != protocol.CloudStateNotPushed || cur.KeepUntil == nil {
		t.Errorf("failed turn save leaves reason=%q date=%v", cur.StateReason, cur.KeepUntil)
	}
}

// The provider paused by itself and the server saw it days later. The date counts from the pause.
func TestAPauseSeenLateDoesNotPromiseMore(t *testing.T) {
	ctx := context.Background()
	day := 24 * time.Hour
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.PausedRetention = 7 * day }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	d := e.drivers[r.ServiceID]
	if _, _, err := d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef); err != nil {
		t.Fatal(err)
	}
	pausedBy := time.Now()
	// The provider paused independently, and the server next sees it five days later.
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Scope: e.svc.Scope(), Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes", Clock: func() time.Time { return pausedBy.Add(5 * day) }, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
		if row.ID != r.ServiceID {
			return nil, errors.New("test mismatch")
		}
		return d, nil
	}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	svc.Reconcile(ctx)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxPaused || got.KeepUntil == nil {
		t.Fatalf("bad setup %s %v", got.State, got.KeepUntil)
	}
	if delay := got.KeepUntil.Sub(pausedBy); delay > 9*day {
		t.Errorf("shown date is %v after actual pause, provider retention only 216h", delay)
	}
}
