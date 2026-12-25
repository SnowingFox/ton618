package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// codeEnv is a cloud thread of a project, with everything in the database.
type codeEnv struct {
	*cloudSyncEnv
	t    *testing.T
	proj protocol.Project
	th   protocol.Thread
	cwds []string // of the turns whose agent started
	body []string // their instructions
}

func newCodeEnv(t *testing.T, proj protocol.Project, handoff *db.CloudThreadSyncRow) *codeEnv {
	t.Helper()
	ctx, e := context.Background(), &codeEnv{cloudSyncEnv: newCloudSyncEnv(t), t: t}
	var err error
	proj.WorkspaceID = e.wsID
	if proj.Cwd != "" {
		proj.TargetID = e.devTgt.ID
	}
	if e.proj, err = e.pg.CreateProject(ctx, proj); err != nil {
		t.Fatal(err)
	}
	if e.th, err = e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", Branch: "ton618/new", Title: "New", TitleSource: "user", Harness: protocol.HarnessClaudeCode}); err != nil {
		t.Fatal(err)
	}
	if handoff != nil {
		h := *handoff
		h.ThreadID, h.WorkspaceID, h.ProjectID, h.HandoffPending = e.th.ID, e.wsID, e.proj.ID, true
		h.HandoffSourceTargetID, h.HandoffSourceDeviceName = e.devTgt.ID, e.devTgt.Name
		if _, err := e.pg.UpsertCloudThreadSync(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	e.onTurn = func(req harness.TurnRequest) {
		e.cwds, e.body = append(e.cwds, req.Cwd), append(e.body, req.SystemInstructions)
	}
	return e
}

// send runs one turn to its end and returns what the thread shows then.
func (e *codeEnv) send() *protocol.ThreadCheckoutStatus {
	e.t.Helper()
	if _, err := e.coord.StartTurn(context.Background(), e.th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		e.t.Fatal(err)
	}
	return e.settled()
}

func (e *codeEnv) settled() *protocol.ThreadCheckoutStatus {
	e.t.Helper()
	if err := e.coord.WaitThreadIdle(context.Background(), e.th.ID); err != nil {
		e.t.Fatal(err)
	}
	th, err := e.pg.GetThread(context.Background(), e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return th.CheckoutStatus
}

// again is Retry, with what the person leaves out ("" = nothing).
func (e *codeEnv) again(without string) *protocol.ThreadCheckoutStatus {
	e.t.Helper()
	if without != "" {
		if err := e.coord.StartWithout(context.Background(), e.th.ID, without); err != nil {
			e.t.Fatal(err)
		}
	}
	if _, err := e.coord.RetryCheckout(context.Background(), e.th.ID, turn.StartTurnInput{}); err != nil {
		e.t.Fatal(err)
	}
	return e.settled()
}

func (e *codeEnv) wantStopped(st *protocol.ThreadCheckoutStatus, fix, without, line string) {
	e.t.Helper()
	if len(e.cwds) != 0 {
		e.t.Fatalf("the agent started in %v", e.cwds)
	}
	if st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != fix || st.Without != without || !strings.Contains(st.Error, line) {
		e.t.Fatalf("the thread shows %+v, want the fix %q, without %q, and %q", st, fix, without, line)
	}
}

func (e *codeEnv) wantRunning(st *protocol.ThreadCheckoutStatus) {
	e.t.Helper()
	if len(e.cwds) != 1 || st == nil || st.Phase != protocol.CheckoutPhaseReady {
		e.t.Fatalf("the agent started %d times, the thread shows %+v", len(e.cwds), st)
	}
}

func TestACloudThreadWithoutItsCodeWaitsForAPerson(t *testing.T) {
	t.Run("the code is only on a device", func(t *testing.T) {
		e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: "/Users/someone/notes"}, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixGitAddress, protocol.CheckoutWithoutCode, "only on Studio Mac")
		if _, err := e.pg.GetLiveThreadSandbox(context.Background(), e.th.ID); err == nil {
			t.Error("a sandbox was started for nothing")
		}
		e.wantRunning(e.again(protocol.CheckoutWithoutCode))
		if !strings.Contains(e.body[0], "without the code of notes") {
			t.Errorf("the agent isn't told: %s", e.body[0])
		}
		if st := e.send(); len(e.cwds) != 2 || st.Phase != protocol.CheckoutPhaseReady {
			t.Errorf("the choice was forgotten at the next message: %+v", st)
		}
	})
	t.Run("the clone fails", func(t *testing.T) {
		gone := filepath.Join(t.TempDir(), "gone.git")
		e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: gone, DefaultBranch: "main"}, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "Couldn't clone")
		e.wantRunning(e.again(protocol.CheckoutWithoutCode))
	})
	t.Run("the clone fails, and works at the next try", func(t *testing.T) {
		remote := bareRemote(t)
		away := remote + ".away"
		if err := os.Rename(remote, away); err != nil {
			t.Fatal(err)
		}
		e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: remote, DefaultBranch: "main"}, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "Couldn't clone")
		if err := os.Rename(away, remote); err != nil {
			t.Fatal(err)
		}
		e.wantRunning(e.again(""))
		if _, err := os.Stat(filepath.Join(e.cwds[0], ".git")); err != nil {
			t.Errorf("no code after the retry: %v", err)
		}
	})
	t.Run("the folder is too large", func(t *testing.T) {
		t.Setenv("TON618_CLOUD_FOLDER_MAX_BYTES", "20")
		dir := t.TempDir()
		writeFile(t, dir, "data.txt", strings.Repeat("a", 64))
		e := newCodeEnv(t, protocol.Project{Name: "big", Cwd: dir}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: dir, FolderName: "big"})
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, ".gitignore")
		writeFile(t, dir, "data.txt", "small")
		e.wantRunning(e.again(""))
		if got := readFileStr(t, e.cwds[0], "data.txt"); got != "small" {
			t.Errorf("the folder came with %q", got)
		}
	})
	t.Run("the folder's device is offline", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "a.txt", "a")
		e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: dir}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: dir, FolderName: "notes"})
		e.resolver.setOnline(e.devTgt.NodeID, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "offline")
		e.wantRunning(e.again(protocol.CheckoutWithoutCode))
	})
}

// The remote has the code, but not what the person asked to bring along.
func TestACloudThreadWaitsForTheLocalWorkItWasPromised(t *testing.T) {
	setup := func(t *testing.T) (*codeEnv, string) {
		remote, dev := bareRemote(t), filepath.Join(t.TempDir(), "web")
		runGit(t, filepath.Dir(dev), "clone", "-q", remote, dev)
		writeFile(t, dev, "mine.txt", "mine")
		return newCodeEnv(t, protocol.Project{Name: "web", Cwd: dev, RepoURL: remote, DefaultBranch: "main"}, &db.CloudThreadSyncRow{Mode: "git_overlay", HandoffSourcePath: dev}), dev
	}
	t.Run("the device is offline, then back", func(t *testing.T) {
		e, _ := setup(t)
		device, _ := e.resolver.GetNode(e.devTgt.NodeID)
		e.resolver.setOnline(e.devTgt.NodeID, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutLocalWork, "offline")
		e.resolver.setOnline(e.devTgt.NodeID, device)
		e.wantRunning(e.again(""))
		if got := readFileStr(t, e.cwds[0], "mine.txt"); got != "mine" {
			t.Errorf("the local work came with %q", got)
		}
	})
	t.Run("in the middle of a merge, and the person goes on without", func(t *testing.T) {
		e, dev := setup(t)
		writeFile(t, dev, ".git/MERGE_HEAD", runGit(t, dev, "rev-parse", "HEAD")+"\n")
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutLocalWork, "isn't finished")
		e.wantRunning(e.again(protocol.CheckoutWithoutLocalWork))
		if _, err := os.Stat(filepath.Join(e.cwds[0], ".git")); err != nil {
			t.Errorf("the remote's code is missing: %v", err)
		}
		if _, err := os.Stat(filepath.Join(e.cwds[0], "mine.txt")); !os.IsNotExist(err) {
			t.Errorf("the local work came along: %v", err)
		}
	})
}

func TestAnEmptyProjectStartsAsBefore(t *testing.T) {
	e := newCodeEnv(t, protocol.Project{Name: "fresh"}, nil)
	e.wantRunning(e.send())
}

// An old window can't take the code from a thread that isn't waiting for that choice.
func TestStartWithoutOnlyWhereItWasOffered(t *testing.T) {
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: bareRemote(t), DefaultBranch: "main"}, nil)
	e.wantRunning(e.send())
	for _, what := range []string{protocol.CheckoutWithoutCode, protocol.CheckoutWithoutLocalWork, "", "everything"} {
		if err := e.coord.StartWithout(context.Background(), e.th.ID, what); err == nil {
			t.Errorf("%q was taken", what)
		}
	}
}
