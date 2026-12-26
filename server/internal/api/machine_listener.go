package api

import (
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// MachineHandler serves the machine-facing listener (TON618_MACHINE_ADDR). Cloud machines are
// untrusted: they hold only their node token and per-turn tokens, so this listener
//   - serves only what machines need: /ws/nodes, /gateway/* and /api/*; every other path
//     (the SPA, /ws/threads, /ws/events, device pairing) is 404;
//   - never grants the local owner: auth.UntrustedListener marks the request, and
//     auth.Service.Resolve / NodeAuthenticator then refuse tokenless callers whatever their
//     peer address (Docker Desktop and Colima deliver container traffic from 127.0.0.1);
//   - requires a gateway-capable token on the /gateway/v1 relay, which has no auth of its own.
//
// main is the same router the main listener serves (Router()).
func (s *Server) MachineHandler(main http.Handler) http.Handler {
	return auth.UntrustedListener(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !machinePathAllowed(r.URL.Path) || !machinePathAllowed(r.URL.EscapedPath()) {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		if isRelayPath(r.URL.Path) && !s.allowMachineRelay(w, r) {
			return
		}
		main.ServeHTTP(w, r)
	}))
}

// machinePathAllowed is the machine listener's path allowlist. Paths that are not in clean
// form ("..", "//") are refused so prefix checks can't be walked around.
func machinePathAllowed(p string) bool {
	if p == "" || !strings.HasPrefix(p, "/") {
		return false
	}
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") && clean != "/" {
		clean += "/"
	}
	if clean != p {
		return false
	}
	// Fail closed on all /api/auth/* routes except /api/auth/whoami so newly added sign-in,
	// password, or session-management endpoints are never exposed to untrusted machines (TON-268).
	if (p == "/api/auth" || strings.HasPrefix(p, "/api/auth/")) && p != "/api/auth/whoami" {
		return false
	}
	if strings.HasPrefix(p, "/api/devices/pair/") ||
		p == "/api/devices/setup-keys" || strings.HasPrefix(p, "/api/devices/setup-keys/") ||
		p == "/api/devices/enroll" ||
		p == "/api/workspaces" || strings.HasPrefix(p, "/api/workspaces/") ||
		p == "/api/invitations" || strings.HasPrefix(p, "/api/invitations/") ||
		p == "/api/invite-links" || strings.HasPrefix(p, "/api/invite-links/") ||
		p == "/api/dev" || strings.HasPrefix(p, "/api/dev/") ||
		p == "/api/integrations" || strings.HasPrefix(p, "/api/integrations/") ||
		p == "/api/git-hosts/tokens" || strings.HasPrefix(p, "/api/git-hosts/tokens/") ||
		p == "/api/git-hosts/detect" ||
		p == "/api/webhooks/github" ||
		p == "/api/webhooks/stripe" {
		return false // device pairing/enrollment, user sign-in (real and developer mock), workspace admin, invite links, integrations and webhooks are never for machines
	}
	return p == "/ws/nodes" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/gateway/")
}

// isRelayPath reports whether p belongs to the unauthenticated /gateway/v1 Magpie relay
// rather than the token-checked official and route gateways.
func isRelayPath(p string) bool {
	if !strings.HasPrefix(p, "/gateway/") {
		return false
	}
	rest := strings.TrimPrefix(p, "/gateway")
	return !(rest == "/official" || strings.HasPrefix(rest, "/official/") || strings.HasPrefix(rest, "/r/"))
}

// allowMachineRelay admits a relay call on the machine listener only with a turn token of a
// magpie route or an API key with the gateway scope (writes 401/403 otherwise). The relay is
// not metered, so official and BYOK turn tokens are refused (they use the metered
// /gateway/official and /gateway/r/{routeId}), and so are route-less turn tokens (the `ton`
// CLI credential).
func (s *Server) allowMachineRelay(w http.ResponseWriter, r *http.Request) bool {
	tok := auth.BearerToken(r)
	if tok == "" {
		s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "machine listener relay without a token")
		writeError(w, http.StatusUnauthorized, "unauthorized", "the machine listener needs a token: send Authorization: Bearer <turn token>")
		return false
	}
	p, err := s.auth.ResolveToken(r.Context(), tok)
	if err != nil {
		if !errors.Is(err, auth.ErrUnauthorized) {
			writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "could not verify the token")
			return false
		}
		s.auditDenied(r, p, err.Error())
		writeError(w, http.StatusUnauthorized, auth.UnauthorizedCode(err), err.Error())
		return false
	}
	if (p.Kind == auth.PrincipalTurn && p.RouteID != "" && p.RouteKind == string(protocol.RouteKindMagpie)) ||
		(p.Kind == auth.PrincipalUser && p.HasScope(auth.ScopeGateway)) {
		return true
	}
	s.auditDenied(r, p, "machine listener relay needs a magpie turn token or a gateway key")
	writeError(w, http.StatusForbidden, "forbidden", "the /gateway/v1 relay needs a turn token of a magpie route or an API key with the gateway scope; official and BYOK routes use /gateway/official and /gateway/r/{routeId}")
	return false
}

// wsAuthMiddleware guards /ws/threads/{id} and /ws/events. The token comes from the
// Authorization header or, for browsers (which cannot set headers on a WebSocket), the
// `token` query parameter; without one, the local owner rules of auth.Service.Resolve apply
// (loopback with a local Host in local mode). Callers need read access: the local owner,
// turn tokens, and API keys with the read or threads scope. Keys without the threads scope
// get a view-only connection (thread commands such as steer or cancel are refused). Turn
// tokens are always view-only and may only open their own thread or its crew.
func (s *Server) wsAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := auth.FromContext(r.Context())
		resolved := p.Kind == auth.PrincipalAnonymous
		if resolved {
			// A `?token=` (browsers cannot set headers on a WebSocket) is resolved like an
			// Authorization header, so the local secret gets the same listener checks.
			ar := r
			if tok := wsToken(r); tok != "" && auth.BearerToken(r) == "" {
				ar = r.Clone(r.Context())
				ar.Header.Set("Authorization", "Bearer "+tok)
			}
			var err error
			p, err = s.auth.Resolve(ar)
			if err != nil {
				if !errors.Is(err, auth.ErrUnauthorized) {
					writeError(w, http.StatusServiceUnavailable, "auth_unavailable", "could not verify the token")
					return
				}
				s.auditDenied(r, p, err.Error())
				writeError(w, http.StatusUnauthorized, auth.UnauthorizedCode(err), err.Error())
				return
			}
		}
		p = untrustedListenerPrincipal(r, p)
		if p.Kind == auth.PrincipalLocalOwner || p.Kind == auth.PrincipalUser || p.Kind == auth.PrincipalTurn {
			var ok bool
			if p, ok = s.resolveCallerWorkspace(w, r, p); !ok {
				return
			}
		}
		viewOnly := false
		switch p.Kind {
		case auth.PrincipalLocalOwner:
		case auth.PrincipalTurn:
			// Agents watch; a human steers, cancels and decides. Thread sockets only for the
			// token's own thread and its crew; /ws/events is read-only anyway.
			viewOnly = true
			if id, ok := strings.CutPrefix(r.URL.Path, "/ws/threads/"); ok && !s.turnScope(r.Context(), p).controls(strings.Trim(id, "/")) {
				s.auditDenied(r, p, "turn token on another thread's socket")
				writeError(w, http.StatusForbidden, "forbidden", "turn tokens can only watch their own thread and its crew")
				return
			}
		case auth.PrincipalUser:
			if !p.HasScope(auth.ScopeRead) && !p.HasScope(auth.ScopeThreads) {
				s.auditDenied(r, p, "websocket needs the read or threads scope")
				writeError(w, http.StatusForbidden, "insufficient_scope", "this API key lacks the read scope")
				return
			}
			viewOnly = !p.HasScope(auth.ScopeThreads)
		case auth.PrincipalNode:
			s.auditDenied(r, p, "node token on a client websocket")
			writeError(w, http.StatusForbidden, "forbidden", "node tokens cannot subscribe to threads or workspace events")
			return
		default:
			s.auditDenied(r, p, "no credentials")
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required: send Authorization: Bearer <API key> or ?token=")
			return
		}
		if allowed, retry := s.rateLimiter.Allow(r.Context(), p); !allowed {
			auth.WriteRateLimited(w, retry)
			return
		}
		ctx := auth.WithPrincipal(r.Context(), p)
		ctx = realtime.WithScope(ctx, p.WorkspaceID, p.UserID)
		// The socket's commands name the signed-in person as their cause (TON-499). An agent that uses a person's sign-in
		// names its thread. Its turn can end while the socket stays open, so then nobody is confirmed.
		if strings.TrimSpace(r.Header.Get(ActingThreadHeader)) == "" {
			ctx = auth.WithCause(ctx, s.causedBy(r.WithContext(ctx)))
		}
		if viewOnly {
			ctx = realtime.WithViewOnly(ctx)
		}
		// TON-124: the socket re-checks this credential and membership while it stays open,
		// and closes when the key or session is revoked.
		ctx = s.wsAccess(ctx, r, p, resolved)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// untrustedListenerPrincipal drops a local-owner principal on the machine listener. auth.Service
// already refuses it there; this also covers other authenticators (NoopAuthenticator, tests)
// and principals an outer middleware put in the context.
func untrustedListenerPrincipal(r *http.Request, p auth.Principal) auth.Principal {
	if p.Kind == auth.PrincipalLocalOwner && auth.OnUntrustedListener(r) {
		return auth.Principal{Kind: auth.PrincipalAnonymous}
	}
	return p
}

// wsToken is the bearer token of a WebSocket upgrade: the Authorization / X-Api-Key header,
// else the `token` query parameter.
func wsToken(r *http.Request) string {
	if tok := auth.BearerToken(r); tok != "" {
		return tok
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}
