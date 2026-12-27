package db_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// shortening is a chat whose turns ended long ago, and what is left of its log.
type shortening struct {
	replayFixture
	th protocol.Thread
}

// TestShortening has a schema of its own: a round looks at every chat of its database, also at those of other tests.
func TestShortening(t *testing.T) {
	ctx := context.Background()
	admin, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("ton562_%d", time.Now().UnixNano())
	if _, err := admin.Pool().Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Pool().Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	dsn := testdb.DSN(t)
	if strings.Contains(dsn, "?") {
		dsn += "&search_path=" + schema
	} else {
		dsn += "?search_path=" + schema
	}
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]func(shortening){
		"takes only pieces of old turns": takesOnlyPiecesOfOldTurns,
		"leaves what is not sure":        leavesWhatIsNotSure,
		"waits for a locked turn":        waitsForALockedTurn,
		"keeps nobody waiting":           keepsNobodyWaiting,
		"only one server":                onlyOneServer,
	} {
		t.Run(name, func(t *testing.T) {
			f := replayFixture{t: t, ctx: ctx, store: store}
			t.Cleanup(func() { shortening{replayFixture: f}.exec(`DELETE FROM threads`) }) // a round counts every chat there is
			test(shortening{f, f.thread()})
		})
	}
}

func (s shortening) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.store.Pool().Exec(s.ctx, sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

// answer is a turn with 7 pieces: 2 of a thought, 3 of a text, 2 of a tool's input.
func (s shortening) answer() liveTurn {
	turn := s.start(s.th)
	turn.emit(protocol.StreamEvent{Type: "thinking_delta", Delta: "h"}, protocol.StreamEvent{Type: "thinking_delta", Delta: "m"})
	turn.say("Hello ", "you ", "there")
	turn.emit(
		protocol.StreamEvent{Type: "tool_call_started", CallID: turn.id, ToolName: "Bash"},
		protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, InputDelta: `{"command":`},
		protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, InputDelta: `"ls"}`},
		protocol.StreamEvent{Type: "tool_call_delta", CallID: turn.id, OutputDelta: "a file"},
		protocol.StreamEvent{Type: "tool_call_completed", CallID: turn.id, Status: "completed", Output: "a file"},
	)
	return turn
}

func (s shortening) old() liveTurn {
	turn := s.answer()
	turn.complete()
	s.exec(`UPDATE turns SET completed_at = NOW() - INTERVAL '4 days' WHERE id = $1`, turn.id)
	return turn
}

func (s shortening) shorten() db.ShortenedLogs {
	s.t.Helper()
	out, ran, err := s.store.ShortenEventLogs(s.ctx, time.Now().Add(-72*time.Hour), time.Minute)
	if err != nil || !ran {
		s.t.Fatalf("ran %t: %v", ran, err)
	}
	return out
}

func (s shortening) events(turn liveTurn) (n int) {
	s.t.Helper()
	if err := s.store.Pool().QueryRow(s.ctx, `SELECT count(*) FROM thread_events WHERE turn_id = $1`, turn.id).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s shortening) through() (seq int64) {
	s.t.Helper()
	if err := s.store.Pool().QueryRow(s.ctx, `SELECT events_shortened_through FROM threads WHERE id = $1`, s.th.ID).Scan(&seq); err != nil {
		s.t.Fatal(err)
	}
	return seq
}

func (s shortening) chat() string {
	s.t.Helper()
	d := s.read(s.th, 0)
	raw, err := json.Marshal([]any{d.Turns, d.Blocks, d.LatestSeq})
	if err != nil {
		s.t.Fatal(err)
	}
	return string(raw)
}

// Three days after a turn the pieces of its answer go, and only they. The chat is the same to the last letter (TON-562).
func takesOnlyPiecesOfOldTurns(s shortening) {
	t := s.t
	first, differs, last := s.old(), s.old(), s.old()
	s.exec(`UPDATE thread_blocks SET payload = jsonb_set(payload, '{content}', '"Hello"') WHERE turn_id = $1 AND kind = 'text'`, differs.id)
	s.exec(`UPDATE turns SET blocks_through_seq = NULL WHERE id = $1`, first.id) // an older server didn't say what it stored
	recent := s.answer()
	recent.complete()
	running := s.answer()
	before := map[string]int{}
	turns := map[string]liveTurn{"first": first, "differs": differs, "last": last, "recent": recent, "running": running}
	for name, turn := range turns {
		before[name] = s.events(turn)
	}
	chat := s.chat()
	if done := s.shorten(); done.Turns != 2 || done.Kept != 1 || done.Pieces != 14 || done.Unfinished {
		t.Errorf("%+v", done)
	}
	for name, turn := range turns {
		want := before[name]
		if name == "first" || name == "last" {
			want -= 7
		}
		if got := s.events(turn); got != want {
			t.Errorf("%s: %d events, want %d", name, got, want)
		}
	}
	var pieces, printed int
	if err := s.store.Pool().QueryRow(s.ctx, `SELECT count(*) FILTER (WHERE event_type IN ('text_delta', 'thinking_delta') OR payload ? 'inputDelta'), count(*) FILTER (WHERE payload ? 'outputDelta') FROM thread_events WHERE turn_id = $1`, first.id).Scan(&pieces, &printed); err != nil {
		t.Fatal(err)
	}
	if pieces != 0 || printed != 1 {
		t.Errorf("%d pieces left, %d events of what the tool printed", pieces, printed)
	}
	if s.chat() != chat {
		t.Error("the chat is different")
	}
	// Nobody puts a shortened turn together from its events again.
	if err := s.store.StoreUnstoredEvents(s.ctx, first.id); err != nil {
		t.Fatal(err)
	}
	if s.chat() != chat {
		t.Error("the chat is different after a repair")
	}
	// Whoever has seen everything that went can catch up, and nobody else.
	through := s.through()
	missed, err := s.store.ListEventsAfterSeq(s.ctx, s.th.ID, through, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i, ev := range missed {
		if ev.Seq != through+int64(i)+1 {
			t.Fatalf("event %d is missing after %d", through+int64(i)+1, through)
		}
	}
	if done := s.shorten(); done.Turns != 0 || done.Pieces != 0 {
		t.Errorf("a second round: %+v", done)
	}
	running.complete()
}

// What isn't sure to be stored stays, whatever comes after it.
func leavesWhatIsNotSure(s shortening) {
	t := s.t
	for name, spoil := range map[string]string{
		"its blocks were never completed": `UPDATE turns SET blocks_through_seq = 5 WHERE id = $1`,
		"cut by a restart":                `UPDATE turns SET status = 'cancelled', error_code = 'server_restarted', blocks_through_seq = NULL WHERE id = $1`,
		"a block is missing":              `DELETE FROM thread_blocks WHERE turn_id = $1 AND kind = 'text'`,
		"it still runs":                   `UPDATE turns SET status = 'running' WHERE id = $1`,
		"nobody knows when it ended":      `UPDATE turns SET completed_at = NULL WHERE id = $1`,
	} {
		s := shortening{s.replayFixture, s.replayFixture.thread()}
		turn := s.old()
		s.exec(spoil, turn.id)
		events := s.events(turn)
		if s.shorten(); s.events(turn) != events || s.through() != 0 {
			t.Errorf("%s: %d of %d events left, mark %d", name, s.events(turn), events, s.through())
		}
	}
}

// Somebody holds a turn: the round goes on with other chats, and this one waits with its later turns too, because the mark
// may not pass a turn that wasn't looked at.
func waitsForALockedTurn(s shortening) {
	t := s.t
	first, second := s.old(), s.old()
	other := shortening{s.replayFixture, s.replayFixture.thread()}
	elsewhere := other.old()
	n1, n2, n3 := s.events(first), s.events(second), s.events(elsewhere)
	tx, err := s.store.Pool().Begin(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(s.ctx, `SELECT 1 FROM turns WHERE id = $1 FOR UPDATE`, first.id); err != nil {
		t.Fatal(err)
	}
	if done := s.shorten(); !done.Unfinished {
		t.Errorf("%+v", done)
	}
	if s.events(first) != n1 || s.events(second) != n2 || s.through() != 0 || s.events(elsewhere) != n3-7 {
		t.Errorf("first %d of %d, second %d of %d, elsewhere %d of %d", s.events(first), n1, s.events(second), n2, s.events(elsewhere), n3)
	}
	if err := tx.Rollback(s.ctx); err != nil {
		t.Fatal(err)
	}
	if done := s.shorten(); done.Turns != 2 || done.Unfinished {
		t.Errorf("after that: %+v", done)
	}
}

// An answer goes on, and other people write, while the logs are shortened.
func keepsNobodyWaiting(s shortening) {
	t := s.t
	for range 12 {
		s.old()
	}
	live := s.answer()
	ctx, stop := context.WithCancel(s.ctx)
	slowest, stopped := time.Duration(0), make(chan struct{})
	go func() {
		defer close(stopped)
		for ctx.Err() == nil {
			began := time.Now()
			ev := protocol.StreamEvent{Type: "text_delta", TurnID: live.id, BlockID: "x", Delta: "x"}
			if _, err := s.store.AppendEvent(s.ctx, s.th.ID, live.id, ev.Type, ev); err != nil {
				t.Error(err)
				return
			}
			slowest = max(slowest, time.Since(began))
		}
	}()
	done := s.shorten()
	stop()
	<-stopped
	if done.Turns != 12 || done.Unfinished || slowest > 2*time.Second {
		t.Errorf("%+v, the slowest event took %s", done, slowest)
	}
}

// Two servers share a database while one takes over from the other.
func onlyOneServer(s shortening) {
	t := s.t
	turn := s.old()
	events := s.events(turn)
	conn, err := s.store.Pool().Acquire(s.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(s.ctx, `SELECT pg_advisory_lock(618000562)`); err != nil {
		t.Fatal(err)
	}
	_, ran, err := s.store.ShortenEventLogs(s.ctx, time.Now(), time.Minute)
	if err != nil || ran || s.events(turn) != events {
		t.Errorf("ran %t, %v, %d of %d events left", ran, err, s.events(turn), events)
	}
	if _, err := conn.Exec(s.ctx, `SELECT pg_advisory_unlock(618000562)`); err != nil {
		t.Fatal(err)
	}
}
