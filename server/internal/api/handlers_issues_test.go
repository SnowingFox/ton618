package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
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

	rec = do(http.MethodPost, "/api/issues/"+parent.Code+"/comments", `{"body":"Looks solid","authorKind":"bot","authorName":"Ops"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST comment: %d %s", rec.Code, rec.Body.String())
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
