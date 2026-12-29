package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-614: every sandbox is a folder of its own, a snapshot is a copy of one, git and the setup scripts really run.

const snapRepo = "https://github.com/acme/web"

type dirDriver struct {
	remote string
	*fake.Driver
	mu    sync.Mutex
	root  string
	keyOf map[string]string
	snaps map[string]string
}

func cp(t string, from, to string) error {
	out, err := exec.Command("cp", "-a", from, to).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v %s", t, err, out)
	}
	return nil
}

func (d *dirDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	home := filepath.Join(d.root, spec.Metadata["ton618.sandbox"])
	var err error
	if from := d.snaps[spec.FromSnapshot]; spec.FromSnapshot != "" {
		err = cp("start from snapshot", from, home)
	} else {
		err = os.MkdirAll(home, 0o755)
	}
	if err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
	}
	// git in the sandbox finds the project's address in a folder of this test
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[url \""+d.remote+"\"]\n\tinsteadOf = "+snapRepo+"\n"), 0o644); err != nil {
		return sandbox.Conn{}, sandbox.Info{}, sandbox.CallResult{}, err
	}
	c, i, r, err := d.Driver.Create(ctx, meta, spec)
	d.keyOf[c.Ref] = spec.Metadata["ton618.sandbox"]
	return c, i, r, err
}

// homeOf is the home folder of the sandbox that dir is in.
func (d *dirDriver) homeOf(dir string) string {
	in, _ := filepath.Rel(d.root, dir)
	return filepath.Join(d.root, strings.Split(in, string(filepath.Separator))[0])
}

func (d *dirDriver) CreateSnapshot(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.SnapshotSpec) (sandbox.SnapshotRef, sandbox.CallResult, error) {
	ref, r, err := d.Driver.CreateSnapshot(ctx, meta, c, spec)
	if err != nil {
		return ref, r, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	to := filepath.Join(d.root, fmt.Sprintf("snap%d", len(d.snaps)))
	d.snaps[ref.Ref] = to
	return ref, r, cp("take snapshot", filepath.Join(d.root, d.keyOf[c.Ref]), to)
}

type dirNodes struct {
	mu   sync.Mutex
	root string
	rts  map[string]node.NodeRuntime
}

func (n *dirNodes) DefaultNode() (node.NodeRuntime, bool) { return nil, false }
func (n *dirNodes) GetNode(id string) (node.NodeRuntime, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !strings.HasPrefix(id, "sandbox-") {
		return nil, false
	}
	if n.rts[id] == nil {
		m := &machineShellTarget{home: filepath.Join(n.root, strings.TrimPrefix(id, "sandbox-"))}
		rt := &syncNodeRuntime{id: id, tgt: m, ep: &cloudsync.Endpoint{}, sandbox: true}
		n.rts[id] = rt
	}
	return n.rts[id], true
}

type snapEnv struct {
	t       *testing.T
	pg      *db.DB
	ws      string
	svc     *sandbox.Service
	coord   *turn.Coordinator
	proj    protocol.Project
	cloud   protocol.ExecutionTarget
	remote  string
	seed    string
	drv     *dirDriver
	mu      sync.Mutex
	refused map[string]bool
	agent   string // what the agent of the thread that send runs does in its folder, a shell script
	sending string // that thread. Others, like a captain that is told about its crew, run beside it
	cwd     string
	seen    string
}

func newSnapEnv(t *testing.T) *snapEnv {
	t.Helper()
	pg, ws := cloudFixture(t)
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &snapEnv{t: t, pg: pg, ws: ws, remote: bareRemote(t), refused: map[string]bool{}}
	e.seed = filepath.Join(t.TempDir(), "work")
	gitT(t, t.TempDir(), "clone", "-q", e.remote, e.seed)
	e.commit("main", "package-lock.json", "lock one")

	id := fmt.Sprintf("svc_614_%d", time.Now().UnixNano())
	e.drv = &dirDriver{remote: e.remote, Driver: fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond}), root: root, keyOf: map[string]string{}, snaps: map[string]string{}}
	t.Cleanup(e.drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{ID: id, Name: id, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE service_id = $1`, id)
		_, _ = pg.Pool().Exec(ctx, `DELETE FROM cloud_services WHERE id = $1`, id)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.MaxRunning = 50 // the sandboxes of a test all go on
	e.svc = sandbox.New(sandbox.Options{Store: pg, Config: cfg, Scope: "t614", Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != id {
				return nil, errors.New("other")
			}
			return e.drv, nil
		}}})
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if e.cloud, err = pg.EnsureCloudTarget(ctx, ws); err != nil {
		t.Fatal(err)
	}
	if e.proj, err = pg.CreateProject(ctx, protocol.Project{WorkspaceID: ws, Name: "web", RepoURL: snapRepo, DefaultBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	say := func(what string) string {
		return `mkdir -p node_modules && cp package-lock.json node_modules/installed && echo "` + what + ` in $(basename "$(dirname "$PWD")")/$(basename "$PWD")" >> "$HOME/setup.log"`
	}
	scripts := machines.SetupScripts{Initialize: say("initialize")}
	spec := machines.EnvironmentSpec{Repositories: []machines.EnvironmentRepo{{URL: snapRepo, Scripts: scripts}}}
	spec.Prebuild.Enabled = true
	if _, err := pg.CreateEnvironment(ctx, machines.Environment{WorkspaceID: ws, ProjectID: e.proj.ID, Name: "web", Spec: spec}, "", ""); err != nil {
		t.Fatal(err)
	}
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if req.ExtraEnv["TON618_THREAD_ID"] != e.sending {
			return &harness.TurnOutcome{FinalText: "done"}, nil
		}
		e.cwd = req.Cwd
		if e.agent != "" {
			cmd := exec.Command("sh", "-ec", e.agent)
			cmd.Dir = req.Cwd
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+filepath.Join(e.drv.homeOf(req.Cwd), ".gitconfig"), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
			if out, err := cmd.CombinedOutput(); err != nil {
				e.t.Errorf("the agent: %v %s", err, out)
			}
			e.agent = ""
		}
		out, _ := exec.Command("sh", "-c", `cd "$1"; printf 'dir=%s installed=%s commit=%s' "$(basename "$(dirname "$PWD")")/$(basename "$PWD")" "$(cat node_modules/installed 2>/dev/null || echo NO)" "$(git log -1 --format=%s)"`, "sh", req.Cwd).CombinedOutput()
		e.seen = string(out)
		return &harness.TurnOutcome{FinalText: "done"}, nil
	}})
	e.coord = turn.NewCoordinator(pg, &dirNodes{root: root, rts: map[string]node.NodeRuntime{}}, reg, &captureBroadcaster{}, nil)
	e.coord.SetCloud(e.svc, func(_ context.Context, p protocol.Project) sandbox.RepoInfo {
		return sandbox.RepoInfo{Repo: protocol.NormalizeRepoRemote(p.RepoURL), DefaultBranch: "main", Enabled: true, InputsHash: func(locks map[string]string) string {
			return sandbox.InputsHash(1, "base", "small", locks)
		}}
	})
	e.coord.SetGitAccessSource(func(_ context.Context, in turn.GitAccessInput) (turn.GitAccess, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.refused[in.PersonID] {
			return turn.GitAccess{Message: "no access to acme/web", Fix: protocol.CheckoutFixRetry}, nil
		}
		return turn.GitAccess{Usable: true}, nil
	})
	e.coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return cloudBYOK })
	e.coord.SetTurnTokenIssuer(&senderIssuer{})
	t.Cleanup(func() { // before the folders go: a captain may be about to hear about its crew, and a snapshot may be built
		e.coord.Shutdown(ctx)
		e.svc.Stop()
	})
	return e
}

func (e *snapEnv) commit(branch, file, text string) {
	e.t.Helper()
	gitT(e.t, e.seed, "fetch", "-q", "origin")
	if exec.Command("git", "-C", e.seed, "switch", "-q", branch).Run() != nil {
		gitT(e.t, e.seed, "switch", "-q", "-c", branch, "origin/main")
	}
	if err := os.WriteFile(filepath.Join(e.seed, file), []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
	gitT(e.t, e.seed, "add", "-A")
	gitT(e.t, e.seed, "commit", "-q", "-m", branch+": "+text)
	gitT(e.t, e.seed, "push", "-q", "origin", "HEAD:"+branch)
}

// ran is what one turn found: how its sandbox started, what its agent saw, and the steps.
type ran struct {
	from, seen, setup, snapshot, log string
	th                               protocol.Thread
	row                              db.CloudSandboxRow
}

func (e *snapEnv) make(change func(*protocol.Thread)) protocol.Thread {
	e.t.Helper()
	in := protocol.Thread{WorkspaceID: e.ws, ProjectID: e.proj.ID, TargetID: e.cloud.ID, RunOn: "cloud", Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode}
	change(&in)
	th, err := e.pg.CreateThread(context.Background(), in)
	if err != nil {
		e.t.Fatal(err)
	}
	return th
}

func (e *snapEnv) onBranch(branch string) ran {
	return e.send(e.make(func(th *protocol.Thread) { th.Branch = branch }))
}

func (e *snapEnv) send(th protocol.Thread) ran {
	e.t.Helper()
	ctx := context.Background()
	e.mu.Lock()
	e.seen, e.sending = "THE AGENT DID NOT START", th.ID
	e.mu.Unlock()
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		e.t.Fatal(err)
	}
	now, err := e.pg.GetThread(ctx, th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	if ts, _ := e.pg.ListTurns(ctx, th.ID); len(ts) > 0 && ts[len(ts)-1].ErrorMessage != "" {
		e.t.Fatalf("turn %s: %s %+v", ts[len(ts)-1].Status, ts[len(ts)-1].ErrorMessage, now.CheckoutStatus)
	}
	out := ran{th: now, seen: e.seen}
	works := th.ID
	if th.ParentThreadID != "" {
		works = th.ParentThreadID
	}
	if out.row, err = e.pg.GetLiveThreadSandbox(ctx, works); err != nil {
		e.t.Fatal(err)
	}
	out.from = out.row.StartedFrom
	log, _ := os.ReadFile(filepath.Join(e.drv.root, out.row.ID, "setup.log"))
	out.log = strings.TrimSpace(string(log))
	if now.CheckoutStatus != nil {
		for _, s := range now.CheckoutStatus.Steps {
			switch s.ID {
			case protocol.CheckoutStepRefresh:
				out.setup = s.Status + " " + s.Detail
			case protocol.CheckoutStepSnapshot:
				out.snapshot = s.Status + " " + s.Detail
			}
		}
	}
	return out
}

func (e *snapEnv) onRemote(branch string) bool {
	return exec.Command("git", "--git-dir", e.remote, "rev-parse", "-q", "--verify", "refs/heads/"+branch).Run() == nil
}

func (e *snapEnv) row() db.CloudSnapshotRow {
	row, _ := e.pg.GetProjectCloudSnapshot(context.Background(), e.proj.ID)
	return row
}

// built waits until the project's snapshot is ready and isn't the one called not.
func (e *snapEnv) built(not string) db.CloudSnapshotRow {
	e.t.Helper()
	for i := 0; i < 100; i++ {
		if row := e.row(); row.Status == "ready" && row.SnapshotRef != not {
			return row
		} else if row.Status == "failed" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	row := e.row()
	e.t.Fatalf("no snapshot: %s %s\n%s", row.Status, row.Error, row.BuildLog)
	return row
}

func (e *snapEnv) wants(what string, r ran, from, seen, setup string) {
	e.t.Helper()
	if r.from != from || !strings.Contains(r.seen, seen) || !strings.HasPrefix(r.setup, setup) {
		e.t.Errorf("%s: started from %s, the agent saw %q, setup %q (ran: %q); want %s, %q, %q", what, r.from, r.seen, r.setup, r.log, from, seen, setup)
	}
}

// A thread on a branch of its own has the dependencies, from the snapshot or from the setup, and starts at the newest main.
func TestABranchThreadFromTheProjectsSnapshotWorks(t *testing.T) {
	e := newSnapEnv(t)
	first := e.onBranch("ton618/one")
	e.wants("no snapshot yet", first, "template", "installed=lock one commit=main: lock one", "completed")
	if first.snapshot != "skipped skipped: there is none yet" {
		t.Errorf("why there was none: %q", first.snapshot)
	}
	snap := e.built("")
	if snap.Branch != "main" || !snap.IsDefaultBranch || snap.InputsHash == "" {
		t.Errorf("the snapshot: %+v", snap)
	}
	r := e.onBranch("ton618/two")
	e.wants("a new branch", r, "snapshot", "installed=lock one commit=main: lock one", "skipped skipped: inputs unchanged")
	if r.th.WorktreePath != "" || !e.onRemote("ton618/two") {
		t.Errorf("a new branch: worktree %q, pushed %v", r.th.WorktreePath, e.onRemote("ton618/two"))
	}
	e.commit("feature", "code.txt", "feature work")
	e.wants("a branch on the remote", e.onBranch("feature"), "snapshot", "installed=lock one commit=feature: feature work", "skipped skipped: inputs unchanged")
	e.commit("newlock", "package-lock.json", "lock two")
	e.wants("a branch with other lockfiles", e.onBranch("newlock"), "snapshot", "installed=lock two commit=newlock: lock two", "completed")
	e.commit("main", "code.txt", "main moved on")
	e.wants("main has moved on", e.onBranch("ton618/five"), "snapshot", "installed=lock one commit=main: main moved on", "skipped skipped: inputs unchanged")
	e.wants("a thread without a branch", e.onBranch(""), "snapshot", "installed=lock one commit=main: main moved on", "skipped skipped: inputs unchanged")
	if row := e.row(); row.SnapshotRef != snap.SnapshotRef || row.Status != "ready" {
		t.Errorf("a young snapshot was built again for one commit: %+v", row)
	}
	again := e.send(r.th)
	e.wants("the next turn", again, "snapshot", "installed=lock one", "skipped skipped: the sandbox is already set up")
}

// Main's lockfiles changed: the snapshot is replaced by one of the newest main, and the old one is deleted after that.
func TestTheProjectsSnapshotIsReplaced(t *testing.T) {
	e, ctx := newSnapEnv(t), context.Background()
	e.onBranch("ton618/one")
	old := e.built("")
	e.commit("main", "package-lock.json", "lock two")
	r := e.onBranch("ton618/two") // it doesn't wait for the new one
	e.wants("before the new one", r, "snapshot", "installed=lock two commit=main: lock two", "completed")
	time.Sleep(300 * time.Millisecond)
	if row := e.row(); row.SnapshotRef != old.SnapshotRef || row.Status != "ready" {
		t.Fatalf("it was built twice within the hour: %+v", row)
	}
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_snapshots SET build_finished_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	e.onBranch("ton618/three")
	now := e.built(old.SnapshotRef)
	if now.ID != old.ID || now.SourceCommit == old.SourceCommit || now.InputsHash == old.InputsHash || now.Trigger != protocol.CloudTriggerLockfile {
		t.Errorf("replaced: %+v", now)
	}
	e.svc.Reconcile(ctx)
	if left := e.drv.Snapshots(); len(left) != 1 || left[0] != now.SnapshotRef {
		t.Errorf("stored at the provider: %v, want only %s", left, now.SnapshotRef)
	}
	e.wants("from the new one", e.onBranch("ton618/four"), "snapshot", "installed=lock two commit=main: lock two", "skipped skipped: inputs unchanged")
}

// Two members of a workspace. The one without access to the repository gets nothing of it, also not in a captain's chat, which
// goes on without the code.
func TestOnlyWhoMayReadTheRepositoryStartsFromItsSnapshot(t *testing.T) {
	e, ctx := newSnapEnv(t), context.Background()
	var ids []string
	for _, name := range []string{"ada", "bob"} {
		u, err := e.pg.CreateUser(ctx, protocol.User{WorkspaceID: e.ws, Name: name, Email: name + "-" + e.ws + "@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, u.ID)
	}
	e.refused[ids[1]] = true
	captain := func(person string) protocol.Thread {
		return e.make(func(th *protocol.Thread) {
			th.CreatedByUserID, th.IsCaptain, th.BotConfig = person, true, &protocol.BotConfig{}
		})
	}
	e.send(e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.Branch = ids[0], "ton618/ada" }))
	e.built("")
	if r := e.send(captain(ids[0])); r.from != "snapshot" {
		t.Errorf("the member with access started from the %s: %s", r.from, r.snapshot)
	}
	files := func(r ran) string {
		out, _ := exec.Command("find", filepath.Join(e.drv.root, r.row.ID), "-name", "package-lock.json").Output()
		return string(out)
	}
	th := captain(ids[1])
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	row, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil || row.StartedFrom != "template" || files(ran{row: row}) != "" {
		t.Errorf("the member without access: from %q, files %q, %v", row.StartedFrom, files(ran{row: row}), err)
	}
	own := e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.Branch = ids[1], "ton618/bob" })
	if _, err := e.coord.StartTurn(ctx, own.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, own.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.GetLiveThreadSandbox(ctx, own.ID); !errors.Is(err, db.ErrNotFound) {
		t.Errorf("a thread of the member without access got a sandbox: %v", err)
	}
}

// A thread that joins the sandbox of another one gets a worktree, and the setup runs there too.
func TestAThreadThatJoinsASandboxIsSetUp(t *testing.T) {
	e, ctx := newSnapEnv(t), context.Background()
	u, err := e.pg.CreateUser(ctx, protocol.User{WorkspaceID: e.ws, Name: "ada", Email: "ada-" + e.ws + "@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	captain := e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.IsCaptain = u.ID, true })
	crew := func(branch string) protocol.Thread {
		return e.make(func(th *protocol.Thread) { th.CreatedByUserID, th.CaptainID, th.Branch = u.ID, captain.ID, branch })
	}
	one := e.send(crew("ton618/one"))
	if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, one.row.ID); err != nil {
		t.Fatal(err)
	}
	two := crew("ton618/two")
	if err := e.pg.JoinCloudSandbox(ctx, one.row.ID, two.ID, 3); err != nil {
		t.Fatal(err)
	}
	r := e.send(two)
	if r.row.ID != one.row.ID {
		t.Fatalf("it works in %s, not in %s", r.row.ID, one.row.ID)
	}
	e.wants("the second thread", r, "template", "installed=lock one", "completed")
	if r.th.WorktreePath == "" || one.th.WorktreePath != "" {
		t.Errorf("worktrees: the first %q, the second %q", one.th.WorktreePath, r.th.WorktreePath)
	}
	e.wants("its next turn", e.send(r.th), "template", "installed=lock one", "skipped skipped: the sandbox is already set up")
	if back := e.send(one.th); back.th.WorktreePath != "" || !strings.Contains(back.seen, "installed=lock one") {
		t.Errorf("the first thread afterwards: %q in %q", back.seen, back.th.WorktreePath)
	}
}

// Two people's projects of one repository, whose setups install different things (found by TH-2784): the second one never sees the
// first one's.
func TestTwoProjectsOfARepositoryHaveTheirOwnSetup(t *testing.T) {
	e, ctx := newSnapEnv(t), context.Background()
	e.onBranch("ton618/first")
	first := e.built("")
	other, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "web-desktop", RepoURL: snapRepo, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	spec := machines.EnvironmentSpec{Repositories: []machines.EnvironmentRepo{{URL: snapRepo, Scripts: machines.SetupScripts{Initialize: "mkdir -p node_modules && printf desktop > node_modules/installed"}}}}
	spec.Prebuild.Enabled = true
	if _, err := e.pg.CreateEnvironment(ctx, machines.Environment{WorkspaceID: e.ws, ProjectID: other.ID, Name: "web-desktop", Spec: spec}, "", ""); err != nil {
		t.Fatal(err)
	}
	e.proj = other
	e.wants("the second project", e.onBranch("ton618/other"), "template", "installed=desktop", "completed")
	second := e.built("")
	r := e.onBranch("ton618/again")
	e.wants("the second project again", r, "snapshot", "installed=desktop", "skipped skipped: inputs unchanged")
	if second.ID == first.ID || second.SnapshotRef == first.SnapshotRef || r.row.SnapshotRef != second.SnapshotRef || r.log != "" {
		t.Errorf("it started from %s, its own is %s, the first one's is %s; the first one's setup left %q", r.row.SnapshotRef, second.SnapshotRef, first.SnapshotRef, r.log)
	}
}

// The project's snapshot is at one service, and the next sandbox starts at another: the first one is full, or the workspace got its
// own service meanwhile. It starts from the template, so its setup runs and the agent has its dependencies (TON-626).
func TestTheSetupRunsWhenTheSnapshotIsAtAnotherService(t *testing.T) {
	t.Run("the first service is full", func(t *testing.T) { setupAtAnotherService(t, false) })
	t.Run("the workspace has its own", func(t *testing.T) { setupAtAnotherService(t, true) })
}

func setupAtAnotherService(t *testing.T, own bool) {
	e := newSnapEnv(t)
	ctx := context.Background()
	e.onBranch("ton618/one")
	snap := e.built("")
	id := fmt.Sprintf("svc_other_%d", time.Now().UnixNano())
	other := db.CloudServiceRow{ID: id, Name: id, Provider: "fake", Enabled: true, Priority: -5, MaxRunning: 5, Source: "db", Config: json.RawMessage(`{}`)}
	if own {
		other.WorkspaceID = e.ws
	} else if _, err := e.pg.Pool().Exec(ctx, `UPDATE cloud_services SET max_running = 1 WHERE id = $1`, snap.ServiceID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.UpsertCloudService(ctx, other, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.pg.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE service_id = $1`, id)
		_, _ = e.pg.Pool().Exec(ctx, `DELETE FROM cloud_services WHERE id = $1`, id)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.MaxRunning = "e2b", 50
	svc := sandbox.New(sandbox.Options{Store: e.pg, Config: cfg, Scope: "t614", Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != id && r.ID != snap.ServiceID {
				return nil, errors.New("other")
			}
			return e.drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	e.coord.SetCloud(svc, func(_ context.Context, p protocol.Project) sandbox.RepoInfo {
		return sandbox.RepoInfo{Repo: protocol.NormalizeRepoRemote(p.RepoURL), DefaultBranch: "main", Enabled: true, InputsHash: func(locks map[string]string) string {
			return sandbox.InputsHash(1, "base", "small", locks)
		}}
	})
	r := e.onBranch("ton618/two")
	if r.row.ServiceID != id || r.snapshot == "" {
		t.Errorf("it runs at %s, the thread says %q about the snapshot", r.row.ServiceID, r.snapshot)
	}
	e.wants("a sandbox from the template", r, "template", "installed=lock one", "completed")
}
