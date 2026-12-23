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

// noAnswer is a provider call that may or may not have taken effect.
func noAnswer() error {
	return &sandbox.ProviderError{Op: "pause sandbox", Message: "timed out", Kind: sandbox.ErrRetryable}
}

// The answer to a pause got lost. When the provider says that the sandbox is paused, that is the answer.
// Otherwise it stays "pausing" and nobody uses it as it is: the next pass repeats the pause, or the next
// turn does and then wakes it.
func TestPauseWithoutAnAnswer(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct{ tookEffect, turnComes bool }{
		"it took effect":           {true, false},
		"it did not, a pass comes": {false, false},
		"it did not, a turn comes": {false, true},
	} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			svc, hook := e.sweeper(e.store)
			hook.pauseAnswer = func() error {
				if tc.tookEffect {
					_, _, _ = d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef)
				}
				return noAnswer()
			}
			_, err := svc.Pause(ctx, r.ID, person, "user")
			got := e.get(r.ID)
			if tc.tookEffect {
				if err != nil || got.State != protocol.CloudSandboxPaused {
					t.Fatalf("sandbox %s, %v, want paused", got.State, err)
				}
				return
			}
			if err == nil || got.State != protocol.CloudSandboxPausing || got.OpOpen {
				t.Fatalf("sandbox %s, claimed %v, %v, want it to stay pausing until that is clear", got.State, got.OpOpen, err)
			}
			if tc.turnComes {
				if st, err := e.ensure(); err != nil || st.Row.ID != r.ID || !st.Resumed || d.State(r.ProviderRef) != sandbox.ProviderRunning {
					t.Fatalf("the turn = %+v, %v, want the same sandbox paused and then woken", st, err)
				}
				return
			}
			e.svc.Reconcile(ctx)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused {
				t.Fatalf("sandbox %s, provider %s, want paused", got.State, d.State(r.ProviderRef))
			}
		})
	}
}

// The provider answers a pause with a conflict. When it is paused already, because an earlier request worked and nobody heard
// the answer, the row says paused too (TH-2662). When it still runs, the pause was refused, and the row says why.
func TestPauseAnsweredWithAConflict(t *testing.T) {
	ctx := context.Background()
	for name, paused := range map[string]bool{"it is paused already": true, "it still runs": false} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, proven)
			svc, hook := e.sweeper(e.store)
			hook.pauseAnswer = func() error {
				if paused {
					_, _, _ = d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef)
				}
				return &sandbox.ProviderError{Op: "pause sandbox", Status: 409, Message: "conflict", Kind: sandbox.ErrConflict}
			}
			_, err := svc.Pause(ctx, r.ID, person, "user")
			want := protocol.CloudSandboxRunning
			if paused {
				want = protocol.CloudSandboxPaused
			}
			if got := e.get(r.ID); got.State != want || (err == nil) != paused || (got.PauseError == "") != paused {
				t.Fatalf("sandbox %s, pause error %q, %v, want %s", got.State, got.PauseError, err, want)
			}
		})
	}
}

// expireOperation is the time an open operation gets before another server may look into it.
func (e *env) expireOperation(id string) {
	e.sql(`UPDATE cloud_sandboxes SET op_until = NOW() - INTERVAL '1 second' WHERE id = $1`, id)
}

// The answer to a pause comes so late that another server has settled it and woken the sandbox for a turn:
// the late answer changes nothing.
func TestLatePauseAnswerChangesNothing(t *testing.T) {
	ctx := context.Background()
	for name, late := range map[string]error{"it worked": nil, "it was refused": errors.New("too many paused")} {
		t.Run(name, func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			svc, hook := e.sweeper(e.store)
			hook.pauseAnswer = func() error {
				_, _, _ = d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef)
				e.expireOperation(r.ID)
				e.svc.Reconcile(ctx) // another server settles it
				e.work()             // and a turn wakes the sandbox
				return late
			}
			_, _ = svc.Pause(ctx, r.ID, person, "user")
			got := e.get(r.ID)
			if got.State != protocol.CloudSandboxRunning || got.BusyHolder == "" || d.State(r.ProviderRef) != sandbox.ProviderRunning {
				t.Fatalf("sandbox %s, busy %q, provider %s, want the turn untouched", got.State, got.BusyHolder, d.State(r.ProviderRef))
			}
		})
	}
}

// A turn that comes while a pause is on its way waits for it and then wakes the sandbox.
func TestTurnWaitsForAnOpenPause(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	svc, hook := e.sweeper(e.store)
	started := make(chan *sandbox.Started, 1)
	hook.pauseAnswer = func() error {
		go func() { st, _ := e.ensure(); started <- st }()
		select {
		case <-started:
			t.Error("the turn started before the pause was over")
		case <-time.After(300 * time.Millisecond):
		}
		_, _, err := d.Pause(ctx, sandbox.CallMeta{}, r.ProviderRef)
		return err
	}
	if _, err := svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	select {
	case st := <-started:
		if st == nil || st.Row.ID != r.ID || !st.Resumed {
			t.Fatalf("started %+v, want the same sandbox woken", st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
}

// The server died while it woke or paused a sandbox: another one settles it from what the provider says.
func TestOpenOperationOfADeadServer(t *testing.T) {
	ctx := context.Background()
	for _, state := range []protocol.CloudSandboxState{protocol.CloudSandboxPausing, protocol.CloudSandboxResuming} {
		t.Run(string(state), func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			e.sql(`UPDATE cloud_sandboxes SET state = '`+string(state)+`', op_seq = op_seq + 1, op_until = NOW() + INTERVAL '1 minute' WHERE id = $1`, r.ID)
			e.svc.Reconcile(ctx)
			if got := e.get(r.ID); got.State != state {
				t.Fatalf("settled while its server may still be at it: %s", got.State)
			}
			e.expireOperation(r.ID)
			e.svc.Reconcile(ctx)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused {
				t.Fatalf("sandbox %s, provider %s, want paused and kept", got.State, d.State(r.ProviderRef))
			}
			if st, err := e.ensure(); err != nil || st.Row.ID != r.ID {
				t.Fatalf("the next turn = %+v, %v, want the same sandbox", st, err)
			}
		})
	}
}

// pausingStore lets another server begin a pause right after a use was counted.
type pausingStore struct{ *db.DB }

func (st pausingStore) TakeCloudHold(ctx context.Context, h db.CloudHold, use bool) (db.CloudSandboxRow, error) {
	id := h.SandboxID
	r, err := st.DB.TakeCloudHold(ctx, h, use)
	if err != nil {
		return r, err
	}
	// A second server claims a pause after incrementing use but before the first server acquires its lease.
	d := time.Minute
	_, err = st.TransitionCloudSandbox(ctx, id, r.StateVersion, protocol.CloudSandboxPausing, db.CloudSandboxPatch{ClaimFor: &d}, nil)
	if err != nil {
		return r, err
	}
	return st.DB.GetCloudSandbox(ctx, id)
}

// A turn gets its lease and counts its use in one step, or not at all.
func TestNoLeaseDuringAPause(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	svc, _ := e.sweeper(pausingStore{e.store})
	release, err := svc.HoldChecked(ctx, st, "turn", "turn")
	if err == nil {
		got := e.get(st.Row.ID)
		release(ctx)
		t.Errorf("turn got a lease during %s, claim open=%t", got.State, got.OpOpen)
	}
	var holds int
	if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandbox_holds WHERE sandbox_id = $1`, st.Row.ID).Scan(&holds); err != nil || holds != 0 {
		t.Errorf("%d holds are left (%v)", holds, err)
	}
}

// However often the answer is unclear: a pause that comes late must find nobody at work.
func TestAPauseStaysOpenUntilItsAnswerIsClear(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.CircuitAfter = 20; c.IdleAction = sandbox.IdlePause }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	r := e.use(st)
	e.idle(r.ID)
	svc, hook := e.sweeper(e.store)
	for i := 0; i < 2; i++ {
		hook.pauseAnswer = noAnswer
		svc.Reconcile(ctx)
	}
	got := e.get(r.ID)
	if got.State == protocol.CloudSandboxRunning && got.KeepUntil == nil {
		t.Errorf("two uncertain provider answers, state=%s claim=%t pause error=%q keep until=%v", got.State, got.OpOpen, got.PauseError, got.KeepUntil)
	}
}
