package turn_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A captain hears how the turns of a crew thread ended in the order of the turns, whatever is saved late,
// saved twice or taken over (TON-386).

func permutations(of []string) (out [][]string) {
	if len(of) < 2 {
		return [][]string{of}
	}
	for i := range of {
		rest := slices.Delete(slices.Clone(of), i, i+1)
		for _, p := range permutations(rest) {
			out = append(out, append([]string{of[i]}, p...))
		}
	}
	return out
}

// Turn A failed, then turn B asked something and completed. Every order of: A is saved (late), B asks, B is
// saved, either is taken over from the store, with a delivery after any step. The question may come in after
// B is saved, because a report first looks at git, but not after B is delivered.
func TestCrewUpdatesInEveryOrder(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	c.SetCrewWakeDebounce(time.Hour) // only the test delivers
	e.hold(c)
	bot, crew := e.crew()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.store.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	runs := 0
	for _, order := range permutations([]string{"save A", "B asks", "save B", "replay A", "replay B"}) {
		asked, saved := slices.Index(order, "B asks"), slices.Index(order, "save B")
		for deliverAfter := range len(order) {
			if saved <= deliverAfter && deliverAfter < asked {
				continue
			}
			runs++
			exec(`DELETE FROM turns WHERE thread_id = $1`, crew.ID)
			exec(`DELETE FROM thread_queued_messages`)
			turns := map[string]protocol.TurnRecord{}
			for i, name := range []string{"A", "B"} {
				id := fmt.Sprintf("%s-%d-%s", crew.ID, runs, name)
				exec(`INSERT INTO turns (id, thread_id, turn_index, status, started_at) VALUES ($1, $2, $3, 'completed', NOW())`, id, crew.ID, i+1)
				turns[name] = protocol.TurnRecord{ID: id, ThreadID: crew.ID, TurnIndex: i + 1}
			}
			for i, step := range order {
				what, name, _ := strings.Cut(step, " ")
				switch {
				case step == "B asks":
					c.ReportCrewProgress(ctx, bot.ID, turns["B"], "question_requested")
				case what == "save":
					if err := c.SaveCrewTurnEnd(ctx, turns[name], map[string]string{"A": "failed", "B": "completed"}[name]); err != nil {
						t.Fatal(err)
					}
				default:
					exec(`UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes' WHERE turn_id = $1`, turns[name].ID)
					c.SendLeftCrewUpdates(ctx)
				}
				if i == deliverAfter {
					c.FlushPendingCrewWakes()
				}
			}
			c.FlushPendingCrewWakes()
			exec(`UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes'`)
			c.SendLeftCrewUpdates(ctx)
			c.FlushPendingCrewWakes()

			var got []string
			for _, d := range e.delivered(c, bot.ID) {
				got = append(got, strings.TrimPrefix(d, crew.ID+" "))
			}
			var pending int
			if err := e.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM crew_updates WHERE settled_at IS NULL`).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			count := func(s string) (n int) {
				for _, g := range got {
					if g == s {
						n++
					}
				}
				return n
			}
			mayFail := 0 // the failure is news only until the later success is saved
			if deliverAfter < saved {
				mayFail = 1
			}
			if len(got) == 0 || got[len(got)-1] != "completed" || count("completed") != 1 || count("failed") > mayFail || pending != 0 {
				t.Fatalf("%q, delivered after step %d: the captain heard %q, %d pending, want one \"completed\" at the end and at most %d \"failed\"", order, deliverAfter+1, got, pending, mayFail)
			}
		}
	}
	if runs != 480 {
		t.Fatalf("%d runs", runs)
	}
}

// serverWithOutcomes ends its turns with these outcomes, in order.
func (e *holdEnv) serverWithOutcomes(store turn.Store, outcomes ...harness.TurnOutcome) *turn.Coordinator {
	reg := harness.NewRegistry(nil)
	var n atomic.Int32
	reg.Register(&steerableFakeRunner{id: protocol.HarnessClaudeCode, onTurn: func(ctx context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
		ft := &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
		out := outcomes[n.Add(1)-1]
		e.started <- req.TurnID
		go func() {
			select {
			case <-e.finish:
			case <-ctx.Done():
			}
			ft.out = &out
			close(ft.done)
		}()
		return ft
	}})
	c := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, &captureBroadcaster{}, nil)
	e.t.Cleanup(func() { e.stop(c) })
	return c
}

func (e *holdEnv) runTurn(c *turn.Coordinator, threadID, message string) {
	e.t.Helper()
	if _, err := c.SendOrSteer(context.Background(), threadID, turn.StartTurnInput{Message: message, UserID: db.DefaultUserID}); err != nil {
		e.t.Fatal(err)
	}
	e.waitStarted()
}

func (e *holdEnv) endTurn(c *turn.Coordinator, threadID string) {
	e.t.Helper()
	e.finish <- struct{}{}
	if err := c.WaitThreadIdle(context.Background(), threadID); err != nil {
		e.t.Fatal(err)
	}
}

// A failure that could not be saved until the next turn had succeeded: the captain hears of the success, and
// the thread doesn't go back to "error".
func TestFailureSavedAfterALaterSuccess(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	bot, crew := e.crew()
	store := &failingStore{DB: e.store, captain: bot.ID}
	c := e.serverWithOutcomes(store, harness.TurnOutcome{ErrorCode: "x", ErrorMessage: "it broke"}, harness.TurnOutcome{FinalText: "fixed"})
	c.SetCrewWakeDebounce(time.Hour)
	e.runTurn(c, crew.ID, "first")
	store.putFails.Store(true)
	e.endTurn(c, crew.ID)
	store.putFails.Store(false)
	e.runTurn(c, crew.ID, "try again")
	e.hold(c)
	e.endTurn(c, crew.ID)
	c.RetryTurnEnds(ctx)
	c.FlushPendingCrewWakes()
	if got, want := e.delivered(c, bot.ID), []string{crew.ID + " completed"}; !slices.Equal(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
	if th, err := e.store.GetThread(ctx, crew.ID); err != nil || th.Status != protocol.ThreadStatusIdle {
		t.Fatalf("thread %s, %v, want idle after its last turn", th.Status, err)
	}
	turns, err := e.store.ListTurns(ctx, crew.ID)
	if err != nil || len(turns) != 2 || turns[0].Status != protocol.TurnStatusFailed || turns[1].Status != protocol.TurnStatusCompleted {
		t.Fatalf("turns = %+v, %v", turns, err)
	}
	if st, err := c.TurnHoldStatus(ctx); err != nil || st.UnsavedUpdates != 0 || st.RunningTurns != 0 {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

// lostAnswerStore saves an update and loses the answer, once.
type lostAnswerStore struct {
	*db.DB
	lose, away atomic.Bool
}

func (s *lostAnswerStore) PutCrewUpdate(ctx context.Context, u db.CrewUpdate) (bool, error) {
	if s.away.Load() {
		return false, errAway
	}
	pending, err := s.DB.PutCrewUpdate(ctx, u)
	if err == nil && s.lose.CompareAndSwap(true, false) {
		s.away.Store(true)
		return false, errors.New("the answer was lost")
	}
	return pending, err
}

// The first save worked but its answer was lost, and the update was delivered before the next try: it
// arrives once.
func TestCrewUpdateWithALostAnswer(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	bot, crew := e.crew()
	store := &lostAnswerStore{DB: e.store}
	store.lose.Store(true)
	c := e.serverOn(store)
	c.SetCrewWakeDebounce(time.Hour)
	e.runTurn(c, crew.ID, "work")
	e.hold(c)
	e.endTurn(c, crew.ID)
	e.age(crew.ID)
	c.SendLeftCrewUpdates(ctx)
	c.FlushPendingCrewWakes()
	store.away.Store(false)
	c.RetryTurnEnds(ctx)
	c.FlushPendingCrewWakes()
	if got, want := e.delivered(c, bot.ID), []string{crew.ID + " completed"}; !slices.Equal(got, want) {
		t.Fatalf("delivered %q, want %q", got, want)
	}
	if st, err := c.TurnHoldStatus(ctx); err != nil || st.UnsavedUpdates != 0 || st.RunningTurns != 0 {
		t.Fatalf("status = %+v, %v", st, err)
	}
}
