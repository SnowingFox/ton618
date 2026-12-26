package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// startedWithout is a thread whose clone failed and whose person let it start without the code. back brings the repository back.
func startedWithout(t *testing.T) (e *codeEnv, back func()) {
	t.Helper()
	remote := bareRemote(t)
	if err := os.Rename(remote, remote+".away"); err != nil {
		t.Fatal(err)
	}
	e = newCodeEnv(t, protocol.Project{Name: "web", RepoURL: remote, DefaultBranch: "main"}, nil)
	e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "Couldn't clone")
	st := e.again(protocol.CheckoutWithoutCode)
	e.wantRunning(st)
	if st.Sandbox == nil || !st.Sandbox.NoCode || !st.Sandbox.GetCode || st.Sandbox.CodeWanted {
		t.Fatalf("the thread doesn't offer its code: %+v", st.Sandbox)
	}
	return e, func() {
		if err := os.Rename(remote+".away", remote); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *codeEnv) getCode() *protocol.ThreadCheckoutStatus {
	e.t.Helper()
	st, err := e.coord.GetCode(context.Background(), e.th)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

func (e *codeEnv) choice() db.CloudThreadSyncRow {
	e.t.Helper()
	row, err := e.pg.GetCloudThreadSync(context.Background(), e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return row
}

func isCheckout(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// The next turn gets the code. The agent hears once that it is there, and later turns are like in any other thread.
func TestAThreadGetsItsCodeLater(t *testing.T) {
	e, back := startedWithout(t)
	back()
	if st := e.send(); isCheckout(e.cwds[1]) || !st.Sandbox.GetCode {
		t.Errorf("the code came unasked: %+v", st.Sandbox)
	}
	if st := e.getCode(); st == nil || !st.Sandbox.CodeWanted {
		t.Errorf("the thread doesn't show that it comes: %+v", st)
	}
	st := e.send()
	if len(e.cwds) != 3 || !isCheckout(e.cwds[2]) || st.Phase != protocol.CheckoutPhaseReady || st.Sandbox.NoCode || st.Sandbox.GetCode || st.Sandbox.EarlierFiles != "" {
		t.Fatalf("no code in %v, the thread shows %+v %+v", e.cwds, st, st.Sandbox)
	}
	if !strings.Contains(e.body[2], "It is here now, in ") || strings.Contains(e.body[2], "Files made before") {
		t.Errorf("the agent reads: %s", e.body[2])
	}
	if row := e.choice(); row.Mode != "" || row.CodeWanted {
		t.Errorf("the choice stays: %q %v", row.Mode, row.CodeWanted)
	}
	if e.send(); len(e.cwds) != 4 || e.cwds[3] != e.cwds[2] || strings.Contains(e.body[3], "started without the code") {
		t.Errorf("the turn after that ran in %v", e.cwds)
	}
	if why, err := e.coord.StaysWithoutCode(context.Background(), e.th); why != "" || err != nil {
		t.Errorf("it still can't leave the cloud: %q %v", why, err)
	}
	if _, err := e.coord.GetCode(context.Background(), e.th); !errors.Is(err, turn.ErrNoCodeToGet) {
		t.Errorf("asked again: %v", err)
	}
}

// What the agent made before is never lost or written over, also when it has the name that the checkout would get.
func TestFilesFromBeforeTheCodeStay(t *testing.T) {
	e, back := startedWithout(t)
	back()
	root := e.cwds[0]
	writeFile(t, root, "notes.md", "mine")
	writeFile(t, root, "web/index.html", "also mine")
	if err := os.MkdirAll(filepath.Join(root, "nothing", "in", "it"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.getCode()
	st := e.send()
	if len(e.cwds) != 2 || !isCheckout(e.cwds[1]) || readFileStr(t, root, "notes.md") != "mine" || readFileStr(t, root, "web/index.html") != "also mine" {
		t.Fatalf("it ran in %v, with %+v", e.cwds, st)
	}
	if isCheckout(filepath.Join(root, "web")) || st.Sandbox.EarlierFiles != root {
		t.Errorf("the thread shows %q as the folder of the files", st.Sandbox.EarlierFiles)
	}
	if body := e.body[1]; !strings.Contains(body, "Files made before are where they were, in "+root+": notes.md, web.") {
		t.Errorf("the agent reads: %s", body)
	}
}

// A clone that fails leaves the thread as it was: it stops with the reason, and its person can go on without.
func TestAFailedCloneLeavesTheThreadAsItWas(t *testing.T) {
	e, back := startedWithout(t)
	writeFile(t, e.cwds[0], "notes.md", "mine")
	e.getCode()
	st := e.send()
	if len(e.cwds) != 1 || st.Phase != protocol.CheckoutPhaseError || st.Without != protocol.CheckoutWithoutCode || !strings.Contains(st.Error, "Couldn't clone") {
		t.Fatalf("it ran in %v, the thread shows %+v", e.cwds, st)
	}
	if row := e.choice(); row.Mode != "empty" || !row.CodeWanted {
		t.Errorf("the choice changed: %q %v", row.Mode, row.CodeWanted)
	}
	st = e.again(protocol.CheckoutWithoutCode)
	if len(e.cwds) != 2 || e.cwds[1] != e.cwds[0] || st.Phase != protocol.CheckoutPhaseReady || !st.Sandbox.GetCode || readFileStr(t, e.cwds[1], "notes.md") != "mine" {
		t.Fatalf("back without the code: it ran in %v, the thread shows %+v", e.cwds, st)
	}
	back()
	e.getCode()
	if e.send(); len(e.cwds) != 3 || !isCheckout(e.cwds[2]) {
		t.Errorf("the second try ran in %v", e.cwds)
	}
}

// The turn that got the code can still end before its agent starts, here because its model is refused. The agent of the next one
// hears where the files are, once.
func TestTheFirstAgentAfterTheCodeHearsAboutItsFiles(t *testing.T) {
	e, back := startedWithout(t)
	back()
	writeFile(t, e.cwds[0], "notes.md", "mine")
	e.getCode()
	var asked atomic.Int32
	e.coord.SetRouteAvailability(func(context.Context, turn.RoutePreflightInput) *turn.RouteError {
		if asked.Add(1) == 2 { // the second question comes after the clone
			return turn.OfficialUnavailable("")
		}
		return nil
	})
	if e.send(); len(e.cwds) != 1 || e.choice().Mode != "" || !e.choice().CodeWanted {
		t.Fatalf("setup: it ran in %v, %+v", e.cwds, e.choice())
	}
	if e.send(); len(e.cwds) != 2 || !isCheckout(e.cwds[1]) || !strings.Contains(e.body[1], ": notes.md.") {
		t.Errorf("the agent reads: %s", e.body[len(e.body)-1])
	}
	if e.send(); len(e.body) != 3 || strings.Contains(e.body[2], "notes.md") || e.choice().CodeWanted {
		t.Error("the agent hears it at every turn")
	}
}

// Access is checked as for a new thread, before there is a sandbox. A host can want that nobody starts without its code: then
// that isn't offered, but whoever is without it already gets back.
func TestGettingTheCodeAsksForAccess(t *testing.T) {
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: "https://github.com/octo/web.git", DefaultBranch: "main"}, nil)
	access := turn.GitAccess{Message: "Connect GitHub to use octo/web", Fix: protocol.CheckoutFixConnectGitHub}
	asked := 0
	e.coord.SetCloud(e.svc, func(context.Context, protocol.Project) sandbox.RepoInfo { return sandbox.RepoInfo{} }) // no snapshot build that asks too
	e.coord.SetGitAccessSource(func(context.Context, turn.GitAccessInput) (turn.GitAccess, error) { asked++; return access, nil })
	access.NeedsCode = true
	e.wantStopped(e.send(), protocol.CheckoutFixConnectGitHub, "", "Connect GitHub")
	if err := e.coord.StartWithout(context.Background(), e.th.ID, protocol.CheckoutWithoutCode, ""); !errors.Is(err, turn.ErrNothingToRetry) {
		t.Errorf("not offered, but taken: %v", err)
	}
	access.NeedsCode = false
	e.wantStopped(e.again(""), protocol.CheckoutFixConnectGitHub, protocol.CheckoutWithoutCode, "Connect GitHub")
	e.wantRunning(e.again(protocol.CheckoutWithoutCode))
	before := asked
	if e.send(); asked != before || len(e.cwds) != 2 {
		t.Errorf("asked %d times for a thread without the code", asked-before)
	}
	access.NeedsCode = true
	e.getCode()
	st := e.send()
	if len(e.cwds) != 2 || st.Fix != protocol.CheckoutFixConnectGitHub || st.Without != protocol.CheckoutWithoutCode {
		t.Errorf("it ran %d times, the thread shows %+v", len(e.cwds), st)
	}
}

// Where several people work with one agent, one of them can be refused because of who they are. Only the owner lets it start
// without the code then, also when somebody else wrote the message.
func TestOnlyTheOwnerLeavesOutTheCodeOfACaptain(t *testing.T) {
	ctx := context.Background()
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: filepath.Join(t.TempDir(), "gone.git"), DefaultBranch: "main"}, nil)
	e.asWorkstream()
	owner := e.th.CreatedByUserID
	stream := e.th
	crew, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", CaptainID: stream.ID, CreatedByUserID: owner, Title: "Crew", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	for name, th := range map[string]protocol.Thread{"the workstream": stream, "its crew": crew} {
		e.th = th
		st := e.send()
		if st == nil || st.Without != protocol.CheckoutWithoutCode || st.WithoutUserID != owner {
			t.Fatalf("%s shows %+v", name, st)
		}
		if err := e.coord.StartWithout(ctx, th.ID, protocol.CheckoutWithoutCode, "somebody-else"); !errors.Is(err, turn.ErrNotTheirChoice) || e.modeOf(th.ID) != "" {
			t.Errorf("%s: somebody else decided: %v", name, err)
		}
		if err := e.coord.StartWithout(ctx, th.ID, protocol.CheckoutWithoutCode, owner); err != nil || e.modeOf(th.ID) != "empty" {
			t.Errorf("%s: its owner: %v", name, err)
		}
		if err := e.coord.StartsWithoutNow(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
		if got, err := e.pg.GetThread(ctx, th.ID); err != nil || got.CheckoutStatus.Without != "" || got.CheckoutStatus.Fix != protocol.CheckoutFixRetry || !strings.Contains(got.CheckoutStatus.Error, "without the code now") {
			t.Errorf("%s shows %+v (%v)", name, got.CheckoutStatus, err)
		}
	}
}

func (e *codeEnv) modeOf(threadID string) string {
	row, err := e.pg.GetCloudThreadSync(context.Background(), threadID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		e.t.Fatal(err)
	}
	return row.Mode
}

// There is nothing to get for a thread that has its code, one on a computer, a side chat, or a project that is a folder.
func TestNoCodeToGet(t *testing.T) {
	ctx := context.Background()
	e, _ := startedWithout(t)
	if proj, err := e.coord.CodeToGet(ctx, e.th); err != nil || proj.ID != e.proj.ID {
		t.Errorf("the thread itself: %+v, %v", proj, err)
	}
	side, device := e.th, e.th
	side.ParentThreadID, device.TargetID = "parent", e.devTgt.ID
	other, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", Title: "Other", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	for name, th := range map[string]protocol.Thread{"a side chat": side, "on a computer": device, "it has its code": other} {
		if _, err := e.coord.CodeToGet(ctx, th); !errors.Is(err, turn.ErrNoCodeToGet) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE projects SET repo_url = '' WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.coord.CodeToGet(ctx, e.th); !errors.Is(err, turn.ErrNoCodeToGet) {
		t.Errorf("no address: %v", err)
	}
}
