package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// realDevice is the person's computer: its commands really run, in a home of the test.
type realDevice struct {
	*syncNodeRuntime
	live *target.LocalTarget
}

func (d realDevice) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return d.live, nil
}

// outOfTime is a sandbox whose time for a save is over when it is asked to pack kind ("" = anything).
type outOfTime struct {
	*syncNodeRuntime
	id, kind string
	short    context.Context // of the save
	over     context.CancelFunc
}

func (n *outOfTime) CloudSync(ctx context.Context, req cloudsync.Request) (cloudsync.Response, error) {
	if n.kind == "" || (req.Action == "pack" && req.Kind == n.kind) {
		n.over()
		return cloudsync.Response{}, context.DeadlineExceeded
	}
	return n.syncNodeRuntime.CloudSync(ctx, req)
}

// saveAgain changes the work in the sandbox, and lets the time for its next save end at kind.
func saveAgain(t *testing.T, e *codeEnv, kind string) (protocol.Thread, *outOfTime) {
	t.Helper()
	th, err := e.pg.GetThread(t.Context(), e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	live, err := e.pg.GetLiveThreadSandbox(t.Context(), th.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.cwds[0], "mine.txt", "newer than the last save\n")
	n := &outOfTime{syncNodeRuntime: e.resolver.sandbox.(*syncNodeRuntime), id: sandbox.NodeIDFor(live.ID), kind: kind}
	n.short, n.over = context.WithCancel(t.Context())
	e.resolver.mu.Lock()
	e.resolver.sandbox = n
	e.resolver.mu.Unlock()
	return th, n
}

// A thread brings local work into the cloud, works there, and goes back to the device (TON-372).
func TestCloudWorkGoesBackToItsDevice(t *testing.T) {
	ctx := context.Background()
	begin := func(t *testing.T, stream bool) (e *codeEnv, dev string, device node.NodeRuntime) {
		remote, dev := bareRemote(t), filepath.Join(t.TempDir(), "web")
		runGit(t, filepath.Dir(dev), "clone", "-q", remote, dev)
		dev, err := filepath.EvalSymlinks(dev)
		if err != nil {
			t.Fatal(err)
		}
		runGit(t, dev, "switch", "-qc", "feature")
		writeFile(t, dev, "mine.txt", "mine\n")
		e = newCodeEnv(t, protocol.Project{Name: "web", Cwd: dev, RepoURL: remote, DefaultBranch: "main"}, &db.CloudThreadSyncRow{Mode: "git_overlay", HandoffSourcePath: dev})
		if stream {
			e.asWorkstream()
		}
		rt, _ := e.resolver.GetNode(e.devTgt.NodeID)
		device = realDevice{rt.(*syncNodeRuntime), target.NewLocalTarget(dev, filepath.Join(t.TempDir(), "worktrees"), nil)}
		e.resolver.setOnline(e.devTgt.NodeID, device)
		note := e.onTurn
		e.onTurn = func(req harness.TurnRequest) {
			note(req)
			writeFile(t, req.Cwd, "cloud.txt", "made in the cloud\n")
			runGit(t, req.Cwd, "add", "cloud.txt")
			runGit(t, req.Cwd, "commit", "-qm", "in the cloud")
			writeFile(t, req.Cwd, "mine.txt", "mine, and the cloud's\n")
		}
		e.wantRunning(e.send())
		return e, dev, device
	}
	start := func(t *testing.T) (*codeEnv, string, node.NodeRuntime) { t.Helper(); return begin(t, false) }
	// back is what the server does when the person picks the device.
	back := func(t *testing.T, e *codeEnv) protocol.Thread {
		t.Helper()
		th, err := e.pg.GetThread(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		th.TargetID, th.RunOn, th.WorktreePath, th.Cwd = e.devTgt.ID, "target", "", e.proj.Cwd
		if th, err = e.pg.UpdateThread(ctx, th); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", th.TargetID, th.Cwd); err != nil {
			t.Fatal(err)
		}
		if th, err = e.pg.GetThread(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
		return th
	}
	has := func(t *testing.T, dir string) {
		t.Helper()
		if a, b := readFileStr(t, dir, "cloud.txt"), readFileStr(t, dir, "mine.txt"); a != "made in the cloud\n" || b != "mine, and the cloud's\n" {
			t.Errorf("in %s: %q and %q", dir, a, b)
		}
		if msg := runGit(t, dir, "log", "-1", "--format=%s"); msg != "in the cloud" {
			t.Errorf("the last commit is %q", msg)
		}
	}

	// The person's own folder has what it had, whether it changed meanwhile or not.
	for name, mine := range map[string]string{"nothing changed on the device": "mine\n", "edited on the device meanwhile": "edited\n"} {
		t.Run(name, func(t *testing.T) {
			e, dev, _ := start(t)
			writeFile(t, dev, "mine.txt", mine)
			head := runGit(t, dev, "rev-parse", "HEAD")
			th := back(t, e)
			if got := readFileStr(t, dev, "mine.txt"); got != mine || runGit(t, dev, "rev-parse", "HEAD") != head || runGit(t, dev, "status", "--porcelain") != "?? mine.txt" {
				t.Errorf("the person's folder changed: %q, %s", got, runGit(t, dev, "status", "--porcelain"))
			}
			if th.WorktreePath == "" || th.WorktreePath == dev || th.Branch != "ton618/new" || th.Cwd != dev {
				t.Fatalf("the thread is on %q in %q, worktree %q", th.Branch, th.Cwd, th.WorktreePath)
			}
			has(t, th.WorktreePath)
			if st := th.CheckoutStatus; st == nil || st.Steps[0].Status != protocol.CheckoutStepCompleted || !strings.Contains(st.Steps[0].Detail, "in a new worktree on Studio Mac, branch ton618/new") {
				t.Errorf("the person isn't told: %+v", st)
			}
			row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
			if err != nil || row.PendingReturnTargetID != "" || row.ChangesetApplyResult == nil || row.GitImported || row.HandoffBlobKey != "" {
				t.Errorf("stored: %+v, %v", row, err)
			}
		})
	}
	// A copy doesn't take every file. What it leaves out is named, and never counts as deleted (TH-2784's review).
	for name, leave := range map[string]func(t *testing.T, dir string){
		"it grew over the limit": func(t *testing.T, dir string) {
			writeFile(t, dir, "mine.txt", strings.Repeat("x", cloudsync.DefaultGitUntrackedMaxBytes+1))
		},
		"it became a link": func(t *testing.T, dir string) {
			if err := errors.Join(os.Remove(filepath.Join(dir, "mine.txt")), os.Symlink("cloud.txt", filepath.Join(dir, "mine.txt"))); err != nil {
				t.Fatal(err)
			}
		},
		"it is ignored now": func(t *testing.T, dir string) { writeFile(t, dir, ".gitignore", "mine.txt\n") },
	} {
		t.Run("a file that isn't copied: "+name, func(t *testing.T) {
			e, dev, _ := start(t)
			e.onTurn = func(req harness.TurnRequest) { leave(t, req.Cwd) }
			e.send()
			th := back(t, e)
			if got := readFileStr(t, dev, "mine.txt"); got != "mine\n" {
				t.Errorf("the device's file has %q", got)
			}
			if st := th.CheckoutStatus; th.WorktreePath == "" || st == nil || !strings.Contains(st.Steps[0].Detail, "Still only in the sandbox: mine.txt") {
				t.Errorf("the person isn't told: %+v", st)
			}
		})
	}
	t.Run("the newest work could not be saved", func(t *testing.T) {
		e, dev, _ := start(t)
		e.onTurn = func(req harness.TurnRequest) { // a secret file in a commit is never packed
			writeFile(t, req.Cwd, ".env", "KEY=1\n")
			runGit(t, req.Cwd, "add", "-f", ".env")
			runGit(t, req.Cwd, "commit", "-qm", "oops")
		}
		e.send()
		th := back(t, e)
		if got := readFileStr(t, dev, "mine.txt"); got != "mine\n" {
			t.Errorf("an older state came back: %q", got)
		}
		if st := th.CheckoutStatus; st == nil || st.Steps[0].Status != protocol.CheckoutStepError || !strings.Contains(st.Steps[0].Detail, "secret file") {
			t.Errorf("the person isn't told: %+v", st)
		}
		if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.PendingReturnTargetID != "" || row.ChangesetApplyResult != nil {
			t.Errorf("stored: %+v, %v", row, err)
		}
	})
	t.Run("everything was undone in the cloud", func(t *testing.T) {
		e, dev, _ := start(t)
		e.onTurn = func(req harness.TurnRequest) {
			runGit(t, req.Cwd, "reset", "-q", "--hard", "origin/main")
			runGit(t, req.Cwd, "clean", "-qfd")
		}
		e.send()
		if st := back(t, e).CheckoutStatus; st == nil || st.Steps[0].Status != protocol.CheckoutStepSkipped || !strings.Contains(st.Steps[0].Detail, "undone") {
			t.Errorf("the thread shows %+v", st)
		}
		if got := readFileStr(t, dev, "mine.txt"); got != "mine\n" {
			t.Errorf("the device's file has %q", got)
		}
	})
	t.Run("no time was left to save the newest work", func(t *testing.T) {
		e, dev, _ := start(t)
		th, node := saveAgain(t, e, "")
		if _, _, err := e.coord.CaptureCloudChanges(node.short, node.id, th, th.WorktreePath); err == nil {
			t.Fatal("it was saved after all")
		}
		th = back(t, e)
		if st := th.CheckoutStatus; th.WorktreePath != "" || st == nil || st.Steps[0].Status != protocol.CheckoutStepError || !strings.Contains(st.Steps[0].Detail, "The sandbox is kept with it") {
			t.Errorf("an older state came back to %q, the thread shows %+v", th.WorktreePath, st)
		}
		if got := readFileStr(t, dev, "mine.txt"); got != "mine\n" {
			t.Errorf("the device's file has %q", got)
		}
	})
	t.Run("the save ended before its patch", func(t *testing.T) { // the patch is only for a download
		e, _, _ := start(t)
		th, node := saveAgain(t, e, cloudsync.GitPatch)
		if _, _, err := e.coord.CaptureCloudChanges(node.short, node.id, th, th.WorktreePath); err != nil {
			t.Fatal(err)
		}
		if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.ChangesetBlobKey != "" || row.ChangesetAt != nil {
			t.Errorf("the patch of the save before is still offered: %q, %v", row.ChangesetBlobKey, err)
		}
		th = back(t, e)
		if th.WorktreePath == "" || readFileStr(t, th.WorktreePath, "mine.txt") != "newer than the last save\n" {
			t.Errorf("the newest work isn't there: %+v", th.CheckoutStatus)
		}
	})
	t.Run("nobody could even look up what is stored", func(t *testing.T) {
		e, dev, _ := start(t)
		th, err := e.pg.GetThread(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.coord.CloudWorkStays(ctx, th); err != nil { // the move saw an error, and nothing was marked yet
			t.Fatal(err)
		}
		if th = back(t, e); th.WorktreePath != "" || readFileStr(t, dev, "mine.txt") != "mine\n" {
			t.Errorf("an older state came back to %q", th.WorktreePath)
		}
	})
	t.Run("the sandbox ran on after the last save", func(t *testing.T) {
		e, _, _ := start(t)
		if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_thread_sync SET handoff_at = NOW() - INTERVAL '40 minutes' WHERE thread_id = $1`, e.th.ID); err != nil {
			t.Fatal(err)
		}
		if st := back(t, e).CheckoutStatus; st == nil || !strings.Contains(st.Steps[0].Detail, "ran on for 40m") {
			t.Errorf("the person isn't told: %+v", st)
		}
	})
	t.Run("a return that can't work is a person's choice", func(t *testing.T) {
		e, dev, device := start(t)
		e.resolver.setOnline(e.devTgt.NodeID, nil)
		th := back(t, e)
		row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
		if err == nil {
			err = e.blobs.Delete(ctx, row.HandoffBlobKey)
		}
		if err != nil {
			t.Fatal(err)
		}
		e.resolver.setOnline(e.devTgt.NodeID, device)
		e.onTurn = func(req harness.TurnRequest) { e.cwds = append(e.cwds, req.Cwd) }
		e.cwds = nil
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutLocalWork, "Couldn't bring the cloud work back")
		e.wantRunning(e.again(protocol.CheckoutWithoutLocalWork))
		if got := readFileStr(t, dev, "mine.txt"); got != "mine\n" {
			t.Errorf("the device's file has %q", got)
		}
	})
	t.Run("the device is offline, and the next message brings it", func(t *testing.T) {
		e, dev, device := start(t)
		e.resolver.setOnline(e.devTgt.NodeID, nil)
		th := back(t, e)
		if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.PendingReturnTargetID != e.devTgt.ID {
			t.Fatalf("stored: %+v, %v", row, err)
		}
		e.resolver.setOnline(e.devTgt.NodeID, device)
		e.cwds = nil
		var ran string
		e.onTurn = func(req harness.TurnRequest) { ran = req.Cwd; has(t, req.Cwd) }
		if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go on here"}); err != nil {
			t.Fatal(err)
		}
		if st := e.settled(); ran == "" || ran == dev || readFileStr(t, dev, "mine.txt") != "mine\n" {
			t.Errorf("the agent ran in %q, the person's folder is %q; the thread shows %+v", ran, dev, st)
		}
	})
	for name, offline := range map[string]bool{"a workstream, at once": false, "a workstream, with the next message": true} {
		t.Run(name, func(t *testing.T) {
			e, dev, device := begin(t, true)
			if offline {
				e.resolver.setOnline(e.devTgt.NodeID, nil)
			}
			back(t, e)
			e.resolver.setOnline(e.devTgt.NodeID, device)
			var ran string
			e.onTurn = func(req harness.TurnRequest) { ran = req.Cwd; has(t, req.Cwd) }
			if st := e.send(); ran == "" || ran == dev || readFileStr(t, dev, "mine.txt") != "mine\n" {
				t.Errorf("the agent ran in %q, the person's folder is %q; the thread shows %+v", ran, dev, st)
			}
		})
	}
}

// A copied folder's changes wait for a device that is offline. The next turn there has them, in a workstream as in a thread, and
// a workstream's own folder gets nothing (TH-2784's review).
func TestFolderChangesWaitForTheDevice(t *testing.T) {
	for name, stream := range map[string]bool{"a thread": false, "a workstream": true} {
		t.Run(name, func(t *testing.T) {
			ctx, dev := context.Background(), filepath.Join(t.TempDir(), "notes")
			writeFile(t, dev, "note.txt", "before\n")
			runGit(t, dev, "init", "-q", "-b", "main")
			runGit(t, dev, "add", ".")
			runGit(t, dev, "commit", "-qm", "no remote")
			e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: dev}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: dev, FolderName: "notes"})
			if stream {
				e.asWorkstream()
			}
			rt, _ := e.resolver.GetNode(e.devTgt.NodeID)
			device := realDevice{rt.(*syncNodeRuntime), target.NewLocalTarget(dev, filepath.Join(t.TempDir(), "worktrees"), nil)}
			note := e.onTurn
			e.onTurn = func(req harness.TurnRequest) { note(req); writeFile(t, req.Cwd, "note.txt", "after\n") }
			e.wantRunning(e.send())
			th, err := e.pg.GetThread(ctx, e.th.ID)
			if err != nil {
				t.Fatal(err)
			}
			th.TargetID, th.RunOn, th.Branch, th.WorktreePath, th.Cwd = e.devTgt.ID, "target", "", "", dev
			if th, err = e.pg.UpdateThread(ctx, th); err != nil {
				t.Fatal(err)
			}
			e.resolver.setOnline(e.devTgt.NodeID, nil)
			if _, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", th.TargetID, dev); err != nil || applied {
				t.Fatalf("applied %v, %v", applied, err)
			}
			e.resolver.setOnline(e.devTgt.NodeID, device)
			var ran, seen string
			e.onTurn = func(req harness.TurnRequest) { ran, seen = req.Cwd, readFileStr(t, dev, "note.txt") }
			st := e.send()
			if ran == "" || seen != "after\n" {
				t.Errorf("the agent ran in %q and found %q; the thread shows %+v", ran, seen, st)
			}
			if _, err := os.Stat(filepath.Join(ran, "note.txt")); stream && ran != dev && err == nil {
				t.Errorf("the workstream's own folder %q got the file", ran)
			}
			if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.PendingReturnTargetID != "" || row.ChangesetAppliedAt == nil {
				t.Errorf("stored: %+v, %v", row, err)
			}
		})
	}
}
