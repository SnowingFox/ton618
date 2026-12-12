package db_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestUsageBaselinesPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TON618_TEST_DATABASE_URL"))
	if dsn == "" || !strings.Contains(dsn, "_test_") {
		t.Skip("TON618_TEST_DATABASE_URL (a *_test_* database) not set; skipping Postgres integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}
	thr, err := store.CreateThread(ctx, protocol.Thread{
		ID: "thr-usage-" + uuid.NewString()[:8], WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "usage baseline", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	if h, snap, err := store.GetUsageBaseline(ctx, thr.ID); err != nil || snap != nil || h != "" {
		t.Fatalf("empty baseline: %q %+v %v", h, snap, err)
	}
	first := protocol.UsageSnapshot{Models: map[string]protocol.UsageCounters{
		"claude-opus-test": {Input: 226, Output: 6, CacheRead: 17360, CacheWrite: 17592, CacheWrite1h: 100, CostUSD: 0.09246},
		"*total*":          {CostUSD: 0.09246},
	}}
	if err := store.PutUsageBaseline(ctx, thr.ID, "claude-code", "sess-1", first); err != nil {
		t.Fatalf("PutUsageBaseline: %v", err)
	}
	h, snap, err := store.GetUsageBaseline(ctx, thr.ID)
	if err != nil || h != "claude-code" || snap == nil || snap.SessionID != "sess-1" ||
		snap.Models["claude-opus-test"] != first.Models["claude-opus-test"] || snap.Models["*total*"].CostUSD != 0.09246 {
		t.Fatalf("round trip: %q %+v %v", h, snap, err)
	}
	// Upsert replaces the row (one baseline per thread).
	if err := store.PutUsageBaseline(ctx, thr.ID, "codex", "codex-thr", protocol.UsageSnapshot{Models: map[string]protocol.UsageCounters{"*total*": {Input: 5}}}); err != nil {
		t.Fatalf("PutUsageBaseline 2: %v", err)
	}
	h, snap, _ = store.GetUsageBaseline(ctx, thr.ID)
	if h != "codex" || snap.SessionID != "codex-thr" || len(snap.Models) != 1 || snap.Models["*total*"].Input != 5 {
		t.Fatalf("upsert: %q %+v", h, snap)
	}
	if err := store.PutUsageBaseline(ctx, thr.ID, "codex", "", protocol.UsageSnapshot{}); err == nil {
		t.Fatal("a baseline without a session id must be rejected")
	}
	// Deleting the thread cascades.
	if err := store.DeleteThread(ctx, thr.ID); err != nil {
		t.Fatalf("DeleteThread: %v", err)
	}
	if _, snap, err := store.GetUsageBaseline(ctx, thr.ID); err != nil || snap != nil {
		t.Fatalf("baseline should cascade with the thread: %+v %v", snap, err)
	}
}
