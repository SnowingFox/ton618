package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// countingSaver fails every save until fixed, and counts them.
type countingSaver struct {
	mu    sync.Mutex
	calls int
	err   error
	saved sandbox.SavedWork
}

func (s *countingSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.saved, s.err
}

func (s *countingSaver) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *countingSaver) works() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.saved = nil, sandbox.SavedWork{Branch: "ton/x", Commit: "0123456789abcdef", Complete: true}
}

// newFailingSaves has a used, idle sandbox whose saves fail with err.
func newFailingSaves(t *testing.T, err error) (*env, *countingSaver, *fake.Driver, db.CloudSandboxRow) {
	t.Helper()
	e := newEnv(t, func(c *sandbox.Config) {
		longLived(c)
		c.IdleAction = sandbox.OnTimeoutKill
		c.SaveRetryGap = time.Millisecond
	}, "a")
	sv := &countingSaver{err: err}
	e.svc.SetWorkSaver(sv)
	st, serr := e.ensure()
	if serr != nil {
		t.Fatal(serr)
	}
	return e, sv, e.drivers[st.Row.ServiceID], e.use(st)
}

func (e *env) wantTries(sv *countingSaver, want int, when string) {
	e.t.Helper()
	if got := sv.count(); got != want {
		e.t.Fatalf("%s: %d saves, want %d", when, got, want)
	}
}

func (e *env) near(id string, left string) {
	e.sql(`UPDATE cloud_sandboxes SET keep_until = NOW() + $2::interval, expires_at = CASE WHEN state = 'paused' THEN NOW() + $2::interval ELSE NOW() - INTERVAL '1 minute' END WHERE id = $1`, id, left)
}

var errNoAgent = errors.New("the sandbox's agent is not connected")

// Three tries for the work of one use, whatever ends the sandbox and whichever server does it (TON-362).
func TestSaveTriesAreShared(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newFailingSaves(t, errNoAgent)
	d.FailNext("pause", errors.New("too many paused"), errors.New("too many paused"))
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.wantTries(sv, 3, "idle")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.SaveTries != 3 || got.PauseError == "" {
		t.Fatalf("sandbox %s, %d tries, pause error %q", got.State, got.SaveTries, got.PauseError)
	}
	// Another server, another reason.
	other, _ := e.sweeper(e.store)
	other.SetWorkSaver(sv)
	e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, r.ID)
	other.Reconcile(ctx)
	e.wantTries(sv, 3, "the longest run on another server")
	e.svc.EndThread(ctx, e.thread.ID, protocol.CloudEndRequest)
	e.wantTries(sv, 3, "archived")
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxPaused || got.StateReason != protocol.CloudStateNotPushed || got.Error != "Not saved: "+errNoAgent.Error() || got.PauseError != "" {
		t.Fatalf("sandbox %s, reason %q, error %q, pause error %q", got.State, got.StateReason, got.Error, got.PauseError)
	}

	// A new use is new work: it gets its own tries.
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	e.use(st)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.wantTries(sv, 6, "after another turn")
}

func TestASaveThatWorksStartsTheCountAgain(t *testing.T) {
	e, sv, _, r := newFailingSaves(t, errNoAgent)
	sv.works()
	e.idle(r.ID)
	e.svc.Reconcile(context.Background())
	e.wantTries(sv, 1, "idle")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.SaveTries != 0 || got.StateReason != "" {
		t.Fatalf("sandbox %s, %d tries, reason %q", got.State, got.SaveTries, got.StateReason)
	}
}

// A refusal gives the same answer every time.
func TestARefusedPushIsNotTriedAgain(t *testing.T) {
	ctx := context.Background()
	for _, why := range []error{sandbox.SecretsInCommits([]string{".env"}), sandbox.ErrProtectedBranch} {
		e, sv, _, r := newFailingSaves(t, why)
		e.idle(r.ID)
		e.svc.Reconcile(ctx)
		e.near(r.ID, "1 minute")
		e.svc.Reconcile(ctx)
		e.wantTries(sv, 1, why.Error())
		if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.StateReason != protocol.CloudStateNotPushed {
			t.Fatalf("%v: sandbox %s, reason %q", why, got.State, got.StateReason)
		}
	}
}

// One last try before the date: the sandbox is woken for it, once, and paused again with the same date.
func TestLastSaveBeforeTheDate(t *testing.T) {
	ctx := context.Background()
	for name, works := range map[string]bool{"fails": false, "works": true} {
		t.Run(name, func(t *testing.T) {
			e, sv, d, r := newFailingSaves(t, errNoAgent)
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
			e.svc.Reconcile(ctx)
			e.wantTries(sv, 3, "long before the date")
			e.near(r.ID, "5 minutes")
			date := *e.get(r.ID).KeepUntil
			if works {
				sv.works()
			}
			for range 3 {
				e.svc.Reconcile(ctx)
			}
			e.wantTries(sv, 4, "near the date")
			got := e.get(r.ID)
			if got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) != sandbox.ProviderPaused {
				t.Fatalf("sandbox %s, provider %q", got.State, d.State(r.ProviderRef))
			}
			if works && (got.StateReason != "" || !got.KeepUntil.After(date)) {
				t.Fatalf("reason %q, date %v, want it settled", got.StateReason, got.KeepUntil)
			}
			if !works && (got.StateReason != protocol.CloudStateNotPushed || !got.KeepUntil.Equal(date)) {
				t.Fatalf("reason %q, date %v, want %v", got.StateReason, got.KeepUntil, date)
			}
		})
	}
}

// A wake that fails near the date is not repeated in every pass, and the date still ends the sandbox.
func TestLastSaveWhenTheWakeFails(t *testing.T) {
	ctx := context.Background()
	e, sv, d, r := newFailingSaves(t, errNoAgent)
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	e.near(r.ID, "5 minutes")
	d.FailNext("connect", errors.New("no answer"))
	for range 3 {
		e.svc.Reconcile(ctx)
	}
	e.wantTries(sv, 3, "after a wake that failed")
	if got := e.get(r.ID); got.State != protocol.CloudSandboxPaused || got.SaveTries != 3 {
		t.Fatalf("sandbox %s, %d tries", got.State, got.SaveTries)
	}
	e.sql(`UPDATE cloud_sandboxes SET keep_until = NOW() - INTERVAL '1 day' WHERE id = $1`, r.ID)
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRetention {
		t.Fatalf("sandbox %s (%s), want ended at its date", got.State, got.EndReason)
	}
}

// The provider refuses the pause for 25 hours: the sandbox runs on, with one date, and says why.
func TestPauseRefusedFor25Hours(t *testing.T) {
	ctx := context.Background()
	for _, action := range []sandbox.TimeoutAction{sandbox.OnTimeoutPause, sandbox.OnTimeoutKill} {
		t.Run(string(action), func(t *testing.T) {
			e, d, r := newUsedEnv(t, action, fixedSaver{err: errNoAgent})
			refuse := func() { d.FailNext("pause", errors.New("too many paused")) }
			refuse()
			e.idle(r.ID)
			e.svc.Reconcile(ctx)
			first := e.get(r.ID)
			if first.State != protocol.CloudSandboxRunning || first.KeepUntil == nil || first.PauseError == "" {
				t.Fatalf("sandbox %s, date %v, pause error %q", first.State, first.KeepUntil, first.PauseError)
			}
			e.sql(`UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, r.ID)
			for range 4 {
				refuse()
				e.idle(r.ID)
				e.svc.Reconcile(ctx)
				got := e.get(r.ID)
				if got.State != protocol.CloudSandboxRunning || d.State(r.ProviderRef) != sandbox.ProviderRunning || !got.KeepUntil.Equal(*first.KeepUntil) {
					t.Fatalf("sandbox %s (%s), provider %q, date %v, want %v", got.State, got.EndReason, d.State(r.ProviderRef), got.KeepUntil, first.KeepUntil)
				}
			}
		})
	}
}

// A provider that can't pause at all: a used sandbox runs on until its date and says why. Then it ends.
func TestProviderWithoutPauseKeepsRunning(t *testing.T) {
	ctx := context.Background()
	e, d, r := newUsedEnv(t, sandbox.OnTimeoutKill, fixedSaver{})
	svc, hook := e.sweeper(e.store)
	hook.noPause = true
	e.idle(r.ID)
	svc.Reconcile(ctx)
	got := e.get(r.ID)
	if got.State != protocol.CloudSandboxRunning || got.KeepUntil == nil || got.PauseError == "" || d.State(r.ProviderRef) != sandbox.ProviderRunning {
		t.Fatalf("sandbox %s (%s), date %v, pause error %q", got.State, got.EndReason, got.KeepUntil, got.PauseError)
	}
	e.near(r.ID, "-1 minute")
	svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || got.EndReason != protocol.CloudEndRetention {
		t.Fatalf("sandbox %s (%s), want ended at its date", got.State, got.EndReason)
	}
}

// Opening a thread wakes its sandbox. That alone is no use, so a sandbox made for it is not kept for days.
func TestWakingAloneIsNoUse(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = sandbox.OnTimeoutKill }, "a")
	r, err := e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}, person)
	if err != nil || e.get(r.ID).UseCount != 0 {
		t.Fatalf("%d uses after a wake, %v", e.get(r.ID).UseCount, err)
	}
	e.idle(r.ID)
	e.svc.Reconcile(ctx)
	if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled {
		t.Fatalf("sandbox %s, want ended", got.State)
	}
	// A shell in it is one.
	r, err = e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID}, person)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ResumeForInteractive(ctx, r.ID, person); err != nil || e.get(r.ID).UseCount != 1 {
		t.Fatalf("%d uses after a shell, %v", e.get(r.ID).UseCount, err)
	}
}

// A shell, a desktop or an edit in the browser is a use: an end that was decided before it is refused.
func TestUseCountsBrowserEdits(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, longLived, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if got := e.get(st.Row.ID); got.UseCount != 0 {
		t.Fatalf("%d uses before anybody used it", got.UseCount)
	}
	if err := e.svc.Use(ctx, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.get(st.Row.ID); got.UseCount != 1 {
		t.Fatalf("%d uses, want 1", got.UseCount)
	}
	if _, err := e.svc.Pause(ctx, st.Row.ID, person, "user"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Use(ctx, st.Row.ID); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("a use of a paused sandbox = %v", err)
	}
}

func (e *env) events(id string) []db.CloudEventRow {
	evs, err := e.store.ListCloudSandboxEvents(context.Background(), id, 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	return evs
}
