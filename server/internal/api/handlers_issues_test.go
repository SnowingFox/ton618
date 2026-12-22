package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestParseGHIssueListJSON(t *testing.T) {
	raw := `[
		{
			"number": 42,
			"title": "  Fix websocket reconnect  ",
			"url": "https://github.com/example-org/demo/issues/42",
			"state": "OPEN",
			"labels": [{"name": "bug"}, {"name": "realtime"}],
			"body": "Reconnect drops events",
			"updatedAt": "2026-12-10T10:00:00Z"
		},
		{
			"number": 43,
			"title": "Add metrics",
			"url": "https://github.com/example-org/demo/issues/43",
			"state": "CLOSED",
			"labels": ["enhancement", "  "],
			"body": "Done"
		},
		{
			"number": 0,
			"title": "Invalid",
			"url": ""
		}
	]`

	issues, err := parseGHIssueListJSON([]byte(raw))
	if err != nil {
		t.Fatalf("parseGHIssueListJSON: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("expected 2 valid issues, got %d: %+v", len(issues), issues)
	}
	if issues[0].Number != 42 || issues[0].Title != "Fix websocket reconnect" || issues[0].State != "open" {
		t.Fatalf("unexpected first issue: %+v", issues[0])
	}
	if len(issues[0].Labels) != 2 || issues[0].Labels[0] != "bug" || issues[0].Labels[1] != "realtime" {
		t.Fatalf("unexpected object labels: %+v", issues[0].Labels)
	}
	if issues[1].Number != 43 || issues[1].State != "closed" || len(issues[1].Labels) != 1 || issues[1].Labels[0] != "enhancement" {
		t.Fatalf("unexpected second issue: %+v", issues[1])
	}

	if _, err := parseGHIssueListJSON([]byte("not-json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestNullableStringFieldJSON(t *testing.T) {
	type payload struct {
		Parent   nullableStringField `json:"parentIssueId"`
		Assigned nullableStringField `json:"assignedThreadId"`
	}

	var p1 payload
	if err := json.Unmarshal([]byte(`{}`), &p1); err != nil {
		t.Fatal(err)
	}
	if p1.Parent.Set || p1.Assigned.Set {
		t.Fatalf("omitted fields must have Set=false: %+v", p1)
	}

	var p2 payload
	if err := json.Unmarshal([]byte(`{"parentIssueId": null, "assignedThreadId": " TH-12 "}`), &p2); err != nil {
		t.Fatal(err)
	}
	if !p2.Parent.Set || p2.Parent.Value != "" {
		t.Fatalf("null field should set Set=true, Value=\"\": %+v", p2.Parent)
	}
	if !p2.Assigned.Set || p2.Assigned.Value != "TH-12" {
		t.Fatalf("string field should trim whitespace: %+v", p2.Assigned)
	}
}

func TestNormalizeGitHubIssueState(t *testing.T) {
	if got, ok := normalizeGitHubIssueState("", "open"); !ok || got != "open" {
		t.Fatalf("empty default: got %q ok=%v", got, ok)
	}
	if got, ok := normalizeGitHubIssueState("CLOSED", "open"); !ok || got != "closed" {
		t.Fatalf("closed: got %q ok=%v", got, ok)
	}
	if _, ok := normalizeGitHubIssueState("invalid", "open"); ok {
		t.Fatal("expected invalid state to fail")
	}
}

func TestIssuesValidationWithoutDB(t *testing.T) {
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}}).Router()

	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "127.0.0.1:8618"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := call(http.MethodPost, "/api/issues", `{"title":"   "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty title: got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/issues", `{"title":"x","status":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid status: got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/issues", `{"title":"x","priority":"bogus"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid priority: got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/issues/import-github", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("import missing projectId: got %d (%s)", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/issues/import-github", `{"projectId":"p1","state":"weird"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("import bad state: got %d (%s)", rec.Code, rec.Body.String())
	}
}

func TestIssuesCRUDLinksCommentsAndFilters(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])
	prefix := "T" + suffix

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "Issues Test " + prefix,
		Cwd:         t.TempDir(),
		IssuePrefix: prefix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Worker thread",
		Harness:     protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create parent issue
	rec := do(http.MethodPost, "/api/issues", `{"projectId":"`+proj.ID+`","title":"Ship issues API","description":"REST handlers","priority":"high","labels":["backend"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/issues parent: %d %s", rec.Code, rec.Body.String())
	}
	var parent protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &parent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, parent.ID) })
	if parent.Code != prefix+"-1" || parent.Status != protocol.IssueStatusTodo || parent.Priority != protocol.IssuePriorityHigh {
		t.Fatalf("unexpected parent issue: %+v", parent)
	}

	// 2. Create child sub-issue referencing parent by code
	rec = do(http.MethodPost, "/api/issues", `{"parentIssueId":"`+parent.Code+`","title":"Add links endpoint","status":"in-progress"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/issues child: %d %s", rec.Code, rec.Body.String())
	}
	var child protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &child); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, child.ID) })
	if child.ParentIssueID != parent.ID || child.ProjectID != proj.ID || child.Status != protocol.IssueStatusInProgress {
		t.Fatalf("unexpected child issue: %+v", child)
	}

	// 3. List filters: rootOnly & parentIssueId
	rec = do(http.MethodGet, "/api/issues?projectId="+proj.ID+"&rootOnly=true", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET rootOnly: %d %s", rec.Code, rec.Body.String())
	}
	var roots []protocol.Issue
	_ = json.Unmarshal(rec.Body.Bytes(), &roots)
	if len(roots) != 1 || roots[0].ID != parent.ID || roots[0].SubIssueCount != 1 {
		t.Fatalf("expected 1 root issue with subIssueCount=1, got %+v", roots)
	}

	// 4. PATCH issue: assign thread by short code, then clear parentIssueId and assignedThreadId with null
	rec = do(http.MethodPatch, "/api/issues/"+child.Code, `{"assignedThreadId":"`+thr.Code+`","status":"in_review"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH assign: %d %s", rec.Code, rec.Body.String())
	}
	var patched protocol.Issue
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.AssignedThreadID != thr.ID || patched.Status != protocol.IssueStatusInReview || len(patched.Links) != 1 {
		t.Fatalf("unexpected patched issue: %+v", patched)
	}

	rec = do(http.MethodPatch, "/api/issues/"+child.ID, `{"parentIssueId":null,"assignedThreadId":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear nullable: %d %s", rec.Code, rec.Body.String())
	}
	// Decode into a fresh value: cleared fields are omitempty, so reusing the
	// previous response would keep its stale parent and assignee.
	patched = protocol.Issue{}
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.ParentIssueID != "" || patched.AssignedThreadID != "" {
		t.Fatalf("expected nullable fields cleared, got %+v", patched)
	}

	// 5. Add PR link & comment, verify GET detail by short code
	rec = do(http.MethodPost, "/api/issues/"+parent.Code+"/links", `{"kind":"pr","prUrl":"https://github.com/example-org/demo/pull/88"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST link: %d %s", rec.Code, rec.Body.String())
	}
	var link protocol.IssueLink
	_ = json.Unmarshal(rec.Body.Bytes(), &link)
	if link.Repo != "example-org/demo" || link.PRNumber != 88 {
		t.Fatalf("expected parsed repo/prNumber on link: %+v", link)
	}

	// Body author fields are ignored: the comment is the caller's (TON-125).
	rec = do(http.MethodPost, "/api/issues/"+parent.Code+"/comments", `{"body":"Looks solid","authorKind":"bot","authorName":"Ops"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST comment: %d %s", rec.Code, rec.Body.String())
	}
	var posted protocol.IssueComment
	_ = json.Unmarshal(rec.Body.Bytes(), &posted)
	if posted.AuthorKind != string(protocol.IssueActorUser) || posted.AuthorID != db.DefaultUserID || posted.AuthorName == "Ops" {
		t.Fatalf("comment author = %s/%s/%q, want the calling user", posted.AuthorKind, posted.AuthorID, posted.AuthorName)
	}

	rec = do(http.MethodGet, "/api/issues/"+parent.Code, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET detail: %d %s", rec.Code, rec.Body.String())
	}
	var detail protocol.IssueDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Issue.ID != parent.ID || len(detail.Links) != 1 || len(detail.Comments) != 1 {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	// 6. Remove link & delete issue
	rec = do(http.MethodDelete, "/api/issues/"+parent.Code+"/links/"+link.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE link: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodDelete, "/api/issues/"+parent.Code, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE issue: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/api/issues/"+parent.ID, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", rec.Code)
	}
}

func TestIssueActorsEventsFiltersAndDueAt(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "Issue Actors " + suffix,
		Cwd:         t.TempDir(),
		IssuePrefix: "A" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	mkThread := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, TargetID: db.DefaultLocalTargetID,
			Title: title, Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	bot := mkThread("Actor Bot "+suffix, true, "")
	crew := mkThread("Actor Crew "+suffix, false, bot.ID)

	tokens := map[string]auth.Principal{
		"ton_tt_bot":  {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: bot.ID, TurnID: "tu-bot"},
		"ton_tt_crew": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: crew.ID, TurnID: "tu-crew"},
	}
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Auth: fakeResolver{tokens: tokens}}).Router()
	// token "" is the loopback local owner (user actor).
	do := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token == "" {
			req.RemoteAddr = "127.0.0.1:50000"
			req.Host = "127.0.0.1:8618"
		} else {
			req.RemoteAddr = "192.168.5.2:1"
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder, want int, v any) {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body.String())
		}
		if v != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
				t.Fatalf("decode %s: %v", rec.Body.String(), err)
			}
		}
	}
	lastEvent := func(issueID string) protocol.IssueEvent {
		t.Helper()
		var evs []protocol.IssueEvent
		decode(do("", http.MethodGet, "/api/issues/"+issueID+"/events", ""), http.StatusOK, &evs)
		if len(evs) == 0 {
			t.Fatal("no events")
		}
		return evs[len(evs)-1]
	}

	// A local-owner CLI call inside an agent turn names its thread with the acting-thread
	// header; an unknown thread id falls back to the owner.
	actingDo := func(threadID, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/issues", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(ActingThreadHeader, threadID)
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "127.0.0.1:8618"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// Project-less issues so the project-scoped filter cases below stay exact.
	var viaHeader protocol.Issue
	decode(actingDo(bot.ID, `{"title":"Filed by bot CLI"}`), http.StatusCreated, &viaHeader)
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, viaHeader.ID) })
	if ev := lastEvent(viaHeader.ID); ev.ActorKind != protocol.IssueActorBot || ev.ActorID != bot.ID {
		t.Fatalf("acting-thread header actor = %+v, want bot %s", ev, bot.ID)
	}
	var viaBogus protocol.Issue
	decode(actingDo("no-such-thread", `{"title":"Bogus acting thread"}`), http.StatusCreated, &viaBogus)
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, viaBogus.ID) })
	if ev := lastEvent(viaBogus.ID); ev.ActorKind != protocol.IssueActorUser {
		t.Fatalf("unknown acting thread actor = %+v, want user", ev)
	}

	// Create with a YYYY-MM-DD due date: start of that day in UTC. Bad dates are rejected.
	var owned protocol.Issue
	decode(do("", http.MethodPost, "/api/issues", `{"projectId":"`+proj.ID+`","captainId":"`+bot.ID+`","title":"Owned by bot","dueAt":"2027-03-04"}`), http.StatusCreated, &owned)
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, owned.ID) })
	if owned.DueAt != "2027-03-04T00:00:00Z" {
		t.Fatalf("created dueAt = %q", owned.DueAt)
	}
	if ev := lastEvent(owned.ID); ev.Kind != protocol.IssueEventCreated || ev.ActorKind != protocol.IssueActorUser || ev.ActorID != db.DefaultUserID {
		t.Fatalf("created event = %+v", ev)
	}
	decode(do("", http.MethodPost, "/api/issues", `{"title":"bad due","dueAt":"tomorrow"}`), http.StatusBadRequest, nil)

	// PATCH via turn tokens records bot / thread actors.
	decode(do("ton_tt_bot", http.MethodPatch, "/api/issues/"+owned.Code, `{"status":"in_review"}`), http.StatusOK, nil)
	if ev := lastEvent(owned.ID); ev.Kind != protocol.IssueEventStatusChanged || ev.ActorKind != protocol.IssueActorBot ||
		ev.ActorID != bot.ID || ev.ActorName != bot.Title || ev.From != "todo" || ev.To != "in_review" {
		t.Fatalf("bot PATCH event = %+v", ev)
	}
	decode(do("ton_tt_crew", http.MethodPatch, "/api/issues/"+owned.Code, `{"priority":"urgent"}`), http.StatusOK, nil)
	if ev := lastEvent(owned.ID); ev.Kind != protocol.IssueEventPriorityChanged || ev.ActorKind != protocol.IssueActorThread || ev.ActorID != crew.ID {
		t.Fatalf("crew PATCH event = %+v", ev)
	}

	// dueAt: set with YYYY-MM-DD, clear with null, reject garbage.
	var patched protocol.Issue
	decode(do("", http.MethodPatch, "/api/issues/"+owned.ID, `{"dueAt":"2027-04-01"}`), http.StatusOK, &patched)
	if patched.DueAt != "2027-04-01T00:00:00Z" {
		t.Fatalf("patched dueAt = %q", patched.DueAt)
	}
	patched = protocol.Issue{}
	decode(do("", http.MethodPatch, "/api/issues/"+owned.ID, `{"dueAt":null}`), http.StatusOK, &patched)
	if patched.DueAt != "" {
		t.Fatalf("dueAt not cleared: %q", patched.DueAt)
	}
	if ev := lastEvent(owned.ID); ev.Kind != protocol.IssueEventDueChanged || ev.From != "2027-04-01T00:00:00Z" || ev.To != "" || ev.ActorKind != protocol.IssueActorUser {
		t.Fatalf("due cleared event = %+v", ev)
	}
	decode(do("", http.MethodPatch, "/api/issues/"+owned.ID, `{"dueAt":"04/01/2027"}`), http.StatusBadRequest, nil)

	// A crew comment defaults its author to the crew thread and mentions the bot by code.
	var comment protocol.IssueComment
	decode(do("ton_tt_crew", http.MethodPost, "/api/issues/"+owned.ID+"/comments", `{"body":"blocked, @`+bot.Code+` please decide"}`), http.StatusCreated, &comment)
	if comment.AuthorKind != "thread" || comment.AuthorID != crew.ID || comment.AuthorName != crew.Title {
		t.Fatalf("crew comment author = %+v", comment)
	}

	// /events filters.
	var commentsOnly, agentsOnly []protocol.IssueEvent
	decode(do("", http.MethodGet, "/api/issues/"+owned.Code+"/events?filter=comments", ""), http.StatusOK, &commentsOnly)
	if len(commentsOnly) != 1 || commentsOnly[0].CommentID != comment.ID || commentsOnly[0].ActorKind != protocol.IssueActorThread || commentsOnly[0].Data["body"] != comment.Body {
		t.Fatalf("comments filter = %+v", commentsOnly)
	}
	decode(do("ton_tt_bot", http.MethodGet, "/api/issues/"+owned.Code+"/events?filter=agents", ""), http.StatusOK, &agentsOnly)
	if len(agentsOnly) != 3 { // bot status, crew priority, crew comment
		t.Fatalf("agents filter = %+v", agentsOnly)
	}
	for _, ev := range agentsOnly {
		if ev.ActorKind == protocol.IssueActorUser {
			t.Fatalf("agents filter returned a user event: %+v", ev)
		}
	}
	decode(do("", http.MethodGet, "/api/issues/"+owned.Code+"/events?filter=bogus", ""), http.StatusBadRequest, nil)

	// Issue assigned to the crew thread (created by the bot's token).
	var assigned protocol.Issue
	decode(do("ton_tt_bot", http.MethodPost, "/api/issues", `{"projectId":"`+proj.ID+`","title":"Crew task","assignedThreadId":"`+crew.Code+`"}`), http.StatusCreated, &assigned)
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, assigned.ID) })
	if ev := lastEvent(assigned.ID); ev.Kind != protocol.IssueEventAssigneeChanged || ev.ActorKind != protocol.IssueActorBot || ev.To != crew.ID {
		t.Fatalf("assignee event on create = %+v", ev)
	}
	// Empty filtered timelines are [] (not null).
	if rec := do("", http.MethodGet, "/api/issues/"+assigned.ID+"/events?filter=comments", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty events body = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("", http.MethodGet, "/api/issues/"+assigned.ID, ""); !strings.Contains(rec.Body.String(), `"events":[{`) {
		t.Fatalf("detail should carry events: %s", rec.Body.String())
	}

	ids := func(path string) []string {
		t.Helper()
		var items []protocol.Issue
		decode(do("", http.MethodGet, path, ""), http.StatusOK, &items)
		out := make([]string, len(items))
		for i, it := range items {
			out[i] = it.ID
		}
		return out
	}
	base := "/api/issues?projectId=" + proj.ID
	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"assignee crew by code", "&assignee=" + crew.Code, []string{assigned.ID}},
		{"assignee crew by id", "&assignee=" + crew.ID, []string{assigned.ID}},
		{"assignee bot = owned and unassigned", "&assignee=" + bot.ID, []string{owned.ID}},
		{"mentions bot by id", "&mentions=" + bot.ID, []string{owned.ID}},
		{"mentions crew", "&mentions=" + crew.Code, []string{}},
		{"open includes all", "&status=open", []string{assigned.ID, owned.ID}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ids(base + c.query)
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("%s: got %v, want %v", c.query, got, c.want)
			}
		})
	}

	// needs_you: derived from the assigned crew thread awaiting the owner.
	if got := ids(base + "&status=needs_you"); len(got) != 0 {
		t.Fatalf("needs_you before awaiting = %v", got)
	}
	if err := store.UpdateThreadStatus(ctx, crew.ID, protocol.ThreadStatusAwaitingApproval); err != nil {
		t.Fatal(err)
	}
	var needsYou []protocol.Issue
	decode(do("", http.MethodGet, base+"&status=needs_you", ""), http.StatusOK, &needsYou)
	if len(needsYou) != 1 || needsYou[0].ID != assigned.ID || !needsYou[0].NeedsYou {
		t.Fatalf("needs_you derived = %+v", needsYou)
	}
}

type issueWakeCall struct {
	threadID string
	prompt   string
}

type issueWakeFakeRunner struct {
	id    protocol.HarnessID
	calls chan issueWakeCall
}

func (r *issueWakeFakeRunner) ID() protocol.HarnessID { return r.id }

func (r *issueWakeFakeRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.calls <- issueWakeCall{threadID: req.ThreadID, prompt: req.Prompt}
	return &issueWakeFakeTurn{}, nil
}

type issueWakeFakeTurn struct{}

func (*issueWakeFakeTurn) Steer(context.Context, string) error { return nil }
func (*issueWakeFakeTurn) Cancel(context.Context) error        { return nil }
func (*issueWakeFakeTurn) Wait() (*harness.TurnOutcome, error) {
	return &harness.TurnOutcome{FinalText: "acknowledged"}, nil
}

func TestIssueCommentWakesAssignedCrewMentionedCaptainAndPreventsLoops(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])
	base := t.TempDir()
	isolatedGit(t, base, "init", "-q") // project threads start only in a Git repository (TON-367)

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "Issue Wake " + suffix,
		Cwd:         base,
		IssuePrefix: "W" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	botName := "WakeBot" + suffix
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj.ID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         base,
		BotHome:     filepath.Join(base, "bot-home"),
		Title:       botName,
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })

	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj.ID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         base,
		Title:       "Wake Crew " + suffix,
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
		CaptainID:   bot.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread crew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:      db.DefaultWorkspaceID,
		ProjectID:        proj.ID,
		CaptainID:        bot.ID,
		AssignedThreadID: crew.ID,
		Title:            "Fix reconnect loop",
		Status:           protocol.IssueStatusInProgress,
	})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })

	calls := make(chan issueWakeCall, 10)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&issueWakeFakeRunner{id: protocol.HarnessClaudeCode, calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	// Disable crew-completion coalescer wakes so only [issue comment] wakes are observed.
	coord.SetCrewWakeDebounce(10 * time.Second)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})

	tokens := map[string]auth.Principal{
		"ton_tt_bot":  {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: bot.ID, TurnID: "tu-b"},
		"ton_tt_crew": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: crew.ID, TurnID: "tu-c"},
	}
	router := NewServer(Dependencies{
		Config:      config.Config{AuthMode: "local"},
		DB:          store,
		NodeHub:     hub,
		Coordinator: coord,
		Auth:        fakeResolver{tokens: tokens},
	}).Router()

	postComment := func(token, body string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/issues/"+iss.Code+"/comments", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token == "" {
			req.RemoteAddr = "127.0.0.1:50000"
			req.Host = "127.0.0.1:8618"
		} else {
			req.RemoteAddr = "192.168.5.2:1"
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST comment: %d %s", rec.Code, rec.Body.String())
		}
	}

	owner, err := store.GetUser(ctx, db.DefaultUserID)
	if err != nil {
		t.Fatalf("GetUser owner: %v", err)
	}
	ownerName := strings.TrimSpace(owner.Name)

	waitWake := func(wantThreadID string) issueWakeCall {
		t.Helper()
		select {
		case c := <-calls:
			if c.threadID != wantThreadID {
				t.Fatalf("woke thread %s, want %s (prompt=%q)", c.threadID, wantThreadID, c.prompt)
			}
			_ = coord.WaitThreadIdle(ctx, c.threadID)
			return c
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for wake on thread %s", wantThreadID)
			return issueWakeCall{}
		}
	}

	// 1. User comment with no mention wakes assigned crew thread (not captain).
	// The author is the caller (the local owner), even though the body claims to be Alice (TON-125).
	postComment("", `{"body":"Please add jitter to backoff","authorName":"Alice"}`)
	got := waitWake(crew.ID)
	for _, want := range []string{
		"[issue comment] " + iss.Code + ` "Fix reconnect loop" (status: in_progress) — ` + ownerName + ` commented:`,
		"Please add jitter to backoff",
		"ton issues comment " + iss.Code,
	} {
		if !strings.Contains(got.prompt, want) {
			t.Fatalf("crew wake prompt missing %q:\n%s", want, got.prompt)
		}
	}

	if turns, err := store.ListTurns(ctx, crew.ID); err != nil || len(turns) == 0 {
		t.Fatalf("crew turns: %v (%d)", err, len(turns))
	} else if src := turns[len(turns)-1].Source; src == nil || src.Kind != protocol.MessageSourceIssueComment ||
		src.IssueCode != iss.Code || src.Author != ownerName {
		t.Fatalf("issue comment wake source = %+v", src)
	}

	// 2. User comment explicitly mentioning @<CaptainTitle> wakes the captain instead of crew.
	postComment("", `{"body":"Hey @`+botName+`, can we split this into two PRs?"}`)
	got = waitWake(bot.ID)
	if !strings.Contains(got.prompt, "can we split this into two PRs?") {
		t.Fatalf("captain wake prompt unexpected:\n%s", got.prompt)
	}

	// 3. Bot and crew thread comments must NEVER trigger wakes (even with @mentions).
	postComment("ton_tt_bot", `{"body":"@`+crew.Code+` acknowledged from bot"}`)
	postComment("ton_tt_crew", `{"body":"@`+botName+` acknowledged from crew"}`)
	select {
	case c := <-calls:
		t.Fatalf("bot/thread comment must not wake any thread, woke %s: %q", c.threadID, c.prompt)
	case <-time.After(150 * time.Millisecond):
	}

	// 4. Archived assigned crew falls back cleanly to the owning captain.
	crew.Archived = true
	if _, err := store.UpdateThread(ctx, crew); err != nil {
		t.Fatalf("archive crew: %v", err)
	}
	postComment("", `{"body":"Following up after crew archived"}`)
	got = waitWake(bot.ID)
	if !strings.Contains(got.prompt, "Following up after crew archived") {
		t.Fatalf("fallback captain wake prompt unexpected:\n%s", got.prompt)
	}
}

// TestThreadMessageRecordsSender covers POST /api/threads/{id}/messages (`ton threads tell`):
// only an agent thread may send, the turn carries a thread source naming the sender (so the UI
// does not draw it as the owner's message), and the agent still gets a plain-text header.
func TestThreadMessageRecordsSender(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	suffix := uuid.NewString()[:6]

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		BotHome: filepath.Join(base, "bot-home"), Title: "TellBot " + suffix, TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		Title: "Tell Crew " + suffix, TitleSource: "user", Harness: protocol.HarnessClaudeCode, CaptainID: bot.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread crew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })
	other, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: base,
		Title: "Unrelated " + suffix, TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread other: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), other.ID) })

	calls := make(chan issueWakeCall, 10)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&issueWakeFakeRunner{id: protocol.HarnessClaudeCode, calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})
	tokens := map[string]auth.Principal{
		"ton_tt_crew": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: crew.ID, TurnID: "tu-c"},
	}
	router := NewServer(Dependencies{
		Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord,
		Auth: fakeResolver{tokens: tokens},
	}).Router()

	post := func(token, acting, threadID, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+threadID+"/messages", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token == "" {
			req.RemoteAddr = "127.0.0.1:50000"
			req.Host = "127.0.0.1:8618"
		} else {
			req.RemoteAddr = "192.168.5.2:1"
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if acting != "" {
			req.Header.Set(ActingThreadHeader, acting)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// The owner has no sender thread.
	if rec := post("", "", crew.ID, `{"message":"hi"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no_sender") {
		t.Fatalf("owner message: %d %s", rec.Code, rec.Body)
	}
	// A thread cannot message itself.
	if rec := post("", crew.ID, crew.ID, `{"message":"hi"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("self message: %d %s", rec.Code, rec.Body)
	}
	// A crew turn token cannot message an unrelated thread.
	if rec := post("ton_tt_crew", "", other.ID, `{"message":"hi"}`); rec.Code != http.StatusForbidden {
		t.Fatalf("crew -> unrelated: %d %s", rec.Code, rec.Body)
	}

	// The captain (local CLI, acting-thread header) messages its idle crew: a turn starts.
	rec := post("", bot.ID, crew.ID, `{"message":"Please rebase on main."}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("captain -> crew: %d %s", rec.Code, rec.Body)
	}
	var tr protocol.TurnRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Source == nil || tr.Source.Kind != protocol.MessageSourceThread || tr.Source.ThreadID != bot.ID || !tr.Source.IsBot {
		t.Fatalf("turn source = %+v, want thread source from bot %s", tr.Source, bot.ID)
	}
	select {
	case c := <-calls:
		want := fmt.Sprintf("[message from %s %q]\nPlease rebase on main.", bot.Code, bot.Title)
		if c.threadID != crew.ID || !strings.Contains(c.prompt, want) {
			t.Fatalf("crew prompt = %q (thread %s), want it to contain %q", c.prompt, c.threadID, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the crew turn")
	}
	_ = coord.WaitThreadIdle(ctx, crew.ID)
	stored, err := store.GetTurn(ctx, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Source == nil || stored.Source.ThreadID != bot.ID || stored.Source.ThreadCode != bot.Code {
		t.Fatalf("stored turn source = %+v", stored.Source)
	}

	// The crew (turn token) replies to its captain.
	if rec := post("ton_tt_crew", "", bot.ID, `{"message":"Rebased, tests pass."}`); rec.Code != http.StatusCreated && rec.Code != http.StatusAccepted {
		t.Fatalf("crew -> captain: %d %s", rec.Code, rec.Body)
	}
	select {
	case c := <-calls:
		if c.threadID != bot.ID || !strings.Contains(c.prompt, "[message from "+crew.Code) {
			t.Fatalf("captain prompt = %q (thread %s)", c.prompt, c.threadID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the captain turn")
	}
	_ = coord.WaitThreadIdle(ctx, bot.ID)
}
