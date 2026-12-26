package db_test

import (
	"fmt"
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
	// Who writes on GitHub, in a chat or on an issue may not write in the thread.
	for i, kind := range []protocol.MessageSourceKind{protocol.MessageSourcePullRequest, protocol.MessageSourceIssueComment, protocol.MessageSourceConnector, protocol.MessageSourceThread} {
		sent, steered := fmt.Sprintf("/tmp/sent-%d.png", i), fmt.Sprintf("/tmp/steered-%d.png", i)
		source := &protocol.MessageSource{Kind: kind}
		tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "see " + sent, Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(f.ctx, `UPDATE turns SET source = jsonb_build_object('kind', $2::text) WHERE id = $1`, tr.ID, string(kind)); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.AppendEvent(f.ctx, th.ID, first.id, "turn_steered", protocol.StreamEvent{Type: "turn_steered", SteerID: sent, Text: "see " + steered, SteerText: "see " + steered, Source: source}); err != nil {
			t.Fatal(err)
		}
		if want := kind == protocol.MessageSourceThread; names(sent) != want || names(steered) != want {
			t.Errorf("a message from %s names a picture: sent %v, steered %v, want %v", kind, names(sent), names(steered), want)
		}
	}
	for _, head := range []string{"[pull request] acme/widgets#1", "[issue comment] TON-1", "[via github · conversation c1 · from ann · acme/widgets#1]"} {
		again := "/tmp/again-" + head[1:4] + ".png"
		if _, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: head + "\n" + again, Status: protocol.TurnStatusCompleted}); err != nil {
			t.Fatal(err)
		}
		if names(again) {
			t.Errorf("%s: sent again by Retry, it names a picture", head)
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
