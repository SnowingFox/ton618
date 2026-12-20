package drive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type gatedPutBlobStore struct {
	blobstore.Store
	mu         sync.Mutex
	putEntered chan struct{}
	releasePut chan struct{}
	gateOnce   sync.Once
	putCalls   atomic.Int32
}

func newGatedPutBlobStore(inner blobstore.Store) *gatedPutBlobStore {
	return &gatedPutBlobStore{
		Store:      inner,
		putEntered: make(chan struct{}),
		releasePut: make(chan struct{}),
	}
}

func (g *gatedPutBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	g.putCalls.Add(1)
	g.gateOnce.Do(func() {
		close(g.putEntered)
		select {
		case <-g.releasePut:
		case <-ctx.Done():
		}
	})
	return g.Store.Put(ctx, key, r, opts...)
}

type flakyExistsBlobStore struct {
	blobstore.Store
	existsCalls atomic.Int32
	fakeHitOn   int32
	putCalls    atomic.Int32
}

func (f *flakyExistsBlobStore) Exists(ctx context.Context, key string) (bool, error) {
	n := f.existsCalls.Add(1)
	if f.fakeHitOn > 0 && n == f.fakeHitOn {
		// Simulate blob existing before a concurrent orphan GC removes it prior to the locked tx.
		return true, nil
	}
	return f.Store.Exists(ctx, key)
}

func (f *flakyExistsBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	f.putCalls.Add(1)
	return f.Store.Put(ctx, key, r, opts...)
}

func tryAdvisoryLockFree(t *testing.T, store *db.DB, lockKey string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := store.Pool().Begin(ctx)
	if err != nil {
		t.Fatalf("begin try-lock tx: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1))`, lockKey).Scan(&ok); err != nil {
		t.Fatalf("pg_try_advisory_xact_lock(%q): %v", lockKey, err)
	}
	return ok
}

// TON-266: PutFile must stream the blob upload to object storage OUTSIDE any Postgres transaction
// or advisory lock so concurrent 100 MiB uploads cannot exhaust pgxpool (MaxConns=16) or stall
// workspace-wide DB traffic.
func TestPutFileDoesNotHoldDBConnOrAdvisoryLocksDuringBlobUpload(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gated := newGatedPutBlobStore(localBlobs)
	svc := NewService(store, gated, Options{DefaultWorkspaceQuotaBytes: 10 << 20})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-266 PutFile WS",
		Slug: fmt.Sprintf("ton266-put-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("large-upload-payload-outside-db-lock-ton266")
	sum := sha256.Sum256(payload)
	blobKey := DriveBlobKey(ws.ID, hex.EncodeToString(sum[:]))

	errCh := make(chan error, 1)
	go func() {
		_, _, putErr := svc.PutFile(ctx, PutFileInput{
			WorkspaceID: ws.ID,
			CaptainID:   capThread.ID,
			Path:        "reports/big.bin",
			Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
			Body:        bytes.NewReader(payload),
		})
		errCh <- putErr
	}()

	select {
	case <-gated.putEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PutFile to enter blobstore.Put")
	}

	acquired := store.Pool().Stat().AcquiredConns()
	blobLockFree := tryAdvisoryLockFree(t, store, "ton618:blob:"+blobKey)
	quotaLockFree := tryAdvisoryLockFree(t, store, "ton618:drive_quota:"+ws.ID)

	close(gated.releasePut)

	if err := <-errCh; err != nil {
		t.Fatalf("PutFile failed: %v", err)
	}
	if acquired != 0 {
		t.Fatalf("PutFile held %d Postgres pool connection(s) during blobstore.Put; want 0", acquired)
	}
	if !blobLockFree {
		t.Fatalf("PutFile held per-blob advisory lock during blobstore.Put")
	}
	if !quotaLockFree {
		t.Fatalf("PutFile held workspace quota advisory lock during blobstore.Put")
	}

	meta, err := svc.LookupFileMeta(ctx, capThread.ID, "reports/big.bin", 0)
	if err != nil {
		t.Fatalf("LookupFileMeta after PutFile: %v", err)
	}
	if meta.BlobKey != blobKey {
		t.Fatalf("blobKey = %q; want %q", meta.BlobKey, blobKey)
	}
	if ok, err := localBlobs.Exists(ctx, blobKey); err != nil || !ok {
		t.Fatalf("expected blob %q to exist in storage, ok=%v err=%v", blobKey, ok, err)
	}
}

// TON-266: SaveOwnerBytes must also upload outside any Postgres transaction or advisory lock
// (blob, workspace quota, and per-captain owner_upload locks must all remain free during Put).
func TestSaveOwnerBytesDoesNotHoldDBConnOrAdvisoryLocksDuringBlobUpload(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gated := newGatedPutBlobStore(localBlobs)
	svc := NewService(store, gated, Options{DefaultWorkspaceQuotaBytes: 10 << 20})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-266 OwnerBytes WS",
		Slug: fmt.Sprintf("ton266-owner-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("owner-inline-image-bytes-outside-db-lock-ton266")
	sum := sha256.Sum256(payload)
	blobKey := DriveBlobKey(ws.ID, hex.EncodeToString(sum[:]))

	errCh := make(chan error, 1)
	go func() {
		_, _, saveErr := svc.SaveOwnerBytes(ctx, SaveOwnerBytesInput{
			WorkspaceID: ws.ID,
			CaptainID:   capThread.ID,
			Filename:    "paste.png",
			MimeType:    "image/png",
			Data:        payload,
			Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
		})
		errCh <- saveErr
	}()

	select {
	case <-gated.putEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SaveOwnerBytes to enter blobstore.Put")
	}

	acquired := store.Pool().Stat().AcquiredConns()
	blobLockFree := tryAdvisoryLockFree(t, store, "ton618:blob:"+blobKey)
	quotaLockFree := tryAdvisoryLockFree(t, store, "ton618:drive_quota:"+ws.ID)
	ownerLockFree := tryAdvisoryLockFree(t, store, "ton618:drive_owner_upload:"+capThread.ID)

	close(gated.releasePut)

	if err := <-errCh; err != nil {
		t.Fatalf("SaveOwnerBytes failed: %v", err)
	}
	if acquired != 0 {
		t.Fatalf("SaveOwnerBytes held %d Postgres pool connection(s) during blobstore.Put; want 0", acquired)
	}
	if !blobLockFree {
		t.Fatalf("SaveOwnerBytes held per-blob advisory lock during blobstore.Put")
	}
	if !quotaLockFree {
		t.Fatalf("SaveOwnerBytes held workspace quota advisory lock during blobstore.Put")
	}
	if !ownerLockFree {
		t.Fatalf("SaveOwnerBytes held captain owner_upload advisory lock during blobstore.Put")
	}
}

// TON-266: Re-verify Exists inside the locked transaction (re-uploading on the rare concurrent-GC
// miss) and clean up newly uploaded orphan blobs when DB commit fails (path conflict / quota reject).
func TestPutFileReuploadsOnConcurrentGCMissAndCleansUpOrphanOnFailure(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyExistsBlobStore{Store: localBlobs, fakeHitOn: 1}
	svc := NewService(store, flaky, Options{DefaultWorkspaceQuotaBytes: 10 << 20})

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-266 GC Miss WS",
		Slug: fmt.Sprintf("ton266-gc-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	author := db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"}

	// 1. Unlocked Exists fakes a hit (simulating concurrent GC removing the blob right before the
	// locked tx); locked re-check must detect the miss and re-upload from the local spool.
	gcBody := []byte("reupload-after-concurrent-gc-miss")
	entry, _, err := svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "recovered.txt",
		Author:      author,
		Body:        bytes.NewReader(gcBody),
	})
	if err != nil {
		t.Fatalf("PutFile on concurrent-GC miss: %v", err)
	}
	if flaky.putCalls.Load() != 1 {
		t.Fatalf("expected 1 locked fallback Put call, got %d", flaky.putCalls.Load())
	}
	rc, err := svc.OpenBlob(ctx, entry.BlobKey)
	if err != nil {
		t.Fatalf("OpenBlob after GC-miss re-upload: %v", err)
	}
	gotBytes, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(gotBytes) != string(gcBody) {
		t.Fatalf("stored bytes = %q; want %q", gotBytes, gcBody)
	}

	// 2. When DB commit fails (uploading a file onto an existing folder path), the newly uploaded
	// orphan blob must be cleaned up from object storage.
	if _, err := svc.CreateFolder(ctx, ws.ID, capThread.ID, "occupied-folder", author); err != nil {
		t.Fatal(err)
	}
	orphanBody := []byte("orphan-blob-should-be-cleaned-on-conflict")
	sum := sha256.Sum256(orphanBody)
	orphanKey := DriveBlobKey(ws.ID, hex.EncodeToString(sum[:]))
	_, _, err = svc.PutFile(ctx, PutFileInput{
		WorkspaceID: ws.ID,
		CaptainID:   capThread.ID,
		Path:        "occupied-folder",
		Author:      author,
		Body:        bytes.NewReader(orphanBody),
	})
	if !errors.Is(err, db.ErrDrivePathConflict) {
		t.Fatalf("expected ErrDrivePathConflict, got %v", err)
	}
	if exists, err := localBlobs.Exists(ctx, orphanKey); err != nil || exists {
		t.Fatalf("expected orphan blob %q to be deleted after DB conflict, exists=%v err=%v", orphanKey, exists, err)
	}

	// 3. When concurrent uploads race against a tight quota and one fails inside UpsertDriveFile,
	// quota is strictly enforced and the rejected upload's orphan blob is cleaned up.
	tightQuota := int64(64)
	if err := store.SetWorkspaceDriveQuota(ctx, ws.ID, &tightQuota); err != nil {
		t.Fatal(err)
	}
	// Existing recovered.txt is 33 bytes; two 30-byte uploads each pass the pre-check (33+30 <= 64),
	// but only one can commit (33+30+30 > 64).
	gated2 := newGatedPutBlobStore(localBlobs)
	svc2 := NewService(store, gated2, Options{})
	bodyA := []byte(strings.Repeat("a", 30))
	bodyB := []byte(strings.Repeat("b", 30))
	sumA := sha256.Sum256(bodyA)
	sumB := sha256.Sum256(bodyB)
	keyA := DriveBlobKey(ws.ID, hex.EncodeToString(sumA[:]))
	keyB := DriveBlobKey(ws.ID, hex.EncodeToString(sumB[:]))

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _, errs[0] = svc2.PutFile(ctx, PutFileInput{
			WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: "race-a.bin", Author: author, Body: bytes.NewReader(bodyA),
		})
	}()
	// Wait for A to enter Put so both A and B pass the pre-check concurrently.
	select {
	case <-gated2.putEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for race upload A to enter Put")
	}
	go func() {
		defer wg.Done()
		_, _, errs[1] = svc2.PutFile(ctx, PutFileInput{
			WorkspaceID: ws.ID, CaptainID: capThread.ID, Path: "race-b.bin", Author: author, Body: bytes.NewReader(bodyB),
		})
	}()
	// Let B commit while A is paused in Put, then release A so A hits ErrQuotaExceeded inside tx.
	time.Sleep(150 * time.Millisecond)
	close(gated2.releasePut)
	wg.Wait()

	var succeeded, quotaErrs int
	for _, e := range errs {
		switch {
		case e == nil:
			succeeded++
		case errors.Is(e, ErrQuotaExceeded):
			quotaErrs++
		default:
			t.Fatalf("unexpected concurrent quota upload error: %v", e)
		}
	}
	if succeeded != 1 || quotaErrs != 1 {
		t.Fatalf("expected 1 success + 1 quota error, got succeeded=%d quotaErrs=%d errs=%v", succeeded, quotaErrs, errs)
	}
	rejectedKey := keyA
	if errs[1] != nil {
		rejectedKey = keyB
	}
	if exists, err := localBlobs.Exists(ctx, rejectedKey); err != nil || exists {
		t.Fatalf("expected rejected upload orphan blob %q to be deleted, exists=%v err=%v", rejectedKey, exists, err)
	}
}

type gatedExistsBlobStore struct {
	blobstore.Store
	existsEntered chan struct{}
	releaseExists chan struct{}
	once          sync.Once
	existsCalls   atomic.Int32
}

func (g *gatedExistsBlobStore) Exists(ctx context.Context, key string) (bool, error) {
	g.existsCalls.Add(1)
	g.once.Do(func() {
		close(g.existsEntered)
		select {
		case <-g.releaseExists:
		case <-ctx.Done():
		}
	})
	return g.Store.Exists(ctx, key)
}

// TON-266: SaveOwnerBlobRef must perform its initial blob Exists check outside any Postgres
// transaction/lock, and skip storage I/O inside the lock when an uploaded_attachments row already
// pins the blob key.
func TestSaveOwnerBlobRefDoesNotHoldDBConnDuringExistsAndSkipsLockedIOWhenPinned(t *testing.T) {
	store := openDriveTestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON-266 OwnerBlobRef WS",
		Slug: fmt.Sprintf("ton266-blobref-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	payload := []byte("shared-attachment-blob-pinned-in-db")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])
	blobKey := blobstore.ContentKey("attachments/"+ws.ID, shaHex)
	if _, err := localBlobs.Put(ctx, blobKey, bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{
		WorkspaceID: ws.ID,
		BlobKey:     blobKey,
		Filename:    "shot.png",
		MimeType:    "image/png",
		SizeBytes:   int64(len(payload)),
		SHA256:      shaHex,
		ThreadID:    capThread.ID,
	}); err != nil {
		t.Fatal(err)
	}

	gated := &gatedExistsBlobStore{
		Store:         localBlobs,
		existsEntered: make(chan struct{}),
		releaseExists: make(chan struct{}),
	}
	svc := NewService(store, gated, Options{DefaultWorkspaceQuotaBytes: 10 << 20})

	errCh := make(chan error, 1)
	go func() {
		_, _, saveErr := svc.SaveOwnerBlobRef(ctx, SaveOwnerBlobRefInput{
			WorkspaceID: ws.ID,
			CaptainID:   capThread.ID,
			Filename:    "shot.png",
			MimeType:    "image/png",
			BlobKey:     blobKey,
			SHA256:      shaHex,
			SizeBytes:   int64(len(payload)),
			Author:      db.DriveAuthor{Kind: "user", ID: "u1", Name: "Owner"},
		})
		errCh <- saveErr
	}()

	select {
	case <-gated.existsEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for SaveOwnerBlobRef to enter blobstore.Exists")
	}

	acquired := store.Pool().Stat().AcquiredConns()
	blobLockFree := tryAdvisoryLockFree(t, store, "ton618:blob:"+blobKey)
	quotaLockFree := tryAdvisoryLockFree(t, store, "ton618:drive_quota:"+ws.ID)
	ownerLockFree := tryAdvisoryLockFree(t, store, "ton618:drive_owner_upload:"+capThread.ID)

	close(gated.releaseExists)

	if err := <-errCh; err != nil {
		t.Fatalf("SaveOwnerBlobRef failed: %v", err)
	}
	if acquired != 0 {
		t.Fatalf("SaveOwnerBlobRef held %d Postgres pool connection(s) during Exists; want 0", acquired)
	}
	if !blobLockFree || !quotaLockFree || !ownerLockFree {
		t.Fatalf("SaveOwnerBlobRef held advisory locks during Exists: blob=%v quota=%v owner=%v", blobLockFree, quotaLockFree, ownerLockFree)
	}
	if got := gated.existsCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 unlocked Exists call (0 locked I/O when pinned by uploaded_attachments), got %d", got)
	}
}
