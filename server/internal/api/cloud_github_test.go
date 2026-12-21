package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// cloudRepoGitHub adds the repository endpoints the cloud-first paths call (repo info, pulls,
// issues, readme, commits) on top of the integration fake, keyed by installation token.
func cloudRepoGitHub(f *integrationFixture) http.Handler {
	base := f.gh.handler()
	mux := http.NewServeMux()
	tokenOK := func(r *http.Request) bool {
		return strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ghs_inst_") ||
			strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ghu_")
	}
	mux.HandleFunc("GET /repos/{owner}/{repo}", func(w http.ResponseWriter, r *http.Request) {
		if !tokenOK(r) {
			w.WriteHeader(401)
			return
		}
		name := r.PathValue("owner") + "/" + r.PathValue("repo")
		_ = json.NewEncoder(w).Encode(map[string]any{"full_name": name, "name": r.PathValue("repo"),
			"owner": map[string]any{"login": r.PathValue("owner")}, "private": true, "default_branch": "trunk",
			"html_url": "https://github.com/" + name, "clone_url": "https://github.com/" + name + ".git"})
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/pulls", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"number":5,"title":"Add cloud","html_url":"https://github.com/acme/api/pull/5","state":"open","draft":false,
			"head":{"ref":"feat/cloud","sha":"abc"},"base":{"ref":"trunk"},"updated_at":"2026-12-14T00:00:00Z","user":{"login":"alice-gh"}}]`)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits/{sha}/check-runs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"check_runs":[{"status":"completed","conclusion":"success"}]}`)
	})
	mux.HandleFunc("POST /repos/{owner}/{repo}/pulls", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		authz := r.Header.Get("Authorization")
		author := ""
		switch {
		case strings.HasPrefix(authz, "Bearer ghu_alice-gh"):
			author = "alice-gh" // a person's PR: their own sign-in
		case strings.HasPrefix(authz, "Bearer ghs_inst_"):
			author = "ton618-env[bot]" // an agent's PR in App identity (TON-348)
		default:
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"number": 6, "title": in["title"], "html_url": "https://github.com/acme/api/pull/6",
			"state": "open", "head": map[string]any{"ref": in["head"]}, "base": map[string]any{"ref": in["base"]},
			"user": map[string]any{"login": author}})
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/issues", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"number":9,"title":"Bug","html_url":"https://github.com/acme/api/issues/9","state":"open","body":"x","labels":[{"name":"bug"}]},
			{"number":10,"title":"A PR","html_url":"https://github.com/acme/api/pull/10","state":"open","pull_request":{}}]`)
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/readme", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "file", "path": "README.md", "encoding": "base64",
			"content": base64.StdEncoding.EncodeToString([]byte("# API\n\nThe acme API service.\n"))})
	})
	mux.HandleFunc("GET /repos/{owner}/{repo}/commits", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[{"sha":"0123456789abcdef","commit":{"message":"Initial\n\nbody","author":{"name":"A","email":"a@x","date":"2026-12-01T00:00:00Z"}}}]`)
	})
	mux.HandleFunc("GET /users/{login}", func(w http.ResponseWriter, r *http.Request) {
		// The App's bot user (TON-348): public, no auth.
		if login := r.PathValue("login"); strings.HasSuffix(login, "[bot]") {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4242001, "login": login, "type": "Bot"})
			return
		}
		w.WriteHeader(404)
	})
	mux.Handle("/", base)
	return mux
}

// A cloud user adds a project from GitHub with no device: the server checks the repository
// through the App (no clone, no target), and PRs, issues and the README come from the App.
func TestCloudProjectFromGitHubViaApp(t *testing.T) {
	f := newIntegrationFixtureWith(t, cloudRepoGitHub)

	// Not connected yet: a cloud project of a repo the app can't reach is refused with an
	// actionable code (not a device/gh error).
	rec := f.do("POST", "/api/projects", `{"name":"api","targetId":"cloud","repoUrl":"https://github.com/acme/api.git","clone":true}`, f.alice)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "github_app_missing") {
		t.Fatalf("unconnected cloud project: %d %s", rec.Code, rec.Body)
	}

	state, challenge, ab := f.connect(f.alice)
	f.authorize(ab, "alice-gh", state, challenge, "")

	rec = f.do("POST", "/api/projects", `{"name":"api","targetId":"cloud","repoUrl":"https://github.com/acme/api.git","clone":true}`, f.alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create cloud project: %d %s", rec.Code, rec.Body)
	}
	var proj struct {
		ID, TargetID, Cwd, DefaultBranch, RepoURL, MachineCheckoutPath string
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	if proj.TargetID != "" || proj.Cwd != "" || proj.DefaultBranch != "trunk" || proj.MachineCheckoutPath != "/workspace/api" {
		t.Fatalf("cloud project = %+v", proj)
	}

	rec = f.do("GET", "/api/projects/"+proj.ID+"/prs", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"number":5`) || !strings.Contains(rec.Body.String(), `"checksState":"passing"`) {
		t.Fatalf("project prs: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/projects/"+proj.ID+"/github-issues", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"number":9`) || strings.Contains(rec.Body.String(), `"number":10`) {
		t.Fatalf("project issues: %d %s", rec.Code, rec.Body)
	}
	rec = f.do("GET", "/api/projects/"+proj.ID+"/overview", "", f.alice)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "The acme API service.") || !strings.Contains(rec.Body.String(), `"shortHash":"0123456"`) {
		t.Fatalf("project overview: %d %s", rec.Code, rec.Body)
	}

	// PR create server-side: alice's own sign-in (attribution), never a gh CLI.
	rec = f.do("POST", "/api/github/pulls", `{"projectId":"`+proj.ID+`","head":"feat/x","base":"trunk","title":"X"}`, f.alice)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"via":"user"`) || !strings.Contains(rec.Body.String(), `"author":"alice-gh"`) {
		t.Fatalf("create pull: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "ghu_") || strings.Contains(rec.Body.String(), "ghs_") {
		t.Fatalf("token leaked in response: %s", rec.Body)
	}

	// Another workspace can't open PRs on alice's installation.
	rec = f.do("POST", "/api/github/pulls", `{"repo":"acme/api","head":"feat/x","base":"trunk","title":"X"}`, f.carol)
	if rec.Code != http.StatusConflict {
		t.Fatalf("cross-workspace pull: %d %s", rec.Code, rec.Body)
	}

	// An agent (turn token) in a thread of this project opens its PR without naming the repo;
	// it can't aim at a repository other than its project's.
	threadID := "th-cloud-" + proj.ID[:8]
	userID := ""
	_ = f.store.Pool().QueryRow(context.Background(), `SELECT id FROM users WHERE workspace_id = $1 AND role = 'owner' LIMIT 1`, f.wsA).Scan(&userID)
	mustExecAPI(t, f.store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'n') ON CONFLICT DO NOTHING`, "n-"+f.wsA, f.wsA)
	mustExecAPI(t, f.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 't', 'local') ON CONFLICT DO NOTHING`, "tg-"+f.wsA, f.wsA, "n-"+f.wsA)
	mustExecAPI(t, f.store, `INSERT INTO threads (id, workspace_id, project_id, target_id, created_by_user_id, branch) VALUES ($1, $2, $3, $4, $5, 'feat/agent')`,
		threadID, f.wsA, proj.ID, "tg-"+f.wsA, userID)
	tok, err := f.authSvc.IssueTurnToken(context.Background(), f.wsA, threadID, "tu-1", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	bearer := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec
	}
	rec = bearer("POST", "/api/github/pulls", `{"base":"trunk","title":"Agent PR"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"headRef":"feat/agent"`) || !strings.Contains(rec.Body.String(), `"repo":"acme/api"`) ||
		!strings.Contains(rec.Body.String(), `"via":"app"`) || !strings.Contains(rec.Body.String(), `"author":"ton618-env[bot]"`) {
		t.Fatalf("agent pull (App identity: the bot opens it, TON-348): %d %s", rec.Code, rec.Body)
	}
	rec = bearer("POST", "/api/github/pulls", `{"repo":"acme/web","base":"trunk","title":"Elsewhere"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("agent pull on another repo must be refused: %d %s", rec.Code, rec.Body)
	}
}
