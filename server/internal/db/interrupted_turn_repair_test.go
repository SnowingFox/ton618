package db_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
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

// onWrite runs body on every write that when and table name, until drop is called.
func (f replayFixture) onWrite(name, when, table, body string) (drop func()) {
	f.t.Helper()
	exec := func(sql string) {
		f.t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql); err != nil {
			f.t.Fatal(err)
		}
	}
	exec(fmt.Sprintf(`CREATE FUNCTION %[1]s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN %[4]s RETURN NEW; END $$;
		CREATE TRIGGER %[1]s %[2]s ON %[3]s FOR EACH ROW EXECUTE FUNCTION %[1]s()`, name, when, table, body))
	return func() { exec(fmt.Sprintf(`DROP TRIGGER %[1]s ON %[2]s; DROP FUNCTION %[1]s()`, name, table)) }
}

// Storing the rebuilt turn is only a shortcut for later reads. When it fails, the page shows the same.
func TestAnInterruptedReplyShowsWhenItCannotBeStored(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.emit(protocol.StreamEvent{Type: "tool_call_started", CallID: lt.id, ToolName: "Bash"})
	lt.emit(protocol.StreamEvent{Type: "task_started", TaskID: "task-" + lt.id, Status: "running"})
	lt.say("Three crew ", "started.")
	f.interruptedByOlderServer(lt)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_blocks SET updated_at = NOW(), payload = jsonb_set(payload, '{task,summary}', '"reported later"') WHERE turn_id = $1 AND kind = 'task'`, lt.id); err != nil {
		t.Fatal(err)
	}
	next := f.start(th)
	next.say("Next")
	next.complete()

	readAll := func(name string, store *db.DB) (out [][]protocol.ChatBlock) {
		t.Helper()
		for _, limit := range []int{0, 6} {
			d, err := store.GetThreadDetailWindow(f.ctx, th.ID, db.ThreadDetailOptions{LimitTurns: limit})
			if err != nil {
				t.Fatalf("%s, limitTurns=%d: %v", name, limit, err)
			}
			if got := f.shown(d); got != "Three crew started.|Next" {
				t.Errorf("%s, limitTurns=%d: the page shows %q", name, limit, got)
			}
			out = append(out, d.Blocks)
		}
		page, err := store.ListThreadHistoryPage(f.ctx, th.ID, 2, 6, false)
		if err != nil {
			t.Fatalf("%s, history: %v", name, err)
		}
		return append(out, page.Blocks)
	}

	readOnly, err := db.Open(f.ctx, testdb.DSN(t)+"&default_transaction_read_only=on")
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	unstored := readAll("read-only database", readOnly)
	drop := f.onWrite("test_refuse_repair", "BEFORE INSERT", "thread_blocks", `RAISE EXCEPTION 'refused by the test';`)
	refused := readAll("refused row", f.store)
	drop()
	if through := f.blocksThroughSeq(lt.id); through != nil {
		t.Fatalf("the turn is marked %d without its rows", *through)
	}
	// The next read tries again, and from then on the rows say the same.
	readAll("first read that can store", f.store)
	if through := f.blocksThroughSeq(lt.id); through == nil || *through != -1 {
		t.Fatalf("the turn is not marked complete: %v", through)
	}
	stored := readAll("stored", f.store)
	for i, name := range []string{"all turns", "six turns", "history page"} {
		if !reflect.DeepEqual(unstored[i], stored[i]) || !reflect.DeepEqual(refused[i], stored[i]) {
			t.Errorf("%s: a read that could not store differs from the stored blocks\n unstored %+v\n stored   %+v", name, unstored[i], stored[i])
		}
	}
}

// A task can report after its turn was cut off. That row is newer than everything the turn's own events
// say, also when this server recorded how far the rows go.
func TestARepairKeepsATaskThatReportedLater(t *testing.T) {
	f := newReplayFixture(t)
	late := `UPDATE thread_blocks SET updated_at = clock_timestamp(), payload = jsonb_set(payload, '{task,output}', '"the whole output"') WHERE turn_id = '%s' AND kind = 'task'`
	setup := func() (protocol.Thread, liveTurn) {
		th := f.thread()
		lt := f.start(th)
		lt.emit(protocol.StreamEvent{Type: "task_started", TaskID: "task-" + lt.id, Status: "running"})
		lt.emit(protocol.StreamEvent{Type: "task_updated", TaskID: "task-" + lt.id, OutputDelta: "a piece"})
		lt.say("half a reply")
		if _, err := f.store.Pool().Exec(f.ctx, `UPDATE turns SET status = 'cancelled', error_code = 'server_restarted', completed_at = NOW() WHERE id = $1`, lt.id); err != nil {
			t.Fatal(err)
		}
		return th, lt
	}
	check := func(name string, th protocol.Thread) {
		t.Helper()
		for _, when := range []string{"first read", "later read"} {
			var text, output string
			for _, b := range f.read(th, 6).Blocks {
				text += b.Content
				if b.Task != nil {
					output = b.Task.Output
				}
			}
			if text != "half a reply" || output != "the whole output" {
				t.Errorf("%s, %s: text %q, task output %q", name, when, text, output)
			}
		}
	}

	th, lt := setup()
	if _, err := f.store.Pool().Exec(f.ctx, fmt.Sprintf(late, lt.id)); err != nil {
		t.Fatal(err)
	}
	check("reported before the read", th)

	// The report arrives between the repair's look at the rows and its write.
	th, lt = setup()
	drop := f.onWrite("test_late_report", "AFTER UPDATE OF blocks_through_seq", "turns", fmt.Sprintf(late, lt.id)+";")
	f.read(th, 6)
	drop()
	check("reported during the repair", th)
}

// The turn changes hands while a read waits to store it: a late completion wins, and a lock that is held
// on costs the read a moment, not its text.
func TestAReadLeavesATurnThatIsNoLongerCutShort(t *testing.T) {
	f := newReplayFixture(t)
	th := f.thread()
	lt := f.start(th)
	lt.say("older reply")
	f.interruptedByOlderServer(lt)
	tx, err := f.store.Pool().Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if _, err := tx.Exec(f.ctx, `UPDATE turns SET status = 'completed', error_code = '', completed_at = NOW() WHERE id = $1`, lt.id); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	f.wantShown("while the turn is locked", th, "older reply")
	if waited := time.Since(began); waited > 8*time.Second {
		t.Errorf("two reads waited %s for the lock", waited)
	}
	done := make(chan struct{})
	go func() { defer close(done); f.read(th, 6) }()
	for waiting := false; !waiting; time.Sleep(2 * time.Millisecond) {
		select {
		case <-done:
			t.Fatal("the read never waited for the turn")
		default:
		}
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, int32(tx.Conn().PgConn().PID())).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(f.ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	if through := f.blocksThroughSeq(lt.id); through != nil {
		t.Errorf("a completed turn was marked %d by a read", *through)
	}
	if rows, err := f.store.ListBlocks(f.ctx, th.ID); err != nil || len(rows) != 0 {
		t.Errorf("a completed turn got %d rows from a read, %v", len(rows), err)
	}
}
