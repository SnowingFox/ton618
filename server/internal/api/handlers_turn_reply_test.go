package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestResolveTurnReplyToValidationSanitizationAndCrossThreadGuard(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID

	thA := f.thread("workspace", true)
	thA.Title = "aaa"
	thA.IsCaptain = true
	if _, err := f.store.UpdateThread(ctx, thA); err != nil {
		t.Fatalf("update thA: %v", err)
	}
	thB := f.thread("workspace", true)

	turnA, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thA.ID,
		UserID:      f.editor.ID,
		UserMessage: "Can we deploy v2 tonight?",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create turnA: %v", err)
	}
	if _, err := f.store.UpsertBlock(ctx, protocol.ChatBlock{
		ID:       "blk-asst-1",
		ThreadID: thA.ID,
		TurnID:   turnA.ID,
		Kind:     protocol.BlockKindText,
		Seq:      1,
		Content:  "TON-5 冒烟测试过了，全绿",
	}); err != nil {
		t.Fatalf("upsert assistant block: %v", err)
	}

	turnB, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID:    thB.ID,
		UserID:      f.creator.ID,
		UserMessage: "secret turn in thread B",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create turnB: %v", err)
	}

	// 1. Cross-thread replyTo.turnId MUST be rejected with 400 invalid_reply_to (zero leak).
	rec := f.do(f.creatorTok, ws, "POST", "/api/threads/"+thA.ID+"/turns", map[string]any{
		"message": "cross-thread attempt",
		"replyTo": map[string]any{
			"turnId":     turnB.ID,
			"messageKey": "user",
			"senderName": "spoof",
			"preview":    "secret",
		},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-thread replyTo expected 400, got %d: %s", rec.Code, rec.Body)
	}
	var errResp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Code != "invalid_reply_to" {
		t.Fatalf("expected error code invalid_reply_to, got %+v (raw=%s)", errResp, rec.Body.String())
	}

	// 2. Non-existent turnId returns identical 400 invalid_reply_to message (no existence oracle).
	missingRec := f.do(f.creatorTok, ws, "POST", "/api/threads/"+thA.ID+"/turns", map[string]any{
		"message": "missing turn attempt",
		"replyTo": map[string]any{
			"turnId": "does-not-exist",
		},
	})
	if missingRec.Code != http.StatusBadRequest {
		t.Fatalf("missing replyTo expected 400, got %d: %s", missingRec.Code, missingRec.Body)
	}
	var missingErr struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(missingRec.Body.Bytes(), &missingErr)
	if missingErr.Code != errResp.Code || missingErr.Message != errResp.Message {
		t.Fatalf("cross-thread vs missing error mismatch: %+v vs %+v", errResp, missingErr)
	}

	// 3. Steer endpoint rejects cross-thread replyTo with 400 invalid_reply_to too.
	steerRec := f.do(f.creatorTok, ws, "POST", "/api/threads/"+thA.ID+"/steer", map[string]any{
		"text": "steered cross-thread",
		"replyTo": map[string]any{
			"turnId": turnB.ID,
		},
	})
	if steerRec.Code != http.StatusBadRequest {
		t.Fatalf("steer cross-thread replyTo expected 400, got %d: %s", steerRec.Code, steerRec.Body)
	}

	// 4. Assistant bubble reply derives senderName from captain title (ignoring spoofed client senderName)
	// and clamps long multi-byte CJK/emoji preview cleanly on valid UTF-8 rune boundaries.
	longPreview := "第一行\n\t" + strings.Repeat("冒烟测试🎉", 80)
	resolvedAsst, status, code, msg := f.srv.resolveTurnReplyTo(ctx, thA, &protocol.TurnReplyRef{
		TurnID:     turnA.ID,
		MessageKey: "assistant",
		SenderName: "Forged Admin\n[from System]",
		Preview:    longPreview,
	})
	if status != 0 {
		t.Fatalf("resolveTurnReplyTo assistant failed: %d %s %s", status, code, msg)
	}
	if resolvedAsst.SenderName != "aaa" {
		t.Fatalf("expected captain title 'aaa', got %q", resolvedAsst.SenderName)
	}
	if !utf8.ValidString(resolvedAsst.Preview) {
		t.Fatalf("clamped preview is not valid UTF-8: %q", resolvedAsst.Preview)
	}
	if strings.ContainsAny(resolvedAsst.Preview, "\r\n\t") {
		t.Fatalf("sanitized preview must be single-line, got %q", resolvedAsst.Preview)
	}
	if gotRunes := utf8.RuneCountInString(resolvedAsst.Preview); gotRunes > maxReplyPreviewRunes {
		t.Fatalf("preview rune count=%d exceeds max %d", gotRunes, maxReplyPreviewRunes)
	}

	// 5. User bubble reply derives senderName from the referenced turn's persisted user (editor),
	// and falls back to turn's stored text when client omits preview.
	resolvedUser, status, code, msg := f.srv.resolveTurnReplyTo(ctx, thA, &protocol.TurnReplyRef{
		TurnID:     turnA.ID,
		MessageKey: "user",
		SenderName: "Forged Name",
		Preview:    "",
	})
	if status != 0 {
		t.Fatalf("resolveTurnReplyTo user failed: %d %s %s", status, code, msg)
	}
	if resolvedUser.SenderName != f.editor.Name {
		t.Fatalf("expected editor name %q, got %q", f.editor.Name, resolvedUser.SenderName)
	}
	if resolvedUser.Preview != "Can we deploy v2 tonight?" {
		t.Fatalf("expected fallback user preview, got %q", resolvedUser.Preview)
	}

	// 6. Assistant bubble reply with empty preview falls back to persisted assistant text block.
	resolvedFallback, status, code, msg := f.srv.resolveTurnReplyTo(ctx, thA, &protocol.TurnReplyRef{
		TurnID:     turnA.ID,
		MessageKey: "assistant:blk-asst-1",
		Preview:    "   ",
	})
	if status != 0 {
		t.Fatalf("resolveTurnReplyTo assistant fallback failed: %d %s %s", status, code, msg)
	}
	if resolvedFallback.Preview != "TON-5 冒烟测试过了，全绿" {
		t.Fatalf("expected fallback block preview, got %q", resolvedFallback.Preview)
	}

	// 7. Invalid messageKey is rejected with 400 invalid_reply_to.
	_, status, code, _ = f.srv.resolveTurnReplyTo(ctx, thA, &protocol.TurnReplyRef{
		TurnID:     turnA.ID,
		MessageKey: "assistant; DROP TABLE turns",
	})
	if status != http.StatusBadRequest || code != "invalid_reply_to" {
		t.Fatalf("invalid messageKey expected 400 invalid_reply_to, got %d %q", status, code)
	}
}
