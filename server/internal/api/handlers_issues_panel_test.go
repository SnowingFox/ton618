package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-338 v2: the panel Issues tab counts per status group on the server (one query, same
// visibility as the list), pages each group from the server, and runs search and filters there.
func TestIssuePanelCountsGroupPagesAndFilters(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	privCap := f.thread("private", true) // creator + editor see it; viewer does not
	pubCap := f.thread("workspace", true)
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: pubCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(capID, title string, st protocol.IssueStatus, prio protocol.IssuePriority, labels []string, assigned string) protocol.Issue {
		t.Helper()
		iss, err := f.store.CreateIssue(ctx, protocol.Issue{
			WorkspaceID: ws, CaptainID: capID, Title: title, Status: st, Priority: prio, Labels: labels, AssignedThreadID: assigned,
		})
		if err != nil {
			t.Fatal(err)
		}
		return iss
	}
	for i := 1; i <= 35; i++ {
		mk(pubCap.ID, fmt.Sprintf("Todo %d", i), protocol.IssueStatusTodo, protocol.IssuePriorityNormal, nil, "")
	}
	mk(pubCap.ID, "Urgent bug", protocol.IssueStatusInProgress, protocol.IssuePriorityUrgent, []string{"backend"}, "")
	mk(pubCap.ID, "Waiting on owner", protocol.IssueStatusInProgress, protocol.IssuePriorityHigh, nil, crew.ID)
	asked := mk(pubCap.ID, "Plain title", protocol.IssueStatusTodo, protocol.IssuePriorityLow, nil, "")
	mk(pubCap.ID, "Done thing", protocol.IssueStatusDone, protocol.IssuePriorityNormal, []string{"frontend"}, "")
	mk(privCap.ID, "Private secret", protocol.IssueStatusTodo, protocol.IssuePriorityNormal, nil, "")
	if _, err := f.store.CreateIssueAsk(ctx, ws, asked.ID, db.CreateIssueAskInput{Question: "Ship the zebra rollout?"}); err != nil {
		t.Fatal(err)
	}
	// An assigned crew thread waiting on the owner lifts its issue into needs_you (Issue.NeedsYou).
	if err := f.store.UpdateThreadStatus(ctx, crew.ID, protocol.ThreadStatusAwaitingQuestion); err != nil {
		t.Fatal(err)
	}

	get := func(tok, path string, out any) {
		t.Helper()
		rec := f.do(tok, ws, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %v %s", path, err, rec.Body.String())
		}
	}
	type counts struct {
		Total  int `json:"total"`
		Groups []struct {
			Status string `json:"status"`
			Count  int    `json:"count"`
		} `json:"groups"`
	}
	countOf := func(c counts) map[string]int {
		m := map[string]int{}
		for _, g := range c.Groups {
			m[g.Status] = g.Count
		}
		return m
	}
	type page struct {
		Issues     []protocol.Issue `json:"issues"`
		NextCursor string           `json:"nextCursor"`
	}

	// Counts: one entry per non-empty group, in panel order. needs_you holds the asked issue (an
	// ask sets needs_you) and the derived one whose crew thread waits on the owner.
	var c counts
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID, &c)
	if m := countOf(c); c.Total != 39 || m["todo"] != 35 || m["in_progress"] != 1 || m["needs_you"] != 2 || m["done"] != 1 {
		t.Fatalf("counts = %+v", c)
	}
	if c.Groups[0].Status != "needs_you" {
		t.Fatalf("groups not in panel order: %+v", c.Groups)
	}

	// Group pages: the first 30 Todo, then the rest; the needs-you row is not in in_progress.
	var p1, p2, ip page
	get(f.creatorTok, "/api/issues?paged=true&captainId="+pubCap.ID+"&group=todo&limit=30", &p1)
	if len(p1.Issues) != 30 || p1.NextCursor == "" {
		t.Fatalf("todo page 1 = %d issues, cursor %q", len(p1.Issues), p1.NextCursor)
	}
	get(f.creatorTok, fmt.Sprintf("/api/issues?paged=true&captainId=%s&group=todo&limit=30&after=%s", pubCap.ID, url.QueryEscape(p1.NextCursor)), &p2)
	if len(p2.Issues) != 5 || p2.NextCursor != "" {
		t.Fatalf("todo page 2 = %d issues, cursor %q", len(p2.Issues), p2.NextCursor)
	}
	get(f.creatorTok, "/api/issues?paged=true&captainId="+pubCap.ID+"&group=in_progress", &ip)
	if len(ip.Issues) != 1 || ip.Issues[0].Title != "Urgent bug" {
		t.Fatalf("in_progress group = %+v", ip.Issues)
	}

	// Search matches labels and the pending ask's question, server-side, with matching counts.
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID+"&search=backend", &c)
	if c.Total != 1 || countOf(c)["in_progress"] != 1 {
		t.Fatalf("label search counts = %+v", c)
	}
	var hit page
	get(f.creatorTok, "/api/issues?paged=true&captainId="+pubCap.ID+"&search=zebra", &hit)
	if len(hit.Issues) != 1 || hit.Issues[0].ID != asked.ID {
		t.Fatalf("ask search = %+v", hit.Issues)
	}
	// Filters: priorities, labels and status groups combine with AND across kinds.
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID+"&priorities=urgent,high", &c)
	if c.Total != 2 {
		t.Fatalf("priority filter counts = %+v", c)
	}
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID+"&labels=frontend&groups=done,cancelled", &c)
	if c.Total != 1 || countOf(c)["done"] != 1 {
		t.Fatalf("label+group filter counts = %+v", c)
	}

	// Groups: one request answers every group's count and first rows; windows override a group.
	type window struct {
		Status     string           `json:"status"`
		Count      int              `json:"count"`
		Issues     []protocol.Issue `json:"issues"`
		NextCursor string           `json:"nextCursor"`
	}
	var g struct {
		Total  int      `json:"total"`
		Groups []window `json:"groups"`
		Labels []string `json:"labels"`
	}
	get(f.creatorTok, "/api/issues/groups?captainId="+pubCap.ID+"&windows=todo:32", &g)
	byStatus := map[string]window{}
	for _, w := range g.Groups {
		byStatus[w.Status] = w
	}
	if g.Total != 39 || len(byStatus["todo"].Issues) != 32 || byStatus["todo"].Count != 35 || byStatus["todo"].NextCursor == "" {
		t.Fatalf("groups todo = %+v (total %d)", byStatus["todo"], g.Total)
	}
	if len(byStatus["needs_you"].Issues) != 2 || byStatus["needs_you"].NextCursor != "" {
		t.Fatalf("groups needs_you = %+v", byStatus["needs_you"])
	}
	// The window's cursor continues it with no overlap.
	var rest page
	get(f.creatorTok, "/api/issues?paged=true&captainId="+pubCap.ID+"&group=todo&limit=30&after="+url.QueryEscape(byStatus["todo"].NextCursor), &rest)
	seenIDs := map[string]bool{}
	for _, iss := range append(byStatus["todo"].Issues, rest.Issues...) {
		if seenIDs[iss.ID] {
			t.Fatalf("window and page overlap at %s", iss.Code)
		}
		seenIDs[iss.ID] = true
	}
	if len(seenIDs) != 35 {
		t.Fatalf("window + page = %d distinct todo issues, want 35", len(seenIDs))
	}
	if strings.Join(g.Labels, ",") != "backend,frontend" {
		t.Fatalf("label facets = %v", g.Labels)
	}

	// Roots: a sub-issue of an issue in the same captain hides; counts follow.
	child, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, CaptainID: pubCap.ID, Title: "Child", Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal, ParentIssueID: asked.ID})
	if err != nil {
		t.Fatal(err)
	}
	var all, roots counts
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID, &all)
	get(f.creatorTok, "/api/issues/counts?captainId="+pubCap.ID+"&roots=true", &roots)
	if all.Total != 40 || roots.Total != 39 {
		t.Fatalf("roots counts: all %d roots %d (child %s)", all.Total, roots.Total, child.Code)
	}

	// Visibility: the viewer can't see the private captain; counts and pages agree.
	get(f.creatorTok, "/api/issues/counts?captainId="+privCap.ID, &c)
	if c.Total != 1 {
		t.Fatalf("creator private counts = %+v", c)
	}
	var vc counts
	get(f.viewerTok, "/api/issues/counts?captainId="+privCap.ID, &vc)
	if vc.Total != 0 || len(vc.Groups) != 0 {
		t.Fatalf("viewer sees private counts: %+v", vc)
	}

	// L3: an unavailable reference still answers paged=true with the envelope.
	for _, path := range []string{
		"/api/issues?paged=true&captainId=" + privCap.ID,
		"/api/issues?paged=true&captainId=missing-captain",
		"/api/issues?paged=true&parentIssueId=missing-parent",
		"/api/issues?paged=true&threadId=" + privCap.ID,
		"/api/issues?paged=true&assignee=" + privCap.ID,
	} {
		rec := f.do(f.viewerTok, ws, http.MethodGet, path, nil)
		body := strings.TrimSpace(rec.Body.String())
		if rec.Code != http.StatusOK || !strings.HasPrefix(body, "{") {
			t.Fatalf("%s: %d %s (want an envelope)", path, rec.Code, body)
		}
		var empty page
		_ = json.Unmarshal(rec.Body.Bytes(), &empty)
		if len(empty.Issues) != 0 || empty.NextCursor != "" {
			t.Fatalf("%s: %s", path, body)
		}
	}
	// Old clients still get a bare array for an unavailable reference.
	if body := strings.TrimSpace(f.do(f.viewerTok, ws, http.MethodGet, "/api/issues?captainId="+privCap.ID, nil).Body.String()); body != "[]" {
		t.Fatalf("unpaged unavailable captain = %s", body)
	}
}
