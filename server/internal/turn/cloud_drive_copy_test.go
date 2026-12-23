package turn_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type brokenDrive struct {
	turn.DriveSyncer
	failed atomic.Int32
}

func (d *brokenDrive) SyncSandboxPull(context.Context, target.ExecutionTarget, string, string, string) (int, error) {
	return 0, nil
}

func (d *brokenDrive) SyncSandboxBidirectional(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, int, error) {
	return 0, 0, errors.New("report could not be copied")
}

func (d *brokenDrive) SyncSandboxPush(_ context.Context, _ target.ExecutionTarget, dir, _, _, _, _ string) (int, error) {
	if _, err := os.Stat(filepath.Join(dir, "report.md")); err != nil {
		return 0, err
	}
	d.failed.Add(1)
	return 0, errors.New("report.md conflicts with a Drive folder")
}

// The only copy of a file for Drive is in the sandbox, because its upload fails. A clean Git checkout is no proof that
// everything is saved (TH-2784's test for #358).
func TestFailedDriveCopyKeepsTheSandbox(t *testing.T) {
	t.Run("End", func(t *testing.T) { checkFailedDriveCopy(t, false) })
	t.Run("cleanup", func(t *testing.T) { checkFailedDriveCopy(t, true) })
}

func checkFailedDriveCopy(t *testing.T, automatic bool) {
	ctx := context.Background()
	var dir string
	e := newCloudSideEnv(t, bareRemote(t), func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("the only copy of this report"), 0600); err != nil {
			return nil, err
		}
		return &harness.TurnOutcome{SessionID: "s"}, nil
	})
	dir = filepath.Join(e.f.mach.home, ".drive")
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
	got := r
	if automatic {
		e.svc.EndThread(ctx, th.ID, protocol.CloudEndMoved)
		paused, perr := e.pg.GetCloudSandbox(ctx, r.ID)
		if perr != nil || paused.State != protocol.CloudSandboxPaused {
			t.Fatalf("expected pause before cleanup: %s, %v", paused.State, perr)
		}
		if _, perr := e.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET last_used_at=NOW()-keep_for-interval '1 day' WHERE id=$1", r.ID); perr != nil {
			t.Fatal(perr)
		}
		for i := 0; i < 3; i++ {
			e.svc.Reconcile(ctx)
		}
		got, err = e.pg.GetCloudSandbox(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		got, err = e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
	}
	if drv.failed.Load() == 0 {
		t.Fatalf("setup: no Drive push was attempted for report.md, %v %s", err, got.State)
	}
	if got.SaveOutcome == "saved" || got.State.Terminal() || e.drv.State(r.ProviderRef) == "" {
		t.Errorf("Drive copy failed %d time(s), outcome=%q state=%q permit=%q provider=%q err=%v", drv.failed.Load(), got.SaveOutcome, got.State, got.EndPermit, e.drv.State(r.ProviderRef), err)
	}
}

// quietDrive copies nothing and reports no error, like a copy that skips a file.
type quietDrive struct{ turn.DriveSyncer }

func (quietDrive) SyncSandboxPull(context.Context, target.ExecutionTarget, string, string, string) (int, error) {
	return 0, nil
}

func (quietDrive) SyncSandboxBidirectional(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, int, error) {
	return 0, 0, nil
}

func (quietDrive) SyncSandboxPush(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, error) {
	return 0, nil
}

func (quietDrive) ClearDisallowedSandboxDrive(context.Context, target.ExecutionTarget, string, bool) (bool, error) {
	return false, nil
}

// folderInTheWay fails every copy for a reason that the person can repair.
type folderInTheWay struct{ quietDrive }

func (folderInTheWay) SyncSandboxBidirectional(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, int, error) {
	return 0, 0, fmt.Errorf("report.md: %w", drive.ErrFolderInTheWay)
}

func (folderInTheWay) SyncSandboxPush(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, error) {
	return 0, fmt.Errorf("report.md: %w", drive.ErrFolderInTheWay)
}

// joined fails every copy for these reasons.
type joined struct {
	quietDrive
	errs []error
}

func (j joined) SyncSandboxPush(context.Context, target.ExecutionTarget, string, string, string, string, string) (int, error) {
	return 0, errors.Join(j.errs...)
}

// Nobody can copy a file for Drive, because its thread has no captain. The sandbox still has its date: it ends there
// once its person saw the warning, which names the file, at least 72 hours before (TON-362).
func TestDriveFilesNobodyCanCopyHaveADate(t *testing.T) {
	ctx, dir := context.Background(), ""
	e := newCloudSideEnv(t, bareRemote(t), func(context.Context, harness.TurnRequest, harness.Callbacks) (*harness.TurnOutcome, error) {
		return &harness.TurnOutcome{SessionID: "s"}, errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "report.md"), []byte("only here"), 0o600))
	})
	dir, e.f.mach.python = filepath.Join(e.f.mach.home, ".drive"), true
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	r, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil {
		t.Fatal(err)
	}
	e.svc.EndThread(ctx, "th-cloud", protocol.CloudEndMoved)
	pass := func(change string) {
		t.Helper()
		if _, err := e.pg.Pool().Exec(ctx, "UPDATE cloud_sandboxes SET "+change+" WHERE id = $1", r.ID); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			e.svc.Reconcile(ctx)
		}
		if r, err = e.pg.GetCloudSandbox(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	pass("last_used_at = NOW() - keep_for - interval '1 day'")
	if e.drv.State(r.ProviderRef) == "" || r.SaveOutcome != db.CloudSaveRefused || r.StateReason != protocol.CloudStateNotPushed || r.Error != "Not saved: couldn't copy report.md to Drive" {
		t.Fatalf("after its date, nobody warned: provider %q, outcome %q, %s %q", e.drv.State(r.ProviderRef), r.SaveOutcome, r.StateReason, r.Error)
	}
	if ok, err := e.svc.PersonWarned(ctx, r.Disk()); err != nil || !ok {
		t.Fatalf("the warning does not count: %v, %v", ok, err)
	}
	pass("warned_at = NOW() - interval '71 hours'")
	if e.drv.State(r.ProviderRef) == "" {
		t.Fatal("it ended 71 hours after the warning")
	}
	pass("warned_at = NOW() - interval '73 hours'")
	if e.drv.State(r.ProviderRef) != "" || r.EndPermit != db.CloudPermitDate {
		t.Fatalf("73 hours after the warning: provider %q, permit %q", e.drv.State(r.ProviderRef), r.EndPermit)
	}
}

// What a save says about files for Drive that are only in the sandbox. The branch is pushed in every case. While
// another try can still copy one of them there is no result, and nothing ends by itself.
func TestDriveFilesCountInASave(t *testing.T) {
	const report = "report.md"
	big := fmt.Errorf("report.md: %w (1 bytes)", drive.ErrTooLarge)
	for name, tc := range map[string]struct {
		syncer  turn.DriveSyncer
		captain string
		file    string // in .drive
		outcome string // of the first End
		says    string // to the person
	}{
		"no Drive folder":              {folderInTheWay{}, "th-bot", "", "saved", ""},
		"a failed copy":                {folderInTheWay{}, "th-bot", report, "", "Not saved: couldn't copy report.md to Drive: there is a folder with the same name. "},
		"over 100 MiB":                 {joined{errs: []error{big}}, "th-bot", report, "refused", "couldn't copy report.md to Drive: a file there can have 100 MiB at most"},
		"over 100 MiB, and no network": {joined{errs: []error{big, errors.New("no network")}}, "th-bot", report, "", "couldn't copy report.md to Drive: a file there can have 100 MiB at most"},
		"a skipped file":               {quietDrive{}, "th-bot", report, "refused", "Not saved: couldn't copy report.md to Drive. The sandbox is paused and keeps the work at least until "},
		"a thread without a bot":       {quietDrive{}, "", report, "refused", "couldn't copy report.md to Drive"},
		"a server without Drive":       {nil, "th-bot", report, "refused", "couldn't copy report.md to Drive"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, dir := context.Background(), ""
			remote := bareRemote(t)
			e := newCloudSideEnv(t, remote, func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				if tc.file != "" {
					if err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, tc.file), []byte("only here"), 0o600)); err != nil {
						return nil, err
					}
				}
				return &harness.TurnOutcome{SessionID: "s"}, os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte("work"), 0o600)
			})
			dir, e.f.mach.python = filepath.Join(e.f.mach.home, ".drive"), true
			th := e.f.store.threads["th-cloud"]
			th.CaptainID = tc.captain
			e.f.store.threads[th.ID] = th
			e.f.store.threads["th-bot"] = protocol.Thread{ID: "th-bot", WorkspaceID: th.WorkspaceID, IsCaptain: true, Visibility: "workspace"}
			if tc.syncer != nil {
				e.coord.SetDriveSyncer(tc.syncer)
			}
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
			got, err := e.svc.Kill(ctx, r.ID, sandbox.Seen{Disk: r.Disk()}, sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
			if string(got.SaveOutcome) != tc.outcome || (tc.says == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.says) {
				t.Errorf("End: outcome %q, %v, want %q and %q", got.SaveOutcome, err, tc.outcome, tc.says)
			}
			if there := e.drv.State(r.ProviderRef) != ""; there != (tc.says != "") {
				t.Errorf("the disk is there: %v", there)
			}
			if files := gitT(t, remote, "ls-tree", "-r", "--name-only", "ton/fix"); files != "work.txt" {
				t.Errorf("files on the remote: %q", files)
			}
			if tc.says == "" {
				return
			}
			if _, err := e.svc.Kill(ctx, r.ID, seenNow(t, e.pg, r.ID), sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest); err != nil || e.drv.State(r.ProviderRef) != "" {
				t.Errorf("the End of a person who knows it: %v, provider %q", err, e.drv.State(r.ProviderRef))
			}
		})
	}
}

// A push that works at the end of a turn settles an earlier failure only when the files for Drive are there too.
func TestDriveFilesStandAgainstSettlingAFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		file    bool
		settles bool
	}{"nothing for Drive": {false, true}, "a skipped file": {true, false}} {
		t.Run(name, func(t *testing.T) {
			ctx, dir := context.Background(), ""
			e := newCloudSideEnv(t, bareRemote(t), func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				var err error
				if tc.file {
					err = errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(filepath.Join(dir, "report.md"), []byte("only here"), 0o600))
				}
				if err == nil {
					err = os.WriteFile(filepath.Join(req.Cwd, "work.txt"), []byte(req.Prompt), 0o600)
				}
				gitT(t, req.Cwd, "add", "work.txt")
				gitT(t, req.Cwd, "commit", "-qm", "work", "--allow-empty")
				return &harness.TurnOutcome{SessionID: "s"}, err
			})
			dir, e.f.mach.python = filepath.Join(e.f.mach.home, ".drive"), true
			run := func() string {
				t.Helper()
				if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
					t.Fatal(err)
				}
				if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
					t.Fatal(err)
				}
				r, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud")
				if err != nil {
					t.Fatal(err)
				}
				return r.ID
			}
			id := run()
			r, err := e.pg.GetCloudSandbox(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			e.svc.NotePush(ctx, id, r.UseCount, "ton/fix", nil, false, errors.New("no network"))
			if !e.svc.HasUnsavedWork(ctx, id) {
				t.Fatal("setup: no failure is noted")
			}
			if again := run(); again != id {
				t.Fatalf("setup: another sandbox %s", again)
			}
			if e.svc.HasUnsavedWork(ctx, id) == tc.settles {
				t.Errorf("the failure is settled: %v, want %v", !tc.settles, tc.settles)
			}
		})
	}
}
