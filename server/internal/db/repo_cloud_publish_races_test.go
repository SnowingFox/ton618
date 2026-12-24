package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/google/uuid"
)

// Cases of TH-2784's review of #442: what happens beside a publication and beside a deletion.

func TestASideThreadsServerThatComesBackWaitsForAPublication(t *testing.T) {
	f := newMemberFixture(t)
	ctx := t.Context()
	side := db.CloudHold{SandboxID: f.sandbox, Server: "second", Number: 1, Holder: "tu-side", Side: true}
	if _, err := f.store.TakeCloudHold(ctx, side, true); err != nil {
		t.Fatal(err)
	}
	f.sql("UPDATE cloud_sandbox_holds SET seen_at = clock_timestamp()-interval '40 seconds' WHERE sandbox_id=$1 AND side", f.sandbox)
	if held, err := f.store.SideThreadHoldsCloudSandbox(ctx, f.sandbox); err != nil || held {
		t.Fatal("setup", err)
	}
	n, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer f.store.EndCloudPublish(ctx, f.sandbox, n)
	if err := f.store.RenewCloudHolds(ctx, []db.CloudHold{side}); err != nil {
		t.Fatal(err)
	}
	var publishes bool
	if err := f.store.Pool().QueryRow(ctx, "SELECT publish_until > clock_timestamp() FROM cloud_sandboxes WHERE id=$1", f.sandbox).Scan(&publishes); err != nil {
		t.Fatal(err)
	}
	held, err := f.store.SideThreadHoldsCloudSandbox(ctx, f.sandbox)
	if err != nil {
		t.Fatal(err)
	}
	if publishes && held {
		t.Error("renewal made the old side hold live during the open publication")
	}
	if err := f.store.EndCloudPublish(ctx, f.sandbox, n); err != nil {
		t.Fatal(err)
	}
	if err := f.store.RenewCloudHolds(ctx, []db.CloudHold{side}); err != nil {
		t.Fatal(err)
	}
	if held, err := f.store.SideThreadHoldsCloudSandbox(ctx, f.sandbox); err != nil || !held {
		t.Errorf("after the publication its hold counts again: %v, %v", held, err)
	}
}

func TestNoOtherOperationBeginsDuringAPublication(t *testing.T) {
	f := newMemberFixture(t)
	ctx := t.Context()
	n, err := f.store.ClaimCloudPublish(ctx, f.sandbox, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer f.store.EndCloudPublish(ctx, f.sandbox, n)
	// This is the claim used by KeepTurnsOut for checkout.
	if _, err := f.store.ClaimCloudAgent(ctx, f.sandbox, time.Minute); err == nil {
		t.Error("checkout can acquire its operation claim during a publication")
	}
}

// Put a lock immediately before the DELETE so the first join, if allowed,
// happens after the guard read but before the project disappears.
func TestNobodyJoinsBesideTheDeletionOfTheProjectOrCaptain(t *testing.T) {
	t.Run("project", func(t *testing.T) { joinBesideDeletion(t, true) })
	t.Run("captain", func(t *testing.T) { joinBesideDeletion(t, false) })
}

func joinBesideDeletion(t *testing.T, ofProject bool) {
	t.Helper()
	f := newMemberFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	project, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: db.DefaultWorkspaceID, Name: "p", Slug: "p-" + uuid.NewString()[:8], CreatedByUserID: f.person})
	if err != nil {
		t.Fatal(err)
	}
	f.sql("UPDATE threads SET project_id=$1 WHERE id=$2", project.ID, f.owner.ID)
	joined := f.crew(func(th *protocol.Thread) { th.ProjectID = project.ID })
	if _, err = f.store.UseCloudSandbox(ctx, f.sandbox); err != nil {
		t.Fatal(err)
	}
	tx, err := f.store.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	var pid int32
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM "+map[bool]string{true: "projects", false: "threads"}[ofProject]+" WHERE id=$1 FOR UPDATE", map[bool]string{true: project.ID, false: f.captain}[ofProject]).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		if ofProject {
			done <- f.store.DeleteProject(ctx, project.ID)
			return
		}
		_, err := f.store.DeleteThreadTree(ctx, f.captain, nil)
		done <- err
	}()
	for {
		var waiting bool
		if err := f.store.Pool().QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("delete ended before lock wait: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
	}
	jctx, end := context.WithTimeout(ctx, 2*time.Second)
	joinErr := f.store.JoinCloudSandbox(jctx, f.sandbox, joined.ID, 3)
	end()
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	delErr := <-done
	t.Logf("join=%v delete=%v active=%v", joinErr, delErr, f.now())
	if joinErr == nil && delErr == nil {
		t.Error("the first join and the deletion both passed for an unsaved disk")
	}
	if joinErr != nil && delErr != nil {
		t.Errorf("neither worked: %v, %v", joinErr, delErr)
	}
}
