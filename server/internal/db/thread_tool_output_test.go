package db_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A chat opens with the beginning of long outputs, and the rest is there for whoever opens the step (TON-540).
func TestLongOutputsAreShortenedAndStillThere(t *testing.T) {
	f := newReplayFixture(t)
	lines := strings.Repeat("0123456789012345678901234567890123456789\n", 200)
	outputs := map[string]string{"long": lines, "short": "ok", "link": lines + "https://github.com/acme/api/pull/7\n", "wide": strings.Repeat("界", 3000)}
	th := f.thread()
	turn := f.start(th)
	for _, name := range []string{"long", "short", "link", "wide"} {
		turn.emit(
			protocol.StreamEvent{Type: "tool_call_started", CallID: name, ToolName: "Bash"},
			protocol.StreamEvent{Type: "tool_call_delta", CallID: name, InputDelta: `{"command":"run"}`},
			protocol.StreamEvent{Type: "tool_call_completed", CallID: name, Status: "completed", Output: outputs[name]},
		)
	}
	turn.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: "running", ToolName: "Bash", Input: map[string]any{"command": "run"}})
	check := func(state string) {
		t.Helper()
		d, err := f.store.GetThreadDetailWindow(f.ctx, th.ID, db.ThreadDetailOptions{LimitTurns: 1, ShortOutput: true})
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, b := range d.Blocks {
			whole, finished := outputs[b.CallID]
			if b.Kind != protocol.BlockKindToolCall || !finished {
				continue
			}
			seen++
			got, _ := b.Output.(string)
			short := b.CallID == "long" || b.CallID == "wide"
			if short && (len(got) > 2048 || len(got) < 1024 || !strings.HasPrefix(whole, got) || !utf8.ValidString(got) || b.OutputBytes != len(whole)) {
				t.Errorf("%s, %s: %d of %d bytes, outputBytes %d", state, b.CallID, len(got), len(whole), b.OutputBytes)
			}
			if !short && (got != whole || b.OutputBytes != 0) {
				t.Errorf("%s, %s: %d bytes, want all %d", state, b.CallID, len(got), len(whole))
			}
			if all, err := f.store.ToolOutput(f.ctx, th.ID, turn.id, b.ID); err != nil || all != whole {
				t.Errorf("%s, %s: the whole output is not there: %v", state, b.CallID, err)
			}
			if _, err := f.store.ToolOutput(f.ctx, f.thread().ID, turn.id, b.ID); !errors.Is(err, db.ErrNotFound) {
				t.Errorf("%s, %s: read through another thread: %v", state, b.CallID, err)
			}
		}
		if seen != len(outputs) {
			t.Errorf("%s: %d finished calls, want %d", state, seen, len(outputs))
		}
	}
	check("while the turn runs")
	turn.complete()
	check("after it")
}

func TestShorteningKeepsAnInputThatIsOnlyPieces(t *testing.T) {
	blocks := []protocol.ChatBlock{
		{Kind: protocol.BlockKindToolCall, Status: "completed", Input: map[string]any{"_partialInput": `{"a":1}`}},
		{Kind: protocol.BlockKindToolCall, Status: "completed", Input: map[string]any{"_partialInput": `{"a":1}`, "a": 1}},
		{Kind: protocol.BlockKindToolCall, Status: "running", Input: map[string]any{"_partialInput": `{"a":1}`, "a": 1}},
	}
	whole := blocks[1].Input
	db.ShortenToolCalls(blocks)
	if len(blocks[0].Input) != 1 || len(blocks[1].Input) != 1 || blocks[1].Input["a"] != 1 || len(blocks[2].Input) != 2 {
		t.Errorf("inputs: %v", blocks)
	}
	if len(whole) != 2 {
		t.Error("the caller's own input was changed")
	}
}

// The last write of a turn's blocks can be missing after its server went away. The chat then shows the turn from its
// events, and an opened step has to agree with it.
func TestAnOpenedStepAgreesWithTheChat(t *testing.T) {
	f := newReplayFixture(t)
	for name, spoil := range map[string]string{
		"the row is missing": `DELETE FROM thread_blocks WHERE turn_id = $1`,
		"the row is old":     `UPDATE thread_blocks SET payload = jsonb_set(payload, '{output}', '"old"'), updated_at = NOW() - INTERVAL '1 hour' WHERE turn_id = $1`,
	} {
		th := f.thread()
		turn := f.start(th)
		turn.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: "x", ToolName: "Bash", Input: map[string]any{"command": "list"}})
		through := f.read(th, 0).LatestSeq
		if name == "the row is missing" {
			through = 0
		}
		whole := strings.Repeat("a line of output\n", 600)
		turn.emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: "x", Status: "completed", Output: whole})
		turn.complete()
		for sql, args := range map[string][]any{spoil: {turn.id}, `UPDATE turns SET blocks_through_seq = $2 WHERE id = $1`: {turn.id, through}} {
			if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
				t.Fatal(err)
			}
		}
		chat := f.read(th, 1).Blocks
		if len(chat) != 1 || chat[0].Output != whole {
			t.Fatalf("%s: the chat doesn't show the output", name)
		}
		if out, err := f.store.ToolOutput(f.ctx, th.ID, turn.id, chat[0].ID); err != nil || out != whole {
			t.Errorf("%s: the opened step has something else: %v", name, err)
		}
	}
}
