package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestGitHostAbstractionEndToEnd(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)

	suffix := uuid.NewString()[:8]
	ws := "gh-ws-" + suffix
	aliceID := "alice-" + suffix
	bobID := "bob-" + suffix
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Alice', 'owner')`, aliceID, ws, aliceID+"@example.com")
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Bob', 'member')`, bobID, ws, bobID+"@example.com")
	_ = store.AddWorkspaceMember(ctx, ws, aliceID, "owner")
	_ = store.AddWorkspaceMember(ctx, ws, bobID, "member")
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id IN ($1, $2)`, aliceID, bobID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws)
	})

	// Mock self-hosted GitLab-compatible API v4 upstream.
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		tok := r.Header.Get("PRIVATE-TOKEN")
		if tok == "" {
			tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if tok != "test-alice-token-9999" {
			w.Header().Set("X-Gitlab-Meta", "mock")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":77,"username":"alice-gl","name":"Alice","email":"alice@example.org"}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api","read_repository","write_repository"]}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/version":
			_, _ = w.Write([]byte(`{"version":"17.8.0"}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fservice":
			_, _ = w.Write([]byte(`{"id":55,"path_with_namespace":"team/sub/service","default_branch":"develop","visibility":"private","http_url_to_repo":"https://code.example.org/team/sub/service.git","web_url":"https://code.example.org/team/sub/service"}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fservice/merge_requests":
			_, _ = w.Write([]byte(`[{"iid":9,"title":"Existing MR","web_url":"https://code.example.org/team/sub/service/-/merge_requests/9","state":"opened","draft":false,"source_branch":"feat/x","target_branch":"develop","sha":"abc123","author":{"username":"alice-gl"}}]`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fservice/merge_requests/9/pipelines":
			_, _ = w.Write([]byte(`[{"status":"success"}]`))
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/api/v4/projects/team%2Fsub%2Fservice/merge_requests":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"iid":           10,
				"title":         body["title"],
				"web_url":       "https://code.example.org/team/sub/service/-/merge_requests/10",
				"state":         "opened",
				"draft":         strings.HasPrefix(body["title"].(string), "Draft:"),
				"source_branch": body["source_branch"],
				"target_branch": body["target_branch"],
				"sha":           "def456",
				"author":        map[string]string{"username": "alice-gl"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gl.Close()

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	s := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kv.NewMemory()})
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:                 store,
		Policy:                githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return gl.URL },
	}))
	router := s.Router()

	aliceSession, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, aliceID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}
	bobSession, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, bobID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}

	do := func(method, path, body, cookie, bearer string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost:5178")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. github.com is refused on /api/git-hosts/tokens so GitHub stays first-class via App,
	//    and shell metacharacters in gitUsername are rejected at the API boundary.
	rec := do("POST", "/api/git-hosts/tokens", `{"host":"github.com","token":"ghp_xxx"}`, aliceSession, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "github_first_class") {
		t.Fatalf("expected github_first_class rejection, got %d %s", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"code.example.org","token":"test-bad-user-tok","gitUsername":"oauth2;id>/tmp/pwn","verify":false}`, aliceSession, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected unsafe gitUsername rejection, got %d %s", rec.Code, rec.Body)
	}

	// 2. Alice saves a sealed PAT for self-hosted code.example.org; verified via mock GitLab API v4.
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"https://code.example.org","hostKind":"gitlab","tokenKind":"pat","token":"test-alice-token-9999"}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("save token: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "test-alice-token-9999") {
		t.Fatalf("raw token leaked in HTTP response: %s", rec.Body)
	}
	var saveResp struct {
		Token   gitHostTokenDTO `json:"token"`
		Version string          `json:"version"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saveResp)
	if saveResp.Token.Host != "code.example.org" || saveResp.Token.AccountLogin != "alice-gl" || saveResp.Version != "17.8.0" {
		t.Fatalf("unexpected save response: %+v", saveResp)
	}

	// 3. Per-user isolation: Bob sees no tokens of Alice's and cannot delete Alice's token.
	rec = do("GET", "/api/git-hosts/tokens", "", bobSession, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("bob list tokens: %d %s", rec.Code, rec.Body)
	}
	rec = do("DELETE", "/api/git-hosts/tokens/"+saveResp.Token.ID, "", bobSession, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob delete alice token: %d %s, want 404", rec.Code, rec.Body)
	}

	// 4. Detect host from Git URL recognizes nested subgroups and Alice's saved host token.
	rec = do("POST", "/api/git-hosts/detect", `{"repoUrl":"git@code.example.org:team/sub/service.git","probe":true}`, aliceSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detect: %d %s", rec.Code, rec.Body)
	}
	var det githost.DetectResult
	_ = json.Unmarshal(rec.Body.Bytes(), &det)
	if det.Ref.HostKind != githost.HostGitLab || det.Ref.RepoPath != "team/sub/service" || !det.HasToken || !det.CloudReady {
		t.Fatalf("unexpected detect result: %+v", det)
	}

	// 5. Alice creates a cloud project from the self-hosted GitLab repo; createdByUserId & defaultBranch recorded.
	rec = do("POST", "/api/projects", `{"name":"service","targetId":"cloud","repoUrl":"git@code.example.org:team/sub/service.git","clone":true}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create cloud gitlab project: %d %s", rec.Code, rec.Body)
	}
	var proj protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	if proj.CreatedByUserID != aliceID || proj.DefaultBranch != "develop" || proj.RepoURL != "https://code.example.org/team/sub/service.git" {
		t.Fatalf("unexpected cloud project: %+v", proj)
	}

	// 6. Workspace member Bob (who has no token of his own) lists MRs on Alice's project via project creator's sealed token.
	rec = do("GET", "/api/projects/"+proj.ID+"/prs", "", bobSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list project MRs as bob: %d %s", rec.Code, rec.Body)
	}
	var prList protocol.ProjectPullRequestsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &prList)
	if len(prList.PullRequests) != 1 || prList.PullRequests[0].Number != 9 || prList.PullRequests[0].Kind != "mr" || prList.PullRequests[0].ChecksState != "passing" {
		t.Fatalf("unexpected project MRs: %+v", prList)
	}

	// 7. Create a Draft MR via POST /api/git-hosts/pulls.
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","head":"feat/new","base":"develop","title":"Add endpoint","body":"Test body","draft":true}`, bobSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create MR: %d %s", rec.Code, rec.Body)
	}
	var createdMR struct {
		PullRequest githost.ChangeRequest `json:"pullRequest"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createdMR)
	if createdMR.PullRequest.Number != 10 || !createdMR.PullRequest.Draft || createdMR.PullRequest.Title != "Draft: Add endpoint" {
		t.Fatalf("unexpected created MR: %+v", createdMR)
	}

	// 7b. Security boundary: Bob passing Alice's projectId with a DIFFERENT explicit repoUrl MUST NOT
	//     borrow Alice's creator token (or even see Alice's custom host registration) to act on another repo.
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","repoUrl":"https://code.example.org/alice-private/secret.git","head":"feat/x","base":"main","title":"Pivot"}`, bobSession, "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "git_host_unsupported") {
		t.Fatalf("cross-repo explicit repoUrl must not borrow creator token: got %d %s", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","repoUrl":"https://gitlab.com/alice-private/secret.git","head":"feat/x","base":"main","title":"Pivot"}`, bobSession, "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "git_host_auth_missing") {
		t.Fatalf("cross-repo explicit gitlab.com repoUrl must require caller auth: got %d %s", rec.Code, rec.Body)
	}

	// 7c. cloneAuthForProject returns canonical HTTPS CloneURL even if a project kept an SSH remote.
	sshProj := proj
	sshProj.RepoURL = "git@code.example.org:team/sub/service.git"
	cauth := s.cloneAuthForProject(ctx, ws, sshProj)
	if cauth.State != "ok" || cauth.Username != "oauth2" || cauth.CloneURL != "https://code.example.org/team/sub/service.git" {
		t.Fatalf("cloneAuthForProject(ssh) = %+v", cauth)
	}

	// 8. Cloud sandbox credential broker: pinned strictly to the thread's project repo.
	cloudTarget, err := store.EnsureCloudTarget(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	th, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		ProjectID:       proj.ID,
		TargetID:        cloudTarget.ID,
		Title:           "GitLab sandbox thread",
		Branch:          "feat/new",
		CreatedByUserID: bobID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sbID := "sb_" + suffix
	mustExecAPI(t, store, `
		INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, kind, state, provider, service_id, size, request_id)
		VALUES ($1, $2, $3, 'thread', 'running', 'fake', 'svc-1', 'small', $4)
	`, sbID, ws, th.ID, "req-"+suffix)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, sbID)
	})

	sbIdentity := node.NodeIdentity{WorkspaceID: ws, NodeID: "sb-" + sbID, Kind: "sandbox", MachineID: sbID}
	// Exact repo match succeeds with username=oauth2 and creator's sealed token.
	cred, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https",
		Host:     "code.example.org",
		Path:     "team/sub/service.git",
		ThreadID: th.ID,
		Action:   "write",
	})
	if err != nil {
		t.Fatalf("brokerCredential exact repo failed: %v", err)
	}
	if cred.Username != "oauth2" || cred.Password != "test-alice-token-9999" {
		t.Fatalf("unexpected brokered credential: %+v", cred)
	}
	// Resumed sandbox git fetch (empty ThreadID, bound 1:1 via cloud_sandboxes.id) also works for the exact project repo.
	credNoTID, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https",
		Host:     "code.example.org",
		Path:     "team/sub/service.git",
		ThreadID: "",
		Action:   "read",
	})
	if err != nil || credNoTID.Username != "oauth2" || credNoTID.Password != "test-alice-token-9999" {
		t.Fatalf("brokerCredential empty ThreadID on sandbox failed: %+v, err=%v", credNoTID, err)
	}
	// Different repo on the same host MUST be denied (no cross-repo token pivot!).
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https",
		Host:     "code.example.org",
		Path:     "other-team/secret-repo.git",
		ThreadID: th.ID,
		Action:   "read",
	}); err == nil {
		t.Fatal("brokerCredential must deny cross-repo requests on the same git host")
	}

	// 9. Turn tokens can open MRs on their own thread's project, but CANNOT touch /api/git-hosts/tokens or /detect.
	turnTok, err := authSvc.IssueTurnToken(ctx, ws, th.ID, "turn-"+suffix, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := do("GET", "/api/git-hosts/tokens", "", "", turnTok); rec.Code != http.StatusForbidden {
		t.Fatalf("turn token on GET /git-hosts/tokens = %d, want 403", rec.Code)
	}
	if rec := do("POST", "/api/git-hosts/detect", `{"repoUrl":"https://gitlab.com/a/b.git"}`, "", turnTok); rec.Code != http.StatusForbidden {
		t.Fatalf("turn token on POST /git-hosts/detect = %d, want 403", rec.Code)
	}
	if rec := do("POST", "/api/git-hosts/pulls", `{"head":"feat/new","base":"develop","title":"Agent MR"}`, "", turnTok); rec.Code != http.StatusCreated {
		t.Fatalf("turn token on POST /git-hosts/pulls = %d %s, want 201", rec.Code, rec.Body)
	}
	// Machine listener must also hide /api/git-hosts/tokens & /detect as 404.
	if machinePathAllowed("/api/git-hosts/tokens") || machinePathAllowed("/api/git-hosts/tokens/123") || machinePathAllowed("/api/git-hosts/detect") {
		t.Fatal("machine listener must never expose /api/git-hosts/tokens or /api/git-hosts/detect")
	}
}
