package db_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The pieces of an answer may leave the log only when the blocks of its turn hold the same (TON-562).
func TestCheckEventLogComparesPiecesWithBlocks(t *testing.T) {
	f := newReplayFixture(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	th := f.thread()
	answer := func() liveTurn {
		turn := f.start(th)
		turn.emit(protocol.StreamEvent{Type: "thinking_delta", Delta: "hm"}, protocol.StreamEvent{Type: "thinking_delta", Delta: "m"})
		turn.say("Hello ", "you ", "there")
		turn.emit(
			protocol.StreamEvent{Type: "tool_call_started", CallID: turn.id, ToolName: "Bash"},
			protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, InputDelta: `{"command":`},
			protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, InputDelta: `"ls"}`},
			protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, Input: map[string]any{"command": "ls"}},
			protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, OutputDelta: "a file"},
			protocol.StreamEvent{Type: "tool_call_completed", CallID: turn.id, Status: "completed", Output: "a file"},
		)
		return turn
	}
	const text, tool = `turn_id = $1 AND kind = 'text'`, `turn_id = $1 AND kind = 'tool_call'`
	want := map[string]string{}
	for _, c := range []struct{ why, spoil string }{
		{"", ""},
		{"", `UPDATE turns SET blocks_through_seq = NULL WHERE id = $1`}, // an older server didn't say whether it stored all
		{"a text is different", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{content}', '"Hello"') WHERE ` + text},
		{"a block is missing", `DELETE FROM thread_blocks WHERE ` + text},
		{"the input of a tool is different", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"command":"rm"}') WHERE ` + tool},
		{"", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"command":"ls"}') WHERE ` + tool},
		{"", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"_partialInput":"{\"command\":\"ls\"}"}') WHERE ` + tool},
		{"", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"command":"ls","timeout":5}') WHERE ` + tool}, // it has more
		{"the input of a tool is different", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"description":"List"}') WHERE ` + tool},
		{"the input of a tool is different", `UPDATE thread_blocks SET payload = jsonb_set(payload, '{input}', '{"description":"List","_partialInput":"{\"command\":\"rm\"}"}') WHERE ` + tool},
		{"the input of a tool is different", `UPDATE thread_blocks SET payload = payload - 'input' WHERE ` + tool},
		{"a block is missing", `WITH gone AS (DELETE FROM thread_blocks WHERE ` + text + `) UPDATE thread_blocks SET payload = payload - 'input' WHERE ` + tool}, // two reasons
		{"a block is of another kind", `UPDATE thread_blocks SET kind = 'thinking' WHERE ` + text},
		{"its blocks were never completed", `UPDATE turns SET blocks_through_seq = 5 WHERE id = $1`},
		{"its blocks were never completed", `UPDATE turns SET status = 'cancelled', error_code = 'server_restarted', blocks_through_seq = NULL WHERE id = $1`},
	} {
		turn := answer()
		turn.complete()
		if c.spoil != "" {
			exec(c.spoil, turn.id)
		}
		want[turn.id] = c.why
	}
	exec(`UPDATE turns SET completed_at = NOW() - INTERVAL '4 days' WHERE thread_id = $1`, th.ID)
	answer().complete() // ended just now
	answer()            // still runs

	before := time.Now().Add(-72 * time.Hour)
	got, err := f.store.CheckEventLog(f.ctx, th.ID, before)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("%d turns, want %d", len(got), len(want))
	}
	for _, p := range got {
		if why, ok := want[p.TurnID]; !ok || p.Differs != why || p.Pieces != 7 || p.Bytes <= 0 {
			t.Errorf("turn %d: %d pieces, %d bytes, %q, want 7, %q", p.Index, p.Pieces, p.Bytes, p.Differs, why)
		}
	}
	threads, err := f.store.ThreadsWithEndedTurns(f.ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, row := range threads {
		if row[0] == th.ID {
			found++
		}
	}
	if found != 1 {
		t.Errorf("the thread is listed %d times", found)
	}

	// The proof: without the pieces of the turns that agree, the chat is the same to the last letter.
	shown := func() string {
		d := f.read(th, 0)
		raw, err := json.Marshal([]any{d.Turns, d.Blocks})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	full := shown()
	for _, p := range got {
		if p.Differs == "" {
			exec(`DELETE FROM thread_events WHERE turn_id = $1 AND (event_type IN ('text_delta', 'thinking_delta') OR (event_type = 'tool_call_delta' AND payload ? 'inputDelta'))`, p.TurnID)
		}
	}
	if shown() != full {
		t.Error("the chat is different without the pieces")
	}
}
