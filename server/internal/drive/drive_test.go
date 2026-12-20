package drive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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

	// 5b. ListEntries populates ItemCount on folders (including 0 for empty folders) and omits it on files.
	if _, err := svc.CreateFolder(ctx, ws.ID, capThread.ID, "empty-dir", author); err != nil {
		t.Fatalf("CreateFolder empty-dir: %v", err)
	}
	rootListing, err := svc.ListEntries(ctx, ws.ID, capThread.ID, "", false, "", 100)
	if err != nil {
		t.Fatalf("ListEntries root: %v", err)
	}
	countsByPath := map[string]*int{}
	for _, entry := range rootListing.Entries {
		countsByPath[entry.Path] = entry.ItemCount
	}
	if got := countsByPath["reports"]; got == nil || *got != 1 {
		t.Fatalf("expected reports folder itemCount=1, got %v", got)
	}
	if got := countsByPath["copies"]; got == nil || *got != 1 {
		t.Fatalf("expected copies folder itemCount=1, got %v", got)
	}
	if got := countsByPath["empty-dir"]; got == nil || *got != 0 {
		t.Fatalf("expected empty-dir folder itemCount=0, got %v", got)
	}
	copiesListing, err := svc.ListEntries(ctx, ws.ID, capThread.ID, "copies", false, "", 100)
	if err != nil || len(copiesListing.Entries) != 1 || copiesListing.Entries[0].ItemCount != nil {
		t.Fatalf("expected file entry itemCount=nil, got %+v err=%v", copiesListing.Entries, err)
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

// Finding #4: Cross-replica deduplication and orphan GC serialize via PostgreSQL per-blob advisory locks.
func TestDriveCrossReplicaDedupeAndDeleteSerialization(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	// Two independent Service instances sharing Postgres + blobs (simulating two server replicas).
	svcA := NewService(store, blobs, Options{})
	svcB := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Replica WS", Slug: "drive-replica-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Replica Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}

	sharedPayload := []byte("shared-content-across-replicas-finding-4")
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}

	// Seed keeper on replica A, then hammer concurrent Put (replica A) and Put+Delete (replica B)
	// on the exact same content-addressed blob key.
	keeper, _, err := svcA.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "keeper.txt",
		Author:      author,
		Body:        bytes.NewReader(sharedPayload),
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := fmt.Sprintf("ephemeral-%d.txt", i)
			if _, _, err := svcB.PutFile(ctx, PutFileInput{
				WorkspaceID: ws.ID,
				CaptainID:   capThread.ID,
				Path:        p,
				Author:      author,
				Body:        bytes.NewReader(sharedPayload),
			}); err != nil {
				t.Errorf("replica B PutFile(%s): %v", p, err)
				return
			}
			if _, err := svcB.Delete(ctx, ws.ID, capThread.ID, p, false); err != nil {
				t.Errorf("replica B Delete(%s): %v", p, err)
			}
		}()
	}
	wg.Wait()

	// Keeper's blob MUST still exist and be readable.
	rc, err := svcA.OpenBlob(ctx, keeper.BlobKey)
	if err != nil {
		t.Fatalf("keeper blob vanished under concurrent replica GC: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, sharedPayload) {
		t.Fatalf("keeper payload corrupted: got %q", got)
	}

	// Deleting keeper leaves zero references; orphan GC removes the blob cleanly.
	if _, err := svcA.Delete(ctx, ws.ID, capThread.ID, "keeper.txt", false); err != nil {
		t.Fatal(err)
	}
	if exists, _ := blobs.Exists(ctx, keeper.BlobKey); exists {
		t.Fatalf("expected unreferenced blob %s to be deleted after final reference removed", keeper.BlobKey)
	}
}

// Finding #18: Concurrent uploads serialize workspace quota accounting in Postgres and clean up rejected blobs.
func TestDriveConcurrentUploadsRespectWorkspaceQuota(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Quota allows at most 3 distinct 300-byte files (900 <= 1000 < 1200).
	svc := NewService(store, blobs, Options{DefaultWorkspaceQuotaBytes: 1000})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Quota Race WS", Slug: "drive-quota-race-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Quota Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 10
	start := make(chan struct{})
	var succeeded atomic.Int32
	var quotaErrors atomic.Int32
	var otherErrs sync.Map

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte('a' + i)}, 300)
			<-start
			_, _, err := svc.PutFile(ctx, PutFileInput{
				WorkspaceID: ws.ID,
				CaptainID:   capThread.ID,
				Path:        fmt.Sprintf("concurrent-%d.bin", i),
				Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
				Body:        bytes.NewReader(payload),
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, ErrQuotaExceeded):
				quotaErrors.Add(1)
			default:
				otherErrs.Store(i, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	otherErrs.Range(func(k, v any) bool {
		t.Fatalf("unexpected non-quota error on worker %v: %v", k, v)
		return false
	})
	if got := succeeded.Load(); got != 3 {
		t.Fatalf("expected exactly 3 uploads to fit inside 1000 B quota, got %d succeeded (quotaErrors=%d)", got, quotaErrors.Load())
	}
	used, err := store.WorkspaceDriveUsedBytes(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if used > 1000 {
		t.Fatalf("workspace quota exceeded: used=%d > 1000", used)
	}
	// Rejected uploads must not leave orphan blobs behind on object storage.
	keys, err := blobs.List(ctx, "drive/"+ws.ID+"/")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 {
		t.Fatalf("expected exactly 3 stored blobs (no leaked orphans from rejected uploads), got %d: %v", len(keys), keys)
	}
}

// Finding #5: Null or malformed `.ton618-sync.json` never panics on pull or push.
func TestDriveSandboxMalformedManifestNeverPanics(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Null Manifest WS", Slug: "drive-null-manifest-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Manifest Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "seed.txt",
		Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
		Body:        strings.NewReader("seed-data"),
	}); err != nil {
		t.Fatal(err)
	}

	malformedPayloads := []string{
		"null",
		`{"files":null}`,
		`{"captainId":"` + capThread.ID + `","files":null}`,
		`[]`,
		`"not-an-object"`,
		`{invalid-json`,
	}
	for idx, raw := range malformedPayloads {
		sandboxRoot := t.TempDir()
		driveDir := filepath.Join(sandboxRoot, SandboxDriveDirName)
		if err := os.MkdirAll(driveDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(driveDir, syncManifestName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(driveDir, fmt.Sprintf("local-%d.txt", idx)), []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		execTarget := target.NewLocalTarget(sandboxRoot, "", nil)

		if _, err := svc.SyncSandboxPush(ctx, execTarget, driveDir, ws.ID, capThread.ID, "th-1", "TH-1"); err != nil {
			t.Fatalf("case %d (%q) SyncSandboxPush err: %v", idx, raw, err)
		}
		// Rewrite malformed manifest again before pull as well.
		if err := os.WriteFile(filepath.Join(driveDir, syncManifestName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capThread.ID); err != nil {
			t.Fatalf("case %d (%q) SyncSandboxPull err: %v", idx, raw, err)
		}
	}
}

// Finding #7: Manifest is bound to CaptainID; reassigning refuses to push Captain A's files into Captain B.
func TestDriveSandboxCaptainBindingAndRetire(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Reassign WS", Slug: "drive-reassign-" + strings.ToLower(t.Name())})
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
		WorkspaceID: ws.ID, CaptainID: capA.ID, Path: "secret-a.txt", Author: author, Body: strings.NewReader("from-A"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capB.ID, Path: "hello-b.txt", Author: author, Body: strings.NewReader("from-B"),
	}); err != nil {
		t.Fatal(err)
	}

	sandboxRoot := t.TempDir()
	driveDir := filepath.Join(sandboxRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sandboxRoot, "", nil)

	// Pull Captain A -> writes manifest bound to capA.
	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID); err != nil {
		t.Fatal(err)
	}
	// Agent writes a new local file belonging to Captain A's turn.
	if err := os.WriteFile(filepath.Join(driveDir, "unsaved-a.txt"), []byte("unsaved-for-A"), 0o600); err != nil {
		t.Fatal(err)
	}

	// If Push is mistakenly called with capB before retiring, it MUST refuse to upload A's files to B.
	pushed, err := svc.SyncSandboxPush(ctx, execTarget, driveDir, ws.ID, capB.ID, "crew-1", "TH-1")
	if err != nil || pushed != 0 {
		t.Fatalf("expected Push into wrong captain B to refuse (pushed=0), got pushed=%d err=%v", pushed, err)
	}
	if _, err := svc.LookupFileMeta(ctx, capB.ID, "unsaved-a.txt", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("Captain A's file leaked into Captain B's Drive! err=%v", err)
	}

	// RetireSandboxDrive flushes unsaved-a.txt to Captain A and clears the mirror.
	if err := svc.RetireSandboxDrive(ctx, execTarget, driveDir, ws.ID, capA.ID, "crew-1", "TH-1"); err != nil {
		t.Fatalf("RetireSandboxDrive: %v", err)
	}
	if _, err := svc.LookupFileMeta(ctx, capA.ID, "unsaved-a.txt", 0); err != nil {
		t.Fatalf("expected RetireSandboxDrive to flush unsaved-a.txt to Captain A: %v", err)
	}
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected retired .drive mirror to be empty, got %d entries err=%v", len(entries), err)
	}

	// Now pulling Captain B populates ONLY Captain B's files and binds the manifest to capB.
	pulled, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capB.ID)
	if err != nil || pulled != 1 {
		t.Fatalf("pull Captain B: pulled=%d err=%v", pulled, err)
	}
	if _, err := os.Stat(filepath.Join(driveDir, "secret-a.txt")); !os.IsNotExist(err) {
		t.Fatalf("Captain A's file should not exist in Captain B's mirror")
	}
	rawManifest, err := os.ReadFile(filepath.Join(driveDir, syncManifestName))
	if err != nil {
		t.Fatal(err)
	}
	var m syncManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil || m.CaptainID != capB.ID {
		t.Fatalf("expected manifest bound to capB (%s), got %+v err=%v", capB.ID, m, err)
	}

	// SyncSandboxPull resets a clean (already-synced) mirror whose manifest belongs to capB,
	// removing Captain B's synced files so they never bleed into Captain A's mirror.
	if _, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(driveDir, "hello-b.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected Pull on clean captain mismatch to clear synced files from previous captain")
	}
}

// Finding #8: Symlinked .drive root, symlinked subdirs, symlinked files, and symlinked manifests are refused.
func TestDriveSandboxSymlinkSafety(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Symlink WS", Slug: "drive-symlink-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Symlink Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: "escaped/pwn.txt", Author: author, Body: strings.NewReader("overwrite-attempt"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: "target.txt", Author: author, Body: strings.NewReader("overwrite-file-attempt"),
	}); err != nil {
		t.Fatal(err)
	}

	// Case 1: .drive itself is a symlink to an outside directory -> pull and push both fail and touch nothing outside.
	outsideDir := t.TempDir()
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb1 := t.TempDir()
	driveLink := filepath.Join(sb1, SandboxDriveDirName)
	if err := os.Symlink(outsideDir, driveLink); err != nil {
		t.Fatal(err)
	}
	exec1 := target.NewLocalTarget(sb1, "", nil)
	if _, err := svc.SyncSandboxPull(ctx, exec1, driveLink, ws.ID, capThread.ID); err == nil {
		t.Fatalf("expected SyncSandboxPull to refuse symlinked .drive root")
	}
	if _, err := svc.SyncSandboxPush(ctx, exec1, driveLink, ws.ID, capThread.ID, "th-1", "TH-1"); err == nil {
		t.Fatalf("expected SyncSandboxPush to refuse symlinked .drive root")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "target.txt")); !os.IsNotExist(err) {
		t.Fatalf("pull wrote outside .drive through symlink root!")
	}

	// Case 2: Symlinked file & symlinked subdir inside a real .drive directory.
	sb2 := t.TempDir()
	driveDir2 := filepath.Join(sb2, SandboxDriveDirName)
	if err := os.MkdirAll(driveDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(driveDir2, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(driveDir2, "target.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(driveDir2, "escaped")); err != nil {
		t.Fatal(err)
	}
	exec2 := target.NewLocalTarget(sb2, "", nil)

	// Push must ignore symlinked file and symlinked subdir (never upload outsideSecret).
	pushed, err := svc.SyncSandboxPush(ctx, exec2, driveDir2, ws.ID, capThread.ID, "th-1", "TH-1")
	if err != nil {
		t.Fatalf("SyncSandboxPush on real .drive with symlink entries: %v", err)
	}
	if pushed != 0 {
		t.Fatalf("expected 0 pushed files (symlinks ignored), got %d", pushed)
	}
	if _, err := svc.LookupFileMeta(ctx, capThread.ID, "leak.txt", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("symlink leak.txt was uploaded to Drive!")
	}
	if _, err := svc.LookupFileMeta(ctx, capThread.ID, "escaped/secret.txt", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("symlink subdir entry escaped/secret.txt was uploaded to Drive!")
	}

	// Pull must NOT overwrite outsideSecret through target.txt or write into outsideDir through escaped/.
	if _, err := svc.SyncSandboxPull(ctx, exec2, driveDir2, ws.ID, capThread.ID); err != nil {
		t.Fatalf("SyncSandboxPull: %v", err)
	}
	gotSecret, err := os.ReadFile(outsideSecret)
	if err != nil || string(gotSecret) != "TOP-SECRET" {
		t.Fatalf("outside secret was clobbered via symlink! got=%q err=%v", gotSecret, err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("pull wrote pwn.txt through symlinked subdir into outsideDir!")
	}

	// Case 3: Symlinked sync manifest is refused.
	sb3 := t.TempDir()
	driveDir3 := filepath.Join(sb3, SandboxDriveDirName)
	if err := os.MkdirAll(driveDir3, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(driveDir3, syncManifestName)); err != nil {
		t.Fatal(err)
	}
	exec3 := target.NewLocalTarget(sb3, "", nil)
	if _, err := svc.SyncSandboxPull(ctx, exec3, driveDir3, ws.ID, capThread.ID); err == nil {
		t.Fatalf("expected SyncSandboxPull to refuse symlinked sync manifest")
	}
}

// Finding #20: Deleted and renamed files are removed from live mirrors when clean, while dirty local edits are preserved.
func TestDriveSandboxPullReconcilesDeletesAndRenamesPreservingDirty(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Reconcile WS", Slug: "drive-reconcile-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Reconcile Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}
	for p, body := range map[string]string{
		"clean-del.md":      "delete-me-cleanly",
		"dirty-del.md":      "original-content",
		"olddir/renamed.md": "renamed-content",
	} {
		if _, _, err := svc.PutFile(ctx, PutFileInput{
			WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: p, Author: author, Body: strings.NewReader(body),
		}); err != nil {
			t.Fatal(err)
		}
	}

	sandboxRoot := t.TempDir()
	driveDir := filepath.Join(sandboxRoot, SandboxDriveDirName)
	execTarget := target.NewLocalTarget(sandboxRoot, "", nil)

	// Initial pull mirrors all 3 files.
	pulled, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capThread.ID)
	if err != nil || pulled != 3 {
		t.Fatalf("initial pull: pulled=%d err=%v", pulled, err)
	}

	// Modify dirty-del.md locally; leave clean-del.md and olddir/renamed.md untouched.
	if err := os.WriteFile(filepath.Join(driveDir, "dirty-del.md"), []byte("local-unsaved-edits"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Remotely delete clean-del.md and dirty-del.md, and rename olddir/renamed.md -> newdir/final.md.
	if _, err := svc.Delete(ctx, ws.ID, capThread.ID, "clean-del.md", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Delete(ctx, ws.ID, capThread.ID, "dirty-del.md", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Move(ctx, ws.ID, capThread.ID, "olddir/renamed.md", "newdir/final.md", false, author); err != nil {
		t.Fatal(err)
	}

	// Reconcile pull: pulls newdir/final.md, deletes clean stale files, prunes empty olddir/, preserves dirty-del.md.
	pulled2, err := svc.SyncSandboxPull(ctx, execTarget, driveDir, ws.ID, capThread.ID)
	if err != nil || pulled2 != 1 {
		t.Fatalf("reconcile pull: pulled=%d err=%v", pulled2, err)
	}
	if _, err := os.Stat(filepath.Join(driveDir, "clean-del.md")); !os.IsNotExist(err) {
		t.Fatalf("expected clean deleted file clean-del.md to be removed from mirror")
	}
	if _, err := os.Stat(filepath.Join(driveDir, "olddir", "renamed.md")); !os.IsNotExist(err) {
		t.Fatalf("expected clean renamed file olddir/renamed.md to be removed from mirror")
	}
	if _, err := os.Stat(filepath.Join(driveDir, "olddir")); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent directory olddir/ to be pruned")
	}
	gotNew, err := os.ReadFile(filepath.Join(driveDir, "newdir", "final.md"))
	if err != nil || string(gotNew) != "renamed-content" {
		t.Fatalf("expected renamed file at newdir/final.md: err=%v got=%q", err, gotNew)
	}
	gotDirty, err := os.ReadFile(filepath.Join(driveDir, "dirty-del.md"))
	if err != nil || string(gotDirty) != "local-unsaved-edits" {
		t.Fatalf("expected dirty local file dirty-del.md to be preserved: err=%v got=%q", err, gotDirty)
	}
}

// Finding #23: Moving a folder rolls back cleanly if any rewritten descendant path would exceed 512 bytes.
func TestDriveMoveFolderRejectsOverlongDescendantPaths(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, blobs, Options{})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Move Len WS", Slug: "drive-movelen-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Move Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}

	childRel := "src/" + strings.Repeat("a", 200) + "/" + strings.Repeat("b", 200) + ".txt"
	if _, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: childRel, Author: author, Body: strings.NewReader("nested"),
	}); err != nil {
		t.Fatalf("PutFile nested: %v", err)
	}

	// Moving "src" to a 150-byte folder name pushes the child path over 512 bytes.
	longDest := strings.Repeat("d", 150)
	if _, err := svc.Move(ctx, ws.ID, capThread.ID, "src", longDest, false, author); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath when moving folder pushes descendant over 512 bytes, got %v", err)
	}

	// Entire move must have rolled back: both "src" and its nested child remain at original paths.
	if _, err := svc.Stat(ctx, capThread.ID, "src"); err != nil {
		t.Fatalf("expected original folder 'src' to remain intact after rollback: %v", err)
	}
	if _, err := svc.Stat(ctx, capThread.ID, childRel); err != nil {
		t.Fatalf("expected nested child to remain intact at original path after rollback: %v", err)
	}
	if _, err := svc.Stat(ctx, capThread.ID, longDest); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected rolled-back destination %q not to exist, got err=%v", longDest, err)
	}
}

