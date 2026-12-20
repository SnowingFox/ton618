package db_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-304: migration 075 creates partial index idx_cloud_sandbox_events_prune_at and
// PruneCloudSandboxEventDataBatch / PruneCloudSandboxEventData empty old event payloads in bounded
// batches while preserving rows and recent payloads.
func TestCloudSandboxEventsPruneIndexAndBatchedPruning(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()

	var indexDef string
	err := store.Pool().QueryRow(ctx, `
		SELECT indexdef FROM pg_indexes
		WHERE tablename = 'cloud_sandbox_events' AND indexname = 'idx_cloud_sandbox_events_prune_at'
	`).Scan(&indexDef)
	if err != nil {
		t.Fatalf("idx_cloud_sandbox_events_prune_at missing: %v", err)
	}
	if !strings.Contains(indexDef, "(at)") || !strings.Contains(indexDef, "WHERE") {
		t.Fatalf("unexpected partial index definition: %s", indexDef)
	}
	// Verify the concurrent index is valid and migration 075 is idempotent under concurrent Migrate() callers (YM-2).
	var valid bool
	if err := store.Pool().QueryRow(ctx, `
		SELECT i.indisvalid FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = 'idx_cloud_sandbox_events_prune_at'
	`).Scan(&valid); err != nil || !valid {
		t.Fatalf("idx_cloud_sandbox_events_prune_at valid=%v err=%v", valid, err)
	}
	if _, err := store.Pool().Exec(ctx, `DELETE FROM schema_migrations WHERE version = '075_cloud_sandbox_events_prune_idx.sql'`); err != nil {
		t.Fatalf("reset 075 migration row: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS idx_cloud_sandbox_events_prune_at`); err != nil {
		t.Fatalf("drop index concurrently: %v", err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if merr := store.Migrate(ctx); merr != nil {
				errs <- merr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for merr := range errs {
		t.Fatalf("concurrent Migrate rebuild of 075 failed: %v", merr)
	}
	// Idempotent re-run when index already exists.
	if _, err := store.Pool().Exec(ctx, `DELETE FROM schema_migrations WHERE version = '075_cloud_sandbox_events_prune_idx.sql'`); err != nil {
		t.Fatalf("reset 075 migration row (idempotent check): %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("idempotent re-run of 075 failed: %v", err)
	}

	suffix := uuid.NewString()[:8]
	sbxID := "sbx_prune_" + suffix
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbxID, RequestID: "req_prune_" + suffix, WorkspaceID: db.DefaultWorkspaceID, Kind: "thread", Size: "large",
	}, db.CloudEventRow{Type: protocol.CloudEventRequested}); err != nil {
		t.Fatalf("CreateCloudSandbox: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, sbxID)
	})

	now := time.Now().UTC()
	cutoff := now.Add(-90 * 24 * time.Hour)
	for i := 0; i < 7; i++ {
		if err := store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
			SandboxID: sbxID, Type: protocol.CloudEventCreateAttemptFailed,
			Data: map[string]any{"idx": i, "payload": "old"},
			At:   cutoff.Add(-time.Duration(i+1) * time.Hour),
		}); err != nil {
			t.Fatalf("append old event %d: %v", i, err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := store.AppendCloudSandboxEvent(ctx, db.CloudEventRow{
			SandboxID: sbxID, Type: protocol.CloudEventCreateAttemptFailed,
			Data: map[string]any{"idx": i, "payload": "recent"},
			At:   now.Add(-time.Duration(i+1) * time.Hour),
		}); err != nil {
			t.Fatalf("append recent event %d: %v", i, err)
		}
	}

	// Batched pruning caps rows updated per call.
	n1, err := store.PruneCloudSandboxEventDataBatch(ctx, cutoff, 3)
	if err != nil || n1 != 3 {
		t.Fatalf("batch 1 = (%d, %v), want (3, nil)", n1, err)
	}
	n2, err := store.PruneCloudSandboxEventDataBatch(ctx, cutoff, 3)
	if err != nil || n2 != 3 {
		t.Fatalf("batch 2 = (%d, %v), want (3, nil)", n2, err)
	}
	n3, err := store.PruneCloudSandboxEventData(ctx, cutoff)
	if err != nil || n3 != 1 {
		t.Fatalf("remaining prune = (%d, %v), want (1, nil)", n3, err)
	}
	if n4, err := store.PruneCloudSandboxEventData(ctx, cutoff); err != nil || n4 != 0 {
		t.Fatalf("idempotent prune = (%d, %v), want (0, nil)", n4, err)
	}

	// Rows remain intact; only old payloads were emptied while recent payloads stayed.
	var totalRows, nonEmptyOld, nonEmptyRecent int
	if err := store.Pool().QueryRow(ctx, `
		SELECT COUNT(*),
		       COUNT(*) FILTER (WHERE at < $2 AND data <> '{}'::jsonb),
		       COUNT(*) FILTER (WHERE at >= $2 AND data <> '{}'::jsonb)
		FROM cloud_sandbox_events WHERE sandbox_id = $1
	`, sbxID, cutoff).Scan(&totalRows, &nonEmptyOld, &nonEmptyRecent); err != nil {
		t.Fatalf("verify pruned rows: %v", err)
	}
	if totalRows != 10 || nonEmptyOld != 0 || nonEmptyRecent != 2 {
		t.Fatalf("totalRows=%d nonEmptyOld=%d nonEmptyRecent=%d, want 10/0/2", totalRows, nonEmptyOld, nonEmptyRecent)
	}
}

// TON-304: ListDriveEntries (recursive and huge LIMIT), ListRecentDriveFiles, and ListDriveVersions
// enforce upper LIMIT caps so queries can never return unbounded rows.
func TestDriveListEntriesAndVersionsCaps(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Drive Cap " + suffix,
		IsCaptain:       true,
		CreatedByUserID: db.DefaultUserID,
		Harness:         protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), capThread.ID) })

	const totalFiles = db.MaxDriveListEntries + 15
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO drive_entries (
			id, workspace_id, scope, captain_id, path, parent_path, name, kind,
			mime_type, size_bytes, sha256, blob_key, version,
			author_kind, author_id, author_name
		)
		SELECT
			'drv_' || $1 || '_' || g,
			$2, 'captain', $3,
			'dir/file-' || LPAD(g::text, 5, '0') || '.txt',
			'dir',
			'file-' || LPAD(g::text, 5, '0') || '.txt',
			'file',
			'text/plain', 10, 'abc', 'blob-' || g, 1,
			'user', $4, 'Test'
		FROM generate_series(1, $5) AS g
	`, suffix, db.DefaultWorkspaceID, capThread.ID, db.DefaultUserID, totalFiles); err != nil {
		t.Fatalf("bulk insert drive_entries: %v", err)
	}

	// Recursive listing with limit == 0 is capped at MaxDriveListEntries.
	gotZero, err := store.ListDriveEntries(ctx, capThread.ID, "", true, "", 0)
	if err != nil {
		t.Fatalf("ListDriveEntries(limit=0): %v", err)
	}
	if len(gotZero) != db.MaxDriveListEntries {
		t.Fatalf("ListDriveEntries(limit=0) len = %d, want %d", len(gotZero), db.MaxDriveListEntries)
	}

	// Recursive listing with oversized limit is clamped to MaxDriveListEntries.
	gotHuge, err := store.ListDriveEntries(ctx, capThread.ID, "", true, "", 999999)
	if err != nil {
		t.Fatalf("ListDriveEntries(limit=999999): %v", err)
	}
	if len(gotHuge) != db.MaxDriveListEntries {
		t.Fatalf("ListDriveEntries(limit=999999) len = %d, want %d", len(gotHuge), db.MaxDriveListEntries)
	}

	// ListRecentDriveFiles clamps oversized limits to MaxDriveRecentFiles.
	recent, err := store.ListRecentDriveFiles(ctx, capThread.ID, 999999)
	if err != nil {
		t.Fatalf("ListRecentDriveFiles: %v", err)
	}
	if len(recent) != db.MaxDriveRecentFiles {
		t.Fatalf("ListRecentDriveFiles len = %d, want %d", len(recent), db.MaxDriveRecentFiles)
	}

	// ListDriveVersions is capped at MaxDriveListVersions, returning newest versions first.
	entryID := "drv_" + suffix + "_1"
	const totalVersions = db.MaxDriveListVersions + 12
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO drive_entry_versions (
			id, entry_id, workspace_id, captain_id, version,
			sha256, blob_key, size_bytes, mime_type,
			author_kind, author_id, author_name
		)
		SELECT
			'ver_' || $1 || '_' || g,
			$2, $3, $4, g,
			'sha-' || g, 'vblob-' || g, 10, 'text/plain',
			'user', $5, 'Test'
		FROM generate_series(1, $6) AS g
	`, suffix, entryID, db.DefaultWorkspaceID, capThread.ID, db.DefaultUserID, totalVersions); err != nil {
		t.Fatalf("bulk insert drive_entry_versions: %v", err)
	}

	vers, err := store.ListDriveVersions(ctx, capThread.ID, "dir/file-00001.txt")
	if err != nil {
		t.Fatalf("ListDriveVersions: %v", err)
	}
	if len(vers) != db.MaxDriveListVersions {
		t.Fatalf("ListDriveVersions len = %d, want %d", len(vers), db.MaxDriveListVersions)
	}
	if vers[0].Version != totalVersions || vers[len(vers)-1].Version != totalVersions-db.MaxDriveListVersions+1 {
		t.Fatalf("versions range = [%d .. %d], want [%d .. %d]",
			vers[0].Version, vers[len(vers)-1].Version, totalVersions, totalVersions-db.MaxDriveListVersions+1)
	}
}
