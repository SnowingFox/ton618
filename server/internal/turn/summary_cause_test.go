package turn_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// sideCallIssuer keeps the cause of every token for a model call beside a turn.
type sideCallIssuer struct {
	recordingIssuer
	got chan protocol.Cause
}

func (i *sideCallIssuer) IssueTurnTokenForUser(ctx context.Context, _, _, _, turnID, _, _ string, _ time.Duration) (string, error) {
	if turnID == "" {
		i.got <- auth.CauseOf(ctx)
	}
	return "stand-in", nil
}

// A summary that a turn needs has the turn's cause of that moment (TON-528), not the one it started with: at its start, when
// the agent finds its session gone, and when the turn runs again without that session. The second message joins the turn while
// it prepares its folder.
func TestASummaryHasTheCauseItsTurnHasNow(t *testing.T) {
	alice := func(via protocol.SignIn, directly bool) protocol.Cause {
		return protocol.Cause{By: "alice", Via: via, Directly: directly}
	}
	for name, session := range map[string]string{"a new session": "", "the agent finds its session gone": "asks", "the turn runs again": "fails"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, thr := context.Background(), "thr-"+uuid.NewString()
				store := causeMemStore{&slowStartStore{queueMemStore: &queueMemStore{memStore: newMemStore()}}}
				store.projects["proj"] = protocol.Project{ID: "proj", Cwd: "/repo"}
				store.threads[thr] = protocol.Thread{ID: thr, WorkspaceID: "default", Title: "t", TitleSource: "user", TargetID: "local-target", ProjectID: "proj", Branch: "feat", HarnessSessionID: session,
					MessageCount: 62, Harness: protocol.HarnessClaudeCode, RouteID: "official", ModelKey: "official/auto/claude-sonnet-5-5", Status: protocol.ThreadStatusIdle}
				for i := 1; i <= 62; i++ { // too long to carry over as it is
					id := fmt.Sprint(thr, i)
					store.turns[id] = protocol.TurnRecord{ID: id, ThreadID: thr, TurnIndex: i, UserID: "alice", Status: protocol.TurnStatusCompleted, UserMessage: strings.Repeat("example ", 1501)}
				}
				var starts, summaries atomic.Int32
				reg := harness.NewRegistry(nil)
				defer reg.Pool().CloseAll()
				reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
					first := starts.Add(1) == 1
					out := &harness.TurnOutcome{}
					if session == "asks" {
						_ = req.ResumeFallback()
					} else if session == "fails" && first {
						out.ErrorMessage = "No conversation found with session ID: fails"
					}
					ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{}), out: out}
					close(ft.done)
					return ft
				}})
				c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &slowWorktreeTarget{delay: 10 * time.Second}}}, reg, nil, func(context.Context, string, string, string) turn.RouteInfo {
					return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: harness.RouteMeta{RouteID: "official", ProviderModelID: "auto/claude-sonnet-5-5"}}
				})
				tokens := &sideCallIssuer{got: make(chan protocol.Cause, 64)}
				c.SetTurnTokenIssuer(tokens)
				say := func(text string, by protocol.Cause) {
					t.Helper()
					if res, err := c.SendOrSteer(ctx, thr, turn.StartTurnInput{Message: text, UserID: "alice"}.CausedAs(by)); err != nil || res.Turn == nil && res.Steer == nil {
						t.Fatalf("%s: %+v, %v", text, res, err)
					}
				}
				c.SetContextSummarizer(func(ctx context.Context, th protocol.Thread, _ string) (string, error) {
					ctx, cancel := context.WithCancel(ctx)
					defer cancel()
					summaries.Add(1)
					c.BuildAuxTurnRequest(ctx, th)
					return "what was done before", nil
				})
				say("first", alice(protocol.SignInWeb, true))
				time.Sleep(time.Second)
				say("second", alice(protocol.SignInCLI, true))
				if len(tokens.got) != 0 {
					t.Fatal("it is summarized already")
				}
				time.Sleep(time.Minute)
				if summaries.Load() == 0 || len(tokens.got) == 0 {
					t.Fatalf("%d summaries, %d tokens for them, %d starts", summaries.Load(), len(tokens.got), starts.Load())
				}
				for len(tokens.got) > 0 {
					if got := <-tokens.got; got != alice(protocol.SignInCLI, false) {
						t.Errorf("a summary has %+v", got)
					}
				}
			})
		})
	}
}
