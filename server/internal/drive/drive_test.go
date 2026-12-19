package drive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

func openDriveTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx := context.Background()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate test db: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("seed local defaults: %v", err)
	}
	return store
}

func TestNormalizePathAndSandboxExtract(t *testing.T) {
	okCases := map[string]string{
		"shot.png":                 "shot.png",
		"/renders/home.png":        "renders/home.png",
		"renders//round3/shot.png": "renders/round3/shot.png",
		`reports\q4\summary.md`:    "reports/q4/summary.md",
		"  docs/预览 图.png  ":        "docs/预览 图.png",
	}
	for in, want := range okCases {
		got, err := NormalizePath(in, false)
		if err != nil || got != want {
			t.Fatalf("NormalizePath(%q) = %q, %v; want %q, nil", in, got, err, want)
		}
	}
	if got, err := NormalizePath("/", true); err != nil || got != "" {
		t.Fatalf("NormalizePath(\"/\", true) = %q, %v; want \"\", nil", got, err)
	}
	for _, bad := range []string{"", "/", "../etc/passwd", "a/../b", "./a", "a/./b", "a\x00b.png", "a\nb.png"} {
		if got, err := NormalizePath(bad, false); err == nil {
			t.Fatalf("NormalizePath(%q) accepted as %q", bad, got)
		}
	}

	extractOK := map[string]string{
		"/workspace/.drive/renders/hero.png": "renders/hero.png",
		".drive/renders/hero.png":            "renders/hero.png",
		"./.drive/a/b.svg":                   "a/b.svg",
		"/tmp/sb-1/.drive/chart.webp":        "chart.webp",
	}
	for in, want := range extractOK {
		got, ok := ExtractSandboxDriveRelPath(in)
		if !ok || got != want {
			t.Fatalf("ExtractSandboxDriveRelPath(%q) = %q,%v; want %q,true", in, got, ok, want)
		}
	}
	for _, nope := range []string{"/workspace/renders/hero.png", "/tmp/shot.png", "/workspace/.drive/"} {
		if got, ok := ExtractSandboxDriveRelPath(nope); ok {
			t.Fatalf("ExtractSandboxDriveRelPath(%q) unexpectedly matched %q", nope, got)
		}
	}
}

func TestDriveServiceLifecycleVersioningQuotaAndGC(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	changedCalls := 0
	svc := NewService(store, blobs, Options{
		DefaultWorkspaceQuotaBytes: 1024, // 1 KiB quota for testing
		OnChanged: func(_, _ string) {
			changedCalls++
		},
	})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive Test WS", Slug: "drive-test-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Drive Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread captain: %v", err)
	}

	author := db.DriveAuthor{Kind: "agent", ID: capThread.ID, Name: "TH-1", ThreadID: capThread.ID}

	// 1. Put v1 creates parent folders automatically and stores content-addressed blob.
	v1Body := []byte("# Audit Report\n\nVersion 1 body.\n")
	e1, unchanged, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "reports/2026/audit.md",
		Author:      author,
		Note:        "initial draft",
		Body:        bytes.NewReader(v1Body),
	})
	if err != nil || unchanged || e1.Version != 1 || e1.MimeType != "text/markdown" {
		t.Fatalf("PutFile v1: entry=%+v unchanged=%v err=%v", e1, unchanged, err)
	}
	if !strings.HasPrefix(e1.URL, "/api/drive/"+capThread.ID+"/files/reports/2026/audit.md") {
		t.Fatalf("unexpected URL: %q", e1.URL)
	}

	// 2. Putting identical bytes with empty note is idempotent (no version bump).
	e1Same, unchanged, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "reports/2026/audit.md",
		Author:      author,
		Body:        bytes.NewReader(v1Body),
	})
	if err != nil || !unchanged || e1Same.Version != 1 {
		t.Fatalf("idempotent PutFile: entry=%+v unchanged=%v err=%v", e1Same, unchanged, err)
	}

	// 3. Put v2 bumps version and preserves v1 in history.
	v2Body := []byte("# Audit Report\n\nVersion 2 updated body.\n")
	e2, unchanged, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "reports/2026/audit.md",
		Author:      author,
		Note:        "add findings",
		Body:        bytes.NewReader(v2Body),
	})
	if err != nil || unchanged || e2.Version != 2 {
		t.Fatalf("PutFile v2: entry=%+v unchanged=%v err=%v", e2, unchanged, err)
	}

	// 4. Restore v1 creates v3 pointing at v1's content.
	e3, err := svc.RestoreVersion(ctx, ws.ID, capThread.ID, "reports/2026/audit.md", 1, author)
	if err != nil || e3.Version != 3 || e3.SHA256 != e1.SHA256 {
		t.Fatalf("RestoreVersion: entry=%+v err=%v", e3, err)
	}
	versions, err := svc.ListVersions(ctx, capThread.ID, "reports/2026/audit.md")
	if err != nil || len(versions) != 3 || versions[0].Version != 3 || versions[2].Version != 1 {
		t.Fatalf("ListVersions: got %+v err=%v", versions, err)
	}

	// 5. Deduplication: storing v1Body under another path costs 0 extra quota and shares blob.
	eCopy, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "copies/audit-copy.md",
		Author:      author,
		Body:        bytes.NewReader(v1Body),
	})
	if err != nil || eCopy.BlobKey != e1.BlobKey {
		t.Fatalf("dedupe copy: entry=%+v err=%v", eCopy, err)
	}

	// 6. Quota enforcement: 1024 B limit refuses a 1000 B distinct payload.
	big := bytes.Repeat([]byte("A"), 1000)
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "too-much.txt",
		Author:      author,
		Body:        bytes.NewReader(big),
	}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}

	// 7. Folder move rewrites all descendant paths and preserves version history.
	if _, err := svc.Move(ctx, ws.ID, capThread.ID, "reports", "archive/reports", false, author); err != nil {
		t.Fatalf("Move folder: %v", err)
	}
	stat, err := svc.Stat(ctx, capThread.ID, "archive/reports/2026/audit.md")
	if err != nil || stat.Entry.Version != 3 || len(stat.Versions) != 3 {
		t.Fatalf("Stat after folder move: stat=%+v err=%v", stat, err)
	}

	// 8. Delete folder refuses non-empty without recursive, succeeds with recursive,
	//    deletes unreferenced v2 blob, and preserves v1 blob still referenced by copies/audit-copy.md!
	if _, err := svc.Delete(ctx, ws.ID, capThread.ID, "archive", false); !errors.Is(err, db.ErrDriveDirNotEmpty) {
		t.Fatalf("expected ErrDriveDirNotEmpty, got %v", err)
	}
	deleted, err := svc.Delete(ctx, ws.ID, capThread.ID, "archive", true)
	if err != nil || deleted < 3 {
		t.Fatalf("recursive Delete: deleted=%d err=%v", deleted, err)
	}
	if exists, _ := blobs.Exists(ctx, e2.BlobKey); exists {
		t.Fatalf("expected unreferenced v2 blob %s to be garbage collected", e2.BlobKey)
	}
	if exists, _ := blobs.Exists(ctx, e1.BlobKey); !exists {
		t.Fatalf("expected shared v1 blob %s to remain because copies/audit-copy.md still references it", e1.BlobKey)
	}
	if changedCalls == 0 {
		t.Fatalf("expected onChanged callback to fire")
	}
}

func TestDriveSandboxBidirectionalSync(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive Sync WS", Slug: "drive-sync-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Sync Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Seed a file already in Drive before the sandbox starts.
	seedPNG := []byte("\x89PNG\r\n\x1a\nseed-image-bytes")
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "renders/existing.png",
		Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
		Body:        bytes.NewReader(seedPNG),
	}); err != nil {
		t.Fatalf("seed PutFile: %v", err)
	}

	sandboxRoot := t.TempDir()
	driveDir := filepath.Join(sandboxRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sandboxRoot, "", nil)

	// 1. Pull at turn start populates /workspace/.drive/renders/existing.png.
	pulled, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capThread.ID)
	if err != nil || pulled != 1 {
		t.Fatalf("SyncSandboxPull: pulled=%d err=%v", pulled, err)
	}
	gotSeed, err := os.ReadFile(filepath.Join(driveDir, "renders", "existing.png"))
	if err != nil || !bytes.Equal(gotSeed, seedPNG) {
		t.Fatalf("pulled file mismatch: err=%v got=%q", err, gotSeed)
	}

	// 2. During the turn: agent creates a new screenshot and edits existing.png;
	//    meanwhile owner uploads a new report via the UI.
	newShot := []byte("\x89PNG\r\n\x1a\nnew-turn-screenshot")
	if err := os.WriteFile(filepath.Join(driveDir, "renders", "shot 01.png"), newShot, 0o600); err != nil {
		t.Fatal(err)
	}
	updatedSeed := []byte("\x89PNG\r\n\x1a\nupdated-by-agent")
	if err := os.WriteFile(filepath.Join(driveDir, "renders", "existing.png"), updatedSeed, 0o600); err != nil {
		t.Fatal(err)
	}
	ownerReport := []byte("# Owner Spec\n")
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "specs/owner.md",
		Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
		Body:        bytes.NewReader(ownerReport),
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Turn-end bidirectional sync pushes agent's 2 changes AND pulls owner's spec!
	pushed, pulled, err := svc.SyncSandboxBidirectional(ctx, execTarget, driveDir, ws.ID, capThread.ID, "crew-1", "TH-99")
	if err != nil || pushed != 2 || pulled != 1 {
		t.Fatalf("SyncSandboxBidirectional: pushed=%d pulled=%d err=%v", pushed, pulled, err)
	}

	meta, err := svc.LookupFileMeta(ctx, capThread.ID, "renders/shot 01.png", 0)
	if err != nil {
		t.Fatalf("expected shot 01.png in Drive: %v", err)
	}
	rc, err := svc.OpenBlob(ctx, meta.BlobKey)
	if err != nil {
		t.Fatal(err)
	}
	readBack, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(readBack, newShot) {
		t.Fatalf("pushed content mismatch: got %q", readBack)
	}
	if stat, err := svc.Stat(ctx, capThread.ID, "renders/existing.png"); err != nil || stat.Entry.Version != 2 {
		t.Fatalf("expected existing.png v2 after agent edit: stat=%+v err=%v", stat, err)
	}
	if gotSpec, err := os.ReadFile(filepath.Join(driveDir, "specs", "owner.md")); err != nil || !bytes.Equal(gotSpec, ownerReport) {
		t.Fatalf("expected specs/owner.md pulled into sandbox: err=%v got=%q", err, gotSpec)
	}

	// 4. Delete from Drive via CLI/UI must NOT be resurrected by unchanged local copy on next push.
	if _, err := svc.Delete(ctx, ws.ID, capThread.ID, "specs/owner.md", false); err != nil {
		t.Fatal(err)
	}
	pushed2, err := svc.SyncSandboxPush(ctx, execTarget, driveDir, ws.ID, capThread.ID, "crew-1", "TH-99")
	if err != nil || pushed2 != 0 {
		t.Fatalf("expected deleted file not to be resurrected: pushed=%d err=%v", pushed2, err)
	}
	if _, err := svc.LookupFileMeta(ctx, capThread.ID, "specs/owner.md", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("deleted file was resurrected! err=%v", err)
	}
}
