package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWorkstreamTrackingIssue(t *testing.T) {
	f := newSharingFixture(t)
	ctx, ws := f.ctx, f.teamWS.ID
	target := "tgt-" + ws
	proj, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: ws, TargetID: target, Name: "Atlas", Cwd: t.TempDir(), IssuePrefix: "ATL"})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name": "Release checklist", "runOn": "target", "targetId": target, "projectId": proj.ID, "memberUserIds": []string{f.editor.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	detail := decodeDetail(t, rec.Body.Bytes())
	tracker := detail.Issue
	if tracker == nil || tracker.Code != "ATL-1" || tracker.Status != "todo" || tracker.Priority != "normal" || tracker.CreatorUserID != f.creator.ID || tracker.AssigneeUserID != f.creator.ID || tracker.UpdatedAt == "" {
		t.Fatalf("tracker: %+v", tracker)
	}
	issue, err := f.store.GetIssue(ctx, ws, tracker.ID)
	if err != nil || issue.WorkspaceID != ws || issue.ProjectID != proj.ID || issue.CaptainID != detail.ID || issue.WorkstreamID != detail.ID || issue.AssignedThreadID != detail.ID || !slices.Equal(issue.Labels, []string{"workstream"}) || issue.Title != detail.Title || len(issue.Links) != 1 || issue.Links[0].ThreadID != detail.ID {
		t.Fatalf("native issue: %+v %v", issue, err)
	}
	events, err := f.store.ListIssueEvents(ctx, issue.ID, "all", 10)
	if err != nil || !slices.ContainsFunc(events, func(e protocol.IssueEvent) bool {
		return e.Kind == "created" && e.ActorKind == "user" && e.ActorID == f.creator.ID
	}) {
		t.Fatalf("actor: %+v %v", events, err)
	}

	if openOutcomes, err := f.store.ListOpenOutcomesForCaptainSpendCheck(ctx, detail.ID); err != nil || len(openOutcomes) != 0 {
		t.Fatalf("unexpected automatic outcome: %+v %v", openOutcomes, err)
	}
	parent, err := f.store.CreateIssue(ctx, protocol.Issue{Title: "Public release", WorkspaceID: ws})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/issues/" + issue.ID
	if r := f.do(f.creatorTok, ws, "PATCH", path, map[string]string{"parentIssueId": parent.ID}); r.Code != 200 {
		t.Fatalf("attach to public parent: %d %s", r.Code, r.Body)
	}
	checkParent := func(tok string, count int) {
		t.Helper()
		r := f.do(tok, ws, "GET", "/api/issues/"+parent.ID, nil)
		var got protocol.IssueDetail
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &got) != nil || got.Issue.SubIssueCount != count || len(got.SubIssues) != count || got.Issue.SubIssueDoneCount > count {
			t.Fatalf("parent expected %d visible children: %d %s", count, r.Code, r.Body)
		}
		if count == 0 && (strings.Contains(r.Body.String(), issue.ID) || strings.Contains(r.Body.String(), issue.Title)) {
			t.Fatalf("parent event leaked private child: %s", r.Body)
		}
	}
	checkParent(f.viewerTok, 0)
	checkParent(f.editorTok, 1)
	fullParent, err := f.store.GetIssue(ctx, ws, parent.ID)
	event, ok := f.srv.issueEvent(ctx, "issue.updated", parent.ID, &fullParent, nil)
	if err != nil || !ok || event.Issue.SubIssueCount != 0 {
		t.Fatal("public event leaked private count")
	}
	audience := func(ids ...string) {
		t.Helper()
		ev, ok := f.srv.issueEvent(ctx, "issue.updated", issue.ID, &issue, nil)
		if !ok || !slices.Equal(ev.OnlyUserIDs, ids) || len(ev.Issue.Links) != 1 {
			t.Fatalf("wrong audience or missing primary link: %+v", ev)
		}
	}
	audience(f.creator.ID, f.editor.ID)
	for _, user := range []struct{ tok, workspace string }{{f.viewerTok, ws}, {f.outsideTok, f.otherWS.ID}} {
		for _, method := range []string{"GET", "PATCH"} {
			if r := f.do(user.tok, user.workspace, method, path, map[string]string{"status": "done"}); r.Code != 404 {
				t.Fatalf("%s for non-member: %d %s", method, r.Code, r.Body)
			}
		}
		for _, index := range []string{"/api/issues", "/api/workstreams"} {
			if r := f.do(user.tok, user.workspace, "GET", index, nil); r.Code != 200 || strings.Contains(r.Body.String(), issue.ID) {
				t.Fatalf("non-member list: %s %d %s", index, r.Code, r.Body)
			}
		}
	}
	if r := f.do(f.editorTok, ws, "PATCH", path, map[string]any{"status": "in_review", "priority": "high"}); r.Code != 200 {
		t.Fatalf("update: %d %s", r.Code, r.Body)
	}
	child, err := f.store.CreateIssue(ctx, protocol.Issue{Title: "Package release", WorkspaceID: ws, CaptainID: detail.ID, ParentIssueID: tracker.ID, Status: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateOutcome(ctx, db.NewOutcome{WorkspaceID: ws, CaptainID: detail.ID, Metric: "Adoption", Direction: "higher", Status: protocol.OutcomeScoping}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, ProjectID: proj.ID, Title: "Unrelated project task", Labels: []string{"workstream"}}); err != nil {
		t.Fatal(err)
	}
	open, err := f.srv.listOpenIssuesForBot(ctx, ws, proj.ID, detail.ID)
	if err != nil || len(open) != 1 || open[0].ID != tracker.ID {
		t.Fatalf("unrelated project issues reached workstream: %+v %v", open, err)
	}
	r := f.do(f.editorTok, ws, "GET", "/api/workstreams", nil)
	var list []protocol.WorkstreamCard
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &list) != nil || len(list) != 1 || list[0].Issue == nil {
		t.Fatalf("list: %s", r.Body)
	}
	got := list[0].Issue
	if got.ID != issue.ID || got.Status != "in_review" || got.Priority != "high" || got.SubIssueCounts == nil || got.SubIssueCounts.Done != 1 || got.SubIssueCounts.Total != 1 || list[0].OutcomesCount != 1 {
		t.Fatalf("list summary: %s", r.Body)
	}
	for _, url := range []string{path, path + "/links/" + issue.Links[0].ID} {
		if r := f.do(f.creatorTok, ws, "DELETE", url, nil); r.Code != 409 {
			t.Fatalf("disconnect primary: %s %d %s", url, r.Code, r.Body)
		}
	}
	if r := f.do(f.creatorTok, ws, "PATCH", path, map[string]any{"captainId": nil}); r.Code != 409 {
		t.Fatalf("detach private owner: %d %s", r.Code, r.Body)
	}
	if r := f.do(f.creatorTok, ws, "PATCH", path, map[string]string{"status": "done"}); r.Code != 200 {
		t.Fatalf("close: %d %s", r.Code, r.Body)
	}
	if code, err := f.store.WorkstreamIssueCode(ctx, ws, detail.ID); err != nil || code != tracker.Code {
		t.Fatalf("closed tracker for preamble: %s %v", code, err)
	}
	if r := f.do(f.creatorTok, ws, "PUT", "/api/workstreams/"+detail.ID+"/members", map[string]any{"userIds": []string{}}); r.Code != 200 {
		t.Fatalf("remove member: %s", r.Body)
	}
	checkParent(f.editorTok, 0)
	audience(f.creator.ID)
	for _, url := range []string{path, "/api/issues/" + issue.Code, path + "/events", "/api/workstreams/" + detail.ID} {
		if r := f.do(f.editorTok, ws, "GET", url, nil); r.Code != 404 {
			t.Fatalf("removed member can open %s: %d %s", url, r.Code, r.Body)
		}
	}
	for _, url := range []string{"/api/issues?q=Release", "/api/issues?threadId=" + detail.ID, "/api/issues/" + parent.ID + "/events", "/api/workstreams"} {
		if r := f.do(f.editorTok, ws, "GET", url, nil); r.Code != 200 || strings.Contains(r.Body.String(), issue.ID) || strings.Contains(r.Body.String(), issue.Title) {
			t.Fatalf("revoked member sees %s: %d %s", url, r.Code, r.Body)
		}
	}
	if err := f.store.DeleteThread(ctx, detail.ID); err != nil {
		t.Fatal(err)
	}
	checkParent(f.viewerTok, 0)
	for _, ref := range []string{child.ID, child.Code, issue.Code} {
		if r := f.do(f.viewerTok, ws, "GET", "/api/issues/"+ref, nil); r.Code != 404 {
			t.Fatalf("deleted Workstream exposed %s: %d %s", ref, r.Code, r.Body)
		}
	}
	if r := f.do(f.viewerTok, ws, "GET", "/api/issues?q=release", nil); r.Code != 200 || strings.Contains(r.Body.String(), child.Title) || strings.Contains(r.Body.String(), issue.Title) {
		t.Fatalf("search after delete: %d %s", r.Code, r.Body)
	}
	if _, ok := f.srv.issueEvent(ctx, "issue.updated", issue.ID, &issue, nil); ok {
		t.Fatal("broadcast after owner thread deletion")
	}
	if _, err := f.store.GetIssue(ctx, ws, tracker.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("orphaned private tracking issue: %v", err)
	}
}
