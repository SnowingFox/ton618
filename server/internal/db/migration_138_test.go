package db

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// Every foreign key referencing core deletable tables must have a valid leading index that
// PostgreSQL can use for ON DELETE CASCADE / SET NULL RI triggers (TON-590).
func TestFKCascadeIndexesCoverCoreParents(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// Verify idx_thread_events_turn_id is a full (non-partial) valid index on thread_events(turn_id).
	var fullAndValid bool
	var indexDef string
	if err := d.pool.QueryRow(ctx, `
		SELECT i.indisvalid AND i.indpred IS NULL, pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		WHERE i.indexrelid = to_regclass('idx_thread_events_turn_id')
	`).Scan(&fullAndValid, &indexDef); err != nil {
		t.Fatalf("idx_thread_events_turn_id missing: %v", err)
	}
	if !fullAndValid || !strings.Contains(indexDef, "(turn_id)") {
		t.Fatalf("idx_thread_events_turn_id must be a full valid index on (turn_id), got valid=%v def=%q", fullAndValid, indexDef)
	}

	// Verify idx_cloud_sandbox_members_thread_id exists and is full + valid for DeleteThreadTree lookups.
	var membersIdxValid bool
	if err := d.pool.QueryRow(ctx, `
		SELECT i.indisvalid AND i.indpred IS NULL
		FROM pg_index i
		WHERE i.indexrelid = to_regclass('idx_cloud_sandbox_members_thread_id')
	`).Scan(&membersIdxValid); err != nil || !membersIdxValid {
		t.Fatalf("idx_cloud_sandbox_members_thread_id missing or invalid: valid=%v err=%v", membersIdxValid, err)
	}

	// Audit every FK referencing core parents: must have either a full leading index or a
	// single-column partial index whose predicate is strictly "(<col> IS NOT NULL)".
	rows, err := d.pool.Query(ctx, `
		WITH fks AS (
			SELECT
				c.conname,
				c.conrelid,
				c.conrelid::regclass::text AS child_table,
				c.confrelid::regclass::text AS parent_table,
				c.conkey,
				(SELECT array_agg(a.attname ORDER BY u.ord)
				 FROM unnest(c.conkey) WITH ORDINALITY AS u(attnum, ord)
				 JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = u.attnum) AS fk_cols
			FROM pg_constraint c
			WHERE c.contype = 'f'
			  AND c.confrelid::regclass::text = ANY(ARRAY[
				'turns', 'threads', 'issues', 'issue_comments',
				'flows', 'flow_steps', 'outcomes', 'automations',
				'projects', 'machines'
			  ])
		),
		idxs AS (
			SELECT
				i.indrelid,
				i.indpred,
				pg_get_expr(i.indpred, i.indrelid) AS pred_sql,
				string_to_array(i.indkey::text, ' ')::int2[] AS keys
			FROM pg_index i
			WHERE i.indisvalid
		)
		SELECT f.parent_table || ' <- ' || f.child_table || '(' || array_to_string(f.fk_cols, ', ') || ') [' || f.conname || ']'
		FROM fks f
		WHERE NOT EXISTS (
			SELECT 1
			FROM idxs i
			WHERE i.indrelid = f.conrelid
			  AND i.keys[1:array_length(f.conkey, 1)] = f.conkey
			  AND (
				i.indpred IS NULL
				OR (array_length(f.fk_cols, 1) = 1 AND i.pred_sql = '(' || quote_ident(f.fk_cols[1]) || ' IS NOT NULL)')
			  )
		)
		ORDER BY 1
	`)
	if err != nil {
		t.Fatalf("audit FK indexes: %v", err)
	}
	missing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect missing FK indexes: %v", err)
	}
	if len(missing) > 0 {
		t.Fatalf("unindexed FKs referencing core tables:\n%s", strings.Join(missing, "\n"))
	}
}

// Deleting a turn or a captain with many turns must use idx_thread_events_turn_id for the
// thread_events(turn_id) FK cascade instead of sequentially scanning thread_events per turn (TON-590).
func TestDeletingCaptainAndTurnAvoidsThreadEventsSeqScan(t *testing.T) {
	ctx := context.Background()
	// Pin a single backend connection so pg_stat_force_next_flush flushes the exact session that ran DELETE.
	d, err := Open(ctx, withParam(testdb.DSN(t), "pool_max_conns=1"))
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

	suffix := uuid.NewString()[:8]
	bg, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: DefaultWorkspaceID, TargetID: DefaultLocalTargetID,
		Title: "bg-" + suffix, Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), bg.ID) })

	cap, err := d.CreateThread(ctx, protocol.Thread{
		WorkspaceID: DefaultWorkspaceID, TargetID: DefaultLocalTargetID,
		Title: "cap-" + suffix, Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteThread(context.Background(), cap.ID) })

	// Populate 40,000 background events + 2,000 captain events across 20 turns (<5% of table)
	// so both thread_id and turn_id FK cascades use index scans instead of sequential scans.
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO turns (id, thread_id, turn_index, status)
			 SELECT $1 || '-t-' || g, $1, g, 'completed' FROM generate_series(1, 40) g`,
			[]any{bg.ID},
		},
		{
			`INSERT INTO thread_events (thread_id, turn_id, seq, event_type, payload)
			 SELECT $1, $1 || '-t-' || ((g - 1) / 1000 + 1), g, 'text_delta', '{"delta":"x"}'::jsonb
			 FROM generate_series(1, 40000) g`,
			[]any{bg.ID},
		},
		{
			`INSERT INTO turns (id, thread_id, turn_index, status)
			 SELECT $1 || '-t-' || g, $1, g, 'completed' FROM generate_series(1, 20) g`,
			[]any{cap.ID},
		},
		{
			`INSERT INTO thread_events (thread_id, turn_id, seq, event_type, payload)
			 SELECT $1, $1 || '-t-' || ((g - 1) / 100 + 1), g, 'text_delta', '{"delta":"a"}'::jsonb
			 FROM generate_series(1, 2000) g`,
			[]any{cap.ID},
		},
	} {
		if _, err := d.pool.Exec(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("seed events: %v", err)
		}
	}
	if _, err := d.pool.Exec(ctx, `ANALYZE threads, turns, thread_events`); err != nil {
		t.Fatal(err)
	}

	// 1. Verify EXPLAIN of the exact RI trigger query uses idx_thread_events_turn_id (no Seq Scan).
	turnID := cap.ID + "-t-1"
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN DELETE FROM ONLY thread_events WHERE turn_id = $1`, turnID)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	planLines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(planLines, "\n")
	if !strings.Contains(plan, "idx_thread_events_turn_id") || strings.Contains(plan, "Seq Scan") {
		t.Fatalf("RI delete plan did not use idx_thread_events_turn_id:\n%s", plan)
	}

	// Helper to read flushed scan counts on a single connection.
	readStats := func() (seqScans, turnIdxScans int64) {
		t.Helper()
		if _, err := d.pool.Exec(ctx, `SELECT pg_stat_force_next_flush()`); err != nil {
			t.Fatal(err)
		}
		if _, err := d.pool.Exec(ctx, `SELECT pg_stat_clear_snapshot()`); err != nil {
			t.Fatal(err)
		}
		if err := d.pool.QueryRow(ctx, `
			SELECT pg_stat_get_numscans('thread_events'::regclass),
			       pg_stat_get_numscans('idx_thread_events_turn_id'::regclass)
		`).Scan(&seqScans, &turnIdxScans); err != nil {
			t.Fatal(err)
		}
		return seqScans, turnIdxScans
	}

	// 2. Delete a single turn (rewind/edit-message path): must use idx_thread_events_turn_id, 0 seq scans.
	seqBefore, idxBefore := readStats()
	if _, err := d.pool.Exec(ctx, `DELETE FROM turns WHERE id = $1`, turnID); err != nil {
		t.Fatalf("delete single turn: %v", err)
	}
	seqAfterTurn, idxAfterTurn := readStats()
	if seqAfterTurn != seqBefore {
		t.Errorf("single turn delete triggered %d seq_scan(s) on thread_events", seqAfterTurn-seqBefore)
	}
	if idxAfterTurn <= idxBefore {
		t.Errorf("single turn delete did not scan idx_thread_events_turn_id (before=%d after=%d)", idxBefore, idxAfterTurn)
	}

	// 3. Delete the whole captain (19 remaining turns): must fire idx_thread_events_turn_id >= 19 times, 0 seq scans.
	if _, err := d.DeleteThreadTree(ctx, cap.ID, nil); err != nil {
		t.Fatalf("DeleteThreadTree: %v", err)
	}
	seqAfterCap, idxAfterCap := readStats()
	if seqAfterCap != seqAfterTurn {
		t.Errorf("captain delete triggered %d seq_scan(s) on thread_events", seqAfterCap-seqAfterTurn)
	}
	if got := idxAfterCap - idxAfterTurn; got < 19 {
		t.Errorf("captain delete scanned idx_thread_events_turn_id %d times, want >= 19", got)
	}

	// Confirm background events remain intact and captain events are gone.
	var bgCount, capCount int64
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM thread_events WHERE thread_id = $1`, bg.ID).Scan(&bgCount); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM thread_events WHERE thread_id = $1`, cap.ID).Scan(&capCount); err != nil {
		t.Fatal(err)
	}
	if bgCount != 40000 || capCount != 0 {
		t.Fatalf("unexpected remaining events: bg=%d cap=%d (want 40000, 0)", bgCount, capCount)
	}
}

// Re-applying migration 138 must be idempotent (all statements use IF NOT EXISTS).
func TestMigration138IsIdempotent(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE version = '138_fk_cascade_indexes.sql'`); err != nil {
		t.Fatalf("clear migration 138 record: %v", err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatalf("re-apply migration 138: %v", err)
	}
	var recorded bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = '138_fk_cascade_indexes.sql')`).Scan(&recorded); err != nil || !recorded {
		t.Fatalf("migration 138 not recorded after re-apply: recorded=%v err=%v", recorded, err)
	}
	// Verify no invalid indexes remain anywhere in the schema.
	var invalidCount int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM pg_index WHERE NOT indisvalid`).Scan(&invalidCount); err != nil {
		t.Fatal(err)
	}
	if invalidCount != 0 {
		t.Fatalf("found %d invalid index(es) after migration 138", invalidCount)
	}
}
