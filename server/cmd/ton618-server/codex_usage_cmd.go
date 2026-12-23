package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Until TON-432 a turn in `codex exec` was stored with the running total of its whole Codex thread, and
// the next turn in the app server with everything since the total stored before that. codex-usage finds
// these rows and writes what each turn used.
//
// A thread is corrected only when its numbers prove the correction: the rows, walked back from the total
// stored for the Codex thread, must come out at exactly zero where that Codex thread began.

// longContextTokens: a request above it has another price, and a stored turn does not say if it had one.
const longContextTokens = 272_000

type codexUsageRow struct {
	usageID, turnID, model string
	turn                   int
	used                   protocol.UsageCounters // Input includes cached input, as Codex reports it
	cost                   float64
	window                 int64 // 0 for a turn in `codex exec`
	blocks                 int64
	corrected              bool
}

// isTotal: `codex exec`, and more input than the turn's requests can have read. A request leaves at least
// one block in the transcript.
func (r codexUsageRow) isTotal() bool {
	return !r.corrected && r.window == 0 && r.used.Input > (r.blocks+2)*longContextTokens
}

// possibleUse: cached input is a part of the input, and reasoning a part of the output.
func possibleUse(c protocol.UsageCounters) bool {
	return c.NonNegative() && c.CacheRead <= c.Input && c.Reasoning <= c.Output
}

// ownCodexUsage returns what the wrongly stored rows used themselves, by index, and the total of the Codex
// thread after the last row. stored is the total the server keeps for that thread.
func ownCodexUsage(rows []codexUsageRow, stored protocol.UsageCounters) (own map[int]protocol.UsageCounters, total protocol.UsageCounters, ok bool) {
	own = map[int]protocol.UsageCounters{}
	at, total := stored, stored
	// run corrects the totals that end at row i; before is the total before the first of them.
	run := func(i int, before protocol.UsageCounters) (next int, ok bool) {
		for ; i >= 0 && rows[i].isTotal(); i-- {
			prev := before
			if i > 0 && rows[i-1].isTotal() {
				prev = rows[i-1].used
			}
			own[i] = rows[i].used.Sub(prev)
			if !possibleUse(own[i]) {
				return i, false
			}
		}
		return i, true
	}
	i := len(rows) - 1
	if i >= 0 && rows[i].isTotal() {
		total = rows[i].used
		if i, ok = run(i, at); !ok {
			return nil, total, false
		}
	}
	for i >= 0 && at != (protocol.UsageCounters{}) {
		before := at.Sub(rows[i].used)
		if !possibleUse(before) {
			return nil, total, false
		}
		if i > 0 && rows[i-1].isTotal() {
			if own[i] = at.Sub(rows[i-1].used); !possibleUse(own[i]) {
				return nil, total, false
			}
			if i, ok = run(i-1, before); !ok {
				return nil, total, false
			}
		} else {
			i--
		}
		at = before
	}
	for ; i >= 0; i-- {
		if rows[i].isTotal() {
			return nil, total, false // of an earlier Codex thread, whose total is gone
		}
	}
	return own, total, at == (protocol.UsageCounters{})
}

func priceCodex(c protocol.UsageCounters, model string) (float64, bool) {
	return harness.PriceUsage(protocol.UsageCounters{Input: c.Input - c.CacheRead, CacheRead: c.CacheRead, Output: c.Output}, provider.PricingForModelKey(model))
}

type codexThreadFix struct {
	id, code      string
	before, after float64
	rows          []codexUsageRow
	own           map[int]protocol.UsageCounters
	cost          map[int]float64
	leftAlone     string
}

func runCodexUsageCommand(args []string, cfg config.Config, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("codex-usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	write := fs.Bool("write", false, "correct the rows; the old ones stay in turn_usage_codex_totals")
	turns := fs.Bool("turns", false, "list every corrected turn")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(stderr, "codex-usage: %v\n", err)
		return 1
	}
	defer store.Close()
	fixes, err := correctCodexUsage(ctx, store, *write)
	for _, f := range fixes {
		if f.leftAlone != "" {
			fmt.Fprintf(stdout, "%-8s left alone: %s\n", f.code, f.leftAlone)
			continue
		}
		fmt.Fprintf(stdout, "%-8s %3d of %3d turns   %10.2f -> %9.2f USD\n", f.code, len(f.own), len(f.rows), f.before, f.after)
		for i, r := range f.rows {
			if c, ok := f.own[i]; ok && *turns {
				fmt.Fprintf(stdout, "    turn %3d   input %11d -> %10d   cached %11d -> %10d   output %8d -> %6d   %7.2f -> %6.2f USD\n",
					r.turn, r.used.Input, c.Input, r.used.CacheRead, c.CacheRead, r.used.Output, c.Output, r.cost, f.cost[i])
			}
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "codex-usage: %v\n", err)
		return 1
	}
	if !*write {
		fmt.Fprintf(stdout, "%d threads. Nothing was written; --write corrects them.\n", len(fixes))
		return 0
	}
	n, err := correctTelemetryCosts(ctx, store, cfg.TelemetryDSN())
	if err != nil {
		fmt.Fprintf(stderr, "codex-usage: the threads are corrected, the run costs in the telemetry database are not (run it again): %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "%d threads corrected, %d run costs in the telemetry database.\n", len(fixes), n)
	return 0
}

// correctCodexUsage looks at every thread with a running total in it, and corrects it with write.
func correctCodexUsage(ctx context.Context, store *db.DB, write bool) ([]codexThreadFix, error) {
	rows, err := store.Pool().Query(ctx, `
		SELECT DISTINCT th.id, th.code, th.created_at FROM threads th JOIN turns t ON t.thread_id = th.id JOIN turn_usage u ON u.turn_id = t.id
		WHERE t.harness = 'codex' AND u.context_window IS NULL ORDER BY th.created_at`)
	if err != nil {
		return nil, fmt.Errorf("find threads: %w", err)
	}
	threads, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (f codexThreadFix, err error) {
		var at time.Time
		return f, r.Scan(&f.id, &f.code, &at)
	})
	if err != nil {
		return nil, fmt.Errorf("find threads: %w", err)
	}
	if write {
		if _, err := store.Pool().Exec(ctx, `
			CREATE TABLE IF NOT EXISTS turn_usage_codex_totals (LIKE turn_usage, corrected_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), PRIMARY KEY (id))`); err != nil {
			return nil, fmt.Errorf("create the table for the old rows: %w", err)
		}
	}
	corrected, err := correctedCodexRows(ctx, store)
	if err != nil {
		return nil, fmt.Errorf("find the rows corrected before: %w", err)
	}
	mode := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if write {
		mode = pgx.TxOptions{}
	}
	var out []codexThreadFix
	for _, f := range threads {
		if err := pgx.BeginTxFunc(ctx, store.Pool(), mode, func(tx pgx.Tx) error { return f.correct(ctx, tx, corrected, write) }); err != nil {
			return out, fmt.Errorf("thread %s: %w", f.code, err)
		}
		if f.leftAlone != "" || len(f.own) > 0 {
			out = append(out, f)
		}
	}
	return out, nil
}

// correctedCodexRows are the rows an earlier run has corrected.
func correctedCodexRows(ctx context.Context, store *db.DB) (map[string]bool, error) {
	var exists bool
	if err := store.Pool().QueryRow(ctx, `SELECT to_regclass('turn_usage_codex_totals') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := store.Pool().Query(ctx, `SELECT id FROM turn_usage_codex_totals`)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var id string
	_, err = pgx.ForEachRow(rows, []any{&id}, func() error { out[id] = true; return nil })
	return out, err
}

func (f *codexThreadFix) correct(ctx context.Context, tx pgx.Tx, corrected map[string]bool, write bool) error {
	lock := ""
	if write {
		lock = " FOR NO KEY UPDATE"
	}
	var status, session string
	if err := tx.QueryRow(ctx, `SELECT status, harness_session_id FROM threads WHERE id = $1`+lock, f.id).Scan(&status, &session); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id, t.id, COALESCE(NULLIF(u.model_key, ''), t.model_key), t.turn_index, u.input_tokens + u.cache_read_tokens, u.cache_read_tokens,
			u.output_tokens, u.reasoning_tokens, u.cost_usd, COALESCE(u.context_window, 0), (SELECT COUNT(*) FROM thread_blocks b WHERE b.turn_id = t.id)
		FROM turn_usage u JOIN turns t ON t.id = u.turn_id
		WHERE t.thread_id = $1 AND t.harness = 'codex' ORDER BY t.turn_index, t.created_at`, f.id)
	if err != nil {
		return err
	}
	f.rows, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (c codexUsageRow, err error) {
		return c, r.Scan(&c.usageID, &c.turnID, &c.model, &c.turn, &c.used.Input, &c.used.CacheRead, &c.used.Output, &c.used.Reasoning, &c.cost, &c.window, &c.blocks)
	})
	if err != nil {
		return err
	}
	totals, window := 0, int64(0)
	for i, r := range f.rows {
		r.corrected = corrected[r.usageID]
		f.rows[i] = r
		window = max(window, r.window)
		if r.isTotal() {
			totals++
		}
	}
	if totals == 0 {
		return nil
	}
	var raw []byte
	var snap protocol.UsageSnapshot
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT snapshot FROM harness_usage_baselines WHERE thread_id = $1 AND harness = 'codex'), '{}')`, f.id).Scan(&raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	stored, known := snap.Models[harness.UsageTotalKey]
	own, total, ok := ownCodexUsage(f.rows, stored)
	switch {
	case status == string(protocol.ThreadStatusRunning):
		f.leftAlone = "a turn is running, try again later"
	case !known:
		f.leftAlone = "no total is stored for its Codex thread"
	case snap.SessionID != session && (session != "" || f.rows[len(f.rows)-1].isTotal()):
		// `codex exec` stored no total, so nothing says that its turns belong to this one.
		f.leftAlone = "the stored total may be of another Codex thread than its turns"
	case !ok:
		f.leftAlone = "its turns do not add up to the total of the Codex thread"
	case window == 0 || window > longContextTokens:
		f.leftAlone = "its requests may have had the long context price"
	}
	f.cost = map[int]float64{}
	for i, c := range own {
		r := f.rows[i]
		if r.cost == 0 {
			continue // no price when it was stored, and none now
		}
		was, _ := priceCodex(r.used, r.model)
		if math.Abs(was-r.cost) > 1e-6*r.cost {
			f.leftAlone = "it was stored with another price"
		}
		f.cost[i], _ = priceCodex(c, r.model)
	}
	if f.leftAlone != "" {
		return nil
	}
	f.own = own
	for i, r := range f.rows {
		f.before += r.cost
		if _, ok := own[i]; ok {
			f.after += f.cost[i]
		} else {
			f.after += r.cost
		}
	}
	if !write {
		return nil
	}
	for i, c := range own {
		r := f.rows[i]
		if _, err := tx.Exec(ctx, `INSERT INTO turn_usage_codex_totals SELECT u.*, NOW() FROM turn_usage u WHERE u.id = $1 ON CONFLICT (id) DO NOTHING`, r.usageID); err != nil {
			return fmt.Errorf("keep the old row: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE turn_usage SET input_tokens = $2, cache_read_tokens = $3, output_tokens = $4, reasoning_tokens = $5, total_tokens = $6, cost_usd = $7 WHERE id = $1`,
			r.usageID, c.Input-c.CacheRead, c.CacheRead, c.Output, c.Reasoning, c.Input+c.Output, f.cost[i]); err != nil {
			return fmt.Errorf("correct a turn: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET cost_usd = $2 WHERE turn_id = $1 AND cost_usd > 0`, r.turnID, f.cost[i]); err != nil {
			return fmt.Errorf("correct an automation run: %w", err)
		}
	}
	snap.Models[harness.UsageTotalKey] = total
	if raw, err = json.Marshal(snap); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE harness_usage_baselines SET snapshot = $2 WHERE thread_id = $1`, f.id, raw); err != nil {
		return fmt.Errorf("store the total: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE threads th SET total_cost_usd = (SELECT COALESCE(SUM(cost_usd), 0) FROM turn_usage WHERE thread_id = th.id),
			last_usage = (SELECT th.last_usage || jsonb_build_object('inputTokens', u.input_tokens, 'cacheReadTokens', u.cache_read_tokens, 'outputTokens', u.output_tokens,
				'reasoningTokens', u.reasoning_tokens, 'totalTokens', u.total_tokens, 'costUsd', u.cost_usd)
				FROM turn_usage u WHERE u.thread_id = th.id ORDER BY u.created_at DESC LIMIT 1)
		WHERE th.id = $1`, f.id); err != nil {
		return fmt.Errorf("correct the thread: %w", err)
	}
	return nil
}

// correctTelemetryCosts brings the costs of the corrected turns to the runs in the telemetry database.
func correctTelemetryCosts(ctx context.Context, store *db.DB, url string) (int64, error) {
	rows, err := store.Pool().Query(ctx, `SELECT u.turn_id, ROUND(u.cost_usd * 1000000)::bigint FROM turn_usage u JOIN turn_usage_codex_totals o ON o.id = u.id`)
	if err != nil {
		return 0, err
	}
	var ids []string
	var micros []int64
	var id string
	var cost int64
	if _, err := pgx.ForEachRow(rows, []any{&id, &cost}, func() error {
		ids, micros = append(ids, id), append(micros, cost)
		return nil
	}); err != nil || len(ids) == 0 {
		return 0, err
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close(ctx) }()
	tag, err := conn.Exec(ctx, `UPDATE runs r SET cost_micros = v.cost FROM unnest($1::text[], $2::bigint[]) AS v(turn_id, cost)
		WHERE r.turn_id = v.turn_id AND r.cost_micros IS DISTINCT FROM v.cost`, ids, micros)
	return tag.RowsAffected(), err
}
