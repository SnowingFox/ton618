package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// The report says how much could go and how much has to stay, and why. It never shows text, and changes nothing (TON-562).
func TestEventLogCommandOnlyReports(t *testing.T) {
	ctx := context.Background()
	cfg := config.Config{DatabaseURL: testdb.DSN(t)}
	store, err := db.Open(ctx, cfg.DatabaseURL)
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
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	th := "th-log-" + uuid.NewString()
	code := "L-" + th[7:15]
	exec(`INSERT INTO threads (id, workspace_id, target_id, title, code) VALUES ($1, $2, $3, 'x', $4)`, th, db.DefaultWorkspaceID, db.DefaultLocalTargetID, code)
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th) })
	for i, stored := range []string{"SECRET answer", "SECRET"} {
		turn := th + string(rune('a'+i))
		exec(`INSERT INTO turns (id, thread_id, turn_index, status, completed_at, blocks_through_seq) VALUES ($1, $2, $3, 'completed', NOW() - INTERVAL '9 days', -1)`, turn, th, i+1)
		for j, piece := range []string{"SECRET", " answer"} {
			exec(`INSERT INTO thread_events (thread_id, turn_id, seq, event_type, payload) VALUES ($1, $2, $3, 'text_delta', jsonb_build_object('type', 'text_delta', 'turnId', $2::text, 'blockId', $2::text, 'delta', $4::text))`, th, turn, i*10+j+1, piece)
		}
		exec(`INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload) VALUES ($1, $2, $1, 'text', $3, jsonb_build_object('content', $4::text))`, turn, th, i*10+1, stored)
	}
	sum := func() (s string) {
		t.Helper()
		if err := store.Pool().QueryRow(ctx, `SELECT (SELECT count(*) || md5(string_agg(e::text, '|' ORDER BY id)) FROM thread_events e) || (SELECT md5(string_agg(b::text, '|' ORDER BY id)) FROM thread_blocks b) || (SELECT md5(string_agg(t::text, '|' ORDER BY id)) FROM threads t)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := sum()
	run := func(args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if exit := runEventLogCommand(args, cfg, &out, &errs); exit != 0 {
			t.Fatalf("event-log %v: exit %d, %s", args, exit, errs.String())
		}
		return out.String()
	}
	got := run("--turns")
	for _, want := range []string{"their blocks hold the same: these pieces could go", "these stay: a text is different", code + " ", "turn    2         2 pieces  a text is different", "Nothing was changed."} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "SECRET") || strings.Contains(got, code+" turn    1") {
		t.Errorf("the report shows text, or a turn that agrees:\n%s", got)
	}
	if strings.Contains(run("--days", "10", "--turns"), code) {
		t.Error("a turn of nine days is in the report from ten days on")
	}
	if sum() != before {
		t.Error("the report changed something")
	}
	var errs bytes.Buffer
	if exit := runEventLogCommand([]string{"--write"}, cfg, &errs, &errs); exit != 2 {
		t.Errorf("an unknown option: exit %d", exit)
	}
}
