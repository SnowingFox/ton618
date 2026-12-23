package api

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadCodeRe matches a thread's workspace short code, any case (TH-12, th-12). CreateThread
// allocates codes as TH-<n>. A UUID or UUID prefix never matches: hex has no T or H.
var threadCodeRe = regexp.MustCompile(`^(?i)th-[0-9]+$`)

// threadCodeSegValue decodes one raw (escaped) path segment and returns its uppercase thread
// code when it matches threadCodeRe. Segments containing encoded slashes (%2F) or invalid
// escapes are never treated as thread codes so authorization and chi routing stay in lockstep.
func threadCodeSegValue(rawSeg string) (string, bool) {
	unescaped, err := url.PathUnescape(rawSeg)
	if err != nil || strings.Contains(unescaped, "/") || !threadCodeRe.MatchString(unescaped) {
		return "", false
	}
	return strings.ToUpper(unescaped), true
}

// threadCodeSegments returns the indexes of the raw path segments (split after "/api/") that
// hold a thread code where the route takes a thread id: {id} of /threads/{id}...,
// /bots/{id}... and /captains/{id}..., and {threadId} of /bots|captains/{id}/crew/{threadId}.
func threadCodeSegments(rawSegs []string) []int {
	if len(rawSegs) < 2 {
		return nil
	}
	var at []int
	switch rawSegs[0] {
	case "threads", "bots", "captains":
		at = append(at, 1)
	default:
		return nil
	}
	if rawSegs[0] != "threads" && len(rawSegs) >= 4 && rawSegs[2] == "crew" {
		at = append(at, 3)
	}
	out := at[:0]
	for _, i := range at {
		if _, ok := threadCodeSegValue(rawSegs[i]); ok {
			out = append(out, i)
		}
	}
	return out
}

// swapThreadCodes replaces the thread codes in p (an escaped /api/... path, or the same path
// relative to /api as chi's RoutePath holds it) with the ids in ids (keyed by upper-case code).
func swapThreadCodes(p string, ids map[string]string) string {
	prefix := ""
	if rest, ok := strings.CutPrefix(p, "/api/"); ok {
		prefix, p = "/api", "/"+rest
	}
	rawSegs := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for _, i := range threadCodeSegments(rawSegs) {
		if code, ok := threadCodeSegValue(rawSegs[i]); ok {
			if id, found := ids[code]; found {
				rawSegs[i] = id
			}
		}
	}
	return prefix + "/" + strings.Join(rawSegs, "/")
}

// lookupThreadCode resolves a thread code in p's workspace to a thread p may see. ok is false
// for an unknown code, a code of another workspace, and a thread private to someone else alike.
func (s *Server) lookupThreadCode(ctx context.Context, p auth.Principal, code string) (protocol.Thread, bool) {
	ws := s.principalWorkspace(p)
	if s.db == nil || ws == "" || !threadCodeRe.MatchString(code) {
		return protocol.Thread{}, false
	}
	th, err := s.db.GetThreadByIDOrCode(ctx, ws, code)
	if err != nil || th.WorkspaceID != ws || !s.canAccessThread(p, th) {
		return protocol.Thread{}, false
	}
	return th, true
}

// threadCodeNotFound is the 404 for a thread code the caller can't resolve. It names the code
// and reads the same whether the code is unknown, another workspace's, or private.
func threadCodeNotFound(w http.ResponseWriter, code string) {
	writeError(w, http.StatusNotFound, "not_found", "thread "+strings.ToUpper(code)+" not found")
}

// turnRouteShapeMayMatch reports whether TurnTokenMayCall can ever permit method+escapedPath for
// p (ignoring which specific thread ID the code resolves to). Routes that turn tokens can never
// call (e.g. DELETE /threads/{code}, approvals/plans/questions, or captain-only routes called by
// a crew token) return false so authorizeAPI audits and rejects them with 403 before any code
// lookup.
func (s *Server) turnRouteShapeMayMatch(ctx context.Context, method, escapedPath string, p auth.Principal) bool {
	rest, ok := strings.CutPrefix(escapedPath, "/api/")
	if !ok {
		return true
	}
	rawSegs := strings.Split(rest, "/")
	if len(threadCodeSegments(rawSegs)) == 0 {
		return true
	}
	realScope := s.turnScope(ctx, p)
	permissive := TurnScope{
		Target:    realScope.Target,
		Machine:   realScope.Machine,
		Captain:   realScope.Captain,
		Controls:    func(string) bool { return true },
		Teammate:    func(string) bool { return true },
		OwnsIssue:   func(string) bool { return true },
		DriveAccess: func(string) bool { return true },
	}
	switch rawSegs[0] {
	case "bots", "captains":
		if _, isCode := threadCodeSegValue(rawSegs[1]); isCode {
			permissive.ThreadID = rawSegs[1]
		} else {
			permissive.ThreadID = p.ThreadID
		}
	case "threads":
		// Read routes like GET /threads/{code}/cloud-changes* and captain own-thread reactions
		// (PUT /threads/{code}/turns/{turnId}/reactions) require seg[1] == sc.ThreadID; write
		// routes like POST /threads/{code}/messages require seg[1] != sc.ThreadID, so only
		// populate permissive.ThreadID for GET/HEAD and own-thread reaction PUTs.
		ownThreadReaction := method == http.MethodPut && len(rawSegs) == 5 && rawSegs[2] == "turns" && rawSegs[3] != "" && rawSegs[4] == "reactions"
		if method == http.MethodGet || method == http.MethodHead || ownThreadReaction {
			if _, isCode := threadCodeSegValue(rawSegs[1]); isCode {
				permissive.ThreadID = rawSegs[1]
			} else {
				permissive.ThreadID = p.ThreadID
			}
		}
	}
	return TurnTokenMayCall(method, escapedPath, permissive)
}

// resolveThreadCodeRoute lets every thread route take a thread code where it takes an id
// (TON-211): /api/threads/TH-12/messages is rewritten to /api/threads/<id>/messages before the
// route is matched, so handlers, the turn-token allowlist (a crew's captain and fellow crew) and
// audit logs all see the id. Codes resolve in the caller's workspace, to threads the caller may
// see; anything else is threadCodeNotFound.
//
// For non-turn callers it runs after authorizeAPI, checkCSRF, and rateLimiter so under-scoped
// keys and cross-site requests cannot probe thread codes. For turn tokens it runs before
// authorizeAPI (after turnRouteShapeMayMatch rejects unconditionally forbidden routes) so
// TurnTokenMayCall checks the resolved UUID. ok=false: the 404 is written.
func (s *Server) resolveThreadCodeRoute(w http.ResponseWriter, r *http.Request, p auth.Principal) (*http.Request, bool) {
	switch p.Kind {
	case auth.PrincipalLocalOwner, auth.PrincipalUser, auth.PrincipalTurn:
	default:
		return r, true // node tokens open no REST routes: authorizeAPI refuses them as they are
	}
	escaped := r.URL.EscapedPath()
	rest, ok := strings.CutPrefix(escaped, "/api/")
	if !ok {
		return r, true
	}
	rawSegs := strings.Split(rest, "/")
	at := threadCodeSegments(rawSegs)
	if len(at) == 0 {
		return r, true
	}
	ids := make(map[string]string, len(at))
	for _, i := range at {
		code, ok := threadCodeSegValue(rawSegs[i])
		if !ok {
			continue
		}
		if _, done := ids[code]; done {
			continue
		}
		th, ok := s.lookupThreadCode(r.Context(), p, code)
		if !ok {
			if !s.databaseAway(w, r) {
				threadCodeNotFound(w, code)
			}
			return r, false
		}
		ids[code] = th.ID
	}
	newEscaped := swapThreadCodes(escaped, ids)
	newPath, err := url.PathUnescape(newEscaped)
	if err != nil {
		newPath = newEscaped
	}
	u := *r.URL
	u.Path = newPath
	u.RawPath = ""
	if u.EscapedPath() != newEscaped {
		u.RawPath = newEscaped
	}
	out := r.WithContext(r.Context())
	out.URL = &u
	// Under r.Route("/api", ...) chi has already set the sub-router's RoutePath from the
	// original URL (RawPath when set, else unescaped Path); keep it aligned so URLParam on
	// subsequent segments still receives unescaped values.
	if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePath != "" {
		routePath := u.Path
		if u.RawPath != "" {
			routePath = u.RawPath
		}
		rctx.RoutePath = strings.TrimPrefix(routePath, "/api")
	}
	return out, true
}
