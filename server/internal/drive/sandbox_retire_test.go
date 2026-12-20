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

// TON-277 #1: RetireSandboxDrive must refuse to clear /workspace/.drive when prevCaptainID == ""
// and local files exist with no captain binding (standalone/detached threads) instead of deleting
// unsaved local work; and must not create .drive when the directory does not exist.
func TestRetireSandboxDrivePreservesStandaloneFilesWhenNoCaptainBinding(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	// Case A: standalone sandbox with unsaved local file and no .ton618-sync.json.
	sbRoot := t.TempDir()
	driveDir := filepath.Join(sbRoot, SandboxDriveDirName)
	if err := os.MkdirAll(driveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(driveDir, "standalone-notes.md")
	localBody := "important unsaved standalone notes"
	if err := os.WriteFile(localPath, []byte(localBody), 0o600); err != nil {
		t.Fatal(err)
	}
	execTarget := target.NewLocalTarget(sbRoot, "", nil)

	if err := svc.RetireSandboxDrive(ctx, execTarget, driveDir, "ws-1", "", "th-standalone", "TH-1"); err == nil {
		t.Fatalf("expected RetireSandboxDrive to refuse clearing standalone local files when prevCaptainID is empty")
	}
	got, err := os.ReadFile(localPath)
	if err != nil || string(got) != localBody {
		t.Fatalf("standalone local file was deleted or corrupted: err=%v got=%q", err, string(got))
	}

	// Case B: standalone sandbox with no .drive directory at all -> no-op, must not create .drive.
	sbEmpty := t.TempDir()
	emptyDriveDir := filepath.Join(sbEmpty, SandboxDriveDirName)
	execEmpty := target.NewLocalTarget(sbEmpty, "", nil)
	if err := svc.RetireSandboxDrive(ctx, execEmpty, emptyDriveDir, "ws-1", "", "th-empty", "TH-2"); err != nil {
		t.Fatalf("RetireSandboxDrive on absent .drive: %v", err)
	}
	if _, err := os.Stat(emptyDriveDir); !os.IsNotExist(err) {
		t.Fatalf("expected RetireSandboxDrive not to create absent .drive directory, stat err=%v", err)
	}
}

// TON-277 #4: Reject reserved sync paths (.ton618-sync.json, .ton618-tmp-*) in NormalizePath /
// PutFile / CreateFolder / Move, skip them in SyncSandboxPull even if legacy rows exist in DB,
// and ensure corrupt/partial .ton618-sync.json never bricks sync or retirement.
func TestReservedDrivePathsRejectedAndCorruptManifestHandled(t *testing.T) {
	for _, bad := range []string{
		".ton618-sync.json",
		".ton618-sync.json/a.txt",
		"sub/.ton618-sync.json",
		"sub/.ton618-sync.json/a.txt",
		".TON618-SYNC.JSON/a.txt",
		".ton618-tmp-1234",
		".ton618-tmp-1234/nested.txt",
		"dir/.ton618-tmp-abc",
	} {
		if got, err := NormalizePath(bad, false); err == nil {
			t.Fatalf("NormalizePath(%q) unexpectedly accepted as %q", bad, got)
		}
	}
	if got := SanitizeFilename(".ton618-sync.json"); got == ".ton618-sync.json" {
		t.Fatalf("SanitizeFilename returned reserved manifest name %q", got)
	}
	if got := SanitizeFilename(".ton618-tmp-xyz"); strings.HasPrefix(got, ".ton618-tmp-") {
		t.Fatalf("SanitizeFilename returned reserved tmp name %q", got)
	}

	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Reserved Path WS",
		Slug: "drive-reserved-" + strings.ToLower(t.Name()),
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
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}

	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capA.ID, Path: ".ton618-sync.json/a.txt", Author: author, Body: strings.NewReader("brick"),
	}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("PutFile(.ton618-sync.json/a.txt) err = %v; want ErrInvalidPath", err)
	}
	if _, err := svc.CreateFolder(ctx, ws.ID, capA.ID, ".ton618-sync.json", author); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("CreateFolder(.ton618-sync.json) err = %v; want ErrInvalidPath", err)
	}

	// Put a valid file, then inject a legacy pre-fix DB row at .ton618-sync.json/a.txt directly via SQL.
	validEntry, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capA.ID, Path: "ok.txt", Author: author, Body: strings.NewReader("ok-body"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO drive_entries (
			id, workspace_id, scope, captain_id, path, parent_path, name, kind,
			sha256, blob_key, size_bytes, mime_type, version,
			author_kind, author_id, author_name, thread_id, created_at, updated_at
		) VALUES (
			'drv-legacy-brick', $1, 'captain', $2, '.ton618-sync.json/a.txt', '.ton618-sync.json', 'a.txt', 'file',
			$3, $4, $5, 'text/plain', 1, 'user', 'u1', 'Owner', '', NOW(), NOW()
		)
	`, ws.ID, capA.ID, validEntry.SHA256, validEntry.BlobKey, validEntry.SizeBytes); err != nil {
		t.Fatalf("insert legacy reserved row: %v", err)
	}

	sbRoot := t.TempDir()
	driveDir := filepath.Join(sbRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sbRoot, "", nil)

	// SyncSandboxPull MUST skip the legacy .ton618-sync.json/a.txt entry and keep .ton618-sync.json a regular file.
	pulled, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID)
	if err != nil || pulled != 1 {
		t.Fatalf("SyncSandboxPull with legacy reserved row: pulled=%d err=%v", pulled, err)
	}
	mst, err := os.Lstat(filepath.Join(driveDir, syncManifestName))
	if err != nil || !mst.Mode().IsRegular() {
		t.Fatalf("expected %s to remain a regular file, err=%v mode=%v", syncManifestName, err, mst)
	}

	// Corrupt/partial .ton618-sync.json must not brick pull, push, or retire.
	if err := os.WriteFile(filepath.Join(driveDir, "draft.txt"), []byte("unsaved-draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driveDir, syncManifestName), []byte(`{"captainId":"`+capA.ID+`","files":{"ok.txt":"dead`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID); err != nil {
		t.Fatalf("SyncSandboxPull with truncated manifest failed: %v", err)
	}
	if gotDraft, err := os.ReadFile(filepath.Join(driveDir, "draft.txt")); err != nil || string(gotDraft) != "unsaved-draft" {
		t.Fatalf("draft.txt lost during pull with corrupt manifest: err=%v got=%q", err, gotDraft)
	}
	if err := os.WriteFile(filepath.Join(driveDir, syncManifestName), []byte(`{corrupt-partial`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := svc.RetireSandboxDrive(ctx, execTarget, driveDir, ws.ID, capA.ID, "crew-1", "TH-1"); err != nil {
		t.Fatalf("RetireSandboxDrive with corrupt manifest failed: %v", err)
	}
	if _, err := svc.LookupFileMeta(ctx, capA.ID, "draft.txt", 0); err != nil {
		t.Fatalf("expected draft.txt flushed to capA despite corrupt manifest: %v", err)
	}
}

// TON-274: ClearDisallowedSandboxDrive clears mirrors bound to a disallowed captain (including
// legacy flat manifests and truncated/corrupt manifests on captain-bound threads), while leaving
// standalone .drive files intact, never creating absent .drive directories, and refusing symlinks.
func TestClearDisallowedSandboxDrive(t *testing.T) {
	ctx := context.Background()
	svc := &Service{}

	// 1. Modern bound manifest -> cleared.
	sbBound := t.TempDir()
	dirBound := filepath.Join(sbBound, SandboxDriveDirName)
	if err := os.MkdirAll(dirBound, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirBound, "private.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirBound, syncManifestName), []byte(`{"captainId":"cap-1","files":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cleared, err := svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbBound, "", nil), dirBound, true)
	if err != nil || !cleared {
		t.Fatalf("ClearDisallowedSandboxDrive bound: cleared=%v err=%v", cleared, err)
	}
	if entries, err := os.ReadDir(dirBound); err != nil || len(entries) != 0 {
		t.Fatalf("expected bound .drive cleared, got %d entries err=%v", len(entries), err)
	}

	// 2. Legacy flat manifest (no captainId key, non-empty sha map) -> cleared.
	sbLegacy := t.TempDir()
	dirLegacy := filepath.Join(sbLegacy, SandboxDriveDirName)
	if err := os.MkdirAll(dirLegacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirLegacy, "old.txt"), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirLegacy, syncManifestName), []byte(`{"old.txt":"`+strings.Repeat("a", 64)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cleared, err = svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbLegacy, "", nil), dirLegacy, true)
	if err != nil || !cleared {
		t.Fatalf("ClearDisallowedSandboxDrive legacy: cleared=%v err=%v", cleared, err)
	}
	if entries, err := os.ReadDir(dirLegacy); err != nil || len(entries) != 0 {
		t.Fatalf("expected legacy .drive cleared, got %d entries err=%v", len(entries), err)
	}

	// 3. Corrupt/truncated manifest on a disallowed captain-bound thread -> cleared.
	sbCorrupt := t.TempDir()
	dirCorrupt := filepath.Join(sbCorrupt, SandboxDriveDirName)
	if err := os.MkdirAll(dirCorrupt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirCorrupt, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirCorrupt, syncManifestName), []byte(`{"captainId":"cap`), 0o600); err != nil {
		t.Fatal(err)
	}
	cleared, err = svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbCorrupt, "", nil), dirCorrupt, true)
	if err != nil || !cleared {
		t.Fatalf("ClearDisallowedSandboxDrive corrupt: cleared=%v err=%v", cleared, err)
	}
	if entries, err := os.ReadDir(dirCorrupt); err != nil || len(entries) != 0 {
		t.Fatalf("expected corrupt .drive cleared on disallowed captain thread, got %d entries err=%v", len(entries), err)
	}

	// 4. Standalone thread with local .drive files and NO manifest -> preserved.
	sbStandalone := t.TempDir()
	dirStandalone := filepath.Join(sbStandalone, SandboxDriveDirName)
	if err := os.MkdirAll(dirStandalone, 0o755); err != nil {
		t.Fatal(err)
	}
	localPath := filepath.Join(dirStandalone, "notes.txt")
	if err := os.WriteFile(localPath, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleared, err = svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbStandalone, "", nil), dirStandalone, false)
	if err != nil || cleared {
		t.Fatalf("ClearDisallowedSandboxDrive standalone: cleared=%v err=%v", cleared, err)
	}
	if got, err := os.ReadFile(localPath); err != nil || string(got) != "keep" {
		t.Fatalf("standalone file disturbed: err=%v got=%q", err, string(got))
	}

	// 5. Absent .drive directory -> no-op, must not create .drive.
	sbAbsent := t.TempDir()
	dirAbsent := filepath.Join(sbAbsent, SandboxDriveDirName)
	cleared, err = svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbAbsent, "", nil), dirAbsent, false)
	if err != nil || cleared {
		t.Fatalf("ClearDisallowedSandboxDrive absent: cleared=%v err=%v", cleared, err)
	}
	if _, err := os.Stat(dirAbsent); !os.IsNotExist(err) {
		t.Fatalf("expected absent .drive not to be created, stat err=%v", err)
	}

	// 6. Symlinked manifest -> refused.
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	sbSym := t.TempDir()
	dirSym := filepath.Join(sbSym, SandboxDriveDirName)
	if err := os.MkdirAll(dirSym, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dirSym, syncManifestName)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ClearDisallowedSandboxDrive(ctx, target.NewLocalTarget(sbSym, "", nil), dirSym, true); err == nil {
		t.Fatalf("expected ClearDisallowedSandboxDrive to refuse symlinked sync manifest")
	}
}

// YM-253-2: ClearDisallowedSandboxDrive must preserve unsaved local files (brand-new and locally
// modified relative to .ton618-sync.json) in a sibling .drive-unsaved-* quarantine directory while
// deleting clean mirrored private captain files and .ton618-sync.json, and must not create a
// quarantine directory when no unsaved files exist.
func TestClearDisallowedSandboxDriveQuarantinesUnsavedAndPurgesCleanMirroredFiles(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Quarantine WS",
		Slug: "drive-quarantine-" + strings.ToLower(t.Name()),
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
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}
	for p, body := range map[string]string{
		"secret.txt":    "private-captain-secret",
		"shared/doc.md": "original-shared-doc",
	} {
		if _, _, err := svc.PutFile(ctx, PutFileInput{
			WorkspaceID: ws.ID, CaptainID: capA.ID, Path: p, Author: author, Body: strings.NewReader(body),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Case 1: Mirror has clean synced secret.txt, locally modified shared/doc.md, and new notes/draft.md.
	sbRoot := t.TempDir()
	driveDir := filepath.Join(sbRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sbRoot, "", nil)
	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(driveDir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driveDir, "notes", "draft.md"), []byte("unsaved-new-draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driveDir, "shared", "doc.md"), []byte("locally-edited-doc"), 0o600); err != nil {
		t.Fatal(err)
	}

	cleared, err := svc.ClearDisallowedSandboxDrive(ctx, execTarget, driveDir, true)
	if err != nil || !cleared {
		t.Fatalf("ClearDisallowedSandboxDrive with unsaved files: cleared=%v err=%v", cleared, err)
	}
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected .drive empty after purge, got %d entries err=%v", len(entries), err)
	}

	qDirs, err := filepath.Glob(filepath.Join(sbRoot, ".drive-unsaved-*"))
	if err != nil || len(qDirs) != 1 {
		t.Fatalf("expected 1 quarantine dir in %s, got %v err=%v", sbRoot, qDirs, err)
	}
	qDir := qDirs[0]
	if _, err := os.Stat(filepath.Join(qDir, "secret.txt")); !os.IsNotExist(err) {
		t.Fatalf("clean mirrored captain file secret.txt MUST NOT be quarantined, stat err=%v", err)
	}
	if got, err := os.ReadFile(filepath.Join(qDir, "notes", "draft.md")); err != nil || string(got) != "unsaved-new-draft" {
		t.Fatalf("unsaved notes/draft.md not preserved in quarantine: err=%v got=%q", err, string(got))
	}
	if got, err := os.ReadFile(filepath.Join(qDir, "shared", "doc.md")); err != nil || string(got) != "locally-edited-doc" {
		t.Fatalf("modified shared/doc.md not preserved in quarantine: err=%v got=%q", err, string(got))
	}

	// Case 2: Mirror has ONLY clean synced files -> .drive cleared, NO quarantine directory created.
	sbClean := t.TempDir()
	cleanDriveDir := filepath.Join(sbClean, SandboxDriveDirName)
	execClean := target.NewLocalTarget(sbClean, "", nil)
	if _, err := svc.SyncSandboxPull(ctx, execClean, cleanDriveDir, ws.ID, capA.ID); err != nil {
		t.Fatal(err)
	}
	cleared, err = svc.ClearDisallowedSandboxDrive(ctx, execClean, cleanDriveDir, true)
	if err != nil || !cleared {
		t.Fatalf("ClearDisallowedSandboxDrive clean mirror: cleared=%v err=%v", cleared, err)
	}
	if entries, err := os.ReadDir(cleanDriveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected clean .drive empty, got %d entries err=%v", len(entries), err)
	}
	if qClean, err := filepath.Glob(filepath.Join(sbClean, ".drive-unsaved-*")); err != nil || len(qClean) != 0 {
		t.Fatalf("expected no quarantine dir when no unsaved files exist, got %v err=%v", qClean, err)
	}
}
