package sandbox_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// versionDriver is a service whose sandboxes have a version of their settings, and whose user can't become root.
type versionDriver struct {
	*fake.Driver
	version *atomic.Int32 // of what Create makes now
	stop    *atomic.Bool  // the commands of a thread can be stopped
}

func (d versionDriver) Capabilities() sandbox.Capabilities {
	c := d.Driver.Capabilities()
	c.PTY, c.Isolation, c.RootApart, c.SettingsVersion = false, sandbox.IsolationGVisor, true, int(d.version.Load())
	return c
}
func (d versionDriver) Create(ctx context.Context, m sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	c, i, r, err := d.Driver.Create(ctx, m, spec)
	i.SettingsVersion = int(d.version.Load())
	return c, i, r, err
}
func (d versionDriver) Exec(ctx context.Context, m sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if strings.Contains(strings.Join(spec.Cmd, " "), "echo stopped") {
		if !d.stop.Load() {
			return sandbox.ExecResult{Stdout: "left\n"}, nil
		}
		return sandbox.ExecResult{Stdout: "stopped\n"}, nil
	}
	return d.Driver.Exec(ctx, m, c, spec)
}

// oldSandbox is a used one that sleeps, with everything saved and from before the new settings.
type oldSandbox struct {
	*env
	driver versionDriver
	saver  *countingSaver
	box    db.CloudSandboxRow
}

func newOldSandbox(t *testing.T) *oldSandbox {
	t.Helper()
	o := &oldSandbox{env: newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction, c.SaveRetryGap = sandbox.IdlePause, 1 }, "a"), saver: &countingSaver{}}
	o.driver = versionDriver{version: &atomic.Int32{}, stop: &atomic.Bool{}}
	o.driver.stop.Store(true)
	o.svc = o.serves(func(d *fake.Driver) sandbox.Driver { o.driver.Driver = d; return o.driver })
	o.saver.works()
	o.svc.SetWorkSaver(o.saver)
	st, err := o.ensure()
	if err != nil {
		t.Fatal(err)
	}
	o.box = o.use(st)
	o.sleep()
	o.driver.version.Store(1)
	return o
}

func (o *oldSandbox) sleep() {
	o.t.Helper()
	o.idle(o.box.ID)
	o.svc.Reconcile(context.Background())
	if o.box = o.get(o.box.ID); o.box.State != protocol.CloudSandboxPaused || o.box.SettingsVersion != 0 {
		o.t.Fatalf("setup: %s, version %d", o.box.State, o.box.SettingsVersion)
	}
}

// stays checks that the turn goes on in the old one, and that nothing ends it.
func (o *oldSandbox) stays(st *sandbox.Started, err error) {
	o.t.Helper()
	if err != nil || st.Row.ID != o.box.ID {
		o.t.Fatalf("the turn is in %+v, %v", st, err)
	}
	release, err := o.svc.HoldChecked(context.Background(), st, "turn", "")
	if err != nil {
		o.t.Fatalf("the turn can't begin: %v", err)
	}
	release(context.Background())
	if r := o.get(o.box.ID); r.State != protocol.CloudSandboxRunning || r.EndPermit != "" || o.driver.State(r.ProviderRef) == "" {
		o.t.Fatalf("the old one is %s, permit %q", r.State, r.EndPermit)
	}
}

func TestAMessageReplacesAnOlderSandbox(t *testing.T) {
	o := newOldSandbox(t)
	saves := o.saver.count()
	st, err := o.ensure()
	if err != nil || st.Row.ID == o.box.ID || st.Row.SettingsVersion != 1 || st.Resumed || st.CommandsStopped {
		t.Fatalf("the turn is in %+v, %v", st, err)
	}
	old := o.get(o.box.ID)
	if old.State != protocol.CloudSandboxKilled || old.EndPermit != db.CloudPermitReplaced || old.EndReason != protocol.CloudEndReplaced || o.driver.State(old.ProviderRef) != "" {
		t.Errorf("the old one is %s (%s), permit %q", old.State, old.EndReason, old.EndPermit)
	}
	if n := o.saver.count() - saves; n != 1 {
		t.Errorf("saved %d times before its end, want once", n)
	}
	// The new one is never replaced.
	o.use(st)
	o.idle(st.Row.ID)
	o.svc.Reconcile(context.Background())
	if again, err := o.ensure(); err != nil || again.Row.ID != st.Row.ID {
		t.Errorf("its next turn is in %+v, %v", again, err)
	}
}

// Nothing is deleted without a proof made right then, and the thread always has a sandbox to go on in.
func TestAnOlderSandboxStaysWithoutAProof(t *testing.T) {
	for name, tc := range map[string]struct {
		before func(o *oldSandbox)
		saves  int // more than before
	}{
		"the save fails":         {func(o *oldSandbox) { o.saver.err = errors.New("no connection") }, 1},
		"it may not push":        {func(o *oldSandbox) { o.saver.err = sandbox.ErrNoAccess }, 1},
		"a file is never saved":  {func(o *oldSandbox) { o.saver.saved = sandbox.SavedWork{Complete: true, NotSaved: []string{".env"}} }, 1},
		"nothing proves it":      {func(o *oldSandbox) { o.saver.saved = sandbox.SavedWork{Doubt: "there is a stash"} }, 1},
		"its commands go on":     {func(o *oldSandbox) { o.driver.stop.Store(false) }, 0},
		"no service takes a new": {func(o *oldSandbox) { o.driver.version.Store(0) }, 0},
		"its last save was refused": {func(o *oldSandbox) {
			o.sql(`UPDATE cloud_sandboxes SET save_outcome = 'refused' WHERE id = $1`, o.box.ID)
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOldSandbox(t)
			tc.before(o)
			saves := o.saver.count()
			st, err := o.ensure()
			o.stays(st, err)
			if n := o.saver.count() - saves; n != tc.saves {
				t.Errorf("%d more saves, want %d", n, tc.saves)
			}
		})
	}
}

// Only a message replaces it. A preview, a click on Resume or its last save find the old one.
func TestOnlyAMessageReplacesAnOlderSandbox(t *testing.T) {
	ctx := context.Background()
	o := newOldSandbox(t)
	st, err := o.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: o.ws, ThreadID: o.thread.ID})
	o.stays(st, err)
	o.sleep()
	if r, err := o.svc.Resume(ctx, o.box.ID, person); err != nil || r.ID != o.box.ID {
		t.Fatal(err)
	}
	// And a turn on one that runs already doesn't stop what it does.
	st, err = o.ensure()
	o.stays(st, err)
	if st.CommandsStopped {
		t.Error("its commands were stopped")
	}
}

// Somebody uses it between the save and the end: the database refuses the end.
func TestAnOlderSandboxInUseIsNotReplaced(t *testing.T) {
	o := newOldSandbox(t)
	use := &usedDuringSave{countingSaver: o.saver, during: func() {
		if _, err := o.store.UseCloudSandbox(context.Background(), o.box.ID); err != nil {
			t.Error(err)
		}
	}}
	o.svc.SetWorkSaver(use)
	st, err := o.ensure()
	o.stays(st, err)
	if !st.CommandsStopped {
		t.Error("nobody is told that its commands were stopped")
	}
}

type usedDuringSave struct {
	*countingSaver
	during func()
}

func (h *usedDuringSave) SaveWork(ctx context.Context, st *sandbox.Started, thread string) (sandbox.SavedWork, error) {
	h.during()
	return h.countingSaver.SaveWork(ctx, st, thread)
}

// The permit itself: only for a sandbox with older settings, right after a save that proved everything, and with nobody in it.
func TestThePermitToReplace(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change string
		ok     bool
	}{
		"as it has to be":       {`UPDATE cloud_sandboxes SET settings_version = 0 WHERE id = $1`, true},
		"new settings":          {`UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, false},
		"used since the save":   {`UPDATE cloud_sandboxes SET use_count = use_count + 1 WHERE id = $1`, false},
		"the save is old":       {`UPDATE cloud_sandboxes SET save_until = NOW() - INTERVAL '6 minutes' WHERE id = $1`, false},
		"the save proves less":  {`UPDATE cloud_sandboxes SET save_outcome = 'unproven' WHERE id = $1`, false},
		"no save":               {`UPDATE cloud_sandboxes SET save_outcome = '' WHERE id = $1`, false},
		"a turn holds it":       {`INSERT INTO cloud_sandbox_holds (sandbox_id, server, hold, holder) VALUES ($1, 'another', 1, 'turn')`, false},
		"others worked there":   {`INSERT INTO cloud_sandbox_members (sandbox_id, thread_id, left_at) VALUES ($1, 'gone', NOW())`, false},
		"it sleeps":             {`UPDATE cloud_sandboxes SET state = 'paused' WHERE id = $1`, false},
		"it belongs to nobody":  {`UPDATE cloud_sandboxes SET spare = TRUE WHERE id = $1`, false},
		"another operation":     {`UPDATE cloud_sandboxes SET op_until = NOW() + INTERVAL '1 minute' WHERE id = $1`, false},
		"a build of a snapshot": {`UPDATE cloud_sandboxes SET kind = 'prebuild' WHERE id = $1`, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOldSandbox(t)
			st, err := o.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: o.ws, ThreadID: o.thread.ID})
			if err != nil {
				t.Fatal(err)
			}
			o.sql(`UPDATE cloud_sandboxes SET save_use = use_count, save_outcome = 'saved', save_until = NOW() WHERE id = $1`, st.Row.ID)
			o.sql(tc.change, st.Row.ID)
			_, err = o.store.PermitCloudSandboxEnd(ctx, st.Row.ID, -1, db.CloudPermitReplaced, db.CloudDiskUse{}, db.CloudSandboxPatch{}, nil)
			if (err == nil) != tc.ok || !tc.ok && !errors.Is(err, db.ErrCloudNoPermit) {
				t.Errorf("%v, want it permitted: %v", err, tc.ok)
			}
		})
	}
}

// What a person reads says what they need.
func TestWhatIsSaidAboutAnOlderSandbox(t *testing.T) {
	o := newOldSandbox(t)
	if why := o.svc.TerminalProblem(o.box); !errors.Is(why, sandbox.ErrNoTerminalHere) || !strings.Contains(why.Error(), "a new sandbox is needed") {
		t.Errorf("%v", why)
	}
}
