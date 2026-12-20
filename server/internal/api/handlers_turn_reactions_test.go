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
