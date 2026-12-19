package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestParseProjectOverviewOutput(t *testing.T) {
	readme := "# galaxia\n\n![badge](x.svg)\n\nA **local-first** AI coding workbench for [`Claude Code`](https://example.com), Codex, and OpenCode.\n\n## Highlights\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(readme))

	raw := strings.Join([]string{
		"__TON_IS_GIT__=1",
		"__TON_BRANCH__=main",
		"__TON_REMOTE__=https://github.com/SnowingFox/ton618.git",
		"__TON_DIRTY__=1",
		"__TON_TOTAL_COMMITS__=42",
		"__TON_FILES_COUNT__=128",
		"__TON_COMMITS_BEGIN__",
		"abcdef1234567890\x1fabcdef1\x1fsnowingfox\x1fdev@example.com\x1f2026-12-10T01:00:00Z\x1ffeat: initial workbench",
		"1234567890abcdef\x1f1234567\x1fsnowingfox\x1fdev@example.com\x1f2026-12-09T20:00:00Z\x1ffix: steer ordering",
		"__TON_COMMITS_END__",
		"__TON_README_PATH__=README.md",
		"__TON_README_B64_BEGIN__",
		b64,
		"__TON_README_B64_END__",
	}, "\n")

	full := parseProjectOverviewOutput("proj-1", raw, false)
	if !full.IsGitRepo || full.Branch != "main" || !full.Dirty || full.TotalCommits != 42 || full.FilesCount != 128 {
		t.Fatalf("unexpected overview metadata: %+v", full)
	}
	if len(full.Commits) != 2 || full.Commits[0].ShortHash != "abcdef1" || full.Commits[0].Subject != "feat: initial workbench" {
		t.Fatalf("unexpected commits: %+v", full.Commits)
	}
	if full.ReadmePath != "README.md" || full.ReadmeContent != readme {
		t.Fatalf("unexpected readme content: path=%q len=%d", full.ReadmePath, len(full.ReadmeContent))
	}
	if !strings.Contains(full.ReadmeExcerpt, "local-first AI coding workbench for Claude Code") || strings.Contains(full.ReadmeExcerpt, "**") || strings.Contains(full.ReadmeExcerpt, "https://") {
		t.Fatalf("unexpected readme excerpt: %q", full.ReadmeExcerpt)
	}

	summary := parseProjectOverviewOutput("proj-1", raw, true)
	if summary.ReadmeContent != "" {
		t.Fatalf("expected summaryOnly to omit full readmeContent, got len=%d", len(summary.ReadmeContent))
	}
	if summary.ReadmeExcerpt == "" {
		t.Fatalf("expected summaryOnly to preserve readmeExcerpt")
	}
}

func TestSanitizeProjectRelPath(t *testing.T) {
	valid := []string{"README.md", "packages/views/projects/projects-page.tsx", "a/b/../c.ts"}
	for _, p := range valid {
		if got, ok := sanitizeProjectRelPath(p); !ok || got == "" {
			t.Fatalf("expected valid path for %q, got %q ok=%v", p, got, ok)
		}
	}

	invalid := []string{"", "/", "/etc/passwd", "..", "../secret", "a/../../etc/passwd", "foo\x00bar"}
	for _, p := range invalid {
		if got, ok := sanitizeProjectRelPath(p); ok {
			t.Fatalf("expected invalid path for %q, got %q", p, got)
		}
	}
}

func TestHandleGetTargetFileEndpoint(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))

	srv := NewServer(Dependencies{
		Config:  config.Load(),
		DB:      store,
		NodeHub: hub,
	})
	router := srv.Router()

	dir := t.TempDir()
	sample := "node_modules/\ndist/\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(sample), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	// 1. Valid file fetch returns 200 with file content
	q := url.Values{}
	q.Set("cwd", dir)
	q.Set("path", ".gitignore")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/file?"+q.Encode(), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/targets/{id}/file: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var fc protocol.ProjectFileContent
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); err != nil {
		t.Fatalf("unmarshal file content: %v", err)
	}
	if fc.Path != ".gitignore" || fc.Content != sample || fc.Binary || fc.Truncated {
		t.Fatalf("unexpected file content: %+v", fc)
	}

	// 2. Traversal path rejected with 400
	qBad := url.Values{}
	qBad.Set("cwd", dir)
	qBad.Set("path", "../../etc/passwd")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/file?"+qBad.Encode(), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal path, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 3. Missing file returns 404
	qMissing := url.Values{}
	qMissing.Set("cwd", dir)
	qMissing.Set("path", "does-not-exist.ts")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/file?"+qMissing.Encode(), nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing file, got %d body=%s", rec.Code, rec.Body.String())
	}
}
