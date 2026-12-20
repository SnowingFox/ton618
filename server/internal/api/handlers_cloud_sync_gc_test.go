package api

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// TestCleanupExpiredCloudSyncAbortsWithoutDeletingBlobsWhenActiveScanFails verifies TON-279:
// if ActiveCloudSyncSnapshot fails (e.g. DB error or cancelled context mid-sweep), CleanupExpiredCloudSync
// must return an error and delete ZERO blobs from blobstore.
func TestCleanupExpiredCloudSyncAbortsWithoutDeletingBlobsWhenActiveScanFails(t *testing.T) {
	store := openAPITestDB(t)
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	liveKey := "cloud-sync/archives/live-must-survive-" + randomHex(4)
	if _, err := blobs.Put(context.Background(), liveKey, bytes.NewReader([]byte("precious archive"))); err != nil {
		t.Fatalf("blobs.Put: %v", err)
	}

	srv := NewServer(Dependencies{
		Config:    config.Load(),
		DB:        store,
		BlobStore: blobs,
	})

	// Pass an already-cancelled context: DB query fails before/during active-key scan,
	// and CleanupExpiredCloudSync MUST abort with error and leave every blob intact.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srv.CleanupExpiredCloudSync(canceledCtx, time.Now().UTC()); err == nil {
		t.Fatal("expected CleanupExpiredCloudSync to fail on cancelled context")
	}

	if ok, err := blobs.Exists(context.Background(), liveKey); err != nil || !ok {
		t.Fatalf("live cloud-sync blob %s was deleted despite failed scan! ok=%v err=%v", liveKey, ok, err)
	}
}
