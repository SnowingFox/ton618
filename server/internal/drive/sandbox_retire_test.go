package drive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type failingPutBlobStore struct {
	blobstore.Store
	failPut atomic.Bool
}

func (f *failingPutBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	if f.failPut.Load() {
		return 0, errors.New("simulated transient storage write outage")
	}
	return f.Store.Put(ctx, key, r, opts...)
}

// Recheck finding #1: RetireSandboxDrive must surface per-file push failures and preserve all local
// files + the previous captain manifest binding instead of clearing .drive on failed flush.
func TestRetireSandboxDrivePreservesLocalFilesOnUploadFailure(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := &failingPutBlobStore{Store: localBlobs}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Retire Fail WS",
		Slug: "drive-retire-fail-" + strings.ToLower(t.Name()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capA, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain A", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	capB, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain B", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capA.ID, Path: "existing.txt", Author: author, Body: strings.NewReader("synced-a"),
	}); err != nil {
		t.Fatal(err)
	}

	sandboxRoot := t.TempDir()
	driveDir := filepath.Join(sandboxRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sandboxRoot, "", nil)

	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID); err != nil {
		t.Fatal(err)
	}
	unsavedPath := filepath.Join(driveDir, "unsaved-report.md")
	unsavedBody := "# Critical unsaved artifact for Captain A\n"
	if err := os.WriteFile(unsavedPath, []byte(unsavedBody), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate transient storage failure during flush/retire.
	blobs.failPut.Store(true)
	if _, err := svc.SyncSandboxPush(ctx, execTarget, driveDir, ws.ID, capA.ID, "crew-1", "TH-1"); err == nil {
		t.Fatalf("expected SyncSandboxPush to return a non-nil error when per-file PutFile fails")
	}
	if err := svc.RetireSandboxDrive(ctx, execTarget, driveDir, ws.ID, capA.ID, "crew-1", "TH-1"); err == nil {
		t.Fatalf("expected RetireSandboxDrive to fail when flush fails")
	}

	// Local unsaved artifact and Captain A manifest binding MUST remain intact.
	got, err := os.ReadFile(unsavedPath)
	if err != nil || string(got) != unsavedBody {
		t.Fatalf("unsaved local file was lost or modified after failed retire: err=%v got=%q", err, string(got))
	}
	rawManifest, err := os.ReadFile(filepath.Join(driveDir, syncManifestName))
	if err != nil {
		t.Fatalf("expected manifest to remain intact after failed retire: %v", err)
	}
	if m := parseSyncManifest(string(rawManifest)); m.CaptainID != capA.ID {
		t.Fatalf("expected manifest to stay bound to Captain A (%s), got %q", capA.ID, m.CaptainID)
	}

	// Defensive pull check: pulling Captain B while Captain A still has unsaved local files must refuse to wipe them.
	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capB.ID); err == nil {
		t.Fatalf("expected SyncSandboxPull for Captain B to refuse wiping unsaved local files belonging to Captain A")
	}
	if gotAfterPull, err := os.ReadFile(unsavedPath); err != nil || string(gotAfterPull) != unsavedBody {
		t.Fatalf("unsaved local file was wiped by mismatched-captain pull: err=%v got=%q", err, string(gotAfterPull))
	}

	// Once storage recovers, retrying RetireSandboxDrive flushes the artifact to Captain A and clears .drive.
	blobs.failPut.Store(false)
	if err := svc.RetireSandboxDrive(ctx, execTarget, driveDir, ws.ID, capA.ID, "crew-1", "TH-1"); err != nil {
		t.Fatalf("RetireSandboxDrive retry after recovery: %v", err)
	}
	if _, err := svc.LookupFileMeta(ctx, capA.ID, "unsaved-report.md", 0); err != nil {
		t.Fatalf("expected unsaved-report.md to be uploaded to Captain A on retry: %v", err)
	}
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected .drive to be empty after successful retire, got %d entries err=%v", len(entries), err)
	}
}
