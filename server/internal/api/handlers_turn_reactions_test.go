package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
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

	// Personal captains (TON-314) are unified with workstreams and include batched reactions & senders.
	personalCaptain := f.thread("workspace", true)
	pct, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: personalCaptain.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "captain ping", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create personal captain turn: %v", err)
	}
	if _, err := f.store.ToggleTurnReaction(ctx, personalCaptain.ID, pct.ID, "assistant", f.creator.ID, "✅"); err != nil {
		t.Fatalf("react personal captain turn: %v", err)
	}
	rec = f.do(f.creatorTok, ws, "GET", "/api/threads/"+personalCaptain.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get personal captain thread: %d %s", rec.Code, rec.Body)
	}
	var captainDetail protocol.ThreadDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &captainDetail); err != nil {
		t.Fatalf("decode personal captain detail: %v", err)
	}
	if len(captainDetail.Reactions) != 1 || captainDetail.Reactions[0].Emoji != "✅" {
		t.Fatalf("expected personal captain ThreadDetail to include batched reactions, got %+v", captainDetail.Reactions)
	}
	if len(captainDetail.Turns) != 1 || captainDetail.Turns[0].SenderUserID != f.creator.ID {
		t.Fatalf("expected personal captain ThreadDetail to populate senderUserId, got %+v", captainDetail.Turns)
	}

	// Regular non-captain threads do not pay for reaction queries in ThreadDetail.
	plain := f.thread("workspace", false)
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

func TestCaptainTurnTokenAndLocalActingThreadReactions(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	ws := f.teamWS.ID

	captain, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		TargetID:        "tgt-" + ws,
		Title:           "aaa",
		Harness:         protocol.HarnessClaudeCode,
		IsCaptain:       true,
		Visibility:      "private",
		EditorUserIDs:   []string{f.editor.ID},
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatalf("create captain: %v", err)
	}
	otherCaptain, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		TargetID:        "tgt-" + ws,
		Title:           "bbb",
		Harness:         protocol.HarnessClaudeCode,
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatalf("create other captain: %v", err)
	}
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		TargetID:        "tgt-" + ws,
		Title:           "crew-1",
		Harness:         protocol.HarnessClaudeCode,
		CaptainID:       captain.ID,
		Visibility:      "workspace",
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatalf("create crew: %v", err)
	}

	capTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: captain.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "cool", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning,
	})
	if err != nil {
		t.Fatalf("create captain turn: %v", err)
	}
	otherTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: otherCaptain.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "hi", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
	})
	if err != nil {
		t.Fatalf("create other turn: %v", err)
	}
	crewTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: crew.ID, UserID: f.creator.ID, TurnIndex: 1,
		UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning,
	})
	if err != nil {
		t.Fatalf("create crew turn: %v", err)
	}

	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, capTurn.ID, "", "", 0)
	if err != nil {
		t.Fatalf("issue captain turn token: %v", err)
	}
	crewTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, crew.ID, crewTurn.ID, "", "", 0)
	if err != nil {
		t.Fatalf("issue crew turn token: %v", err)
	}

	// Connect real /ws/events clients for the thread owner and a non-member viewer (private thread
	// scoping) so we verify the live turn.reaction broadcast is delivered only to the thread audience.
	ts := httptest.NewServer(f.router)
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/events?workspaceId=" + ws
	dialWS := func(tok string) *websocket.Conn {
		t.Helper()
		conn, _, dialErr := websocket.DefaultDialer.Dial(wsURL, http.Header{
			"Authorization": []string{"Bearer " + tok},
			WorkspaceHeader: []string{ws},
		})
		if dialErr != nil {
			t.Fatalf("dial /ws/events: %v", dialErr)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	ownerWS := dialWS(f.creatorTok)
	viewerWS := dialWS(f.viewerTok)

	// 1. Captain turn token reacts 👍 on its own thread's user bubble (idempotent set).
	capPath := "/api/threads/" + captain.ID + "/turns/" + capTurn.ID + "/reactions"
	rec := f.do(capTok, ws, http.MethodPut, capPath, map[string]any{"emoji": "👍", "messageKey": "user"})
	if rec.Code != http.StatusOK {
		t.Fatalf("captain turn token react: %d %s", rec.Code, rec.Body)
	}
	var got struct {
		Reactions    []db.TurnReaction `json:"reactions"`
		ViewerEmoji  string            `json:"viewerEmoji"`
		ViewerEmojis []string          `json:"viewerEmojis"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(got.Reactions) != 1 || got.Reactions[0].ActorKind != protocol.ReactionActorBot ||
		got.Reactions[0].BotID != captain.ID || got.Reactions[0].UserID != "" ||
		got.Reactions[0].UserName != "aaa" || got.Reactions[0].Emoji != "👍" ||
		got.ViewerEmoji != "👍" {
		t.Fatalf("unexpected bot reaction response: %+v", got)
	}

	// Owner receives the scoped turn.reaction frame; non-member viewer does not.
	_ = ownerWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	var wsEv protocol.WorkspaceEvent
	if err := ownerWS.ReadJSON(&wsEv); err != nil {
		t.Fatalf("read owner turn.reaction event: %v", err)
	}
	reactionMap, _ := wsEv.Reaction.(map[string]any)
	if wsEv.Type != "turn.reaction" || wsEv.ThreadID != captain.ID || wsEv.TurnID != capTurn.ID ||
		reactionMap["actorKind"] != protocol.ReactionActorBot || reactionMap["botId"] != captain.ID ||
		reactionMap["emoji"] != "👍" || reactionMap["messageKey"] != "user" {
		t.Fatalf("unexpected turn.reaction broadcast: %+v", wsEv)
	}
	_ = viewerWS.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
	var leaked protocol.WorkspaceEvent
	if err := viewerWS.ReadJSON(&leaked); err == nil {
		t.Fatalf("private thread turn.reaction leaked to non-member viewer: %+v", leaked)
	}

	// 2. Captain turn token can also address its own thread by code (TH-n) and normalize bare ❤ -> ❤️.
	if captain.Code != "" {
		codePath := "/api/threads/" + captain.Code + "/turns/" + capTurn.ID + "/reactions"
		rec = f.do(capTok, ws, http.MethodPut, codePath, map[string]any{"emoji": "\u2764", "messageKey": "user", "toggle": true})
		if rec.Code != http.StatusOK {
			t.Fatalf("captain react via thread code %s: %d %s", captain.Code, rec.Code, rec.Body)
		}
		got = struct {
			Reactions    []db.TurnReaction `json:"reactions"`
			ViewerEmoji  string            `json:"viewerEmoji"`
			ViewerEmojis []string          `json:"viewerEmojis"`
		}{}
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if len(got.Reactions) != 2 {
			t.Fatalf("expected 👍 and ❤️ bot reactions, got %+v", got.Reactions)
		}
	}

	// 3. Human owner reacts 👍 on the same bubble without colliding with captain's 👍.
	if rec := f.do(f.creatorTok, ws, http.MethodPut, capPath, map[string]any{"emoji": "👍", "messageKey": "user", "toggle": true}); rec.Code != http.StatusOK {
		t.Fatalf("human react alongside bot: %d %s", rec.Code, rec.Body)
	}

	// 4. Strictly scoped: captain cannot react on another captain or its own crew; crew cannot react anywhere.
	for _, tc := range []struct {
		name, tok, path string
	}{
		{"captain on other captain", capTok, "/api/threads/" + otherCaptain.ID + "/turns/" + otherTurn.ID + "/reactions"},
		{"captain on crew thread", capTok, "/api/threads/" + crew.ID + "/turns/" + crewTurn.ID + "/reactions"},
		{"crew on own thread", crewTok, "/api/threads/" + crew.ID + "/turns/" + crewTurn.ID + "/reactions"},
		{"crew on captain thread", crewTok, capPath},
	} {
		rec := f.do(tc.tok, ws, http.MethodPut, tc.path, map[string]any{"emoji": "👍", "messageKey": "user"})
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: got %d (%s), want 403", tc.name, rec.Code, rec.Body)
		}
	}

	// 5. Local-mode / acting-thread header: captain's own ActingThreadHeader attributes as bot,
	// while a crew ActingThreadHeader is rejected (403).
	doWithActing := func(tok, actingID, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(http.MethodPut, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set(WorkspaceHeader, ws)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(ActingThreadHeader, actingID)
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec
	}
	if rec := doWithActing(f.creatorTok, captain.ID, capPath, map[string]any{"emoji": "🎉", "messageKey": "user"}); rec.Code != http.StatusOK {
		t.Fatalf("acting captain react: %d %s", rec.Code, rec.Body)
	} else {
		var res struct {
			Reactions   []db.TurnReaction `json:"reactions"`
			ViewerEmoji string            `json:"viewerEmoji"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		if res.ViewerEmoji != "🎉" {
			t.Fatalf("expected bot viewerEmoji 🎉, got %+v", res)
		}
		// Human's 👍 is untouched while bot's reactions were replaced with 🎉.
		var humanThumbs, botParty int
		for _, r := range res.Reactions {
			if r.ActorKind == protocol.ReactionActorUser && r.UserID == f.creator.ID && r.Emoji == "👍" {
				humanThumbs++
			}
			if r.ActorKind == protocol.ReactionActorBot && r.BotID == captain.ID && r.Emoji == "🎉" {
				botParty++
			}
		}
		if humanThumbs != 1 || botParty != 1 || len(res.Reactions) != 2 {
			t.Fatalf("expected 1 human 👍 + 1 bot 🎉, got %+v", res.Reactions)
		}
	}
	if rec := doWithActing(f.creatorTok, crew.ID, capPath, map[string]any{"emoji": "👀", "messageKey": "user"}); rec.Code != http.StatusForbidden {
		t.Fatalf("acting crew on captain thread: got %d (%s), want 403", rec.Code, rec.Body)
	}

	// 6. Local owner principal with captain's ActingThreadHeader (simulating local auth mode CLI).
	var localBuf bytes.Buffer
	_ = json.NewEncoder(&localBuf).Encode(map[string]any{"emoji": "✅", "messageKey": "user"})
	localReq := httptest.NewRequest(http.MethodPut, capPath, &localBuf)
	localReq.Header.Set("Content-Type", "application/json")
	localReq.Header.Set(ActingThreadHeader, captain.ID)
	localReq = localReq.WithContext(auth.WithPrincipal(localReq.Context(), auth.Principal{
		Kind:        auth.PrincipalLocalOwner,
		WorkspaceID: ws,
		UserID:      f.creator.ID,
		Role:        auth.RoleOwner,
	}))
	localRec := httptest.NewRecorder()
	f.router.ServeHTTP(localRec, localReq)
	if localRec.Code != http.StatusOK {
		t.Fatalf("local-owner acting captain react: %d %s", localRec.Code, localRec.Body)
	}
	var localRes struct {
		Reactions   []db.TurnReaction `json:"reactions"`
		ViewerEmoji string            `json:"viewerEmoji"`
	}
	_ = json.Unmarshal(localRec.Body.Bytes(), &localRes)
	if localRes.ViewerEmoji != "✅" {
		t.Fatalf("expected local-owner acting bot viewerEmoji ✅, got %+v", localRes)
	}
}
