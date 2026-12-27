package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Every report counts the days of the time zone that is asked for, says which one it was, and counts in UTC when it doesn't
// know it (TON-553).
func TestUsageReportsCountTheDaysOfTheReader(t *testing.T) {
	f := newSharingFixture(t)
	usedSandboxes(t, f)
	th := f.thread("workspace", false)
	tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: f.creator.ID, UserMessage: "x", Harness: protocol.HarnessCodex, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.InsertTurnUsage(f.ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: th.ID, ModelKey: "m", InputTokens: 100, CostUSD: 1}); err != nil {
		t.Fatal(err)
	}
	// 20:00 UTC is the next day in Singapore.
	at := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3).Add(20 * time.Hour)
	mustExecAPI(t, f.store, `UPDATE turn_usage SET created_at = $2 WHERE turn_id = $1`, tr.ID, at)
	span := "from=" + at.Add(-time.Hour).Format(time.RFC3339) + "&to=" + at.Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct{ tz, zone, day string }{
		{"Asia/Singapore", "Asia/Singapore", at.Add(8 * time.Hour).Format(time.DateOnly)},
		{"", "UTC", at.Format(time.DateOnly)},
		{"UTC", "UTC", at.Format(time.DateOnly)},
		{"Mars/Olympus", "UTC", at.Format(time.DateOnly)},
		{"Local", "UTC", at.Format(time.DateOnly)},
		{"../../etc/passwd", "UTC", at.Format(time.DateOnly)},
		{"Asia" + strings.Repeat("/", 300) + "Singapore", "UTC", at.Format(time.DateOnly)}, // Go finds it, and Postgres refuses the name
	} {
		read := func(path string, out any) {
			t.Helper()
			rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, path+"?"+span+"&tz="+tc.tz, nil)
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), out) != nil {
				t.Fatalf("%s in %q: %d %.200s", path, tc.tz, rec.Code, rec.Body)
			}
		}
		var turns protocol.UsageAnalyticsResponse
		var boxes protocol.CloudSandboxUsage
		var sums struct {
			TimeZone string `json:"timeZone"`
		}
		read("/api/usage", &turns)
		read("/api/usage/sandboxes", &boxes)
		read("/api/usage/summary", &sums)
		if turns.TimeZone != tc.zone || boxes.TimeZone != tc.zone || sums.TimeZone != tc.zone {
			t.Errorf("%q: counted in %q, %q and %q, want %q", tc.tz, turns.TimeZone, boxes.TimeZone, sums.TimeZone, tc.zone)
		}
		if len(turns.Daily) != 1 || turns.Daily[0].Day != tc.day || turns.Daily[0].Turns != 1 || len(boxes.Days) != 1 || boxes.Days[0].Date != tc.day {
			t.Errorf("%q: turns %+v, sandboxes %+v, want %s", tc.tz, turns.Daily, boxes.Days, tc.day)
		}
	}
}
