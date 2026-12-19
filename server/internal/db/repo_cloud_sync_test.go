package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCloudSyncDBUploadsCopiesThreadSyncAndExpiry(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "CloudSync-" + suffix,
		Slug: "cloudsync-" + suffix,
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID:          "tgt-cs-" + suffix,
		WorkspaceID: ws.ID,
		Name:        "Studio Mac",
		Kind:        protocol.TargetKindLocal,
		Status:      protocol.TargetStatusOnline,
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws.ID,
		TargetID:    tgt.ID,
		Name:        "notes-" + suffix,
		Cwd:         "/tmp/notes-" + suffix,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		ProjectID:   proj.ID,
		TargetID:    tgt.ID,
		Title:       "Sync thread",
		Harness:     protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)

	// 1. Chunked upload session: create, record part, find for resume, complete.
	sess, err := store.CreateUpload(ctx, cloudsync.UploadSession{
		WorkspaceID:  ws.ID,
		ProjectID:    proj.ID,
		ThreadID:     th.ID,
		UserID:       "u-1",
		Kind:         cloudsync.Folder,
		FolderKey:    "primary",
		ManifestHash: "mh-abc",
		PartSize:     16 << 20,
		TotalBytes:   20 << 20,
		PartCount:    2,
		Status:       "uploading",
		CreatedAt:    now,
		UpdatedAt:    now,
		ExpiresAt:    now.Add(24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	if _, err := store.RecordUploadPart(ctx, sess.ID, cloudsync.PartRecord{
		Index:   0,
		Size:    16 << 20,
		SHA256:  "sha-p0",
		BlobKey: "cloud-sync/uploads/" + sess.ID + "/part-00000",
	}); err != nil {
		t.Fatalf("RecordUploadPart: %v", err)
	}
	found, err := store.FindActiveUpload(ctx, cloudsync.UploadResumeKey{
		WorkspaceID:  ws.ID,
		ProjectID:    proj.ID,
		FolderKey:    "primary",
		UserID:       "u-1",
		Kind:         cloudsync.Folder,
		ManifestHash: "mh-abc",
		TotalBytes:   20 << 20,
		PartSize:     16 << 20,
	})
	if err != nil || found == nil || found.ID != sess.ID || len(found.Parts) != 1 || found.Parts[0].Index != 0 {
		t.Fatalf("FindActiveUpload = %+v, err=%v", found, err)
	}
	done, err := store.CompleteUpload(ctx, sess.ID, "cloud-sync/archives/final-1", "sha-final")
	if err != nil || done.Status != "complete" || done.BlobKey != "cloud-sync/archives/final-1" {
		t.Fatalf("CompleteUpload = %+v, err=%v", done, err)
	}

	// 2. Folder copy upsert, owner isolation, replacement, and touch.
	copy1, prev, err := store.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{
		WorkspaceID:      ws.ID,
		ProjectID:        proj.ID,
		FolderKey:        "primary",
		FolderName:       "notes",
		OwnerUserID:      "u-1",
		ThreadID:         th.ID,
		SourceDeviceName: "Studio Mac",
		ManifestHash:     "mh-abc",
		BlobKey:          "cloud-sync/archives/final-1",
		ArchiveSHA256:    "sha-final",
		ArchiveBytes:     1234,
		Summary:          cloudsync.Summary{Files: 12, Bytes: 4096},
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        now.Add(7 * 24 * time.Hour),
	})
	if err != nil || prev != "" {
		t.Fatalf("UpsertCloudFolderCopy 1: prev=%q err=%v", prev, err)
	}
	// Another user in the same workspace must NOT see u-1's personal folder copy.
	if _, err := store.GetCloudFolderCopy(ctx, ws.ID, proj.ID, "primary", "u-2"); err != db.ErrNotFound {
		t.Fatalf("expected ErrNotFound for other user, got %v", err)
	}
	gotCopy, err := store.GetCloudFolderCopy(ctx, ws.ID, proj.ID, "primary", "u-1")
	if err != nil || gotCopy.ID != copy1.ID || gotCopy.Summary.Files != 12 {
		t.Fatalf("GetCloudFolderCopy = %+v err=%v", gotCopy, err)
	}
	// Replacing returns previous blob key.
	_, prev2, err := store.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{
		WorkspaceID:      ws.ID,
		ProjectID:        proj.ID,
		FolderKey:        "primary",
		FolderName:       "notes",
		OwnerUserID:      "u-1",
		ThreadID:         th.ID,
		SourceDeviceName: "Studio Mac",
		ManifestHash:     "mh-def",
		BlobKey:          "cloud-sync/archives/final-2",
		ArchiveBytes:     2345,
		ExpiresAt:        now.Add(7 * 24 * time.Hour),
	})
	if err != nil || prev2 != "cloud-sync/archives/final-1" {
		t.Fatalf("UpsertCloudFolderCopy replace: prev=%q err=%v", prev2, err)
	}

	// 3. Thread sync upsert and read.
	exp := now.Add(7 * 24 * time.Hour)
	ts, err := store.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID:         th.ID,
		WorkspaceID:      ws.ID,
		ProjectID:        proj.ID,
		Mode:             "folder",
		FolderName:       "notes",
		BaseBlobKey:      "cloud-sync/archives/final-2",
		ChangesetBlobKey: "cloud-sync/archives/chg-1",
		ChangesetBytes:   512,
		ChangesetSummary: cloudsync.Summary{Files: 3, Bytes: 1024},
		ChangesetApplyResult: &protocol.CloudApplyResult{
			Files:     2,
			Conflicts: []string{"README.md.cloud"},
			AppliedAt: now.Format(time.RFC3339),
		},
		ExpiresAt: &exp,
	})
	if err != nil {
		t.Fatalf("UpsertCloudThreadSync: %v", err)
	}
	gotTS, err := store.GetCloudThreadSync(ctx, th.ID)
	if err != nil || gotTS.ThreadID != ts.ThreadID || gotTS.ChangesetBlobKey != "cloud-sync/archives/chg-1" ||
		gotTS.ChangesetApplyResult == nil || len(gotTS.ChangesetApplyResult.Conflicts) != 1 {
		t.Fatalf("GetCloudThreadSync = %+v err=%v", gotTS, err)
	}

	// Active blob keys include current copy + thread changeset.
	active, err := store.ActiveCloudSyncBlobKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !active["cloud-sync/archives/final-2"] || !active["cloud-sync/archives/chg-1"] {
		t.Fatalf("missing active keys: %v", active)
	}

	// 4. Retention sweep after 7 days deletes expired copies, uploads, and clears thread sync blobs.
	copiesDel, uploadsDel, threadsClr, err := store.DeleteExpiredCloudSync(ctx, now.Add(8*24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteExpiredCloudSync: %v", err)
	}
	if copiesDel < 1 || uploadsDel < 1 || threadsClr < 1 {
		t.Fatalf("expected >=1 expired rows deleted: copies=%d uploads=%d threads=%d", copiesDel, uploadsDel, threadsClr)
	}
	afterTS, err := store.GetCloudThreadSync(ctx, th.ID)
	if err != nil || afterTS.BaseBlobKey != "" || afterTS.ChangesetBlobKey != "" {
		t.Fatalf("expected thread blobs cleared after expiry: %+v err=%v", afterTS, err)
	}
}
