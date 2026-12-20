package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/memory"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestCaptainMemoryCRUDAndImportIdempotency(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	bot := newWorkstreamRow(t, store, db.DefaultWorkspaceID)

	imported, err := store.HasImportedCaptainMemory(ctx, bot.ID)
	if err != nil || imported {
		t.Fatalf("expected fresh captain not imported yet: imported=%v err=%v", imported, err)
	}

	items := []db.CaptainMemoryImportItem{
		{
			Kind:        protocol.MemoryKindDecision,
			Text:        "Use Postgres as source of truth",
			Pinned:      true,
			CreatedAt:   time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
			Fingerprint: memory.Fingerprint("Use Postgres as source of truth"),
		},
		{
			Kind:        protocol.MemoryKindFact,
			Text:        "Deploys run via deploy/lighthouse/deploy.sh",
			CreatedAt:   time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC),
			Fingerprint: memory.Fingerprint("Deploys run via deploy/lighthouse/deploy.sh"),
		},
	}

	n1, err := store.ImportCaptainMemories(ctx, bot.WorkspaceID, bot.ID, "hash-1", items)
	if err != nil || n1 != 2 {
		t.Fatalf("first import got n=%d err=%v, want 2", n1, err)
	}

	// Second import must be a complete no-op (idempotent).
	n2, err := store.ImportCaptainMemories(ctx, bot.WorkspaceID, bot.ID, "hash-1", items)
	if err != nil || n2 != 0 {
		t.Fatalf("second import got n=%d err=%v, want 0", n2, err)
	}

	list, counts, err := store.ListCaptainMemories(ctx, db.CaptainMemoryFilter{CaptainID: bot.ID})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 2 || counts.Active != 2 || counts.Pinned != 1 || counts.ByKind[protocol.MemoryKindDecision] != 1 {
		t.Fatalf("unexpected list/counts: len=%d counts=%+v", len(list), counts)
	}
	if !list[0].Pinned || list[0].Kind != protocol.MemoryKindDecision {
		t.Fatalf("expected pinned entry first: %+v", list[0])
	}

	// Delete one imported entry and re-run import: it must NOT come back.
	if err := store.DeleteCaptainMemory(ctx, bot.ID, list[1].ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	n3, err := store.ImportCaptainMemories(ctx, bot.WorkspaceID, bot.ID, "hash-1", items)
	if err != nil || n3 != 0 {
		t.Fatalf("import after delete must be no-op, got n=%d err=%v", n3, err)
	}

	// Create with DedupeActive.
	created, wasNew, err := store.CreateCaptainMemory(ctx, db.CreateCaptainMemoryInput{
		WorkspaceID:  bot.WorkspaceID,
		CaptainID:    bot.ID,
		Kind:         protocol.MemoryKindPreference,
		Text:         "Owner wants concise updates",
		Detail:       "Bullet list, <= 5 lines",
		Source:       protocol.MemorySourcePerson,
		AuthorUserID: db.DefaultUserID,
		AuthorName:   "Owner",
		DedupeActive: true,
	})
	if err != nil || !wasNew {
		t.Fatalf("create got wasNew=%v err=%v", wasNew, err)
	}
	dup, wasNew2, err := store.CreateCaptainMemory(ctx, db.CreateCaptainMemoryInput{
		WorkspaceID:  bot.WorkspaceID,
		CaptainID:    bot.ID,
		Kind:         protocol.MemoryKindFact,
		Text:         "  owner wants   concise updates ",
		Source:       protocol.MemorySourceAgent,
		DedupeActive: true,
	})
	if err != nil || wasNew2 || dup.ID != created.ID {
		t.Fatalf("expected dedupe hit for %s, got id=%s wasNew=%v err=%v", created.ID, dup.ID, wasNew2, err)
	}

	// Prefix lookup + patch + search + archive filter.
	found, err := store.GetCaptainMemory(ctx, bot.ID, created.ID[:8])
	if err != nil || found.ID != created.ID {
		t.Fatalf("prefix lookup got %+v err=%v", found, err)
	}
	archived := true
	newKind := protocol.MemoryKindConvention
	updated, err := store.UpdateCaptainMemory(ctx, bot.ID, created.ID, db.CaptainMemoryPatch{
		Kind:     &newKind,
		Archived: &archived,
	})
	if err != nil || !updated.Archived || updated.Kind != protocol.MemoryKindConvention {
		t.Fatalf("patch got %+v err=%v", updated, err)
	}

	activeOnly, c2, err := store.ListCaptainMemories(ctx, db.CaptainMemoryFilter{CaptainID: bot.ID})
	if err != nil || len(activeOnly) != 1 || c2.Active != 1 || c2.Archived != 1 {
		t.Fatalf("expected 1 active + 1 archived, got len=%d counts=%+v err=%v", len(activeOnly), c2, err)
	}
	searched, _, err := store.ListCaptainMemories(ctx, db.CaptainMemoryFilter{
		CaptainID:       bot.ID,
		Query:           "concise",
		IncludeArchived: true,
	})
	if err != nil || len(searched) != 1 || searched[0].ID != created.ID {
		t.Fatalf("search got %+v err=%v", searched, err)
	}
	if _, err := store.GetCaptainMemory(ctx, bot.ID, "nonexistent-id"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
