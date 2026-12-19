package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadCodeRe matches a thread's workspace short code, any case (TH-12, th-12). CreateThread
// allocates codes as TH-<n>. A UUID or UUID prefix never matches: hex has no T or H.
var threadCodeRe = regexp.MustCompile(`^(?i)th-[0-9]+$`)

// threadCodeSegments returns the indexes of the segments of an /api path (split after "/api/")
// that hold a thread code where the route takes a thread id: {id} of /threads/{id}...,
// /bots/{id}... and /captains/{id}..., and {threadId} of /bots|captains/{id}/crew/{threadId}.
func threadCodeSegments(seg []string) []int {
	if len(seg) < 2 {
		return nil
	}
	var at []int
	switch seg[0] {
	case "threads", "bots", "captains":
		at = append(at, 1)
	default:
		return nil
	}
	if seg[0] != "threads" && len(seg) >= 4 && seg[2] == "crew" {
		at = append(at, 3)
	}
	out := at[:0]
	for _, i := range at {
		if threadCodeRe.MatchString(seg[i]) {
			out = append(out, i)
		}
	}
	return out
}

// swapThreadCodes replaces the thread codes of p (an /api/... path, or the same path relative
// to /api as chi's RoutePath holds it) with the ids in ids (keyed by upper-case code).
func swapThreadCodes(p string, ids map[string]string) string {
	prefix := ""
	if rest, ok := strings.CutPrefix(p, "/api/"); ok {
		prefix, p = "/api", "/"+rest
	}
	seg := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for _, i := range threadCodeSegments(seg) {
		if id, ok := ids[strings.ToUpper(seg[i])]; ok {
			seg[i] = id
		}
	}
	return prefix + "/" + strings.Join(seg, "/")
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

// resolveThreadCodeRoute lets every thread route take a thread code where it takes an id
// (TON-211): /api/threads/TH-12/messages is rewritten to /api/threads/<id>/messages before the
// route is matched, so handlers, the turn-token allowlist (a crew's captain and fellow crew) and
// audit logs all see the id. Codes resolve in the caller's workspace, to threads the caller may
// see; anything else is threadCodeNotFound. It runs after the caller's workspace is known and
// before authorizeAPI. ok=false: the 404 is written.
func (s *Server) resolveThreadCodeRoute(w http.ResponseWriter, r *http.Request, p auth.Principal) (*http.Request, bool) {
	switch p.Kind {
	case auth.PrincipalLocalOwner, auth.PrincipalUser, auth.PrincipalTurn:
	default:
		return r, true // node tokens open no REST routes: authorizeAPI refuses them as they are
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/")
	if !ok {
		return r, true
	}
	seg := strings.Split(rest, "/")
	at := threadCodeSegments(seg)
	if len(at) == 0 {
		return r, true
	}
	ids := make(map[string]string, len(at))
	for _, i := range at {
		code := strings.ToUpper(seg[i])
		if _, done := ids[code]; done {
			continue
		}
		th, ok := s.lookupThreadCode(r.Context(), p, code)
		if !ok {
			threadCodeNotFound(w, code)
			return r, false
		}
		ids[code] = th.ID
	}
	u := *r.URL
	u.Path = swapThreadCodes(u.Path, ids)
	if u.RawPath != "" {
		u.RawPath = swapThreadCodes(u.RawPath, ids)
	}
	out := r.WithContext(r.Context())
	out.URL = &u
	// Under r.Route("/api", ...) chi has already set the sub-router's RoutePath from the
	// original URL; the route is matched on it.
	if rctx := chi.RouteContext(r.Context()); rctx != nil && rctx.RoutePath != "" {
		rctx.RoutePath = swapThreadCodes(rctx.RoutePath, ids)
	}
	return out, true
}
