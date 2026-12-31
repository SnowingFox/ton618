package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// withoutReturn is a device whose ton618 can hand work over, and can't put it back into a folder yet.
type withoutReturn struct{ realDevice }

func (d withoutReturn) Info() protocol.NodeInfo {
	info := d.realDevice.Info()
	info.Capabilities = []string{node.CapabilityCloudSync}
	return info
}

// lostAnswer is a device that goes away in the middle of a return.
type lostAnswer struct{ realDevice }

func (d lostAnswer) CloudSync(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
	out, err := d.realDevice.CloudSync(ctx, q)
	if out.Returned != nil {
		return cloudsync.Response{}, errors.New("the device is offline")
	}
	return out, err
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

// namedInHistory are the files that the newest event about the work in the thread's sandbox names.
func namedInHistory(t *testing.T, e *codeEnv) (names []string) {
	t.Helper()
	live, err := e.pg.GetLiveThreadSandbox(t.Context(), e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	events, err := e.pg.ListCloudSandboxEvents(t.Context(), live.ID, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if list, ok := ev.Data["not_saved"].([]any); ok {
			names = nil
			for _, n := range list {
				names = append(names, n.(string))
			}
		}
	}
	return names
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
		writeFile(t, dev, "old.txt", "old\n")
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

	stored := func(t *testing.T, e *codeEnv) {
		t.Helper()
		row, err := e.pg.GetCloudThreadSync(ctx, e.th.ID)
		if err != nil || row.PendingReturnTargetID != "" || row.ChangesetApplyResult == nil || row.GitImported || row.HandoffBlobKey != "" || row.BaseBlobKey != "" {
			t.Errorf("stored: %+v, %v", row, err)
		}
	}
	t.Run("into the folder it left", func(t *testing.T) {
		e, dev, _ := start(t)
		e.onTurn = func(req harness.TurnRequest) { // it deletes a file of the person's, and says so
			if err := os.Remove(filepath.Join(req.Cwd, "old.txt")); err != nil {
				t.Error(err)
			}
		}
		e.send()
		th := back(t, e)
		has(t, dev)
		if th.Branch != "feature" || th.WorktreePath != "" || th.Cwd != dev || runGit(t, dev, "symbolic-ref", "--short", "HEAD") != "feature" {
			t.Errorf("the thread is on %q in %q, worktree %q", th.Branch, th.Cwd, th.WorktreePath)
		}
		if _, err := os.Stat(filepath.Join(dev, "old.txt")); !os.IsNotExist(err) {
			t.Errorf("a file that the sandbox deleted: %v", err)
		}
		if st := th.CheckoutStatus; st == nil || st.Steps[0].Status != protocol.CheckoutStepCompleted || !strings.Contains(st.Steps[0].Detail, "in "+dev+" on Studio Mac, branch feature") {
			t.Errorf("the person isn't told: %+v", st)
		}
		// A program can have one of the old files open. They are kept, and the thread says where.
		kept, _ := filepath.Glob(filepath.Join(dev, ".git", "ton618-return-*"))
		if len(kept) != 1 || !strings.Contains(th.CheckoutStatus.Steps[0].Detail, "The files it replaced or deleted there are in "+kept[0]+". They stay until you delete that folder") {
			t.Fatalf("%v, and the thread says %+v", kept, th.CheckoutStatus.Steps)
		}
		var had []string
		files, _ := filepath.Glob(filepath.Join(kept[0], "old", "*"))
		for _, f := range files {
			had = append(had, readFileStr(t, "", f))
		}
		if slices.Sort(had); !slices.Equal(had, []string{"mine\n", "old\n"}) {
			t.Errorf("kept: %q", had)
		}
		stored(t, e)
	})
	// Whatever isn't certain: their folder has what it had, and the work is in a new worktree.
	for name, c := range map[string]struct {
		change func(t *testing.T, e *codeEnv, dev string)
		why    string
	}{
		"edited on the device meanwhile":  {func(t *testing.T, _ *codeEnv, dev string) { writeFile(t, dev, "mine.txt", "edited\n") }, "it has changed since"},
		"a new file on the device":        {func(t *testing.T, _ *codeEnv, dev string) { writeFile(t, dev, "more.txt", "more\n") }, "it has changed since"},
		"another branch, the same commit": {func(t *testing.T, _ *codeEnv, dev string) { runGit(t, dev, "switch", "-qc", "same") }, "it has changed since"},
		"another thread works there": {func(t *testing.T, e *codeEnv, dev string) {
			if _, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.devTgt.ID, Cwd: dev, Title: "Other", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusRunning}); err != nil {
				t.Fatal(err)
			}
		}, "another thread works in it"},
		"ton618 there can't do it yet": {func(t *testing.T, e *codeEnv, _ string) {
			device, _ := e.resolver.GetNode(e.devTgt.NodeID)
			e.resolver.setOnline(e.devTgt.NodeID, withoutReturn{device.(realDevice)})
		}, "ton618 there needs an update"},
		"a part of it can't be written": {func(t *testing.T, e *codeEnv, dev string) {
			if err := os.Chmod(dev, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dev, 0o755) })
		}, "a folder in it can't be written"},
		"the branch wasn't noted": {func(t *testing.T, e *codeEnv, _ string) {
			if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_thread_sync SET base_summary = base_summary - 'branch' WHERE thread_id = $1`, e.th.ID); err != nil {
				t.Fatal(err)
			}
		}, "it isn't known what left it"},
		"a file stayed there": {func(t *testing.T, e *codeEnv, _ string) {
			if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_thread_sync SET base_summary = base_summary || '{"skipped":["big.bin"]}' WHERE thread_id = $1`, e.th.ID); err != nil {
				t.Fatal(err)
			}
		}, "some files weren't copied"},
	} {
		t.Run(name, func(t *testing.T) {
			e, dev, _ := start(t)
			c.change(t, e, dev)
			state := func() string {
				return strings.Join([]string{runGit(t, dev, "symbolic-ref", "HEAD"), runGit(t, dev, "rev-parse", "HEAD"), runGit(t, dev, "status", "--porcelain"), readFileStr(t, dev, "mine.txt"), readFileStr(t, dev, "old.txt")}, "\n")
			}
			before := state()
			th := back(t, e)
			if now := state(); now != before {
				t.Errorf("the person's folder changed:\n%s\nbefore:\n%s", now, before)
			}
			if th.WorktreePath == "" || th.WorktreePath == dev || th.Branch != "ton618/new" || th.Cwd != dev {
				t.Fatalf("the thread is on %q in %q, worktree %q", th.Branch, th.Cwd, th.WorktreePath)
			}
			has(t, th.WorktreePath)
			if st := th.CheckoutStatus; st == nil || st.Steps[0].Status != protocol.CheckoutStepCompleted || !strings.Contains(st.Steps[0].Detail, "in a new worktree on Studio Mac, branch ton618/new") || !strings.Contains(st.Steps[0].Detail, "The folder it left stays as it is: "+c.why) {
				t.Errorf("the person isn't told: %+v", st)
			}
			stored(t, e)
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
			if st := th.CheckoutStatus; th.WorktreePath == "" || st == nil || !strings.HasSuffix(st.Steps[0].Detail, "Still only in the sandbox: 1 file. The sandbox's owner can see which in Cloud history") || strings.Contains(st.Steps[0].Detail, "mine.txt") {
				t.Errorf("the thread says: %+v", st)
			}
			if left := namedInHistory(t, e); !slices.Equal(left, []string{"mine.txt"}) {
				t.Errorf("the sandbox's history names %q", left)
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
	t.Run("its agent went on on a branch of its own", func(t *testing.T) { // the folder it left stays on its own branch
		e, dev, _ := start(t)
		e.onTurn = func(req harness.TurnRequest) {
			runGit(t, req.Cwd, "checkout", "-qb", "own")
			writeFile(t, req.Cwd, "later.txt", "later\n")
		}
		e.send()
		th := back(t, e)
		if th.Branch != "own" || th.WorktreePath == "" || runGit(t, th.WorktreePath, "symbolic-ref", "--short", "HEAD") != "own" || readFileStr(t, th.WorktreePath, "later.txt") != "later\n" {
			t.Fatalf("the thread is on %q in %q: %+v", th.Branch, th.WorktreePath, th.CheckoutStatus)
		}
		has(t, th.WorktreePath)
		if on := runGit(t, dev, "symbolic-ref", "--short", "HEAD"); on != "feature" || readFileStr(t, dev, "mine.txt") != "mine\n" {
			t.Errorf("the folder it left is on %q", on)
		}
	})
	t.Run("on a detached commit", func(t *testing.T) {
		e, _, _ := start(t)
		e.onTurn = func(req harness.TurnRequest) {
			runGit(t, req.Cwd, "checkout", "-q", "--detach")
			writeFile(t, req.Cwd, "later.txt", "later\n")
		}
		e.send()
		if th := back(t, e); th.WorktreePath == "" || readFileStr(t, th.WorktreePath, "later.txt") != "later\n" || th.Branch != e.th.Branch {
			t.Errorf("the thread is on %q in %q: %+v", th.Branch, th.WorktreePath, th.CheckoutStatus)
		}
	})
	t.Run("no time was left to save the newest work", func(t *testing.T) {
		e, dev, _ := start(t)
		th, node := saveAgain(t, e, "")
		if _, _, err := e.coord.CaptureCloudChanges(node.short, node.id, th, th.Cwd); err == nil {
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
		e, dev, _ := start(t)
		th, node := saveAgain(t, e, cloudsync.GitPatch)
		if _, _, err := e.coord.CaptureCloudChanges(node.short, node.id, th, th.Cwd); err != nil {
			t.Fatal(err)
		}
		if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.ChangesetBlobKey != "" || row.ChangesetAt != nil {
			t.Errorf("the patch of the save before is still offered: %q, %v", row.ChangesetBlobKey, err)
		}
		th = back(t, e)
		if th.WorktreePath != "" || readFileStr(t, dev, "mine.txt") != "newer than the last save\n" {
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
	// The work may be in the folder or not. Both bundles stay, and the next message brings it beside the folder.
	t.Run("the device goes away in the middle", func(t *testing.T) {
		e, dev, device := start(t)
		e.resolver.setOnline(e.devTgt.NodeID, lostAnswer{device.(realDevice)})
		before, err := e.pg.GetCloudThreadSync(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		th, err := e.pg.GetThread(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		th.TargetID, th.RunOn, th.WorktreePath, th.Cwd = e.devTgt.ID, "target", "", dev
		if th, err = e.pg.UpdateThread(ctx, th); err != nil {
			t.Fatal(err)
		}
		if _, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", th.TargetID, dev); err == nil || applied {
			t.Fatalf("applied %v, %v", applied, err)
		}
		row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
		if err != nil || row.BaseBlobKey != before.BaseBlobKey || row.HandoffBlobKey != before.HandoffBlobKey || row.PendingReturnTargetID != e.devTgt.ID {
			t.Fatalf("stored: %+v, %v", row, err)
		}
		if th, err = e.pg.GetThread(ctx, th.ID); err != nil || th.CheckoutStatus == nil || !strings.Contains(th.CheckoutStatus.Steps[0].Detail, "isn't certain") {
			t.Errorf("the thread shows %+v, %v", th.CheckoutStatus, err)
		}
		e.resolver.setOnline(e.devTgt.NodeID, device)
		var ran string
		e.onTurn = func(req harness.TurnRequest) { ran = req.Cwd; has(t, req.Cwd) }
		if st := e.send(); ran == "" || ran == dev {
			t.Errorf("the agent ran in %q; the thread shows %+v", ran, st)
		}
		if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.PendingReturnTargetID != "" || row.HandoffBlobKey != "" || row.BaseBlobKey != before.BaseBlobKey {
			t.Errorf("what left the device isn't kept: %+v, %v", row, err)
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
		if st := e.settled(); ran != dev {
			t.Errorf("the agent ran in %q, not in %q; the thread shows %+v", ran, dev, st)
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
			if st := e.send(); ran != dev {
				t.Errorf("the agent ran in %q, not in %q; the thread shows %+v", ran, dev, st)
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
