package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sandbox row is the name of one disk for good (TON-362): a decision about it can never reach another one.
func TestCloudRowNamesOneDiskForGood(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	const id = "sbx_one_disk"
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, id)
	})
	if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, state, service_id) VALUES ($1, $1, $2, 'creating', 'a')`, id, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET provider_ref = 'p1' WHERE id = $1`, id); err != nil {
		t.Fatalf("its first disk: %v", err)
	}
	for _, set := range []string{"provider_ref = 'p2'", "provider_ref = ''", "service_id = 'b'"} {
		if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET `+set+` WHERE id = $1`, id); err == nil {
			t.Errorf("%s: the row names another disk now", set)
		}
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET provider_ref = 'p1', service_id = 'a', state = 'running' WHERE id = $1`, id); err != nil {
		t.Fatalf("the same disk again: %v", err)
	}
}

// Two services can use the same name for different disks. A decision about one says nothing about the other (TH-2784).
func TestCloudDecisionIsNotForAnotherDiskOfThatName(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "review disk", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Pool().Exec(ctx, "DELETE FROM cloud_sandboxes WHERE thread_id=$1", th.ID)
		_, _ = d.Pool().Exec(ctx, "DELETE FROM threads WHERE id=$1", th.ID)
	})
	add := func(id, svc string) {
		t.Helper()
		_, err := d.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes
 (id,request_id,workspace_id,thread_id,kind,state,service_id,provider_ref,use_count)
 VALUES ($1,$1,$2,$3,'thread','running',$4,'local-0001',1)`, id, th.WorkspaceID, th.ID, svc)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("disk_a", "provider-a")
	var old *db.CloudDisksInUse
	if _, err := d.DeleteThreadTree(ctx, th.ID, nil); !errors.As(err, &old) || len(old.Disks) != 1 {
		t.Fatalf("no confirmation: %v", err)
	}
	if _, err := d.PermitCloudSandboxEnd(ctx, "disk_a", -1, db.CloudPermitGone, db.CloudDiskUse{}, db.CloudSandboxPatch{}, nil); err != nil {
		t.Fatal(err)
	}
	add("disk_b", "provider-b")
	var changed *db.CloudDisksInUse
	if _, err := d.DeleteThreadTree(ctx, th.ID, old.Disks); !errors.As(err, &changed) {
		b, _ := d.GetCloudSandbox(ctx, "disk_b")
		t.Errorf("confirmed service A, got %v for service B, state %s permit %s", err, b.State, b.EndPermit)
	}
}

// A person confirms the deletion of a thread, and a save of its work fails before that arrives: they are asked again. When
// what they saw as unsaved is saved by now, their decision holds. After it, a late result of a save changes nothing.
func TestCloudDeletionNamesTheFailureTheySaw(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: "failure seen", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	const id = "sbx_failure_seen"
	t.Cleanup(func() {
		_, _ = d.Pool().Exec(ctx, "DELETE FROM cloud_sandboxes WHERE id=$1", id)
		_, _ = d.Pool().Exec(ctx, "DELETE FROM threads WHERE id=$1", th.ID)
	})
	if _, err := d.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id,request_id,workspace_id,thread_id,kind,state,service_id,provider_ref,use_count)
		VALUES ($1,$1,$2,$3,'thread','running','a','p',1)`, id, th.WorkspaceID, th.ID); err != nil {
		t.Fatal(err)
	}
	before := db.CloudDiskUse{ID: id, Use: 1}
	failed, err := d.FinishCloudSave(ctx, id, db.CloudSaveResult{Use: 1, Outcome: db.CloudSaveRefused, Why: "no"})
	if err != nil {
		t.Fatal(err)
	}
	var again *db.CloudDisksInUse
	if _, err := d.DeleteThreadTree(ctx, th.ID, []db.CloudDiskUse{before}); !errors.As(err, &again) || again.Disks[0] != failed.Disk() {
		t.Fatalf("confirmed before the failure: %v, want the question with failure %d", err, failed.SaveFailure)
	}
	if _, err := d.FinishCloudSave(ctx, id, db.CloudSaveResult{Use: 1, Outcome: db.CloudSaveSaved, Complete: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteThreadTree(ctx, th.ID, []db.CloudDiskUse{failed.Disk()}); err != nil {
		t.Fatalf("what they saw as unsaved is saved by now: %v", err)
	}
	late, err := d.FinishCloudSave(ctx, id, db.CloudSaveResult{Use: 1, Outcome: db.CloudSaveRefused, Why: "late"})
	if err != nil || late.State != protocol.CloudSandboxKilling || late.SaveFailure != 0 || late.Error != "" {
		t.Fatalf("after a late result: %s, failure %d, %q, %v", late.State, late.SaveFailure, late.Error, err)
	}
}
