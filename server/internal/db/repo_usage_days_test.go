package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn counts for the day that it was in the reader's time zone, and every day of the range is there once, also where the
// clocks change (TON-553).
func TestUsageCountsTheDaysOfAZone(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		zone     string
		turns    []string // moments in UTC
		from, to string
		want     map[string]int64 // day: turns
	}{
		"UTC": {"UTC", []string{"2020-03-01T15:59:59Z", "2020-03-01T16:00:00Z"}, "2020-03-01T00:00:00Z", "2020-03-03T00:00:00Z",
			map[string]int64{"2020-03-01": 2, "2020-03-02": 0}},
		"Singapore, midnight is 16:00 UTC": {"Asia/Singapore", []string{"2020-03-01T15:59:59Z", "2020-03-01T16:00:00Z"}, "2020-02-29T16:00:00Z", "2020-03-02T16:00:00Z",
			map[string]int64{"2020-03-01": 1, "2020-03-02": 1}},
		"New York, a day of 23 hours": {"America/New_York", []string{"2020-03-08T04:59:59Z", "2020-03-08T05:00:00Z", "2020-03-09T03:59:59Z", "2020-03-09T04:00:00Z"}, "2020-03-07T05:00:00Z", "2020-03-10T04:00:00Z",
			map[string]int64{"2020-03-07": 1, "2020-03-08": 2, "2020-03-09": 1}},
		"Beirut, a day that begins at one o'clock": {"Asia/Beirut", []string{"2020-03-28T21:59:59Z", "2020-03-28T22:00:00Z"}, "2020-03-27T22:00:00Z", "2020-03-30T21:00:00Z",
			map[string]int64{"2020-03-28": 1, "2020-03-29": 1, "2020-03-30": 0}},
		"Apia, which left out a day: it stays empty": {"Pacific/Apia", []string{"2011-12-30T09:59:59Z", "2011-12-30T10:00:00Z"}, "2011-12-29T10:00:00Z", "2011-12-31T10:00:00Z",
			map[string]int64{"2011-12-29": 1, "2011-12-30": 0, "2011-12-31": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "zone", Slug: "zone-" + uuid.NewString()[:8]})
			if err != nil {
				t.Fatal(err)
			}
			// What a deleted thread used stays, so the whole workspace has to go.
			t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })
			u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Name: "zone", Email: "zone-" + uuid.NewString()[:8] + "@t.test", Role: "member"})
			if err != nil {
				t.Fatal(err)
			}
			moment := func(s string) time.Time {
				at, err := time.Parse(time.RFC3339, s)
				if err != nil {
					t.Fatal(err)
				}
				return at
			}
			var turns []time.Time
			for _, s := range tc.turns {
				turns = append(turns, moment(s))
			}
			usageAt(t, store, ws.ID, u.ID, turns...)
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			from, to := moment(tc.from), moment(tc.to).Add(-time.Millisecond) // as the page asks for a day: the end counts
			got, err := store.QueryUsageAnalyticsForUser(ctx, ws.ID, u.ID, &from, &to, "", 10, loc)
			if err != nil {
				t.Fatal(err)
			}
			if got.TimeZone != tc.zone || got.Totals.TurnCount != int64(len(turns)) || len(got.Daily) != len(tc.want) {
				t.Fatalf("%s, %d turns, days %+v, want %v", got.TimeZone, got.Totals.TurnCount, got.Daily, tc.want)
			}
			for i, day := range got.Daily {
				if want, ok := tc.want[day.Day]; !ok || day.Turns != want || i > 0 && day.Day <= got.Daily[i-1].Day {
					t.Errorf("%s: %d turns, want %v in order", day.Day, day.Turns, tc.want)
				}
			}
		})
	}
	for name, want := range map[string]bool{"UTC": true, "Asia/Singapore": true, "Mars/Olympus": false, "": false} {
		if got := store.KnowsTimeZone(ctx, name); got != want {
			t.Errorf("%q: known %v, want %v", name, got, want)
		}
	}
	ended, stop := context.WithCancel(ctx)
	stop()
	if !store.KnowsTimeZone(ended, "Asia/Singapore") {
		t.Error("the database can't be asked, and the zone counts as unknown")
	}
}

// usageAt makes a turn of its own thread for the person at each of these moments.
func usageAt(t *testing.T, store *db.DB, workspaceID, userID string, moments ...time.Time) {
	t.Helper()
	ctx := context.Background()
	for _, at := range moments {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: workspaceID, TargetID: "local-target", Title: "t", Harness: protocol.HarnessCodex, CreatedByUserID: userID, Visibility: "workspace"})
		if err != nil {
			t.Fatal(err)
		}
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: userID, UserMessage: "x", Harness: protocol.HarnessCodex, Status: protocol.TurnStatusCompleted})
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
}
