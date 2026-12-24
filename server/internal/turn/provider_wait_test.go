package turn

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type waitingTurn struct {
	*testing.T
	store *checkoutTestStore
	c     *Coordinator
	m     *managedTurn
}

func newWaitingTurn(t *testing.T, harness protocol.HarnessID) *waitingTurn {
	store := newCheckoutTestStore()
	w := &waitingTurn{T: t, store: store, c: NewCoordinator(store, nil, nil, nil, nil)}
	w.m = &managedTurn{threadID: "th", turnID: "tu", done: make(chan struct{}),
		normalizer: NewNormalizer(store, nil, protocol.Thread{ID: "th", Harness: harness}, "tu", "", "")}
	w.c.active["th"] = w.m
	return w
}

func (w *waitingTurn) events() (types []string) {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	for _, e := range w.store.events {
		types = append(types, e.Type)
	}
	return types
}

// want waits for n events in all and gives a late one the time to show up.
func (w *waitingTurn) want(n int, last string, retrying bool) {
	w.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(w.events()) < n && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	got := w.events()
	if len(got) != n || (n > 0 && got[n-1] != last) || (w.c.ActiveTurnRetrying("th") != nil) != retrying {
		w.Fatalf("events %v, retrying %+v; want %d, the last %q, retrying %v", got, w.c.ActiveTurnRetrying("th"), n, last, retrying)
	}
}

// TON-459: Codex waits for as long as its provider asks, without a word. The turn says it, and takes it back when the model
// answers, although an answer can begin with minutes of nothing to show.
func TestCodexTurnShowsTheProvidersWait(t *testing.T) {
	w := newWaitingTurn(t, protocol.HarnessCodex)
	w.c.ModelAnswered("th", "tu", 200, 0)
	w.c.ModelAnswered("th", "tu", 503, 5*time.Second)      // over before anybody wonders
	w.c.ModelAnswered("th", "earlier", 429, 5*time.Minute) // not this turn
	w.c.ModelAnswered("other", "tu", 429, 5*time.Minute)
	w.want(0, "", false)

	w.c.ModelAnswered("th", "tu", 429, 10*time.Minute)
	w.want(1, "turn_retrying", true)
	r := w.c.ActiveTurnRetrying("th")
	at, err := time.Parse(time.RFC3339Nano, r.RetryAt)
	if left := time.Until(at); err != nil || left < 9*time.Minute || left > 10*time.Minute || *r.ErrorStatus != 429 || *r.RetryAfterMS != 600_000 {
		t.Fatalf("%+v", r)
	}

	// The next try fails too, now without a wait: the old time must not stay.
	w.c.ModelAnswered("th", "tu", 503, 0)
	w.want(2, "turn_retrying", true)
	if r := w.c.ActiveTurnRetrying("th"); r.RetryAt != "" || *r.ErrorStatus != 503 {
		t.Fatalf("%+v", r)
	}

	w.c.ModelAnswered("th", "tu", 200, 0)
	w.want(3, "turn_waiting", false)
	if ev := w.store.events[2].Event; ev.Retrying == nil || *ev.Retrying || ev.WaitingOn == nil || *ev.WaitingOn != 0 {
		t.Fatalf("%+v", ev)
	}
	w.c.ModelAnswered("th", "tu", 200, 0)
	w.want(3, "turn_waiting", false)
}

// The other agents say it themselves, with their own time. Twice would be two times.
func TestOnlyCodexNeedsTheServerToSayIt(t *testing.T) {
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode} {
		w := newWaitingTurn(t, h)
		w.c.ModelAnswered("th", "tu", 429, 10*time.Minute)
		w.want(0, "", false)
	}
}

// Words of the agent and the end of the turn end the wait. After its end a turn says nothing more.
func TestTheWaitEndsWithTheTurn(t *testing.T) {
	for _, typ := range []string{"text_delta", "thinking_delta", "tool_call_started", "turn_cancelled", "turn_failed", "turn_completed"} {
		w := newWaitingTurn(t, protocol.HarnessCodex)
		w.c.ModelAnswered("th", "tu", 429, 10*time.Minute)
		w.want(1, "turn_retrying", true)
		if _, err := w.m.normalizer.Emit(context.Background(), protocol.StreamEvent{Type: typ, Delta: "x", CallID: "c", ToolName: "Bash"}); err != nil {
			t.Fatal(err)
		}
		w.want(2, typ, false)
	}
	w := newWaitingTurn(t, protocol.HarnessCodex)
	close(w.m.done)
	w.c.ModelAnswered("th", "tu", 429, 10*time.Minute)
	w.want(0, "", false)
}

// Answers can come faster than the database stores an event. Whatever was still on its way, the last one counts.
func TestTheNewestAnswerCounts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		later []int // after a first answer that asks to wait ten minutes. A 429 here asks for twenty
		until bool  // a time is shown in the end
	}{{"the model answers", []int{200}, false}, {"the next try fails without a wait", []int{503}, false}, {"it asks again", []int{200, 503, 200, 429}, true}} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWaitingTurn(t, protocol.HarnessCodex)
			idle := func() (taken, done bool) {
				w.m.answers.mu.Lock()
				defer w.m.answers.mu.Unlock()
				return w.m.answers.newest == nil, !w.m.answers.busy
			}
			w.m.normalizer.emitMu.Lock() // an earlier event is being stored
			w.c.ModelAnswered("th", "tu", 429, 10*time.Minute)
			waitUntil(t, func() bool { taken, _ := idle(); return taken })
			for _, status := range tc.later {
				w.c.ModelAnswered("th", "tu", status, map[int]time.Duration{429: 20 * time.Minute}[status])
			}
			time.Sleep(20 * time.Millisecond)
			if taken, _ := idle(); taken {
				t.Error("the last answer didn't wait for the one before it")
			}
			w.m.normalizer.emitMu.Unlock()
			waitUntil(t, func() bool { _, done := idle(); return done })
			r := w.c.ActiveTurnRetrying("th")
			if (r != nil && r.RetryAt != "") != tc.until || tc.until && *r.RetryAfterMS != (20*time.Minute).Milliseconds() {
				t.Fatalf("%+v, events %v", r, w.events())
			}
		})
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never happened")
		}
	}
}
