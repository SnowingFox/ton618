package db

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// planOf asks PostgreSQL for its plan of a query instead of the rows.
type planOf struct {
	pgx.Tx
	plan string
}

func (p *planOf) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := p.Tx.Query(ctx, "EXPLAIN "+sql, args...)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	p.plan = strings.Join(lines, "\n")
	return p.Tx.Query(ctx, "SELECT 1 WHERE FALSE")
}

// Opening a chat asks for the messages sent into its last turns. They are a few rows among the many millions of the event
// log, and PostgreSQL read all of it to find them (TON-540).
func TestOpeningAChatDoesNotReadTheWholeEventLog(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: DefaultWorkspaceID, TargetID: DefaultLocalTargetID, Title: "long", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), th.ID) })
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	for _, sql := range []string{
		`INSERT INTO turns (id, thread_id, turn_index) SELECT $1 || '-' || g, $1, g FROM generate_series(0, 99) g`,
		`INSERT INTO thread_events (thread_id, turn_id, seq, event_type)
			SELECT $1, $1 || '-' || g / 400, g, CASE WHEN g % 2000 = 7 THEN 'turn_steered' ELSE 'tool_call_delta' END FROM generate_series(0, 39999) g`,
	} {
		if _, err := tx.Exec(ctx, sql, th.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(ctx, `ANALYZE thread_events`); err != nil {
		t.Fatal(err)
	}
	p := &planOf{Tx: tx}
	if _, err := listTurnSteerEventsForTurns(ctx, p, th.ID, []string{th.ID + "-98", th.ID + "-99"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.plan, "idx_thread_events_steers") {
		t.Errorf("the plan doesn't use the index of these messages:\n%s", p.plan)
	}
}

// PostgreSQL compiled the query behind the list of captains for half a second, to run it in three milliseconds.
func TestQueriesAreNotCompiled(t *testing.T) {
	ctx := context.Background()
	for dsn, want := range map[string]string{testdb.DSN(t): "off", withParam(testdb.DSN(t), "jit=on"): "on"} {
		d, err := Open(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		var jit string
		err = d.pool.QueryRow(ctx, `SHOW jit`).Scan(&jit)
		d.Close()
		if err != nil || jit != want {
			t.Errorf("jit is %q, %v, want %q", jit, err, want)
		}
	}
}

func withParam(dsn, param string) string {
	if strings.Contains(dsn, "?") {
		return dsn + "&" + param
	}
	return dsn + "?" + param
}
