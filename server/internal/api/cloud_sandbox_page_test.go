package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-452: rows whose match would say too much are left out of a page after it was read. The rows behind them must still be
// found, whatever the size of a page, and nothing may tell that something was left out.
func TestSandboxPagesReadOnPastWhatIsLeftOut(t *testing.T) {
	f := newSharingFixture(t)
	cloudOn(t, f)
	mine, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Personal", Slug: "mine-" + randomHex(4), TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, OnlyUserID: f.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	n := 0
	// add makes ended sandboxes, each newer than the ones before: "." somebody may see, "x" is in the personal project.
	add := func(rows string) (seen []string) {
		t.Helper()
		for _, kind := range rows {
			n++
			row := db.CloudSandboxRow{ID: fmt.Sprintf("sbx_%04d%s", n, randomHex(4)), RequestID: "req_" + randomHex(8), WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID,
				Kind: string(protocol.CloudSandboxKindThread), State: protocol.CloudSandboxKilled, RequestedAt: start.Add(time.Duration(n) * time.Second)}
			if kind == 'x' {
				row.ProjectID = mine.ID
			}
			if _, err := f.store.CreateCloudSandbox(f.ctx, row, db.CloudEventRow{Type: "requested"}); err != nil {
				t.Fatal(err)
			}
			if kind == '.' {
				seen = append(seen, row.ID)
			}
		}
		slices.Reverse(seen) // newest first
		return seen
	}
	f.srv.cfg.OfficialGateway.OwnerUserID = f.outsider.ID
	read := func(list, tok, q, cursor string, limit int) protocol.CloudSandboxPage {
		t.Helper()
		ws := f.teamWS.ID
		if strings.Contains(list, "admin") {
			ws = ""
		}
		rec := f.do(tok, ws, http.MethodGet, fmt.Sprintf("%s?q=%s&limit=%d&cursor=%s&workspaceId=%s", list, url.QueryEscape(q), limit, cursor, f.teamWS.ID), nil)
		var page protocol.CloudSandboxPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %.200s", list, rec.Code, rec.Body)
		}
		return page
	}
	lists := []struct{ name, path, token string }{{"workspace admin", "/api/cloud/sandboxes", f.adminTok}, {"operator", "/api/admin/cloud/sandboxes", f.outsideTok}}

	want := add("xx.x..xxx.xx")
	for _, l := range lists {
		for limit := 1; limit <= 5; limit++ {
			var got []string
			cursor := ""
			for pages := 1; ; pages++ {
				page := read(l.path, l.token, f.teamWS.ID, cursor, limit)
				for _, sb := range page.Sandboxes {
					got = append(got, sb.ID)
				}
				if full := len(page.Sandboxes) == limit; page.Next != "" && !full || len(page.Sandboxes) == 0 || pages > len(want) {
					t.Fatalf("%s, %d at a time: page %d has %d rows, a cursor %v", l.name, limit, pages, len(page.Sandboxes), page.Next != "")
				}
				if cursor = page.Next; cursor == "" {
					break
				}
				// The cursor names a row that was shown, never one that was left out.
				if at := page.Sandboxes[len(page.Sandboxes)-1]; cursor != db.EncodeCloudCursor(rowTime(t, f, at.ID), at.ID) {
					t.Errorf("%s: the cursor names something else than the last row", l.name)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s, %d at a time: %v, want %v", l.name, limit, got, want)
			}
		}
		// Without a search everything is listed, the personal ones cut down.
		if page := read(l.path, l.token, "", "", 200); len(page.Sandboxes) != n || page.Next != "" {
			t.Errorf("%s: %d of %d, %q", l.name, len(page.Sandboxes), n, page.Next)
		}
	}

	// Behind very many of them it stops, and says nothing about it.
	defer func(n int) { sandboxPageReads = n }(sandboxPageReads)
	sandboxPageReads = 2
	add(strings.Repeat("x", 210))
	for _, l := range lists {
		if page := read(l.path, l.token, f.teamWS.ID, "", 1); len(page.Sandboxes) != 0 || page.Next != "" {
			t.Errorf("%s: %d rows, %q", l.name, len(page.Sandboxes), page.Next)
		}
	}
	sandboxPageReads = 3
	for _, l := range lists {
		if page := read(l.path, l.token, f.teamWS.ID, "", 1); len(page.Sandboxes) != 1 || page.Sandboxes[0].ID != want[0] {
			t.Errorf("%s: %d rows", l.name, len(page.Sandboxes))
		}
	}
}

func rowTime(t *testing.T, f *sharingFixture, id string) time.Time {
	t.Helper()
	row, err := f.store.GetCloudSandbox(f.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return row.RequestedAt
}
