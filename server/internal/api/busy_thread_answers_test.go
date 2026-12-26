package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// execRunner runs turns that take no messages, like codex exec, until release is closed.
type execRunner struct{ heldTurnRunner }

func (r *execRunner) StartTurn(ctx context.Context, tgt target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	active, err := r.heldTurnRunner.StartTurn(ctx, tgt, req, cb)
	return struct{ harness.ActiveTurn }{active}, err
}

// TON-381: the app, `ton threads tell` and a steer all get "queued" from a thread whose turn takes no
// messages, never a 409, and the messages wait in the order they came.
func TestBusyThreadAnswersQueued(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	thread := func(title string, captain protocol.Thread) protocol.Thread {
		th, err := store.CreateThread(ctx, protocol.Thread{IsCaptain: captain.ID == "", CaptainID: captain.ID, WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
			Title: title, TitleSource: "user", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	other := thread("captain", protocol.Thread{})
	busy := thread("busy", other)

	runner := &execRunner{heldTurnRunner{release: make(chan struct{}), started: make(chan string, 8)}}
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
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord,
		Auth: fakeResolver{tokens: map[string]auth.Principal{
			"ton_tt_other": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: other.ID, TurnID: "tu"},
		}}}).Router()
	post := func(agent bool, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+busy.ID+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		if agent {
			req.Header.Set("Authorization", "Bearer ton_tt_other")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := post(false, "/steer", `{"text":"too early"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no_active_turn") {
		t.Fatalf("steer an idle thread: %d %s", rec.Code, rec.Body)
	}
	if rec := post(false, "/turns", `{"message":"go"}`); rec.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	for _, tc := range []struct {
		agent      bool
		path, body string
	}{
		{false, "/turns", `{"message":"from the app"}`},
		{true, "/messages", `{"message":"from an agent"}`},
		{false, "/steer", `{"text":"a steer"}`},
	} {
		rec := post(tc.agent, tc.path, tc.body)
		var out struct {
			Queued *protocol.QueuedMessage `json:"queued"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != http.StatusAccepted || out.Queued == nil || out.Queued.ID == "" || out.Queued.Held {
			t.Errorf("%s: %d %s, want 202 queued", tc.path, rec.Code, rec.Body)
		}
	}
	waiting := coord.QueuedMessages(ctx, busy.ID)
	if len(waiting) != 3 || waiting[0].Message != "from the app" || !strings.HasSuffix(waiting[1].Message, "from an agent") || waiting[2].Message != "a steer" {
		t.Fatalf("waiting = %+v", waiting)
	}
	if src := waiting[1].Source; src == nil || src.ThreadID != other.ID {
		t.Fatalf("the agent's message has source %+v", src)
	}
	if rec := post(false, "/turns", `{"message":"plan it","planMode":true}`); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"planMode":true`) {
		t.Fatalf("plan: %d %s, want it queued as a plan", rec.Code, rec.Body)
	}
}
