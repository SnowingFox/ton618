package sandbox_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// TON-212: deleting a project deletes its repository's snapshots at their service, best effort
// right away and then by the reconciler until the service confirms; a build that finishes after
// its row went doesn't leave its fresh snapshot behind.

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
	br, err := e.svc.RebuildSnapshot(ctx, proj.ID, e.ws, info, "feature")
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
	if err := e.store.DeleteProject(ctx, proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.GetCloudSnapshot(ctx, mainRow.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the row must go with the project: %v", err)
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
	if len(pending) != 1 || pending[0].Attempts != 1 || pending[0].LastError == "" {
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
	close(g.release)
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
