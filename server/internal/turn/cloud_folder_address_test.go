package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// folderLookups is the store, with lookups of a thread's copied folder that fail on demand.
type folderLookups struct {
	*db.DB
	down atomic.Bool
}

func (s *folderLookups) GetCloudThreadSync(ctx context.Context, threadID string) (db.CloudThreadSyncRow, error) {
	if s.down.Load() {
		return db.CloudThreadSyncRow{}, errors.New("connection reset by peer")
	}
	return s.DB.GetCloudThreadSync(ctx, threadID)
}

// folderAddressTurn runs one turn and returns its request.
func folderAddressTurn(t *testing.T, e *cloudSyncEnv, threadID string, fn func(harness.TurnRequest)) harness.TurnRequest {
	t.Helper()
	var got harness.TurnRequest
	e.mu.Lock()
	e.onTurn = func(req harness.TurnRequest) {
		got = req
		if fn != nil {
			fn(req)
		}
	}
	e.mu.Unlock()
	if _, err := e.coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: "go on"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(context.Background(), threadID); err != nil {
		t.Fatal(err)
	}
	return got
}

// folderAddressEndSandbox ends the thread's sandbox; the next one is another node with an empty disk.
func folderAddressEndSandbox(t *testing.T, e *cloudSyncEnv, threadID string) {
	t.Helper()
	live, err := e.pg.GetLiveThreadSandbox(context.Background(), threadID)
	if err != nil {
		t.Fatal(err)
	}
	end := func() error {
		_, err := e.svc.Kill(context.Background(), live.ID, seenNow(t, e.pg, live.ID), sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
		return err
	}
	var kept *sandbox.KeptError
	if err := end(); errors.As(err, &kept) {
		err = end() // the work can't be saved, and the person ends it anyway
		if err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e.resolver.sandbox = &syncNodeRuntime{id: "sandbox-after-" + live.ID, tgt: &machineShellTarget{home: home}, ep: &cloudsync.Endpoint{}, sandbox: true}
}

// TON-368: a cloud thread that works on a copied folder keeps the folder and its changes when the
// project gets a Git address. Only threads that start afterwards clone the repository.
func TestCloudFolderCopySurvivesAGitAddress(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	e.foldersInTheCloud(true)
	lookups := &folderLookups{DB: e.pg}
	e.coord.SetStoreForTest(lookups)
	local := filepath.Join(t.TempDir(), "notes")
	writeFile(t, local, "notes.md", "from the device\n")
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "notes", Cwd: local, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	newThread := func(title, parent string) protocol.Thread {
		th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID, ParentThreadID: parent,
			Title: title, TitleSource: "user", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	th := newThread("Copied folder", "")
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: local, FolderName: "notes"}); err != nil {
		t.Fatal(err)
	}
	first := folderAddressTurn(t, e, th.ID, func(req harness.TurnRequest) { writeFile(t, req.Cwd, "one.md", "first turn\n") })

	// The repository has the same name as the folder, other content, and a snapshot to start from.
	seed := filepath.Join(t.TempDir(), "seed")
	writeFile(t, seed, "README.md", "from the repository\n")
	runGit(t, seed, "init", "-q", "-b", "main")
	runGit(t, seed, "add", ".")
	runGit(t, seed, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", "init")
	bare := filepath.Join(t.TempDir(), "acme", "notes.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, seed, "clone", "-q", "--bare", seed, bare)
	address := "file://" + bare
	if err := e.pg.SetProjectRepoURL(ctx, proj.ID, address); err != nil {
		t.Fatal(err)
	}
	const repo = "git.example.org/acme/notes"
	e.coord.SetCloud(e.svc, func(context.Context, protocol.Project) sandbox.RepoInfo {
		return sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	})
	e.coord.SetGitAccessSource(func(context.Context, turn.GitAccessInput) (turn.GitAccess, error) {
		return turn.GitAccess{Usable: true}, nil // without a yes nobody starts from the snapshot
	})
	live, err := e.pg.GetLiveThreadSandbox(ctx, th.ID) // other tests' cloud services are in the database too
	if err != nil {
		t.Fatal(err)
	}
	snap := db.CloudSnapshotRow{ID: "snp_" + proj.ID[:8]}
	if _, err := e.pg.Pool().Exec(ctx, `INSERT INTO cloud_snapshots (id, workspace_id, project_id, repo, branch, is_default_branch) VALUES ($1, $2, $3, $4, 'main', TRUE)`, snap.ID, e.wsID, proj.ID, repo); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.FinishCloudSnapshotBuild(ctx, snap.ID, db.CloudSnapshotResult{OK: true, Provider: "fake", ServiceID: live.ServiceID,
		SnapshotRef: "ref-notes", SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	// The running sandbox: same folder, same files, and the side chat sees them too.
	second := folderAddressTurn(t, e, th.ID, func(req harness.TurnRequest) { writeFile(t, req.Cwd, "two.md", "second turn\n") })
	if second.Cwd != first.Cwd {
		t.Fatalf("the thread moved from %s to %s", first.Cwd, second.Cwd)
	}
	side := newThread("Side", th.ID)
	if req := folderAddressTurn(t, e, side.ID, nil); req.Cwd != first.Cwd || !strings.Contains(req.SystemInstructions, "contains a copy of") {
		t.Fatalf("side chat runs in %s:\n%s", req.Cwd, req.SystemInstructions)
	}

	// While the database can't say whether there is a copied folder, nothing runs: neither in the
	// running sandbox nor in a clone that would hide the thread's files.
	lookups.down.Store(true)
	if req := folderAddressTurn(t, e, side.ID, nil); req.Cwd != "" {
		t.Fatalf("the side chat ran in %s", req.Cwd)
	}
	folderAddressEndSandbox(t, e, th.ID)
	if req := folderAddressTurn(t, e, th.ID, nil); req.Cwd != "" {
		t.Fatalf("the thread ran in %s", req.Cwd)
	}
	lookups.down.Store(false)

	// The next sandbox: the folder and both turns' work are back.
	folderAddressEndSandbox(t, e, th.ID)
	files := map[string]string{}
	third := folderAddressTurn(t, e, th.ID, func(req harness.TurnRequest) {
		for _, name := range []string{"notes.md", "one.md", "two.md", "README.md"} {
			b, _ := os.ReadFile(filepath.Join(req.Cwd, name))
			files[name] = string(b)
		}
	})
	if files["notes.md"] != "from the device\n" || files["one.md"] != "first turn\n" || files["two.md"] != "second turn\n" || files["README.md"] != "" {
		t.Fatalf("files in the next sandbox (%s): %q", third.Cwd, files)
	}
	// The fake provider doesn't have the snapshot, so whoever tries it marks it missing.
	if row, err := e.pg.GetCloudSnapshot(ctx, snap.ID); err != nil || row.SnapshotRef == "" {
		t.Fatalf("a copied folder must not start from the repository's snapshot: %+v %v", row, err)
	}
	for _, step := range e.lastCheckout(th.ID).Steps {
		if step.ID == protocol.CheckoutStepSnapshot && !strings.Contains(step.Detail, "copied folder") {
			t.Errorf("snapshot step: %+v", step)
		}
	}

	// A thread that starts now has no copy: it clones.
	fresh := newThread("Fresh", "")
	readme := ""
	folderAddressTurn(t, e, fresh.ID, func(req harness.TurnRequest) {
		b, _ := os.ReadFile(filepath.Join(req.Cwd, "README.md"))
		readme = string(b)
	})
	if readme != "from the repository\n" {
		t.Fatalf("a new thread should clone the repository, README = %q", readme)
	}
	if row, err := e.pg.GetCloudSnapshot(ctx, snap.ID); err != nil || row.SnapshotRef == "ref-notes" {
		t.Fatalf("a new thread should have tried the snapshot: %+v %v", row, err)
	}
}

// Nothing of the folder is left (copies are kept for 7 days) and the project has an address now:
// the thread clones instead of starting with an empty workspace for good.
func TestCloudFolderThreadClonesWhenItsCopyExpired(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "notes", Cwd: "/gone",
		RepoURL: bareRemote(t), DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		Title: "Expired", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder", FolderName: "notes"}); err != nil {
		t.Fatal(err)
	}
	cloned := false
	folderAddressTurn(t, e, th.ID, func(req harness.TurnRequest) {
		cloned = runGit(t, req.Cwd, "rev-parse", "--abbrev-ref", "HEAD") == "main" && runGit(t, req.Cwd, "remote") == "origin"
	})
	if !cloned {
		t.Fatal("the thread should have cloned the repository")
	}
	if row, err := e.pg.GetCloudThreadSync(ctx, th.ID); err != nil || row.Mode != "" {
		t.Fatalf("mode %q %v", row.Mode, err)
	}
}

// A setup script belongs to the repository of its entry and runs only where that is checked out. A
// copied folder runs none of them, whatever happens to the project's address; only an entry
// without a repository is for the folder.
func TestSetupRunsOnlyWhereItsRepositoryIs(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	e.foldersInTheCloud(true)
	local := filepath.Join(t.TempDir(), "notes")
	writeFile(t, local, "notes.md", "from the device\n")
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "notes", Cwd: local, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	address := bareRemote(t)
	script := func(name string) machines.SetupScripts {
		return machines.SetupScripts{Initialize: "printf " + name + " >> setup-ran"}
	}
	env, err := e.pg.CreateEnvironment(ctx, machines.Environment{WorkspaceID: e.wsID, ProjectID: proj.ID, Name: "notes", Spec: machines.EnvironmentSpec{
		Repositories: []machines.EnvironmentRepo{{URL: "https://git.example.org/acme/other.git", Scripts: script("other")}, {URL: address, Scripts: script("repo")}}}}, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	thread := func(title string) protocol.Thread {
		th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
			Title: title, TitleSource: "user", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	// Each run starts in a sandbox of its own: the test's sandboxes share one disk.
	runs := func(threadID string) string {
		got := "no turn"
		folderAddressTurn(t, e, threadID, func(req harness.TurnRequest) {
			b, _ := os.ReadFile(filepath.Join(req.Cwd, "setup-ran"))
			got = string(b)
		})
		folderAddressEndSandbox(t, e, threadID)
		return got
	}
	copied := thread("Copied")
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: copied.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: local, FolderName: "notes"}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ name, address string }{{"before it had an address", ""}, {"with an address", address}, {"after clearing it", ""}} {
		if err := e.pg.SetProjectRepoURL(ctx, proj.ID, step.address); err != nil {
			t.Fatal(err)
		}
		if got := runs(copied.ID); got != "" {
			t.Errorf("%s the copied folder ran the script of %q", step.name, got)
		}
	}
	if err := e.pg.SetProjectRepoURL(ctx, proj.ID, address); err != nil {
		t.Fatal(err)
	}
	if got := runs(thread("Cloned").ID); got != "repo" {
		t.Errorf("the clone ran the script of %q", got)
	}

	env.Spec.Repositories = append(env.Spec.Repositories, machines.EnvironmentRepo{Scripts: script("folder")})
	if _, err := e.pg.AddEnvironmentVersion(ctx, env.ID, env.CurrentVersion, env.Spec, env.Source, "test", ""); err != nil {
		t.Fatal(err)
	}
	if got := runs(copied.ID); got != "folder" {
		t.Errorf("the copied folder ran the script of %q", got)
	}
	if got := runs(thread("Cloned too").ID); got != "repo" {
		t.Errorf("the second clone ran the script of %q", got)
	}
}
