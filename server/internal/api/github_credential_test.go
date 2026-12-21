package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// livePeer makes the coordinator report one live turn per thread (as a hot-reload peer would).
type livePeer struct {
	stubCloudPeer
	live map[string]string // thread id → live turn id
}

func (p *livePeer) ActiveTurnID(threadID string) string { return p.live[threadID] }

// prIdentityFixture: wsA (alice) with a project on acme/api (covered by alice's installation),
// a running agent turn on it, and a turn token for that turn.
type prIdentityFixture struct {
	*integrationFixture
	peer              *livePeer
	projectID, thread string
	turnID, token     string
}

func newPRIdentityFixture(t *testing.T, repoURL string) *prIdentityFixture {
	t.Helper()
	f := newIntegrationFixtureWith(t, cloudRepoGitHub)
	state, challenge, ab := f.connect(f.alice)
	f.authorize(ab, "alice-gh", state, challenge, "") // links alice's installation (acme/api, acme/web)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	pf := &prIdentityFixture{integrationFixture: f, projectID: "p-" + suffix, thread: "th-" + suffix, turnID: "tu-" + suffix}
	owner := ""
	_ = f.store.Pool().QueryRow(ctx, `SELECT id FROM users WHERE workspace_id = $1 AND role = 'owner' LIMIT 1`, f.wsA).Scan(&owner)
	mustExecAPI(t, f.store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'n') ON CONFLICT DO NOTHING`, "n-"+f.wsA, f.wsA)
	mustExecAPI(t, f.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 't', 'local') ON CONFLICT DO NOTHING`, "tg-"+f.wsA, f.wsA, "n-"+f.wsA)
	if _, err := f.store.CreateProject(ctx, protocol.Project{ID: pf.projectID, WorkspaceID: f.wsA, Name: "api", RepoURL: repoURL, TargetID: "tg-" + f.wsA}); err != nil {
		t.Fatal(err)
	}
	mustExecAPI(t, f.store, `INSERT INTO threads (id, workspace_id, project_id, target_id, created_by_user_id, branch) VALUES ($1, $2, $3, $4, $5, 'feat/agent')`,
		pf.thread, f.wsA, pf.projectID, "tg-"+f.wsA, owner)
	mustExecAPI(t, f.store, `INSERT INTO turns (id, thread_id, turn_index, user_message, harness, status, started_at) VALUES ($1, $2, 1, 'go', 'claude_code', 'running', NOW())`,
		pf.turnID, pf.thread)
	pf.peer = &livePeer{live: map[string]string{pf.thread: pf.turnID}}
	f.srv.coordinator.SetPeerProxy(pf.peer)
	tok, err := f.authSvc.IssueTurnToken(ctx, f.wsA, pf.thread, pf.turnID, "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pf.token = tok
	return pf
}

func (pf *prIdentityFixture) bearer(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+pf.token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	pf.router.ServeHTTP(rec, req)
	return rec
}

func (pf *prIdentityFixture) setIdentity(t *testing.T, v string) {
	t.Helper()
	rec := pf.do("PATCH", "/api/workspaces/"+pf.wsA, `{"prIdentity":"`+v+`"}`, pf.alice)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"prIdentity":"`+v+`"`) {
		t.Fatalf("set prIdentity %q: %d %s", v, rec.Code, rec.Body)
	}
}

// assertNoTokenLeak fails when an installation/user token appears in the body or any audit row.
func (pf *prIdentityFixture) assertNoTokenLeak(t *testing.T, body string) {
	t.Helper()
	if strings.Contains(body, "ghs_") && !strings.Contains(body, `"password":"ghs_`) {
		t.Fatalf("token outside the password field: %s", body)
	}
	pf.audits.mu.Lock()
	defer pf.audits.mu.Unlock()
	for _, e := range pf.audits.entries {
		raw, _ := json.Marshal(e)
		if strings.Contains(string(raw), "ghs_") || strings.Contains(string(raw), "ghu_") {
			t.Fatalf("token in audit row: %s", raw)
		}
	}
}

func TestGitHubCredentialMintsOnlyForTheLiveTurnsOwnRepo(t *testing.T) {
	pf := newPRIdentityFixture(t, "https://github.com/acme/api.git")

	// Auto (default) + the App covers acme/api: a write token for that repository only.
	for _, repo := range []string{"acme/api", "ACME/API.git", "https://github.com/acme/api", "github.com/Acme/Api.git"} {
		rec := pf.bearer("POST", "/api/github/credential", `{"repo":"`+repo+`"}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"username":"x-access-token"`) ||
			!strings.Contains(rec.Body.String(), `"password":"ghs_inst_`) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("mint %q: %d %s", repo, rec.Code, rec.Body)
		}
		pf.assertNoTokenLeak(t, rec.Body.String())
	}

	// Forks, siblings, nested paths and other hosts are refused (exact owner/name only).
	for _, repo := range []string{"acme/web", "alice-gh/api", "acme/api-fork", "acme/api/../web", "gitlab.com/acme/api", "", "acme"} {
		rec := pf.bearer("POST", "/api/github/credential", `{"repo":"`+repo+`"}`)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "repo_mismatch") {
			t.Fatalf("repo %q must be refused: %d %s", repo, rec.Code, rec.Body)
		}
		pf.assertNoTokenLeak(t, rec.Body.String())
	}

	// A person's session or API key never gets one (turn tokens only).
	if rec := pf.do("POST", "/api/github/credential", `{"repo":"acme/api"}`, pf.alice); rec.Code != http.StatusForbidden {
		t.Fatalf("session must be refused: %d %s", rec.Code, rec.Body)
	}

	// The turn ended (no longer the thread's live turn, or its row says completed): refused.
	pf.peer.live[pf.thread] = "tu-next"
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "turn_ended") {
		t.Fatalf("other live turn: %d %s", rec.Code, rec.Body)
	}
	pf.peer.live[pf.thread] = pf.turnID
	mustExecAPI(t, pf.store, `UPDATE turns SET status = 'completed', completed_at = NOW() WHERE id = $1`, pf.turnID)
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "turn_ended") {
		t.Fatalf("completed turn: %d %s", rec.Code, rec.Body)
	}
	mustExecAPI(t, pf.store, `UPDATE turns SET status = 'running', completed_at = NULL WHERE id = $1`, pf.turnID)

	// Device mode: nothing from the App for pushes (the runtime's own git applies).
	pf.setIdentity(t, "device")
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "device_identity") {
		t.Fatalf("device mode: %d %s", rec.Code, rec.Body)
	}
	pf.setIdentity(t, "app")
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`); rec.Code != http.StatusOK {
		t.Fatalf("app mode: %d %s", rec.Code, rec.Body)
	}
	if rec := pf.do("PATCH", "/api/workspaces/"+pf.wsA, `{"prIdentity":"bot"}`, pf.alice); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid prIdentity: %d %s", rec.Code, rec.Body)
	}
	if rec := pf.do("PATCH", "/api/workspaces/"+pf.wsA, `{"prIdentity":"device"}`, pf.bob); rec.Code != http.StatusForbidden {
		t.Fatalf("member must not change prIdentity: %d %s", rec.Code, rec.Body)
	}

	// Allowed and refused mints are audited without token material.
	pf.audits.mu.Lock()
	allowed, denied := 0, 0
	for _, e := range pf.audits.entries {
		if e.Action == "github.credential" && e.Outcome == "allowed" {
			allowed++
		}
		if e.Action == "github.credential" && e.Outcome == "denied" {
			denied++
		}
	}
	pf.audits.mu.Unlock()
	if allowed < 5 || denied < 8 {
		t.Fatalf("audit rows: allowed=%d denied=%d", allowed, denied)
	}
	pf.assertNoTokenLeak(t, "")
}

func TestGitHubCredentialRateLimitedPerTurn(t *testing.T) {
	pf := newPRIdentityFixture(t, "git@github.com:acme/api.git")
	for i := 0; i < credentialMintBurst; i++ {
		if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`); rec.Code != http.StatusOK {
			t.Fatalf("mint %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := pf.bearer("POST", "/api/github/credential", `{"repo":"acme/api"}`)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "rate_limited") || strings.Contains(rec.Body.String(), "ghs_") {
		t.Fatalf("over the burst: %d %s", rec.Code, rec.Body)
	}
	// The limiter forgets a window once it passes.
	var l credentialMintLimiter
	now := time.Now()
	for i := 0; i < credentialMintBurst; i++ {
		if !l.allow("t", now) {
			t.Fatalf("allow %d", i)
		}
	}
	if l.allow("t", now) || !l.allow("t", now.Add(credentialMintWindow+time.Second)) || !l.allow("other", now) {
		t.Fatal("limiter window")
	}
}

func TestGitHubCredentialAppRequiredButNotCovered(t *testing.T) {
	pf := newPRIdentityFixture(t, "https://github.com/elsewhere/repo.git")
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"elsewhere/repo"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "device_identity") {
		t.Fatalf("auto + not covered: %d %s", rec.Code, rec.Body)
	}
	pf.setIdentity(t, "app")
	if rec := pf.bearer("POST", "/api/github/credential", `{"repo":"elsewhere/repo"}`); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "github_app_missing") {
		t.Fatalf("app + not covered: %d %s", rec.Code, rec.Body)
	}
	// Opening the PR refuses the host gh fallback too.
	rec := pf.bearer("POST", "/api/github/pulls", `{"base":"main","title":"x"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"hostFallback":false`) {
		t.Fatalf("pull with app required: %d %s", rec.Code, rec.Body)
	}
	pf.setIdentity(t, "")
	rec = pf.bearer("POST", "/api/github/pulls", `{"base":"main","title":"x"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"hostFallback":true`) {
		t.Fatalf("pull in auto: %d %s", rec.Code, rec.Body)
	}
}

func TestPushIdentityForTurns(t *testing.T) {
	pf := newPRIdentityFixture(t, "https://github.com/acme/api.git")
	ctx := context.Background()
	th, err := pf.store.GetThread(ctx, pf.thread)
	if err != nil {
		t.Fatal(err)
	}
	tgt := protocol.ExecutionTarget{ID: "tg-" + pf.wsA, NodeID: "n-" + pf.wsA, Kind: protocol.TargetKindLocal}
	id := pf.srv.pushIdentityFor(ctx, turn.PushIdentityInput{Thread: th, Target: tgt, ActingUserID: th.CreatedByUserID})
	if !id.UseApp || id.Repo != "acme/api" || id.BotName != "ton618-env[bot]" || id.BotEmail != "4242001+ton618-env[bot]@users.noreply.github.com" {
		t.Fatalf("identity = %+v", id)
	}
	// alice linked GitHub as alice-gh (id 101): the co-author is her noreply address, never her sign-in email.
	if id.CoAuthor != "alice-gh <101+alice-gh@users.noreply.github.com>" || strings.Contains(id.CoAuthor, "@example.com") {
		t.Fatalf("co-author = %q", id.CoAuthor)
	}
	// jwt mode: a local target is not the owner's personal device, so no host fallback.
	if id.HostFallback {
		t.Fatalf("host fallback on a shared target: %+v", id)
	}
	// Unattended runs: no co-author, no host fallback.
	id = pf.srv.pushIdentityFor(ctx, turn.PushIdentityInput{Thread: th, Target: tgt, ActingUserID: th.CreatedByUserID, Unattended: true})
	if !id.UseApp || id.CoAuthor != "" || id.HostFallback {
		t.Fatalf("unattended = %+v", id)
	}
	pf.setIdentity(t, "device")
	if id := pf.srv.pushIdentityFor(ctx, turn.PushIdentityInput{Thread: th, Target: tgt}); id.UseApp {
		t.Fatalf("device mode = %+v", id)
	}
	// Identity read for agents: their own repository only, no secrets.
	pf.setIdentity(t, "")
	rec := pf.bearer("GET", "/api/github/identity?repo=acme/web", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"repo":"acme/api"`) || !strings.Contains(rec.Body.String(), `"useApp":true`) ||
		!strings.Contains(rec.Body.String(), `"login":"ton618-env[bot]"`) || strings.Contains(rec.Body.String(), "ghs_") {
		t.Fatalf("identity read: %d %s", rec.Code, rec.Body)
	}
}

func TestCanonicalGitHubRepo(t *testing.T) {
	for in, want := range map[string]string{
		"acme/api": "acme/api", "acme/api.git": "acme/api", "/acme/api/": "acme/api", "https://github.com/acme/api.git": "acme/api",
		"git@github.com:acme/api.git": "acme/api", "github.com/acme/api": "acme/api", "ssh://git@github.com/acme/api": "acme/api",
		"https://gitlab.com/acme/api": "", "acme": "", "": "", "acme/..": "", "../api": "", "acme/api\nx": "",
	} {
		if got := canonicalGitHubRepo(in); got != want {
			t.Errorf("canonicalGitHubRepo(%q) = %q, want %q", in, got, want)
		}
	}
}
