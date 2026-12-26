package turn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// How a turn can end while the end of its text waits for the next piece.
func TestWaitingTextIsStoredHoweverTheTurnEnds(t *testing.T) {
	for name, end := range map[string]func(*turn.Coordinator, chan *harness.TurnOutcome){
		"completed": func(_ *turn.Coordinator, out chan *harness.TurnOutcome) { out <- &harness.TurnOutcome{} },
		"failed": func(_ *turn.Coordinator, out chan *harness.TurnOutcome) {
			out <- &harness.TurnOutcome{ErrorMessage: "exit 1"}
		},
		"stopped":       func(c *turn.Coordinator, _ chan *harness.TurnOutcome) { _ = c.CancelTurn(context.Background(), "th") },
		"server update": func(c *turn.Coordinator, _ chan *harness.TurnOutcome) { c.Shutdown(context.Background()) },
	} {
		for text, want := range map[string]string{
			"it ends with ton_tt_0aB1cD2eF3": "it ends with ton_tt_0aB1cD2eF3", // too short for a token
			"it ends with gh":                "it ends with gh",
			"it is " + ownToken:              "it is [hidden token]",
		} {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "local-target", Title: "x", TitleSource: "user", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle}
			started, out := make(chan struct{}), make(chan *harness.TurnOutcome, 1)
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{id: protocol.HarnessClaudeCode, run: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
				for _, piece := range []string{text[:8], text[8:]} {
					cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: req.TurnID, Delta: piece})
				}
				close(started)
				select {
				case o := <-out:
					return o, nil
				case <-ctx.Done():
					return &harness.TurnOutcome{Cancelled: true}, nil
				}
			}})
			c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
			if _, err := c.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "go"}); err != nil {
				t.Fatal(err)
			}
			<-started
			end(c, out)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := c.WaitThreadIdle(ctx, "th"); err != nil {
				t.Fatal(name, err)
			}
			cancel()
			if got := blockOf(t, store, "th", protocol.BlockKindText).Content; withoutStart(got) != want {
				t.Errorf("%s: the chat shows %q, want %q", name, got, want)
			}
			events, _ := store.ListEventsAfterSeq(context.Background(), "th", 0, 100)
			log, ended := "", false
			for _, ev := range events {
				ended = ended || ev.Type == "turn_completed" || ev.Type == "turn_failed" || ev.Type == "turn_cancelled"
				if ev.Type == "text_delta" {
					log += ev.Event.Delta
					if ended {
						t.Errorf("%s: text after the end of the turn", name)
					}
				}
			}
			if withoutStart(log) != want || !ended {
				t.Errorf("%s: the log has %q, want %q; ended: %v", name, log, want, ended)
			}
		}
	}
}

// The database goes away between the pieces of a token, and the turn ends before it is back.
func TestATokenInPiecesWhileTheDatabaseIsAway(t *testing.T) {
	e := newAwayEnv(t)
	e.say(2)
	e.agent.OnEvent(protocol.StreamEvent{Type: "text_delta", Delta: "it is " + ownToken[:20]})
	e.way.Cut()
	e.agent.OnEvent(protocol.StreamEvent{Type: "text_delta", Delta: ownToken[20:40]})
	e.agent.OnEvent(protocol.StreamEvent{Type: "text_delta", Delta: ownToken[40:] + " and it ends with gh"})
	e.finish <- struct{}{}
	time.Sleep(300 * time.Millisecond)
	e.way.Back()
	if tr := e.waitEnded(); tr.Status != protocol.TurnStatusCompleted {
		t.Errorf("the turn is %s", tr.Status)
	}
	const want = "w0 w1 it is [hidden token] and it ends with gh"
	events, err := e.store.ListEventsAfterSeq(context.Background(), e.th.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	log := ""
	for i, rec := range events {
		log += rec.Event.Delta
		if rec.Seq != int64(i+1) {
			t.Errorf("event %d has number %d", i+1, rec.Seq)
		}
	}
	blocks, err := e.store.ListBlocks(context.Background(), e.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	shown := ""
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindText {
			shown += b.Content
		}
	}
	raw, _ := json.Marshal([]any{events, blocks})
	if log != want || shown != want || strings.Contains(string(raw), ownToken[8:20]) {
		t.Errorf("the log has %q, the chat shows %q, want %q", log, shown, want)
	}
	if last := events[len(events)-1].Type; last != "turn_completed" {
		t.Errorf("the last event is %q", last)
	}
}
