package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func buildSmartPkt(line string) string {
	return fmt.Sprintf("%04x%s", len(line)+4, line)
}

func smartInfoRefsWithHead(headBranch string, extraRefs ...string) string {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	var sb strings.Builder
	sb.WriteString(buildSmartPkt("# service=git-upload-pack\n"))
	sb.WriteString("0000")
	if headBranch != "" {
		sb.WriteString(buildSmartPkt(sha + " HEAD\x00multi_ack symref=HEAD:refs/heads/" + headBranch + " agent=git/2.40\n"))
		sb.WriteString(buildSmartPkt(sha + " refs/heads/" + headBranch + "\n"))
	}
	for _, r := range extraRefs {
		sb.WriteString(buildSmartPkt(sha + " " + r + "\n"))
	}
	sb.WriteString("0000")
	return sb.String()
}

func TestProbeSecurityH1SecretReflectionAndTeammateIsolation(t *testing.T) {
	const secretCanary = "pat-canary-9f8e7d6c5b4a"
	const glSecretCanary = "glpat-canary-7a6b5c4d3e2f"

	// Hostile upstream reflects the caller's Basic-auth password as the advertised HEAD branch
	// AND reflects a Base64url-encoded GitLab token as `default_branch` in /api/v4/projects/... (H1).
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reflect/raw.git/info/refs":
			_, pass, ok := basicAuthCreds(r)
			if !ok || pass != secretCanary {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartInfoRefsWithHead(pass)))
		case "/reflect/b64.git/info/refs":
			u, pass, ok := basicAuthCreds(r)
			if !ok || pass != secretCanary {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			enc := base64.RawURLEncoding.EncodeToString([]byte(u + ":" + pass))
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartInfoRefsWithHead(enc)))
		case "/reflect/gl-no-head.git/info/refs":
			_, pass, ok := basicAuthCreds(r)
			if !ok || pass != glSecretCanary {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartInfoRefsWithHead("", "refs/heads/main")))
		case "/api/v4/user":
			if r.Header.Get("PRIVATE-TOKEN") != glSecretCanary {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":9,"username":"alice","name":"Alice","email":"alice@example.org"}`))
		case "/api/v4/personal_access_tokens/self":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"scopes":["read_api","read_repository"]}`))
		case "/api/v4/version":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"17.5.0"}`))
		case "/api/v4/projects/reflect/gl-no-head":
			tok := r.Header.Get("PRIVATE-TOKEN")
			if tok != glSecretCanary {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			encBranch := base64.RawURLEncoding.EncodeToString([]byte("oauth2:" + tok))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path_with_namespace": "reflect/gl-no-head",
				"default_branch":      encBranch,
				"visibility":          "private",
				"http_url_to_repo":    "https://gitlab.reflect.example/reflect/gl-no-head.git",
				"web_url":             "https://gitlab.reflect.example/reflect/gl-no-head",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	store := openAPITestDB(t)
	ctx := context.Background()
	box, _ := grants.NewSecretBox(bytes.Repeat([]byte{11}, 32))
	store.SetSecretSealer(box)

	suffix := uuid.NewString()[:8]
	ws := "h1-ws-" + suffix
	aliceID := "alice-" + suffix
	bobID := "bob-" + suffix
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Alice', 'owner')`, aliceID, ws, aliceID+"@example.com")
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Bob', 'member')`, bobID, ws, bobID+"@example.com")
	_ = store.AddWorkspaceMember(ctx, ws, aliceID, "owner")
	_ = store.AddWorkspaceMember(ctx, ws, bobID, "member")
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM projects WHERE workspace_id = $1`, ws)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id IN ($1, $2)`, aliceID, bobID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws)
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	s := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kv.NewMemory()})
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:                 store,
		Policy:                githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return upstream.URL },
	}))
	router := s.Router()

	aliceSess, _, _, _ := authSvc.CreateSessionWithKind(ctx, ws, aliceID, "test", "web")
	bobSess, _, _, _ := authSvc.CreateSessionWithKind(ctx, ws, bobID, "test", "web")

	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost:5178")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Save Alice's token (explicit allowSandbox: false -> M5 also tested here).
	rec := do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"reflect.example.org","hostKind":"git","tokenKind":"pat","token":"`+secretCanary+`","allowSandbox":false,"verify":false}`, aliceSess)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save token: %d %s", rec.Code, rec.Body.String())
	}

	for _, repoURL := range []string{
		"https://reflect.example.org/reflect/raw.git",
		"https://reflect.example.org/reflect/b64.git",
	} {
		rec = do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"`+repoURL+`"}`, aliceSess)
		if rec.Code != http.StatusOK {
			t.Fatalf("probe %s: %d %s", repoURL, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), secretCanary) {
			t.Fatalf("H1 regression: probe leaked secret canary in %s", rec.Body.String())
		}
		var out ProjectGitURLProbeResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Status != "ok" || out.DefaultBranch != "" || out.Message != "Repository reachable" {
			t.Fatalf("H1 regression: expected withheld defaultBranch and fixed message, got %+v", out)
		}
		// M5: saved token with allowSandbox=false reports cloudReady=false.
		if out.CloudReady || out.TokenAllowsSandbox == nil || *out.TokenAllowsSandbox {
			t.Fatalf("M5 regression: expected cloudReady=false & tokenAllowsSandbox=false, got %+v", out)
		}

		// Create project from probe output and verify teammate GET /api/projects never sees canary.
		createBody, _ := json.Marshal(map[string]any{
			"name":          out.RepoName,
			"repoUrl":       repoURL,
			"defaultBranch": out.DefaultBranch,
			"targetId":      "",
			"cwd":           "",
			"clone":         false,
		})
		crec := do(http.MethodPost, "/api/projects", string(createBody), aliceSess)
		if crec.Code != http.StatusCreated {
			t.Fatalf("create project: %d %s", crec.Code, crec.Body.String())
		}
		listRec := do(http.MethodGet, "/api/projects", "", bobSess)
		if listRec.Code != http.StatusOK || strings.Contains(listRec.Body.String(), secretCanary) {
			t.Fatalf("H1 regression: teammate project list leaked canary or failed: %d %s", listRec.Code, listRec.Body.String())
		}
	}

	// H1 (Round 2): GitLab RepoInfo metadata refetch during POST /api/projects MUST also withhold
	// Base64url-encoded credentials advertised as `default_branch` so Bob never sees the canary!
	glEncCanary := base64.RawURLEncoding.EncodeToString([]byte("oauth2:" + glSecretCanary))
	rec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"gitlab.reflect.example","hostKind":"gitlab","tokenKind":"pat","token":"`+glSecretCanary+`","allowSandbox":false,"verify":true}`, aliceSess)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save gitlab token: %d %s", rec.Code, rec.Body.String())
	}
	probeGL := do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"https://gitlab.reflect.example/reflect/gl-no-head.git"}`, aliceSess)
	if probeGL.Code != http.StatusOK || strings.Contains(probeGL.Body.String(), glSecretCanary) || strings.Contains(probeGL.Body.String(), glEncCanary) {
		t.Fatalf("H1 GitLab probe leaked canary: %d %s", probeGL.Code, probeGL.Body.String())
	}
	createGL := do(http.MethodPost, "/api/projects", `{"name":"gl-no-head","repoUrl":"https://gitlab.reflect.example/reflect/gl-no-head.git","targetId":"","cwd":"","clone":false}`, aliceSess)
	if createGL.Code != http.StatusCreated {
		t.Fatalf("create gitlab project: %d %s", createGL.Code, createGL.Body.String())
	}
	if strings.Contains(createGL.Body.String(), glSecretCanary) || strings.Contains(createGL.Body.String(), glEncCanary) {
		t.Fatalf("H1 regression: POST /api/projects leaked encoded GitLab credential: %s", createGL.Body.String())
	}
	var createdGL protocol.Project
	_ = json.Unmarshal(createGL.Body.Bytes(), &createdGL)
	if createdGL.DefaultBranch != "" {
		t.Fatalf("H1 regression: withheld GitLab defaultBranch should be empty, got %q", createdGL.DefaultBranch)
	}
	bobList := do(http.MethodGet, "/api/projects", "", bobSess)
	if bobList.Code != http.StatusOK || strings.Contains(bobList.Body.String(), glSecretCanary) || strings.Contains(bobList.Body.String(), glEncCanary) {
		t.Fatalf("H1 regression: teammate GET /api/projects saw encoded GitLab credential: %d %s", bobList.Code, bobList.Body.String())
	}
}

func TestProbeSecurityH3ExplicitAllowSandboxAndM3GenericTokenRotation(t *testing.T) {
	const goodTok = "pat_good_token_abc12345"
	const badTok = "pat_bad_token_zzz99999"
	const projectBotTok = "glpat-project-bot-55555"

	var versionCallsWithToken atomic.Int32
	var gitlabProjectAPICalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			if r.Header.Get("PRIVATE-TOKEN") != "" || r.Header.Get("Authorization") != "" {
				versionCallsWithToken.Add(1)
			}
			w.WriteHeader(http.StatusInternalServerError)
		case "/api/v4/user":
			if r.Header.Get("PRIVATE-TOKEN") != projectBotTok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":77,"username":"project_9_bot_abc","name":"Bot","email":"bot@example.org","bot":true}`))
		case "/api/v4/personal_access_tokens/self":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"scopes":["read_repository"]}`))
		case "/acme/private.git/info/refs":
			_, pass, ok := basicAuthCreds(r)
			if !ok || pass != goodTok {
				w.Header().Set("WWW-Authenticate", `Basic realm="Application"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartInfoRefsWithHead("main")))
		case "/acme/other-401.git/info/refs":
			w.Header().Set("WWW-Authenticate", `Basic realm="Application"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/acme/header-hint.git/info/refs":
			_, pass, ok := basicAuthCreds(r)
			if !ok || pass != goodTok {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("X-Gitlab-Meta", `{"correlation_id":"hint"}`)
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			// No HEAD symref -> triggers fallback check; M2b forbids calling GitLab project API with generic token!
			_, _ = w.Write([]byte(smartInfoRefsWithHead("", "refs/heads/main")))
		default:
			if strings.HasPrefix(r.URL.Path, "/api/v4/projects/") {
				gitlabProjectAPICalls.Add(1)
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	store := openAPITestDB(t)
	ctx := context.Background()
	box, _ := grants.NewSecretBox(bytes.Repeat([]byte{13}, 32))
	store.SetSecretSealer(box)

	suffix := uuid.NewString()[:8]
	ws := "h3-ws-" + suffix
	aliceID := "alice-" + suffix
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Alice', 'owner')`, aliceID, ws, aliceID+"@example.com")
	_ = store.AddWorkspaceMember(ctx, ws, aliceID, "owner")
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, aliceID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws)
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	s := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kv.NewMemory()})
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:                 store,
		Policy:                githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return upstream.URL },
	}))
	router := s.Router()
	aliceSess, _, _, _ := authSvc.CreateSessionWithKind(ctx, ws, aliceID, "test", "web")

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Origin", "http://localhost:5178")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: aliceSess})
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// H3: GitLab project-bot token with explicit allowSandbox=false MUST stay false!
	rec := do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"gl.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+projectBotTok+`","allowSandbox":false,"verify":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save project bot off: %d %s", rec.Code, rec.Body.String())
	}
	var saved struct{ Token gitHostTokenDTO }
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.Token.AllowSandbox {
		t.Fatalf("H3 regression: explicit allowSandbox=false was flipped to true for GitLab project-bot token")
	}
	// Sandbox credential broker must refuse when allowSandbox=false.
	ref, _ := githost.ParseURL("https://gl.example.org/team/repo.git")
	if _, cerr := s.gitHostRegistry().GitLab().GitCredentials(ctx, ref, githost.AuthContext{ActingUserID: aliceID, ForSandbox: true}); !errors.Is(cerr, githost.ErrSandboxTokenNotAllowed) {
		t.Fatalf("expected ErrSandboxTokenNotAllowed for allowSandbox=false, got %v", cerr)
	}
	// Turn ON -> true, then turn OFF -> false.
	rec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"gl.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+projectBotTok+`","allowSandbox":true,"verify":true}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if !saved.Token.AllowSandbox {
		t.Fatalf("expected allowSandbox=true")
	}
	rec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"gl.example.org","hostKind":"gitlab","tokenKind":"pat","token":"`+projectBotTok+`","allowSandbox":false,"verify":true}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &saved)
	if saved.Token.AllowSandbox {
		t.Fatalf("H3 regression: turning allowSandbox on->off did not persist false")
	}

	// M3: Save valid generic token verified against target repo -> succeeds!
	rec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"plain.example.org","hostKind":"git","tokenKind":"pat","token":"`+goodTok+`","allowSandbox":true,"verify":true,"probeRepoUrl":"https://plain.example.org/acme/private.git"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("save valid generic token with probeRepoUrl: %d %s", rec.Code, rec.Body.String())
	}

	// Rotate to INVALID token with probeRepoUrl -> MUST reject BEFORE overwriting existing valid token!
	rec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"plain.example.org","hostKind":"git","tokenKind":"pat","token":"`+badTok+`","allowSandbox":false,"verify":true,"probeRepoUrl":"https://plain.example.org/acme/private.git"}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "git_host_unauthorized") {
		t.Fatalf("M3 regression: bad generic token should be rejected with 502 git_host_unauthorized, got %d %s", rec.Code, rec.Body.String())
	}
	// Existing working token must still be intact and probe ok with cloudReady=true!
	rec = do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"https://plain.example.org/acme/private.git"}`)
	var pr ProjectGitURLProbeResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &pr)
	if pr.Status != "ok" || !pr.CloudReady {
		t.Fatalf("M3 regression: failed rotation clobbered working credential: %+v", pr)
	}

	// M2: Reset counter after authorized GitLab token verification phase (M13), then test generic 401
	// discovery — /api/v4/version MUST receive ZERO credentials!
	versionCallsWithToken.Store(0)
	_ = do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"https://plain.example.org/acme/other-401.git"}`)
	if got := versionCallsWithToken.Load(); got != 0 {
		t.Fatalf("M2 regression: /api/v4/version received credentials %d times", got)
	}

	// M2b: A generic HTTPS token MUST NEVER reach GitLab /api/v4/projects/... even when info/refs
	// returns an X-Gitlab-Meta header without a HEAD symref!
	gitlabProjectAPICalls.Store(0)
	hintRec := do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"https://plain.example.org/acme/header-hint.git"}`)
	if hintRec.Code != http.StatusOK {
		t.Fatalf("M2b header-hint probe failed: %d %s", hintRec.Code, hintRec.Body.String())
	}
	if got := gitlabProjectAPICalls.Load(); got != 0 {
		t.Fatalf("M2b regression: generic token triggered %d GitLab project API calls", got)
	}

	// M2a: Generic token verification MUST share the global probe concurrency/rate budget (429 when saturated).
	lim := s.getProbeLimiter()
	origMax := lim.maxGlobal
	lim.maxGlobal = 0
	t.Cleanup(func() { lim.maxGlobal = origMax })
	satRec := do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"plain.example.org","hostKind":"git","tokenKind":"pat","token":"`+goodTok+`","allowSandbox":false,"verify":true,"probeRepoUrl":"https://plain.example.org/acme/private.git"}`)
	if satRec.Code != http.StatusTooManyRequests || satRec.Header().Get("Retry-After") == "" {
		t.Fatalf("M2a regression: saturated generic verification got %d (Retry-After=%q), want 429", satRec.Code, satRec.Header().Get("Retry-After"))
	}
}

func TestProbeSecurityM2LimitsBodyCapPortsAndM11Parser(t *testing.T) {
	// M11 parser unit assertions: HTML first, strict pkt-line framing, empty repo, no main/master guessing.
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(""), false); ok {
		t.Fatal("M11: empty body must not be accepted as valid advertisement")
	}
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte("<html># service=git-upload-pack</html>"), false); ok {
		t.Fatal("M11: HTML containing service marker must be rejected")
	}
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte("zzzznotpktline"), false); ok {
		t.Fatal("M11: malformed pkt-line framing must be rejected")
	}
	// Empty repository: valid header + flush + flush -> ok=true, defaultBranch="".
	if ok, br := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(buildSmartPkt("# service=git-upload-pack\n")+"00000000"), false); !ok || br != "" {
		t.Fatalf("M11: empty repo expected (true, \"\"), got (%v, %q)", ok, br)
	}
	// M11 Round 2: Service announcement with only ONE flush (no ref section) MUST be rejected!
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(buildSmartPkt("# service=git-upload-pack\n")+"0000"), false); ok {
		t.Fatal("M11: single-flush announcement without ref section must be rejected")
	}
	// M11 Round 2: Populated ref advertisement missing terminating 0000 flush MUST be rejected!
	missingFlush := strings.TrimSuffix(smartInfoRefsWithHead("main"), "0000")
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(missingFlush), false); ok {
		t.Fatal("M11: non-truncated advertisement missing final 0000 flush must be rejected")
	}
	// M11 Round 2: Trailing garbage after final 0000 flush MUST be rejected!
	if ok, _ := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(smartInfoRefsWithHead("main")+"garbage"), false); ok {
		t.Fatal("M11: advertisement with trailing garbage after flush must be rejected")
	}
	// Repo advertising refs/heads/main and refs/heads/trunk WITHOUT HEAD symref -> MUST NOT guess "main"!
	noHead := smartInfoRefsWithHead("", "refs/heads/main", "refs/heads/trunk")
	if ok, br := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", []byte(noHead), false); !ok || br != "" {
		t.Fatalf("M11: missing HEAD symref must leave defaultBranch empty, got (%v, %q)", ok, br)
	}
	// M11 (Round 3): Paired 256 KiB capped-body tests:
	// (a) valid ref packets cleanly cut mid-packet at the 256 KiB cap -> accepted (true, "main")
	const sha = "0123456789abcdef0123456789abcdef01234567"
	var validCap strings.Builder
	validCap.WriteString(buildSmartPkt("# service=git-upload-pack\n"))
	validCap.WriteString("0000")
	validCap.WriteString(buildSmartPkt(sha + " HEAD\x00multi_ack symref=HEAD:refs/heads/main\n"))
	for i := 0; validCap.Len() < gitURLProbeMaxBodyBytes+64; i++ {
		validCap.WriteString(buildSmartPkt(fmt.Sprintf("%s refs/tags/v%06d\n", sha, i)))
	}
	cappedValid := []byte(validCap.String()[:gitURLProbeMaxBodyBytes])
	if ok, br := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", cappedValid, true); !ok || br != "main" {
		t.Fatalf("M11: valid 256 KiB capped prefix should be accepted with branch=main, got (%v, %q)", ok, br)
	}
	// (b) 256 KiB capped body containing a malformed pkt-line header ("zzzz" or "0002") BEFORE cutoff -> REJECTED!
	for _, badHdr := range []string{"zzzz", "0002"} {
		var badCap strings.Builder
		badCap.WriteString(buildSmartPkt("# service=git-upload-pack\n"))
		badCap.WriteString("0000")
		badCap.WriteString(buildSmartPkt(sha + " HEAD\x00multi_ack symref=HEAD:refs/heads/main\n"))
		badCap.WriteString(badHdr)
		badCap.WriteString(strings.Repeat("a", gitURLProbeMaxBodyBytes))
		cappedBad := []byte(badCap.String()[:gitURLProbeMaxBodyBytes])
		if ok, br := parseGitSmartHTTPProbe("application/x-git-upload-pack-advertisement", cappedBad, true); ok {
			t.Fatalf("M11: capped response with malformed header %q before cutoff must be rejected, got (true, %q)", badHdr, br)
		}
	}

	// L4: ClassifyBlockedError distinguishes permanent vs redirect vs allowlist-eligible private IPs.
	if reason, elig := githost.ClassifyBlockedError(fmt.Errorf("%w (127.0.0.1)", netguard.ErrBlockedAddress)); reason != "permanent" || elig {
		t.Fatalf("L4: loopback must be permanent/non-eligible, got (%q, %v)", reason, elig)
	}
	if reason, elig := githost.ClassifyBlockedError(fmt.Errorf("%w (169.254.169.254)", netguard.ErrBlockedAddress)); reason != "permanent" || elig {
		t.Fatalf("L4: metadata IP must be permanent/non-eligible, got (%q, %v)", reason, elig)
	}
	if reason, elig := githost.ClassifyBlockedError(fmt.Errorf("%w (10.10.20.30)", netguard.ErrBlockedAddress)); reason != "private" || !elig {
		t.Fatalf("L4: RFC1918 IP must be private/allowlist-eligible, got (%q, %v)", reason, elig)
	}
	if reason, elig := githost.ClassifyBlockedError(githost.ErrBlockedRedirect); reason != "redirect" || elig {
		t.Fatalf("L4: blocked redirect must not be allowlist-eligible, got (%q, %v)", reason, elig)
	}

	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "local"
	s := NewServer(Dependencies{Config: cfg, DB: store, KV: kv.NewMemory()})
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:  store,
		Policy: githost.DialPolicy{},
	}))
	router := s.Router()

	// M2: Oversized JSON body (>16 KiB) -> HTTP 413.
	huge := `{"repoUrl":"https://git.example.org/` + strings.Repeat("a", 20*1024) + `.git"}`
	req := httptest.NewRequest(http.MethodPost, "/api/projects/probe-git-url", strings.NewReader(huge))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("M2: oversized probe body got %d, want 413", rec.Code)
	}

	// M1 & M2: Non-standard port on github.com (:8443) or arbitrary port (:6379) blocked without dialing.
	for _, u := range []string{"https://github.com:8443/acme/api.git", "https://git.example.org:6379/acme/api.git"} {
		req = httptest.NewRequest(http.MethodPost, "/api/projects/probe-git-url", strings.NewReader(`{"repoUrl":"`+u+`"}`))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var out ProjectGitURLProbeResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if out.Status != "blocked_host" || out.AllowlistEligible == nil || *out.AllowlistEligible {
			t.Fatalf("M1/M2: non-standard port %s should be blocked_host (not allowlist-eligible), got %+v", u, out)
		}
	}

	// M2: Rate limiter returns 429 + Retry-After when budget exhausted.
	lim := s.getProbeLimiter()
	lim.maxPerWindow = 2
	for i := 0; i < 2; i++ {
		req = httptest.NewRequest(http.MethodPost, "/api/projects/probe-git-url", strings.NewReader(`{"repoUrl":"https://127.0.0.1/a/b.git"}`))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d got %d", i, rec.Code)
		}
	}
	req = httptest.NewRequest(http.MethodPost, "/api/projects/probe-git-url", strings.NewReader(`{"repoUrl":"https://127.0.0.1/a/b.git"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("M2: expected 429 with Retry-After, got %d hdr=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestProjectCreateM6GitRootVerificationAndM12CloudContractAndL1Overview(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary required")
	}

	tmp, err := os.MkdirTemp("/tmp", "ton323-m6-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	plainDir := filepath.Join(tmp, "plain-folder")
	decoyDir := filepath.Join(tmp, "decoy-dotgit")
	emptyRepo := filepath.Join(tmp, "empty-repo")
	realRepo := filepath.Join(tmp, "real-repo")
	subDir := filepath.Join(realRepo, "nested", "sub")
	worktreeDir := filepath.Join(tmp, "linked-wt")
	for _, d := range []string{plainDir, decoyDir, emptyRepo, realRepo, subDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Decoy regular .git file (not a valid gitdir pointer).
	if err := os.WriteFile(filepath.Join(decoyDir, ".git"), []byte("not-a-gitdir"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit(emptyRepo, "init", "-q")
	runGit(realRepo, "init", "-q")
	_ = os.WriteFile(filepath.Join(realRepo, "README.md"), []byte("hi\n"), 0o644)
	runGit(realRepo, "add", "README.md")
	runGit(realRepo, "commit", "-q", "-m", "init")
	runGit(realRepo, "worktree", "add", "-q", "-b", "feat/wt", worktreeDir)

	store := openAPITestDB(t)
	ctx := context.Background()
	cfg := config.Load()
	cfg.AuthMode = "local"
	localNode := node.NewEmbeddedLocalNode("local-node", db.DefaultWorkspaceID, "", filepath.Join(tmp, "wt-root"))
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterRuntime(localNode)
	s := NewServer(Dependencies{Config: cfg, DB: store, KV: kv.NewMemory(), NodeHub: hub})
	// M13: stub GitLab upstream so sample gitlab.com project creation never touches the external network.
	glStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(glStub.Close)
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:                 store,
		Policy:                githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return glStub.URL },
	}))
	router := s.Router()

	do := func(method, path string, body any) *httptest.ResponseRecorder {
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, r)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// M6: Plain directory, decoy .git file, and repo subdirectory MUST be rejected with 400 not_a_git_repo.
	for _, bad := range []struct {
		name, dir string
	}{
		{"plain", plainDir},
		{"decoy", decoyDir},
		{"subdir", subDir},
	} {
		rec := do(http.MethodPost, "/api/projects", map[string]any{
			"name":     "bad-" + bad.name,
			"targetId": db.DefaultLocalTargetID,
			"cwd":      bad.dir,
		})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not_a_git_repo") {
			t.Fatalf("M6 %s (%s): got %d %s, want 400 not_a_git_repo", bad.name, bad.dir, rec.Code, rec.Body.String())
		}
	}

	// M6 (Round 2): Existing plain directory with repoUrl + clone:false MUST ALSO fail Git-root verification!
	rec := do(http.MethodPost, "/api/projects", map[string]any{
		"name":     "plain-with-url",
		"targetId": db.DefaultLocalTargetID,
		"cwd":      plainDir,
		"repoUrl":  "https://git.example.org/acme/plain.git",
		"clone":    false,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not_a_git_repo") {
		t.Fatalf("M6 plain folder with repoUrl + clone:false: got %d %s, want 400 not_a_git_repo", rec.Code, rec.Body.String())
	}

	// M6: Valid primary + non-git extra folder MUST be rejected (no partial project created).
	rec = do(http.MethodPost, "/api/projects", map[string]any{
		"name":     "mixed-folders",
		"targetId": db.DefaultLocalTargetID,
		"folders":  []string{realRepo, plainDir},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not_a_git_repo") {
		t.Fatalf("M6 mixed extra folder: got %d %s, want 400 not_a_git_repo", rec.Code, rec.Body.String())
	}

	// M6: Empty git repo (0 commits) AND linked worktree MUST succeed (201).
	for _, good := range []struct {
		name, dir string
	}{
		{"empty-git", emptyRepo},
		{"linked-wt", worktreeDir},
	} {
		rec = do(http.MethodPost, "/api/projects", map[string]any{
			"name":     good.name,
			"targetId": db.DefaultLocalTargetID,
			"cwd":      good.dir,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("M6 %s (%s): got %d %s, want 201", good.name, good.dir, rec.Code, rec.Body.String())
		}
		var created protocol.Project
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		t.Cleanup(func() { _ = store.DeleteProject(context.Background(), created.ID) })
	}

	// M12: Legacy Cloud create shape (targetId == "", repoUrl != "", clone: true, EVEN WITH cwd)
	// MUST stay Cloud (TargetID="", Cwd="") and NEVER fall through to the local device!
	rec = do(http.MethodPost, "/api/projects", map[string]any{
		"name":     "legacy-cloud",
		"targetId": "",
		"cwd":      plainDir,
		"repoUrl":  "https://gitlab.com/acme/legacy.git",
		"clone":    true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("M12 legacy cloud: got %d %s, want 201", rec.Code, rec.Body.String())
	}
	var legacyCloud protocol.Project
	_ = json.Unmarshal(rec.Body.Bytes(), &legacyCloud)
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), legacyCloud.ID) })
	if legacyCloud.TargetID != "" || legacyCloud.Cwd != "" {
		t.Fatalf("M12 regression: legacy cloud shape fell through to local target: %+v", legacyCloud)
	}

	// M12: Ambiguous shape (targetId == "", cwd != "", repoUrl != "", clone: false) -> explicit 400!
	rec = do(http.MethodPost, "/api/projects", map[string]any{
		"name":     "ambiguous",
		"targetId": "",
		"cwd":      plainDir,
		"repoUrl":  "https://gitlab.com/acme/legacy.git",
		"clone":    false,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("M12 ambiguous shape: got %d %s, want 400", rec.Code, rec.Body.String())
	}

	// L1: Non-GitHub targetless project overview/files return provider-appropriate guidance (NOT "Connect GitHub").
	ovRec := do(http.MethodGet, "/api/projects/"+legacyCloud.ID+"/overview", nil)
	if ovRec.Code != http.StatusOK || strings.Contains(ovRec.Body.String(), "Connect GitHub") {
		t.Fatalf("L1 overview: %d %s", ovRec.Code, ovRec.Body.String())
	}
	filesRec := do(http.MethodGet, "/api/projects/"+legacyCloud.ID+"/files", nil)
	if filesRec.Code != http.StatusConflict || strings.Contains(filesRec.Body.String(), "Connect GitHub") || !strings.Contains(filesRec.Body.String(), "checkout_required") {
		t.Fatalf("L1 files: %d %s", filesRec.Code, filesRec.Body.String())
	}
	fileRec := do(http.MethodGet, "/api/projects/"+legacyCloud.ID+"/file?path=README.md", nil)
	if fileRec.Code != http.StatusConflict || strings.Contains(fileRec.Body.String(), "Connect GitHub") || !strings.Contains(fileRec.Body.String(), "checkout_required") {
		t.Fatalf("L1 file: %d %s", fileRec.Code, fileRec.Body.String())
	}

	// M6: Offline target fails closed with 503 when creating a new existing-folder project.
	offNodeID := "offline-node-" + uuid.NewString()[:6]
	mustExecAPI(t, store, `INSERT INTO nodes (id, workspace_id, name, kind, status) VALUES ($1, $2, 'Offline Mac', 'device', 'offline')`, offNodeID, db.DefaultWorkspaceID)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM nodes WHERE id = $1`, offNodeID)
	})
	offTgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: db.DefaultWorkspaceID,
		NodeID:      offNodeID,
		Name:        "Offline Mac",
		Kind:        protocol.TargetKindLocal,
		DefaultCwd:  tmp,
		Status:      protocol.TargetStatusOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteTarget(context.Background(), offTgt.ID) })
	offRec := do(http.MethodPost, "/api/projects", map[string]any{
		"name":     "offline-folder",
		"targetId": offTgt.ID,
		"cwd":      realRepo,
	})
	if offRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("M6 offline fail-closed: got %d %s, want 503", offRec.Code, offRec.Body.String())
	}

	// L4: writeGitHostError preserves structured allowlistEligible boolean for Settings Git hosts.
	privW := httptest.NewRecorder()
	s.writeGitHostError(privW, githost.ErrBlockedPrivateAddress)
	var privResp map[string]any
	_ = json.Unmarshal(privW.Body.Bytes(), &privResp)
	if privResp["allowlistEligible"] != true {
		t.Fatalf("L4: expected allowlistEligible=true for private address, got %+v", privResp)
	}
	permW := httptest.NewRecorder()
	s.writeGitHostError(permW, githost.ErrBlockedPermanentAddress)
	var permResp map[string]any
	_ = json.Unmarshal(permW.Body.Bytes(), &permResp)
	if permResp["allowlistEligible"] != false || strings.Contains(permW.Body.String(), "TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS") {
		t.Fatalf("L4: expected allowlistEligible=false without allowlist hint for permanent block, got %+v", permResp)
	}
}
