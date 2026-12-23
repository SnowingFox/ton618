package db_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-381: `codex exec` calls its first item item_0 in every turn, and the rows of all threads share one
// table. Each thread must keep and show exactly its own rows, whatever ids its agent program uses.
func TestThreadsWithTheSameItemIDsKeepTheirOwnRows(t *testing.T) {
	f := newReplayFixture(t)
	run := func(th protocol.Thread, name string) {
		lt := f.start(th)
		lt.emit(
			protocol.StreamEvent{Type: "tool_call_started", BlockID: "tool-item_1", CallID: "item_1", ToolName: "Bash", Input: map[string]any{"command": "echo " + name}},
			protocol.StreamEvent{Type: "tool_call_completed", BlockID: "tool-item_1", CallID: "item_1", Status: "completed", Output: "output of " + name},
		)
		lt.complete()
	}
	a, b := f.thread(), f.thread()
	run(a, "a1")
	run(b, "b1")
	run(a, "a2")
	outputs := func(th protocol.Thread) string {
		var out []string
		for _, blk := range f.read(th, 0).Blocks {
			if blk.Kind == protocol.BlockKindToolCall {
				out = append(out, fmt.Sprint(blk.Output))
			}
		}
		return strings.Join(out, ", ")
	}
	if got, want := outputs(a), "output of a1, output of a2"; got != want {
		t.Errorf("thread a shows %q, want %q", got, want)
	}
	if got, want := outputs(b), "output of b1"; got != want {
		t.Errorf("thread b shows %q, want %q", got, want)
	}
}

// The guard does not trust the id: neither a turn's rows nor a single row may land in another thread.
func TestARowNeverMovesToAnotherThread(t *testing.T) {
	f := newReplayFixture(t)
	a, b := f.thread(), f.thread()
	ta, tb := f.start(a), f.start(b)
	id := "tool-shared-" + ta.id
	row := func(th protocol.Thread, turnID, output string) protocol.ChatBlock {
		return protocol.ChatBlock{ID: id, ThreadID: th.ID, TurnID: turnID, Kind: protocol.BlockKindToolCall, Seq: 2, CallID: "c", ToolName: "Bash", Output: output}
	}
	if err := f.store.StoreTurnBlocks(f.ctx, ta.id, []protocol.ChatBlock{row(a, ta.id, "of a")}, 1, false); err != nil {
		t.Fatal(err)
	}
	if err := f.store.StoreTurnBlocks(f.ctx, tb.id, []protocol.ChatBlock{row(b, tb.id, "of b")}, 1, false); err == nil {
		t.Error("a turn overwrote the row of another thread")
	}
	for name, blk := range map[string]protocol.ChatBlock{
		"another thread":                     row(b, tb.id, "of b"),
		"another thread, no turn":            row(b, "", "of b"),
		"its own thread, turn of another":    row(a, tb.id, "of b"),
		"a new row with the turn of another": {ID: id + "-new", ThreadID: a.ID, TurnID: tb.id, Kind: protocol.BlockKindToolCall, Seq: 3},
	} {
		if _, err := f.store.UpsertBlock(f.ctx, blk); err == nil {
			t.Errorf("%s: the row was written", name)
		}
	}
	if _, err := f.store.UpsertBlock(f.ctx, row(a, ta.id, "of a, longer")); err != nil {
		t.Errorf("its own thread can't update the row: %v", err)
	}
	blocks, err := f.store.ListBlocks(f.ctx, a.ID)
	if err != nil || len(blocks) != 1 || blocks[0].Output != "of a, longer" || blocks[0].TurnID != ta.id {
		t.Errorf("thread a has %+v, %v, want its one row", blocks, err)
	}
}

// Rows that crossed before the guard go back to the thread whose turn wrote them.
func TestRowsThatCrossedGoBackToTheirThread(t *testing.T) {
	f := newReplayFixture(t)
	a, b := f.thread(), f.thread()
	ta, tb := f.start(a), f.start(b)
	ta.say("words of a")
	ta.complete()
	migration, err := os.ReadFile("migrations/102_thread_blocks_own_turn.sql")
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(f.ctx, f.store.Pool(), func(tx pgx.Tx) error {
		for _, sql := range []string{
			`DROP TRIGGER trg_thread_blocks_own_turn_insert ON thread_blocks; DROP TRIGGER trg_thread_blocks_own_turn_update ON thread_blocks`,
			fmt.Sprintf(`INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload) VALUES ('tool-crossed-%s', '%s', '%s', 'tool_call', 9, '{"output": "output of b"}')`, tb.id, a.ID, tb.id),
			string(migration),
		} {
			if _, err := tx.Exec(f.ctx, sql); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, blocks := range map[string][]protocol.ChatBlock{"whole thread": f.read(a, 0).Blocks, "last turns": f.read(a, 5).Blocks} {
		if len(blocks) != 1 || blocks[0].Content != "words of a" {
			t.Errorf("thread a, %s: %+v, want only its own words", name, blocks)
		}
	}
	if blocks := f.read(b, 0).Blocks; len(blocks) != 1 || blocks[0].Output != "output of b" || blocks[0].TurnID != tb.id {
		t.Errorf("thread b: %+v, want its output back", blocks)
	}
}
