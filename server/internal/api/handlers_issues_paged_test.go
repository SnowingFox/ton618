package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-338 L2: the thread panel reads every issue page by page. paged=true wraps the list in
// {issues, nextOffset}; nextOffset is present while the page was full and absent on the last page.
func TestListIssuesPagedEnvelope(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	prefix := "P" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "Paged issues " + prefix,
		Cwd:         t.TempDir(),
		IssuePrefix: prefix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := 1; i <= 5; i++ {
		rec := do(http.MethodPost, "/api/issues", fmt.Sprintf(`{"projectId":%q,"title":"Issue %d"}`, proj.ID, i))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create issue %d: %d %s", i, rec.Code, rec.Body.String())
		}
		var iss protocol.Issue
		_ = json.Unmarshal(rec.Body.Bytes(), &iss)
		t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	}

	type page struct {
		Issues     []protocol.Issue `json:"issues"`
		NextOffset *int             `json:"nextOffset"`
	}
	read := func(query string) page {
		t.Helper()
		rec := do(http.MethodGet, "/api/issues?projectId="+proj.ID+"&paged=true"+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET paged%s: %d %s", query, rec.Code, rec.Body.String())
		}
		var p page
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Fatalf("paged%s is not an envelope: %v %s", query, err, rec.Body.String())
		}
		return p
	}

	seen := map[string]bool{}
	offset := 0
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging never ended")
		}
		p := read(fmt.Sprintf("&limit=2&offset=%d", offset))
		for _, iss := range p.Issues {
			seen[iss.ID] = true
		}
		if p.NextOffset == nil {
			if len(p.Issues) != 1 {
				t.Fatalf("last page = %d issues, want 1", len(p.Issues))
			}
			break
		}
		if len(p.Issues) != 2 || *p.NextOffset != offset+2 {
			t.Fatalf("page at %d = %d issues, nextOffset %d", offset, len(p.Issues), *p.NextOffset)
		}
		offset = *p.NextOffset
	}
	if len(seen) != 5 {
		t.Fatalf("paged read saw %d distinct issues, want 5", len(seen))
	}

	// Without paged=true the response stays a bare array (CLI and older clients).
	rec := do(http.MethodGet, "/api/issues?projectId="+proj.ID+"&limit=2", "")
	var arr []protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &arr); err != nil || len(arr) != 2 {
		t.Fatalf("unpaged list = %v %s", err, rec.Body.String())
	}
}
