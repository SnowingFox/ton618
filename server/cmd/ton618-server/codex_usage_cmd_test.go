package main

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-432: the rows a thread had after turns in `codex exec` (e) and in the app server (a), stored the old
// way, come out as what each turn used. A thread that does not add up stays as it is.
func TestCodexUsageCommandCorrectsRunningTotals(t *testing.T) {
	cfg := config.Config{DatabaseURL: testdb.DSN(t), TelemetryDatabaseURL: testdb.TelemetryDSN(t)}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	runs, err := telemetry.Open(ctx, cfg.TelemetryDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	runs.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	add := func(a, b protocol.UsageCounters) protocol.UsageCounters {
		return protocol.UsageCounters{Input: a.Input + b.Input, CacheRead: a.CacheRead + b.CacheRead, Output: a.Output + b.Output, Reasoning: a.Reasoning + b.Reasoning}
	}
	price := func(c protocol.UsageCounters) float64 {
		usd, ok := priceCodex(c, "gpt-6.3-astra")
		if !ok {
			t.Fatal("no price")
		}
		return usd
	}
	insert := func(id string, i int, window any, c protocol.UsageCounters) {
		exec(`INSERT INTO turns (id, thread_id, turn_index, harness, model_key, status) VALUES ($1, $2, $3, 'codex', 'gpt-6.3-astra', 'completed')`, turnID(id, i), id, i)
		exec(`INSERT INTO turn_usage (id, turn_id, thread_id, model_key, input_tokens, cache_read_tokens, output_tokens, reasoning_tokens, total_tokens, cost_usd, context_window, created_at)
			VALUES ($1, $1, $2, 'gpt-6.3-astra', $3, $4, $5, $6, $7, $8, $9, NOW() + $10 * INTERVAL '1 second')`,
			turnID(id, i), id, c.Input-c.CacheRead, c.CacheRead, c.Output, c.Reasoning, c.Input+c.Output, price(c), window, i)
	}
	thread := func(modes string, spoil bool) (id string, used []protocol.UsageCounters) {
		id = "th-t432-" + uuid.NewString()
		exec(`INSERT INTO threads (id, workspace_id, target_id, created_by_user_id, title, code, harness, model_key, harness_session_id)
			SELECT $1, $2, (SELECT id FROM execution_targets LIMIT 1), $3, 'x', $4, 'codex', 'gpt-6.3-astra', 's'`, id, db.DefaultWorkspaceID, db.DefaultUserID, "T-"+id[8:16])
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, id)
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM turn_usage_codex_totals WHERE thread_id = $1`, id)
		})
		var total, stored protocol.UsageCounters
		for i, mode := range modes {
			n := int64(i + 1)
			own := protocol.UsageCounters{Input: 5_000_000 + n*1_001, CacheRead: 4_800_000 + n*907, Output: 9_000 + n, Reasoning: 700 + n}
			used, total = append(used, own), add(total, own)
			if mode == 'e' {
				insert(id, i, nil, total)
				continue
			}
			insert(id, i, 258400, total.Sub(stored))
			stored = total
		}
		if spoil {
			stored.Input += 5
		}
		raw, _ := json.Marshal(protocol.UsageSnapshot{SessionID: "s", Models: map[string]protocol.UsageCounters{harness.UsageTotalKey: stored}})
		exec(`INSERT INTO harness_usage_baselines (thread_id, harness, session_id, snapshot) VALUES ($1, 'codex', 's', $2)`, id, raw)
		exec(`UPDATE threads SET total_cost_usd = (SELECT SUM(cost_usd) FROM turn_usage WHERE thread_id = $1) WHERE id = $1`, id)
		return id, used
	}
	state := func() (s string) {
		t.Helper()
		if err := store.Pool().QueryRow(ctx, `SELECT md5((SELECT string_agg(u::text, '|' ORDER BY id) FROM turn_usage u) || (SELECT string_agg(id || total_cost_usd, '|' ORDER BY id) FROM threads)
			|| (SELECT string_agg(b::text, '|' ORDER BY thread_id) FROM harness_usage_baselines b))`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	command := func(args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := runCodexUsageCommand(args, cfg, &out, &errs); code != 0 {
			t.Fatalf("codex-usage %v: exit %d, %s", args, code, errs.String())
		}
		return out.String()
	}

	mixed, usedMixed := thread("aaeeaaeae", false)
	open, usedOpen := thread("aee", false) // the last turns ran in exec
	broken, _ := thread("aeea", true)
	right, _ := thread("aaa", false)
	noTotal, _ := thread("aee", false)
	exec(`DELETE FROM harness_usage_baselines WHERE thread_id = $1`, noTotal)
	otherKey, _ := thread("ee", false) // zero would look like the start of the Codex thread
	exec(`UPDATE harness_usage_baselines SET snapshot = '{"sessionId": "s", "models": {}}' WHERE thread_id = $1`, otherKey)
	newSession, _ := thread("aee", false)
	exec(`UPDATE threads SET harness_session_id = 'another' WHERE id = $1`, newSession)
	newSessionLater, _ := thread("aea", false)
	exec(`UPDATE threads SET harness_session_id = 'another' WHERE id = $1`, newSessionLater)
	leftAlone := []string{broken, noTotal, otherKey, newSession, newSessionLater}
	rowsOf := func(id string) (s string) {
		t.Helper()
		if err := store.Pool().QueryRow(ctx, `SELECT string_agg(u::text, '|' ORDER BY id) FROM turn_usage u WHERE thread_id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	untouched := map[string]string{}
	for _, id := range leftAlone {
		untouched[id] = rowsOf(id)
	}

	before := state()
	listed := command("--turns")
	if state() != before {
		t.Fatal("listing changed rows")
	}
	for _, id := range leftAlone {
		if !strings.Contains(listed, "T-"+id[8:16]+" left alone") {
			t.Fatalf("%s is not left alone:\n%s", id, listed)
		}
	}
	if strings.Contains(listed, "T-"+right[8:16]) {
		t.Fatalf("a right thread is listed:\n%s", listed)
	}
	command("--write")
	after := state()
	command("--write")
	if state() != after {
		t.Fatal("a second run changed rows")
	}
	for _, id := range leftAlone {
		if rowsOf(id) != untouched[id] {
			t.Fatalf("%s was changed", id)
		}
	}
	for id, used := range map[string][]protocol.UsageCounters{mixed: usedMixed, open: usedOpen} {
		want := 0.0
		for i, own := range used {
			var got protocol.UsageCounters
			var cost float64
			if err := store.Pool().QueryRow(ctx, `SELECT input_tokens + cache_read_tokens, cache_read_tokens, output_tokens, reasoning_tokens, cost_usd FROM turn_usage WHERE id = $1`, turnID(id, i)).
				Scan(&got.Input, &got.CacheRead, &got.Output, &got.Reasoning, &cost); err != nil {
				t.Fatal(err)
			}
			if got != own || math.Abs(cost-price(own)) > 1e-9 {
				t.Fatalf("turn %d: %+v for %f USD, want %+v", i, got, cost, own)
			}
			want += price(own)
		}
		var total float64
		if err := store.Pool().QueryRow(ctx, `SELECT total_cost_usd FROM threads WHERE id = $1`, id).Scan(&total); err != nil || math.Abs(total-want) > 1e-6 {
			t.Fatalf("thread total %f, want %f (%v)", total, want, err)
		}
	}
	// The next turn of a thread that ended in exec starts from the right total.
	_, snap, err := store.GetUsageBaseline(ctx, open)
	if err != nil || snap.Models[harness.UsageTotalKey] != add(add(usedOpen[0], usedOpen[1]), usedOpen[2]) {
		t.Fatalf("stored total %+v, %v", snap, err)
	}
}

func TestOwnCodexUsageRefusesImpossibleDifferences(t *testing.T) {
	first := protocol.UsageCounters{Input: 5_000_000, CacheRead: 4_000_000, Output: 9_000, Reasoning: 700}
	for name, c := range map[string]struct {
		more protocol.UsageCounters
		ok   bool
	}{
		"possible":                   {protocol.UsageCounters{Input: 100_000, CacheRead: 90_000, Output: 1_000, Reasoning: 200}, true},
		"more cached than input":     {protocol.UsageCounters{Input: 100_000, CacheRead: 150_000, Output: 1_000, Reasoning: 200}, false},
		"more reasoning than output": {protocol.UsageCounters{Input: 100_000, CacheRead: 90_000, Output: 1_000, Reasoning: 2_000}, false},
	} {
		total := protocol.UsageCounters{Input: first.Input + c.more.Input, CacheRead: first.CacheRead + c.more.CacheRead, Output: first.Output + c.more.Output, Reasoning: first.Reasoning + c.more.Reasoning}
		own, _, ok := ownCodexUsage([]codexUsageRow{{used: first, window: 258_400}, {used: total}}, first)
		if ok != c.ok || ok && own[1] != c.more {
			t.Errorf("%s: %v, %+v", name, ok, own)
		}
	}
}

func turnID(thread string, i int) string { return thread + "-" + string(rune('a'+i)) }
