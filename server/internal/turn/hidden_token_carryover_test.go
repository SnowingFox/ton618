package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const carriedToken = "ton_tt_0aB1cD2eF3gH4iJ5kL6mN7oP8qR9sT0uV1wX2yZ3aB4c"

// Older transcripts can hold a token: it does not go into another session, and not into a stored summary.
func TestTokenInACarryover(t *testing.T) {
	turns := []protocol.TurnRecord{{ID: "a", TurnIndex: 1, Status: protocol.TurnStatusCompleted, UserMessage: "mine " + carriedToken},
		{ID: "b", TurnIndex: 2, Status: protocol.TurnStatusCompleted, UserMessage: "from another agent " + carriedToken, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread}}}
	blocks := []protocol.ChatBlock{
		{ID: "1", TurnID: "a", Seq: 1, Kind: protocol.BlockKindText, Content: "I read " + carriedToken},
		{ID: "2", TurnID: "a", Seq: 2, Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed", Input: map[string]any{"command": "echo " + carriedToken}, Output: carriedToken},
		{ID: "3", TurnID: "a", Seq: 3, Kind: protocol.BlockKindSteer, SteerText: "also mine " + carriedToken},
	}
	var text string
	for _, c := range renderCarryTurns(turns, blocks, "") {
		text += c.text
	}
	if n := strings.Count(text, carriedToken); n != 2 || !strings.Contains(text, "mine "+carriedToken) || !strings.Contains(text, "from another agent [hidden token]") {
		t.Errorf("%d tokens, want the two in the person's own messages:\n%s", n, text)
	}
	if blocks[1].Output != carriedToken {
		t.Error("the stored block was changed")
	}

	store := &fakeSummaryStore{fakeTurnStore: &fakeTurnStore{}}
	c := &Coordinator{store: store}
	plan := carryPlan{turns: []carryTurn{{index: 1, id: "a", text: "x"}, {index: 2, id: "b", text: "y"}}, keepFrom: 1}
	summary, _ := c.carryoverSummary(context.Background(), protocol.Thread{ID: "th"}, plan, func(context.Context, protocol.Thread, string) (string, error) {
		return "They use " + carriedToken, nil
	})
	if summary != "They use [hidden token]" {
		t.Errorf("summary: %q", summary)
	}
	if s, _ := store.GetThreadContextSummary(context.Background(), "th"); s == nil || s.Summary != summary {
		t.Errorf("stored summary: %+v", s)
	}
}

// Labels are cut to a length, and half a token has no format any more.
func TestTokenInAShortenedText(t *testing.T) {
	long := strings.Repeat("x", 30) + " " + carriedToken + " " + strings.Repeat("y", 200)
	for name, got := range map[string]string{
		"details of an error": rawDetail(long), "preview": truncateRunesHead(long, 50), "title": deriveThreadTitle(long), "last line": lastLineSummary(hideInEvent(protocol.StreamEvent{Message: long}).Message, 50),
	} {
		if strings.Contains(got, carriedToken[7:12]) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
