package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// publicAPIPaths need no principal: health checks and the unauthenticated half of device
// pairing (a daemon that has no token yet).
var publicAPIPaths = map[string]bool{
	"/api/health":             true,
	"/api/devices/pair/start": true,
	"/api/devices/pair/poll":  true,
	// W14: GitHub sign-in (the handlers check state/PKCE; logout only clears a cookie).
	"/api/auth/github/login": true, "/api/auth/github/callback": true, "/api/auth/logout": true, "/api/auth/providers": true,
}

// authMiddleware resolves the caller of every /api request and enforces who may call what:
//   - no token: the local owner for local callers in local auth mode (auth.Service.TrustedPeer:
//     loopback peer with a localhost/loopback Host, or a trusted network; never on the machine
//     listener), otherwise 401;
//   - a bad, revoked or expired token: 401 (never downgraded to the local owner);
//   - admin routes need Principal.IsAdmin; API keys need the scope of the route's group;
//   - turn tokens (`ton` CLI inside a machine) may read and drive threads of their workspace;
//   - API keys are rate limited per key (429 ton618/RateLimited).
//
// A principal already in the request context (tests, an outer middleware) is kept.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || publicAPIPaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		p, ok := auth.FromContext(r.Context()), true
		if p.Kind == auth.PrincipalAnonymous {
			var err error
			p, err = s.auth.Resolve(r)
			if err != nil {
				status, code, msg := http.StatusUnauthorized, "unauthorized", err.Error()
				if !errors.Is(err, auth.ErrUnauthorized) {
					status, code, msg = http.StatusServiceUnavailable, "auth_unavailable", "could not verify the token"
				}
				s.auditDenied(r, p, msg)
				writeError(w, status, code, msg)
				return
			}
		}
		p = untrustedListenerPrincipal(r, p)
		if p.Kind == auth.PrincipalAnonymous {
			s.auditDenied(r, p, "no credentials")
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required: send Authorization: Bearer <API key>")
			return
		}
		if p, ok = s.authorizeAPI(w, r, p); !ok {
			return
		}
		if allowed, retry := s.rateLimiter.Allow(r.Context(), p); !allowed {
			auth.WriteRateLimited(w, retry)
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

// authorizeAPI applies role and scope rules; it writes 403 and returns false on refusal.
func (s *Server) authorizeAPI(w http.ResponseWriter, r *http.Request, p auth.Principal) (auth.Principal, bool) {
	need := RequiredAccess(r.Method, r.URL.Path)
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return p, true
	case auth.PrincipalTurn:
		if TurnTokenMayCall(r.Method, r.URL.Path, s.turnThreadTarget(r, p)) {
			return p, true
		}
		s.auditDenied(r, p, "turn token outside its API allowlist")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens may only read the workspace and drive threads")
		return p, false
	case auth.PrincipalNode:
		// Daemons talk over /ws/nodes; their tokens open no REST routes.
		s.auditDenied(r, p, "node token on /api")
		writeError(w, http.StatusForbidden, "forbidden", "node tokens cannot call the REST API")
		return p, false
	case auth.PrincipalUser:
		if need.Admin && !p.IsAdmin() {
			s.auditDenied(r, p, "admin required")
			writeError(w, http.StatusForbidden, "forbidden", "admin access required (an owner/admin key with the admin scope)")
			return p, false
		}
		if need.Scope != "" && !p.HasScope(need.Scope) {
			s.auditDenied(r, p, "missing scope "+string(need.Scope))
			writeError(w, http.StatusForbidden, "insufficient_scope", "this API key lacks the "+string(need.Scope)+" scope")
			return p, false
		}
		return p, true
	}
	writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
	return p, false
}

// turnThreadTarget is the execution target of a turn token's thread ("" when unknown).
func (s *Server) turnThreadTarget(r *http.Request, p auth.Principal) string {
	if s.db == nil || p.ThreadID == "" || !strings.HasPrefix(r.URL.Path, "/api/targets/") {
		return ""
	}
	th, err := s.db.GetThread(r.Context(), p.ThreadID)
	if err != nil || (p.WorkspaceID != "" && th.WorkspaceID != p.WorkspaceID) {
		return ""
	}
	return th.TargetID
}

// Access is what a route requires of an API key. An empty Scope admits every key.
type Access struct {
	Scope auth.Scope
	Admin bool // Principal.IsAdmin (owner/admin role and the admin scope)
}

// RequiredAccess maps an /api route to the scope an API key needs:
//   - admin: /admin/*, billing top-up/plan, grant writes, connector discovery (and the
//     admin flag);
//   - whoami and api-keys: every key (a key manages its own keys, minting only its scopes);
//   - threads/captains/fleet writes and turn control: threads;
//   - machines, devices, environments, prebuilds writes: machines;
//   - every other GET: read; every other write: "*" (projects, targets, providers, MCP,
//     preferences — workspace configuration only full-access keys may change).
func RequiredAccess(method, path string) Access {
	p := strings.TrimPrefix(path, "/api")
	read := method == http.MethodGet || method == http.MethodHead
	switch {
	case p == "/admin" || strings.HasPrefix(p, "/admin/"):
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case p == "/billing/topup" || p == "/billing/plan":
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case strings.HasPrefix(p, "/grants") && p != "/grants/check" && !read:
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case strings.HasPrefix(p, "/permissions/connectors/") && !read:
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case p == "/auth/whoami" || p == "/api-keys" || strings.HasPrefix(p, "/api-keys/"):
		return Access{} // every key; the handlers limit what it may see and mint
	}
	if read || p == "/grants/check" {
		return Access{Scope: auth.ScopeRead}
	}
	switch {
	case hasSegmentPrefix(p, "/threads"), hasSegmentPrefix(p, "/captains"):
		return Access{Scope: auth.ScopeThreads}
	case hasSegmentPrefix(p, "/machines"), hasSegmentPrefix(p, "/devices"), hasSegmentPrefix(p, "/environments"),
		hasSegmentPrefix(p, "/prebuilds"), strings.HasPrefix(p, "/projects/") && strings.HasSuffix(p, "/environment"):
		return Access{Scope: auth.ScopeMachines}
	}
	return Access{Scope: auth.ScopeAll}
}

func hasSegmentPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// TurnTokenMayCall is the allowlist for turn tokens on /api: the `ton` CLI inside a machine
// reads its workspace and drives threads, nothing that touches other hosts, credentials or
// configuration. ownTarget is the turn's thread target: its target routes (worktrees,
// branches, git, files) are allowed because the agent already works on that target.
func TurnTokenMayCall(method, path, ownTarget string) bool {
	p := strings.TrimPrefix(path, "/api")
	if id, ok := targetRouteID(p); ok {
		// Reads, and worktree/branch changes, on the target the agent already runs on.
		return id != "" && id == ownTarget
	}
	read := method == http.MethodGet || method == http.MethodHead
	if read {
		switch {
		case p == "/auth/whoami", p == "/fleet/summary", p == "/models", p == "/jobs", p == "/gateway/status",
			p == "/captains", p == "/projects", p == "/usage", p == "/nodes", p == "/machines":
			return true
		case strings.HasPrefix(p, "/captains/") && strings.HasSuffix(p, "/crew"):
			return true
		case hasSegmentPrefix(p, "/threads"):
			return true
		case strings.HasPrefix(p, "/projects/") && strings.Count(p, "/") == 2:
			return true // GET /projects/{id}
		}
		return false
	}
	switch method {
	case http.MethodPost, http.MethodPatch:
		return hasSegmentPrefix(p, "/threads") ||
			(strings.HasPrefix(p, "/captains/") && strings.Contains(p, "/crew"))
	case http.MethodDelete:
		// Steers, btw entries, crew membership; never a whole thread.
		return (strings.HasPrefix(p, "/threads/") && strings.Count(p, "/") >= 3) ||
			(strings.HasPrefix(p, "/captains/") && strings.Contains(p, "/crew/"))
	}
	return false
}

// targetRouteID returns {id} of /targets/{id}/<sub> routes ("" for malformed ones).
func targetRouteID(p string) (string, bool) {
	if !strings.HasPrefix(p, "/targets/") {
		return "", false
	}
	rest := strings.TrimPrefix(p, "/targets/")
	id, sub, found := strings.Cut(rest, "/")
	if !found || sub == "" {
		return "", false // /targets/{id} itself (PATCH/DELETE) and /targets/discover/*: not target routes
	}
	switch strings.SplitN(sub, "/", 2)[0] {
	case "worktrees", "head", "branches", "git", "dirs", "files", "file", "skills":
		return id, true
	}
	return "", true // other target sub-routes (probe, docker, install): refused
}

func (s *Server) auditDenied(r *http.Request, p auth.Principal, reason string) {
	if s.telemetry == nil {
		return
	}
	actor := p.APIKeyID
	switch {
	case actor != "":
	case p.NodeID != "":
		actor = p.NodeID
	case p.TurnID != "":
		actor = p.TurnID
	default:
		if tok := auth.BearerToken(r); tok != "" {
			actor = auth.DisplayPrefix(tok)
		}
	}
	ws := p.WorkspaceID
	if ws == "" {
		ws = s.workspaceID
	}
	if p.Kind == "" {
		p.Kind = auth.PrincipalAnonymous
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: ws, ActorKind: string(p.Kind), ActorID: actor, Action: "auth.denied",
		Resource: r.Method + " " + r.URL.Path, Outcome: "denied",
		Detail: map[string]any{"reason": reason, "peer": auth.PeerAddr(r)},
	})
}
