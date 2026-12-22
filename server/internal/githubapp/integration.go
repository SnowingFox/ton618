package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Settings → Integrations → GitHub: the workspace's installations of the platform app, the
// repositories they reach and the signed-in user's connection.
//
// Security model: an installation is linked to a workspace only through a user token that can
// see it (GET /user/installations), never from an installation id the browser sends. Once
// linked, every member of that workspace may use the installation's repositories.

// RepoCacheTTL is how long an installation's repository list is reused.
const RepoCacheTTL = time.Minute

// Repo is a repository an installation can reach.
type Repo struct {
	FullName       string `json:"fullName"`
	Name           string `json:"name"`
	Owner          string `json:"owner"`
	Description    string `json:"description,omitempty"`
	Private        bool   `json:"private"`
	DefaultBranch  string `json:"defaultBranch"`
	HTMLURL        string `json:"htmlUrl"`
	CloneURL       string `json:"cloneUrl"`
	SSHURL         string `json:"sshUrl,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
	PushedAt       string `json:"pushedAt,omitempty"`
	InstallationID int64  `json:"installationId"`
}

type ghRepo struct {
	FullName string `json:"full_name"`
	Name     string `json:"name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Description   string `json:"description"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	HTMLURL       string `json:"html_url"`
	CloneURL      string `json:"clone_url"`
	SSHURL        string `json:"ssh_url"`
	UpdatedAt     string `json:"updated_at"`
	PushedAt      string `json:"pushed_at"`
	Permissions   struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

type repoCacheEntry struct {
	repos []Repo
	at    time.Time
}

// repoCache keeps installation repository lists for RepoCacheTTL (zero value usable).
type repoCache struct {
	mu      sync.Mutex
	entries map[int64]repoCacheEntry
}

func (p *Platform) repoCache() *repoCache { return &p.repos }

// ForgetRepos drops cached repository lists (all installations when ids is empty).
func (p *Platform) ForgetRepos(ids ...int64) {
	c := p.repoCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(ids) == 0 {
		c.entries = nil
		return
	}
	for _, id := range ids {
		delete(c.entries, id)
	}
}

// InstallationRepos lists the repositories an installation can reach (installation token,
// max 1000), cached for RepoCacheTTL. Callers must have checked the installation is linked to
// the caller's workspace.
func (p *Platform) InstallationRepos(ctx context.Context, installationID int64) ([]Repo, error) {
	c := p.repoCache()
	now := p.now()
	c.mu.Lock()
	if e, ok := c.entries[installationID]; ok && now.Sub(e.at) < RepoCacheTTL {
		c.mu.Unlock()
		return e.repos, nil
	}
	c.mu.Unlock()
	tok, err := p.InstallationToken(ctx, installationID, nil, nil)
	if err != nil {
		return nil, err
	}
	out := []Repo{}
	for page := 1; page <= 10; page++ {
		var list struct {
			TotalCount   int      `json:"total_count"`
			Repositories []ghRepo `json:"repositories"`
		}
		if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/installation/repositories?per_page=100&page=%d", p.api, page), bearer(tok.Value), nil, &list); err != nil {
			return nil, err
		}
		for _, g := range list.Repositories {
			out = append(out, repoFrom(g, installationID))
		}
		if len(list.Repositories) < 100 || len(out) >= list.TotalCount {
			break
		}
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[int64]repoCacheEntry{}
	}
	c.entries[installationID] = repoCacheEntry{repos: out, at: now}
	c.mu.Unlock()
	return out, nil
}

func repoFrom(g ghRepo, installationID int64) Repo {
	owner := g.Owner.Login
	if owner == "" {
		owner, _, _ = strings.Cut(g.FullName, "/")
	}
	clone := g.CloneURL
	if clone == "" && g.HTMLURL != "" {
		clone = g.HTMLURL + ".git"
	}
	return Repo{FullName: g.FullName, Name: g.Name, Owner: owner, Description: g.Description, Private: g.Private,
		DefaultBranch: g.DefaultBranch, HTMLURL: g.HTMLURL, CloneURL: clone, SSHURL: g.SSHURL,
		UpdatedAt: g.UpdatedAt, PushedAt: g.PushedAt, InstallationID: installationID}
}

// WorkspaceRepos lists the repositories of every live installation linked to the workspace
// (or only installationID when non-zero; db.ErrNotFound when the workspace didn't link it),
// most recently pushed first. An installation GitHub refuses is skipped; its error is returned
// only when nothing could be listed.
func (p *Platform) WorkspaceRepos(ctx context.Context, workspaceID string, installationID int64) ([]Repo, error) {
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	found := installationID == 0
	out := []Repo{}
	var firstErr error
	seen := map[string]bool{}
	for _, r := range rows {
		if installationID != 0 && r.InstallationID != installationID {
			continue
		}
		found = true
		if r.SuspendedAt != nil {
			continue
		}
		repos, err := p.InstallationRepos(ctx, r.InstallationID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, repo := range repos {
			key := strings.ToLower(repo.FullName)
			if !seen[key] {
				seen[key] = true
				out = append(out, repo)
			}
		}
	}
	if !found {
		return nil, db.ErrNotFound
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].PushedAt, out[j].PushedAt
		if a == "" {
			a = out[i].UpdatedAt
		}
		if b == "" {
			b = out[j].UpdatedAt
		}
		if a != b {
			return a > b
		}
		return strings.ToLower(out[i].FullName) < strings.ToLower(out[j].FullName)
	})
	return out, nil
}

// HasLiveInstallations reports whether the workspace linked at least one installation that
// isn't suspended.
func (p *Platform) HasLiveInstallations(ctx context.Context, workspaceID string) bool {
	if p.db == nil || !p.Configured(ctx) {
		return false
	}
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.SuspendedAt == nil {
			return true
		}
	}
	return false
}

// fetchInstallation reads one installation with the app JWT.
func (p *Platform) fetchInstallation(ctx context.Context, jwt string, id int64) (Installation, error) {
	var g ghInstallation
	if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/app/installations/%d", p.api, id), bearer(jwt), nil, &g); err != nil {
		return Installation{}, err
	}
	return g.toInstallation(), nil
}

// RefreshLinkedInstallations re-reads the installations the workspace already linked (app
// JWT): uninstalled ones are unlinked, suspension and repository selection are updated. It
// never links a new installation.
func (p *Platform) RefreshLinkedInstallations(ctx context.Context, workspaceID string) ([]Installation, error) {
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []Installation{}, nil
	}
	jwt, err := p.AppJWT(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Installation, 0, len(rows))
	for _, r := range rows {
		in, err := p.fetchInstallation(ctx, jwt, r.InstallationID)
		if IsStatus(err, http.StatusNotFound) {
			if _, err := p.db.DeleteGitHubInstallationForWorkspace(ctx, workspaceID, r.InstallationID); err != nil {
				return nil, err
			}
			_ = p.markAppAccount(ctx, workspaceID, r.AccountLogin, "needs_reconnect")
			p.ForgetRepos(r.InstallationID)
			continue
		}
		if err != nil {
			return nil, err
		}
		if in.RepositorySelection == "selected" && in.SuspendedAt == nil {
			tok, err := p.InstallationToken(ctx, in.ID, nil, nil)
			if err != nil {
				return nil, err
			}
			if in.Repositories, err = p.listRepos(ctx, p.api+"/installation/repositories", bearer(tok.Value)); err != nil {
				return nil, err
			}
		}
		p.ForgetRepos(in.ID)
		out = append(out, in)
	}
	if err := p.storeInstallations(ctx, workspaceID, out, "", false); err != nil {
		return nil, err
	}
	return out, nil
}

// RefreshInstallationEverywhere refreshes one installation in every workspace that linked it
// (webhook: repositories added or removed, permissions accepted).
func (p *Platform) RefreshInstallationEverywhere(ctx context.Context, installationID int64) error {
	p.ForgetRepos(installationID)
	wss, err := p.db.GitHubInstallationWorkspaces(ctx, installationID)
	if err != nil || len(wss) == 0 {
		return err
	}
	jwt, err := p.AppJWT(ctx)
	if err != nil {
		return err
	}
	in, err := p.fetchInstallation(ctx, jwt, installationID)
	if IsStatus(err, http.StatusNotFound) {
		return p.RemoveInstallationEverywhere(ctx, installationID)
	}
	if err != nil {
		return err
	}
	if in.RepositorySelection == "selected" && in.SuspendedAt == nil {
		tok, err := p.InstallationToken(ctx, in.ID, nil, nil)
		if err != nil {
			return err
		}
		if in.Repositories, err = p.listRepos(ctx, p.api+"/installation/repositories", bearer(tok.Value)); err != nil {
			return err
		}
	}
	for _, ws := range wss {
		if err := p.storeInstallations(ctx, ws, []Installation{in}, "", false); err != nil {
			return err
		}
	}
	return nil
}

// RemoveInstallationEverywhere unlinks an uninstalled installation from every workspace.
func (p *Platform) RemoveInstallationEverywhere(ctx context.Context, installationID int64) error {
	wss, err := p.db.GitHubInstallationWorkspaces(ctx, installationID)
	if err != nil {
		return err
	}
	for _, ws := range wss {
		rows, _ := p.db.ListGitHubInstallations(ctx, ws)
		for _, r := range rows {
			if r.InstallationID == installationID {
				_ = p.markAppAccount(ctx, ws, r.AccountLogin, "needs_reconnect")
			}
		}
	}
	p.ForgetRepos(installationID)
	p.forgetInstallationTokens(installationID)
	return p.db.DeleteGitHubInstallation(ctx, installationID)
}

// SetInstallationSuspended records a suspension (or its end) in every workspace.
func (p *Platform) SetInstallationSuspended(ctx context.Context, installationID int64, suspended bool) error {
	var at *time.Time
	if suspended {
		now := p.now()
		at = &now
		p.forgetInstallationTokens(installationID)
	}
	p.ForgetRepos(installationID)
	return p.db.SetGitHubInstallationSuspended(ctx, installationID, at)
}

// UnlinkInstallation removes an installation from one workspace (it stays installed on GitHub).
// db.ErrNotFound when the workspace hadn't linked it.
func (p *Platform) UnlinkInstallation(ctx context.Context, workspaceID string, installationID int64) error {
	rows, err := p.db.ListGitHubInstallations(ctx, workspaceID)
	if err != nil {
		return err
	}
	login := ""
	for _, r := range rows {
		if r.InstallationID == installationID {
			login = r.AccountLogin
		}
	}
	ok, err := p.db.DeleteGitHubInstallationForWorkspace(ctx, workspaceID, installationID)
	if err != nil {
		return err
	}
	if !ok {
		return db.ErrNotFound
	}
	if login != "" {
		_ = p.markAppAccount(ctx, workspaceID, login, "disabled")
	}
	return nil
}

func (p *Platform) forgetInstallationTokens(installationID int64) {
	prefix := fmt.Sprintf("%d|", installationID)
	p.mu.Lock()
	for k := range p.instTokens {
		if strings.HasPrefix(k, prefix) {
			delete(p.instTokens, k)
		}
	}
	p.mu.Unlock()
}

// UserConnection is the signed-in user's stored GitHub connection.
type UserConnection struct {
	GitHubID int64
	Login    string
	// Stale means the token can't be used any more (expired with no refresh token, or a
	// refresh was refused): the user must connect again.
	Stale bool
}

// UserConnectionStatus reads the user's stored token without calling GitHub (nil when the user
// never connected or disconnected).
func (p *Platform) UserConnectionStatus(ctx context.Context, workspaceID, userID string) (*UserConnection, error) {
	if p.db == nil || userID == "" {
		return nil, nil
	}
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := p.now()
	c := &UserConnection{GitHubID: row.GitHubID, Login: row.GitHubLogin}
	if row.ExpiresAt != nil && !now.Before(*row.ExpiresAt) &&
		(len(row.RefreshTokenEnc) == 0 || (row.RefreshExpiresAt != nil && !now.Before(*row.RefreshExpiresAt))) {
		c.Stale = true
	}
	if accts, err := p.db.ListConnectorAccounts(ctx, workspaceID, "github"); err == nil {
		for _, a := range accts {
			if a.Source == SourceUser && a.OwnerUserID == userID && strings.EqualFold(a.AccountLabel, UserAccountLabel(row.GitHubLogin)) && a.Status == "needs_reconnect" {
				c.Stale = true
			}
		}
	}
	return c, nil
}

// InstallationManageURL is where an account admin changes an installation's repositories.
func (p *Platform) InstallationManageURL(accountLogin, accountType string, installationID int64) string {
	if strings.EqualFold(accountType, "Organization") {
		return fmt.Sprintf("%s/organizations/%s/settings/installations/%d", p.web, url.PathEscape(accountLogin), installationID)
	}
	return fmt.Sprintf("%s/settings/installations/%d", p.web, installationID)
}

// RepoBranches lists a repository's branches through the installation linked to the workspace
// (default branch first). db.ErrNotFound when no linked installation covers the repository.
func (p *Platform) RepoBranches(ctx context.Context, workspaceID, ownerRepo string) (string, []string, error) {
	tok, _, err := p.RepoToken(ctx, workspaceID, ownerRepo, false)
	if err != nil {
		return "", nil, err
	}
	owner, name, _ := strings.Cut(ownerRepo, "/")
	base := fmt.Sprintf("%s/repos/%s/%s", p.api, url.PathEscape(owner), url.PathEscape(name))
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := p.call(ctx, http.MethodGet, base, bearer(tok.Value), nil, &repo); err != nil {
		return "", nil, err
	}
	branches := []string{}
	if repo.DefaultBranch != "" {
		branches = append(branches, repo.DefaultBranch)
	}
	for page := 1; page <= 5; page++ {
		var list []struct {
			Name string `json:"name"`
		}
		if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/branches?per_page=100&page=%d", base, page), bearer(tok.Value), nil, &list); err != nil {
			return "", nil, err
		}
		for _, b := range list {
			if b.Name != "" && b.Name != repo.DefaultBranch {
				branches = append(branches, b.Name)
			}
		}
		if len(list) < 100 {
			break
		}
	}
	return repo.DefaultBranch, branches, nil
}
