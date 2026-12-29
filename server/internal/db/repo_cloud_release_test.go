package db_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-212, TON-614: a project's cloud snapshot goes with it (deleted, or moved to another repository). The row goes at once and
// every ref it held (current and still pending) is queued in cloud_snapshot_deletes for the reconciler. Another project on the same
// repository has its own.

// readySnapshot makes a ready snapshot row with ref on svc (plus one replaced ref still owed).
func readySnapshot(t *testing.T, store *db.DB, p protocol.Project, svc, ref, replaced string) db.CloudSnapshotRow {
	t.Helper()
	ctx := context.Background()
	row, err := store.EnsureProjectCloudSnapshot(ctx, "snp_"+uuid.NewString()[:12], p.WorkspaceID, p.ID, protocol.NormalizeRepoRemote(p.RepoURL), "main")
	if err != nil {
		t.Fatal(err)
	}
	finish := func(r string) {
		if _, _, err := store.QueueCloudSnapshotBuild(ctx, row.ID, protocol.CloudTriggerManual, "", protocol.Cause{}); err != nil {
			t.Fatal(err)
		}
		if ok, err := store.StartCloudSnapshotBuild(ctx, row.ID, "", time.Now()); err != nil || !ok {
			t.Fatalf("start build: %v %v", ok, err)
		}
		if _, err := store.FinishCloudSnapshotBuild(ctx, row.ID, db.CloudSnapshotResult{OK: true, Provider: "e2b", ServiceID: svc, SnapshotRef: r,
			SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if replaced != "" {
		finish(replaced)
	}
	finish(ref)
	row, _ = store.GetCloudSnapshot(ctx, row.ID)
	if row.SnapshotRef != ref || (replaced != "" && len(row.PendingDeletes) != 1) {
		t.Fatalf("fixture snapshot: %+v", row)
	}
	return row
}

func orphanRefs(t *testing.T, store *db.DB, svc string) map[string]bool {
	t.Helper()
	dels, err := store.ListOrphanSnapshotDeletes(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, d := range dels {
		if d.ServiceID == svc {
			out[d.Ref] = true
		}
	}
	return out
}

func newSnapshotWorkspace(t *testing.T, store *db.DB) (ws, svc string) {
	t.Helper()
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	w, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "snap-release-" + suffix, Slug: "snap-release-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	svc = "svc_rel_" + suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_snapshot_deletes WHERE service_id = $1`, svc)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, w.ID)
	})
	return w.ID, svc
}

func newRepoProject(t *testing.T, store *db.DB, ws, name, repoURL string) protocol.Project {
	t.Helper()
	p, err := store.CreateProject(context.Background(), protocol.Project{WorkspaceID: ws, Name: name + "-" + uuid.NewString()[:6],
		TargetID: db.DefaultLocalTargetID, Cwd: "/tmp/" + name, RepoURL: repoURL})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), p.ID) })
	return p
}

func TestDeletingAProjectReleasesItsCloudSnapshot(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	ws, svc := newSnapshotWorkspace(t, store)
	suffix := uuid.NewString()[:8]
	a := newRepoProject(t, store, ws, "web-a", "https://github.com/acme/web-"+suffix+".git")
	b := newRepoProject(t, store, ws, "web-b", "git@github.com:acme/web-"+suffix+".git") // the same repository
	aRow := readySnapshot(t, store, a, svc, "sandbox/web-a:main", "sandbox/web-a:old")
	bRow := readySnapshot(t, store, b, svc, "sandbox/web-b:main", "")
	if aRow.ID == bRow.ID || aRow.ProjectID != a.ID || bRow.ProjectID != b.ID || aRow.Repo != bRow.Repo {
		t.Fatalf("rows: %+v %+v", aRow, bRow)
	}
	if err := store.DeleteProject(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetCloudSnapshot(ctx, aRow.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("its snapshot must go with the project: %v", err)
	}
	if got := orphanRefs(t, store, svc); !got["sandbox/web-a:main"] || !got["sandbox/web-a:old"] || len(got) != 2 {
		t.Fatalf("queued for deletion: %v", got)
	}
	if now, err := store.GetProjectCloudSnapshot(ctx, b.ID); err != nil || now.SnapshotRef != bRow.SnapshotRef {
		t.Fatalf("the other project's: %+v %v", now, err)
	}
	if _, err := store.EnsureProjectCloudSnapshot(ctx, "snp_late_"+suffix, ws, a.ID, aRow.Repo, "main"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a delayed planner recreated a deleted project's snapshot: %v", err)
	}
	// Deleting a project twice is still a plain not found.
	if err := store.DeleteProject(ctx, a.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

// A request during a build has its own person and cause. It changes nothing about the running one, and takes over when it starts.
func TestARequestDuringABuildKeepsItsOwnPerson(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	ws, _ := newSnapshotWorkspace(t, store)
	p := newRepoProject(t, store, ws, "web", "https://github.com/acme/"+ws)
	row, err := store.EnsureProjectCloudSnapshot(ctx, "snp_"+uuid.NewString()[:12], ws, p.ID, "github.com/acme/"+ws, "main")
	if err != nil {
		t.Fatal(err)
	}
	queue := func(trigger, person string) {
		t.Helper()
		if _, _, err := store.QueueCloudSnapshotBuild(ctx, row.ID, trigger, person, protocol.Cause{By: person, Via: protocol.SignInWeb, Directly: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, ok := range []bool{true, false} {
		queue("first_use", "ada")
		if started, err := store.StartCloudSnapshotBuild(ctx, row.ID, "sbx-"+ws, time.Now()); !started || err != nil {
			t.Fatal(started, err)
		}
		queue("manual", "bob")
		if now, err := store.GetCloudSnapshotBuiltIn(ctx, "sbx-"+ws); err != nil || now.BuildUserID != "ada" || now.BuildCause.By != "ada" || now.Trigger != "first_use" {
			t.Errorf("the running build is now %s's, caused by %+v, because of %s, %v", now.BuildUserID, now.BuildCause, now.Trigger, err)
		}
		if pending, err := store.FinishCloudSnapshotBuild(ctx, row.ID, db.CloudSnapshotResult{OK: ok, ServiceID: "svc-" + ws, SnapshotRef: "r-" + ws, SnapshotAt: time.Now(), FinishedAt: time.Now()}); err != nil || pending != "manual" {
			t.Fatal(pending, err)
		}
		next, err := store.GetCloudSnapshot(ctx, row.ID)
		if err != nil || next.Status != "queued" || next.BuildUserID != "bob" || next.BuildCause != (protocol.Cause{By: "bob", Via: protocol.SignInWeb}) || next.Trigger != "manual" || next.PendingTrigger != "" {
			t.Errorf("the next build: %+v %v", next, err)
		}
		if _, err := store.StartCloudSnapshotBuild(ctx, row.ID, "sbx2-"+ws, time.Now()); err != nil {
			t.Fatal(err)
		}
		if pending, err := store.FinishCloudSnapshotBuild(ctx, row.ID, db.CloudSnapshotResult{Error: "x", FinishedAt: time.Now()}); err != nil || pending != "" {
			t.Fatal(pending, err)
		}
	}
}

func TestChangingAProjectRepositoryReleasesTheOldSnapshots(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	ws, svc := newSnapshotWorkspace(t, store)
	suffix := uuid.NewString()[:8]
	oldRepo := "github.com/acme/old-" + suffix
	p := newRepoProject(t, store, ws, "moving", "https://github.com/acme/old-"+suffix+".git")
	row := readySnapshot(t, store, p, svc, "sandbox/old:main", "")

	// The same remote spelled differently is not a change.
	if err := store.SetProjectRepoURL(ctx, p.ID, "git@github.com:acme/old-"+suffix+".git"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetCloudSnapshot(ctx, row.ID); err != nil {
		t.Fatalf("an ssh/https respelling must keep the snapshots: %v", err)
	}
	// Another repository: the old one's snapshots go.
	if err := store.SetProjectRepoURL(ctx, p.ID, fmt.Sprintf("https://github.com/acme/new-%s.git", suffix)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetCloudSnapshot(ctx, row.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the old repository's snapshot must go: %v", err)
	}
	if _, err := store.EnsureProjectCloudSnapshot(ctx, "snp_stale_"+suffix, ws, p.ID, oldRepo, "main"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("a delayed planner recreated an old branch after a repo change: %v", err)
	}
	if !orphanRefs(t, store, svc)["sandbox/old:main"] {
		t.Fatal("the old ref must be queued for deletion")
	}
	if err := store.SetProjectRepoURL(ctx, "no-such-project", "https://github.com/x/y"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("missing project: %v", err)
	}

	// Swapping the primary folder to one on another repository releases too.
	q := newRepoProject(t, store, ws, "swap", "https://github.com/acme/first-"+suffix+".git")
	first := readySnapshot(t, store, q, svc, "sandbox/first:main", "")
	ids, err := store.AddProjectFolders(ctx, q, []db.ProjectFolderInput{{Name: "second", RepoURL: "https://github.com/acme/second-" + suffix + ".git",
		TargetID: db.DefaultLocalTargetID, Path: "/tmp/second-" + suffix}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SwapPrimaryFolder(ctx, q, ids[0], db.DefaultLocalTargetID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetCloudSnapshot(ctx, first.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("the old primary's repository snapshots must go: %v", err)
	}
	if !orphanRefs(t, store, svc)["sandbox/first:main"] {
		t.Fatal("the old primary's ref must be queued for deletion")
	}
}

// A project deleted and added back rebuilds the same named ref ("<name>:<tag>"): the build that
// takes it owns it again, so the queued delete of the old row's ref is dropped.
func TestRebuiltRefIsNoLongerOwedADelete(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	ws, svc := newSnapshotWorkspace(t, store)
	suffix := uuid.NewString()[:8]
	url := "https://github.com/acme/back-" + suffix
	p := newRepoProject(t, store, ws, "back", url)
	readySnapshot(t, store, p, svc, "sandbox/back:main", "")
	if err := store.DeleteProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if !orphanRefs(t, store, svc)["sandbox/back:main"] {
		t.Fatal("ref not queued")
	}
	readySnapshot(t, store, newRepoProject(t, store, ws, "back-again", url), svc, "sandbox/back:main", "")
	if orphanRefs(t, store, svc)["sandbox/back:main"] {
		t.Fatal("the rebuilt ref must not stay queued for deletion")
	}
	if used, _, err := store.CloudSnapshotRefUsage(ctx, svc, "sandbox/back:main"); err != nil || !used {
		t.Fatalf("ref in use: %v %v", used, err)
	}
	// Ref usage normalizes whitespace, case, and implicit :default tags.
	readySnapshot(t, store, newRepoProject(t, store, ws, "norm", url), svc, "sandbox/norm:default", "")
	for _, probe := range []string{"sandbox/norm", "  Sandbox/Norm ", "SANDBOX/NORM:DEFAULT", "sandbox/norm:"} {
		owned, shared, err := store.CloudSnapshotRefUsage(ctx, svc, probe)
		if err != nil || !owned || !shared {
			t.Fatalf("CloudSnapshotRefUsage(%q) = (%v, %v, %v), want (true, true, nil)", probe, owned, shared, err)
		}
	}
	owned, shared, err := store.CloudSnapshotRefUsage(ctx, svc, "SANDBOX/NORM:other")
	if err != nil || owned || !shared {
		t.Fatalf("sibling tag usage = (%v, %v, %v), want (false, true, nil)", owned, shared, err)
	}
}

func TestOrphanDeleteReceiptsAndFairRetries(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	ws, svc := newSnapshotWorkspace(t, store)
	queue := func(ref string) {
		if err := store.QueueOrphanSnapshotDelete(ctx, ws, svc, ref); err != nil {
			t.Fatal(err)
		}
	}
	first := func() db.OrphanSnapshotDelete {
		rows, err := store.ListOrphanSnapshotDeletes(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range rows {
			if d.ServiceID == svc {
				return d
			}
		}
		t.Fatal("no queued delete")
		return db.OrphanSnapshotDelete{}
	}
	queue("unreachable")
	old := first()
	queue(old.Ref) // another build completed after a worker read the previous delete
	if err := store.ResolveOrphanSnapshotDelete(ctx, old.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	next := first()
	if next.ID == old.ID || next.Ref != old.Ref {
		t.Fatal("old receipt consumed new obligation")
	}
	queue("healthy")
	if err := store.ResolveOrphanSnapshotDelete(ctx, next.ID, false, "service offline"); err != nil {
		t.Fatal(err)
	}
	if first().Ref != "healthy" {
		t.Fatal("failed refs must not starve newer work")
	}
}
