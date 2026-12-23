package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestContextUsageAttachmentsRewindAndTitleSourceAPI(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	warmPool := harness.NewWarmSessionPool(harness.DefaultWarmIdleTTL)
	defer warmPool.CloseAll()
	reg := harness.NewRegistry(warmPool)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)

	srv := NewServer(Dependencies{
		Config:      config.Load(),
		DB:          store,
		NodeHub:     hub,
		Coordinator: coord,
		WarmPool:    warmPool,
	})
	router := srv.Router()

	// 1. Unknown thread context -> 404
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/nonexistent-thread-id/context", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown thread context, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 2. New Codex thread with no turns -> zeroed estimate (200k default)
	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Harness:     protocol.HarnessCodex,
		ModelKey:    "gpt-6.2-sol",
	})
	if err != nil {
		t.Fatalf("CreateThread failed: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	if thr.TitleSource != "default" {
		t.Fatalf("expected new thread titleSource='default', got %q", thr.TitleSource)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+thr.ID+"/context", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /context failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var ctxResp protocol.ThreadContextUsage
	if err := json.Unmarshal(rec.Body.Bytes(), &ctxResp); err != nil {
		t.Fatalf("unmarshal context usage: %v", err)
	}
	if ctxResp.Source != "estimate" || ctxResp.UsedTokens != 0 || ctxResp.MaxTokens != 200000 || ctxResp.Percent != 0 || len(ctxResp.Categories) != 2 {
		t.Fatalf("unexpected zeroed context usage: %+v", ctxResp)
	}

	// 3. Seed two turns + turn_usage with modelContextWindow=400000, invalidate cache, and verify updated estimate.
	t1, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thr.ID,
		UserMessage: "First turn",
		Harness:     protocol.HarnessCodex,
		ModelKey:    "gpt-6.2-sol",
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t1: %v", err)
	}
	t2, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thr.ID,
		UserMessage: "Second turn to rewind",
		Harness:     protocol.HarnessCodex,
		ModelKey:    "gpt-6.2-sol",
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("CreateTurn t2: %v", err)
	}
	// The turn's summed counters (many requests, each re-reading the conversation) are far past
	// the window; the estimate follows the latest request's prompt, stored as contextUsedTokens
	// (TON-159), round-tripped through turn_usage and threads.last_usage.
	cw := 400000
	pct, used := 10.0, int64(40000)
	if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
		TurnID:             t2.ID,
		ThreadID:           thr.ID,
		Provider:           "openai",
		ModelKey:           "gpt-6.2-sol",
		InputTokens:        300000,
		OutputTokens:       2000,
		CacheReadTokens:    4000000,
		CacheWriteTokens:   0,
		ContextUsedPercent: &pct,
		ContextUsedTokens:  &used,
		ContextWindow:      &cw,
	}); err != nil {
		t.Fatalf("InsertTurnUsage: %v", err)
	}
	srv.InvalidateThreadContextCache(thr.ID)

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+thr.ID+"/context", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /context after usage failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var ctxResp2 protocol.ThreadContextUsage
	_ = json.Unmarshal(rec.Body.Bytes(), &ctxResp2)
	if ctxResp2.UsedTokens != 40000 || ctxResp2.MaxTokens != 400000 || ctxResp2.Percent != 10 {
		t.Fatalf("unexpected context estimate after usage: %+v", ctxResp2)
	}

	// 4. Reject invalid image attachment on POST /turns -> 400
	badImgBody := `{"message":"check","attachments":[{"id":"1","kind":"image","name":"x.bmp","mimeType":"image/bmp","dataUrl":"data:image/bmp;base64,Qk0="}]}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/threads/"+thr.ID+"/turns", bytes.NewBufferString(badImgBody)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid image mime type, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Rewind to t2 -> removes t2, returns userMessage="Second turn to rewind", keeps t1.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/threads/"+thr.ID+"/turns/"+t2.ID+"/rewind", bytes.NewBufferString(`{"restoreFiles":false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /rewind failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var rwRes protocol.RewindTurnResult
	_ = json.Unmarshal(rec.Body.Bytes(), &rwRes)
	if rwRes.TurnID != t2.ID || rwRes.UserMessage != "Second turn to rewind" || len(rwRes.RemovedTurnIDs) != 1 || rwRes.RemovedTurnIDs[0] != t2.ID {
		t.Fatalf("unexpected rewind result: %+v", rwRes)
	}
	remaining, _ := store.ListTurns(ctx, thr.ID)
	if len(remaining) != 1 || remaining[0].ID != t1.ID {
		t.Fatalf("expected only t1 remaining after rewind, got %+v", remaining)
	}

	// 6. PATCH /api/threads/{id} with title sets title_source='user' and blocks UpdateThreadTitleAuto.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/threads/"+thr.ID, bytes.NewBufferString(`{"title":"Manually Named"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH thread title failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var patched protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.Title != "Manually Named" || patched.TitleSource != "user" {
		t.Fatalf("expected titleSource='user' after PATCH, got %+v", patched)
	}
	if _, applied, err := store.UpdateThreadTitleAuto(ctx, thr.ID, "Should Not Overwrite"); err != nil || applied {
		t.Fatalf("expected UpdateThreadTitleAuto to skip user-renamed thread, applied=%v err=%v", applied, err)
	}

	// 7. ReconcileOrphanedActiveState cleans up awaiting_question thread + running task block.
	orphanThr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Orphan Thread",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusAwaitingQuestion,
	})
	if err != nil {
		t.Fatalf("CreateThread orphan: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), orphanThr.ID) })
	orphanTurn, err := store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: orphanThr.ID, UserMessage: "ask", Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateThreadStatus(ctx, orphanThr.ID, protocol.ThreadStatusAwaitingQuestion); err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpsertBlock(ctx, protocol.ChatBlock{
		ID:       "task-orphan-" + orphanThr.ID,
		ThreadID: orphanThr.ID,
		TurnID:   orphanTurn.ID,
		Kind:     protocol.BlockKindTask,
		Status:   string(protocol.BackgroundTaskRunning),
		Task: &protocol.BackgroundTask{
			ID:       "orphan-" + orphanThr.ID,
			ThreadID: orphanThr.ID,
			Kind:     protocol.BackgroundTaskShell,
			Title:    "Stale shell",
			Status:   protocol.BackgroundTaskRunning,
		},
	})

	stats, err := store.ReconcileOrphanedTurns(ctx, map[string]string{orphanThr.ID: orphanTurn.ID})
	if err != nil {
		t.Fatalf("ReconcileOrphanedTurns failed: %v", err)
	}
	if stats.ThreadsReset < 1 || stats.TasksStopped < 1 {
		t.Fatalf("expected orphaned thread and task reconciled, got %+v", stats)
	}
	afterOrphan, _ := store.GetThread(ctx, orphanThr.ID)
	if afterOrphan.Status != protocol.ThreadStatusIdle {
		t.Fatalf("expected orphan thread reset to idle, got %q", afterOrphan.Status)
	}
	orphanBlocks, _ := store.ListBlocks(ctx, orphanThr.ID)
	sawRestartNote := false
	for _, b := range orphanBlocks {
		if b.Kind == protocol.BlockKindError && b.Code == "server_restarted" {
			sawRestartNote = true
		}
		if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.Status != protocol.BackgroundTaskStopped {
			t.Fatalf("expected orphan task stopped, got %q", b.Task.Status)
		}
	}
	if !sawRestartNote {
		t.Fatalf("expected error note block appended for awaiting_question thread on restart reconcile")
	}
}
