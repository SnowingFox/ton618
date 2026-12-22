package db_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// interruptedByOlderServer makes lt look like a turn that a server without migration 094 ran and then
// cancelled at its restart two days ago, before the upgrade or during a rollback: the text is only in
// the event log and nothing says what the rows contain.
func (f replayFixture) interruptedByOlderServer(lt liveTurn) time.Time {
	f.t.Helper()
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	for _, sql := range []string{
		`UPDATE turns SET status = 'cancelled', error_code = 'server_restarted', completed_at = $2, blocks_through_seq = NULL WHERE id = $1`,
		`UPDATE thread_blocks SET updated_at = $2, payload = jsonb_set(payload, '{status}', '"cancelled"') WHERE turn_id = $1 AND kind = 'tool_call'`,
		`UPDATE thread_events SET created_at = $2::timestamptz - INTERVAL '1 minute' WHERE turn_id = $1`,
		`DELETE FROM thread_blocks WHERE turn_id = $1 AND kind = 'text' AND $2::timestamptz IS NOT NULL`,
	} {
		if _, err := f.store.Pool().Exec(f.ctx, sql, lt.id, at); err != nil {
			f.t.Fatal(err)
		}
	}
	return at
}

func (f replayFixture) blocksThroughSeq(turnID string) *int64 {
	f.t.Helper()
	var through *int64
	if err := f.store.Pool().QueryRow(f.ctx, `SELECT blocks_through_seq FROM turns WHERE id = $1`, turnID).Scan(&through); err != nil {
		f.t.Fatal(err)
	}
	return through
}

// M1: a restart of an older server lost the text of an interrupted turn from the page, but not from the
// event log. The first read brings it back for good.
func TestReadRepairsATurnInterruptedByAnOlderServer(t *testing.T) {
	f := newReplayFixture(t)
	reads := map[string]func(protocol.Thread) []protocol.ChatBlock{
		"all turns": func(th protocol.Thread) []protocol.ChatBlock { return f.read(th, 0).Blocks },
		"six turns": func(th protocol.Thread) []protocol.ChatBlock { return f.read(th, 6).Blocks },
		"history page": func(th protocol.Thread) []protocol.ChatBlock {
			page, err := f.store.ListThreadHistoryPage(f.ctx, th.ID, 3, 6, false)
			if err != nil {
				t.Fatal(err)
			}
			return page.Blocks
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			f := f
			f.t = t
			th := f.thread()
			// Ended normally before 094, with a row missing for whatever reason: not ours to touch.
			other := f.start(th)
			other.say("gone")
			other.complete()
			if _, err := f.store.Pool().Exec(f.ctx, `WITH t AS (UPDATE turns SET blocks_through_seq = NULL WHERE id = $1) DELETE FROM thread_blocks WHERE turn_id = $1`, other.id); err != nil {
				t.Fatal(err)
			}
			lt := f.start(th)
			lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
			lt.emit(protocol.StreamEvent{Type: "task_started", TaskID: "task-" + lt.id, Status: "running"})
			lt.say("Three crew ", "started.")
			at := f.interruptedByOlderServer(lt)
			// The next session reported how the task ended, after the interruption.
			if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_blocks SET updated_at = NOW(), payload = jsonb_set(payload, '{task,summary}', '"reported later"') WHERE turn_id = $1 AND kind = 'task'`, lt.id); err != nil {
				t.Fatal(err)
			}
			next := f.start(th)
			next.say("Next")
			next.complete()

			// Several people open the thread at once.
			var wg sync.WaitGroup
			for range 4 {
				wg.Go(func() { read(th) })
			}
			wg.Wait()
			var text, tool, task protocol.ChatBlock
			for _, b := range read(th) {
				if b.TurnID == other.id {
					t.Errorf("the turn that ended normally was rebuilt: %+v", b)
				}
				if b.TurnID != lt.id {
					continue
				}
				switch b.Kind {
				case protocol.BlockKindText:
					text = b
				case protocol.BlockKindToolCall:
					tool = b
				case protocol.BlockKindTask:
					task = b
				}
			}
			if text.Content != "Three crew started." || (text.Streaming != nil && *text.Streaming) {
				t.Fatalf("the interrupted reply is %q", text.Content)
			}
			if got, err := time.Parse(time.RFC3339Nano, text.CreatedAt); err != nil || !got.Equal(at.Add(-time.Minute)) {
				t.Errorf("the reply is dated %s, want its first word at %s", text.CreatedAt, at.Add(-time.Minute))
			}
			if tool.Status != string(protocol.ToolCallCancelled) {
				t.Errorf("the tool is %q, want cancelled", tool.Status)
			}
			if task.Task == nil || task.Task.Summary != "reported later" {
				t.Errorf("a change made after the interruption was overwritten: %+v", task.Task)
			}
			if through := f.blocksThroughSeq(other.id); through != nil {
				t.Errorf("the turn that ended normally was marked: %d", *through)
			}

			// Never looked at again: a row changed by hand stays as it is.
			if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_blocks SET payload = jsonb_set(payload, '{content}', '"by hand"') WHERE id = $1`, text.ID); err != nil {
				t.Fatal(err)
			}
			for _, b := range read(th) {
				if b.ID == text.ID && b.Content != "by hand" {
					t.Errorf("a repaired turn was rebuilt again: %q", b.Content)
				}
			}
		})
	}
}

// A rollback: this server ran the turn, an older one cancelled it at its restart. The rows say how far
// they go, so only the rest is added, once.
func TestReadRepairsATurnInterruptedDuringARollback(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
	lt.emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: lt.id, Output: "ok"})
	lt.say("half a ", "reply")
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE turns SET status = 'cancelled', error_code = 'server_restarted', completed_at = NOW() WHERE id = $1`, lt.id); err != nil {
		t.Fatal(err)
	}
	f.wantShown("after the upgrade", th, "ok|half a reply")
	rows, err := f.store.ListBlocks(f.ctx, th.ID)
	if err != nil || len(rows) != 2 || rows[1].Content != "half a reply" {
		t.Fatalf("the reply is not in the rows after a read: %d rows, %v", len(rows), err)
	}
}

// A turn interrupted from now on is completed at startup; no read rebuilds it later.
func TestATurnThisServerInterruptedIsNotRebuiltAgain(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.say("half a reply")
	if _, err := f.store.ReconcileOrphanedActiveStateForThreads(f.ctx, []string{th.ID}); err != nil {
		t.Fatal(err)
	}
	f.wantShown("after the restart", th, "half a reply")
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_blocks SET payload = jsonb_set(payload, '{content}', '"by hand"') WHERE turn_id = $1`, lt.id); err != nil {
		t.Fatal(err)
	}
	f.wantShown("later", th, "by hand")
}

// Open pages with older web code read a tool's input without checking that it is there.
func TestAStoredToolAlwaysHasAnInput(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
	check := func(name string) {
		t.Helper()
		raw, err := json.Marshal(f.read(th, 6).Blocks)
		if err != nil || !strings.Contains(string(raw), `"input":{}`) {
			t.Errorf("%s: no empty input in %s, %v", name, raw, err)
		}
	}
	check("new row")
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_blocks SET payload = payload - 'input' WHERE turn_id = $1`, lt.id); err != nil {
		t.Fatal(err)
	}
	check("row from before")
}
