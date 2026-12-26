package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn counts for who sent it, else for who made the thread, and a reader gets the sum of the same turns as in the totals:
// nothing of a private thread of somebody else, and nobody who has only turns there (TON-536).
func TestUsageByMemberCountsWhatTheReaderSees(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	tag := uuid.NewString()[:8]
	person := func(name string) string {
		u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: "default", Name: name, Email: name + "-" + tag + "@t.test", Role: "member"})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	ada, bob, eve := person("ada"), person("bob"), person("eve")
	from := time.Now().Add(-time.Minute)
	turn := func(maker, visibility, sender string, harness protocol.HarnessID, cost float64) {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: "default", TargetID: "local-target", Title: "t", Harness: harness, CreatedByUserID: maker, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: sender, UserMessage: "x", Harness: harness, Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: th.ID, ModelKey: "m", InputTokens: 100, OutputTokens: 10, CostUSD: cost}); err != nil {
			t.Fatal(err)
		}
	}
	turn(ada, "workspace", ada, protocol.HarnessClaudeCode, 1)
	turn(ada, "workspace", bob, protocol.HarnessCodex, 2) // Bob in Ada's thread
	turn(bob, "workspace", "", protocol.HarnessCodex, 4)  // nobody named: whose thread it is
	turn(ada, "private", ada, protocol.HarnessClaudeCode, 8)
	turn(eve, "private", eve, protocol.HarnessClaudeCode, 16)
	to := time.Now().Add(time.Minute)

	read := func(viewer, harness string) map[string]protocol.UsageBreakdownRow {
		t.Helper()
		rows, err := store.UsageByMember(ctx, "default", viewer, &from, &to, harness)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]protocol.UsageBreakdownRow{}
		var cost float64
		var turns int64
		for _, r := range rows {
			out[r.Key] = r
			cost, turns = cost+r.CostUSD, turns+r.Turns
		}
		all, err := store.QueryUsageAnalyticsForUser(ctx, "default", viewer, &from, &to, harness, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		if all.Totals.TotalCostUSD != cost || all.Totals.TurnCount != turns {
			t.Errorf("%s, %q: the members are %v in %d turns, the totals %v in %d", viewer, harness, cost, turns, all.Totals.TotalCostUSD, all.Totals.TurnCount)
		}
		// The turns of one member are what their row says.
		for _, id := range []string{ada, bob, eve} {
			one, err := store.QueryUsageAnalyticsForUser(ctx, "default", viewer, &from, &to, harness, id, 50)
			if err != nil {
				t.Fatal(err)
			}
			if r := out[id]; one.Totals.TotalCostUSD != r.CostUSD || one.Totals.TurnCount != r.Turns || one.Totals.ThreadCount != r.Sessions || int64(len(one.Turns)) != r.Turns {
				t.Errorf("%s reads %d turns of %s, %+v, want %+v", viewer, len(one.Turns), id, one.Totals, r)
			}
		}
		return out
	}
	mine := read(ada, "")
	if a, b := mine[ada], mine[bob]; a.CostUSD != 9 || a.Turns != 2 || a.Sessions != 2 || a.Tokens != 220 || a.Label != "ada" || b.CostUSD != 6 || b.Turns != 2 || b.Label != "bob" {
		t.Errorf("Ada reads %+v and %+v", a, b)
	}
	if _, ok := mine[eve]; ok {
		t.Error("Ada reads who has turns only in a private thread")
	}
	if his := read(bob, ""); his[ada].CostUSD != 1 || his[bob].CostUSD != 6 {
		t.Errorf("Bob reads %+v", his)
	}
	if codex := read(ada, "codex"); len(codex) != 1 || codex[bob].Turns != 2 {
		t.Errorf("Codex alone: %+v", codex)
	}
}

// A turn in the last instant of a day counts for that day everywhere, and one at midnight for the next.
func TestUsageCountsATurnInOneDayOnly(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: "default", Name: "day", Email: "day-" + uuid.NewString()[:8] + "@t.test", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2020, 3, 2, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{midnight.Add(-500 * time.Microsecond), midnight} {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: "default", TargetID: "local-target", Title: "t", Harness: protocol.HarnessCodex, CreatedByUserID: u.ID, Visibility: "workspace"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: u.ID, UserMessage: "x", Harness: protocol.HarnessCodex, Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: th.ID, ModelKey: "m", InputTokens: 100, CostUSD: 1}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `UPDATE turn_usage SET created_at = $2 WHERE turn_id = $1`, tr.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []time.Time{midnight.AddDate(0, 0, -1), midnight} {
		to := from.AddDate(0, 0, 1)
		all, err := store.QueryUsageAnalyticsForUser(ctx, "default", u.ID, &from, &to, "", "", 5)
		if err != nil {
			t.Fatal(err)
		}
		members, err := store.UsageByMember(ctx, "default", u.ID, &from, &to, "")
		if err != nil {
			t.Fatal(err)
		}
		if all.Totals.TurnCount != 1 || len(all.Turns) != 1 || len(all.Daily) != 1 || all.Daily[0].Day != from.Format(time.DateOnly) || len(members) != 1 || members[0].Turns != 1 {
			t.Errorf("%s: %d turns, %d rows, days %+v, members %+v; want one of each", from.Format(time.DateOnly), all.Totals.TurnCount, len(all.Turns), all.Daily, members)
		}
	}
}
