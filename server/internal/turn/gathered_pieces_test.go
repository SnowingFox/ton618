package turn

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// pieceStore keeps the events of a turn in memory.
type pieceStore struct {
	Store
	events []protocol.StreamEvent
}

func (s *pieceStore) AppendEvent(_ context.Context, threadID, turnID, kind string, payload any) (protocol.ThreadEventRecord, error) {
	ev := payload.(protocol.StreamEvent)
	s.events = append(s.events, ev)
	return protocol.ThreadEventRecord{ThreadID: threadID, TurnID: turnID, Seq: int64(len(s.events)), Type: kind, Event: ev}, nil
}

func (s *pieceStore) StoreTurnBlocks(context.Context, string, []protocol.ChatBlock, int64, bool) error {
	return nil
}

func input(call, text string) protocol.StreamEvent {
	return protocol.StreamEvent{Type: "tool_call_delta", CallID: call, BlockID: "tool-" + call, InputDelta: text}
}

// 60 pieces a second become a few, nothing is lost, and what comes after them stays behind them (TON-635).
func TestPiecesOfToolInputAreStoredTogether(t *testing.T) {
	s := &pieceStore{}
	n := NewNormalizer(s, nil, protocol.Thread{ID: "th"}, "tu", "", "")
	ctx := context.Background()
	emit := func(ev protocol.StreamEvent) {
		t.Helper()
		if _, err := n.Emit(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	want := ""
	emit(protocol.StreamEvent{Type: "tool_call_started", CallID: "a", BlockID: "tool-a", ToolName: "Write"})
	for i := range 500 {
		piece := string(rune('a' + i%26))
		want += piece
		emit(input("a", piece))
	}
	if first := s.events[1]; first.InputDelta != "a" {
		t.Fatalf("the first piece waited: %+v", first)
	}
	emit(input("b", "other"))
	emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: "a", BlockID: "tool-a", Status: "completed"})
	got, rows, ended := "", 0, false
	for _, ev := range s.events {
		switch {
		case ev.Type == "tool_call_delta" && ev.CallID == "a":
			got, rows = got+ev.InputDelta, rows+1
			if ended {
				t.Fatal("a piece came after the end of its call")
			}
		case ev.Type == "tool_call_completed":
			ended = true
		}
	}
	if got != want || rows > 50 {
		t.Fatalf("%d rows, the text is whole: %v", rows, got == want)
	}
}

// What a tool prints never shares a row with its input: the one stays in the log, the other goes (TON-562).
func TestInputAndOutputStayApart(t *testing.T) {
	s := &pieceStore{}
	n := NewNormalizer(s, nil, protocol.Thread{ID: "th"}, "tu", "", "")
	out := func(text string) protocol.StreamEvent {
		return protocol.StreamEvent{Type: "tool_call_delta", CallID: "a", BlockID: "tool-a", OutputDelta: text}
	}
	for _, ev := range []protocol.StreamEvent{input("a", "1"), input("a", "2"), out("x"), out("y"), input("a", "3"), out("z")} {
		_, _ = n.Emit(context.Background(), ev)
	}
	n.EndTexts(context.Background())
	in, printed := "", ""
	for _, ev := range s.events {
		if ev.InputDelta != "" && ev.OutputDelta != "" {
			t.Fatalf("one event has both: %+v", ev)
		}
		in, printed = in+ev.InputDelta, printed+ev.OutputDelta
	}
	if in != "123" || printed != "xyz" {
		t.Fatalf("input %q, output %q", in, printed)
	}
}

// A piece that nothing follows is stored soon, and the end of the turn doesn't leave one behind.
func TestTheLastPieceDoesNotWaitForAnother(t *testing.T) {
	s := &pieceStore{}
	n := NewNormalizer(s, nil, protocol.Thread{ID: "th"}, "tu", "", "")
	ctx := context.Background()
	text := func() string {
		n.emitMu.Lock()
		defer n.emitMu.Unlock()
		var sb strings.Builder
		for _, ev := range s.events {
			sb.WriteString(ev.InputDelta)
		}
		return sb.String()
	}
	_, _ = n.Emit(ctx, input("a", "one "))
	_, _ = n.Emit(ctx, input("a", "two "))
	for until := time.Now().Add(5 * time.Second); text() != "one two "; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("stored: %q", text())
		}
	}
	_, _ = n.Emit(ctx, input("a", "three"))
	n.EndTexts(ctx)
	if text() != "one two three" {
		t.Fatalf("stored: %q", text())
	}
}

func TestAQuoteTellsWhatItLeavesOut(t *testing.T) {
	long := &protocol.TurnReplyRef{TurnID: "tu-1", MessageKey: "user", SenderName: "Ada", Preview: strings.Repeat("字", 240), Chars: 106_234, Images: 6, Files: 1}
	got := formatReplyPromptPrefix(long)
	for _, want := range []string{"[Replying to Ada: 字", "the first 200 of 106234 characters, 6 images, 1 file", "`ton threads chat me --ref tu-1`"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q is not in %q", want, got)
		}
	}
	if strings.Count(got, "\n") != 1 {
		t.Fatalf("a quote is one line: %q", got)
	}
	answer := &protocol.TurnReplyRef{TurnID: "tu-1", MessageKey: "assistant", SenderName: "Bot", Preview: "short", Chars: 900}
	if got := formatReplyPromptPrefix(answer); !strings.Contains(got, "--ref tu-1/answer") {
		t.Fatalf("%q", got)
	}
	whole := &protocol.TurnReplyRef{TurnID: "tu-1", SenderName: "Bot", Preview: "all of it", Chars: 9}
	if got := formatReplyPromptPrefix(whole); got != "[Replying to Bot: all of it]\n" {
		t.Fatalf("%q", got)
	}
}
