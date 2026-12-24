package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// waitingRunner is told to wait by its provider, and then says a word when asked to.
type waitingRunner struct{ said, speak, spoke, release chan struct{} }

func (*waitingRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r *waitingRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	go func() {
		cb.OnEvent(harness.RetryingEvent(req.TurnID, "rate_limit", 429, 20*time.Minute))
		close(r.said)
		<-r.speak
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Hello"})
		close(r.spoke)
	}()
	return &heldTurn{release: r.release}, nil
}

// TON-459: a page that is opened during the wait shows it too, and not after it.
func TestThreadDetailKeepsTheProvidersWait(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID, Cwd: base, Title: "wait", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	runner := &waitingRunner{make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	if _, err := coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord}).Router()
	read := func() *protocol.TurnRetry {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/threads/"+th.ID, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var d protocol.ThreadDetail
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &d) != nil || len(d.Turns) != 1 {
			t.Fatalf("detail: %d %s", rec.Code, rec.Body)
		}
		return d.Turns[0].Retrying
	}
	wait := func(what string, ch chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal(what)
		}
	}
	wait("the runner never waited", runner.said)
	r := read()
	if r == nil || r.RetryAfterMS == nil || *r.RetryAfterMS != 1_200_000 || r.Message != "Rate limited by the model provider" {
		t.Fatalf("during the wait: %+v", r)
	}
	if at, err := time.Parse(time.RFC3339Nano, r.RetryAt); err != nil || time.Until(at) < 19*time.Minute {
		t.Fatalf("until %q", r.RetryAt)
	}
	close(runner.speak)
	wait("the runner never spoke", runner.spoke)
	if r := read(); r != nil {
		t.Fatalf("after the first word: %+v", r)
	}
	close(runner.release)
	if err := coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if r := read(); r != nil {
		t.Fatalf("after the end: %+v", r)
	}
}
