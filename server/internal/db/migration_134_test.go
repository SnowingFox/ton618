package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// The event log had two indexes on the same columns (TON-562): every event paid for both, and one of them was never needed.
func TestTheEventLogHasNoIndexTwice(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := d.pool.Query(ctx, `
		SELECT string_agg(indexrelid::regclass::text, ', ' ORDER BY indexrelid)
		FROM pg_index WHERE indrelid = 'thread_events'::regclass
		GROUP BY indkey::text, indoption::text, indclass::text, COALESCE(indpred::text, ''), COALESCE(indexprs::text, '')
		HAVING count(*) > 1`)
	if err != nil {
		t.Fatal(err)
	}
	twice, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(twice) > 0 {
		t.Errorf("the same index more than once: %v", twice)
	}
	var unique bool
	if err := d.pool.QueryRow(ctx, `SELECT indisunique AND indisvalid FROM pg_index WHERE indexrelid = to_regclass('thread_events_thread_id_seq_key')`).Scan(&unique); err != nil || !unique {
		t.Errorf("the unique key of thread and seq is gone: %v", err)
	}
}
