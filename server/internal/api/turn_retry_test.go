package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// POST /turns/{id}/retry (TON-535): a page may ask for it by itself, so it never stops or removes what came after the turn.
func TestRetryLastTurn(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	runner := &heldTurnRunner{release: make(chan struct{}), started: make(chan string, 8)}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	t.Cleanup(func() {
		close(runner.release)
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord}).Router()
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	failed := func() (string, protocol.TurnRecord) {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
			Title: "Retry " + uuid.NewString()[:6], TitleSource: "user", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "Fix the upload", PlanMode: true, Status: protocol.TurnStatusFailed, ErrorCode: "bypass_permissions_disabled"})
		if err != nil {
			t.Fatal(err)
		}
		return "/api/threads/" + th.ID, tr
	}

	path, old := failed()
	rec := post(path+"/turns/"+old.ID+"/retry", "")
	turns, _ := store.ListTurns(ctx, old.ThreadID)
	if rec.Code != http.StatusCreated || len(turns) != 1 || turns[0].ID == old.ID || turns[0].UserMessage != "Fix the upload" || !turns[0].PlanMode || turns[0].TurnIndex != old.TurnIndex {
		t.Fatalf("retry: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}
	<-runner.started
	// The page asks once more, as after an answer that got lost.
	if rec := post(path+"/turns/"+old.ID+"/retry", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("a second retry: %d %s", rec.Code, rec.Body)
	}

	// Another tab has sent something, which runs now.
	path, old = failed()
	if rec := post(path+"/turns", `{"message":"New work"}`); rec.Code != http.StatusCreated {
		t.Fatalf("send: %d %s", rec.Code, rec.Body)
	}
	<-runner.started
	rec = post(path+"/turns/"+old.ID+"/retry", "")
	turns, _ = store.ListTurns(ctx, old.ThreadID)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_last_turn") || len(turns) != 2 || turns[1].UserMessage != "New work" || turns[1].Status != protocol.TurnStatusRunning || !coord.IsTurnActive(old.ThreadID) {
		t.Fatalf("retry behind new work: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}

	// The agent has worked in it. A page that asks by itself leaves that, a person's Retry doesn't, and it brings its settings.
	path, old = failed()
	if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{ID: "said-" + old.ID, ThreadID: old.ThreadID, TurnID: old.ID, Kind: protocol.BlockKindText, Seq: 2, Content: "I start"}); err != nil {
		t.Fatal(err)
	}
	if rec := post(path+"/turns/"+old.ID+"/retry", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "turn_has_more") {
		t.Fatalf("retry by itself behind work: %d %s", rec.Code, rec.Body)
	}
	rec = post(path+"/turns/"+old.ID+"/retry", `{"dropWork":true,"modelKey":"claude-sonnet-5-6","effort":"low"}`)
	turns, _ = store.ListTurns(ctx, old.ThreadID)
	if rec.Code != http.StatusCreated || len(turns) != 1 || turns[0].ID == old.ID || turns[0].ModelKey != "claude-sonnet-5-6" || turns[0].Effort != "low" || !turns[0].PlanMode {
		t.Fatalf("a person's retry: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}
	<-runner.started

	// While new turns are held nothing is removed either.
	path, old = failed()
	if _, err := store.StartTurnHold(ctx, "u-op", 5); err != nil {
		t.Fatal(err)
	}
	rec = post(path+"/turns/"+old.ID+"/retry", "")
	if _, err := store.EndTurnHold(ctx, "u-op"); err != nil {
		t.Fatal(err)
	}
	if turns, _ = store.ListTurns(ctx, old.ThreadID); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "turns_held") || len(turns) != 1 || turns[0].ID != old.ID {
		t.Fatalf("retry while held: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}

	// The same after that work is done.
	path, old = failed()
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: old.ThreadID, UserMessage: "New work", Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	rec = post(path+"/turns/"+old.ID+"/retry", "")
	turns, _ = store.ListTurns(ctx, old.ThreadID)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_last_turn") || len(turns) != 2 || coord.IsTurnActive(old.ThreadID) {
		t.Fatalf("retry behind finished work: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}
	// The Retry of an older page is an edit with the same message.
	rec = post(path+"/turns/"+old.ID+"/edit", `{"message":"Fix the upload","planMode":true}`)
	turns, _ = store.ListTurns(ctx, old.ThreadID)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_last_turn") || len(turns) != 2 {
		t.Fatalf("an older page behind finished work: %d %s, turns %+v", rec.Code, rec.Body, turns)
	}
}
