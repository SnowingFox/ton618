package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Git credentials for a turn on a shared computer (TON-371). `ton git-credential get`, the
// credential helper the turn's environment sets for its one repository, calls
// POST /api/github/credential with the turn token at every git operation and hands the answer
// straight to git. It is the account of the person the turn works for; it is never stored on
// the computer, logged or written into an audit row.

func (s *Server) mountGitHubCredentialRoutes(api chi.Router) {
	api.Post("/github/credential", s.handleGitCredential)
	api.Get("/github/identity", s.handleGitIdentity)
}

type gitCredentialRequest struct {
	Repo   string `json:"repo"`   // the repository's https address, or owner/name on GitHub
	Action string `json:"action"` // "write" (push, default) | "read" (fetch)
}

// requestedRepo parses the repository an agent asks a credential for: exactly one repository,
// never a deeper path or a dot segment.
func requestedRepo(raw string) (githost.RepoRef, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		if strings.Count(strings.Trim(raw, "/"), "/") != 1 || strings.HasPrefix(raw, "git@") {
			return githost.RepoRef{}, false
		}
		raw = "https://github.com/" + strings.Trim(raw, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return githost.RepoRef{}, false
	}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return githost.RepoRef{}, false
		}
	}
	ref, err := githost.ParseURL(raw)
	if err != nil || (ref.HostKind == githost.HostGitHub && len(segments) != 2) {
		return githost.RepoRef{}, false
	}
	return ref, true
}

// POST /api/github/credential {repo, action} → {username, password, expiresAt} for a live turn,
// authenticated by that turn's own token, for exactly its thread's project repository. Everything
// else is refused with a reason git shows the agent.
func (s *Server) handleGitCredential(w http.ResponseWriter, r *http.Request) {
	ctx, p := r.Context(), auth.FromContext(r.Context())
	var th protocol.Thread
	turnID := ""
	audit := func(outcome string, detail map[string]any) {
		detail["thread"], detail["turn"] = th.ID, turnID
		s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: firstNonEmpty(th.WorkspaceID, p.WorkspaceID), ActorKind: string(p.Kind),
			ActorID: firstNonEmpty(th.ID, p.UserID), Action: "github.credential", Outcome: outcome, Detail: detail})
	}
	deny := func(status int, code, msg string, detail map[string]any) {
		if detail == nil {
			detail = map[string]any{}
		}
		detail["reason"] = code
		audit("denied", detail)
		writeError(w, status, code, msg)
	}
	if p.Kind != auth.PrincipalTurn {
		// Never the local owner, a session or an API key, in any auth mode.
		deny(http.StatusForbidden, "forbidden", "Git credentials are only issued to an agent turn's own token", nil)
		return
	}
	var in gitCredentialRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var err error
	th, turnID, err = s.agentTurn(r)
	switch {
	case errors.Is(err, errTurnEnded):
		deny(http.StatusForbidden, "turn_ended", "this agent turn has ended; credentials are only issued to a running turn", nil)
		return
	case err != nil:
		deny(http.StatusNotFound, "not_found", "thread not found", nil)
		return
	}
	// The helper can't tell a fetch from a push on every system, so it asks to write. A side thread
	// is read-only: it gets a token that can only read, and GitHub refuses a push with it.
	write := !strings.EqualFold(in.Action, "read") && strings.TrimSpace(th.ParentThreadID) == ""
	proj, perr := s.db.GetProject(ctx, th.ProjectID)
	own, uerr := githost.ParseURL(proj.RepoURL)
	want, ok := requestedRepo(in.Repo)
	if perr != nil || uerr != nil || proj.WorkspaceID != th.WorkspaceID || !ok || !strings.EqualFold(own.NormalizedRemote(), want.NormalizedRemote()) {
		// Never a fork, a sibling repository or a path the agent picked.
		deny(http.StatusForbidden, "repo_mismatch", "git credentials cover only this thread's project repository",
			map[string]any{"requested": want.NormalizedRemote(), "project": own.NormalizedRemote()})
		return
	}
	repo := map[string]any{"repo": own.NormalizedRemote(), "write": write}
	if !s.credentialMints.allow(turnID, time.Now()) {
		deny(http.StatusTooManyRequests, "rate_limited", "too many credential requests from this turn; wait a minute", repo)
		return
	}
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: th.WorkspaceID, PersonID: s.turnGitOwner(ctx, th, turnID), RepoURL: proj.RepoURL, Write: write, Shared: true})
	if err != nil {
		status, code := http.StatusBadGateway, "github_error"
		switch {
		case githubapp.IsLimited(err):
			code = "git_host_limited"
		case errors.Is(err, errNoGitHubToken):
			code = "git_token_refused"
		case errors.Is(err, githubapp.ErrAccountChanged):
			status, code = http.StatusConflict, "git_account_changed"
		}
		deny(status, code, gitHostProblem(own.Host, err), repo)
		return
	}
	repo["person"] = a.PersonID
	if a.State != gitAccessOK {
		repo["state"] = string(a.State)
		msg, _ := s.gitAccessHelp(ctx, a)
		deny(http.StatusConflict, gitAccessErrorCode(a), msg, repo)
		return
	}
	repo["via"] = "user:" + a.Login
	audit("allowed", repo)
	out := map[string]any{"username": a.Username, "password": a.Token}
	if !a.ExpiresAt.IsZero() {
		out["expiresAt"] = a.ExpiresAt.UTC().Format(time.RFC3339)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// gitAccessErrorCode is the API error code for missing access. github_app_missing is the one that
// CLIs from before TON-371 know.
func gitAccessErrorCode(a gitAccess) string {
	switch a.State {
	case gitAccessNotConnected, gitAccessReconnect:
		if a.Ref.HostKind == githost.HostGitHub {
			return "github_not_connected"
		}
		return "git_host_auth_missing"
	case gitAccessNotForShared:
		return "sandbox_token_disallowed"
	case gitAccessPersonLeft:
		return "git_person_left"
	case gitAccessNone:
		if a.Ref.HostKind != githost.HostGitHub {
			return "git_repo_unavailable"
		}
	}
	if a.Ref.HostKind == githost.HostGitHub {
		return "github_app_missing"
	}
	return "git_host_auth_missing"
}

// GET /api/github/identity?repo=owner/name → who commits, pushes and opens pull requests for the
// caller: a person asks about themselves, an agent gets the answer for its thread. No secrets.
func (s *Server) handleGitIdentity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ws, person, repo := s.callerWorkspaceID(r), s.callerUserID(r), strings.TrimSpace(r.URL.Query().Get("repo"))
	if th, ok := s.actingThread(r); ok {
		ws, person, repo = th.WorkspaceID, s.threadGitPerson(ctx, th), ""
		if proj, err := s.db.GetProject(ctx, th.ProjectID); err == nil && proj.WorkspaceID == ws {
			repo = proj.RepoURL
		}
	} else if auth.FromContext(ctx).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return
	}
	ref, ok := requestedRepo(repo)
	if !ok {
		ref, _ = githost.ParseURL(repo)
	}
	who := s.repoCommitIdentity(ctx, ws, person, ref)
	login, connected := s.gitAccountFor(ctx, ws, person, ref)
	writeJSON(w, http.StatusOK, map[string]any{"repo": ref.RepoPath, "host": ref.Host, "login": login, "name": who.Name, "email": who.Email, "connected": connected})
}

// Credentials per turn: git asks once per remote operation, so a turn that needs more than this in
// a minute is looping, not working.
const (
	credentialMintBurst  = 30
	credentialMintWindow = time.Minute
)

type credentialMintLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time // turn id → mint times inside the window
}

// allow records one mint for turnID and reports whether it is within the budget.
func (l *credentialMintLimiter) allow(turnID string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	cut := now.Add(-credentialMintWindow)
	kept := l.hits[turnID][:0]
	for _, t := range l.hits[turnID] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= credentialMintBurst {
		l.hits[turnID] = kept
		return false
	}
	l.hits[turnID] = append(kept, now)
	if len(l.hits) > 4096 { // drop idle turns so the map stays small
		for id, ts := range l.hits {
			if len(ts) == 0 || !ts[len(ts)-1].After(cut) {
				delete(l.hits, id)
			}
		}
	}
	return true
}

var errTurnEnded = errors.New("this turn has ended")

// agentTurn is the turn behind a credential request: the turn token's own thread and turn. It must
// still be the thread's live turn: a token that outlives its turn by a few seconds gets nothing.
func (s *Server) agentTurn(r *http.Request) (protocol.Thread, string, error) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p.Kind != auth.PrincipalTurn || s.db == nil || p.ThreadID == "" || p.TurnID == "" {
		return protocol.Thread{}, "", db.ErrNotFound
	}
	th, err := s.db.GetThread(ctx, p.ThreadID)
	if err != nil || (th.WorkspaceID != "" && th.WorkspaceID != p.WorkspaceID) {
		return protocol.Thread{}, "", db.ErrNotFound
	}
	if s.coordinator == nil || s.coordinator.ActiveTurnID(th.ID) != p.TurnID {
		return protocol.Thread{}, "", errTurnEnded
	}
	if turn, err := s.db.GetTurn(ctx, p.TurnID); err != nil || turn.ThreadID != th.ID ||
		(turn.Status != protocol.TurnStatusRunning && turn.Status != protocol.TurnStatusQueued) {
		return protocol.Thread{}, "", errTurnEnded
	}
	return th, p.TurnID, nil
}
