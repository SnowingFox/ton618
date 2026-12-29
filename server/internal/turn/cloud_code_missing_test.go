package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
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

// publishedDaemon is v0.2.1 on a device: it drops a request that it doesn't know, so whoever asks waits for nothing.
type publishedDaemon struct{ *syncNodeRuntime }

func (publishedDaemon) Info() protocol.NodeInfo {
	return protocol.NodeInfo{Version: "v0.2.1", RunsAs: "service", Status: protocol.NodeStatusOnline, Capabilities: []string{"local", "worktrees"}}
}
func (publishedDaemon) CloudSync(ctx context.Context, _ cloudsync.Request) (cloudsync.Response, error) {
	<-ctx.Done()
	return cloudsync.Response{}, ctx.Err()
}

func newCodeEnv(t *testing.T, proj protocol.Project, handoff *db.CloudThreadSyncRow) *codeEnv {
	t.Helper()
	ctx, e := context.Background(), &codeEnv{cloudSyncEnv: newCloudSyncEnv(t), t: t}
	var err error
	e.foldersInTheCloud(handoff != nil && handoff.Mode == "folder")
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
		if err := e.coord.StartWithout(context.Background(), e.th.ID, without, e.th.CreatedByUserID); err != nil {
			e.t.Fatal(err)
		}
	}
	if _, err := e.coord.RetryCheckout(context.Background(), e.th.ID, turn.StartTurnInput{UserID: e.th.CreatedByUserID}); err != nil {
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
	t.Run("the clone fails", func(t *testing.T) {
		gone := filepath.Join(t.TempDir(), "gone.git")
		e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: gone, DefaultBranch: "main"}, nil)
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "Couldn't clone")
		e.wantRunning(e.again(protocol.CheckoutWithoutCode))
		if !strings.Contains(e.body[0], "without the code of web") {
			t.Errorf("the agent isn't told: %s", e.body[0])
		}
		if st := e.send(); len(e.cwds) != 2 || st.Phase != protocol.CheckoutPhaseReady {
			t.Errorf("the choice was forgotten at the next message: %+v", st)
		}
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
	t.Run("the folder's device has the published daemon", func(t *testing.T) {
		dir := t.TempDir()
		e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: dir}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: dir, FolderName: "notes"})
		device, _ := e.resolver.GetNode(e.devTgt.NodeID)
		e.resolver.setOnline(e.devTgt.NodeID, publishedDaemon{device.(*syncNodeRuntime)})
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "ton618 there needs an update. Run the install command")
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
	t.Run("the device has the published daemon, then a new one", func(t *testing.T) {
		e, _ := setup(t)
		device, _ := e.resolver.GetNode(e.devTgt.NodeID)
		e.resolver.setOnline(e.devTgt.NodeID, publishedDaemon{device.(*syncNodeRuntime)})
		e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutLocalWork, "ton618 there needs an update. Run the install command")
		e.resolver.setOnline(e.devTgt.NodeID, device)
		e.wantRunning(e.again(""))
	})
	t.Run("the Git address is removed before the start", func(t *testing.T) {
		e, dev := setup(t)
		writeFile(t, dev, "private.txt", "never asked for")
		if _, err := e.pg.Pool().Exec(context.Background(), `UPDATE projects SET repo_url = '' WHERE id = $1`, e.proj.ID); err != nil {
			t.Fatal(err)
		}
		e.wantRefused("web is a folder on one computer and runs only there")
		var copies int
		if err := e.pg.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM cloud_folder_copies WHERE project_id = $1`, e.proj.ID).Scan(&copies); err != nil || copies != 0 {
			t.Errorf("the whole folder was copied: %d, %v", copies, err)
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

// The Git host refused the person. Without the code means without it: the workspace's snapshot has it, so their sandbox must
// not start from that one, and neither they nor a side chat are asked for access again.
func TestStartingWithoutCodeNeverUsesTheRepositorysSnapshot(t *testing.T) {
	ctx, repo := context.Background(), "github.com/octo/web"
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: "https://" + repo + ".git", DefaultBranch: "main"}, nil)
	e.coord.SetCloud(e.svc, func(context.Context, protocol.Project) sandbox.RepoInfo {
		return sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	})
	e.coord.SetGitAccessSource(func(context.Context, turn.GitAccessInput) (turn.GitAccess, error) {
		return turn.GitAccess{Message: "Connect GitHub to use octo/web", Fix: protocol.CheckoutFixConnectGitHub}, nil
	})
	var service string
	if err := e.pg.Pool().QueryRow(ctx, `SELECT id FROM cloud_services WHERE id LIKE 'svc_sync_%' ORDER BY id DESC LIMIT 1`).Scan(&service); err != nil {
		t.Fatal(err)
	}
	snap, err := e.pg.EnsureProjectCloudSnapshot(ctx, "snp_"+e.proj.ID[:8], e.wsID, e.proj.ID, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.FinishCloudSnapshotBuild(ctx, snap.ID, db.CloudSnapshotResult{OK: true, Provider: "fake", ServiceID: service, SnapshotRef: "ref-web", SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	e.wantStopped(e.send(), protocol.CheckoutFixConnectGitHub, protocol.CheckoutWithoutCode, "Connect GitHub")
	e.wantRunning(e.again(protocol.CheckoutWithoutCode))
	// The fake provider doesn't have the snapshot, so whoever tries it marks it missing.
	if row, err := e.pg.GetCloudSnapshot(ctx, snap.ID); err != nil || row.SnapshotRef != "ref-web" {
		t.Errorf("the sandbox was started from the repository's snapshot: %+v, %v", row, err)
	}
	side, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", ParentThreadID: e.th.ID, Title: "Side", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.coord.StartTurn(ctx, side.ID, turn.StartTurnInput{Message: "a question"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, side.ID); err != nil || len(e.cwds) != 2 {
		t.Errorf("the side chat ran %d times, %v", len(e.cwds)-1, err)
	}
}

// asWorkstream replaces the thread by a workstream of a person, with the same handoff.
func (e *codeEnv) asWorkstream() {
	e.t.Helper()
	ctx := context.Background()
	owner, err := e.pg.CreateUser(ctx, protocol.User{WorkspaceID: e.wsID, Name: "Lee", Email: "lee-" + e.wsID[:8] + "@example.com"})
	if err != nil {
		e.t.Fatal(err)
	}
	stream, _, err := e.pg.CreateWorkstream(ctx, protocol.Thread{ID: "ws-" + e.wsID, WorkspaceID: e.wsID, ProjectID: e.proj.ID, TargetID: e.cloudTgt.ID, RunOn: "cloud", CreatedByUserID: owner.ID, Branch: "ton618/stream",
		Title: "Stream", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream,
		BotConfig: &protocol.BotConfig{Workstream: &protocol.WorkstreamConfig{Goal: "go", Template: "custom"}}}, "")
	if err != nil {
		e.t.Fatal(err)
	}
	row, err := e.pg.GetCloudThreadSync(ctx, e.th.ID)
	if err == nil {
		row.ThreadID = stream.ID
		_, err = e.pg.UpsertCloudThreadSync(ctx, row)
	}
	if errors.Is(err, db.ErrNotFound) {
		err = nil // it brings nothing along
	}
	if err != nil {
		e.t.Fatal(err)
	}
	e.th = stream
}

// A workstream is a captain with a home of its own on a device. In the cloud it works in its project like a thread.
func TestAWorkstreamBringsLocalWorkLikeAThread(t *testing.T) {
	remote, dev := bareRemote(t), filepath.Join(t.TempDir(), "web")
	runGit(t, filepath.Dir(dev), "clone", "-q", remote, dev)
	writeFile(t, dev, "mine.txt", "mine")
	e := newCodeEnv(t, protocol.Project{Name: "web", Cwd: dev, RepoURL: remote, DefaultBranch: "main"}, &db.CloudThreadSyncRow{Mode: "git_overlay", HandoffSourcePath: dev})
	e.asWorkstream()
	device, _ := e.resolver.GetNode(e.devTgt.NodeID)
	e.resolver.setOnline(e.devTgt.NodeID, nil)
	e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutLocalWork, "offline")
	e.resolver.setOnline(e.devTgt.NodeID, device)
	e.again("")
	if len(e.cwds) != 1 || readFileStr(t, e.cwds[0], "mine.txt") != "mine" {
		t.Errorf("the workstream ran in %v", e.cwds)
	}
}

// Such a thread never works in the project's folder. The API refuses the move; when an older server made it, no turn starts.
func TestAThreadWithoutCodeNeverOpensTheProjectsFolder(t *testing.T) {
	ctx, dev := context.Background(), t.TempDir()
	writeFile(t, dev, "project-file.txt", "theirs")
	e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: dev, RepoURL: filepath.Join(t.TempDir(), "gone.git"), DefaultBranch: "main"}, nil)
	e.wantStopped(e.send(), protocol.CheckoutFixRetry, protocol.CheckoutWithoutCode, "Couldn't clone")
	e.wantRunning(e.again(protocol.CheckoutWithoutCode))
	th, err := e.pg.GetThread(ctx, e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	th.RunOn, th.TargetID, th.Cwd, th.WorktreePath, th.HarnessSessionID = "target", e.devTgt.ID, dev, "", ""
	if e.th, err = e.pg.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	e.cwds = nil
	if st := e.send(); len(e.cwds) != 0 || st == nil || !strings.Contains(st.Error, "without the code of its project") {
		t.Errorf("it ran in %v, the thread shows %+v", e.cwds, st)
	}
}

// A folder on a computer never goes to the cloud (TON-534), whoever sees its project and whatever an older server prepared.
func TestAFolderNeverStartsInTheCloud(t *testing.T) {
	local := t.TempDir()
	writeFile(t, local, "secret.md", "stays here")
	for name, proj := range map[string]protocol.Project{"a folder": {Name: "notes", Cwd: local}, "its computer is gone": {Name: "notes"}} {
		for _, handoff := range []*db.CloudThreadSyncRow{nil, {Mode: "folder", HandoffSourcePath: local, FolderName: "notes"}} {
			t.Run(name, func(t *testing.T) {
				e := newCodeEnv(t, proj, handoff)
				e.foldersInTheCloud(false)
				e.wantRefused("notes")
			})
		}
	}
}

// A thread that worked in the cloud before goes on there until it ends.
func TestAFolderThreadThatIsInTheCloudGoesOn(t *testing.T) {
	ctx, local := context.Background(), t.TempDir()
	writeFile(t, local, "note.txt", "from the computer")
	e := newCodeEnv(t, protocol.Project{Name: "notes", Cwd: local}, &db.CloudThreadSyncRow{Mode: "folder", HandoffSourcePath: local, FolderName: "notes"})
	e.wantRunning(e.send())
	e.foldersInTheCloud(false)
	if e.send(); len(e.cwds) != 2 || e.cwds[1] != e.cwds[0] {
		t.Fatalf("with its sandbox: it ran in %v", e.cwds)
	}
	proj, err := e.pg.GetProject(ctx, e.proj.ID)
	if err != nil || !proj.LocalFolder {
		t.Fatalf("the project: %+v, %v", proj, err)
	}
	newThread := func() protocol.Thread {
		th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID, Title: "Other", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	// Without a sandbox: its files are on the server, or a person let it start without them.
	for mode, blob := range map[string]string{"folder": "a copy", "empty": ""} {
		th := newThread()
		if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: mode, BaseBlobKey: blob}); err != nil {
			t.Fatal(err)
		}
		if why := e.coord.PlaceProblem(ctx, th, proj, e.cloudTgt); why != "" {
			t.Errorf("%s, without a sandbox: %s", mode, why)
		}
	}
	side := protocol.Thread{ID: "side", ParentThreadID: e.th.ID, TargetID: e.cloudTgt.ID}
	if why := e.coord.PlaceProblem(ctx, side, proj, e.cloudTgt); why != "" {
		t.Errorf("its side chat: %s", why)
	}
	if e.coord.PlaceProblem(ctx, newThread(), proj, e.cloudTgt) == "" || e.coord.PlaceProblem(ctx, e.th, proj, protocol.ExecutionTarget{ID: "another computer", Kind: protocol.TargetKindLocal}) == "" {
		t.Error("another thread, or another computer, got in as well")
	}
}

// wantRefused sends a message and wants the turn to end with this reason, before there is a sandbox or a copy.
func (e *codeEnv) wantRefused(line string) {
	e.t.Helper()
	ctx := context.Background()
	e.send()
	th, err := e.pg.GetThread(ctx, e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	last, err := e.pg.GetTurn(ctx, th.LastTurnID)
	if err != nil || last.Status != protocol.TurnStatusFailed || last.ErrorCode != protocol.ErrCodeProjectPlace || !strings.Contains(last.ErrorMessage, line) || len(e.cwds) != 0 {
		e.t.Errorf("the turn: %s %s %q, %v, the agent started in %v", last.Status, last.ErrorCode, last.ErrorMessage, err, e.cwds)
	}
	if th.CheckoutStatus != nil {
		e.t.Errorf("the thread still offers %q for %q", th.CheckoutStatus.Fix, th.CheckoutStatus.Error)
	}
	var made int
	if err := e.pg.Pool().QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1) + (SELECT COUNT(*) FROM cloud_sync_uploads WHERE workspace_id = $1)
		+ (SELECT COUNT(*) FROM cloud_folder_copies WHERE workspace_id = $1)`, e.wsID).Scan(&made); err != nil || made != 0 {
		e.t.Errorf("%d sandboxes and copies were made, %v", made, err)
	}
}

// An old window can't take the code from a thread that isn't waiting for that choice.
func TestStartWithoutOnlyWhereItWasOffered(t *testing.T) {
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: bareRemote(t), DefaultBranch: "main"}, nil)
	e.wantRunning(e.send())
	for _, what := range []string{protocol.CheckoutWithoutCode, protocol.CheckoutWithoutLocalWork, "", "everything"} {
		if err := e.coord.StartWithout(context.Background(), e.th.ID, what, ""); err == nil {
			t.Errorf("%q was taken", what)
		}
	}
}
