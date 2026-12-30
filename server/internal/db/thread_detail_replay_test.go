package db_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A page reads a thread, then asks for every event after the read's latestSeq. Whenever the read
// happens, both together must show each word and each line of output exactly once (TON-357).

type replayFixture struct {
	t     *testing.T
	ctx   context.Context
	store *db.DB
}

func newReplayFixture(t *testing.T) replayFixture {
	return replayFixture{t: t, ctx: context.Background(), store: openTestDB(t)}
}

func (f replayFixture) thread() protocol.Thread {
	f.t.Helper()
	th, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: f.t.TempDir(),
		Title: "replay", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return th
}

// liveTurn is a turn whose harness events a test sends by hand.
type liveTurn struct {
	f    replayFixture
	id   string
	norm *turn.Normalizer
}

func (f replayFixture) start(th protocol.Thread) liveTurn {
	f.t.Helper()
	tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "go", Status: protocol.TurnStatusRunning})
	if err != nil {
		f.t.Fatal(err)
	}
	lt := liveTurn{f: f, id: tr.ID, norm: turn.NewNormalizer(f.store, nil, th, tr.ID, "", "")}
	lt.norm.StoreEveryPiece()
	lt.emit(protocol.StreamEvent{Type: "turn_started"})
	return lt
}

func (lt liveTurn) emit(events ...protocol.StreamEvent) {
	lt.f.t.Helper()
	for _, ev := range events {
		if _, err := lt.norm.Emit(lt.f.ctx, ev); err != nil {
			lt.f.t.Fatalf("emit %s: %v", ev.Type, err)
		}
	}
}

func (lt liveTurn) say(words ...string) {
	lt.f.t.Helper()
	for _, w := range words {
		lt.emit(protocol.StreamEvent{Type: "text_delta", Delta: w})
	}
}

func (lt liveTurn) complete() {
	lt.f.t.Helper()
	lt.norm.FlushDirty(lt.f.ctx)
	if _, err := lt.f.store.UpdateTurnStatus(lt.f.ctx, lt.id, protocol.TurnStatusCompleted, "", "", nil); err != nil {
		lt.f.t.Fatal(err)
	}
	lt.emit(protocol.StreamEvent{Type: "turn_completed"})
}

func (f replayFixture) read(th protocol.Thread, limitTurns int) protocol.ThreadDetail {
	f.t.Helper()
	d, err := f.store.GetThreadDetailWindow(f.ctx, th.ID, db.ThreadDetailOptions{LimitTurns: limitTurns})
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

// shown is what a page holds after the read and the events after it: per block, in the order the
// blocks begin. Deltas are appended to the block they name, like the web client does.
func (f replayFixture) shown(d protocol.ThreadDetail) string {
	f.t.Helper()
	var order []string
	content := map[string]string{}
	put := func(id, text string) {
		if _, ok := content[id]; !ok {
			order = append(order, id)
		}
		content[id] += text
	}
	for _, b := range d.Blocks {
		text := b.Content
		if s, ok := b.Output.(string); ok {
			text += s
		}
		if b.Task != nil {
			text += b.Task.Output
		}
		put(b.ID, text)
	}
	events, err := f.store.ListEventsAfterSeq(f.ctx, d.Thread.ID, d.LatestSeq, 2000)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, rec := range events {
		switch rec.Event.Type {
		case "text_delta", "thinking_delta":
			put(rec.Event.BlockID, rec.Event.Delta)
		case "tool_call_started", "task_started":
			put(rec.Event.BlockID, "")
		case "tool_call_delta", "task_updated":
			put(rec.Event.BlockID, rec.Event.OutputDelta)
		}
	}
	var parts []string
	for _, id := range order {
		if content[id] != "" {
			parts = append(parts, content[id])
		}
	}
	return strings.Join(parts, "|")
}

func (f replayFixture) wantShown(name string, th protocol.Thread, want string) {
	f.t.Helper()
	for _, limit := range []int{0, 6} {
		if got := f.shown(f.read(th, limit)); got != want {
			f.t.Errorf("%s, limitTurns=%d: the page shows %q, want %q", name, limit, got, want)
		}
	}
}

// M1: the server died in the middle of a reply. Its words are only in the event log.
func TestThreadDetailKeepsTheReplyOfAnInterruptedTurn(t *testing.T) {
	f := newReplayFixture(t)
	th, draining := f.thread(), f.thread()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: "c-" + lt.id, ToolName: "Bash"})
	lt.emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: "c-" + lt.id, ToolName: "Bash", Output: "ok"})
	lt.emit(protocol.StreamEvent{Type: "thinking_delta", Delta: "hm"}, protocol.StreamEvent{Type: "thinking_done"})
	lt.say("Three crew ", "started.")
	other := f.start(draining)
	other.say("still ")

	f.wantShown("while the turn runs", th, "ok|hm|Three crew started.")
	if _, err := f.store.ReconcileOrphanedActiveStateExcluding(f.ctx, []string{draining.ID}); err != nil {
		t.Fatal(err)
	}
	f.wantShown("after the restart", th, "ok|hm|Three crew started.")
	d := f.read(th, 6)
	if got := d.Turns[0]; got.Status != protocol.TurnStatusCancelled || got.ErrorCode != "server_restarted" {
		t.Errorf("interrupted turn = %s %q, want cancelled server_restarted", got.Status, got.ErrorCode)
	}
	for _, b := range d.Blocks {
		if b.Streaming != nil && *b.Streaming {
			t.Errorf("block %s of an ended turn still streams", b.ID)
		}
	}

	next := f.start(th)
	next.say("Next")
	next.complete()
	f.wantShown("after another turn", th, "ok|hm|Three crew started.|Next")

	// The turn a draining server still runs goes on untouched.
	other.say("going")
	f.wantShown("the draining turn", draining, "still going")
	if got := f.read(draining, 6).Turns[0].Status; got != protocol.TurnStatusRunning {
		t.Errorf("the draining turn is %s, want running", got)
	}
}

// M2: a task row that starts after unstored text says nothing about that text.
func TestThreadDetailKeepsTextBeforeALateTaskRow(t *testing.T) {
	f := newReplayFixture(t)
	for _, late := range []string{"task_updated", "task_completed", "task_started"} {
		th := f.thread()
		lt := f.start(th)
		lt.say("first ")
		lt.emit(protocol.StreamEvent{Type: late, TaskID: "late-" + lt.id, Status: "stopped"})
		// A started task ends the text block before it; the other two don't.
		want := "first "
		f.wantShown(late, th, want)
		lt.say("second")
		if late == "task_started" {
			want += "|"
		}
		f.wantShown(late+" and more text", th, want+"second")
		lt.complete()
		f.wantShown(late+" and the end", th, want+"second")
	}
}

// M3: the turn ends, or the next one starts, while the read is between two of its queries.
func TestThreadDetailIsOneMoment(t *testing.T) {
	f := newReplayFixture(t)
	reader := openTestDB(t)
	during := func(th protocol.Thread, limit int, act func()) protocol.ThreadDetail {
		t.Helper()
		ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
		defer cancel()
		// Locking turn_usage holds the read after it loaded the turns, before it loads the blocks.
		tx, err := f.store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(ctx, `LOCK TABLE turn_usage IN ACCESS EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		type result struct {
			d   protocol.ThreadDetail
			err error
		}
		done := make(chan result, 1)
		go func() {
			d, err := reader.GetThreadDetailWindow(ctx, th.ID, db.ThreadDetailOptions{LimitTurns: limit})
			done <- result{d, err}
		}()
		for waiting := false; !waiting; time.Sleep(2 * time.Millisecond) {
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE relation = 'turn_usage'::regclass AND NOT granted
				AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
		}
		act()
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		res := <-done
		if res.err != nil {
			t.Fatal(res.err)
		}
		return res.d
	}
	for _, limit := range []int{0, 6} {
		th := f.thread()
		lt := f.start(th)
		lt.say("first ")
		d := during(th, limit, func() { lt.say("last."); lt.complete() })
		if got := f.shown(d); got != "first last." {
			t.Errorf("limitTurns=%d, the turn ends during the read: the page shows %q", limit, got)
		}
		d = during(th, limit, func() { lt = f.start(th); lt.say("new turn") })
		if got := f.shown(d); got != "first last.|new turn" {
			t.Errorf("limitTurns=%d, a turn starts during the read: the page shows %q", limit, got)
		}
		lt.complete()
	}
}

// M4: output that is stored while a reply still streams must not come back in the replay.
func TestThreadDetailShowsStoredOutputOnce(t *testing.T) {
	f := newReplayFixture(t)
	for _, kind := range []string{"task", "tool"} {
		th := f.thread()
		lt := f.start(th)
		if kind == "task" {
			lt.emit(protocol.StreamEvent{Type: "task_started", TaskID: lt.id, Status: "running"})
			lt.say("reply")
			lt.emit(protocol.StreamEvent{Type: "task_updated", TaskID: lt.id, Status: "running", OutputDelta: "line1."})
		} else {
			lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
			lt.say("reply")
			lt.emit(protocol.StreamEvent{Type: "tool_call_delta", CallID: lt.id, OutputDelta: "line1."})
			f.wantShown("unfinished tool", th, "line1.|reply")
			lt.emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: lt.id, Status: "completed"})
		}
		f.wantShown(kind, th, "line1.|reply")
		lt.complete()
		f.wantShown(kind+" after the end", th, "line1.|reply")
	}
}

// M5: a read of a long running turn costs about what it costs without the unsaved part.
func TestThreadDetailReadOfALongTurnIsCheap(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	const pieces = 2000
	piece := "1234567890abcdef"
	for range pieces {
		lt.emit(protocol.StreamEvent{Type: "thinking_delta", Delta: piece})
	}
	lt.emit(protocol.StreamEvent{Type: "thinking_done"})
	lt.say("now")
	want := strings.Repeat(piece, pieces) + "|now"
	if got := f.shown(f.read(th, 6)); got != want {
		t.Fatalf("the page shows %d characters, want %d", len(got), len(want))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 5 {
		f.read(th, 6)
	}
	runtime.ReadMemStats(&after)
	if mib := float64(after.TotalAlloc-before.TotalAlloc) / 5 / (1 << 20); mib > 4 {
		t.Errorf("one read allocates %.1f MiB, want at most 4", mib)
	}
}

// Reads at every step of a mixed turn, from another connection pool like a second server's.
func TestThreadDetailIsCompleteAfterEveryEvent(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	tool, task := "tool-"+lt.id, "task-"+lt.id
	steps := []struct {
		ev   protocol.StreamEvent
		want string
	}{
		{protocol.StreamEvent{Type: "thinking_delta", Delta: "a"}, "a"},
		{protocol.StreamEvent{Type: "thinking_delta", Delta: "b"}, "ab"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "c"}, "ab|c"},
		{protocol.StreamEvent{Type: "tool_call_started", CallID: tool, ToolName: "Bash"}, "ab|c"},
		{protocol.StreamEvent{Type: "tool_call_delta", CallID: tool, OutputDelta: "d"}, "ab|c|d"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "e"}, "ab|c|d|e"},
		{protocol.StreamEvent{Type: "tool_call_delta", CallID: tool, OutputDelta: "f"}, "ab|c|df|e"},
		{protocol.StreamEvent{Type: "task_started", TaskID: task, Status: "running"}, "ab|c|df|e"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "g"}, "ab|c|df|e|g"},
		{protocol.StreamEvent{Type: "task_updated", TaskID: task, OutputDelta: "h"}, "ab|c|df|e|h|g"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "i"}, "ab|c|df|e|h|gi"},
		{protocol.StreamEvent{Type: "tool_call_completed", CallID: tool}, "ab|c|df|e|h|gi"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "j"}, "ab|c|df|e|h|gij"},
		{protocol.StreamEvent{Type: "task_completed", TaskID: task, Summary: "done"}, "ab|c|df|e|h|gij"},
		{protocol.StreamEvent{Type: "turn_steered", SteerID: "s-" + lt.id, SteerText: "and this"}, "ab|c|df|e|h|gij"},
		{protocol.StreamEvent{Type: "text_delta", Delta: "k"}, "ab|c|df|e|h|gij|k"},
	}
	for i, step := range steps {
		lt.emit(step.ev)
		f.wantShown(fmt.Sprintf("step %d, %s", i, step.ev.Type), th, step.want)
	}
	lt.complete()
	f.wantShown("the end", th, "ab|c|df|e|h|gij|k")
}

// Events of one turn come from several goroutines (the harness, a stop button, a steer).
func TestThreadDetailIsCompleteWithConcurrentEvents(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	const words, tasks = 300, 40
	var writers, readers sync.WaitGroup
	writers.Go(func() {
		for i := range words {
			lt.say(fmt.Sprintf("w%d ", i))
		}
	})
	writers.Go(func() {
		for i := range tasks {
			lt.emit(protocol.StreamEvent{Type: "task_completed", TaskID: fmt.Sprintf("t%d-%s", i, lt.id), Status: "stopped"})
		}
	})
	stop := make(chan struct{})
	readers.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			// What the read misses may arrive later; what it holds must be a gapless beginning.
			d := f.read(th, 6)
			var text string
			for _, b := range d.Blocks {
				text += b.Content
			}
			var want strings.Builder
			for i := range strings.Count(text, " ") {
				fmt.Fprintf(&want, "w%d ", i)
			}
			if text != want.String() {
				t.Errorf("a read at %d holds a reply with a gap: %q", d.LatestSeq, text)
				return
			}
		}
	})
	writers.Wait()
	close(stop)
	readers.Wait()
	d := f.read(th, 6)
	if got := strings.Count(f.shown(d), "w"); got != words {
		t.Errorf("the page shows %d words, want %d", got, words)
	}
}

// The blocks and the event they reach are stored together or not at all.
func TestStoreTurnBlocksIsAllOrNothing(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.say("hello ")
	good := protocol.ChatBlock{ID: "good-" + lt.id, ThreadID: th.ID, TurnID: lt.id, Kind: protocol.BlockKindText, Seq: 2, Content: "hello "}
	bad := protocol.ChatBlock{ID: "bad-" + lt.id, ThreadID: "no-such-thread", TurnID: lt.id, Kind: protocol.BlockKindText, Seq: 3}
	if err := f.store.StoreTurnBlocks(f.ctx, lt.id, []protocol.ChatBlock{good, bad}, 2, false); err == nil {
		t.Fatal("a block of an unknown thread was stored")
	}
	if blocks, err := f.store.ListBlocks(f.ctx, th.ID); err != nil || len(blocks) != 0 {
		t.Fatalf("%d blocks stored, %v, want none", len(blocks), err)
	}
	f.wantShown("after the failed store", th, "hello ")
}

// An older server still runs the turn during a hot reload: it stores text only when a block ends and
// records nothing about what its rows contain.
func TestThreadDetailOfATurnAnOlderServerRuns(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	before := f.start(th)
	before.say("before")
	before.complete()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
	lt.emit(protocol.StreamEvent{Type: "tool_call_completed", CallID: lt.id, Output: "ok"})
	lt.say("Three crew ", "started.")
	older := func() {
		t.Helper()
		for _, sql := range []string{
			`UPDATE turns SET blocks_through_seq = NULL WHERE id = $1`,
			`DELETE FROM thread_blocks WHERE turn_id = $1 AND kind = 'text'`,
		} {
			if _, err := f.store.Pool().Exec(f.ctx, sql, lt.id); err != nil {
				t.Fatal(err)
			}
		}
	}
	older()
	f.wantShown("while it runs", th, "before|ok|Three crew started.")
	if got := f.shown(f.read(th, 1)); got != "ok|Three crew started." {
		t.Errorf("limitTurns=1: the page shows %q", got)
	}
	if _, err := f.store.ReconcileOrphanedTurns(f.ctx, map[string]string{th.ID: ""}); err != nil {
		t.Fatal(err)
	}
	f.wantShown("after it died", th, "before|ok|Three crew started.")
	blocks, err := f.store.ListBlocks(f.ctx, th.ID)
	if err != nil || len(blocks) != 3 || blocks[2].Content != "Three crew started." {
		t.Fatalf("the interrupted reply is not in the rows: %d blocks, %v", len(blocks), err)
	}
}

// The last store of a turn failed: the rows are behind, and every kind of read still shows it all.
func TestThreadHistoryPageAppliesUnstoredEvents(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.say("whole ")
	through := f.read(th, 0).LatestSeq
	lt.say("reply")
	lt.complete()
	next := f.start(th)
	next.say("next")
	next.complete()
	if _, err := f.store.Pool().Exec(f.ctx, `
		WITH t AS (UPDATE turns SET blocks_through_seq = $2 WHERE id = $1)
		UPDATE thread_blocks SET payload = jsonb_set(payload, '{content}', '"whole "'), updated_at = NOW() - INTERVAL '1 hour' WHERE turn_id = $1`, lt.id, through); err != nil {
		t.Fatal(err)
	}
	f.wantShown("detail", th, "whole reply|next")
	page, err := f.store.ListThreadHistoryPage(f.ctx, th.ID, 2, 6, false)
	if err != nil || len(page.Blocks) != 1 || page.Blocks[0].Content != "whole reply" {
		t.Fatalf("history page: %+v, %v", page.Blocks, err)
	}
}

// A turn whose process is gone is cancelled from the page, without a restart.
func TestCancellingAStaleTurnKeepsItsReply(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
	lt.say("half a ", "reply")
	for _, sql := range []string{
		`UPDATE threads SET status = 'running', last_turn_id = $2 WHERE id = $1`,
		`UPDATE turns SET status = 'running' WHERE thread_id = $1 AND id = $2`,
	} {
		if _, err := f.store.Pool().Exec(f.ctx, sql, th.ID, lt.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := turn.NewCoordinator(f.store, nil, nil, nil, nil).ReconcileStaleRunningThread(f.ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	f.wantShown("after the cancel", th, "half a reply")
	d := f.read(th, 6)
	if d.Turns[0].Status != protocol.TurnStatusCancelled {
		t.Errorf("the turn is %s, want cancelled", d.Turns[0].Status)
	}
	for _, b := range d.Blocks {
		if b.Kind == protocol.BlockKindToolCall && b.Status != string(protocol.ToolCallCancelled) {
			t.Errorf("the tool is %s, want cancelled", b.Status)
		}
	}
}
