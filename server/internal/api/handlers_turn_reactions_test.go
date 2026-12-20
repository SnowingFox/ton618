package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestTurnReactionsPerMessageAndTeammateNames(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID
	th := f.thread("workspace", true)
	tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    th.ID,
		UserMessage: "Can we ship this today?",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}

	// 1. Creator reacts 👍 on the human bubble ("user") and 🎉 on the assistant bubble ("assistant") of the SAME turn.
	path := "/api/threads/" + th.ID + "/turns/" + tr.ID + "/reactions"
	if rec := f.do(f.creatorTok, ws, "PUT", path, map[string]any{"emoji": "👍", "messageKey": "user", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("react user bubble: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "PUT", path, map[string]any{"emoji": "🎉", "messageKey": "assistant", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("react assistant bubble: %d %s", rec.Code, rec.Body)
	}

	// 2. Teammate (editor) ALSO reacts 👍 on the human bubble and ❤️ on the assistant bubble.
	if rec := f.do(f.editorTok, ws, "PUT", path, map[string]any{"emoji": "👍", "messageKey": "user", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("editor react user bubble: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.editorTok, ws, "PUT", path, map[string]any{"emoji": "❤️", "messageKey": "assistant", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("editor react assistant bubble: %d %s", rec.Code, rec.Body)
	}

	// 3. Listing all reactions for the turn returns all 4 without collision and includes real teammate userNames.
	rec := f.do(f.creatorTok, ws, "GET", path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list reactions: %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Reactions []db.TurnReaction `json:"reactions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Reactions) != 4 {
		t.Fatalf("expected 4 distinct (messageKey, userId, emoji) reactions, got %d: %+v", len(got.Reactions), got.Reactions)
	}
	userKeyCount := 0
	assistantKeyCount := 0
	for _, r := range got.Reactions {
		if r.UserName == "" {
			t.Fatalf("expected populated userName on reaction: %+v", r)
		}
		if r.MessageKey == "user" {
			userKeyCount++
		}
		if r.MessageKey == "assistant" {
			assistantKeyCount++
		}
	}
	if userKeyCount != 2 || assistantKeyCount != 2 {
		t.Fatalf("expected 2 user + 2 assistant reactions, got user=%d assistant=%d", userKeyCount, assistantKeyCount)
	}

	// 4. Toggling creator's 👍 on "user" removes ONLY that reaction and leaves assistant's 🎉 + editor's 👍 intact.
	if rec := f.do(f.creatorTok, ws, "PUT", path, map[string]any{"emoji": "👍", "messageKey": "user", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("toggle off user reaction: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, ws, "GET", path+"?messageKey=user", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list filtered reactions: %d %s", rec.Code, rec.Body)
	}
	got.Reactions = nil
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if len(got.Reactions) != 1 || got.Reactions[0].UserID != f.editor.ID || got.Reactions[0].Emoji != "👍" {
		t.Fatalf("expected only editor's 👍 left on user bubble, got %+v", got.Reactions)
	}
}

func TestThreadDetailAndHistoryIncludeBatchedReactionsForChatThreads(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID

	chatThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		TargetID:        "tgt-" + ws,
		Title:           "Workstream Reactions Batch",
		Harness:         protocol.HarnessClaudeCode,
		IsCaptain:       true,
		CaptainKind:     protocol.CaptainKindWorkstream,
		Visibility:      "workspace",
		EditorUserIDs:   []string{f.editor.ID},
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatalf("create workstream thread: %v", err)
	}
	t1, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: chatThread.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "turn 1", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create t1: %v", err)
	}
	t2, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: chatThread.ID, UserID: f.editor.ID, TurnIndex: 2,
		UserMessage: "turn 2", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create t2: %v", err)
	}
	t3, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: chatThread.ID, UserID: f.creator.ID, TurnIndex: 3,
		UserMessage: "turn 3", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create t3: %v", err)
	}

	if _, err := f.store.ToggleTurnReaction(ctx, chatThread.ID, t1.ID, "user", f.creator.ID, "👍"); err != nil {
		t.Fatalf("react t1: %v", err)
	}
	if _, err := f.store.ToggleTurnReaction(ctx, chatThread.ID, t3.ID, "assistant", f.editor.ID, "🎉"); err != nil {
		t.Fatalf("react t3: %v", err)
	}

	// Tail window (limitTurns=2) returns [t2, t3] and ONLY t3's reaction.
	rec := f.do(f.creatorTok, ws, "GET", "/api/threads/"+chatThread.ID+"?limitTurns=2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get thread detail: %d %s", rec.Code, rec.Body)
	}
	var detail protocol.ThreadDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if len(detail.Turns) != 2 || detail.Turns[0].ID != t2.ID || detail.Turns[1].ID != t3.ID {
		t.Fatalf("unexpected tail turns: %+v", detail.Turns)
	}
	if len(detail.Reactions) != 1 || detail.Reactions[0].TurnID != t3.ID || detail.Reactions[0].Emoji != "🎉" || detail.Reactions[0].MessageKey != "assistant" {
		t.Fatalf("expected batched reaction for t3 in ThreadDetail, got %+v", detail.Reactions)
	}

	// History page beforeTurnIndex=2 returns [t1] and t1's reaction.
	rec = f.do(f.creatorTok, ws, "GET", "/api/threads/"+chatThread.ID+"/history?beforeTurnIndex=2&limit=2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get thread history: %d %s", rec.Code, rec.Body)
	}
	var page protocol.ThreadHistoryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode history page: %v", err)
	}
	if len(page.Turns) != 1 || page.Turns[0].ID != t1.ID {
		t.Fatalf("unexpected history turns: %+v", page.Turns)
	}
	if len(page.Reactions) != 1 || page.Reactions[0].TurnID != t1.ID || page.Reactions[0].Emoji != "👍" || page.Reactions[0].MessageKey != "user" {
		t.Fatalf("expected batched reaction for t1 in ThreadHistoryPage, got %+v", page.Reactions)
	}

	// Regular non-chat threads do not pay for reaction queries in ThreadDetail.
	plain := f.thread("workspace", true)
	pt, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: plain.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "plain", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create plain turn: %v", err)
	}
	if _, err := f.store.ToggleTurnReaction(ctx, plain.ID, pt.ID, "assistant", f.creator.ID, "✅"); err != nil {
		t.Fatalf("react plain turn: %v", err)
	}
	rec = f.do(f.creatorTok, ws, "GET", "/api/threads/"+plain.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get plain thread: %d %s", rec.Code, rec.Body)
	}
	var plainDetail protocol.ThreadDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &plainDetail); err != nil {
		t.Fatalf("decode plain detail: %v", err)
	}
	if len(plainDetail.Reactions) != 0 {
		t.Fatalf("expected non-chat ThreadDetail to omit reactions, got %+v", plainDetail.Reactions)
	}
}
