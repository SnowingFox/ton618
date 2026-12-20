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

	// Mock self-hosted GitLab-compatible API v4 upstream (also echoes bad tokens to verify redaction).
	const aliceAccountTok = "test-alice-account-token-9999"
	const aliceProjectTok = "test-alice-project-bot-8888"
	const hostileCanaryTok = "canary-secret-echo-777777"

	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		tok := r.Header.Get("PRIVATE-TOKEN")
		if tok == "" {
			tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if tok != aliceAccountTok && tok != aliceProjectTok {
			w.Header().Set("X-Gitlab-Meta", "mock")
			w.WriteHeader(http.StatusUnauthorized)
			// Hostile upstream deliberately echoes submitted credential in error body.
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized for token ` + tok + `"}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/api/v4/user":
			if tok == aliceProjectTok {
				_, _ = w.Write([]byte(`{"id":78,"username":"project_55_bot_abc","name":"Service Bot","email":"bot@example.org","bot":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":77,"username":"alice-gl","name":"Alice","email":"alice@example.org","bot":false}`))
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

	// 1. github.com is refused on /api/git-hosts/tokens, and unsafe gitUsername is rejected.
	rec := do("POST", "/api/git-hosts/tokens", `{"host":"github.com","token":"ghp_xxx"}`, aliceSession, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "github_first_class") {
		t.Fatalf("expected github_first_class rejection, got %d %s", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"code.example.org","token":"test-bad-user-tok","gitUsername":"oauth2;id>/tmp/pwn","verify":false}`, aliceSession, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected unsafe gitUsername rejection, got %d %s", rec.Code, rec.Body)
	}

	// 2. Hostile upstream echoing a bad token MUST NOT leak the token in the HTTP response (High 3).
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"https://code.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+hostileCanaryTok+`"}`, aliceSession, "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 from hostile upstream, got %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), hostileCanaryTok) {
		t.Fatalf("hostile upstream error leaked secret into HTTP response: %s", rec.Body)
	}

	// 3. Alice saves an account-wide PAT for code.example.org: allowSandbox defaults to false (High 4).
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"https://code.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+aliceAccountTok+`"}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("save token: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), aliceAccountTok) {
		t.Fatalf("raw token leaked in HTTP response: %s", rec.Body)
	}
	var saveResp struct {
		Token   gitHostTokenDTO `json:"token"`
		Version string          `json:"version"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saveResp)
	if saveResp.Token.Host != "code.example.org" || saveResp.Token.AccountLogin != "alice-gl" || saveResp.Token.AllowSandbox || saveResp.Version != "17.8.0" {
		t.Fatalf("unexpected save response: %+v", saveResp)
	}

	// 4. API keys (BOTH read-only and full-access) MUST be denied on /api/git-hosts/tokens* and /detect (Medium 1).
	alicePrincipal := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: aliceID, Role: "owner", Scopes: []auth.Scope{auth.ScopeAll}}
	readKey, err := authSvc.CreateAPIKey(ctx, alicePrincipal, auth.CreateAPIKeyInput{Name: "ro-" + suffix, Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	fullKey, err := authSvc.CreateAPIKey(ctx, alicePrincipal, auth.CreateAPIKeyInput{Name: "full-" + suffix, Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	for _, keySecret := range []string{readKey.Secret, fullKey.Secret} {
		if r := do("GET", "/api/git-hosts/tokens", "", "", keySecret); r.Code != http.StatusForbidden {
			t.Fatalf("API key on GET /git-hosts/tokens = %d %s, want 403", r.Code, r.Body)
		}
		if r := do("POST", "/api/git-hosts/detect", `{"repoUrl":"https://gitlab.com/a/b.git"}`, "", keySecret); r.Code != http.StatusForbidden {
			t.Fatalf("API key on POST /git-hosts/detect = %d %s, want 403", r.Code, r.Body)
		}
		if r := do("DELETE", "/api/git-hosts/tokens/"+saveResp.Token.ID, "", "", keySecret); r.Code != http.StatusForbidden {
			t.Fatalf("API key on DELETE /git-hosts/tokens/{id} = %d %s, want 403", r.Code, r.Body)
		}
	}

	// 5. Per-user isolation: Bob sees no tokens of Alice's and cannot delete Alice's token.
	rec = do("GET", "/api/git-hosts/tokens", "", bobSession, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("bob list tokens: %d %s", rec.Code, rec.Body)
	}
	rec = do("DELETE", "/api/git-hosts/tokens/"+saveResp.Token.ID, "", bobSession, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("bob delete alice token: %d %s, want 404", rec.Code, rec.Body)
	}

	// 6. Detect host from Git URL recognizes nested subgroups and Alice's saved host token.
	rec = do("POST", "/api/git-hosts/detect", `{"repoUrl":"git@code.example.org:team/sub/service.git","probe":true}`, aliceSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detect: %d %s", rec.Code, rec.Body)
	}
	var det githost.DetectResult
	_ = json.Unmarshal(rec.Body.Bytes(), &det)
	if det.Ref.HostKind != githost.HostGitLab || det.Ref.RepoPath != "team/sub/service" || !det.HasToken || !det.CloudReady {
		t.Fatalf("unexpected detect result: %+v", det)
	}

	// 7. Alice creates a cloud project from the self-hosted GitLab repo; ShareCreatorGitToken defaults to false.
	rec = do("POST", "/api/projects", `{"name":"service","targetId":"cloud","repoUrl":"git@code.example.org:team/sub/service.git","clone":true}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create cloud gitlab project: %d %s", rec.Code, rec.Body)
	}
	var proj protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)
	if proj.CreatedByUserID != aliceID || proj.ShareCreatorGitToken || proj.DefaultBranch != "develop" || proj.RepoURL != "https://code.example.org/team/sub/service.git" {
		t.Fatalf("unexpected cloud project: %+v", proj)
	}

	// 8. High 1 + Shared MR Cache Isolation:
	//    Create a private gitlab.com project (statically detected as HostGitLab even for callers
	//    without a token), let Alice warm the MR cache, then verify Bob (no token, share=false)
	//    does NOT receive Alice's cached private MRs even WITHOUT refresh=1!
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"gitlab.com","hostKind":"gitlab","tokenKind":"pat","token":"`+aliceAccountTok+`"}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("save gitlab.com token for alice: %d %s", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/projects", `{"name":"private-gl","targetId":"cloud","repoUrl":"https://gitlab.com/team/sub/service.git","clone":true}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create gitlab.com cloud project: %d %s", rec.Code, rec.Body)
	}
	var glProj protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &glProj)
	// Alice fetches MRs -> warms cache for user:alice.
	rec = do("GET", "/api/projects/"+glProj.ID+"/prs", "", aliceSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice list gitlab.com MRs: %d %s", rec.Code, rec.Body)
	}
	var aliceGLPRs protocol.ProjectPullRequestsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &aliceGLPRs)
	if len(aliceGLPRs.PullRequests) != 1 || aliceGLPRs.PullRequests[0].Number != 9 {
		t.Fatalf("expected alice to see private gitlab.com MR #9, got %+v", aliceGLPRs)
	}
	// Bob (no token, shareCreatorGitToken=false) calls WITHOUT refresh=1 -> MUST NOT see Alice's cached private MR!
	rec = do("GET", "/api/projects/"+glProj.ID+"/prs", "", bobSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob list gitlab.com MRs (cache isolation): %d %s", rec.Code, rec.Body)
	}
	var bobGLPRs protocol.ProjectPullRequestsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &bobGLPRs)
	if len(bobGLPRs.PullRequests) != 0 {
		t.Fatalf("shared MR cache leaked Alice's private gitlab.com MRs to Bob: %+v", bobGLPRs.PullRequests)
	}

	// Bob (no token) also CANNOT list private MRs on code.example.org while ShareCreatorGitToken is false,
	// CANNOT flip ShareCreatorGitToken himself, and can NEVER write/create MRs using Alice's token.
	rec = do("GET", "/api/projects/"+proj.ID+"/prs", "", bobSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list project MRs as bob: %d %s", rec.Code, rec.Body)
	}
	var bobPRList protocol.ProjectPullRequestsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &bobPRList)
	if len(bobPRList.PullRequests) != 0 {
		t.Fatalf("bob must not read MRs via Alice's unshared token, got %+v", bobPRList.PullRequests)
	}
	rec = do("PATCH", "/api/projects/"+proj.ID, `{"shareCreatorGitToken":true}`, bobSession, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("bob enabling shareCreatorGitToken = %d %s, want 403", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","head":"feat/new","base":"develop","title":"Bob MR","draft":true}`, bobSession, "")
	if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusConflict {
		t.Fatalf("bob write must never borrow Alice's token: got %d %s", rec.Code, rec.Body)
	}
	// Even on statically recognized gitlab.com, Bob without a token gets 409 git_host_auth_missing.
	rec = do("POST", "/api/git-hosts/pulls", `{"repoUrl":"https://gitlab.com/team/sub/service.git","head":"feat/new","base":"develop","title":"Bob GL MR"}`, bobSession, "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "git_host_auth_missing") {
		t.Fatalf("bob write on gitlab.com must require Bob's own token: got %d %s", rec.Code, rec.Body)
	}

	// Alice explicitly opts the project into read-only creator token sharing: Bob can now list MRs,
	// but STILL cannot mutate/create MRs as Alice!
	rec = do("PATCH", "/api/projects/"+proj.ID, `{"shareCreatorGitToken":true}`, aliceSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("alice enable shareCreatorGitToken: %d %s", rec.Code, rec.Body)
	}
	rec = do("GET", "/api/projects/"+proj.ID+"/prs?refresh=1", "", bobSession, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("bob list MRs after opt-in: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bobPRList)
	if len(bobPRList.PullRequests) != 1 || bobPRList.PullRequests[0].Number != 9 || bobPRList.PullRequests[0].Kind != "mr" || bobPRList.PullRequests[0].ChecksState != "passing" {
		t.Fatalf("unexpected project MRs after opt-in: %+v", bobPRList)
	}
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","head":"feat/new","base":"develop","title":"Bob MR after opt-in"}`, bobSession, "")
	if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusConflict {
		t.Fatalf("bob write must STILL require Bob's own token even after read sharing opt-in: got %d %s", rec.Code, rec.Body)
	}

	// Alice creates a Draft MR using her own token.
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","head":"feat/new","base":"develop","title":"Add endpoint","body":"Test body","draft":true}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("alice create MR: %d %s", rec.Code, rec.Body)
	}
	var createdMR struct {
		PullRequest githost.ChangeRequest `json:"pullRequest"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createdMR)
	if createdMR.PullRequest.Number != 10 || !createdMR.PullRequest.Draft || createdMR.PullRequest.Title != "Draft: Add endpoint" {
		t.Fatalf("unexpected created MR: %+v", createdMR)
	}

	// Cross-repo explicit repoUrl mismatch must never borrow creator token.
	rec = do("POST", "/api/git-hosts/pulls", `{"projectId":"`+proj.ID+`","repoUrl":"https://code.example.org/alice-private/secret.git","head":"feat/x","base":"main","title":"Pivot"}`, bobSession, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("cross-repo explicit repoUrl = %d %s, want 422", rec.Code, rec.Body)
	}

	// 9. Cloud sandbox credential broker security boundaries (High 1, High 2, High 4):
	cloudTarget, err := store.EnsureCloudTarget(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	aliceThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		ProjectID:       proj.ID,
		TargetID:        cloudTarget.ID,
		Title:           "Alice sandbox thread",
		Branch:          "feat/new",
		CreatedByUserID: aliceID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sideThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws,
		ProjectID:       proj.ID,
		TargetID:        cloudTarget.ID,
		ParentThreadID:  aliceThread.ID,
		Title:           "Side thread",
		Branch:          "feat/new",
		CreatedByUserID: aliceID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sbID := "sb_" + suffix
	mustExecAPI(t, store, `
		INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, kind, state, provider, service_id, size, request_id)
		VALUES ($1, $2, $3, 'thread', 'running', 'fake', 'svc-1', 'small', $4)
	`, sbID, ws, aliceThread.ID, "req-"+suffix)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE id = $1`, sbID)
	})
	sbIdentity := node.NodeIdentity{WorkspaceID: ws, NodeID: "sb-" + sbID, Kind: "sandbox", MachineID: sbID}

	// 9a. High 4: Account-wide PAT (allowSandbox=false) MUST be refused in cloud sandboxes & cloneAuthForProject.
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: aliceThread.ID, Action: "read",
	}); err == nil || !strings.Contains(err.Error(), "not enabled for cloud sandboxes") {
		t.Fatalf("account-wide token must be refused in sandbox, got %v", err)
	}
	proj.ShareCreatorGitToken = true
	if cauth := s.cloneAuthForProject(ctx, ws, proj); cauth.Token != "" {
		t.Fatalf("cloneAuthForProject must not return account-wide non-sandbox token: %+v", cauth)
	}

	// 9b. Alice replaces with a single-project GitLab Project Access Token (bot=true, project_55_bot_abc) -> auto allowSandbox=true!
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"https://code.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+aliceProjectTok+`"}`, aliceSession, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("save project bot token: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saveResp)
	if !saveResp.Token.AllowSandbox {
		t.Fatalf("expected project-scoped GitLab bot token to auto-enable allowSandbox")
	}

	// cloneAuthForProject now returns canonical HTTPS CloneURL even when project stored an SSH URL.
	sshProj := proj
	sshProj.RepoURL = "git@code.example.org:team/sub/service.git"
	if cauth := s.cloneAuthForProject(ctx, ws, sshProj); cauth.State != "ok" || cauth.Username != "oauth2" || cauth.CloneURL != "https://code.example.org/team/sub/service.git" {
		t.Fatalf("cloneAuthForProject(ssh, project-scoped) = %+v", cauth)
	}

	// 9c. High 2: Side threads MUST be rejected for Action:"write" AND Action:"" (fail closed);
	//     main thread Action:"" (direct non-git invocation) MUST also fail closed!
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: sideThread.ID, Action: "write",
	}); err == nil || !strings.Contains(err.Error(), "side threads are read-only") {
		t.Fatalf("side thread write must be rejected, got %v", err)
	}
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: sideThread.ID, Action: "",
	}); err == nil {
		t.Fatal("side thread empty action must fail closed")
	}
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: aliceThread.ID, Action: "",
	}); err == nil {
		t.Fatal("main thread empty action (non-git direct helper call) must fail closed")
	}
	// Side thread explicit read succeeds.
	if cred, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: sideThread.ID, Action: "read",
	}); err != nil || cred.Password != aliceProjectTok {
		t.Fatalf("side thread read failed: %+v, err=%v", cred, err)
	}
	// Main thread explicit write succeeds for Alice's own thread, and resumed read with empty ThreadID works.
	if cred, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: aliceThread.ID, Action: "write",
	}); err != nil || cred.Username != "oauth2" || cred.Password != aliceProjectTok {
		t.Fatalf("alice main thread write failed: %+v, err=%v", cred, err)
	}
	if cred, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "team/sub/service.git", ThreadID: "", Action: "read",
	}); err != nil || cred.Password != aliceProjectTok {
		t.Fatalf("resumed sandbox read with empty ThreadID failed: %+v, err=%v", cred, err)
	}
	// Cross-repo request on the same host MUST still be denied.
	if _, err := s.brokerCredential(sbIdentity, node.CredentialRequestPayload{
		Protocol: "https", Host: "code.example.org", Path: "other-team/secret-repo.git", ThreadID: aliceThread.ID, Action: "read",
	}); err == nil {
		t.Fatal("brokerCredential must deny cross-repo requests on the same git host")
	}

	// 10. Turn tokens: Alice's turn can open an MR on her own thread; turn tokens CANNOT touch /tokens or /detect.
	turnTok, err := authSvc.IssueTurnToken(ctx, ws, aliceThread.ID, "turn-"+suffix, "", "", time.Hour)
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
		t.Fatalf("alice turn token on POST /git-hosts/pulls = %d %s, want 201", rec.Code, rec.Body)
	}
	if machinePathAllowed("/api/git-hosts/tokens") || machinePathAllowed("/api/git-hosts/tokens/123") || machinePathAllowed("/api/git-hosts/detect") {
		t.Fatal("machine listener must never expose /api/git-hosts/tokens or /api/git-hosts/detect")
	}
}

// Medium 1 regression: user_git_host_tokens is global per user across workspaces; replacing or
// deleting a user's token in workspace A must immediately invalidate private MR cache entries
// served to teammates in workspace B (both via token-version keying and cross-workspace sweep).
func TestGitHostMultiWorkspaceTokenCacheInvalidation(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)

	suffix := uuid.NewString()[:8]
	wsA := "gh-mwa-" + suffix
	wsB := "gh-mwb-" + suffix
	aliceID := "alice-mw-" + suffix
	bobID := "bob-mw-" + suffix
	for _, ws := range []string{wsA, wsB} {
		mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	}
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Alice', 'owner')`, aliceID, wsA, aliceID+"@example.com")
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Bob', 'member')`, bobID, wsB, bobID+"@example.com")
	_ = store.AddWorkspaceMember(ctx, wsA, aliceID, "owner")
	_ = store.AddWorkspaceMember(ctx, wsB, aliceID, "owner")
	_ = store.AddWorkspaceMember(ctx, wsB, bobID, "member")
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id IN ($1, $2)`, aliceID, bobID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id IN ($1, $2)`, wsA, wsB)
	})

	const tokV1 = "test-multiws-token-v1-1111"
	const tokV2 = "test-multiws-token-v2-2222"
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		tok := r.Header.Get("PRIVATE-TOKEN")
		switch {
		case r.URL.EscapedPath() == "/api/v4/user" && (tok == tokV1 || tok == tokV2):
			_, _ = w.Write([]byte(`{"id":77,"username":"alice-gl","email":"alice@example.org"}`))
		case r.URL.EscapedPath() == "/api/v4/projects/team%2Fmwrepo" && (tok == tokV1 || tok == tokV2):
			_, _ = w.Write([]byte(`{"id":88,"path_with_namespace":"team/mwrepo","default_branch":"main","visibility":"private","http_url_to_repo":"https://gitlab.com/team/mwrepo.git","web_url":"https://gitlab.com/team/mwrepo"}`))
		case r.URL.EscapedPath() == "/api/v4/projects/team%2Fmwrepo/merge_requests" && tok == tokV1:
			_, _ = w.Write([]byte(`[{"iid":9,"title":"Old MR from v1","web_url":"https://gitlab.com/team/mwrepo/-/merge_requests/9","state":"opened","source_branch":"feat/v1","target_branch":"main"}]`))
		case r.URL.EscapedPath() == "/api/v4/projects/team%2Fmwrepo/merge_requests" && tok == tokV2:
			_, _ = w.Write([]byte(`[{"iid":42,"title":"New MR from v2","web_url":"https://gitlab.com/team/mwrepo/-/merge_requests/42","state":"opened","source_branch":"feat/v2","target_branch":"main"}]`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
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

	aliceSessA, _, _, err := authSvc.CreateSessionWithKind(ctx, wsA, aliceID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}
	aliceSessB, _, _, err := authSvc.CreateSessionWithKind(ctx, wsB, aliceID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}
	bobSessB, _, _, err := authSvc.CreateSessionWithKind(ctx, wsB, bobID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost:5178")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Alice saves tokV1 in wsA, then creates a shared project in wsB.
	rec := do("POST", "/api/git-hosts/tokens", `{"host":"gitlab.com","hostKind":"gitlab","tokenKind":"pat","token":"`+tokV1+`"}`, aliceSessA)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save tokV1: %d %s", rec.Code, rec.Body)
	}
	var saved struct {
		Token gitHostTokenDTO `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)

	rec = do("POST", "/api/projects", `{"name":"mwrepo","targetId":"cloud","repoUrl":"https://gitlab.com/team/mwrepo.git","clone":true,"shareCreatorGitToken":true}`, aliceSessB)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create project in wsB: %d %s", rec.Code, rec.Body)
	}
	var proj protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)

	// 2. Bob in wsB warms the MR cache with tokV1 -> sees MR #9.
	rec = do("GET", "/api/projects/"+proj.ID+"/prs", "", bobSessB)
	var list protocol.ProjectPullRequestsResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.PullRequests) != 1 || list.PullRequests[0].Number != 9 {
		t.Fatalf("expected MR #9 from tokV1, got %+v", list.PullRequests)
	}

	// 3. Alice replaces her global gitlab.com token with tokV2 while acting in wsA.
	//    Bob in wsB (WITHOUT refresh=1) MUST immediately see MR #42, not stale cached MR #9!
	rec = do("POST", "/api/git-hosts/tokens", `{"host":"gitlab.com","hostKind":"gitlab","tokenKind":"pat","token":"`+tokV2+`"}`, aliceSessA)
	if rec.Code != http.StatusCreated {
		t.Fatalf("replace with tokV2 in wsA: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	rec = do("GET", "/api/projects/"+proj.ID+"/prs", "", bobSessB)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.PullRequests) != 1 || list.PullRequests[0].Number != 42 {
		t.Fatalf("expected wsB cache invalidation on wsA token replace -> MR #42, got %+v", list.PullRequests)
	}

	// 4. Alice deletes her global gitlab.com token while acting in wsA.
	//    Bob in wsB (WITHOUT refresh=1) MUST immediately see empty [], not stale cached MR #42!
	rec = do("DELETE", "/api/git-hosts/tokens/"+saved.Token.ID, "", aliceSessA)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete token in wsA: %d %s", rec.Code, rec.Body)
	}
	rec = do("GET", "/api/projects/"+proj.ID+"/prs", "", bobSessB)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.PullRequests) != 0 {
		t.Fatalf("expected wsB cache invalidation on wsA token delete -> [], got %+v", list.PullRequests)
	}
}
