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

// TON-357 (review M9): while a reply streams, the detail never claims an event sequence whose text
// it lacks; a page would take it as seen and lose the reply. True for a turn of this process and
// for one a draining older process still runs.
func TestThreadDetailSeqStopsBeforeUnstoredText(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		draining bool
	}{{"turn in this process", false}, {"turn in a draining process", true}} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base, Title: "stream", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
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
			live := read()
			if !live.LiveActive || live.ActiveTurnID != tr.ID {
				t.Fatalf("detail: liveActive=%v activeTurn=%q", live.LiveActive, live.ActiveTurnID)
			}
			for _, b := range live.Blocks {
				if b.Kind == protocol.BlockKindText {
					t.Fatal("streaming text is stored right away now: this test no longer covers anything")
				}
			}
			close(runner.release)
			if err := running.WaitThreadIdle(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			done := read()
			var text protocol.ChatBlock
			for _, b := range done.Blocks {
				if b.Kind == protocol.BlockKindText {
					text = b
				}
			}
			if text.Content != "Three crew started." || live.LatestSeq != text.Seq-1 {
				t.Fatalf("live latestSeq = %d, want %d (just before the unstored text %q)", live.LatestSeq, text.Seq-1, text.Content)
			}
			if done.LatestSeq <= text.Seq {
				t.Fatalf("ended latestSeq = %d, want past the text at %d", done.LatestSeq, text.Seq)
			}
		})
	}
}
