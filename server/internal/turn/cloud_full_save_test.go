package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// refusedWork is a sandbox after a turn: a commit with .env, which no push publishes, and report.md for Drive.
type refusedWork struct {
	*cloudSideEnv
	t   *testing.T
	row db.CloudSandboxRow
}

func newRefusedWork(t *testing.T, drv turn.DriveSyncer, env, report bool) *refusedWork {
	t.Helper()
	ctx, dir := context.Background(), ""
	e := newCloudSideEnv(t, bareRemote(t), func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		var err error
		if report {
			err = errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "report.md"), []byte("the only copy"), 0o600))
		}
		if env {
			err = errors.Join(err, os.WriteFile(filepath.Join(req.Cwd, ".env"), []byte("SYNTHETIC_NOT_A_REAL_SECRET"), 0o600))
			gitT(t, req.Cwd, "add", "-f", ".env")
			gitT(t, req.Cwd, "commit", "-qm", "configuration")
		}
		return &harness.TurnOutcome{SessionID: "s"}, err
	})
	dir, e.f.mach.python = filepath.Join(e.f.mach.home, ".drive"), true
	th := e.f.store.threads["th-cloud"]
	th.CaptainID = "th-bot"
	e.f.store.threads[th.ID] = th
	e.f.store.threads["th-bot"] = protocol.Thread{ID: "th-bot", WorkspaceID: th.WorkspaceID, IsCaptain: true, Visibility: "workspace"}
	e.coord.SetDriveSyncer(drv)
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	r, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &refusedWork{cloudSideEnv: e, t: t, row: r}
}

func (w *refusedWork) read() db.CloudSandboxRow {
	w.t.Helper()
	r, err := w.pg.GetCloudSandbox(context.Background(), w.row.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	w.row = r
	return r
}

// seen is the person who sees the warning that the thread shows now.
func (w *refusedWork) seen() {
	w.t.Helper()
	if ok, err := w.svc.PersonWarned(context.Background(), w.read().Disk()); err != nil || !ok {
		w.t.Fatalf("the warning does not count: %v, %v", ok, err)
	}
}

// later lets the date pass, and 73 hours since the person saw a warning, if they did.
func (w *refusedWork) later() db.CloudSandboxRow {
	w.t.Helper()
	ctx := context.Background()
	if _, err := w.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET last_used_at = NOW() - keep_for - interval '1 day', warned_at = warned_at - interval '73 hours' WHERE id = $1", w.row.ID); err != nil {
		w.t.Fatal(err)
	}
	for range 3 {
		w.svc.Reconcile(ctx)
	}
	return w.read()
}

// Only a full save, which looks at Git and at Drive, may say what a sandbox's end costs. The push at the end of a turn
// only warns. A sandbox ends at its date when its person saw a warning that names everything.
func TestOnlyAFullSaveIsFinal(t *testing.T) {
	const git, report = "commits on this branch contain .env", "couldn't copy report.md to Drive"
	for name, tc := range map[string]struct {
		drive       turn.DriveSyncer
		env, report bool
		outcome     db.CloudSaveOutcome
		names       []string // in the warning after the full save
		again       bool     // the turn's own warning said all of it, so the first look counts
		ends        bool     // 73 hours after the person saw that warning
	}{
		"Git refused, Drive fine":         {quietDrive{}, true, false, db.CloudSaveRefused, []string{git}, true, true},
		"Git fine, Drive refused":         {quietDrive{}, false, true, db.CloudSaveRefused, []string{report}, false, true},
		"both refused":                    {quietDrive{}, true, true, db.CloudSaveRefused, []string{git, report}, false, true},
		"Git refused, Drive can still go": {folderInTheWay{}, true, true, db.CloudSaveNoResult, []string{git, report}, false, false},
		"Git fine, Drive can still go":    {folderInTheWay{}, false, true, db.CloudSaveNoResult, []string{report}, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newRefusedWork(t, tc.drive, tc.env, tc.report)
			if w.row.SaveOutcome != db.CloudSaveNoResult || strings.Contains(w.row.Error, git) != tc.env {
				t.Fatalf("after the turn: outcome %q, warning %q", w.row.SaveOutcome, w.row.Error)
			}
			if tc.env {
				w.seen() // of the push alone
			}
			w.svc.EndThread(context.Background(), "th-cloud", protocol.CloudEndMoved)
			r := w.read()
			if r.SaveOutcome != tc.outcome {
				t.Errorf("after the full save: outcome %q, want %q", r.SaveOutcome, tc.outcome)
			}
			for _, name := range tc.names {
				if !strings.Contains(r.Error, name) {
					t.Errorf("the warning %q does not name %q", r.Error, name)
				}
			}
			if (r.WarnedAt != nil) != tc.again {
				t.Errorf("the look at the first warning counts: %v, want %v", r.WarnedAt != nil, tc.again)
			}
			if !tc.again {
				if r = w.later(); w.drv.State(r.ProviderRef) == "" {
					t.Fatalf("it ended although nobody saw %q", r.Error)
				}
				w.seen()
			}
			if r = w.later(); (w.drv.State(r.ProviderRef) == "") != tc.ends {
				t.Errorf("73 hours after the whole warning: provider %q, permit %q", w.drv.State(r.ProviderRef), r.EndPermit)
			}
		})
	}
}

// The person ends a running sandbox after the turn's own push was refused. They only know about Git, so the full save
// still runs first, and names the file for Drive.
func TestEndAfterARefusedPushSavesFirst(t *testing.T) {
	ctx, person := context.Background(), sandbox.Actor{Kind: protocol.CloudActorUser}
	w := newRefusedWork(t, quietDrive{}, true, true)
	if !w.svc.View(w.row).SavesFirst {
		t.Error("the app does not promise the save")
	}
	_, err := w.svc.Kill(ctx, w.row.ID, sandbox.Seen{Disk: w.row.Disk(), NoSave: true}, person, protocol.CloudEndRequest)
	if err == nil || !strings.Contains(err.Error(), "report.md") || w.drv.State(w.row.ProviderRef) == "" {
		t.Fatalf("the first End: %v, provider %q", err, w.drv.State(w.row.ProviderRef))
	}
	if _, err := w.svc.Kill(ctx, w.row.ID, seenNow(t, w.pg, w.row.ID), person, protocol.CloudEndRequest); err != nil || w.drv.State(w.row.ProviderRef) != "" {
		t.Fatalf("the End of a person who knows it: %v, provider %q", err, w.drv.State(w.row.ProviderRef))
	}
}

// The normal turn-end push refuses a commit. A separate report has a retryable
// Drive problem. Seeing the Git warning must not authorize losing the report (TH-2784's test for #358).
func TestTurnEndRefusalDoesNotHideDrive(t *testing.T) {
	ctx := context.Background()
	var dir string
	e := newCloudSideEnv(t, bareRemote(t), func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("the only copy"), 0600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(req.Cwd, ".env"), []byte("sample"), 0600); err != nil {
			return nil, err
		}
		gitT(t, req.Cwd, "add", "-f", ".env")
		gitT(t, req.Cwd, "commit", "-qm", "configuration")
		return &harness.TurnOutcome{SessionID: "s"}, nil
	})
	dir, e.f.mach.python = filepath.Join(e.f.mach.home, ".drive"), true
	th := e.f.store.threads["th-cloud"]
	th.CaptainID = "th-bot"
	e.f.store.threads[th.ID] = th
	e.f.store.threads["th-bot"] = protocol.Thread{ID: "th-bot", WorkspaceID: th.WorkspaceID, IsCaptain: true, Visibility: "workspace"}
	drv := &brokenDrive{}
	e.coord.SetDriveSyncer(drv)
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "write the report"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	r, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, ref := r.ID, r.ProviderRef
	read := func(stage string) {
		t.Helper()
		r, err = e.pg.GetCloudSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s state=%s use=%d outcome=%q tries=%d Drive attempts before reclaim=%d warning=%q permit=%q provider=%q", stage, r.State, r.UseCount, r.SaveOutcome, r.SaveTries, drv.failed.Load(), r.Error, r.EndPermit, e.drv.State(ref))
	}
	read("turn ended")
	e.svc.EndThread(ctx, th.ID, protocol.CloudEndMoved)
	read("paused")
	if !strings.Contains(r.Error, ".env") {
		t.Fatalf("expected refusal for .env, got %q", r.Error)
	}
	if ok, err := e.svc.PersonWarned(ctx, r.Disk()); err != nil || !ok {
		t.Fatalf("warned=%v err=%v", ok, err)
	}
	if _, err := e.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET last_used_at=NOW()-keep_for-interval '1 day',warned_at=NOW()-interval '73 hours' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		e.svc.Reconcile(ctx)
	}
	read("after date and warning")
	if e.drv.State(ref) == "" || r.State.Terminal() || r.EndPermit != "" {
		t.Error("the only copy of the report was on a disk that cleanup ended")
	}
	if drv.failed.Load() == 0 || !strings.Contains(r.Error, "report.md") {
		t.Error("the Drive save was skipped or omitted from the warning")
	}
}

// A sandbox that belongs to a side thread pushes nothing. That refusal looks at its Drive folder too.
func TestASideThreadsSandboxNamesItsDriveFiles(t *testing.T) {
	ctx := context.Background()
	e := newCloudSideEnv(t, bareRemote(t), nil)
	e.f.mach.python = true
	dir := filepath.Join(e.f.mach.home, ".drive")
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "report.md"), []byte("the only copy"), 0o600)); err != nil {
		t.Fatal(err)
	}
	cloudThreadRow(t, e.pg, e.wsID, "th-side")
	st, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.wsID, OwnerUserID: "u1", ThreadID: "th-side", Kind: protocol.CloudSandboxKindThread})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Use(ctx, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Hold(ctx, st, "side", "")(ctx)
	e.svc.EndThread(ctx, "th-side", protocol.CloudEndIdle)
	r, err := e.pg.GetCloudSandbox(ctx, st.Row.ID)
	if err != nil || r.SaveOutcome != db.CloudSaveRefused || !strings.Contains(r.Error, "report.md") || e.drv.State(r.ProviderRef) == "" {
		t.Errorf("outcome %q, warning %q, provider %q, %v", r.SaveOutcome, r.Error, e.drv.State(r.ProviderRef), err)
	}
}
