package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestMigration074UploadedAttachmentsBlobKeyIndexAndThreadDeleteCleanup(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	// 1. Verify migration 074 created idx_uploaded_attachments_blob_key on uploaded_attachments(blob_key).
	var indexDef string
	if err := d.Pool().QueryRow(ctx, `
		SELECT indexdef
		FROM pg_indexes
		WHERE tablename = 'uploaded_attachments'
		  AND indexname = 'idx_uploaded_attachments_blob_key'
	`).Scan(&indexDef); err != nil {
		t.Fatalf("idx_uploaded_attachments_blob_key missing after Migrate: %v", err)
	}
	if !strings.Contains(indexDef, "(blob_key)") {
		t.Fatalf("unexpected indexdef: %q", indexDef)
	}

	// 2. Verify DeleteThreadReturningDriveBlobs removes uploaded_attachments on the deleted thread
	// AND its cascade-deleted side/integration child threads, returning their distinct blob keys.
	suffix := uuid.NewString()[:8]
	ws, err := d.CreateWorkspace(ctx, protocol.Workspace{Name: "Mig074-" + suffix, Slug: "mig074-" + suffix})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: ws.ID, Name: "Local", Kind: protocol.TargetKindLocal, DefaultCwd: "/tmp"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	captain, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Captain-" + suffix,
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("create captain: %v", err)
	}
	side, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, ParentThreadID: captain.ID, Title: "Side-" + suffix,
		Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create side thread: %v", err)
	}
	integration, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, IntegrationBotID: captain.ID, Title: "Lark-" + suffix,
		Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create integration thread: %v", err)
	}
	survivor, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Survivor-" + suffix,
		Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create survivor thread: %v", err)
	}

	mkAtt := func(threadID, key string) protocol.UploadedAttachment {
		t.Helper()
		row, err := d.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{
			WorkspaceID: ws.ID,
			BlobKey:     key,
			Filename:    "file.bin",
			MimeType:    "application/octet-stream",
			SizeBytes:   128,
			ThreadID:    threadID,
			AttachedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			t.Fatalf("CreateUploadedAttachment(%s): %v", key, err)
		}
		return row
	}

	attCap := mkAtt(captain.ID, "attachments/"+ws.ID+"/cap-"+suffix)
	attSide := mkAtt(side.ID, "attachments/"+ws.ID+"/side-"+suffix)
	attInt := mkAtt(integration.ID, "attachments/"+ws.ID+"/int-"+suffix)
	attSurv := mkAtt(survivor.ID, "attachments/"+ws.ID+"/surv-"+suffix)

	gone, err := d.DeleteThreadTree(ctx, captain.ID, nil)
	keys := gone.DriveBlobKeys
	if err != nil {
		t.Fatalf("DeleteThreadReturningDriveBlobs: %v", err)
	}
	keySet := map[string]bool{}
	for _, k := range keys {
		keySet[k] = true
	}
	for _, want := range []string{attCap.BlobKey, attSide.BlobKey, attInt.BlobKey} {
		if !keySet[want] {
			t.Fatalf("expected deleted attachment blob key %q in %v", want, keys)
		}
	}
	if keySet[attSurv.BlobKey] {
		t.Fatalf("unrelated survivor thread blob key %q should not be returned", attSurv.BlobKey)
	}

	for _, deletedID := range []string{attCap.ID, attSide.ID, attInt.ID} {
		if _, err := d.GetUploadedAttachment(ctx, deletedID); err == nil {
			t.Fatalf("expected uploaded_attachments row %s deleted with thread", deletedID)
		}
	}
	if _, err := d.GetUploadedAttachment(ctx, attSurv.ID); err != nil {
		t.Fatalf("expected survivor attachment row %s intact, got %v", attSurv.ID, err)
	}
}

func TestActiveCloudSyncSnapshotRepeatableReadOnPostgres(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	ws, err := d.CreateWorkspace(ctx, protocol.Workspace{Name: "Snap-" + suffix, Slug: "snap-" + suffix})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	tgt, err := d.CreateTarget(ctx, protocol.ExecutionTarget{WorkspaceID: ws.ID, Name: "Mac", Kind: protocol.TargetKindLocal, DefaultCwd: "/tmp"})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := d.CreateProject(ctx, protocol.Project{WorkspaceID: ws.ID, TargetID: tgt.ID, Name: "p-" + suffix, Cwd: "/tmp/p-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, ProjectID: proj.ID, TargetID: tgt.ID, Title: "T", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	sess, err := d.CreateUpload(ctx, cloudsync.UploadSession{
		WorkspaceID:  ws.ID,
		ProjectID:    proj.ID,
		ThreadID:     th.ID,
		UserID:       "u-1",
		Kind:         cloudsync.Folder,
		FolderKey:    "primary",
		ManifestHash: "mh-" + suffix,
		PartSize:     16 << 20,
		TotalBytes:   1024,
		PartCount:    1,
		Status:       "uploading",
		CreatedAt:    now,
		UpdatedAt:    now,
		ExpiresAt:    now.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	if _, err := d.RecordUploadPart(ctx, sess.ID, cloudsync.PartRecord{
		Index:   0,
		Size:    1024,
		SHA256:  "sha-p0",
		BlobKey: "cloud-sync/uploads/" + sess.ID + "/part-00000",
	}); err != nil {
		t.Fatalf("RecordUploadPart: %v", err)
	}

	snap, err := d.ActiveCloudSyncSnapshot(ctx)
	if err != nil {
		t.Fatalf("ActiveCloudSyncSnapshot: %v", err)
	}
	if !snap.BlobKeys["cloud-sync/uploads/"+sess.ID+"/part-00000"] {
		t.Fatalf("expected active part key in snapshot: %+v", snap.BlobKeys)
	}
	if !snap.UploadPrefixes["cloud-sync/uploads/"+sess.ID+"/"] {
		t.Fatalf("expected active upload prefix in snapshot: %+v", snap.UploadPrefixes)
	}
}
