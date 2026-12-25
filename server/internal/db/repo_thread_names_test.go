package db_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestThreadNames(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	names := func(texts ...string) bool {
		t.Helper()
		found, err := f.store.ThreadNames(f.ctx, th.ID, texts)
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	first := f.start(th)
	first.say("See /tmp/first.png")
	first.complete()
	if _, err := f.store.AppendEvent(f.ctx, th.ID, first.id, "turn_steered", protocol.StreamEvent{Type: "turn_steered", SteerID: "s1", Text: "and /tmp/steered.png"}); err != nil {
		t.Fatal(err)
	}
	running := f.start(th)
	running.say("Look at /tmp/run", "ning.png")
	for text, want := range map[string]bool{
		"/tmp/first.png": true, "/tmp/running.png": true, "/tmp/steered.png": true, "/tmp/other.png": false, "/tmp/%.png": false, "/tmp/_irst.png": false,
	} {
		if got := names("/none", text); got != want {
			t.Errorf("%s: %v, want %v", text, got, want)
		}
	}
	if names() {
		t.Error("nothing to look for was found")
	}
	other := f.thread()
	if found, err := f.store.ThreadNames(f.ctx, other.ID, []string{"/tmp/first.png"}); err != nil || found {
		t.Errorf("a message of another thread: %v, %v", found, err)
	}
	tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: other.ID, UserMessage: "what is /tmp/asked.png?", Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	if found, err := f.store.ThreadNames(f.ctx, other.ID, []string{"/tmp/asked.png"}); err != nil || !found {
		t.Errorf("what turn %s was asked: %v, %v", tr.ID, found, err)
	}
}
