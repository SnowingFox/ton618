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

func TestValidateExternalHTTPURL(t *testing.T) {
	valid := []string{
		"https://github.com/acme/ton618/pull/42",
		"http://git.internal.local:8080/org/repo/merge_requests/7",
		"  HTTPS://Example.COM/pr/9?tab=files#diff  ",
	}
	for _, raw := range valid {
		got, err := validateExternalHTTPURL("prUrl", raw)
		if err != nil {
			t.Fatalf("validateExternalHTTPURL(%q) unexpected error: %v", raw, err)
		}
		if got != strings.TrimSpace(raw) {
			t.Fatalf("validateExternalHTTPURL(%q) = %q, want %q", raw, got, strings.TrimSpace(raw))
		}
	}

	invalid := []string{
		"",
		"   ",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"java\tscript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
		"ftp://example.com/pr/1",
		"//evil.example/pr/1",
		"/relative/pr/1",
		"https:example.com/pull/1",
		"http://",
		"https://example.com/pull/1\nX-Injected: 1",
		"https://example.com/pull/1 with spaces",
	}
	for _, raw := range invalid {
		if got, err := validateExternalHTTPURL("prUrl", raw); err == nil {
			t.Fatalf("validateExternalHTTPURL(%q) = %q, want error", raw, got)
		}
	}
}

func TestIssuePRLinkAndGitHubURLSchemeRejection(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "PR URL Test " + suffix,
		Cwd:         t.TempDir(),
		IssuePrefix: "P" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	do := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Creating an issue with a non-http(s) githubIssueUrl is rejected.
	rec := do(http.MethodPost, "/api/issues", map[string]any{
		"projectId":      proj.ID,
		"title":          "Bad issue URL",
		"githubIssueUrl": "javascript:alert(1)",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST issue with javascript githubIssueUrl: got %d (%s), want 400", rec.Code, rec.Body.String())
	}

	// Create a valid issue to attach PR links to.
	rec = do(http.MethodPost, "/api/issues", map[string]any{
		"projectId":      proj.ID,
		"title":          "Valid issue",
		"githubIssueUrl": "https://github.com/acme/demo/issues/1",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST valid issue: got %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var iss protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &iss); err != nil {
		t.Fatalf("decode issue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })

	// Disallowed prUrl schemes must be rejected with 400.
	for _, bad := range []string{
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"vbscript:msgbox(1)",
		"file:///etc/passwd",
		"https:github.com/acme/demo/pull/1",
		"http://",
	} {
		rec = do(http.MethodPost, "/api/issues/"+iss.ID+"/links", map[string]any{
			"kind":  "pr",
			"prUrl": bad,
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST link prUrl=%q: got %d (%s), want 400", bad, rec.Code, rec.Body.String())
		}
	}

	// Valid https:// and http:// PR URLs are accepted and infer GitHub repo/number.
	rec = do(http.MethodPost, "/api/issues/"+iss.ID+"/links", map[string]any{
		"kind":  "pr",
		"prUrl": "https://github.com/acme/demo/pull/42",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST valid https prUrl: got %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var saved protocol.IssueLink
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode link: %v", err)
	}
	if saved.PRURL != "https://github.com/acme/demo/pull/42" || saved.Repo != "acme/demo" || saved.PRNumber != 42 {
		t.Fatalf("unexpected saved PR link: %+v", saved)
	}

	rec = do(http.MethodPost, "/api/issues/"+iss.ID+"/links", map[string]any{
		"kind":     "pr",
		"prUrl":    "http://git.internal/team/app/mr/7",
		"repo":     "team/app",
		"prNumber": 7,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST valid http prUrl: got %d (%s), want 201", rec.Code, rec.Body.String())
	}
}
