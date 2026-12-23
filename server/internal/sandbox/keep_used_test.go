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

// proven is a save with a proof that nothing is left.
var proven = fixedSaver{saved: sandbox.SavedWork{Branch: "ton/x", Commit: "0123456789abcdef", Complete: true}}

// fixedSaver is a save with a given outcome.
type fixedSaver struct {
	saved sandbox.SavedWork
	err   error
}

func (s fixedSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return s.saved, s.err
}

// newUsedEnv has a running, idle sandbox that a turn has used.
func newUsedEnv(t *testing.T, action sandbox.IdleAction, save fixedSaver) (*env, *fake.Driver, db.CloudSandboxRow) {
	t.Helper()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = action }, "a")
	e.svc.SetWorkSaver(save)
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	return e, e.drivers[st.Row.ServiceID], e.use(st)
}

// wantDisk checks that the provider still has the sandbox after a few passes.
func (e *env) wantDisk(d *fake.Driver, r db.CloudSandboxRow) {
	e.t.Helper()
	for range 3 {
		e.svc.Reconcile(context.Background())
	}
	if d.State(r.ProviderRef) == "" {
		got := e.get(r.ID)
		e.t.Fatalf("the disk is gone: sandbox %s (%s), events %v", got.State, got.EndReason, eventTypes(e.events(r.ID)))
	}
}

// No save proves that nothing is lost, so none allows a deletion (TON-362). Whatever ends a used sandbox
// without a person's decision keeps its disk.
func TestUsedSandboxKeepsItsDisk(t *testing.T) {
	ctx := context.Background()
	saves := map[string]fixedSaver{
		"pushed":   {saved: sandbox.SavedWork{Branch: "ton/x", Commit: "0123456789abcdef", Complete: true}},
		"unproven": {saved: sandbox.SavedWork{Branch: "ton/x"}},
		"failed":   {err: errors.New("the sandbox's agent is not connected")},
	}
	ends := map[string]func(e *env, r db.CloudSandboxRow){
		"idle": func(e *env, r db.CloudSandboxRow) { e.idle(r.ID) },
		"longest run": func(e *env, r db.CloudSandboxRow) {
			e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, r.ID)
		},
		"moved":    func(e *env, _ db.CloudSandboxRow) { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndMoved) },
		"archived": func(e *env, _ db.CloudSandboxRow) { e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest) },
	}
	for _, action := range []sandbox.IdleAction{sandbox.IdleEnd, sandbox.IdlePause} {
		for endName, end := range ends {
			for saveName, save := range saves {
				t.Run(string(action)+"/"+endName+"/"+saveName, func(t *testing.T) {
					e, d, r := newUsedEnv(t, action, save)
					end(e, r)
					e.wantDisk(d, r)
				})
			}
		}
	}
}

// A row that an older server left as killing or killed says nothing about the disk: its key may have been
// refused. The new server keeps what the provider still has.
func TestRowsOfAnOlderServerKeepTheirDisk(t *testing.T) {
	for _, state := range []protocol.CloudSandboxState{protocol.CloudSandboxKilling, protocol.CloudSandboxKilled} {
		t.Run(string(state), func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			// Written before the upgrade: the guard was not there yet.
			e.sql(`UPDATE cloud_sandboxes SET use_count = 0, state = '`+string(state)+`', end_reason = 'idle', updated_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, r.ID)
			e.sql(`UPDATE cloud_sandboxes SET use_count = 1 WHERE id = $1`, r.ID)
			e.wantDisk(d, r)
		})
	}
}

// An upgrade finds sandboxes in every state, without a use count, a claim or a date. None loses its disk, and
// each gets a date.
func TestUpgradeKeepsEverySandbox(t *testing.T) {
	ctx := context.Background()
	for _, state := range []protocol.CloudSandboxState{protocol.CloudSandboxRunning, protocol.CloudSandboxPaused, protocol.CloudSandboxPausing, protocol.CloudSandboxResuming} {
		t.Run(string(state), func(t *testing.T) {
			e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
			if state == protocol.CloudSandboxPaused {
				if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
					t.Fatal(err)
				}
			}
			e.sql(`UPDATE cloud_sandboxes SET state = '`+string(state)+`', use_count = 1, last_used_at = NOW() - INTERVAL '30 minutes', op_seq = 0, op_until = NULL, saved_at = NULL,
				expires_at = NOW() + INTERVAL '1 minute', updated_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, r.ID)
			e.wantDisk(d, r)
			want := protocol.CloudSandboxPaused
			if state == protocol.CloudSandboxRunning {
				want = state
			}
			if got := e.get(r.ID); got.State != want || (want == protocol.CloudSandboxPaused && got.KeepUntil == nil) {
				t.Fatalf("sandbox %s, date %v, want %s", got.State, got.KeepUntil, want)
			}
			if st, err := e.ensure(); err != nil || st.Row.ID != r.ID {
				t.Fatalf("the next message must get the same sandbox: %+v, %v", st, err)
			}
		})
	}
}

// A used sandbox that can't be woken, because its agent doesn't come up, keeps its disk.
func TestFailedWakeKeepsAUsedDisk(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.IdlePause, fixedSaver{})
	if _, err := e.svc.Pause(ctx, r.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	d.FailNext("connect", errors.New("no answer"))
	if _, err := e.ensure(); err == nil {
		t.Fatal("the wake worked")
	}
	e.wantDisk(d, r)
}

// At its timeout a provider without pause can only delete. So it gets no sandbox for work.
func TestNoSandboxWhereTheProviderCannotPause(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.TurnLeaseTTL = 800 * time.Millisecond }, "a")
	svc, hook := e.sweeper(e.store)
	hook.noPause = true
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "test-turn", SkipAgentBootstrap: true})
	if err != nil {
		t.Log("correctly refused unsafe creation", err)
		return
	}
	if err = svc.Use(ctx, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	// No reconciler or further calls, as when the server goes down.
	time.Sleep(1200 * time.Millisecond)
	r := e.get(st.Row.ID)
	if hook.State(r.ProviderRef) == "" {
		t.Errorf("provider discarded disk after TTL, uses=%d permit=%q date=%v db=%s", r.UseCount, r.EndPermit, r.KeepUntil, r.State)
	}
}

// lostReplyStore publishes a created sandbox, lets another server use it, and then loses the answer.
type lostReplyStore struct {
	*db.DB
	other *env
	used  db.CloudSandboxRow
}

func (s *lostReplyStore) TransitionCloudSandbox(ctx context.Context, id string, v int64, to protocol.CloudSandboxState, p db.CloudSandboxPatch, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	r, err := s.DB.TransitionCloudSandbox(ctx, id, v, to, p, ev)
	if err != nil || to != protocol.CloudSandboxRunning || ev == nil || ev.Type != protocol.CloudEventCreated {
		return r, err
	}
	st, err := s.other.ensure()
	if err != nil || st.Row.ID != id {
		s.other.t.Fatalf("second server ensure failed: %v", err)
	}
	s.used = s.other.use(st)
	return db.CloudSandboxRow{}, errors.New("post-commit read unavailable")
}

// A create was stored, but its server never learned that. It must not clean up: somebody may use the sandbox already.
func TestCreateWhoseAnswerIsLostKeepsTheDisk(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	store := &lostReplyStore{DB: e.store, other: e}
	svc, d := e.sweeper(store)
	_, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "create", SkipAgentBootstrap: true})
	if store.used.UseCount == 0 {
		t.Fatalf("second service never used the disk: %v", err)
	}
	r := e.get(store.used.ID)
	if d.State(r.ProviderRef) == "" {
		t.Errorf("cleanup deleted the other service's disk, uses=%d permit=%q state=%s err=%v", r.UseCount, r.EndPermit, r.State, err)
	}
}

// seenNow is a sandbox as a person sees it at this moment, who doesn't count on a save.
func seenNow(t *testing.T, store *db.DB, id string) sandbox.Seen {
	t.Helper()
	r, err := store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox.Seen{Disk: r.Disk(), NoSave: true}
}
