package sandbox_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// TON-212: deleting a project deletes its repository's snapshots at their service, best effort
// right away and then by the reconciler until the service confirms; a build that finishes after
// its row went doesn't leave its fresh snapshot behind.

// projectOf is the test's project on a repository, always the same one.
func projectOf(t *testing.T, e *env, repo string) string {
	t.Helper()
	ctx := context.Background()
	var id string
	if err := e.store.Pool().QueryRow(ctx, `SELECT id FROM projects WHERE workspace_id = $1 AND repo_url = $2`, e.ws, "https://"+repo).Scan(&id); err == nil {
		return id
	}
	p, err := e.store.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "p-" + uuid.NewString()[:8], RepoURL: "https://" + repo, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID // it goes with the workspace
}

func allSnapshots(e *env) []string {
	var out []string
	for _, d := range e.drivers {
		out = append(out, d.Snapshots()...)
	}
	return out
}

func waitNoSnapshots(t *testing.T, e *env, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for len(allSnapshots(e)) > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("snapshots left at the service: %v", allSnapshots(e))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func repoProject(t *testing.T, e *env, repoURL string) protocol.Project {
	t.Helper()
	p, err := e.store.CreateProject(context.Background(), protocol.Project{WorkspaceID: e.ws, Name: "rel-" + e.thread.ID[:6],
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/rel-" + e.thread.ID[:6], RepoURL: repoURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteProject(context.Background(), p.ID) })
	return p
}

func TestDeletedProjectSnapshotsAreDeletedAtTheService(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(&scrubRunner{})
	repo := "github.com/acme/gone-" + e.thread.ID[:6]
	proj := repoProject(t, e, "https://"+repo+".git")
	info := sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	mainRow, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, mainRow.ID, "ready")
	second := repoProject(t, e, "https://"+repo) // the same repository, and a snapshot of its own
	br, err := e.svc.RebuildSnapshot(ctx, second.ID, e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, br.ID, "ready")
	if n := len(allSnapshots(e)); n != 2 {
		t.Fatalf("snapshots at the service = %d, want 2", n)
	}

	// The service is down for the first attempt: the delete stays queued with its error...
	for _, d := range e.drivers {
		d.FailNext("deleteSnapshot", &sandbox.ProviderError{Op: "delete snapshot", Status: 503, Kind: sandbox.ErrRetryable, Message: "unavailable"})
	}
	for _, id := range []string{proj.ID, second.ID} {
		if err := e.store.DeleteProject(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.store.GetCloudSnapshot(ctx, mainRow.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the row must go with the project: %v", err)
	}
	// A failed service load must not acknowledge either provider delete.
	unloaded := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg})
	unloaded.Reconcile(ctx)
	if n := len(allSnapshots(e)); n != 2 {
		t.Fatalf("unloaded service lost snapshots: %d", n)
	}
	e.svc.Reconcile(ctx)
	if n := len(allSnapshots(e)); n != 1 {
		t.Fatalf("after a failed attempt: %d snapshots left, want 1 (the other was deleted)", n)
	}
	dels, _ := e.store.ListOrphanSnapshotDeletes(ctx, 1000)
	var pending []db.OrphanSnapshotDelete
	for _, d := range dels {
		if d.WorkspaceID == e.ws {
			pending = append(pending, d)
		}
	}
	if len(pending) != 1 || pending[0].Attempts != 2 || pending[0].LastError == "" {
		t.Fatalf("the failed delete must stay queued with its attempt: %+v", pending)
	}
	// ...and the next pass finishes it.
	e.svc.Reconcile(ctx)
	if left := allSnapshots(e); len(left) != 0 {
		t.Fatalf("the reconciler must retry until the snapshot is gone: %v", left)
	}
	dels, _ = e.store.ListOrphanSnapshotDeletes(ctx, 1000)
	for _, d := range dels {
		if d.WorkspaceID == e.ws {
			t.Fatalf("a done delete must leave the queue: %+v", d)
		}
	}
}

func TestDeleteReleasedSnapshotsRunsAtOnce(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	e.svc.SetSetupRunner(&scrubRunner{})
	repo := "github.com/acme/now-" + e.thread.ID[:6]
	proj := repoProject(t, e, "https://"+repo)
	row, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, row.ID, "ready")
	if err := e.store.DeleteProject(ctx, proj.ID); err != nil {
		t.Fatal(err)
	}
	// What the API calls after the delete: no reconcile pass needed.
	t.Cleanup(e.svc.Stop)
	e.svc.DeleteReleasedSnapshots()
	waitNoSnapshots(t, e, 5*time.Second)
}

// gatedRunner holds the build in RunSetup until released.
type gatedRunner struct {
	once    sync.Once
	started chan struct{}
	release chan struct{}
}

func (g *gatedRunner) RunSetup(context.Context, *sandbox.Started, sandbox.SetupJob, func(string)) (sandbox.SetupResult, error) {
	g.once.Do(func() { close(g.started) })
	<-g.release
	return sandbox.SetupResult{SourceCommit: "abc123", InputsHash: "h1"}, nil
}
func (g *gatedRunner) Scrub(context.Context, *sandbox.Started, func(string)) error { return nil }

func TestBuildFinishingAfterItsProjectWasDeletedLeavesNoSnapshot(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	g := &gatedRunner{started: make(chan struct{}), release: make(chan struct{})}
	e.svc.SetSetupRunner(g)
	t.Cleanup(e.svc.Stop)
	unblock := sync.OnceFunc(func() { close(g.release) })
	t.Cleanup(unblock)
	repo := "github.com/acme/late-" + e.thread.ID[:6]
	proj := repoProject(t, e, "https://"+repo)
	row, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-g.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the build never reached setup")
	}
	// The project goes while the build runs; then the build takes its snapshot.
	if err := e.store.DeleteProject(ctx, proj.ID); err != nil {
		t.Fatal(err)
	}
	unblock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		dels, _ := e.store.ListOrphanSnapshotDeletes(ctx, 1000)
		queued := false
		for _, d := range dels {
			queued = queued || d.WorkspaceID == e.ws
		}
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the late build's snapshot was never queued for deletion (row %s, service has %v)", row.ID, allSnapshots(e))
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.svc.Reconcile(ctx)
	if left := allSnapshots(e); len(left) != 0 {
		t.Fatalf("the late build's snapshot must be deleted at the service: %v", left)
	}
	if _, err := e.store.GetCloudSnapshot(ctx, row.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the late build must not bring the row back: %v", err)
	}
}

// Exercise the real driver against an endpoint that can only delete whole templates. New builds
// must be independently deletable, even across a delete/re-add or another project of the same repository.
func TestReleasedE2BTemplatesDoNotDeleteReplacementsOrSiblings(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.SnapshotExpireAfter = time.Hour }, "a")
	ctx := context.Background()
	srv := e2btest.New(e2btest.Options{APIKey: "k", NoTagDelete: true, Exec: e2btest.ExecRecord})
	t.Cleanup(srv.Close)
	driver, err := e2b.New(e2b.Config{APIURL: srv.URL, SandboxURL: srv.URL, APIKey: "k", Template: "base"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Nodes: &nodes{up: map[string]bool{"*": true}},
		Tokens: tokens{}, Scope: "test-" + e.ws, ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[r.ID] == nil {
				return nil, errors.New("unrelated service")
			}
			return driver, nil
		}}})
	t.Cleanup(e.svc.Stop)
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	e.svc.SetSetupRunner(&stepRunner{})
	info := sandbox.RepoInfo{Repo: "github.com/acme/recreate", DefaultBranch: "main", Enabled: true}
	p := repoProject(t, e, "https://"+info.Repo)
	build := func(project string) db.CloudSnapshotRow {
		row, err := e.svc.RebuildSnapshot(ctx, project, e.ws, info, "")
		if err != nil {
			t.Fatal(err)
		}
		return waitSnapshot(t, e, row.ID, "ready")
	}
	old := build(p.ID)
	if err := e.store.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	p = repoProject(t, e, "https://"+info.Repo)
	current, sibling := build(p.ID), build(repoProject(t, e, "https://"+info.Repo).ID)
	if old.SnapshotRef == current.SnapshotRef {
		t.Fatal("a delayed delete of the old generation could destroy its replacement")
	}
	// A stale duplicate receipt for a currently owned ref is harmless.
	if err := e.store.QueueOrphanSnapshotDelete(ctx, e.ws, current.ServiceID, sibling.SnapshotRef); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if len(srv.Snapshots()) != 2 {
		t.Fatalf("expected only replacement and sibling: %v", srv.Snapshots())
	}
	if _, err := e.store.ExpireCloudSnapshot(ctx, sibling.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if left := srv.Snapshots(); len(left) != 1 || left[0] != current.SnapshotRef {
		t.Fatalf("deleting a sibling took the new snapshot: %v", left)
	}
	if err := e.store.SetProjectRepoURL(ctx, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if len(srv.Snapshots()) != 0 {
		t.Fatalf("provider still holds %v", srv.Snapshots())
	}
	var deletes int
	for _, req := range srv.Requests() {
		if req.Method == http.MethodDelete && strings.HasPrefix(req.Path, "/templates/") {
			deletes++
		}
	}
	if deletes != 3 {
		t.Fatalf("got %d template deletes, want one per generation", deletes)
	}
}

// Two projects of one repository have a snapshot each: deleting a project takes its own with it, and leaves the other's.
// Also confirms an orphan delete targeting a permanently deleted service row clears cleanly.
func TestTwoProjectsOfARepositoryAndDeletedServiceCleanup(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.SnapshotExpireAfter = time.Hour }, "a")
	ctx := context.Background()
	srv := e2btest.New(e2btest.Options{APIKey: "k", NoTagDelete: true, Exec: e2btest.ExecRecord})
	t.Cleanup(srv.Close)
	driver, err := e2b.New(e2b.Config{APIURL: srv.URL, SandboxURL: srv.URL, APIKey: "k", Template: "base"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Nodes: &nodes{up: map[string]bool{"*": true}},
		Tokens: tokens{}, Scope: "test-" + e.ws, ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if e.drivers[r.ID] == nil {
				return nil, errors.New("unrelated service")
			}
			return driver, nil
		}}})
	t.Cleanup(e.svc.Stop)
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	e.svc.SetSetupRunner(&stepRunner{})

	repo := "github.com/acme/multi-" + e.thread.ID[:6]
	p1, err := e.store.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "m1-" + e.thread.ID[:6],
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/m1", RepoURL: "https://" + repo + ".git"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteProject(context.Background(), p1.ID) })
	p2, err := e.store.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "m2-" + e.thread.ID[:6],
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/m2", RepoURL: "git@github.com:acme/multi-" + e.thread.ID[:6] + ".git"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteProject(context.Background(), p2.ID) })

	info := sandbox.RepoInfo{Repo: repo, DefaultBranch: "main", Enabled: true}
	mainRow, err := e.svc.RebuildSnapshot(ctx, p1.ID, e.ws, info, "main")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, mainRow.ID, "ready")
	featRow, err := e.svc.RebuildSnapshot(ctx, p2.ID, e.ws, info, "")
	if err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, e, featRow.ID, "ready")
	if len(srv.Snapshots()) != 2 {
		t.Fatalf("snapshots at service = %v, want 2", srv.Snapshots())
	}

	if mainRow.ID == featRow.ID || mainRow.ProjectID != p1.ID || featRow.ProjectID != p2.ID {
		t.Fatalf("rows: %+v %+v", mainRow, featRow)
	}
	if err := e.store.DeleteProject(ctx, p1.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if now, err := e.store.GetCloudSnapshot(ctx, featRow.ID); err != nil || len(srv.Snapshots()) != 1 || srv.Snapshots()[0] != now.SnapshotRef {
		t.Fatalf("after the first project went: %v, %v", srv.Snapshots(), err)
	}

	if err := e.store.DeleteProject(ctx, p2.ID); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	if len(srv.Snapshots()) != 0 {
		t.Fatalf("last project deleted, provider still holds %v", srv.Snapshots())
	}
	for _, id := range []string{mainRow.ID, featRow.ID} {
		if _, err := e.store.GetCloudSnapshot(ctx, id); !errors.Is(err, db.ErrNotFound) {
			t.Fatalf("snapshot %s still exists after last project deleted: %v", id, err)
		}
	}

	// An orphan delete for a service permanently deleted from cloud_services clears instead of
	// retrying forever.
	const goneSvc = "svc_permanently_deleted"
	if err := e.store.QueueOrphanSnapshotDelete(ctx, e.ws, goneSvc, "sandbox/dead:main"); err != nil {
		t.Fatal(err)
	}
	e.svc.Reconcile(ctx)
	dels, err := e.store.ListOrphanSnapshotDeletes(ctx, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dels {
		if d.ServiceID == goneSvc {
			t.Fatalf("orphan delete for permanently removed service stayed queued: %+v", d)
		}
	}
}
