package api

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// publicAPIPaths need no principal: health checks, unauthenticated pairing, sign-in endpoints,
// and Stripe webhook (verified via HMAC signature inside handler).
var publicAPIPaths = map[string]bool{
	"/api/health":                true,
	"/api/devices/pair/start":    true,
	"/api/devices/pair/poll":     true,
	"/api/auth/github/login":     true,
	"/api/auth/github/callback":  true,
	"/api/auth/google/login":     true,
	"/api/auth/google/callback":  true,
	"/api/auth/email/start":      true,
	"/api/auth/email/verify":     true,
	"/api/auth/password/login":   true, // 404 unless TON618_PASSWORD_SIGNIN (not mounted)
	"/api/auth/desktop/exchange": true,
	"/api/auth/cli/exchange":     true,
	"/api/auth/logout":           true,
	"/api/auth/providers":        true,
	"/api/desktop/download":      true, // where this server's desktop app comes from (TON-190)
	"/api/daemon/release":        true, // the daemon build devices update to (TON-198)
	// The linux agent a cloud sandbox downloads when its template has none (TON-203): a release
	// binary, no secret.
	"/api/cloud/agent/ton618-daemon": true,
	"/api/webhooks/stripe":           true,
	// GitHub returns here from authorize/install pages; a single-use KV state, the browser's
	// binding cookie and its session bind the flow (TON-117).
	"/api/integrations/github/callback": true,
	// The browser leg of a connect: checks the session itself (sign in first, or refuse).
	"/api/integrations/github/handoff": true,
	// Verified with X-Hub-Signature-256 inside the handler.
	"/api/webhooks/github": true,
}

// authMiddleware resolves the caller of every /api request and enforces who may call what:
//   - no token: the local owner in local auth mode for the ton618_ls cookie and, with
//     TON618_LOCAL_TRUST=loopback, local callers (auth.Service.TrustedPeer: loopback peer with
//     a localhost/loopback Host, or a trusted network; never on the machine listener),
//     otherwise 401; the local secret as a bearer token (ton_ls_) is the local owner too;
//   - a bad, revoked or expired token: 401 (never downgraded to the local owner);
//   - admin routes need Principal.IsAdmin; API keys need the scope of the route's group;
//   - turn tokens (`ton` CLI inside a machine) may read and drive threads of their workspace;
//   - API keys are rate limited per key (429 ton618/RateLimited).
//
// A principal already in the request context (tests, an outer middleware) is kept.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Developer mock sign-in does not exist unless enabled (and never on the machine listener).
		if isDevAPIPath(r.URL.Path) && (!s.devAuth || auth.OnUntrustedListener(r)) {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		if r.Method == http.MethodOptions || publicAPIPaths[r.URL.Path] || (s.devAuth && devAuthPublicPaths[r.URL.Path]) {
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
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required: send Authorization: Bearer <API key>, or on this computer open the login link ton618-server prints at startup (the ton CLI reads ~/.ton618/local-secret)")
			return
		}
		if p.IsMock {
			w.Header().Set(MockSessionHeader, "1")
		}
		if p, ok = s.resolveCallerWorkspace(w, r, p); !ok {
			return
		}
		if p.Kind == auth.PrincipalTurn {
			// Reject unconditionally forbidden route shapes before DB lookup so auditDenied runs
			// and callers get 403 instead of 404. Otherwise resolve codes first so TurnTokenMayCall
			// checks the canonical UUID against TurnScope.
			if s.turnRouteShapeMayMatch(r.Context(), r.Method, r.URL.EscapedPath(), p) {
				if r, ok = s.resolveThreadCodeRoute(w, r, p); !ok {
					return
				}
			}
			if p, ok = s.authorizeAPI(w, r, p); !ok {
				return
			}
		} else {
			if p, ok = s.authorizeAPI(w, r, p); !ok {
				return
			}
		}
		if !s.checkCSRF(w, r, p) {
			return
		}
		p = s.rotatePendingSession(w, r, p)
		if allowed, retry := s.rateLimiter.Allow(r.Context(), p); !allowed {
			auth.WriteRateLimited(w, retry)
			return
		}
		if p.Kind != auth.PrincipalTurn {
			if r, ok = s.resolveThreadCodeRoute(w, r, p); !ok {
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

// checkCSRF guards mutating requests whose credential a browser attaches by itself (the
// ton618_ls cookie, a trusted loopback peer or network: auth.AmbientLocalOwner). A web page
// the user visits could otherwise post to 127.0.0.1:8618 as the owner. Such requests must:
//   - not be `Sec-Fetch-Site: cross-site`;
//   - carry no Origin, or an app origin (config.AllowedAppOrigin; Electron and the SPA);
//   - send JSON (`Content-Type: application/json`), which cross-site forms and no-cors fetches
//     cannot, so they need a CORS preflight the server refuses for foreign origins. Any other
//     content type is refused; a missing one only from browsers (non-browser local callers
//     such as curl on the host may omit it), and bodiless mutations skip the check.
//
// Bearer-token callers (CLI, desktop main process, API keys) are not ambient and pass. Writes
// 403 and returns false on refusal.
func (s *Server) checkCSRF(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	isCookieSession := p.Kind == auth.PrincipalUser && p.APIKeyID == "" && auth.BearerToken(r) == ""
	if !auth.AmbientLocalOwner(r, p) && !isCookieSession {
		return true
	}
	reason := ""
	isMultipartUpload := r.Method == http.MethodPost &&
		isMultipartUploadPath(r.URL.Path) &&
		isMultipartUploadPath(r.URL.EscapedPath()) &&
		isMultipartContentType(r.Header.Get("Content-Type"))
	switch {
	case strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site"):
		reason = "cross-site request"
	case r.Header.Get("Origin") != "" && !config.AllowedAppOrigin(r.Header.Get("Origin"), s.cfg.PublicURL, s.cfg.AllowedOrigins):
		reason = "origin " + r.Header.Get("Origin") + " is not an app origin"
	case isMultipartUpload:
		// HTML <form enctype="multipart/form-data"> can be submitted cross-site without a
		// CORS preflight, so multipart uploads MUST also carry a non-simple header that forms
		// cannot set: a valid X-Ton618-CSRF token on cookie sessions, or X-Requested-With /
		// X-Ton618-CSRF on ambient local-owner browser calls.
		csrfVal := strings.TrimSpace(r.Header.Get(auth.CSRFHeader))
		if isCookieSession && p.SessionSID != "" && s.authSvc != nil {
			if csrfVal == "" || !s.authSvc.ValidCSRFToken(p.SessionSID, csrfVal) {
				reason = "multipart upload requires a valid CSRF token"
			}
		} else if fromBrowser(r) && csrfVal == "" && strings.TrimSpace(r.Header.Get("X-Requested-With")) == "" {
			reason = "multipart upload requires X-Requested-With or X-Ton618-CSRF header"
		}
	case r.Header.Get("Content-Type") != "" && !isJSONContentType(r.Header.Get("Content-Type")):
		// text/plain, forms and multipart are what cross-site pages can send without a
		// preflight; this API only takes JSON (except the multipart upload routes above).
		reason = "mutating requests must send Content-Type: application/json"
	case r.Header.Get("Content-Type") == "" && hasBody(r) && fromBrowser(r):
		// A typeless Blob body is a "simple" request too.
		reason = "mutating requests must send Content-Type: application/json"
	case isCookieSession && p.SessionSID != "" && s.authSvc != nil && r.Header.Get(auth.CSRFHeader) != "" && !s.authSvc.ValidCSRFToken(p.SessionSID, r.Header.Get(auth.CSRFHeader)):
		reason = "invalid CSRF token"
	}
	if reason == "" {
		return true
	}
	s.auditDenied(r, p, "csrf: "+reason)
	writeError(w, http.StatusForbidden, "csrf_rejected", reason)
	return false
}

func hasBody(r *http.Request) bool {
	return r.ContentLength > 0 || len(r.TransferEncoding) > 0
}

// fromBrowser reports whether r carries headers only browsers add (fetch metadata, Origin,
// Referer) or the browser login cookie.
func fromBrowser(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") != "" || r.Header.Get("Sec-Fetch-Mode") != "" || r.Header.Get("Origin") != "" || r.Header.Get("Referer") != "" {
		return true
	}
	if _, err := r.Cookie(auth.LocalSecretCookie); err == nil {
		return true
	}
	if _, err := r.Cookie(auth.MockSessionCookie); err == nil {
		return true
	}
	_, err := r.Cookie(auth.SessionCookie)
	return err == nil
}

func isJSONContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && (mt == "application/json" || strings.HasSuffix(mt, "+json"))
}

func isMultipartContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && mt == "multipart/form-data"
}

// isMultipartUploadPath allowlists the exact multipart file upload endpoints:
//   - /api/attachments/upload
//   - /api/drive/{captainId}/upload (single safe segment for captainId, no slashes or dot segments)
func isMultipartUploadPath(p string) bool {
	if p == "/api/attachments/upload" {
		return true
	}
	rest, ok := strings.CutPrefix(p, "/api/drive/")
	if !ok {
		return false
	}
	captainID, ok := strings.CutSuffix(rest, "/upload")
	if !ok || captainID == "" || captainID == "." || captainID == ".." {
		return false
	}
	return !strings.ContainsAny(captainID, `/\`)
}

// authorizeAPI applies role and scope rules; it writes 403 and returns false on refusal.
func (s *Server) authorizeAPI(w http.ResponseWriter, r *http.Request, p auth.Principal) (auth.Principal, bool) {
	need := RequiredAccess(r.Method, r.URL.Path)
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return p, true
	case auth.PrincipalTurn:
		if TurnTokenMayCall(r.Method, r.URL.EscapedPath(), s.turnScope(r.Context(), p)) {
			return p, true
		}
		s.auditDenied(r, p, "turn token outside its API allowlist")
		writeError(w, http.StatusForbidden, "forbidden", "turn tokens may read the workspace and drive only their own thread and its crew; approvals, plans and questions need a human")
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
		if ws, ok := workspaceRouteID(r.URL.Path); ok && p.APIKeyID != "" && p.WorkspaceID != "" && ws != p.WorkspaceID {
			// A key is pinned to its workspace: it never administers another workspace its
			// creator happens to belong to (TON-105). 404, like a workspace they can't see.
			s.auditDenied(r, p, "api key used on another workspace's route")
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return p, false
		}
		return p, true
	}
	writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
	return p, false
}

// turnScope resolves what turn token p may touch (see TurnScope). Without a database (tests,
// misconfiguration) only the token's own thread id is known: target and machine routes are
// refused, and so are other threads.
func (s *Server) turnScope(ctx context.Context, p auth.Principal) TurnScope {
	sc := TurnScope{ThreadID: p.ThreadID}
	if s.db == nil || p.ThreadID == "" {
		return sc
	}
	var (
		once sync.Once
		own  protocol.Thread
		ok   bool
	)
	load := func() (protocol.Thread, bool) {
		once.Do(func() {
			th, err := s.db.GetThread(ctx, p.ThreadID)
			ok = err == nil && (p.WorkspaceID == "" || th.WorkspaceID == p.WorkspaceID)
			own = th
		})
		return own, ok
	}
	sc.Target = func() string {
		th, ok := load()
		if !ok {
			return ""
		}
		return th.TargetID
	}
	sc.Machine = func() string {
		th, ok := load()
		if !ok || th.TargetID == "" {
			return ""
		}
		m, err := s.db.GetMachineByTarget(ctx, th.TargetID)
		if err != nil || m.TargetID != th.TargetID || m.WorkspaceID != th.WorkspaceID ||
			m.State == machines.StateDeleted || m.State == machines.StateDeleting {
			return ""
		}
		return m.ID
	}
	sc.Controls = func(threadID string) bool {
		if _, ok := load(); !ok {
			return false
		}
		th, err := s.db.GetThread(ctx, threadID)
		if err != nil || th.WorkspaceID != own.WorkspaceID {
			return false
		}
		// An integration thread (TON-75) drives the crew it started for its captain.
		if own.IntegrationBotID != "" && th.CaptainID == own.IntegrationBotID && th.OriginThreadID == own.ID {
			return true
		}
		return th.CaptainID == p.ThreadID
	}
	sc.Captain = func() bool {
		self, ok := load()
		return ok && self.IsCaptain && !self.Archived
	}
	sc.OwnsIssue = func(ref string) bool {
		self, ok := load()
		if !ok || !self.IsCaptain {
			return false
		}
		iss, err := s.db.GetIssue(ctx, self.WorkspaceID, ref)
		return err == nil && iss.WorkspaceID == self.WorkspaceID && iss.CaptainID == self.ID
	}
	sc.Teammate = func(threadID string) bool {
		self, ok := load()
		if !ok {
			return false
		}
		if self.IntegrationBotID != "" {
			// An integration thread may message its captain's main thread.
			return threadID == self.IntegrationBotID
		}
		if self.CaptainID == "" {
			return false
		}
		if threadID == self.CaptainID {
			return true
		}
		th, err := s.db.GetThread(ctx, threadID)
		return err == nil && th.WorkspaceID == self.WorkspaceID && th.CaptainID == self.CaptainID
	}
	sc.DriveAccess = func(captainRef string) bool {
		self, ok := load()
		if !ok {
			return false
		}
		if strings.TrimSpace(self.ParentThreadID) != "" {
			parent, ok := s.sideThreadParent(ctx, self)
			if !ok {
				return false
			}
			self = parent
		}
		captainID := strings.TrimSpace(captainRef)
		if captainID == "" {
			return false
		}
		if self.ID == captainID && self.IsCaptain {
			return true
		}
		bot, err := s.db.GetThreadByIDOrCode(ctx, self.WorkspaceID, captainID)
		if err != nil || !bot.IsCaptain || bot.WorkspaceID != self.WorkspaceID {
			return false
		}
		if self.ID == bot.ID {
			return true
		}
		if self.CaptainID != bot.ID && self.IntegrationBotID != bot.ID {
			return false
		}
		return drive.CanShareCaptainDrive(self, bot)
	}
	return sc
}

// Access is what a route requires of an API key. An empty Scope admits every key.
type Access struct {
	Scope auth.Scope
	Admin bool // Principal.IsAdmin (owner/admin role and the admin scope)
}

// RequiredAccess maps an /api route to the scope an API key needs:
//   - admin: /admin/* (including the operator's billing grants), billing checkout/policy/portal,
//     grant writes, connector discovery (and the admin flag);
//   - whoami and api-keys: every key (a key manages its own keys, minting only its scopes);
//   - workspaces and invitations: read to list; admin to change a workspace's settings,
//     members, roles and invitations (handlers also check the membership role); "*" for the
//     person's own account actions (CLI login approval, onboarding, create/switch workspace,
//     accept/decline invitations);
//   - threads/captains/fleet writes and turn control: threads;
//   - machines, devices, environments, prebuilds writes: machines;
//   - every other GET: read; every other write: "*" (projects, targets, providers, MCP,
//     preferences — workspace configuration only full-access keys may change).
func RequiredAccess(method, path string) Access {
	p := strings.TrimPrefix(path, "/api")
	read := method == http.MethodGet || method == http.MethodHead
	switch {
	case p == "/admin" || strings.HasPrefix(p, "/admin/") || p == "/server/reload":
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case p == "/billing/policy" || strings.HasPrefix(p, "/billing/checkout/") || p == "/billing/portal":
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case strings.HasPrefix(p, "/grants") && p != "/grants/check" && !read:
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case strings.HasPrefix(p, "/permissions/connectors/") && !read:
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case (p == "/github-app" || strings.HasPrefix(p, "/github-app/")) && !read:
		return Access{Scope: auth.ScopeAdmin, Admin: true}
	case p == "/auth/whoami" || p == "/auth/me" || p == "/api-keys" || strings.HasPrefix(p, "/api-keys/"):
		return Access{} // every human/key caller; handlers enforce membership, role and key scope
	case (p == "/workspaces" || strings.HasPrefix(p, "/workspaces/") || strings.HasPrefix(p, "/invitations/")) && read:
		return Access{Scope: auth.ScopeRead}
	case p == "/auth/cli/approve" || p == "/auth/onboarding/complete" || p == "/workspaces" ||
		p == "/workspaces/switch" || strings.HasPrefix(p, "/invitations/") || strings.HasPrefix(p, "/invite-links/") ||
		p == "/auth/sessions" || strings.HasPrefix(p, "/auth/sessions/"):
		// Sessions (TON-118) are refused to every API key in the handler as well.
		// The person's own account: mint a `ton login` session, create a workspace, switch,
		// accept or decline invitations, open or accept an invite link (TON-197). A key does
		// that only with full access (TON-105), and the handlers refuse keys for links.
		return Access{Scope: auth.ScopeAll}
	case strings.HasPrefix(p, "/workspaces/"):
		// Workspace settings, members, roles and invitations: the admin scope on top of the
		// caller's membership role, which the handlers check (TON-105).
		return Access{Scope: auth.ScopeAdmin}
	}
	if read || p == "/grants/check" {
		return Access{Scope: auth.ScopeRead}
	}
	switch {
	case hasSegmentPrefix(p, "/threads"), hasSegmentPrefix(p, "/captains"), hasSegmentPrefix(p, "/bots"),
		hasSegmentPrefix(p, "/issues"), hasSegmentPrefix(p, "/flows"), hasSegmentPrefix(p, "/drive"), hasSegmentPrefix(p, "/browser"), hasSegmentPrefix(p, "/connectors/conversations"),
		hasSegmentPrefix(p, "/attachments"), hasSegmentPrefix(p, "/automations"), hasSegmentPrefix(p, "/wakeups"),
		strings.HasPrefix(p, "/cloud/sandboxes/") && (strings.HasSuffix(p, "/desktop/start") || strings.HasSuffix(p, "/desktop/resize")):
		return Access{Scope: auth.ScopeThreads}
	case hasSegmentPrefix(p, "/machines"), hasSegmentPrefix(p, "/devices"), hasSegmentPrefix(p, "/environments"),
		hasSegmentPrefix(p, "/prebuilds"), strings.HasPrefix(p, "/projects/") && strings.HasSuffix(p, "/environment"):
		return Access{Scope: auth.ScopeMachines}
	}
	return Access{Scope: auth.ScopeAll}
}

// workspaceRouteID returns {id} of /api/workspaces/{id}[/...] (not /api/workspaces/switch).
func workspaceRouteID(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/workspaces/")
	if !ok {
		return "", false
	}
	id, _, _ := strings.Cut(rest, "/")
	if id == "" || id == "switch" {
		return "", false
	}
	return id, true
}

func hasSegmentPrefix(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// TurnScope is what a turn token may touch: the token's own thread, that thread's target and
// cloud machine, and the threads it controls. Target, Machine and Controls are resolved lazily
// (they read the database) and only for routes that need them.
type TurnScope struct {
	ThreadID string
	// Target is the token thread's execution target ("" when unknown).
	Target func() string
	// Machine is the cloud machine whose target is Target ("" when none).
	Machine func() string
	// Controls reports whether threadID is the token's thread or one of its crew (a thread whose
	// captainId is the token's thread).
	Controls func(threadID string) bool
	// Teammate reports whether threadID is the token thread's captain or another crew thread of
	// that captain: threads a crew member may message (`ton threads tell`) but not control.
	Teammate func(threadID string) bool
	// Captain reports whether the token's own thread is a captain (a bot), so it may do what its
	// preamble tells it to on itself and its crew (TON-140). Crew turns stay narrow.
	Captain func() bool
	// OwnsIssue reports whether the issue (id or code) belongs to the token's captain
	// (issue.captainId), so a captain may delete what it tracks and nothing else.
	OwnsIssue func(issueRef string) bool
	// DriveAccess reports whether the token's thread belongs to captainRef's Drive (the captain
	// itself, its integration thread, or one of its crew threads) (TON-222).
	DriveAccess func(captainRef string) bool
}

func (sc TurnScope) captain() bool {
	return sc.Captain != nil && sc.Captain()
}

func (sc TurnScope) ownsIssue(ref string) bool {
	return ref != "" && sc.OwnsIssue != nil && sc.OwnsIssue(ref)
}

func (sc TurnScope) driveAccess(captainRef string) bool {
	if captainRef == "" {
		return false
	}
	if captainRef == sc.ThreadID {
		return true
	}
	return sc.DriveAccess != nil && sc.DriveAccess(captainRef)
}

func (sc TurnScope) target() string {
	if sc.Target == nil {
		return ""
	}
	return sc.Target()
}

func (sc TurnScope) machine() string {
	if sc.Machine == nil {
		return ""
	}
	return sc.Machine()
}

// mayMessage reports whether the token's thread may send threadID a thread message: its crew,
// its captain, or a fellow crew thread of the same captain.
func (sc TurnScope) mayMessage(threadID string) bool {
	if threadID == "" || threadID == sc.ThreadID {
		return false
	}
	if sc.controls(threadID) {
		return true
	}
	return sc.Teammate != nil && sc.Teammate(threadID)
}

func (sc TurnScope) controls(threadID string) bool {
	if threadID == "" {
		return false
	}
	if threadID == sc.ThreadID {
		return true
	}
	return sc.Controls != nil && sc.Controls(threadID)
}

// turnReadPaths are the workspace reads the `ton` CLI advertises in agent briefs (fleet,
// status, threads, tasks, projects, targets, machines, env, billing, models, usage).
var turnReadPaths = map[string]bool{
	"/auth/whoami": true, "/fleet/summary": true, "/models": true, "/jobs": true, "/gateway/status": true,
	"/captains": true, "/bots": true, "/projects": true, "/usage": true, "/quotas": true, "/nodes": true,
	"/targets": true, "/machines": true, "/machines/config": true, "/billing/account": true,
	"/billing/usage": true, "/billing/plans": true, "/threads": true, "/issues": true, "/flows": true,
	"/browser/status": true, "/browser/tabs": true, "/connectors": true, "/connectors/conversations": true,
	"/automations": true, "/wakeups": true,
	// TON-203: Cloud availability and the token's own thread's sandboxes (the handler pins it).
	"/cloud": true, "/cloud/sandboxes": true, "/cloud/agent/ton618-daemon": true,
}

// turnThreadActions are the thread sub-routes a turn token may call on threads it controls
// (TurnScope.Controls): send, steer and cancel turns, btw notes, worktree moves, task control.
// Approvals, plans and questions are never on this list: a human decides those.
// Keys are "METHOD sub/<segment count>" of /threads/{id}/<sub>/...; edit, rewind and compact
// are not listed (they rewrite history).
var turnThreadActions = map[string]bool{
	"POST turns/3": true, "POST steer/3": true, "POST cancel/3": true, "DELETE steers/4": true,
	"POST btw/3": true, "DELETE btw/3": true, "DELETE btw/4": true, "POST worktree/3": true,
	"POST tasks/5": true, // tasks/{taskId}/stop|resume
	// `ton wake in|at` / Stop (TON-168): the handler pins a new wake-up to the token's own thread.
	"POST wakeups/3": true, "DELETE wakeups/3": true,
}

// TurnTokenMayCall is the /api allowlist for turn tokens (`ton_tt_`, exported to agents inside
// containers and machines as TON618_TOKEN). An agent may read its workspace, but may only
// change what belongs to its own turn:
//   - reads: the CLI's read endpoints (turnReadPaths), threads, projects, environments,
//     prebuilds, machines;
//   - POST /threads (the handler pins the new thread to the token thread's target and mode,
//     see turnThreadCreate), and turns/steer/cancel/btw/worktree/task control on its own
//     thread and its crew;
//   - POST /threads/{id}/messages to its crew, its captain and fellow crew of that captain;
//   - the routes of its own target (worktrees, branches, git, files);
//   - POST /machines/{id}/keep-awake on its own machine only.
//
// Everything else is refused: approval, plan and question decisions on any thread, PATCH and
// DELETE of threads, captain crew changes, API keys, billing and grant writes, devices,
// providers, admin, and every other machine or environment write.
func TurnTokenMayCall(method, path string, sc TurnScope) bool {
	p := strings.TrimPrefix(path, "/api")
	if id, ok := targetRouteID(p); ok {
		// Reads, and worktree/branch changes, on the target the agent already runs on.
		return id != "" && id == sc.target()
	}
	read := method == http.MethodGet || method == http.MethodHead
	seg := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if read {
		switch {
		case turnReadPaths[p]:
			return true
		case seg[0] == "issues":
			return true // GET /issues, GET /issues/{id}
		case seg[0] == "flows":
			return true // GET /flows, GET /flows/{id}, /events
		case seg[0] == "automations":
			return true // `ton automations list|show|runs`: the handler shows only visible ones
		case seg[0] == "outcomes":
			return true // GET /outcomes, /outcomes/{id}, /requests/{rid} (the handler checks the captain is visible)
		case seg[0] == "threads" && len(seg) >= 3 && seg[2] == "cloud-changes":
			return seg[1] != "" && seg[1] == sc.ThreadID // own thread's cloud changes only (TON-213)
		case seg[0] == "threads" && len(seg) >= 2 && seg[1] != "":
			return true // thread detail, context, git, prs, images
		case seg[0] == "projects" && len(seg) == 2 && seg[1] != "":
			return true // GET /projects/{id}
		case seg[0] == "projects" && len(seg) == 3 && (seg[2] == "environment" || seg[2] == "prs" || seg[2] == "github-issues" || seg[2] == "cloud-snapshots" || seg[2] == "cloud-folder-copy"):
			return true // `ton env show`, `ton prs list`, `ton issues import-github`, `ton cloud snapshot`, folder copy (handler pins project)
		case seg[0] == "projects" && len(seg) == 5 && seg[2] == "cloud-snapshots" && seg[4] == "log":
			return true // `ton cloud snapshot` log tail
		case seg[0] == "cloud" && len(seg) == 3 && seg[1] == "sandboxes" && seg[2] != "":
			return true // GET /cloud/sandboxes/{id}: the handler allows only the token's own thread
		case seg[0] == "cloud" && len(seg) == 4 && seg[1] == "sandboxes" && seg[3] == "events":
			return true // its lifecycle (own thread only; metrics and logs are not for agents)
		case seg[0] == "environments" && len(seg) == 3 && (seg[2] == "versions" || seg[2] == "prebuilds"):
			return true
		case seg[0] == "prebuilds" && len(seg) == 2:
			return true
		case seg[0] == "machines" && len(seg) >= 2 && seg[1] != "":
			return true // machine detail, events, metrics
		case seg[0] == "captains" && len(seg) == 3 && (seg[2] == "crew" || seg[2] == "prs"):
			return true
		case seg[0] == "captains" && (len(seg) == 3 || len(seg) == 4) && seg[1] != "" && seg[2] == "memory":
			return true // `ton memory ls|show`: handler enforces workspace & visibility
		case seg[0] == "bots" && len(seg) >= 2 && seg[1] != "":
			return true // bot detail, crew, soul, memory, files, file, prs
		case seg[0] == "drive" && len(seg) >= 3 && seg[1] != "":
			return true // `ton drive ls|get|stat|history|link`: handler enforces workspace & visibility
		case seg[0] == "connectors" && len(seg) == 5 && seg[1] == "conversations" && seg[3] == "files":
			return true // `ton connectors file`: the handler allows only the token's own conversation
		}
		return false
	}
	if captainTurnMayCall(method, seg, sc) {
		return true
	}
	switch {
	case method == http.MethodPost && p == "/threads":
		return true // handler-enforced: own target (or bot's CrewTarget/CrewMachine), own permission mode
	case method == http.MethodPost && seg[0] == "threads" && len(seg) == 3 && seg[2] == "messages":
		return sc.mayMessage(seg[1]) // `ton threads tell`: its crew, its captain, fellow crew
	case seg[0] == "threads" && len(seg) >= 3:
		return turnThreadActions[fmt.Sprintf("%s %s/%d", method, seg[2], len(seg))] && sc.controls(seg[1])
	case seg[0] == "issues":
		return issueTurnMayWrite(method, seg)
	case seg[0] == "flows":
		// Agents may draw and reshape their captain's flows (the handler checks the captain);
		// they may remove steps but never delete a flow.
		if len(seg) == 4 && seg[2] == "steps" && method == http.MethodDelete {
			return true
		}
		return method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut
	case seg[0] == "outcomes":
		return outcomeTurnMayWrite(method, seg)
	case seg[0] == "bots" && len(seg) == 3 && (seg[2] == "soul" || seg[2] == "memory") && sc.controls(seg[1]):
		return method == http.MethodPut || method == http.MethodPost
	case seg[0] == "bots" && len(seg) == 3 && seg[2] == "file" && sc.controls(seg[1]):
		return method == http.MethodPut
	case seg[0] == "drive" && len(seg) >= 3 && seg[1] != "" && sc.driveAccess(seg[1]):
		return method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete
	case (seg[0] == "captains" || seg[0] == "bots") && (len(seg) == 3 || len(seg) == 4) && seg[1] != "" && seg[2] == "memory" && sc.driveAccess(seg[1]):
		// Captain, integration threads, and crew may add to their captain's memory; PATCH/DELETE
		// additionally enforce per-entry ownership in the handler (agents cannot delete others').
		return method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete
	case seg[0] == "browser" && len(seg) >= 2 && seg[1] == "tabs":
		return method == http.MethodPost || method == http.MethodDelete
	case seg[0] == "connectors" && len(seg) == 4 && seg[1] == "conversations" && seg[3] == "reply":
		return method == http.MethodPost // the handler allows only the token's own conversation (TON-133)
	case seg[0] == "github" && len(seg) >= 2 && seg[1] == "pulls":
		// `ton prs create|land|restack` from inside a turn: the handler pins the request to the
		// token's own thread (its project's repository, its creator's identity).
		return method == http.MethodPost || method == http.MethodPatch
	case method == http.MethodDelete && seg[0] == "wakeups" && len(seg) == 2:
		return true // `ton wake cancel`: the handler allows only the token's own thread's wake-ups
	case method == http.MethodPost && seg[0] == "machines" && len(seg) == 3 && seg[2] == "keep-awake":
		own := sc.machine()
		return own != "" && seg[1] == own
	}
	return false
}

// captainTurnMayCall is what a captain's own turn token may do beyond every agent's allowlist:
// the operations its preamble lists, on itself and its crew only (TON-140). On a jwt server or a
// paired device the turn token is the captain's only credential, so without these a captain
// could not run `ton bots recruit|release|update` or `ton issues delete|unlink`:
//   - POST /bots|captains/{self}/crew: recruit a thread (the handler also needs write access to
//     that thread: an agent's scope, so only its own crew or itself, never a stranger);
//   - DELETE /bots|captains/{self}/crew/{crew}: release its own crew (archived, kept as crew);
//   - PATCH /bots|captains/{self}: its own settings (`ton bots update`; the handler re-checks
//     targets, machines, projects and routes like for its owner);
//   - DELETE /issues/{id}: only issues it tracks (issue.captainId = itself);
//   - DELETE /issues/{id}/links/{linkId}: `ton issues unlink` (links are added with POST,
//     which every agent may already do).
//
// Still refused for captains: creating or deleting bots, other bots' settings, approvals,
// plans and questions, sharing, devices, API keys, billing and admin routes.
func captainTurnMayCall(method string, seg []string, sc TurnScope) bool {
	if len(seg) == 1 && seg[0] == "automations" && method == http.MethodPost {
		return sc.captain() // `ton automations create`: a draft that waits for approval
	}
	if len(seg) < 2 || !sc.captain() {
		return false
	}
	switch seg[0] {
	case "bots", "captains":
		if seg[1] != sc.ThreadID {
			return false
		}
		switch {
		case len(seg) == 2:
			return method == http.MethodPatch
		case len(seg) == 3 && seg[2] == "crew":
			return method == http.MethodPost
		case len(seg) == 4 && seg[2] == "crew":
			return method == http.MethodDelete && sc.controls(seg[3])
		}
	case "automations":
		// `ton automations create|update|run|enable|disable` from a captain's own turn: drafts for
		// itself wait for its owner's approval; the handler checks the captain on every route.
		switch {
		case len(seg) == 2 && method == http.MethodPatch:
			return true
		case len(seg) == 3 && seg[2] == "run" && method == http.MethodPost:
			return true
		}
	case "issues":
		switch {
		case len(seg) == 2 && method == http.MethodDelete:
			return sc.ownsIssue(seg[1])
		case len(seg) == 4 && seg[2] == "links" && method == http.MethodDelete:
			return true
		}
	}
	return false
}

// outcomeTurnMayWrite: the captain's own agent work on outcomes (TON-169) — propose, adjust the
// goal, record and edit readings, set the plan, ask for budget, propose completing, link work.
// The handlers check the caller is the outcome's captain. Decisions (track, dismiss, pause,
// resume, stop, budget decide, delete) are people's: refused for every turn token.
func outcomeTurnMayWrite(method string, seg []string) bool {
	switch {
	case len(seg) == 1:
		return method == http.MethodPost // propose
	case len(seg) == 2:
		return method == http.MethodPatch // adjust the goal
	case len(seg) == 3:
		switch seg[2] {
		case "readings", "complete", "links":
			return method == http.MethodPost
		case "tasks":
			return method == http.MethodPut
		}
	case len(seg) == 4 && seg[2] == "budget" && seg[3] == "request":
		return method == http.MethodPost
	case len(seg) == 4 && seg[2] == "readings":
		return method == http.MethodPatch || method == http.MethodDelete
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
