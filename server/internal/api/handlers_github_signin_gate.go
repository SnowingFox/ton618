package api

import (
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// TON618_GITHUB_SIGNIN (TON-351): a configured GitHub App no longer implies GitHub sign-in, so
// an SSO-only server can have one. With it off:
//   - GET /api/auth/providers reports github:false (the App's slug and install link stay);
//   - GET /api/auth/github/login answers 404;
//   - GET /api/auth/github/callback finishes only Settings → Integrations round trips, which
//     need the person who started them to be signed in already, and refuses every sign-in or
//     sign-up before any code is exchanged;
//   - no GitHub identity is admitted, linked or provisioned as a ton618 user.
//
// Every other App feature (install, repositories, clone tokens, pull requests, issues, sync,
// connecting your GitHub account) is unaffected.

var errGitHubSignInOff = errors.New("GitHub sign-in is turned off on this server")

// requireGitHubSignIn answers 404 on a GitHub sign-in route while GitHub sign-in is off. It is
// read per request, like the rest of this gate.
func (s *Server) requireGitHubSignIn(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.GitHubSignInEnabled() {
			writeError(w, http.StatusNotFound, "github_signin_off", errGitHubSignInOff.Error())
			return
		}
		next(w, r)
	}
}

// routeGitHubCallback answers what the shared OAuth callback must not treat as a sign-in: an
// Integrations connect/install round trip (handed over to its own callback) and, while GitHub
// sign-in is off, anything else (refused; the sign-in state is spent, nothing is exchanged).
// It reports whether it answered the request.
func (s *Server) routeGitHubCallback(w http.ResponseWriter, r *http.Request) bool {
	state := r.URL.Query().Get("state")
	if s.isIntegrationState(r.Context(), state) {
		s.handleGitHubIntegrationCallback(w, r)
		return true
	}
	if s.cfg.GitHubSignInEnabled() {
		return false
	}
	if state != "" {
		_, _, _ = s.takeFlowValue(r.Context(), kvOAuthPrefix+state)
	}
	if s.github != nil {
		s.github.Audit(s.workspaceID, "anonymous", "", "auth.github_login", "denied", map[string]any{"reason": "github sign-in off"})
	}
	loginFailed(w, r, "github_signin_off")
	return true
}

// githubSignInRefusal says why this GitHub account may not sign in or sign up here at all,
// before any allowlist or account lookup: GitHub sign-in is off, or the account's email sits in
// the developer mock domain. nil means the usual admission policy applies.
func (s *Server) githubSignInRefusal(gu githubapp.GitHubUser) error {
	if !s.cfg.GitHubSignInEnabled() {
		return errGitHubSignInOff
	}
	if config.IsMockEmail(gu.Email) {
		return errMockEmailReserved
	}
	return nil
}

// desktopHandoffRefusal re-applies TON618_GITHUB_SIGNIN when the desktop app redeems a
// sign-in handoff (POST /api/auth/desktop/exchange): authorizing on GitHub and redeeming are
// separate steps up to desktopCodeTTL apart, and the setting can turn off in between (hot
// reload, shared KV). A GitHub handoff is then refused; other providers are unaffected. A
// record without a provider was written by an older server: it is redeemed only while GitHub
// sign-in is on, since it may be a GitHub one.
func (s *Server) desktopHandoffRefusal(provider string) error {
	if (provider == "github" || provider == "") && !s.cfg.GitHubSignInEnabled() {
		return errGitHubSignInOff
	}
	return nil
}
