package api

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Older clients omit scope. Keep their defaults, but never silently downgrade
// an explicit workspace request or create a personal row without a person.
func (s *Server) newProviderScope(w http.ResponseWriter, r *http.Request, requested string) (string, string, bool) {
	scope := strings.ToLower(strings.TrimSpace(requested))
	if scope == "" {
		scope = "personal"
		if s.canChangeWorkspaceConfig(auth.FromContext(r.Context())) {
			scope = "workspace"
		}
	}
	switch scope {
	case "workspace":
		return scope, "", s.requireWorkspaceConfigAdmin(w, r)
	case "personal":
		if uid := s.callerUserID(r); uid != "" {
			return scope, uid, true
		}
		writeError(w, http.StatusForbidden, "forbidden", "sign in to add a personal connection")
	default:
		writeError(w, http.StatusBadRequest, "validation_error", "scope must be personal or workspace")
	}
	return "", "", false
}

func workspaceEndpoint(p protocol.ProviderConfig) bool {
	if p.RouteKind != protocol.RouteKindBYOK || p.Discovered {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(p.Kind))
	if provider.NormalizeProviderKey(kind) == "magpie" || strings.HasPrefix(kind, "subscription:") || strings.HasPrefix(kind, "discovered:") {
		return false
	}
	switch kind {
	case "subscription", "codex", "codex-cli", "chatgpt", "claude", "claude-code", "opencode", "open-code", "official", "builtin":
		return false
	}
	u, err := url.Parse(p.BaseURL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// Validate the merged row on PATCH as well as POST, including a promotion
// from personal. A pre-existing shared relay can still be managed in place.
func validateProviderScope(w http.ResponseWriter, p protocol.ProviderConfig, before *protocol.ProviderConfig) bool {
	promotingLogin := before != nil && before.Scope == "personal" && !workspaceEndpoint(*before)
	if p.Scope != "workspace" || (workspaceEndpoint(p) && !promotingLogin) {
		return true
	}
	if before != nil && before.Scope == "workspace" && !workspaceEndpoint(*before) &&
		before.Kind == p.Kind && before.RouteKind == p.RouteKind && before.Discovered == p.Discovered &&
		(before.BaseURL == p.BaseURL || provider.NormalizeProviderKey(p.Kind) == "magpie") {
		return true
	}
	writeError(w, http.StatusBadRequest, "validation_error", "workspace models require an API endpoint with a base URL")
	return false
}

// Discovered logins and desktop relays are always connected for one person.
func personalConnectionOnly(w http.ResponseWriter, r *http.Request, scope string) bool {
	for _, value := range []string{scope, r.URL.Query().Get("scope")} {
		if v := strings.TrimSpace(value); v != "" && !strings.EqualFold(v, "personal") {
			writeError(w, http.StatusBadRequest, "validation_error", "this connection is personal only")
			return false
		}
	}
	return true
}
