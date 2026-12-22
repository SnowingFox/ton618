package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A steer reaches the live turn with the indentation of its first line (TON-220). Whether it is
// empty or a command is decided on its trimmed text.
func TestSteerKeepsFirstLineIndentation(t *testing.T) {
	const threadID = "thr-indent"
	const snippet = "    if ok:\n\n        run()\n    # end"
	store := newMemStore()
	store.threads[threadID] = protocol.Thread{
		ID: threadID, WorkspaceID: "default", TargetID: "local-target", Title: "T", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	}
	release := make(chan struct{})
	started := make(chan struct{})
	var fake *steerableFakeTurn
	var firstPrompt string
	reg := harness.NewRegistry(nil)
	reg.Register(&steerableFakeRunner{
		id: protocol.HarnessClaudeCode,
		onTurn: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) *steerableFakeTurn {
			firstPrompt = req.Prompt
			fake = &steerableFakeTurn{steers: map[string]string{}, consumed: map[string]bool{}, cb: cb, turnID: req.TurnID, done: make(chan struct{})}
			go func() {
				<-release
				fake.out = &harness.TurnOutcome{}
				close(fake.done)
			}()
			close(started)
			return fake
		},
	})
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
	defer func() {
		close(release)
		_ = coord.WaitThreadIdle(context.Background(), threadID)
	}()

	plain := context.Background()
	quote := &protocol.TurnReplyRef{TurnID: "t0", SenderName: "Ada", Preview: "hi"}
	if _, err := coord.SendOrSteer(plain, threadID, turn.StartTurnInput{Message: " \n "}); err == nil {
		t.Fatal("a message with only whitespace must be refused")
	}
	if first, err := coord.SendOrSteer(plain, threadID, turn.StartTurnInput{Message: "// note", ReplyTo: quote}); err != nil || first.Turn == nil {
		t.Fatalf("first send = %+v err=%v", first, err)
	}
	waitStarted(t, started)
	replying := turn.WithSteerReplyTo(plain, quote)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		text string
		want string
	}{
		{"indented first line", plain, snippet, snippet},
		{"blank lines around it", plain, "\n  \n" + snippet + "\n \n", snippet},
		{"under a quote", replying, snippet, "[Replying to Ada: hi]\n" + snippet},
		{"an indented // comment", plain, "    // note\n    x()", "    // note\n    x()"},
		{"an indented /* comment", plain, "    /* note */\n    x()", "    /* note */\n    x()"},
		{"an indented path", plain, "    /usr/bin/env\n    x", "    /usr/bin/env\n    x"},
		{"a // comment under a quote", replying, "// note", "[Replying to Ada: hi]\n// note"},
		{"a space before /compact", replying, " /compact", "/compact"},
		{"a blank line before /plan", replying, "\n /plan fix it", "/plan fix it"},
	} {
		receipt, err := coord.SteerTurnWithAttachments(tc.ctx, threadID, tc.text, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		fake.mu.Lock()
		got := fake.steers[receipt.SteerID]
		fake.mu.Unlock()
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if want := "[Replying to Ada: hi]\n// note"; !strings.HasSuffix(firstPrompt, want) {
		t.Errorf("first prompt = %q, want it to end with %q", firstPrompt, want)
	}
	if _, err := coord.SteerTurnWithAttachments(plain, threadID, " \n\t ", nil); err == nil {
		t.Error("a steer with only whitespace must be refused")
	}
}
