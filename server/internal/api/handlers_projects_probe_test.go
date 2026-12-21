package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func smartGitInfoRefsBody(branch string) string {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	return "001e# service=git-upload-pack\n" +
		"0000" +
		"0080" + sha + " HEAD\x00multi_ack thin-pack symref=HEAD:refs/heads/" + branch + " agent=git/2.40\n" +
		"003f" + sha + " refs/heads/" + branch + "\n" +
		"0000"
}

func basicAuthCreds(r *http.Request) (string, string, bool) {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(raw, "Basic ") {
		return "", "", false
	}
	dec, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(raw, "Basic "))
	if err != nil {
		return "", "", false
	}
	u, p, ok := strings.Cut(string(dec), ":")
	return u, p, ok
}

func TestProbeProjectGitURLAndMachineFreeCreate(t *testing.T) {
	const validToken = "pat_valid_secret_987654321"
	const invalidToken = "pat_wrong_secret_123456789"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v4/version":
			// Mimic a generic HTTPS Git host where GitLab API v4 is absent (HTTP 500).
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal error"))
		case "/public/web.git/info/refs":
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartGitInfoRefsBody("main")))
		case "/private/service.git/info/refs":
			_, pass, ok := basicAuthCreds(r)
			if !ok || pass != validToken {
				w.Header().Set("WWW-Authenticate", `Basic realm="Application"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = w.Write([]byte(smartGitInfoRefsBody("develop")))
		case "/sso/portal.git/info/refs":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body>Sign in to continue</body></html>"))
		case "/gl/app.git/info/refs":
			w.Header().Set("X-Gitlab-Meta", `{"correlation_id":"abc"}`)
			w.Header().Set("WWW-Authenticate", `Basic realm="GitLab"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/missing/repo.git/info/refs":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	store := openAPITestDB(t)
	ctx := context.Background()
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)

	suffix := uuid.NewString()[:8]
	ws := "probe-ws-" + suffix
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

	aliceSession, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, aliceID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}

	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		t.Helper()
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

	probe := func(repoURL string) ProjectGitURLProbeResponse {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"repoUrl": repoURL})
		rec := do(http.MethodPost, "/api/projects/probe-git-url", string(payload), aliceSession)
		if rec.Code != http.StatusOK {
			t.Fatalf("probe %q: status=%d body=%s", repoURL, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), validToken) || strings.Contains(rec.Body.String(), invalidToken) {
			t.Fatalf("probe leaked secret token in body: %s", rec.Body.String())
		}
		var out ProjectGitURLProbeResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode probe response: %v", err)
		}
		return out
	}

	// 0. Unauthenticated callers are refused.
	if rec := do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"https://git.example.org/public/web.git"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated probe: got %d, want 401", rec.Code)
	}

	// 1. Public HTTPS repo: reachable + default branch parsed from symref + fixed message (H1).
	res := probe("https://git.example.org/public/web.git")
	if res.Status != "ok" || res.DefaultBranch != "main" || res.RepoName != "web" || res.Host != "git.example.org" || res.HostKind != "generic" || res.Message != "Repository reachable" || !res.CloudReady {
		t.Fatalf("unexpected public probe: %+v", res)
	}

	// 2. Private generic HTTPS Git (401 + /api/v4/version 500): auth_required, stays generic (not falsely GitLab).
	res = probe("https://git.example.org/private/service.git")
	if res.Status != "auth_required" || res.HostKind != "generic" || res.HasSavedToken {
		t.Fatalf("expected unauthenticated generic auth_required, got %+v", res)
	}

	// 3. Save an INVALID token for generic HTTPS Git -> re-probe MUST stay auth_required (401 is never valid!).
	saveRec := do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"git.example.org","hostKind":"git","tokenKind":"pat","token":"`+invalidToken+`","verify":false}`, aliceSession)
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("save invalid generic token: %d %s", saveRec.Code, saveRec.Body.String())
	}
	res = probe("https://git.example.org/private/service.git")
	if res.Status != "auth_required" || !res.HasSavedToken || !strings.Contains(res.Message, "rejected") {
		t.Fatalf("invalid token must still report auth_required/rejected, got %+v", res)
	}

	// 4. Update to the VALID token -> re-probe succeeds and detects defaultBranch=develop!
	saveRec = do(http.MethodPost, "/api/git-hosts/tokens", `{"host":"git.example.org","hostKind":"git","tokenKind":"pat","token":"`+validToken+`","verify":false}`, aliceSession)
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("save valid generic token: %d %s", saveRec.Code, saveRec.Body.String())
	}
	res = probe("https://git.example.org/private/service.git")
	if res.Status != "ok" || res.DefaultBranch != "develop" || !res.HasSavedToken {
		t.Fatalf("valid token probe failed: %+v", res)
	}

	// 5. HTML sign-in page with HTTP 200 -> classified as auth_required, NOT ok!
	res = probe("https://git.example.org/sso/portal.git")
	if res.Status != "auth_required" {
		t.Fatalf("HTML login page must be auth_required, got %+v", res)
	}

	// 6. Self-hosted GitLab host detected from X-Gitlab-Meta header -> hostKind="gitlab".
	res = probe("https://code.example.net/gl/app.git")
	if res.Status != "auth_required" || res.HostKind != "gitlab" {
		t.Fatalf("expected gitlab auth_required, got %+v", res)
	}

	// 7. 404 -> not_found.
	res = probe("https://git.example.org/missing/repo.git")
	if res.Status != "not_found" {
		t.Fatalf("expected not_found, got %+v", res)
	}

	// 8. SSH / SCP URL -> unsupported_ssh with canonical HTTPS alternative.
	res = probe("git@git.example.org:private/service.git")
	if res.Status != "unsupported_ssh" || res.HTTPSURL != "https://git.example.org/private/service.git" || !res.HasSavedToken {
		t.Fatalf("unexpected ssh probe: %+v", res)
	}

	// 9. Machine-free Git URL project creation (no targetId, no cwd, clone:false) works even for
	//    a generic self-hosted repo with no saved token!
	createRec := do(http.MethodPost, "/api/projects", `{"name":"plain-repo","repoUrl":"https://unconfigured.example.org/team/plain-repo.git","defaultBranch":"main","targetId":"","cwd":"","clone":false}`, aliceSession)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("machine-free git-url create failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var created protocol.Project
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created project: %v", err)
	}
	if created.TargetID != "" || created.Cwd != "" || created.RepoURL != "https://unconfigured.example.org/team/plain-repo.git" || created.DefaultBranch != "main" {
		t.Fatalf("unexpected machine-free project: %+v", created)
	}

	// 10. Invalid URL -> HTTP 400 validation_error.
	badRec := do(http.MethodPost, "/api/projects/probe-git-url", `{"repoUrl":"not a git url"}`, aliceSession)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid url: got %d %s, want 400", badRec.Code, badRec.Body.String())
	}
}

func TestProbeProjectGitURLBlocksPrivateHostByDefault(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "local"
	s := NewServer(Dependencies{Config: cfg, DB: store, KV: kv.NewMemory()})
	// Enforce real DialPolicy with NO AllowPrivateHosts (blocks loopback / RFC1918 / link-local).
	s.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{
		Store:  store,
		Policy: githost.DialPolicy{},
	}))
	router := s.Router()

	req := httptest.NewRequest(http.MethodPost, "/api/projects/probe-git-url", strings.NewReader(`{"repoUrl":"https://127.0.0.1/team/repo.git"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("blocked host probe should return 200 structured probe status, got %d %s", rec.Code, rec.Body.String())
	}
	var out ProjectGitURLProbeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// L4: Loopback (127.0.0.1) is permanently blocked — must NOT recommend TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS!
	if out.Status != "blocked_host" || out.AllowlistEligible == nil || *out.AllowlistEligible || strings.Contains(out.Message, "TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS") {
		t.Fatalf("expected permanent blocked_host without allowlist advice for loopback, got %+v", out)
	}
}
