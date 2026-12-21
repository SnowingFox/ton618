package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-338 review v3: "Show more" pages by cursor (keyset), so an insert or removal above the
// shown rows never skips or repeats a row (M4); a full last page offers no further page (L5);
// the panel search is a literal substring, so % and _ are not wildcards (L6).
func TestIssuePanelCursorPagingAndLiteralSearch(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	cap := f.thread("workspace", true)
	mk := func(title string) protocol.Issue {
		t.Helper()
		iss, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, CaptainID: cap.ID, Title: title, Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal})
		if err != nil {
			t.Fatal(err)
		}
		return iss
	}
	for i := 1; i <= 65; i++ {
		mk(fmt.Sprintf("Row %02d", i))
	}
	type window struct {
		Status     string           `json:"status"`
		Count      int              `json:"count"`
		Issues     []protocol.Issue `json:"issues"`
		NextCursor string           `json:"nextCursor"`
	}
	type groups struct {
		Groups []window `json:"groups"`
	}
	type page struct {
		Issues     []protocol.Issue `json:"issues"`
		NextCursor string           `json:"nextCursor"`
	}
	get := func(path string, out any) {
		t.Helper()
		rec := f.do(f.creatorTok, ws, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
	}
	base := "/api/issues?paged=true&captainId=" + cap.ID + "&group=todo&limit=30"

	// First window, then an insert at the top and a removal inside the shown rows.
	var g groups
	get("/api/issues/groups?captainId="+cap.ID, &g)
	first := g.Groups[0]
	if len(first.Issues) != 30 || first.NextCursor == "" {
		t.Fatalf("window = %d rows, cursor %q", len(first.Issues), first.NextCursor)
	}
	mk("Inserted newest")
	if err := f.store.DeleteIssue(ctx, ws, first.Issues[3].ID); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, iss := range first.Issues {
		seen[iss.ID] = true
	}
	cursor := first.NextCursor
	for pages := 0; cursor != ""; pages++ {
		if pages > 5 {
			t.Fatal("paging never ended")
		}
		var p page
		get(base+"&after="+url.QueryEscape(cursor), &p)
		for _, iss := range p.Issues {
			if seen[iss.ID] {
				t.Fatalf("row %s repeated after a cursor", iss.Title)
			}
			seen[iss.ID] = true
		}
		cursor = p.NextCursor
	}
	// 65 original rows: every one reached exactly once (the inserted row sorts above the window).
	if len(seen) != 65 {
		t.Fatalf("cursor paging reached %d of 65 rows", len(seen))
	}

	// L5: exactly 60 more rows after a 30-row page end with no cursor on the page that fills it.
	cap2 := f.thread("workspace", true)
	for i := 1; i <= 60; i++ {
		if _, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, CaptainID: cap2.ID, Title: fmt.Sprintf("Exact %02d", i), Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal}); err != nil {
			t.Fatal(err)
		}
	}
	var p1, p2 page
	get("/api/issues?paged=true&captainId="+cap2.ID+"&group=todo&limit=30", &p1)
	if len(p1.Issues) != 30 || p1.NextCursor == "" {
		t.Fatalf("page 1 = %d rows, cursor %q", len(p1.Issues), p1.NextCursor)
	}
	get("/api/issues?paged=true&captainId="+cap2.ID+"&group=todo&limit=30&after="+url.QueryEscape(p1.NextCursor), &p2)
	if len(p2.Issues) != 30 || p2.NextCursor != "" {
		t.Fatalf("last full page = %d rows, cursor %q (want 30 rows and no cursor)", len(p2.Issues), p2.NextCursor)
	}
	var g2 groups
	get("/api/issues/groups?captainId="+cap2.ID+"&windows=todo:60", &g2)
	if len(g2.Groups[0].Issues) != 60 || g2.Groups[0].NextCursor != "" {
		t.Fatalf("window of the whole group = %d rows, cursor %q", len(g2.Groups[0].Issues), g2.Groups[0].NextCursor)
	}

	// L6: literal search.
	cap3 := f.thread("workspace", true)
	for _, title := range []string{"stage_2 rollout", "stage 2 rollout", "Hit 90% coverage", "Hit 900 tests", `path C:\tmp`} {
		if _, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, CaptainID: cap3.ID, Title: title, Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal}); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(search string) []string {
		var p page
		get("/api/issues?paged=true&captainId="+cap3.ID+"&search="+url.QueryEscape(search), &p)
		out := make([]string, 0, len(p.Issues))
		for _, iss := range p.Issues {
			out = append(out, iss.Title)
		}
		return out
	}
	for search, want := range map[string]string{"stage_2": "stage_2 rollout", "90%": "Hit 90% coverage", `C:\tmp`: `path C:\tmp`} {
		if got := titles(search); len(got) != 1 || got[0] != want {
			t.Fatalf("search %q = %v, want only %q", search, got, want)
		}
	}
	if got := titles("%"); len(got) != 1 {
		t.Fatalf(`search "%%" = %v, want only the row containing %%`, got)
	}
	var c struct {
		Total int `json:"total"`
	}
	get("/api/issues/counts?captainId="+cap3.ID+"&search="+url.QueryEscape("_"), &c)
	if c.Total != 1 {
		t.Fatalf(`count for "_" = %d, want 1`, c.Total)
	}
}

// TON-338 review v4 L9: an incomplete or malformed cursor is a 400, never a database error.
func TestIssuePanelMalformedCursorIs400(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	cap := f.thread("workspace", true)
	good := "/api/issues?paged=true&captainId=" + cap.ID + "&group=todo&limit=30"
	overflow := base64.RawURLEncoding.EncodeToString([]byte("2026-12-21T16:57:42Z|2147483648|abc"))
	for _, bad := range []string{"%21%21%21", "bm90LWEtY3Vyc29y", "MjAyNi0xMi0yMVQxNjo1Nzo0Mi4wNDY2", "fHw", "MjAyNi0xMi0yMVQxNjo1Nzo0Mlp8eHx5", overflow} {
		for _, path := range []string{good, "/api/issues/groups?captainId=" + cap.ID, "/api/issues/counts?captainId=" + cap.ID} {
			rec := f.do(f.creatorTok, ws, http.MethodGet, path+"&after="+bad, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("after=%s on %s: %d %s (want 400)", bad, path, rec.Code, rec.Body.String())
			}
		}
	}
}
