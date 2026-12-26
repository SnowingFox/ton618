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

// TestPlanSendNeverSteersARunningTurn (TON-349 review v2 H2): a POST /turns with planMode=true
// while the thread runs a normal turn waits for a turn of its own (TON-535), never accepted as a
// 202 steer into the running (non-plan) turn. A normal message in the same state still steers.
func TestPlanSendNeverSteersARunningTurn(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		Title: "Plan guard " + uuid.NewString()[:6], TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	runner := &heldTurnRunner{release: make(chan struct{}), started: make(chan string, 4)}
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
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+th.ID+"/turns", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// A normal turn is running.
	if rec := post(`{"message":"Run the migration","planMode":false}`); rec.Code != http.StatusCreated {
		t.Fatalf("first send: %d %s", rec.Code, rec.Body)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn never started")
	}

	// A normal message steers it.
	if rec := post(`{"message":"also check CI"}`); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"steered":true`) {
		t.Fatalf("normal steer: %d %s", rec.Code, rec.Body)
	}
	// A plan request must not be folded into it.
	rec := post(`{"message":"Assess the change","planMode":true}`)
	if body := rec.Body.String(); rec.Code != http.StatusAccepted || strings.Contains(body, `"steered":true`) || !strings.Contains(body, `"planMode":true`) {
		t.Fatalf("plan send into a running normal turn: %d %s (want it queued as a plan)", rec.Code, rec.Body)
	}
	if q := coord.QueuedMessages(ctx, th.ID); len(q) != 1 || q[0].Message != "Assess the change" || !q[0].PlanMode {
		t.Fatalf("waiting = %+v, want the plan", q)
	}
}
