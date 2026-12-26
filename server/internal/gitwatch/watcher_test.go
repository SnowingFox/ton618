package gitwatch_test

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gitwatch"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type memStore struct {
	mu      sync.Mutex
	threads map[string]protocol.Thread
	target  protocol.ExecutionTarget
	updates int
	project protocol.Project // "" = there is none
}

func (m *memStore) ListThreads(_ context.Context, _ db.ThreadFilter) ([]protocol.Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]protocol.Thread, 0, len(m.threads))
	for _, t := range m.threads {
		out = append(out, t)
	}
	return out, nil
}
func (m *memStore) GetThread(_ context.Context, id string) (protocol.Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.threads[id]
	if !ok {
		return protocol.Thread{}, db.ErrNotFound
	}
	return t, nil
}
func (m *memStore) UpdateThread(_ context.Context, t protocol.Thread) (protocol.Thread, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.threads[t.ID] = t
	m.updates++
	return t, nil
}
func (m *memStore) GetTarget(_ context.Context, id string) (protocol.ExecutionTarget, error) {
	if id != m.target.ID {
		return protocol.ExecutionTarget{}, db.ErrNotFound
	}
	return m.target, nil
}
func (m *memStore) GetProject(context.Context, string) (protocol.Project, error) {
	if m.project.ID == "" {
		return m.project, errors.New("none")
	}
	return m.project, nil
}

type nodes struct{ rt node.NodeRuntime }

// daemonNode looks like a remote ton618-daemon host: same commands, but not the server's
// own filesystem, so the watcher must use the exec-based fingerprint.
type daemonNode struct{ *node.EmbeddedLocalNode }

func (d daemonNode) Info() protocol.NodeInfo {
	info := d.EmbeddedLocalNode.Info()
	info.Embedded = false
	return info
}

func (n nodes) GetNode(string) (node.NodeRuntime, bool) { return n.rt, n.rt != nil }

type events struct {
	mu  sync.Mutex
	evs []protocol.WorkspaceEvent
}

func (e *events) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	e.mu.Lock()
	e.evs = append(e.evs, ev)
	e.mu.Unlock()
}
func (e *events) take() []protocol.WorkspaceEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.evs
	e.evs = nil
	return out
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TEMPLATE_DIR=",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setup(t *testing.T, remoteHost bool) (string, *memStore, *events, *gitwatch.Watcher) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not installed")
	}
	base, _ := filepath.EvalSymlinks(t.TempDir())
	repo := filepath.Join(base, "demo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")

	now := time.Now().UTC().Format(time.RFC3339Nano)
	store := &memStore{
		target: protocol.ExecutionTarget{ID: "tgt", NodeID: "local-node", Kind: protocol.TargetKindLocal},
		threads: map[string]protocol.Thread{
			"t1": {ID: "t1", TargetID: "tgt", Cwd: repo, Branch: "main", LastActivityAt: now},
			"t2": {ID: "t2", TargetID: "tgt", Cwd: repo, Branch: "main", LastActivityAt: now},
			// Stale and archived threads are not watched.
			"old":  {ID: "old", TargetID: "tgt", Cwd: repo, Branch: "main", LastActivityAt: "2020-01-01T00:00:00Z"},
			"arch": {ID: "arch", TargetID: "tgt", Cwd: repo, Branch: "main", Archived: true, LastActivityAt: now},
		},
	}
	var rt node.NodeRuntime = node.NewEmbeddedLocalNode("local-node", "default", "", filepath.Join(base, "wt"))
	if remoteHost {
		rt = daemonNode{rt.(*node.EmbeddedLocalNode)}
	}
	ev := &events{}
	w := gitwatch.New(gitwatch.Config{Logger: log.New(io.Discard, "", 0)}, store, nodes{rt: rt}, ev, nil)
	return repo, store, ev, w
}

func runDetection(t *testing.T, remoteHost bool) {
	repo, store, ev, w := setup(t, remoteHost)
	ctx := context.Background()

	// First pass learns the baseline; nothing changed, so no thread updates.
	w.Poll(ctx, true)
	if store.updates != 0 {
		t.Fatalf("baseline poll must not update threads, got %d updates", store.updates)
	}
	ev.take()

	// Unchanged repo: fingerprint short-circuits, no events.
	w.Poll(ctx, true)
	if got := ev.take(); len(got) != 0 {
		t.Fatalf("unchanged repo must not broadcast, got %+v", got)
	}

	// An agent switches branch in place.
	git(t, repo, "switch", "-q", "-c", "feat/agent")
	w.Poll(ctx, true)
	for _, id := range []string{"t1", "t2"} {
		if th, _ := store.GetThread(ctx, id); th.Branch != "feat/agent" {
			t.Fatalf("%s branch = %q, want feat/agent", id, th.Branch)
		}
	}
	if th, _ := store.GetThread(ctx, "old"); th.Branch != "main" {
		t.Fatalf("stale thread must not be touched, got %q", th.Branch)
	}
	got := ev.take()
	var sawGit, sawThread int
	for _, e := range got {
		switch e.Type {
		case "git.changed":
			sawGit++
			if e.TargetID != "tgt" || e.Head == nil || e.Head.Branch != "feat/agent" || len(e.ThreadIDs) != 2 {
				t.Fatalf("bad git.changed: %+v", e)
			}
		case "thread.updated":
			sawThread++
		}
	}
	if sawGit != 1 || sawThread != 2 {
		t.Fatalf("expected 1 git.changed + 2 thread.updated, got %+v", got)
	}

	// Adding a worktree elsewhere changes the fingerprint (worktrees/ dir) and emits git.changed
	// for UIs to refresh branch lists, without touching the threads' branch.
	git(t, repo, "worktree", "add", "-q", "-b", "feat/side", filepath.Join(filepath.Dir(repo), "side"))
	w.Poll(ctx, true)
	got = ev.take()
	for _, e := range got {
		if e.Type == "thread.updated" {
			t.Fatalf("worktree add elsewhere must not update threads: %+v", got)
		}
	}
	if th, _ := store.GetThread(ctx, "t1"); th.Branch != "feat/agent" {
		t.Fatalf("t1 branch changed unexpectedly: %q", th.Branch)
	}
}

func TestWatcherDetectsBranchSwitchLocalFingerprint(t *testing.T) {
	runDetection(t, false)
}

// A local-kind target on a remote daemon node is not the server's filesystem: the watcher
// must take the exec-based fingerprint path instead of stat'ing paths on the server.
func TestWatcherDetectsBranchSwitchRemoteFingerprint(t *testing.T) {
	runDetection(t, true)
}

func TestWatcherPicksUpThreadMovedIntoWorktree(t *testing.T) {
	repo, store, _, w := setup(t, false)
	ctx := context.Background()
	wt := filepath.Join(filepath.Dir(repo), "wt-feat")
	git(t, repo, "worktree", "add", "-q", "-b", "feat/wt", wt)

	// A thread whose cwd points straight into the worktree (e.g. created via `ton wt create`
	// before worktreePath was persisted) gets worktreePath + branch filled in.
	th := store.threads["t1"]
	th.Cwd = wt
	store.threads["t1"] = th
	w.CheckThread("t1")
	w.Poll(ctx, true)
	got, _ := store.GetThread(ctx, "t1")
	if got.WorktreePath != wt || got.Branch != "feat/wt" || got.Cwd != repo {
		t.Fatalf("expected thread re-pointed to worktree, got %+v", got)
	}
}

func TestApplyHead(t *testing.T) {
	th := protocol.Thread{ID: "x", Cwd: "/r", Branch: "main"}
	if _, ok := gitwatch.ApplyHead(th, &protocol.GitHeadInfo{IsRepo: false}); ok {
		t.Fatal("plain folder must not change the thread")
	}
	if _, ok := gitwatch.ApplyHead(th, &protocol.GitHeadInfo{IsRepo: true, Branch: "main", Head: "a"}); ok {
		t.Fatal("same branch must not change the thread")
	}
	if got, ok := gitwatch.ApplyHead(th, &protocol.GitHeadInfo{IsRepo: true, Detached: true, Head: "a"}); ok || got.Branch != "main" {
		t.Fatal("detached head keeps the last branch")
	}
	got, ok := gitwatch.ApplyHead(th, &protocol.GitHeadInfo{IsRepo: true, Branch: "feat/y"})
	if !ok || got.Branch != "feat/y" {
		t.Fatalf("branch switch: %+v", got)
	}
}

func TestLocalFingerprintChangesOnHeadMove(t *testing.T) {
	repo, _, _, _ := setup(t, false)
	common := filepath.Join(repo, ".git")
	a := gitwatch.LocalFingerprint(common, common)
	if a == "" || a != gitwatch.LocalFingerprint(common, common) {
		t.Fatal("fingerprint must be stable for an unchanged repo")
	}
	git(t, repo, "switch", "-q", "-c", "x")
	if b := gitwatch.LocalFingerprint(common, common); b == a {
		t.Fatal("fingerprint must change after a branch switch")
	}
}

// stays is a coordinator that knows which threads work in their project's folder.
type stays map[string]bool

func (stays) IsTurnActive(string) bool { return false }
func (s stays) ProjectFolderFor(_ context.Context, t protocol.Thread, p protocol.Project) (string, bool, error) {
	return p.Cwd, s[t.ID], nil
}

// A project in the cloud can still have the path of its last computer. On another computer that is somebody else's folder, so
// a thread there never shows its branch (TON-509).
func TestWatcherAsksWhoseFolderItIs(t *testing.T) {
	for name, turns := range map[string]gitwatch.TurnActivity{"with the coordinator": stays{"t1": true}, "without it": nil} {
		repo, store, _, _ := setup(t, false)
		store.project = protocol.Project{ID: "p", Cwd: repo, RepoURL: "https://github.com/acme/web.git"}
		for _, id := range []string{"t1", "t2"} {
			th := store.threads[id]
			th.Cwd, th.ProjectID = "", "p"
			store.threads[id] = th
		}
		w := gitwatch.New(gitwatch.Config{Logger: log.New(io.Discard, "", 0)}, store, nodes{rt: node.NewEmbeddedLocalNode("local-node", "default", "", t.TempDir())}, &events{}, turns)
		w.Poll(context.Background(), true)
		git(t, repo, "switch", "-q", "-c", "somebody-elses")
		w.Poll(context.Background(), true)
		for id, want := range map[string]string{"t1": map[bool]string{true: "somebody-elses", false: "main"}[turns != nil], "t2": "main"} {
			if th, _ := store.GetThread(context.Background(), id); th.Branch != want {
				t.Errorf("%s: %s shows %q, want %q", name, id, th.Branch, want)
			}
		}
	}
}
