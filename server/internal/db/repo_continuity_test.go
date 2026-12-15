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

func TestContinuityStoresPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TON618_TEST_DATABASE_URL"))
	if dsn == "" || !strings.Contains(dsn, "_test_") {
		t.Skip("TON618_TEST_DATABASE_URL (a *_test_* database) not set; skipping Postgres integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
		ID: "thr-carry-" + uuid.NewString()[:8], WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "carry-over", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	if s, err := store.GetThreadContextSummary(ctx, thr.ID); err != nil || s != nil {
		t.Fatalf("empty summary: %+v %v", s, err)
	}
	sum := protocol.ThreadContextSummary{ThreadID: thr.ID, ThroughTurnIndex: 30, ThroughTurnID: "turn-30", Summary: "## 摘要\n修复了会话注入 ✅", Model: "claude-haiku-5-5", SourceTokens: 120000}
	if err := store.PutThreadContextSummary(ctx, sum); err != nil {
		t.Fatalf("PutThreadContextSummary: %v", err)
	}
	sum.ThroughTurnIndex, sum.ThroughTurnID, sum.Summary = 45, "turn-45", "## 摘要 v2"
	if err := store.PutThreadContextSummary(ctx, sum); err != nil {
		t.Fatalf("PutThreadContextSummary (update): %v", err)
	}
	got, err := store.GetThreadContextSummary(ctx, thr.ID)
	if err != nil || got == nil || got.ThroughTurnIndex != 45 || got.ThroughTurnID != "turn-45" || got.Summary != "## 摘要 v2" || got.SourceTokens != 120000 {
		t.Fatalf("summary round trip: %+v %v", got, err)
	}
	if err := store.PutThreadContextSummary(ctx, protocol.ThreadContextSummary{ThreadID: thr.ID}); err == nil {
		t.Fatal("a summary without a turn must be refused")
	}

	if o, err := store.GetThreadSessionOrigin(ctx, thr.ID); err != nil || o != nil {
		t.Fatalf("empty origin: %+v %v", o, err)
	}
	origin := protocol.SessionOrigin{Harness: protocol.HarnessCodex, SessionID: "01a278a1-3885", TargetID: db.DefaultLocalTargetID, Cwd: "/repo", ConfigDir: "/home/u/.ton618/codex-subscriptions/x", LastTurnID: "turn-45"}
	if err := store.PutThreadSessionOrigin(ctx, thr.ID, origin); err != nil {
		t.Fatalf("PutThreadSessionOrigin: %v", err)
	}
	origin.TargetID, origin.LastTurnID = "tgt-other", "turn-46"
	if err := store.PutThreadSessionOrigin(ctx, thr.ID, origin); err != nil {
		t.Fatalf("PutThreadSessionOrigin (update): %v", err)
	}
	o, err := store.GetThreadSessionOrigin(ctx, thr.ID)
	if err != nil || o == nil || *o != origin {
		t.Fatalf("origin round trip: %+v %v", o, err)
	}

	// Deleting the thread removes both rows.
	if err := store.DeleteThread(ctx, thr.ID); err != nil {
		t.Fatalf("DeleteThread: %v", err)
	}
	if s, _ := store.GetThreadContextSummary(ctx, thr.ID); s != nil {
		t.Fatal("summary must cascade with the thread")
	}
	if o, _ := store.GetThreadSessionOrigin(ctx, thr.ID); o != nil {
		t.Fatal("origin must cascade with the thread")
	}
}
