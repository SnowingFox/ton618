package db_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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

func TestCaptainMemoryAtomicDedupeAndPaginationOver500(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	bot := newWorkstreamRow(t, store, db.DefaultWorkspaceID)

	// Concurrent dedupe creates must insert strictly once.
	var (
		wg      sync.WaitGroup
		created atomic.Int32
	)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, wasNew, err := store.CreateCaptainMemory(ctx, db.CreateCaptainMemoryInput{
				WorkspaceID:  bot.WorkspaceID,
				CaptainID:    bot.ID,
				Kind:         protocol.MemoryKindConvention,
				Text:         "Concurrent dedupe invariant",
				Source:       protocol.MemorySourceAgent,
				DedupeActive: true,
			})
			if err != nil {
				t.Errorf("concurrent create: %v", err)
				return
			}
			if wasNew {
				created.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := created.Load(); got != 1 {
		t.Fatalf("expected strictly 1 created row under concurrent dedupe, got %d", got)
	}

	// Seed 515 additional rows (>500) to verify offset pagination and un-truncated ListAllActiveCaptainMemories.
	for i := 0; i < 515; i++ {
		if _, _, err := store.CreateCaptainMemory(ctx, db.CreateCaptainMemoryInput{
			WorkspaceID: bot.WorkspaceID,
			CaptainID:   bot.ID,
			Kind:        protocol.MemoryKindFact,
			Text:        fmt.Sprintf("Paged fact #%03d", i),
			Source:      protocol.MemorySourcePerson,
		}); err != nil {
			t.Fatalf("seed row %d: %v", i, err)
		}
	}

	p1, err := store.ListCaptainMemoriesPage(ctx, db.CaptainMemoryFilter{CaptainID: bot.ID, Limit: 300, Offset: 0})
	if err != nil || len(p1.Entries) != 300 || !p1.HasMore || p1.NextOffset != 300 {
		t.Fatalf("page 1 mismatch: len=%d hasMore=%v nextOffset=%d err=%v", len(p1.Entries), p1.HasMore, p1.NextOffset, err)
	}
	p2, err := store.ListCaptainMemoriesPage(ctx, db.CaptainMemoryFilter{CaptainID: bot.ID, Limit: 300, Offset: p1.NextOffset})
	if err != nil || len(p2.Entries) != 216 || p2.HasMore || p2.NextOffset != 0 {
		t.Fatalf("page 2 mismatch: len=%d hasMore=%v nextOffset=%d err=%v", len(p2.Entries), p2.HasMore, p2.NextOffset, err)
	}

	all, err := store.ListAllActiveCaptainMemories(ctx, bot.ID)
	if err != nil || len(all) != 516 {
		t.Fatalf("ListAllActiveCaptainMemories got len=%d err=%v, want 516", len(all), err)
	}
}
