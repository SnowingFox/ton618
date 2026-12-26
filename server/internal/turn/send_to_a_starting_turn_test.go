package turn_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// slowStartStore takes its time to store the first turn, or fails to.
type slowStartStore struct {
	*queueMemStore
	calls atomic.Int32
	takes time.Duration
	fails bool
}

func (s *slowStartStore) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, ids []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	if s.calls.Add(1) == 1 {
		time.Sleep(s.takes)
		if s.fails {
			return protocol.TurnRecord{}, errors.New("not stored")
		}
	}
	return s.queueMemStore.StartThreadTurn(ctx, tr, ids, settings)
}

// A message to a turn that is still being started waits for it, for a minute at most (TON-521). It joins the turn as
// soon as that takes messages, and never takes it for one that is ending.
func TestAMessageJoinsATurnThatStartsSlowly(t *testing.T) {
	for name, tc := range map[string]struct {
		stored, checkout, agent time.Duration // how long each step of the first turn's start takes
		fails                   bool          // the first turn is never stored
		late                    bool          // the second message comes when the agent is being started
		sameMoment              bool          // the second message has seen no turn yet when the first one takes the thread
		steerOnly               bool          // the second message is one to the running turn
		by                      string        // who sends the second message, "" = nobody in particular
		want                    string
		after                   time.Duration
	}{
		"stored after 45 s":                      {stored: 45 * time.Second, want: "joins", after: 45 * time.Second},
		"stored after 45 s, at the same moment":  {stored: 45 * time.Second, sameMoment: true, want: "joins", after: 45 * time.Second},
		"stored after 45 s, to the running turn": {stored: 45 * time.Second, steerOnly: true, want: "joins", after: 45 * time.Second},
		"a checkout of 50 s":                     {stored: time.Second, checkout: 50 * time.Second, want: "joins", after: time.Second},
		"an agent that needs 45 s":               {agent: 45 * time.Second, late: true, want: "joins", after: 44 * time.Second},
		"never stored":                           {stored: 45 * time.Second, fails: true, want: "starts", after: 45 * time.Second},
		"stored after 2 minutes":                 {stored: 2 * time.Minute, want: "waits", after: time.Minute},
		"another person's, at the same moment":   {stored: 45 * time.Second, sameMoment: true, by: "bob", want: "waits"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, thr := context.Background(), "thr-"+uuid.NewString() // new for each run: a thread's lock belongs to one test clock
				store := &slowStartStore{queueMemStore: &queueMemStore{memStore: newMemStore()}, takes: tc.stored, fails: tc.fails}
				store.projects["proj-slow"] = protocol.Project{ID: "proj-slow", Cwd: "/repo"}
				store.threads[thr] = protocol.Thread{ID: thr, WorkspaceID: "default", Title: "slow", TitleSource: "user", TargetID: "local-target", ProjectID: "proj-slow",
					Branch: "feat-slow", Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
				release := make(chan struct{})
				var mu sync.Mutex
				var ran []string
				turns := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(ran) }
				reg := harness.NewRegistry(nil)
				defer reg.Pool().CloseAll()
				reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
					time.Sleep(tc.agent)
					mu.Lock()
					ran = append(ran, req.Prompt)
					mu.Unlock()
					ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
					go func() {
						<-release
						ft.out = &harness.TurnOutcome{}
						close(ft.done)
					}()
					return ft
				}})
				coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &slowWorktreeTarget{delay: tc.checkout}}}, reg, nil, nil)

				var first protocol.TurnRecord
				var firstErr error
				started := make(chan struct{})
				start := func() {
					go func() {
						defer close(started)
						first, firstErr = coord.StartTurn(ctx, thr, turn.StartTurnInput{Message: "first", UserID: "alice"})
					}()
					synctest.Wait() // it has taken the thread and is being stored
				}
				if tc.sameMoment {
					coord.SetPeerProxy(&askedPeer{first: start})
				} else {
					start()
				}
				if tc.late {
					time.Sleep(time.Second)
				}
				send := coord.SendOrSteer
				if tc.steerOnly {
					send = coord.SteerOrQueue
				}
				began := time.Now()
				second, err := send(ctx, thr, turn.StartTurnInput{Message: "second", UserID: tc.by})
				took := time.Since(began)
				got := map[bool]string{second.Steer != nil: "joins", second.Turn != nil: "starts", second.Queued != nil: "waits"}[true]
				if err != nil || got != tc.want || took != tc.after {
					t.Errorf("the second message %s after %v, %v; want it %s after %v", got, took, err, tc.want, tc.after)
				}
				<-started
				time.Sleep(3 * time.Minute) // whatever still starts has started
				if (firstErr != nil) != tc.fails || (second.Steer != nil && second.Steer.TurnID != first.ID) {
					t.Errorf("the first turn is %q, %v; the second message is in %+v", first.ID, firstErr, second.Steer)
				}
				if waiting, _ := store.ListThreadQueuedMessages(ctx, thr); len(waiting) != map[string]int{"waits": 1}[tc.want] || len(turns()) != 1 {
					t.Errorf("before the first turn ends %d messages wait, turns: %q", len(waiting), turns())
				}
				close(release)
				time.Sleep(time.Minute)
				if waiting, _ := store.ListThreadQueuedMessages(ctx, thr); len(waiting) != 0 || coord.IsTurnActive(thr) || len(turns()) != map[bool]int{true: 2, false: 1}[tc.want == "waits"] {
					t.Errorf("at the end %d messages wait, a turn runs: %v, turns: %q", len(waiting), coord.IsTurnActive(thr), turns())
				}
			})
		})
	}
}
