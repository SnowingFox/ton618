package db

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func workstreamStoreAt075(t *testing.T) *DB {
	t.Helper()
	store, _ := openIsolatedMigrationDB(t)
	ctx := context.Background()
	files, err := fs.Glob(migrationsFS, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, name := range files {
		if name > "migrations/075_zzzz" {
			continue
		}
		data, err := migrationsFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	if err := store.migrateFS(ctx, before, "migrations", DefaultMigrateOptions()); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestWorkstreamTrackingUpgradeAndRetries(t *testing.T) {
	store := workstreamStoreAt075(t)
	ctx := context.Background()
	legacy, err := store.CreateThread(ctx, protocol.Thread{ID: "legacy", IsCaptain: true, CaptainKind: "workstream", Title: "Legacy", CreatedByUserID: DefaultUserID, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// Two ordinary user issues and the ambiguous workstream label predate 079.
	exec(`INSERT INTO issues(id,workspace_id,code,number,title,labels,status)
        VALUES ('a','default','OLD-1',1,'Keep me','["workstream"]','done'),
               ('b','default','OLD-2',2,'Another task','[]','todo')`)
	// Interrupted rollout: 079 applied, 080 hit a duplicate and left an invalid stub.
	ddl, err := migrationsFS.ReadFile("migrations/079_workstream_tracking_issue.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(ddl))
	exec("UPDATE issues SET workstream_id='legacy'")
	if _, err := store.pool.Exec(ctx, `CREATE UNIQUE INDEX CONCURRENTLY idx_issues_workstream ON issues(workstream_id) WHERE workstream_id IS NOT NULL`); err == nil {
		t.Fatal("expected failed index build")
	}
	exec("UPDATE issues SET workstream_id=NULL")
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var valid bool
	if err := store.pool.QueryRow(ctx, `SELECT indisvalid AND indisunique FROM pg_index WHERE indexrelid='idx_issues_workstream'::regclass`).Scan(&valid); err != nil || !valid {
		t.Fatalf("invalid index after retry: %v %v", valid, err)
	}
	// Force a failure after both inserts. Neither a partial room nor a
	// partially allocated code/link/event may survive the transaction.
	exec("ALTER TABLE issue_links ADD CONSTRAINT fail_link CHECK (false)")
	if _, _, err := store.CreateWorkstream(ctx, protocol.Thread{ID: "failed", IsCaptain: true, CaptainKind: "workstream", Title: "Rollback"}, ""); err == nil {
		t.Fatal("expected link failure")
	}
	if _, err := store.GetThread(ctx, "failed"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("orphaned room: %v", err)
	}
	if _, err := store.BackfillWorkstreamIssue(ctx, legacy.ID); err == nil {
		t.Fatal("expected backfill failure")
	}
	exec("ALTER TABLE issue_links DROP CONSTRAINT fail_link")
	ids, err := store.MissingWorkstreamTrackers(ctx, "")
	if err != nil || !slices.Equal(ids, []string{legacy.ID}) {
		t.Fatalf("missing trackers: %v %v", ids, err)
	}
	var wg sync.WaitGroup
	var created atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			iss, err := store.BackfillWorkstreamIssue(ctx, legacy.ID)
			if err != nil {
				t.Error(err)
			}
			if iss != nil {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	if created.Load() != 1 {
		t.Fatalf("got %d primary issues", created.Load())
	}
	code, err := store.WorkstreamIssueCode(ctx, legacy.WorkspaceID, legacy.ID)
	if err != nil || code != "ISS-1" {
		t.Fatalf("unexpected issue allocation: %s %v", code, err)
	}
	if ids, err = store.MissingWorkstreamTrackers(ctx, ""); err != nil || len(ids) != 0 {
		t.Fatalf("pending: %v %v", ids, err)
	}
	title := "Edited by the team"
	status := protocol.IssueStatusInReview
	labels := []string{"launch"}
	if _, err := store.UpdateIssueFields(ctx, legacy.WorkspaceID, code, IssuePatch{Title: &title, Status: &status, Labels: &labels}); err != nil {
		t.Fatal(err)
	}
	if created, err := store.BackfillWorkstreamIssue(ctx, legacy.ID); err != nil || created != nil {
		t.Fatalf("retry: %+v %v", created, err)
	}
	got, err := store.GetIssue(ctx, legacy.WorkspaceID, code)
	if err != nil || got.Title != title || got.Status != status || !slices.Equal(got.Labels, []string{"launch", "workstream"}) || len(got.Links) != 1 {
		t.Fatalf("lost user edits: %+v %v", got, err)
	}
	old, err := store.GetIssue(ctx, legacy.WorkspaceID, "OLD-1")
	if err != nil || old.WorkstreamID != "" || old.Status != "done" || old.Title != "Keep me" {
		t.Fatalf("adopted unrelated issue: %+v %v", old, err)
	}

	child, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: legacy.WorkspaceID, Title: "Team notes", CaptainID: legacy.ID, ParentIssueID: got.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteThread(ctx, legacy.ID); err != nil {
		t.Fatal(err)
	}
	var retained int
	if err := store.pool.QueryRow(ctx, "SELECT count(*) FROM private_issue_archive WHERE id=ANY($1) AND deleted_private_thread_id=$2", []string{child.ID, got.ID}, legacy.ID).Scan(&retained); err != nil || retained != 2 {
		t.Fatalf("lost private child history on thread removal: %v", err)
	}
}

// A connection running the old projection remains open through the upgrade.
// The old query does not know about deleted_private_thread_id.
func TestWorkstreamRollingDelete(t *testing.T) {
	store := workstreamStoreAt075(t)
	ctx := context.Background()
	old, err := store.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Release()
	const legacyLookup = "SELECT count(*) FROM issues WHERE workspace_id=$1 AND (id=$2 OR upper(code)=upper($2))"
	var n int
	if err := old.QueryRow(ctx, legacyLookup, DefaultWorkspaceID, "initial").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	room, tracker, err := store.CreateWorkstream(ctx, protocol.Thread{ID: "team", CreatedByUserID: DefaultUserID, Title: "Private team", IsCaptain: true, CaptainKind: "workstream", Visibility: "private"}, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateIssue(ctx, protocol.Issue{Title: "Milestone", ParentIssueID: tracker.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddIssueComment(ctx, protocol.IssueComment{IssueID: child.ID, Body: "Keep this history"}); err != nil {
		t.Fatal(err)
	}
	if err := old.QueryRow(ctx, legacyLookup, room.WorkspaceID, tracker.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("old reader before removal: %v %d", err, n)
	}
	tx, err := old.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, "UPDATE issues SET captain_id=NULL,assigned_thread_id=NULL WHERE id=$1", tracker.ID); err == nil {
		t.Error("old writer detached tracker")
	}
	_ = tx.Rollback(ctx)
	if _, err := old.Exec(ctx, "DELETE FROM threads WHERE id=$1", room.ID); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{tracker.ID, child.Code} {
		if err := old.QueryRow(ctx, legacyLookup, room.WorkspaceID, ref).Scan(&n); err != nil || n != 0 {
			t.Errorf("old reader after deletion: %v %d", err, n)
		}
	}
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM private_issue_archive WHERE id=$1 AND comments->0->>'body'='Keep this history'`, child.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("comment not preserved: %v %d", err, n)
	}
}

func TestWorkstreamProjectRetention(t *testing.T) {
	store, _ := openIsolatedMigrationDB(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: DefaultWorkspaceID, TargetID: DefaultLocalTargetID, Name: "Atlas", Cwd: t.TempDir(), IssuePrefix: "ATL"})
	if err != nil {
		t.Fatal(err)
	}
	room, tracker, err := store.CreateWorkstream(ctx, protocol.Thread{ID: "atlas", ProjectID: project.ID, CreatedByUserID: DefaultUserID, Title: "Atlas", IsCaptain: true, CaptainKind: "workstream", Visibility: "private"}, "")
	if err != nil {
		t.Fatal(err)
	}
	title, status := "Released", protocol.IssueStatusDone
	if _, err = store.UpdateIssueFields(ctx, room.WorkspaceID, tracker.ID, IssuePatch{Title: &title, Status: &status}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AddIssueComment(ctx, protocol.IssueComment{IssueID: tracker.ID, Body: "Final notes"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteProject(ctx, project.ID); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetIssueDetail(ctx, room.WorkspaceID, tracker.Code)
	if err != nil || got.Issue.ID != tracker.ID || got.Issue.ProjectID != "" || got.Issue.Status != status || got.Issue.Title != title || len(got.Comments) != 1 || got.Comments[0].Body != "Final notes" || len(got.Links) != 1 {
		t.Fatalf("tracker after project removal: %+v %v", got, err)
	}
	if created, err := store.BackfillWorkstreamIssue(ctx, room.ID); err != nil || created != nil {
		t.Fatalf("replaced tracker: %v %v", created, err)
	}
}
