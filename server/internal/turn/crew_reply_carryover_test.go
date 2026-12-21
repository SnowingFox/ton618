package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-349: the crew reply record is plumbing for the UI; a carried-over conversation never
// repeats it (the captain's own `ton threads tell` call already says it).
func TestCarryoverSkipsCrewReplyRecords(t *testing.T) {
	b := protocol.ChatBlock{
		ID: "b1", TurnID: "t1", Seq: 1, Kind: protocol.BlockKindToolCall, ToolName: protocol.CrewReplyToolName,
		Status: string(protocol.ToolCallCompleted), Input: map[string]any{"threadId": "crew-1", "text": "SECRET-REPLY-MARKER"},
	}
	if got := renderToolCall(b); got != "" {
		t.Fatalf("renderToolCall(crew reply) = %q, want empty", got)
	}
	tr := protocol.TurnRecord{ID: "t1", TurnIndex: 1, UserMessage: "[crew update]\n- TH-7", Status: protocol.TurnStatusCompleted}
	got := renderCarryTurn(1, tr, []protocol.ChatBlock{b, {ID: "b2", TurnID: "t1", Seq: 2, Kind: protocol.BlockKindText, Content: "ok"}})
	if strings.Contains(got, "SECRET-REPLY-MARKER") {
		t.Fatalf("carry-over repeats the crew reply record:\n%s", got)
	}
}

func TestHeadRunesCutsWithEllipsis(t *testing.T) {
	if got := headRunes("短消息", 10); got != "短消息" {
		t.Fatalf("short text changed: %q", got)
	}
	if got := headRunes("一二三四五 六", 6); got != "一二三四五…" {
		t.Fatalf("headRunes = %q", got)
	}
}
