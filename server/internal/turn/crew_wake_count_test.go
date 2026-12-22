package turn_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// wakeStore fails one step of delivering a crew update.
type wakeStore struct {
	*db.DB
	captain                        string
	readFails, leftFails, putFails atomic.Bool
	gone                           atomic.Bool // another server delivers it right before the send
}

func (s *wakeStore) GetThread(ctx context.Context, id string) (protocol.Thread, error) {
	if id == s.captain && s.readFails.Load() {
		return protocol.Thread{}, errAway
	}
	return s.DB.GetThread(ctx, id)
}

func (s *wakeStore) CrewUpdatesLeft(ctx context.Context, ids []string) ([]string, error) {
	if s.leftFails.Load() {
		return nil, errAway
	}
	if s.gone.Load() {
		if err := s.DB.SettleCrewUpdates(ctx, ids); err != nil {
			return nil, err
		}
	}
	return s.DB.CrewUpdatesLeft(ctx, ids)
}

func (s *wakeStore) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, ids []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	if tr.ThreadID == s.captain && s.putFails.Load() {
		return protocol.TurnRecord{}, errAway
	}
	return s.DB.StartThreadTurn(ctx, tr, ids, settings)
}

// Only a turn that a crew update starts counts toward the cap on wakes without a person. Every other way out
// leaves the count alone, for the timer and for the flush. What failed stays stored.
func TestOnlyStartedTurnsCountAsWakes(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(e *holdEnv, c *turn.Coordinator, s *wakeStore)
		wakes   int
		stored  bool
	}{
		"a turn starts":                  {func(*holdEnv, *turn.Coordinator, *wakeStore) {}, 1, false},
		"the captain can't be read":      {func(_ *holdEnv, _ *turn.Coordinator, s *wakeStore) { s.readFails.Store(true) }, 0, true},
		"the updates can't be read":      {func(_ *holdEnv, _ *turn.Coordinator, s *wakeStore) { s.leftFails.Store(true) }, 0, true},
		"the turn can't be stored":       {func(_ *holdEnv, _ *turn.Coordinator, s *wakeStore) { s.putFails.Store(true) }, 0, true},
		"another server delivered it":    {func(_ *holdEnv, _ *turn.Coordinator, s *wakeStore) { s.gone.Store(true) }, 0, false},
		"new turns are held":             {func(e *holdEnv, c *turn.Coordinator, _ *wakeStore) { e.hold(c) }, 0, false},
		"the captain is already at work": {func(e *holdEnv, c *turn.Coordinator, s *wakeStore) { e.runTurn(c, s.captain, "busy") }, 0, false},
		"the captain doesn't want them": {func(e *holdEnv, _ *turn.Coordinator, s *wakeStore) {
			bot, err := e.store.GetThread(context.Background(), s.captain)
			if err != nil {
				e.t.Fatal(err)
			}
			off := false
			bot.BotConfig = &protocol.BotConfig{AutoWakeOnCrewDone: &off}
			if _, err := e.store.UpdateThread(context.Background(), bot); err != nil {
				e.t.Fatal(err)
			}
		}, 0, false},
	} {
		for _, byTimer := range []bool{false, true} {
			how := "/flush"
			if byTimer {
				how = "/timer"
			}
			t.Run(name+how, func(t *testing.T) {
				e := newHoldEnv(t)
				ctx := context.Background()
				bot, crew := e.crew()
				store := &wakeStore{DB: e.store, captain: bot.ID}
				c := e.serverOn(store)
				c.SetCrewWakeDebounce(time.Hour)
				tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
				if err != nil {
					t.Fatal(err)
				}
				if byTimer {
					c.SetCrewWakeDebounce(200 * time.Millisecond)
				}
				if err := c.SaveCrewTurnEnd(ctx, tr, "completed"); err != nil {
					t.Fatal(err)
				}
				tc.prepare(e, c, store)
				if byTimer {
					time.Sleep(350 * time.Millisecond)
					c.WaitCrewWakes(ctx)
				} else {
					c.FlushPendingCrewWakes()
				}
				left, err := e.store.CrewUpdatesLeft(ctx, []string{tr.ID})
				if err != nil || (len(left) == 1) != tc.stored {
					t.Fatalf("still stored: %q, %v, want %v", left, err, tc.stored)
				}
				if n := c.AutoWakes(bot.ID); n != tc.wakes {
					t.Fatalf("%d wakes counted, want %d", n, tc.wakes)
				}
			})
		}
	}
}

// Nine wakes, then a delivery that fails: the update is not held back by the cap, it arrives with the next
// try. No other crew works here, so the next one is the end of a batch and passes once (TON-357). The one after
// that is held back.
func TestFailedDeliveryNearTheWakeCap(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	bot, crew := e.crew()
	store := &wakeStore{DB: e.store, captain: bot.ID}
	c := e.serverOn(store)
	c.SetCrewWakeDebounce(time.Hour)
	report := func() string {
		t.Helper()
		tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "work", Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.SaveCrewTurnEnd(ctx, tr, "completed"); err != nil {
			t.Fatal(err)
		}
		c.FlushPendingCrewWakes()
		return tr.ID
	}
	for range 9 {
		report()
		e.waitStarted()
		e.endTurn(c, bot.ID)
	}
	store.leftFails.Store(true)
	tenth := report()
	store.leftFails.Store(false)
	if left, _ := e.store.CrewUpdatesLeft(ctx, []string{tenth}); len(left) != 1 || c.AutoWakes(bot.ID) != 9 {
		t.Fatalf("after the failure: stored %q, %d wakes", left, c.AutoWakes(bot.ID))
	}
	e.age(crew.ID)
	c.SendLeftCrewUpdates(ctx)
	c.FlushPendingCrewWakes()
	e.waitStarted()
	e.endTurn(c, bot.ID)
	report()
	e.waitStarted()
	e.endTurn(c, bot.ID)
	report()
	e.noneStarted()
	if got := e.messages(bot.ID); len(got) != 11 || c.AutoWakes(bot.ID) != 11 {
		t.Fatalf("%d captain turns, %d wakes, want the cap of 10 and one end", len(got), c.AutoWakes(bot.ID))
	}
}
