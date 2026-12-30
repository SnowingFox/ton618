package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func TestRequiredAccess(t *testing.T) {
	for _, tc := range []struct {
		method, path string
		want         Access
	}{
		{"GET", "/api/admin/overview", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/admin/billing/topup", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/admin/billing/plan", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/billing/checkout/credits", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/billing/checkout/plan", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"PATCH", "/api/billing/caps", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"PUT", "/api/billing/caps/members/u", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"GET", "/api/billing/caps", Access{Scope: auth.ScopeRead}},
		{"POST", "/api/grants", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"DELETE", "/api/grants/g1", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/permissions/connectors/github/discover", Access{Scope: auth.ScopeAdmin, Admin: true}},
		{"POST", "/api/grants/check", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/grants", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/billing/account", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/threads", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/auth/whoami", Access{}},
		{"POST", "/api/api-keys", Access{}},
		{"DELETE", "/api/api-keys/k1", Access{}},
		{"GET", "/api/workspaces", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/workspaces/w1/members", Access{Scope: auth.ScopeRead}},
		{"POST", "/api/workspaces", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/workspaces/switch", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/invitations/i1/accept", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/auth/cli/approve", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/auth/onboarding/complete", Access{Scope: auth.ScopeAll}},
		{"PATCH", "/api/workspaces/w1", Access{Scope: auth.ScopeAdmin}},
		{"DELETE", "/api/workspaces/w1/members/u1", Access{Scope: auth.ScopeAdmin}},
		{"POST", "/api/workspaces/w1/invitations", Access{Scope: auth.ScopeAdmin}},
		{"POST", "/api/threads", Access{Scope: auth.ScopeThreads}},
		{"POST", "/api/threads/t1/turns", Access{Scope: auth.ScopeThreads}},
		{"PATCH", "/api/captains/c1", Access{Scope: auth.ScopeThreads}},
		{"DELETE", "/api/bots/b1", Access{Scope: auth.ScopeThreads}},
		{"PUT", "/api/bots/b1/file", Access{Scope: auth.ScopeThreads}},
		{"GET", "/api/issues", Access{Scope: auth.ScopeRead}},
		{"POST", "/api/issues", Access{Scope: auth.ScopeThreads}},
		{"PATCH", "/api/issues/TON-1", Access{Scope: auth.ScopeThreads}},
		{"DELETE", "/api/issues/TON-1", Access{Scope: auth.ScopeThreads}},
		{"POST", "/api/issues/TON-1/comments", Access{Scope: auth.ScopeThreads}},
		{"GET", "/api/drive/b1/summary", Access{Scope: auth.ScopeRead}},
		{"GET", "/api/drive/b1/files/renders/home.png", Access{Scope: auth.ScopeRead}},
		{"POST", "/api/drive/b1/upload", Access{Scope: auth.ScopeThreads}},
		{"PUT", "/api/drive/b1/files/renders/home.png", Access{Scope: auth.ScopeThreads}},
		{"DELETE", "/api/drive/b1/files/renders/home.png", Access{Scope: auth.ScopeThreads}},
		{"POST", "/api/issuesx", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/machines", Access{Scope: auth.ScopeMachines}},
		{"POST", "/api/machines/m1/wake", Access{Scope: auth.ScopeMachines}},
		{"PATCH", "/api/devices/d1", Access{Scope: auth.ScopeMachines}},
		{"PUT", "/api/projects/p1/environment", Access{Scope: auth.ScopeMachines}},
		{"POST", "/api/environments/e1/prebuilds", Access{Scope: auth.ScopeMachines}},
		{"POST", "/api/projects", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/projects/scoped", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/providers", Access{Scope: auth.ScopeAll}},
		{"PATCH", "/api/preferences", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/targets/x/probe", Access{Scope: auth.ScopeAll}},
		{"POST", "/api/threadsx", Access{Scope: auth.ScopeAll}},
	} {
		if got := RequiredAccess(tc.method, tc.path); got != tc.want {
			t.Fatalf("%s %s: got %+v want %+v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestTurnTokenMayCall(t *testing.T) {
	// The token's thread is th-own on target tg1 (machine m1); th-crew is its crew.
	sc := TurnScope{
		ThreadID:    "th-own",
		Target:      func() string { return "tg1" },
		Machine:     func() string { return "m1" },
		Controls:    func(id string) bool { return id == "th-crew" },
		Teammate:    func(id string) bool { return id == "th-captain" || id == "th-sibling" },
		DriveAccess: func(id string) bool { return id == "th-captain" },
	}
	noMachine := sc
	noMachine.Machine = func() string { return "" }
	capSc := sc
	capSc.Captain = func() bool { return true }
	for _, tc := range []struct {
		method, path string
		sc           TurnScope
		want         bool
	}{
		// Reads the briefs advertise.
		{"GET", "/api/threads", sc, true},
		{"GET", "/api/threads/th-other", sc, true},
		{"GET", "/api/threads/th-other/git", sc, true},
		{"GET", "/api/fleet/summary", sc, true},
		{"GET", "/api/nodes", sc, true},
		{"GET", "/api/targets", sc, true},
		{"GET", "/api/projects", sc, true},
		{"GET", "/api/projects/p1", sc, true},
		{"GET", "/api/projects/p1/environment", sc, true},
		{"GET", "/api/environments/e1/versions", sc, true},
		{"GET", "/api/environments/e1/prebuilds", sc, true},
		{"GET", "/api/prebuilds/pb1", sc, true},
		{"GET", "/api/machines", sc, true},
		// TON-203 Cloud: reads only (handlers pin the token's own thread); never actions or admin.
		{"GET", "/api/cloud", sc, true},
		{"GET", "/api/cloud/sandboxes", sc, true},
		{"GET", "/api/cloud/sandboxes/sbx_1", sc, true},
		{"GET", "/api/cloud/sandboxes/sbx_1/events", sc, true},
		{"GET", "/api/cloud/sandboxes/sbx_1/metrics", sc, false},
		{"GET", "/api/cloud/sandboxes/sbx_1/logs", sc, false},
		{"POST", "/api/cloud/sandboxes/sbx_1/kill", sc, false},
		{"POST", "/api/cloud/sandboxes/sbx_1/pause", sc, false},
		{"POST", "/api/cloud/sandboxes/sbx_1/resume", sc, false},
		{"POST", "/api/cloud/sandboxes/sbx_1/timeout", sc, false},
		{"GET", "/api/projects/p1/cloud-snapshots", sc, true},
		{"GET", "/api/projects/p1/cloud-snapshots/cs1/log", sc, true},
		{"POST", "/api/projects/p1/cloud-snapshots/rebuild", sc, false},
		{"GET", "/api/admin/cloud", sc, false},
		{"POST", "/api/admin/cloud/services", sc, false},
		{"GET", "/api/admin/cloud/sandboxes", sc, false},
		{"GET", "/api/threads/th-own/sandbox", sc, true},
		{"GET", "/api/machines/config", sc, true},
		{"GET", "/api/machines/m2", sc, true},
		{"GET", "/api/machines/m2/events", sc, true},
		{"GET", "/api/billing/account", sc, true},
		{"GET", "/api/billing/usage", sc, true},
		{"GET", "/api/models", sc, true},
		{"GET", "/api/usage", sc, true},
		{"GET", "/api/jobs", sc, true},
		{"GET", "/api/auth/whoami", sc, true},
		{"GET", "/api/captains/c1/crew", sc, true},
		{"GET", "/api/captains/c1/prs", sc, true},
		{"GET", "/api/issues", sc, true},
		{"GET", "/api/issues/TON-4", sc, true},
		{"GET", "/api/projects/p1/prs", sc, true},
		{"GET", "/api/projects/p1/github-issues", sc, true},
		// `ton prs create|land|restack` (handler pins the request to the token's own thread).
		{"POST", "/api/github/pulls", sc, true},
		{"POST", "/api/github/pulls/4/merge", sc, true},
		{"PATCH", "/api/github/pulls/4", sc, true},
		{"DELETE", "/api/github/pulls/4", sc, false},
		// `ton prs diff` (the handler checks the repository).
		{"GET", "/api/git-hosts/pulls/4", sc, true},
		{"GET", "/api/git-hosts/pulls", sc, false},
		{"GET", "/api/git-hosts/pulls/4/merge", sc, false},
		{"GET", "/api/git-hosts/tokens", sc, false},
		{"GET", "/api/threads/th-other/prs", sc, true},
		{"GET", "/api/bots/b1/prs", sc, true},
		{"GET", "/api/bots/b1/files", sc, true},
		{"GET", "/api/bots/b1/file", sc, true},
		// Issues mutations: POST/PATCH allowed, DELETE refused.
		{"POST", "/api/issues", sc, true},
		{"POST", "/api/issues/import-github", sc, true},
		{"PATCH", "/api/issues/TON-4", sc, true},
		{"POST", "/api/issues/TON-4/links", sc, true},
		{"POST", "/api/issues/TON-4/comments", sc, true},
		{"DELETE", "/api/issues/TON-4", sc, false},
		{"DELETE", "/api/issues/TON-4/links/l1", sc, false},
		// Bot files: PUT own/controlled bot allowed, other bots and DELETE bot refused.
		{"PUT", "/api/bots/th-own/file", sc, true},
		{"PUT", "/api/bots/th-crew/file", sc, true},
		{"PUT", "/api/bots/th-other/file", sc, false},
		{"DELETE", "/api/bots/th-own", sc, false},
		// Reads that stay closed.
		{"GET", "/api/providers", sc, false},
		{"GET", "/api/mcp-servers", sc, false},
		{"GET", "/api/bootstrap", sc, false},
		{"GET", "/api/projects/p1/file", sc, false},
		{"GET", "/api/api-keys", sc, false},
		{"GET", "/api/admin/overview", sc, false},
		{"GET", "/api/billing/ledger", sc, false},
		{"GET", "/api/devices", sc, false},
		{"GET", "/api/grants", sc, false},
		{"GET", "/api/preferences", sc, false},
		// Threads: create (handler pins target and mode), drive own thread and crew only.
		{"POST", "/api/threads", sc, true},
		{"POST", "/api/threads/th-own/turns", sc, true},
		{"POST", "/api/threads/th-own/steer", sc, true},
		{"POST", "/api/threads/th-own/cancel", sc, true},
		{"DELETE", "/api/threads/th-own/steers/s1", sc, true},
		{"POST", "/api/threads/th-own/worktree", sc, true},
		{"POST", "/api/threads/th-own/tasks/t1/stop", sc, true},
		{"POST", "/api/threads/th-crew/turns", sc, true},
		{"POST", "/api/threads/th-crew/cancel", sc, true},
		{"POST", "/api/threads/th-other/turns", sc, false},
		{"POST", "/api/threads/th-other/steer", sc, false},
		{"POST", "/api/threads/th-other/cancel", sc, false},
		{"POST", "/api/threads/th-other/worktree", sc, false},
		{"POST", "/api/threads/th-own/turns/tu1/edit", sc, false},
		{"POST", "/api/threads/th-own/turns/tu1/retry", sc, false},
		{"POST", "/api/threads/th-own/turns/tu1/rewind", sc, false},
		{"POST", "/api/threads/th-own/compact", sc, false},
		// Captain emoji reactions (TON-317): captain's own thread only; never crew or other threads.
		{"PUT", "/api/threads/th-own/turns/tu1/reactions", capSc, true},
		{"PUT", "/api/threads/th-crew/turns/tu1/reactions", capSc, false},
		{"PUT", "/api/threads/th-other/turns/tu1/reactions", capSc, false},
		{"PUT", "/api/threads/th-own/turns/tu1/reactions", sc, false},
		{"PUT", "/api/threads/th-captain/turns/tu1/reactions", sc, false},
		// A captain marks its own running turn for its owner (TON-357). Crew never does.
		{"POST", "/api/threads/th-own/for-owner", capSc, true},
		{"POST", "/api/threads/th-crew/for-owner", capSc, false},
		{"POST", "/api/threads/th-other/for-owner", capSc, false},
		{"POST", "/api/threads/th-own/for-owner", sc, false},
		{"POST", "/api/threads/th-captain/for-owner", sc, false},
		// Thread messages (`ton threads tell`): crew, captain and fellow crew; not itself or others.
		{"POST", "/api/threads/th-crew/messages", sc, true},
		{"POST", "/api/threads/th-captain/messages", sc, true},
		{"POST", "/api/threads/th-sibling/messages", sc, true},
		{"POST", "/api/threads/th-own/messages", sc, false},
		{"POST", "/api/threads/th-other/messages", sc, false},
		{"POST", "/api/threads/th-captain/turns", sc, false},
		// A human decides approvals, plans and questions, on every thread.
		{"POST", "/api/threads/th-own/approvals/a1/decide", sc, false},
		{"POST", "/api/threads/th-crew/approvals/a1/decide", sc, false},
		{"POST", "/api/threads/th-own/plans/p1/decide", sc, false},
		{"POST", "/api/threads/th-own/questions/q1/answer", sc, false},
		{"PATCH", "/api/threads/th-own", sc, false},
		{"PATCH", "/api/threads/th-crew", sc, false},
		{"DELETE", "/api/threads/th-own", sc, false},
		{"POST", "/api/captains/c1/crew", sc, false},
		{"DELETE", "/api/captains/c1/crew/th-x", sc, false},
		// Target routes: own target only.
		{"GET", "/api/targets/tg1/worktrees", sc, true},
		{"POST", "/api/targets/tg1/worktrees", sc, true},
		{"GET", "/api/targets/tg1/head", sc, true},
		{"GET", "/api/targets/tg2/worktrees", sc, false},
		{"POST", "/api/targets/tg1/probe", sc, false},
		{"PATCH", "/api/targets/tg1", sc, false},
		{"POST", "/api/targets", sc, false},
		// Machines: keep its own machine awake, nothing else.
		{"POST", "/api/machines/m1/keep-awake", sc, true},
		{"POST", "/api/machines/m2/keep-awake", sc, false},
		{"POST", "/api/machines/m1/keep-awake", noMachine, false},
		{"DELETE", "/api/machines/m1/keep-awake", sc, false},
		{"POST", "/api/machines/m1/wake", sc, false},
		{"POST", "/api/machines/m1/sleep", sc, false},
		{"POST", "/api/machines/m1/checkpoint", sc, false},
		{"PATCH", "/api/machines/m1", sc, false},
		{"DELETE", "/api/machines/m1", sc, false},
		{"POST", "/api/machines", sc, false},
		// Captain Drive (TON-222): read workspace drives, write only own captain's Drive.
		{"GET", "/api/drive/th-captain/summary", sc, true},
		{"GET", "/api/drive/th-captain/files/renders/a.png", sc, true},
		{"POST", "/api/drive/th-captain/upload", sc, true},
		{"PUT", "/api/drive/th-own/files/renders/a.png", sc, true},
		{"DELETE", "/api/drive/th-captain/files/renders/a.png", sc, true},
		{"POST", "/api/drive/th-other/upload", sc, false},
		{"DELETE", "/api/drive/th-other/files/a.png", sc, false},
		// Captain & Workstream Memory (TON-245): read own/accessible captain, write own captain only.
		{"GET", "/api/captains/th-captain/memory", sc, true},
		{"GET", "/api/captains/th-captain/memory/mem-1", sc, true},
		{"POST", "/api/captains/th-captain/memory", sc, true},
		{"PATCH", "/api/captains/th-captain/memory/mem-1", sc, true},
		{"DELETE", "/api/captains/th-captain/memory/mem-1", sc, true},
		{"POST", "/api/captains/th-other/memory", sc, false},
		{"DELETE", "/api/captains/th-other/memory/mem-1", sc, false},
		// Configuration, credentials, billing, devices, environments: never.
		{"POST", "/api/api-keys", sc, false},
		{"DELETE", "/api/api-keys/k1", sc, false},
		{"POST", "/api/admin/billing/topup", sc, false},
		{"POST", "/api/admin/billing/plan", sc, false},
		{"POST", "/api/billing/checkout/credits", sc, false},
		{"POST", "/api/billing/checkout/plan", sc, false},
		{"POST", "/api/grants", sc, false},
		{"POST", "/api/grants/check", sc, false},
		{"POST", "/api/devices/pairings/p1/approve", sc, false},
		{"DELETE", "/api/devices/n1", sc, false},
		{"PUT", "/api/projects/p1/environment", sc, false},
		{"POST", "/api/environments/e1/prebuilds", sc, false},
		{"POST", "/api/projects", sc, false},
		{"POST", "/api/projects/scoped", sc, false},
		{"PATCH", "/api/preferences", sc, false},
		{"POST", "/api/providers", sc, false},
		{"POST", "/api/admin/anything", sc, false},
		// No database: only the own thread id is known.
		{"POST", "/api/threads/th-own/turns", TurnScope{ThreadID: "th-own"}, true},
		{"GET", "/api/targets/tg1/worktrees", TurnScope{ThreadID: "th-own"}, false},
	} {
		if got := TurnTokenMayCall(tc.method, tc.path, tc.sc); got != tc.want {
			t.Errorf("%s %s: got %v want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

// fakeResolver is an auth.Authenticator with fixed tokens; tokenless callers are the local
// owner only from loopback (like auth.Service in local mode).
type fakeResolver struct {
	auth.NoopAuthenticator
	tokens map[string]auth.Principal
}

func (f fakeResolver) Resolve(r *http.Request) (auth.Principal, error) {
	if tok := auth.BearerToken(r); tok != "" {
		return f.ResolveToken(r.Context(), tok)
	}
	if auth.IsLoopback(r) {
		return auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, Role: auth.RoleOwner}, nil
	}
	return auth.Principal{Kind: auth.PrincipalAnonymous}, nil
}

func (f fakeResolver) ResolveToken(_ context.Context, tok string) (auth.Principal, error) {
	if p, ok := f.tokens[tok]; ok {
		return p, nil
	}
	return auth.Principal{}, auth.ErrInvalidToken
}

type auditRecorder struct {
	telemetry.NoopSink
	mu     sync.Mutex
	audits []telemetry.AuditEntry
}

func (a *auditRecorder) Audit(e telemetry.AuditEntry) {
	a.mu.Lock()
	a.audits = append(a.audits, e)
	a.mu.Unlock()
}
func (a *auditRecorder) actions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []string{}
	for _, e := range a.audits {
		out = append(out, e.Action+":"+e.Outcome)
	}
	return out
}

func TestAuthMiddlewareEnforcement(t *testing.T) {
	ws := db.DefaultWorkspaceID
	tokens := map[string]auth.Principal{
		"ton_sk_read":    {Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: "u1", Role: auth.RoleMember, APIKeyID: "k-read", Scopes: []auth.Scope{auth.ScopeRead}, RateLimitRPM: 100},
		"ton_sk_threads": {Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: "u1", Role: auth.RoleMember, APIKeyID: "k-thr", Scopes: []auth.Scope{auth.ScopeThreads}, RateLimitRPM: 100},
		"ton_sk_all_mem": {Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: "u1", Role: auth.RoleMember, APIKeyID: "k-all", Scopes: []auth.Scope{auth.ScopeAll}, RateLimitRPM: 100},
		"ton_sk_admin":   {Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: "u2", Role: auth.RoleAdmin, APIKeyID: "k-adm", Scopes: []auth.Scope{auth.ScopeAll}, RateLimitRPM: 100},
		"ton_sk_slow":    {Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: "u1", Role: auth.RoleMember, APIKeyID: "k-slow", Scopes: []auth.Scope{auth.ScopeRead}, RateLimitRPM: 2},
		"ton_tt_turn":    {Kind: auth.PrincipalTurn, WorkspaceID: ws, ThreadID: "th-x", TurnID: "tu-x", RouteID: "official"},
		"ton_nt_node":    {Kind: auth.PrincipalNode, WorkspaceID: ws, NodeID: "machine-m1"},
	}
	sink := &auditRecorder{}
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, Auth: fakeResolver{tokens: tokens}, KV: kv.NewMemory(), Telemetry: sink})
	h := srv.Router()

	call := func(method, path, token, remote string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.RemoteAddr = remote
		req.Host = "127.0.0.1:8618"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const remote, local = "192.168.5.2:5000", "127.0.0.1:5000"

	for _, tc := range []struct {
		name, method, path, token, remote string
		headers                           map[string]string
		want                              int
	}{
		// Health and pairing are public; everything else needs a principal off loopback.
		{"health public", "GET", "/api/health", "", remote, nil, 200},
		{"anonymous remote", "GET", "/api/auth/whoami", "", remote, nil, 401},
		{"xff cannot fake loopback", "GET", "/api/auth/whoami", "", remote, map[string]string{"X-Forwarded-For": "127.0.0.1", "X-Real-IP": "127.0.0.1"}, 401},
		{"loopback local owner", "GET", "/api/auth/whoami", "", local, nil, 200},
		{"bad token on loopback", "GET", "/api/auth/whoami", "ton_sk_nope", local, nil, 401},
		// Scopes.
		{"read key reads", "GET", "/api/auth/whoami", "ton_sk_read", remote, nil, 200},
		{"read key cannot write threads", "POST", "/api/threads", "ton_sk_read", remote, nil, 403},
		{"read key cannot write projects", "POST", "/api/projects", "ton_sk_read", remote, nil, 403},
		{"threads key cannot read", "GET", "/api/fleet/summary", "ton_sk_threads", remote, nil, 403},
		{"threads key cannot create machines", "POST", "/api/machines", "ton_sk_threads", remote, nil, 403},
		// Roles.
		{"member full key cannot admin", "GET", "/api/admin/overview", "ton_sk_all_mem", remote, nil, 403},
		{"member full key cannot top up", "POST", "/api/admin/billing/topup", "ton_sk_all_mem", remote, nil, 403},
		{"member full key cannot check out", "POST", "/api/billing/checkout/credits", "ton_sk_all_mem", remote, nil, 403},
		{"member full key cannot grant", "POST", "/api/grants", "ton_sk_all_mem", remote, nil, 403},
		{"turn token cannot admin", "GET", "/api/admin/overview", "ton_tt_turn", remote, nil, 403},
		{"turn token cannot read providers", "GET", "/api/providers", "ton_tt_turn", remote, nil, 403},
		{"turn token cannot mint keys", "POST", "/api/api-keys", "ton_tt_turn", remote, nil, 403},
		{"turn token whoami", "GET", "/api/auth/whoami", "ton_tt_turn", remote, nil, 200},
		{"node token refused", "GET", "/api/auth/whoami", "ton_nt_node", remote, nil, 403},
	} {
		if rec := call(tc.method, tc.path, tc.token, tc.remote, tc.headers); rec.Code != tc.want {
			t.Fatalf("%s: %d want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}

	// whoami reflects the principal.
	var who WhoAmI
	rec := call("GET", "/api/auth/whoami", "ton_tt_turn", remote, nil)
	if json.Unmarshal(rec.Body.Bytes(), &who) != nil || who.Kind != auth.PrincipalTurn || who.ThreadID != "th-x" || who.TurnID != "tu-x" {
		t.Fatalf("turn whoami %s", rec.Body)
	}
	rec = call("GET", "/api/auth/whoami", "", local, nil)
	if json.Unmarshal(rec.Body.Bytes(), &who) != nil || who.Kind != auth.PrincipalLocalOwner || who.Role != auth.RoleOwner || who.WorkspaceID != ws {
		t.Fatalf("local whoami %s", rec.Body)
	}

	// Rate limit per key.
	for i := 0; i < 2; i++ {
		if rec := call("GET", "/api/auth/whoami", "ton_sk_slow", remote, nil); rec.Code != 200 {
			t.Fatalf("slow %d: %d", i, rec.Code)
		}
	}
	rec = call("GET", "/api/auth/whoami", "ton_sk_slow", remote, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"_tag":"ton618/RateLimited"`) || !strings.Contains(rec.Body.String(), "retryAfterSeconds") {
		t.Fatalf("rate limit: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}

	// Refusals are audited.
	found := false
	for _, a := range sink.actions() {
		found = found || a == "auth.denied:denied"
	}
	if !found {
		t.Fatalf("no auth.denied audit: %v", sink.actions())
	}

	// A principal already in the context (tests, outer middleware) is kept.
	req := httptest.NewRequest("GET", "/api/auth/whoami", nil)
	req.RemoteAddr = remote
	req = req.WithContext(auth.WithPrincipal(req.Context(), tokens["ton_sk_admin"]))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"apiKeyId":"k-adm"`) {
		t.Fatalf("context principal: %d %s", rec.Code, rec.Body)
	}
}

func TestAPIKeysEndpoints(t *testing.T) {
	store := openAPITestDB(t)
	sink := &auditRecorder{}
	svc := auth.NewService(store, kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Auth: svc, KV: kv.NewMemory(), Telemetry: sink})
	h := srv.Router()
	call := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:1"
		req.Host = "127.0.0.1:8618"
		if token != "" {
			req.RemoteAddr = "192.168.5.2:1"
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	name := "w4-test-" + uuid.NewString()[:6]
	rec := call("POST", "/api/api-keys", "", `{"name":"`+name+`","scopes":["read","threads"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created auth.CreatedAPIKey
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Secret == "" || created.Key.Prefix != created.Secret[:13] {
		t.Fatalf("created %s", rec.Body)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM api_keys WHERE id = $1`, created.Key.ID)
	})

	// The secret never appears in the list.
	rec = call("GET", "/api/api-keys", "", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), created.Secret) || !strings.Contains(rec.Body.String(), created.Key.ID) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	// The key works off loopback, with its scopes and the owner's role.
	rec = call("GET", "/api/auth/whoami", created.Secret, "")
	var who WhoAmI
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &who) != nil || who.Kind != auth.PrincipalUser || who.APIKeyID != created.Key.ID || who.Role != auth.RoleOwner {
		t.Fatalf("whoami with key: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/projects", created.Secret, `{}`); rec.Code != http.StatusForbidden {
		t.Fatalf("scoped key wrote projects: %d", rec.Code)
	}
	// A key cannot mint broader keys.
	if rec := call("POST", "/api/api-keys", created.Secret, `{"name":"x","scopes":["machines"]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("escalation: %d %s", rec.Code, rec.Body)
	}
	if rec := call("POST", "/api/api-keys", "", `{"name":"x","scopes":["root"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad scope: %d", rec.Code)
	}
	// Revoke → 204, then the key is refused.
	if rec := call("DELETE", "/api/api-keys/"+created.Key.ID, "", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/api/auth/whoami", created.Secret, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key: %d", rec.Code)
	}
	if rec := call("DELETE", "/api/api-keys/"+uuid.NewString(), "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown key: %d", rec.Code)
	}
	acts := strings.Join(sink.actions(), ",")
	for _, want := range []string{"api_key.create:allowed", "api_key.create:denied", "api_key.revoke:allowed", "auth.denied:denied"} {
		if !strings.Contains(acts, want) {
			t.Fatalf("missing audit %s in %s", want, acts)
		}
	}
}

func TestTurnTokenOwnTargetRoutes(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "w4 own target", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	tokens := map[string]auth.Principal{"ton_tt_t": {Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, ThreadID: th.ID, TurnID: "tu"}}
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Auth: fakeResolver{tokens: tokens}})
	h := srv.Router()
	for path, want := range map[string]int{
		"/api/targets/" + db.DefaultLocalTargetID + "/skills": 0, // allowed (any non-403 status)
		"/api/targets/other-target/skills":                    http.StatusForbidden,
	} {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "192.168.5.2:1"
		req.Header.Set("Authorization", "Bearer ton_tt_t")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if (want == 0 && rec.Code == http.StatusForbidden) || (want != 0 && rec.Code != want) {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
