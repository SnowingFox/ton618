package db_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestThreadDetailWindowAndHistoryPaging(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         "/tmp/paging-test",
		Title:       "Paging Test Thread",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-4-6",
		RouteID:     "magpie",
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	// Create 5 turns across 2 models, with blocks and usage on every turn,
	// plus a large (>4096 bytes) PNG attachment on turn 5 and a large PNG attachment on a steer block in turn 4.
	largePNG := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 4096)...)
	for i := 8; i < len(largePNG); i++ {
		largePNG[i] = byte(i % 251)
	}
	largePNGDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(largePNG)
	smallPNGDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nsmall"))

	models := []string{
		"claude-opus-4-6",
		"claude-opus-4-6",
		"claude-sonnet-4-5",
		"claude-opus-4-6",
		"claude-sonnet-4-5",
	}
	routes := []string{"magpie", "magpie", "cursor", "magpie", "cursor"}

	turnIDs := make([]string, 5)
	var seq int64
	for i := 0; i < 5; i++ {
		var atts []protocol.TurnAttachment
		if i == 4 {
			atts = []protocol.TurnAttachment{
				{ID: "att-turn-large", Kind: "image", Name: "big.png", MimeType: "image/png", DataURL: largePNGDataURL},
				{ID: "att-turn-small", Kind: "image", Name: "tiny.png", MimeType: "image/png", DataURL: smallPNGDataURL},
			}
		}
		rec, err := store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID:    thr.ID,
			UserMessage: fmt.Sprintf("prompt-%d", i+1),
			Attachments: atts,
			Harness:     protocol.HarnessClaudeCode,
			ModelKey:    models[i],
			RouteID:     routes[i],
			Status:      protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatalf("CreateTurn %d: %v", i+1, err)
		}
		turnIDs[i] = rec.ID

		seq++
		if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
			ID:       fmt.Sprintf("blk-text-%s", rec.ID),
			ThreadID: thr.ID,
			TurnID:   rec.ID,
			Kind:     protocol.BlockKindText,
			Seq:      seq,
			Content:  fmt.Sprintf("reply-%d", i+1),
		}); err != nil {
			t.Fatalf("UpsertBlock text %d: %v", i+1, err)
		}

		if i == 3 {
			seq++
			if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
				ID:        fmt.Sprintf("blk-steer-%s", rec.ID),
				ThreadID:  thr.ID,
				TurnID:    rec.ID,
				Kind:      protocol.BlockKindSteer,
				Seq:       seq,
				SteerID:   "steer-4",
				Text:      "check this screenshot",
				SteerText: "check this screenshot",
				Attachments: []protocol.TurnAttachment{
					{ID: "att-steer-large", Kind: "image", Name: "steer.png", MimeType: "image/png", DataURL: largePNGDataURL},
				},
			}); err != nil {
				t.Fatalf("UpsertBlock steer: %v", err)
			}
		}

		inTok := int64((i + 1) * 1000)
		outTok := int64((i + 1) * 200)
		cacheRead := int64((i + 1) * 500)
		cost := float64(i+1) * 0.10
		if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
			TurnID:          rec.ID,
			ThreadID:        thr.ID,
			ModelKey:        models[i],
			InputTokens:     inTok,
			OutputTokens:    outTok,
			CacheReadTokens: cacheRead,
			TotalTokens:     inTok + outTok + cacheRead,
			CostUSD:         cost,
		}); err != nil {
			t.Fatalf("InsertTurnUsage %d: %v", i+1, err)
		}
	}

	// Add an orphan block (turn_id IS NULL) to verify it appears ONLY on the tail window, never duplicated in history pages.
	seq++
	orphanID := "blk-orphan-" + thr.ID
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
		ID:       orphanID,
		ThreadID: thr.ID,
		Kind:     protocol.BlockKindError,
		Seq:      seq,
		Code:     "note",
		Message:  "orphan note",
	}); err != nil {
		t.Fatalf("UpsertBlock orphan: %v", err)
	}

	// 1. Backward-compatible GetThreadDetail returns all 5 turns uncompacted.
	full, err := store.GetThreadDetail(ctx, thr.ID)
	if err != nil {
		t.Fatalf("GetThreadDetail: %v", err)
	}
	if len(full.Turns) != 5 {
		t.Fatalf("expected 5 turns from GetThreadDetail, got %d", len(full.Turns))
	}
	if full.HasMoreTurns {
		t.Fatalf("expected HasMoreTurns=false for full detail")
	}
	if !strings.HasPrefix(full.Turns[4].Attachments[0].DataURL, "data:image/png;base64,") {
		t.Fatalf("expected uncompacted dataUrl in GetThreadDetail")
	}

	// 2. Windowed GetThreadDetailWindow(LimitTurns=2, CompactAttachments=true).
	win, err := store.GetThreadDetailWindow(ctx, thr.ID, db.ThreadDetailOptions{
		LimitTurns:         2,
		CompactAttachments: true,
	})
	if err != nil {
		t.Fatalf("GetThreadDetailWindow: %v", err)
	}
	if win.TotalTurns != 5 {
		t.Fatalf("TotalTurns = %d, want 5", win.TotalTurns)
	}
	if !win.HasMoreTurns {
		t.Fatalf("HasMoreTurns = false, want true")
	}
	if win.OldestTurnIndex != 4 {
		t.Fatalf("OldestTurnIndex = %d, want 4", win.OldestTurnIndex)
	}
	if len(win.Turns) != 2 || win.Turns[0].ID != turnIDs[3] || win.Turns[1].ID != turnIDs[4] {
		t.Fatalf("unexpected window turns: %+v", win.Turns)
	}
	if win.LatestSeq < seq {
		t.Fatalf("LatestSeq = %d, want >= %d", win.LatestSeq, seq)
	}

	// Verify UsageTotals sums ALL 5 turns!
	// input: (1+2+3+4+5)*1000 = 15000; output: 3000; cacheRead: 7500; total: 25500; cost: 1.50
	if win.UsageTotals == nil {
		t.Fatalf("expected non-nil UsageTotals")
	}
	if win.UsageTotals.TurnCount != 5 {
		t.Fatalf("UsageTotals.TurnCount = %d, want 5", win.UsageTotals.TurnCount)
	}
	if win.UsageTotals.InputTokens != 15000 || win.UsageTotals.OutputTokens != 3000 || win.UsageTotals.CacheReadTokens != 7500 || win.UsageTotals.TotalTokens != 25500 {
		t.Fatalf("unexpected UsageTotals token sums: %+v", win.UsageTotals)
	}
	if math.Abs(win.UsageTotals.TotalCostUSD-1.50) > 1e-6 {
		t.Fatalf("UsageTotals.TotalCostUSD = %v, want 1.50", win.UsageTotals.TotalCostUSD)
	}
	if len(win.UsageTotals.ByModel) != 2 {
		t.Fatalf("expected 2 models in UsageTotals.ByModel, got %+v", win.UsageTotals.ByModel)
	}
	// sonnet: turns 3+5 -> (3+5)*1700 = 13600; opus: turns 1+2+4 -> (1+2+4)*1700 = 11900.
	if win.UsageTotals.ByModel[0].ModelKey != "claude-sonnet-4-5" || win.UsageTotals.ByModel[0].TotalTokens != 13600 || win.UsageTotals.ByModel[0].TurnCount != 2 {
		t.Fatalf("unexpected top model summary: %+v", win.UsageTotals.ByModel[0])
	}
	if win.UsageTotals.ByModel[1].ModelKey != "claude-opus-4-6" || win.UsageTotals.ByModel[1].TotalTokens != 11900 || win.UsageTotals.ByModel[1].TurnCount != 3 {
		t.Fatalf("unexpected second model summary: %+v", win.UsageTotals.ByModel[1])
	}

	// Verify attachment compaction on turn 5 (large compacted, small preserved) and steer block in turn 4.
	wantTurnAttURL := fmt.Sprintf("/api/threads/%s/attachments/att-turn-large", thr.ID)
	if win.Turns[1].Attachments[0].DataURL != wantTurnAttURL {
		t.Fatalf("turn large attachment dataUrl = %q, want %q", win.Turns[1].Attachments[0].DataURL, wantTurnAttURL)
	}
	if win.Turns[1].Attachments[1].DataURL != smallPNGDataURL {
		t.Fatalf("small attachment should remain inline, got %q", win.Turns[1].Attachments[1].DataURL)
	}
	foundCompactedSteer := false
	foundOrphan := false
	for _, b := range win.Blocks {
		if b.ID == orphanID {
			foundOrphan = true
		}
		if b.Kind == protocol.BlockKindSteer && len(b.Attachments) == 1 {
			wantSteerAttURL := fmt.Sprintf("/api/threads/%s/attachments/att-steer-large", thr.ID)
			if b.Attachments[0].DataURL != wantSteerAttURL {
				t.Fatalf("steer attachment dataUrl = %q, want %q", b.Attachments[0].DataURL, wantSteerAttURL)
			}
			foundCompactedSteer = true
		}
	}
	if !foundCompactedSteer {
		t.Fatalf("expected compacted steer block attachment in tail window")
	}
	if !foundOrphan {
		t.Fatalf("expected orphan block in tail window")
	}

	// 3. Verify GetThreadAttachmentDataURL resolves both turn and steer attachments.
	gotDataURL, gotMIME, err := store.GetThreadAttachmentDataURL(ctx, thr.ID, "att-turn-large")
	if err != nil || gotDataURL != largePNGDataURL || gotMIME != "image/png" {
		t.Fatalf("GetThreadAttachmentDataURL(turn): err=%v mime=%q match=%v", err, gotMIME, gotDataURL == largePNGDataURL)
	}
	gotDataURL, gotMIME, err = store.GetThreadAttachmentDataURL(ctx, thr.ID, "att-steer-large")
	if err != nil || gotDataURL != largePNGDataURL || gotMIME != "image/png" {
		t.Fatalf("GetThreadAttachmentDataURL(steer): err=%v mime=%q match=%v", err, gotMIME, gotDataURL == largePNGDataURL)
	}

	// 4. Walk backward through ListThreadHistoryPage cleanly with zero duplicates.
	seenTurns := map[string]bool{}
	seenBlocks := map[string]bool{}
	for _, turn := range win.Turns {
		seenTurns[turn.ID] = true
	}
	for _, blk := range win.Blocks {
		seenBlocks[blk.ID] = true
	}

	// Page 1: beforeTurnIndex=4, limit=2 -> turns 2, 3; HasMoreTurns=true; OldestTurnIndex=2
	p1, err := store.ListThreadHistoryPage(ctx, thr.ID, win.OldestTurnIndex, 2, true)
	if err != nil {
		t.Fatalf("ListThreadHistoryPage p1: %v", err)
	}
	if len(p1.Turns) != 2 || p1.Turns[0].ID != turnIDs[1] || p1.Turns[1].ID != turnIDs[2] {
		t.Fatalf("unexpected p1 turns: %+v", p1.Turns)
	}
	if !p1.HasMoreTurns || p1.OldestTurnIndex != 2 || p1.TotalTurns != 5 {
		t.Fatalf("unexpected p1 paging meta: hasMore=%v oldest=%d total=%d", p1.HasMoreTurns, p1.OldestTurnIndex, p1.TotalTurns)
	}
	for _, turn := range p1.Turns {
		if seenTurns[turn.ID] {
			t.Fatalf("duplicate turn %s in p1", turn.ID)
		}
		seenTurns[turn.ID] = true
	}
	for _, blk := range p1.Blocks {
		if seenBlocks[blk.ID] {
			t.Fatalf("duplicate block %s in p1", blk.ID)
		}
		seenBlocks[blk.ID] = true
	}

	// Page 2: beforeTurnIndex=2, limit=2 -> turn 1; HasMoreTurns=false; OldestTurnIndex=1
	p2, err := store.ListThreadHistoryPage(ctx, thr.ID, p1.OldestTurnIndex, 2, true)
	if err != nil {
		t.Fatalf("ListThreadHistoryPage p2: %v", err)
	}
	if len(p2.Turns) != 1 || p2.Turns[0].ID != turnIDs[0] {
		t.Fatalf("unexpected p2 turns: %+v", p2.Turns)
	}
	if p2.HasMoreTurns || p2.OldestTurnIndex != 1 || p2.TotalTurns != 5 {
		t.Fatalf("unexpected p2 paging meta: hasMore=%v oldest=%d total=%d", p2.HasMoreTurns, p2.OldestTurnIndex, p2.TotalTurns)
	}
	for _, turn := range p2.Turns {
		if seenTurns[turn.ID] {
			t.Fatalf("duplicate turn %s in p2", turn.ID)
		}
		seenTurns[turn.ID] = true
	}
	for _, blk := range p2.Blocks {
		if seenBlocks[blk.ID] {
			t.Fatalf("duplicate block %s in p2", blk.ID)
		}
		seenBlocks[blk.ID] = true
	}

	if len(seenTurns) != 5 {
		t.Fatalf("expected all 5 unique turns across tail+history, got %d", len(seenTurns))
	}
}

func TestThreadUsageSummariesCrewTotalsAndPricing(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	mk := func(title string, archived bool) protocol.Thread {
		thr, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    db.DefaultLocalTargetID,
			Cwd:         "/tmp/crew-usage-test",
			Title:       title,
			Harness:     protocol.HarnessClaudeCode,
			ModelKey:    "claude-opus-4-6",
			RouteID:     "magpie",
		})
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		if archived {
			full, err := store.GetThread(ctx, thr.ID)
			if err != nil {
				t.Fatalf("GetThread: %v", err)
			}
			full.Archived = true
			if _, err := store.UpdateThread(ctx, full); err != nil {
				t.Fatalf("archive: %v", err)
			}
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })
		return thr
	}
	addTurnUsage := func(thr protocol.Thread, model string, in, out, cached, total int64, cost float64) {
		rec, err := store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: thr.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode, ModelKey: model,
			Status: protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatalf("CreateTurn: %v", err)
		}
		if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
			TurnID: rec.ID, ThreadID: thr.ID, ModelKey: model,
			InputTokens: in, OutputTokens: out, CacheReadTokens: cached, TotalTokens: total, CostUSD: cost,
		}); err != nil {
			t.Fatalf("InsertTurnUsage: %v", err)
		}
	}

	active := mk("active crew", false)
	archived := mk("archived crew", true)
	addTurnUsage(active, "claude-2/claude-opus-5-5", 1000, 200, 8000, 9200, 1.5)
	addTurnUsage(archived, "codex/gpt-6.3-astra", 100000, 50000, 400000, 550000, 0)
	addTurnUsage(archived, "claude-2/claude-opus-5-5", 500, 100, 3000, 3600, 0.5)

	var seen []string
	summaries, err := store.ThreadUsageSummaries(ctx, []string{active.ID, archived.ID}, func(modelKey string, c protocol.UsageCounters) (float64, bool) {
		seen = append(seen, modelKey)
		if modelKey == "codex/gpt-6.3-astra" {
			// $8/M input, $0.40/M cached, $40/M output.
			return float64(c.Input)*8/1e6 + float64(c.CacheRead)*0.4/1e6 + float64(c.Output)*40/1e6, true
		}
		return 0, false
	})
	if err != nil {
		t.Fatalf("ThreadUsageSummaries: %v", err)
	}
	if len(seen) != 1 || seen[0] != "codex/gpt-6.3-astra" {
		t.Fatalf("priced models = %v, want only the unpriced codex model", seen)
	}
	a := summaries[active.ID]
	if a == nil || a.TotalTokens != 9200 || a.TotalCostUSD != 1.5 || len(a.ByModel) != 1 {
		t.Fatalf("active summary = %+v", a)
	}
	ar := summaries[archived.ID]
	if ar == nil {
		t.Fatal("archived crew thread missing from summaries")
	}
	wantCodexCost := 100000.0*8/1e6 + 400000.0*0.4/1e6 + 50000.0*40/1e6
	if ar.TotalTokens != 553600 {
		t.Fatalf("archived tokens = %d, want 553600", ar.TotalTokens)
	}
	if math.Abs(ar.TotalCostUSD-(0.5+wantCodexCost)) > 1e-9 {
		t.Fatalf("archived cost = %v, want %v", ar.TotalCostUSD, 0.5+wantCodexCost)
	}
	if len(ar.ByModel) != 2 || math.Abs(ar.ByModel[0].CostUSD-wantCodexCost) > 1e-9 {
		t.Fatalf("archived byModel = %+v", ar.ByModel)
	}
}

func TestThreadUsageSummariesTimeWorked(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         "/tmp/crew-worked-test",
		Title:       "worked crew",
		Harness:     protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	turn := func(status protocol.TurnStatus, durationMS *int64) {
		rec, err := store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: thr.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatalf("CreateTurn: %v", err)
		}
		if status == protocol.TurnStatusRunning {
			if _, err := store.UpdateTurnStatus(ctx, rec.ID, status, "", "", nil); err != nil {
				t.Fatalf("UpdateTurnStatus: %v", err)
			}
			return
		}
		if _, err := store.UpdateTurnStatus(ctx, rec.ID, status, "", "", durationMS); err != nil {
			t.Fatalf("UpdateTurnStatus: %v", err)
		}
	}
	ms := func(v int64) *int64 { return &v }
	turn(protocol.TurnStatusCompleted, ms(90_000))
	turn(protocol.TurnStatusFailed, ms(30_000))
	turn(protocol.TurnStatusRunning, nil) // still working: not counted yet

	summaries, err := store.ThreadUsageSummaries(ctx, []string{thr.ID}, nil)
	if err != nil {
		t.Fatalf("ThreadUsageSummaries: %v", err)
	}
	s := summaries[thr.ID]
	if s == nil {
		t.Fatal("a thread that worked but logged no usage still gets a summary")
	}
	if s.WorkedMs != 120_000 || s.TotalTokens != 0 {
		t.Fatalf("summary = %+v, want 120000ms worked and no tokens", s)
	}
	if _, err := time.Parse(time.RFC3339Nano, s.RunningSince); err != nil {
		t.Fatalf("runningSince = %q, want the running turn's start: %v", s.RunningSince, err)
	}
}
