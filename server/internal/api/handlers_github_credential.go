package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// Agent pushes through the workspace GitHub App (TON-348). `ton git-credential get` (the git
// credential helper the turn's environment configures for its one repository) calls
// POST /api/github/credential with the turn token and hands the answer straight to git on
// stdout. The token is a write installation token limited to that repository; it is never
// stored, logged or written into an audit row.

func (s *Server) mountGitHubCredentialRoutes(api chi.Router) {
	api.Post("/github/credential", s.handleGitHubCredential)
	api.Get("/github/identity", s.handleGitHubIdentity)
}

type gitHubCredentialRequest struct {
	Repo   string `json:"repo"`   // owner/name (also accepts owner/name.git or a github.com URL)
	Action string `json:"action"` // "write" (push, default) | "read" (fetch)
}

// POST /api/github/credential {repo, action} → {username, password, expiresAt} for a live
// agent turn, authenticated by that turn's own token, whose thread's project repository is
// exactly repo, in a workspace that pushes as the App. Everything else is refused with a reason
// git shows the agent (no token material).
func (s *Server) handleGitHubCredential(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalTurn {
		// Only the live turn's own token, in every auth mode: never the local owner (its secret or
		// cookie, a trusted loopback caller, an acting-thread header), a session or an API key.
		if s.github != nil {
			s.github.Audit(p.WorkspaceID, string(p.Kind), "", "github.credential", "denied", map[string]any{"reason": "not_a_turn_token"})
		}
		writeCredentialDenied(w, http.StatusForbidden, "forbidden", "GitHub push credentials are only issued to an agent turn's own token")
		return
	}
	var in gitHubCredentialRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	th, turnID, err := s.agentTurn(r)
	deny := func(status int, code, reason, msg string, detail map[string]any) {
		if s.github != nil {
			d := map[string]any{"reason": reason, "thread": th.ID, "turn": turnID}
			for k, v := range detail {
				d[k] = v
			}
			s.github.Audit(firstNonEmpty(th.WorkspaceID, p.WorkspaceID), "agent", th.ID, "github.credential", "denied", d)
		}
		writeCredentialDenied(w, status, code, msg)
	}
	switch {
	case errors.Is(err, errTurnEnded):
		deny(http.StatusForbidden, "turn_ended", "turn_ended", "this agent turn has ended; credentials are only issued to a running turn", nil)
		return
	case err != nil:
		deny(http.StatusNotFound, "not_found", "no_thread", "thread not found", nil)
		return
	}
	if strings.TrimSpace(th.ParentThreadID) != "" && !strings.EqualFold(in.Action, "read") {
		deny(http.StatusForbidden, "read_only", "side_thread", "side threads are read-only and get no push credentials", nil)
		return
	}
	own := s.threadProjectRepo(ctx, th)
	want := strictRequestedRepo(in.Repo)
	if own == "" || want == "" || !strings.EqualFold(own, want) {
		// Exact owner/name match only (case-insensitive, ".git" ignored): never a fork, a
		// sibling repository or a path the agent picked.
		deny(http.StatusForbidden, "repo_mismatch", "repo_mismatch",
			"push credentials cover only this thread's project repository", map[string]any{"requested": want, "project": own})
		return
	}
	id := s.resolveRepoIdentity(ctx, th.WorkspaceID, own)
	if !id.UseApp {
		code, msg := "device_identity", "this workspace pushes with the device's own git login (Settings → Integrations → GitHub)"
		if id.AppMissing {
			code, msg = "github_app_missing", "the workspace GitHub App doesn't cover "+own+"; add it to the installation in Settings → Integrations → GitHub"
		}
		deny(http.StatusConflict, code, code, msg, map[string]any{"repo": own})
		return
	}
	if !s.credentialMints.allow(turnID, time.Now()) {
		deny(http.StatusTooManyRequests, "rate_limited", "rate_limited", "too many credential requests from this turn; wait a minute", map[string]any{"repo": own})
		return
	}
	write := !strings.EqualFold(in.Action, "read") && strings.TrimSpace(th.ParentThreadID) == ""
	tok, inst, err := s.github.AgentRepoToken(ctx, th.WorkspaceID, own, write)
	if err != nil || strings.TrimSpace(tok.Value) == "" {
		deny(http.StatusBadGateway, "github_error", "mint_failed", "GitHub didn't issue a token for "+own+"; try again", map[string]any{"repo": own})
		return
	}
	action := "write"
	if !write {
		action = "read"
	}
	s.github.Audit(th.WorkspaceID, "agent", th.ID, "github.credential", "allowed",
		map[string]any{"repo": own, "action": action, "via": "app:" + strconv.FormatInt(inst, 10), "turn": turnID})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"username": "x-access-token", "password": tok.Value, "expiresAt": tok.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

// GET /api/github/identity?repo=owner/name → how this workspace pushes to repo: the setting,
// whether the App applies, the bot identity, and whether a host gh fallback is allowed for the
// caller. No secrets. Agents (turn tokens) get the answer for their own project repository.
func (s *Server) handleGitHubIdentity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ws := s.callerWorkspaceID(r)
	repo := canonicalGitHubRepo(r.URL.Query().Get("repo"))
	if th, ok := s.actingThread(r); ok {
		// Agents get the answer for their own project repository only.
		repo, ws = s.threadProjectRepo(ctx, th), th.WorkspaceID
	} else if auth.FromContext(ctx).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	id := s.resolveRepoIdentity(ctx, ws, repo)
	out := map[string]any{"setting": id.Setting, "repo": repo, "useApp": id.UseApp, "appMissing": id.AppMissing}
	if b := s.botIdentityFor(ctx, id); b != nil {
		out["bot"] = b
	}
	writeJSON(w, http.StatusOK, out)
}
