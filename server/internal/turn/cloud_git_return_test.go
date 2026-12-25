package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// outOfTime is a sandbox that answers a request to pack only when the time for it is over.
type outOfTime struct{ *syncNodeRuntime }

func (outOfTime) CloudSync(ctx context.Context, _ cloudsync.Request) (cloudsync.Response, error) {
	<-ctx.Done()
	return cloudsync.Response{}, ctx.Err()
}

// A thread brings local work into the cloud, works there, and goes back to the device (TON-372).
func TestCloudWorkGoesBackToItsDevice(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T) (e *codeEnv, dev string, device node.NodeRuntime) {
		remote, dev := bareRemote(t), filepath.Join(t.TempDir(), "web")
		runGit(t, filepath.Dir(dev), "clone", "-q", remote, dev)
		dev, err := filepath.EvalSymlinks(dev)
		if err != nil {
			t.Fatal(err)
		}
		runGit(t, dev, "switch", "-qc", "feature")
		writeFile(t, dev, "mine.txt", "mine\n")
		e = newCodeEnv(t, protocol.Project{Name: "web", Cwd: dev, RepoURL: remote, DefaultBranch: "main"}, &db.CloudThreadSyncRow{Mode: "git_overlay", HandoffSourcePath: dev})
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

	t.Run("into the folder it left", func(t *testing.T) {
		e, dev, _ := start(t)
		th := back(t, e)
		has(t, dev)
		if th.Branch != "feature" || th.WorktreePath != "" || th.Cwd != dev {
			t.Errorf("the thread is on %q in %q, worktree %q", th.Branch, th.Cwd, th.WorktreePath)
		}
		row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
		if err != nil || row.PendingReturnTargetID != "" || row.ChangesetApplyResult == nil || row.GitImported || row.HandoffBlobKey != "" {
			t.Errorf("stored: %+v, %v", row, err)
		}
	})
	t.Run("beside the folder that changed meanwhile", func(t *testing.T) {
		e, dev, _ := start(t)
		writeFile(t, dev, "mine.txt", "edited on the device\n")
		th := back(t, e)
		if got := readFileStr(t, dev, "mine.txt"); got != "edited on the device\n" {
			t.Errorf("the person's file has %q", got)
		}
		if _, err := os.Stat(filepath.Join(dev, "cloud.txt")); !os.IsNotExist(err) {
			t.Errorf("the folder got a file: %v", err)
		}
		if th.WorktreePath == "" || th.WorktreePath == dev || th.Branch != "ton618/new" {
			t.Fatalf("the thread is on %q in %q", th.Branch, th.WorktreePath)
		}
		has(t, th.WorktreePath)
		if st := th.CheckoutStatus; st == nil || !strings.Contains(st.Steps[0].Detail, "has changed since") {
			t.Errorf("the person isn't told: %+v", st)
		}
	})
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
		th, err := e.pg.GetThread(ctx, e.th.ID)
		if err != nil {
			t.Fatal(err)
		}
		live, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, e.cwds[0], "mine.txt", "newer than the last save\n")
		sandboxNode := e.resolver.sandbox
		e.resolver.sandbox = outOfTime{sandboxNode.(*syncNodeRuntime)}
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, _, err := e.coord.CaptureCloudChanges(short, sandbox.NodeIDFor(live.ID), th, th.WorktreePath); err == nil {
			t.Fatal("it was saved after all")
		}
		if th = back(t, e); th.WorktreePath != "" || readFileStr(t, dev, "mine.txt") != "mine\n" {
			t.Errorf("an older state came back: worktree %q, file %q", th.WorktreePath, readFileStr(t, dev, "mine.txt"))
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
		if st := e.settled(); ran != dev {
			t.Errorf("the agent ran in %q, want %q; the thread shows %+v", ran, dev, st)
		}
	})
}
