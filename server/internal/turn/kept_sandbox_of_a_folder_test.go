package turn_test

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A cloud thread from before TON-534 whose folder still waits for its upload (TON-576). When its sandbox is kept, it goes on
// there with what is in it, and nothing of the folder leaves the computer any more.

// keep gives the thread a sandbox that isn't deleted.
func (e *codeEnv) keep() db.CloudSandboxRow {
	e.t.Helper()
	st, err := e.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: e.wsID, ThreadID: e.th.ID, ProjectID: e.proj.ID, Kind: protocol.CloudSandboxKindThread})
	if err != nil {
		e.t.Fatal(err)
	}
	return st.Row
}

func (e *codeEnv) pause(id string) {
	e.t.Helper()
	if _, err := e.svc.Pause(context.Background(), id, sandbox.Actor{Kind: protocol.CloudActorSystem}, "idle"); err != nil {
		e.t.Fatal(err)
	}
}

// files are the files in the sandbox, without what ton618 puts there.
func (e *codeEnv) files() []string {
	e.t.Helper()
	var out []string
	err := filepath.WalkDir(e.sbHome, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && path != e.sbHome && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(e.sbHome, path)
			out = append(out, rel)
		}
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// uploads are the copies and uploads that the server has of the workspace.
func (e *codeEnv) uploads() (n int) {
	e.t.Helper()
	if err := e.pg.Pool().QueryRow(context.Background(), `SELECT (SELECT COUNT(*) FROM cloud_sync_uploads WHERE workspace_id = $1) + (SELECT COUNT(*) FROM cloud_folder_copies WHERE workspace_id = $1)`, e.wsID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// copyOnTheServer is one that another thread of the project uploaded.
func (e *codeEnv) copyOnTheServer(dir string) {
	e.t.Helper()
	ctx := context.Background()
	device, _ := e.resolver.GetNode(e.devTgt.NodeID)
	pull, err := cloudsync.PullFromNode(ctx, device.(node.CloudSyncRuntime).CloudSync, &cloudsync.Uploader{Blobs: e.blobs, Store: e.pg}, cloudsync.PullRequest{WorkspaceID: e.wsID, ProjectID: e.proj.ID, FolderKey: "primary",
		NodeReq: cloudsync.Request{Kind: cloudsync.Folder, Dir: dir, Limits: cloudsync.Policy()}})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, _, err := e.pg.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{WorkspaceID: e.wsID, ProjectID: e.proj.ID, FolderKey: "primary", FolderName: "notes", SourceTargetID: e.devTgt.ID, SourceDeviceName: e.devTgt.Name, SourcePath: dir,
		ManifestHash: pull.Summary.ManifestHash, BlobKey: pull.BlobKey, ArchiveSHA256: pull.ArchiveSHA256, ArchiveBytes: pull.ArchiveBytes, Summary: pull.Summary,
		CreatedAt: time.Now(), LastUsedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *codeEnv) sideTurn() protocol.TurnRecord {
	e.t.Helper()
	ctx := context.Background()
	side, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", ParentThreadID: e.th.ID, Title: "Side", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		e.t.Fatal(err)
	}
	rec, err := e.coord.StartTurn(ctx, side.ID, turn.StartTurnInput{Message: "a question"})
	if err == nil {
		err = e.coord.WaitThreadIdle(ctx, side.ID)
	}
	if err == nil {
		rec, err = e.pg.GetTurn(ctx, rec.ID)
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return rec
}

func TestAFolderThatWaitsForItsUploadGoesOnInItsKeptSandbox(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name         string
		online, copy bool
	}{{"the computer is off", false, false}, {"the computer is on", true, false}, {"the server has a copy", false, true}, {"both", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			local := t.TempDir()
			writeFile(t, local, "secret.md", "stays here")
			e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: local}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: local, FolderName: "notes"})
			e.foldersInTheCloud(false)
			if c.copy {
				e.copyOnTheServer(local)
			}
			if !c.online {
				e.resolver.setOnline(e.devTgt.NodeID, nil)
			}
			kept, before := e.keep(), e.uploads()
			writeFile(t, e.sbHome, "made-here.txt", "the thread's own")
			sameAsBefore := func(when string, turns int) {
				t.Helper()
				if len(e.cwds) != turns || e.cwds[turns-1] != e.sbHome || !strings.Contains(e.body[turns-1], "The folder of notes is not in this sandbox") {
					t.Fatalf("%s: the agent started in %v, told %q", when, e.cwds, e.body)
				}
				if got := e.files(); !slices.Equal(got, []string{"made-here.txt"}) || readFileStr(t, e.sbHome, "made-here.txt") != "the thread's own" {
					t.Errorf("%s: the sandbox has %v", when, got)
				}
				if n := e.uploads(); n != before {
					t.Errorf("%s: %d uploads were made", when, n-before)
				}
				row, err := e.pg.GetCloudThreadSync(ctx, e.th.ID)
				live, lerr := e.pg.GetLiveThreadSandbox(ctx, e.th.ID)
				if err != nil || lerr != nil || !row.HandoffPending || row.BaseBlobKey != "" || live.ID != kept.ID {
					t.Errorf("%s: %+v, %v, in the sandbox %s, %v", when, row, err, live.ID, lerr)
				}
			}
			e.wantRunning(e.send())
			sameAsBefore("the running sandbox", 1)
			if rec := e.sideTurn(); rec.Status != protocol.TurnStatusCompleted {
				t.Fatalf("a side chat: %s %q", rec.Status, rec.ErrorMessage)
			}
			sameAsBefore("a side chat beside it", 2)
			e.pause(kept.ID)
			if st := e.send(); st == nil || st.Phase != protocol.CheckoutPhaseReady {
				t.Fatalf("the thread shows %+v", st)
			}
			sameAsBefore("after a pause", 3)
			e.pause(kept.ID)
			if rec := e.sideTurn(); rec.Status != protocol.TurnStatusCompleted {
				t.Fatalf("a side chat wakes it: %s %q", rec.Status, rec.ErrorMessage)
			}
			sameAsBefore("a side chat that wakes it", 4)
		})
	}
}

// The same for local changes on top of a clone, with an address that is no longer on the provider and with none at all.
func TestLocalChangesThatWaitStayOnTheirComputer(t *testing.T) {
	ctx := context.Background()
	for _, address := range []string{"elsewhere", "removed"} {
		t.Run(address, func(t *testing.T) {
			remote, dev := bareRemote(t), filepath.Join(t.TempDir(), "web")
			runGit(t, filepath.Dir(dev), "clone", "-q", remote, dev)
			writeFile(t, dev, "mine.txt", "mine")
			e := newCodeEnv(t, protocol.Project{Name: "web", Cwd: dev, RepoURL: remote, DefaultBranch: "main"}, nil)
			e.wantRunning(e.send())
			writeFile(t, e.cwds[0], "made-here.txt", "not committed")
			if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: e.th.ID, WorkspaceID: e.wsID, ProjectID: e.proj.ID, Mode: "git_overlay", HandoffPending: true,
				HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: dev}); err != nil {
				t.Fatal(err)
			}
			e.pg.SetOnProvider(func(string) bool { return false })
			if address == "removed" {
				if _, err := e.pg.Pool().Exec(ctx, `UPDATE projects SET repo_url = '' WHERE id = $1`, e.proj.ID); err != nil {
					t.Fatal(err)
				}
			}
			before := e.uploads()
			for n := 2; n < 4; n++ { // running, then after a pause
				if st := e.send(); len(e.cwds) != n || e.cwds[n-1] != e.cwds[0] || st == nil || st.Phase != protocol.CheckoutPhaseReady {
					t.Fatalf("it ran in %v, the thread shows %+v", e.cwds, st)
				}
				if got := readFileStr(t, e.cwds[0], "made-here.txt"); got != "not committed" || slices.Contains(e.files(), "mine.txt") || e.uploads() != before {
					t.Errorf("its file is %q, the sandbox has %v, %d uploads", got, e.files(), e.uploads()-before)
				}
				live, err := e.pg.GetLiveThreadSandbox(ctx, e.th.ID)
				if err != nil {
					t.Fatal(err)
				}
				e.pause(live.ID)
			}
		})
	}
}

// Without its sandbox the thread is refused, also when the sandbox turns out to be gone only when the turn wakes it. It never
// gets a new one.
func TestAFolderThatWaitsForItsUploadGetsNoNewSandbox(t *testing.T) {
	ctx, local := context.Background(), t.TempDir()
	writeFile(t, local, "secret.md", "stays here")
	e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: local}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: local, FolderName: "notes"})
	e.foldersInTheCloud(false)
	e.wantRefused("notes is a folder on one computer and runs only there")
	kept := e.keep()
	e.pause(kept.ID)
	e.drv.Forget(kept.ProviderRef)
	st := e.send()
	th, err := e.pg.GetThread(ctx, e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	last, err := e.pg.GetTurn(ctx, th.LastTurnID)
	if err != nil || st != nil || last.ErrorCode != protocol.ErrCodeProjectPlace || !strings.Contains(last.ErrorMessage, "runs only there") || len(e.cwds) != 0 {
		t.Errorf("the turn: %s %q, %v, the thread shows %+v, the agent started in %v", last.ErrorCode, last.ErrorMessage, err, st, e.cwds)
	}
	rows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: e.wsID, ThreadID: e.th.ID, Limit: 10})
	if err != nil || len(rows) != 1 || e.uploads() != 0 {
		t.Errorf("%d sandboxes, %d uploads, %v", len(rows), e.uploads(), err)
	}
	if rec := e.sideTurn(); rec.ErrorCode != protocol.ErrCodeProjectPlace || len(e.cwds) != 0 {
		t.Errorf("a side chat: %s %q", rec.ErrorCode, rec.ErrorMessage)
	}
	req := sandbox.StartRequest{WorkspaceID: e.wsID, ThreadID: e.th.ID, ProjectID: e.proj.ID, Kind: protocol.CloudSandboxKindThread, OnlyKept: true}
	if _, err := e.svc.Ensure(ctx, req); !errors.Is(err, sandbox.ErrNoneKept) {
		t.Errorf("asked for the kept one: %v", err)
	}
}

// A computer that was removed keeps its row, and so does the project. Then "runs only there" would send the person to a computer
// that ton618 doesn't have. Pairing it again brings the project back.
func TestTheReasonAfterTheComputerWasRemoved(t *testing.T) {
	ctx, local := context.Background(), t.TempDir()
	e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: local}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: local, FolderName: "notes"})
	e.foldersInTheCloud(false)
	if _, err := e.pg.RevokePairedDevice(ctx, e.devTgt.NodeID); err != nil {
		t.Fatal(err)
	}
	e.wantRefused("notes has no folder on a computer any more, so nothing can run in it")
	proj, err := e.pg.GetProject(ctx, e.proj.ID)
	if err != nil || proj.TargetID != e.devTgt.ID || proj.RunsOn == nil || len(proj.RunsOn.Devices) != 0 || proj.PlaceProblem(e.devTgt) == "" {
		t.Errorf("the project: %+v, %v", proj.RunsOn, err)
	}
	if all, err := e.pg.ListProjects(ctx, e.wsID, false); err != nil || len(all) != 1 || !all[0].ComputerRemoved {
		t.Errorf("in the list: %+v, %v", all, err)
	}
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE nodes SET revoked_at = NULL WHERE id = $1`, e.devTgt.NodeID); err != nil {
		t.Fatal(err)
	}
	if proj, err = e.pg.GetProject(ctx, e.proj.ID); err != nil || proj.PlaceProblem(e.devTgt) != "" {
		t.Errorf("paired again: %+v, %v", proj.RunsOn, err)
	}
	e.wantRefused("notes is a folder on one computer and runs only there")
}
