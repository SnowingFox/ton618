package sandbox_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// lookingSaver is a host where only the person can push. found is what a save sees when it looks.
type lookingSaver struct {
	*countingSaver
	found sandbox.Pushed
}

func (o *lookingSaver) WaitsForPerson(context.Context, []string) error {
	return sandbox.WaitsForPerson(onlyYou, sandbox.PushedUnknown, nil)
}
func (o *lookingSaver) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	_, _ = o.countingSaver.SaveWork(ctx, st, thread)
	return sandbox.SavedWork{}, sandbox.WaitsForPerson(onlyYou, o.found, nil)
}

const allPushed = "Everything was pushed when ton618 last looked. " + onlyYou

// allWasPushed has a sandbox whose save found everything pushed, and its person has read that. From now on there is new work.
func allWasPushed(t *testing.T) (*env, *lookingSaver, *fake.Driver, db.CloudSandboxRow) {
	t.Helper()
	e, sv, d, r := newFailingSaves(t, nil)
	sv.works()
	o := &lookingSaver{countingSaver: sv, found: sandbox.PushedAll}
	e.svc.SetWorkSaver(o)
	e.idle(r.ID)
	e.svc.Reconcile(context.Background())
	if r = e.get(r.ID); r.Error != allPushed {
		t.Fatalf("setup: %q", r.Error)
	}
	e.warned(r.ID)
	o.found = sandbox.PushedNot
	return e, o, d, r
}

// What a save found says nothing about work that came later. So nobody's new work is deleted while they read that everything
// was pushed: the text changes, and its 72 hours begin again.
func TestNewWorkIsNeverCalledPushed(t *testing.T) {
	for name, change := range map[string]func(e *env, r db.CloudSandboxRow){
		"woken, idle again":             func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.idle(r.ID); passes(e.svc, 2) },
		"woken, paused by hand":         func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByHand(r.ID) },
		"woken, paused by the provider": func(e *env, r db.CloudSandboxRow) { e.wake(r.ID); e.pauseByProvider(r) },
		"another turn, then Pause": func(e *env, r db.CloudSandboxRow) {
			st, err := e.ensure()
			if err != nil {
				e.t.Fatal(err)
			}
			r = e.use(st)
			e.svc.NotePush(context.Background(), r.ID, r.UseCount, "own", nil, false, nil) // its commits are pushed, and it isn't everything
			e.pauseByHand(r.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, d, r := allWasPushed(t)
			change(e, r)
			if got := e.get(r.ID); got.WarnedAt != nil { // they had read the old text long ago
				e.warned(r.ID)
			}
			e.setDate(r.ID, "-1 day")
			passes(e.svc, 4)
			got := e.get(r.ID)
			if got.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) == "" || got.WarnedAt != nil || got.StateReason != protocol.CloudStateWaits || got.Error == allPushed || got.Error == "" {
				t.Fatalf("at its date: %s, at the provider %q, warned %v, %s %q", got.State, d.State(r.ProviderRef), got.WarnedAt, got.StateReason, got.Error)
			}
			e.warned(r.ID)
			passes(e.svc, 3)
			if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled {
				t.Errorf("72 hours after they read the new text it is %s", got.State)
			}
		})
	}
	t.Run("nothing happened", func(t *testing.T) {
		e, o, _, r := allWasPushed(t)
		e.setDate(r.ID, "-1 day")
		passes(e.svc, 3)
		if got := e.get(r.ID); got.State != protocol.CloudSandboxKilled || o.count() != 1 {
			t.Errorf("it is %s after %d saves", got.State, o.count())
		}
	})
}

// One that can't be paused runs on, so each look before its end is a new one.
func TestARunningSandboxThatWaitsIsLookedAtBeforeItsEnd(t *testing.T) {
	for name, found := range map[string]sandbox.Pushed{"new work": sandbox.PushedNot, "nothing new": sandbox.PushedAll} {
		t.Run(name, func(t *testing.T) {
			e, sv, d, r := newFailingSaves(t, nil)
			sv.works()
			o := &lookingSaver{countingSaver: sv, found: sandbox.PushedAll}
			e.svc.SetWorkSaver(o)
			round := func() {
				t.Helper()
				e.sql(`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '1 second' WHERE id = $1 AND save_outcome = ''`, r.ID)
				e.idle(r.ID)
				d.FailNext("pause", errors.New("too many paused"))
				passes(e.svc, 1)
			}
			round()
			if got := e.get(r.ID); got.State != protocol.CloudSandboxRunning || got.Error != allPushed {
				t.Fatalf("setup: %s %q", got.State, got.Error)
			}
			e.warned(r.ID)
			o.found = found
			e.setDate(r.ID, "-1 day")
			round()
			round()
			got := e.get(r.ID)
			if found == sandbox.PushedAll {
				if got.State != protocol.CloudSandboxKilled {
					t.Errorf("it is %s %q, warned %v", got.State, got.Error, got.WarnedAt)
				}
				return
			}
			if got.State != protocol.CloudSandboxRunning || d.State(r.ProviderRef) == "" || got.WarnedAt != nil || got.Error != "Work in it isn't pushed. "+onlyYou {
				t.Errorf("it is %s %q, warned %v", got.State, got.Error, got.WarnedAt)
			}
		})
	}
}

// End looks first when the sandbox was awake since the last look.
func TestEndLooksAtNewWorkThatWaits(t *testing.T) {
	e, o, d, r := allWasPushed(t)
	e.wake(r.ID)
	e.pauseByHand(r.ID)
	if !e.svc.View(e.get(r.ID)).SavesFirst {
		t.Error("End doesn't promise to look first")
	}
	out, err := e.end(r.ID)
	var kept *sandbox.KeptError
	if !errors.As(err, &kept) || out.State != protocol.CloudSandboxPaused || d.State(r.ProviderRef) == "" || o.count() != 2 || out.Error != "Work in it isn't pushed. "+onlyYou {
		t.Fatalf("End: %v, %s %q after %d saves", err, out.State, out.Error, o.count())
	}
	if out, err = e.end(r.ID); err != nil || out.State != protocol.CloudSandboxKilled {
		t.Errorf("End again: %v, %s", err, out.State)
	}
}

// A Git host that wants no snapshot of its code gets none, also when somebody asks for one.
func TestNoSnapshotForAHostThatWantsNone(t *testing.T) {
	e := newEnv(t, nil, "a")
	e.svc.SetSetupRunner(&scrubRunner{})
	ctx := gitperson.With(context.Background(), "usr-owner")
	repo := sandbox.RepoInfo{Repo: "code.example.test/team/" + e.ws, DefaultBranch: "main", Enabled: true, NoSnapshots: true}
	if plan := e.svc.PlanSnapshots(ctx, projectOf(t, e, repo.Repo), e.ws, repo, sandbox.DefaultBranchNow{}); plan.ID != "" {
		t.Error("one is planned")
	}
	if _, err := e.svc.RebuildSnapshot(ctx, projectOf(t, e, repo.Repo), e.ws, repo, ""); !errors.Is(err, sandbox.ErrNoSnapshotsHere) {
		t.Errorf("rebuild: %v", err)
	}
	if _, err := e.store.GetProjectCloudSnapshot(ctx, projectOf(t, e, repo.Repo)); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("a record of one: %v", err)
	}
}
