package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// rebootFixture is a server's own computer. Its last server is gone and has written nothing down.
type rebootFixture struct {
	t     *testing.T
	store *db.DB
	boot  string
}

func newRebootFixture(t *testing.T) *rebootFixture {
	f := &rebootFixture{t: t, store: openTestDB(t), boot: uuid.NewString()}
	f.exec(`UPDATE turns SET status = 'cancelled' WHERE status IN ('queued', 'running')`)
	f.exec(`DELETE FROM turns_to_continue`)
	f.starts(f.boot)
	return f
}

func (f *rebootFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *rebootFixture) starts(boot string) {
	f.t.Helper()
	if _, err := f.store.ReconcileAtStart(context.Background(), nil, db.ServerStart{BootID: boot, GoOn: true}); err != nil {
		f.t.Fatal(err)
	}
}

// works is a thread whose agent has already done something in the turn that runs.
func (f *rebootFixture) works() protocol.TurnRecord {
	f.t.Helper()
	ctx := context.Background()
	th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, CreatedByUserID: db.DefaultUserID,
		Title: "t", Harness: protocol.HarnessClaudeCode, HarnessSessionID: "session"})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), th.ID) })
	tr, err := f.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.store.UpsertBlock(ctx, protocol.ChatBlock{ID: "tool-" + tr.ID, ThreadID: th.ID, TurnID: tr.ID, Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "running"}); err != nil {
		f.t.Fatal(err)
	}
	return tr
}

// after says whether the thread of a turn goes on by itself, whether its agent is known to have ended, and whether
// the next agent there is told that the last run was cut.
func (f *rebootFixture) after(tr protocol.TurnRecord) (goesOn, ended, told bool) {
	f.t.Helper()
	if err := f.store.Pool().QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM turns_to_continue c WHERE c.turn_id = u.id AND c.user_id = $2), COALESCE(u.agent_stopped, FALSE), t.warn_after_cut
		FROM turns u JOIN threads t ON t.id = u.thread_id WHERE u.id = $1 AND u.status = 'cancelled'`, tr.ID, db.DefaultUserID).Scan(&goesOn, &ended, &told); err != nil {
		f.t.Fatal(err)
	}
	return goesOn, ended, told
}

// The computer was restarted: every agent on it is gone, so what they worked on goes on (TON-514). After a crash of the
// server alone an agent may still live, and then nothing goes on by itself.
func TestThreadsGoOnAfterAReboot(t *testing.T) {
	for name, tc := range map[string]struct {
		next   func(f *rebootFixture) string
		goesOn bool
	}{
		"a reboot":                       {func(*rebootFixture) string { return uuid.NewString() }, true},
		"only the server crashed":        {func(f *rebootFixture) string { return f.boot }, false},
		"the computer doesn't say":       {func(*rebootFixture) string { return "" }, false},
		"the last server didn't note it": {func(f *rebootFixture) string { f.exec(`UPDATE nodes SET boot_id = ''`); return uuid.NewString() }, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRebootFixture(t)
			tr := f.works()
			f.starts(tc.next(f))
			if goesOn, ended, told := f.after(tr); goesOn != tc.goesOn || ended != tc.goesOn || !told {
				t.Errorf("goes on %v, agent ended %v, told %v, want %v, %v and told", goesOn, ended, told, tc.goesOn, tc.goesOn)
			}
		})
	}
}

// After a reboot too, some wait for a person.
func TestWhoWaitsForAPersonAfterAReboot(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(f *rebootFixture, tr protocol.TurnRecord)
		ended  bool // its agent ran on the computer that was restarted
	}{
		"somebody pressed Stop": {func(f *rebootFixture, tr protocol.TurnRecord) {
			if err := f.store.DontContinue(context.Background(), tr.ThreadID); err != nil {
				f.t.Fatal(err)
			}
		}, true},
		"its agent had not begun": {func(f *rebootFixture, tr protocol.TurnRecord) {
			f.exec(`UPDATE thread_blocks SET payload = payload || jsonb_build_object('toolName', $2::text) WHERE turn_id = $1`, tr.ID, protocol.RuntimeCLIToolName)
		}, true},
		"a chat wrote into it": {func(f *rebootFixture, tr protocol.TurnRecord) {
			if _, err := f.store.UpsertBlock(context.Background(), protocol.ChatBlock{ID: "steer-" + tr.ID, ThreadID: tr.ThreadID, TurnID: tr.ID, Kind: protocol.BlockKindSteer,
				Source: &protocol.MessageSource{Kind: protocol.MessageSourceConnector, Via: "lark", ConversationID: "c1"}}); err != nil {
				f.t.Fatal(err)
			}
		}, true},
		"days ago": {func(f *rebootFixture, tr protocol.TurnRecord) {
			f.exec(`UPDATE thread_blocks SET updated_at = NOW() - INTERVAL '25 hours' WHERE turn_id = $1`, tr.ID)
		}, true},
		"on another computer": {func(f *rebootFixture, tr protocol.TurnRecord) {
			id := uuid.NewString()
			f.exec(`INSERT INTO nodes (id, workspace_id, name, kind) VALUES ($1, $2, 'laptop', 'device')`, id, db.DefaultWorkspaceID)
			f.exec(`INSERT INTO execution_targets (id, workspace_id, node_id, kind, name) VALUES ($1, $2, $1, 'local', 'laptop')`, id, db.DefaultWorkspaceID)
			f.exec(`UPDATE threads SET target_id = $2 WHERE id = $1`, tr.ThreadID, id)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRebootFixture(t)
			tr := f.works()
			tc.change(f, tr)
			f.starts(uuid.NewString())
			if goesOn, ended, told := f.after(tr); goesOn || ended != tc.ended || !told {
				t.Errorf("goes on %v, agent ended %v, told %v, want it to wait, %v and told", goesOn, ended, told, tc.ended)
			}
		})
	}
	t.Run("the operator said no", func(t *testing.T) {
		f := newRebootFixture(t)
		tr := f.works()
		if _, err := f.store.ReconcileAtStart(context.Background(), nil, db.ServerStart{BootID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
		if goesOn, _, _ := f.after(tr); goesOn {
			t.Error("it goes on")
		}
	})
}

// Another server writes down a Stop at the moment when the one that starts decides who goes on. Whoever has the thread
// first, the other one waits, and the thread does not go on.
func TestStopWinsAgainstTheStartAfterAReboot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f := newRebootFixture(t)
	blocked := func() {
		t.Helper()
		for waits := false; !waits; time.Sleep(5 * time.Millisecond) {
			if err := f.store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waits); err != nil {
				t.Fatal(err)
			}
		}
	}
	hold := func(threadID string) pgx.Tx {
		t.Helper()
		tx, err := f.store.Pool().Begin(ctx)
		if err == nil {
			_, err = tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR NO KEY UPDATE`, threadID)
		}
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	start := func() error {
		_, err := f.store.ReconcileAtStart(ctx, nil, db.ServerStart{BootID: uuid.NewString(), GoOn: true})
		return err
	}
	done := make(chan error, 2)

	// The Stop has the thread, and has marked the turn.
	first := f.works()
	stop := hold(first.ThreadID)
	if _, err := stop.Exec(ctx, `UPDATE turns SET stop_asked = TRUE WHERE id = $1`, first.ID); err != nil {
		t.Fatal(err)
	}
	go func() { done <- start() }()
	blocked()
	if err := errors.Join(stop.Commit(ctx), <-done); err != nil {
		t.Fatal(err)
	}
	if goesOn, _, _ := f.after(first); goesOn {
		t.Error("the Stop came first, and it goes on")
	}

	// The start has it: both wait for the same row, in this order.
	second := f.works()
	gate := hold(second.ThreadID)
	go func() { done <- start() }()
	blocked()
	go func() { done <- f.store.DontContinue(ctx, second.ThreadID) }()
	if err := errors.Join(gate.Commit(ctx), <-done, <-done); err != nil {
		t.Fatal(err)
	}
	if goesOn, _, _ := f.after(second); goesOn {
		t.Error("the Stop came last, and it goes on")
	}
}
