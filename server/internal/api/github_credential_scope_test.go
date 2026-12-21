package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-348 review v2 (M1, M2): the endpoint's exact permission sets for both operations, and the
// turn-token-only rule in every auth mode.

// mintBodies runs one credential call per action on a fresh live turn (fresh repository, so the
// server-side token cache never answers) and returns the access_tokens body GitHub received.
func mintBody(t *testing.T, f *isoFixture, tok, repo, action string) map[string]any {
	t.Helper()
	before := f.gh.mintCount()
	rec := f.credentialAs(map[string]string{"Authorization": "Bearer " + tok}, repo, action)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s mint on %s: %d %s", action, repo, rec.Code, rec.Body)
	}
	f.gh.mu.Lock()
	defer f.gh.mu.Unlock()
	if len(f.gh.mints) != before+1 {
		t.Fatalf("%s mint on %s: want one new access_tokens request, got %d", action, repo, len(f.gh.mints)-before)
	}
	return f.gh.mints[len(f.gh.mints)-1]
}

func assertBody(t *testing.T, name string, got, want map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Fatalf("%s access_tokens body = %s, want exactly %s", name, g, w)
	}
}

// M1: both bodies are exact positive lists against the same broad App (which also holds
// workflows, administration, actions, members and statuses:write). The write body keeps the
// repository-scoped issues:write PR work needs; the read body (fetch, and every side-thread
// request) is read-only and bounded to what a git read touches: no administration, actions or
// members even at read level.
func TestCredentialMintBodiesAreExactForReadAndWrite(t *testing.T) {
	f := newIsoFixture(t)
	_, _, tok := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	assertBody(t, "write", mintBody(t, f, tok, "acme/api", "write"), map[string]any{
		"repositories": []any{"api"},
		"permissions": map[string]any{
			"contents": "write", "pull_requests": "write", "issues": "write",
			"metadata": "read", "checks": "read", "statuses": "read",
		},
	})
	wantRead := map[string]any{
		"repositories": []any{"api"},
		"permissions": map[string]any{
			"metadata": "read", "contents": "read", "pull_requests": "read",
			"issues": "read", "checks": "read", "statuses": "read",
		},
	}
	assertBody(t, "read", mintBody(t, f, tok, "acme/api", "read"), wantRead)

	// A side thread's request is a read whatever it asks for (it may never push).
	web := f.project(f.wsA, "https://github.com/acme/web.git")
	parent, _, _ := f.liveThread(f.wsA, web, f.alice, nil)
	_, _, sideTok := f.liveThread(f.wsA, web, f.alice, func(th *protocol.Thread) { th.ParentThreadID = parent })
	sideWant := map[string]any{"repositories": []any{"web"}, "permissions": wantRead["permissions"]}
	assertBody(t, "side thread read", mintBody(t, f, sideTok, "acme/web", "read"), sideWant)
	if rec := f.credentialAs(map[string]string{"Authorization": "Bearer " + sideTok}, "acme/web", "write"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read_only") {
		t.Fatalf("side thread write: %d %s", rec.Code, rec.Body)
	}
}

// M2: local mode has no exception. The owner's local secret (bearer, cookie) and a trusted
// loopback caller are the local owner, never an agent turn: even with an acting-thread header
// naming a thread whose turn is live, they get 403 and nothing is minted. The live turn's own
// turn token (what a local launch hands its CLI) still works, and API keys and sessions are
// refused in jwt mode too (TestIsolationCredentialRefusedOutsideTheLiveTurn covers sessions).
func TestCredentialRefusesLocalOwnerEvenWithALiveTurn(t *testing.T) {
	f := newIsoFixtureMode(t, "local")
	thread, _, tok := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	for name, headers := range map[string]map[string]string{
		"local secret bearer + acting thread": {"Authorization": "Bearer " + f.localSecret, ActingThreadHeader: thread},
		"local secret bearer":                 {"Authorization": "Bearer " + f.localSecret},
		"local secret cookie + acting thread": {"Cookie": "ton618_ls=" + f.localSecret, ActingThreadHeader: thread, "Origin": "http://127.0.0.1:8618"},
		"no credential + acting thread":       {ActingThreadHeader: thread},
	} {
		before := f.gh.mintCount()
		rec := f.credentialAs(headers, "acme/api", "")
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: want 403/401, got %d %s", name, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "password") || f.gh.mintCount() != before {
			t.Fatalf("%s handed out a token", name)
		}
	}
	if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusOK {
		t.Fatalf("the live turn's own token (control): %d %s", rec.Code, rec.Body)
	}

	// jwt: an owner's API key with every scope is refused too.
	j := newIsoFixture(t)
	_, _, _ = j.liveThread(j.wsA, j.project(j.wsA, "https://github.com/acme/api.git"), j.alice, nil)
	owner := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: j.wsA, UserID: j.alice, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	key, err := j.authSvc.CreateAPIKey(j.ctx, owner, auth.CreateAPIKeyInput{Name: "iso", Kind: "user", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	if rec := j.credential(key.Secret, "acme/api"); rec.Code != http.StatusForbidden || j.gh.mintCount() != 0 {
		t.Fatalf("API key: %d %s (mints %d)", rec.Code, rec.Body, j.gh.mintCount())
	}
}

// M2, the launch side: a local launch (whose CLI otherwise uses the owner's local secret) hands
// the App helper a turn token of its own, scoped to that thread and turn, and revokes it when
// the turn ends. Only that token reaches the env; the local secret never does.
func TestLocalLaunchGivesTheHelperAScopedTurnToken(t *testing.T) {
	f := newIsoFixtureMode(t, "local")
	t.Setenv("HOME", t.TempDir())
	currentTonOnPath(t)
	req := f.launchCapture(t, f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), t.TempDir())
	helper := req.ExtraEnv[turn.GitCredentialTokenEnv]
	if !strings.HasPrefix(helper, auth.TurnTokenPrefix) || !strings.Contains(req.ExtraEnv["GIT_CONFIG_PARAMETERS"], "!ton git-credential") {
		t.Fatalf("local launch: helper token %q, env %+v", helper, req.ExtraEnv)
	}
	for k, v := range req.ExtraEnv {
		if strings.Contains(v, f.localSecret) {
			t.Fatalf("launch env %s carries the local owner secret", k)
		}
	}
	p, err := f.authSvc.ResolveToken(f.ctx, helper)
	if err != nil || p.Kind != auth.PrincipalTurn || p.ThreadID != f.lastThread || p.TurnID != req.TurnID || p.WorkspaceID != f.wsA {
		t.Fatalf("helper token resolves to %+v (%v), want the launched turn %s/%s", p, err, f.lastThread, req.TurnID)
	}
	if err := f.lastCoord.WaitThreadIdle(f.ctx, f.lastThread); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := f.authSvc.ResolveToken(f.ctx, helper); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper's turn token still resolves after the turn ended")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
