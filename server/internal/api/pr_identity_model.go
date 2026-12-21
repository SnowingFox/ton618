package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PR identity (TON-348): who agents push and open pull requests as.
const (
	PRIdentityAuto   = ""       // the App bot when an installation covers the repository, else the device
	PRIdentityApp    = "app"    // always the workspace GitHub App's bot
	PRIdentityDevice = "device" // the computer's own git/gh login (compatibility)
)

// normalizePRIdentity validates a requested setting ("auto" is accepted as "").
func normalizePRIdentity(raw string) (string, bool) {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case PRIdentityAuto, "auto":
		return PRIdentityAuto, true
	case PRIdentityApp, PRIdentityDevice:
		return v, true
	}
	return "", false
}

// repoIdentity is how agents in a workspace push to and open pull requests on one GitHub repo.
type repoIdentity struct {
	Setting string // the stored setting ("" = auto)
	// UseApp: pushes and PRs go through the App installation token (the App covers the repo
	// and the setting is app or auto).
	UseApp bool
	// AppMissing: the setting is "app" but no installation covers the repository: agents get
	// nothing from the host either (no silent fallback to someone's personal login).
	AppMissing bool
}

// workspacePRIdentity reads the workspace's stored setting ("" when unset or unreadable).
func (s *Server) workspacePRIdentity(ctx context.Context, workspaceID string) string {
	if s.db == nil || strings.TrimSpace(workspaceID) == "" {
		return PRIdentityAuto
	}
	ws, err := s.db.GetWorkspace(ctx, workspaceID)
	if err != nil {
		return PRIdentityAuto
	}
	v, _ := normalizePRIdentity(ws.PRIdentity)
	return v
}

// resolveRepoIdentity applies the workspace setting to one repository ("owner/name").
func (s *Server) resolveRepoIdentity(ctx context.Context, workspaceID, ownerRepo string) repoIdentity {
	out := repoIdentity{Setting: s.workspacePRIdentity(ctx, workspaceID)}
	if out.Setting == PRIdentityDevice || ownerRepo == "" {
		return out
	}
	covered := s.appRepoReady(ctx, workspaceID, ownerRepo)
	out.UseApp = covered
	out.AppMissing = !covered && out.Setting == PRIdentityApp
	return out
}

// canonicalGitHubRepo turns "owner/name", "owner/name.git", "github.com/owner/name" or a full
// https/ssh URL into "owner/name" ("" when it names no GitHub repository). Case is preserved;
// compare with strings.EqualFold (GitHub owner and repository names are case-insensitive).
func canonicalGitHubRepo(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00") {
		return ""
	}
	if !strings.Contains(raw, "://") && !strings.HasPrefix(raw, "git@") && !strings.HasPrefix(strings.ToLower(raw), "github.com/") {
		raw = "repo:" + strings.Trim(raw, "/")
	}
	res, err := grants.ParseGitHubResource(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(res, "repo:")
}

// strictRequestedRepo is canonicalGitHubRepo for a repository an agent asks a credential for:
// exactly owner/name (optionally ".git", a github.com host or an https/ssh URL around it), never
// a deeper path ("owner/name/../other", "owner/name/tree/main") or a dot segment.
func strictRequestedRepo(raw string) string {
	raw = strings.TrimSpace(raw)
	path := raw
	switch {
	case strings.Contains(raw, "://"):
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		path = u.Path
	case strings.HasPrefix(raw, "git@github.com:"):
		path = strings.TrimPrefix(raw, "git@github.com:")
	case strings.HasPrefix(strings.ToLower(raw), "github.com/"):
		path = raw[len("github.com/"):]
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if len(parts) != 2 {
		return ""
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return ""
		}
	}
	return canonicalGitHubRepo(raw)
}

// --- per-turn mint limit ---

// Credential mints per turn: git asks once per remote operation (fetch + push + retries), so a
// turn that needs more than this in a minute is looping, not working.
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

// agentTurn is the agent turn behind a credential request: a turn token's thread and turn, or
// (local mode, where agents' CLI uses the owner's local secret) the acting-thread header's
// thread and its live turn. The turn must still be the thread's live turn: a token that outlives
// its turn by a few seconds, or a thread with nothing running, never mints.
func (s *Server) agentTurn(r *http.Request) (protocol.Thread, string, error) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	var th protocol.Thread
	turnID := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		if s.db == nil || p.ThreadID == "" || p.TurnID == "" {
			return protocol.Thread{}, "", db.ErrNotFound
		}
		t, err := s.db.GetThread(ctx, p.ThreadID)
		if err != nil || (t.WorkspaceID != "" && t.WorkspaceID != p.WorkspaceID) {
			return protocol.Thread{}, "", db.ErrNotFound
		}
		th, turnID = t, p.TurnID
	case auth.PrincipalLocalOwner:
		t, ok := s.actingThread(r)
		if !ok {
			return protocol.Thread{}, "", db.ErrNotFound
		}
		th = t
		if s.coordinator != nil {
			turnID = s.coordinator.ActiveTurnID(t.ID)
		}
		if turnID == "" {
			return protocol.Thread{}, "", errTurnEnded
		}
	default:
		return protocol.Thread{}, "", db.ErrNotFound
	}
	if s.coordinator == nil || s.coordinator.ActiveTurnID(th.ID) != turnID {
		return protocol.Thread{}, "", errTurnEnded
	}
	if turn, err := s.db.GetTurn(ctx, turnID); err != nil || turn.ThreadID != th.ID ||
		(turn.Status != protocol.TurnStatusRunning && turn.Status != protocol.TurnStatusQueued) {
		return protocol.Thread{}, "", errTurnEnded
	}
	return th, turnID, nil
}

// threadProjectRepo is the thread's project GitHub repository ("owner/name", "" when none).
func (s *Server) threadProjectRepo(ctx context.Context, th protocol.Thread) string {
	if s.db == nil || strings.TrimSpace(th.ProjectID) == "" {
		return ""
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if err != nil || (proj.WorkspaceID != "" && proj.WorkspaceID != th.WorkspaceID) {
		return ""
	}
	return canonicalGitHubRepo(proj.RepoURL)
}

// writeCredentialDenied answers a refused credential request. The body never carries token
// material, and the message is safe to show the agent (git prints it).
func writeCredentialDenied(w http.ResponseWriter, status int, code, msg string) {
	writeError(w, status, code, msg)
}

// botIdentityFor is the App bot identity when the workspace pushes as the App (nil otherwise).
func (s *Server) botIdentityFor(ctx context.Context, id repoIdentity) *githubapp.BotIdentity {
	if !id.UseApp || s.github == nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := s.github.BotIdentity(cctx)
	if err != nil {
		return nil
	}
	return &b
}
