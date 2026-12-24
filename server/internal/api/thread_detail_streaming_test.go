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

// streamingRunner says something and then stays in the turn until released.
type streamingRunner struct{ said, release chan struct{} }

func (*streamingRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }
func (r *streamingRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	go func() {
		cb.OnEvent(protocol.StreamEvent{Type: "tool_call_started", TurnID: req.TurnID, CallID: "c1", ToolName: "Bash"})
		cb.OnEvent(protocol.StreamEvent{Type: "tool_call_completed", TurnID: req.TurnID, CallID: "c1", ToolName: "Bash", Status: "completed"})
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "Three crew "})
		cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: "started."})
		close(r.said)
	}()
	return &heldTurn{release: r.release}, nil
}

// otherGeneration stands for the server process that runs the turn during a hot reload: this one
// only knows which turn is live there.
type otherGeneration struct {
	turn.PeerProxy
	threadID, turnID string
}

func (p otherGeneration) ActiveTurnID(threadID string) string {
	if threadID == p.threadID {
		return p.turnID
	}
	return ""
}
func (otherGeneration) DrainingTurnCount() int { return 1 }

// TON-357 (review M9): the detail holds every word up to the event sequence it claims, also of a
// reply that still streams; a page would take the missing ones as seen. True for a turn of this
// process and for one a draining process still runs, whether or not that one records what it stored.
func TestThreadDetailHoldsTheStreamingReply(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name             string
		draining, legacy bool
	}{{"turn in this process", false, false}, {"turn in a draining process", true, false}, {"turn in an older draining process", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID, Cwd: base, Title: "stream", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
			runner := &streamingRunner{said: make(chan struct{}), release: make(chan struct{})}
			hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
			hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
			reg := harness.NewRegistry(nil)
			reg.Register(runner)
			running := turn.NewCoordinator(store, hub, reg, nil, nil)
			tr, err := running.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"})
			if err != nil {
				t.Fatal(err)
			}
			serving := running
			if tc.draining {
				serving = turn.NewCoordinator(store, hub, reg, nil, nil)
				serving.SetPeerProxy(otherGeneration{threadID: th.ID, turnID: tr.ID})
			}
			router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: serving}).Router()
			read := func() protocol.ThreadDetail {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, "/api/threads/"+th.ID+"?limitTurns=6", nil)
				req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				var d protocol.ThreadDetail
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &d) != nil {
					t.Fatalf("detail: %d %s", rec.Code, rec.Body)
				}
				return d
			}
			select {
			case <-runner.said:
			case <-time.After(10 * time.Second):
				t.Fatal("the runner never spoke")
			}
			if tc.legacy {
				if _, err := store.Pool().Exec(ctx, `UPDATE turns SET blocks_through_seq = NULL WHERE id = $1`, tr.ID); err != nil {
					t.Fatal(err)
				}
			}
			live := read()
			if !live.LiveActive || live.ActiveTurnID != tr.ID {
				t.Fatalf("detail: liveActive=%v activeTurn=%q", live.LiveActive, live.ActiveTurnID)
			}
			text := func(d protocol.ThreadDetail) string {
				var out string
				for _, b := range d.Blocks {
					out += b.Content
				}
				return out
			}
			if text(live) != "Three crew started." {
				t.Fatalf("the live detail at %d holds %q", live.LatestSeq, text(live))
			}
			if missed, err := store.ListEventsAfterSeq(ctx, th.ID, live.LatestSeq, 10); err != nil || len(missed) != 0 {
				t.Fatalf("%d events left to replay, %v", len(missed), err)
			}
			close(runner.release)
			if err := running.WaitThreadIdle(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			if done := read(); text(done) != "Three crew started." || done.LatestSeq <= live.LatestSeq {
				t.Fatalf("the ended detail at %d holds %q", done.LatestSeq, text(done))
			}
		})
	}
}
