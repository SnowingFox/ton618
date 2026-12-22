package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrRepoUnreachable: the person and the App don't both reach the repository. GitHub doesn't say
// which one is missing; CheckRepoAccess tells what can be known.
var ErrRepoUnreachable = errors.New("your GitHub account and the ton618 GitHub App don't both reach this repository")

type scopedTokenKey struct {
	userID, repo string
	write        bool
}

type scopedToken struct {
	parent      string // the user token it was narrowed from
	token       Token
	workspaceID string // where it was first asked for
}

// ScopedUserToken is the person's own access narrowed to one repository: the only GitHub token
// that is ever handed to a runtime or to git (TON-371). It reads, or with write pushes and opens
// pull requests, and nothing else. Errors: ErrNoUserToken, ErrReauthorize, ErrRepoUnreachable.
//
// A token is used again while GitHub accepts it. GitHub is asked every time, because it may have
// ended the token: it doesn't document whether refreshing the user token does, or whether these
// tokens count against the number a person may have. git can't ask for another one by itself.
func (p *Platform) ScopedUserToken(ctx context.Context, workspaceID, userID, ownerRepo string, write bool) (Token, GitHubUser, error) {
	owner, name, err := SplitRepo(ownerRepo)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	key := scopedTokenKey{userID: userID, repo: strings.ToLower(ownerRepo), write: write}
	if t, who, ok, err := p.reusableScopedToken(ctx, workspaceID, key); ok || err != nil {
		return t, who, err
	}
	// Threads that start together share one new token instead of using up the person's number.
	unlock, err := p.lockUser(ctx, "scope", userID)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	defer unlock()
	if t, who, ok, err := p.reusableScopedToken(ctx, workspaceID, key); ok || err != nil {
		return t, who, err
	}
	a, err := p.loadApp(ctx)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	// Asking as the person first tells a dead token from a repository they can't reach (GitHub
	// answers both alike below). It also keeps their token from being the least recently used one,
	// which GitHub ends first.
	parent, who, err := p.asUser(ctx, workspaceID, userID, func(token string) error {
		_, err := p.FetchUser(ctx, token)
		return err
	})
	if err != nil {
		return Token{}, who, err
	}
	perms := AgentReadPermissions(p.appPermissions(ctx, a))
	if write {
		perms = WritePermissions(p.appPermissions(ctx, a))
	}
	var resp struct {
		Token     string     `json:"token"`
		ExpiresAt *time.Time `json:"expires_at"`
	}
	err = p.call(ctx, http.MethodPost, fmt.Sprintf("%s/applications/%s/token/scoped", p.api, url.PathEscape(a.row.ClientID)), clientBasic(a),
		map[string]any{"access_token": parent.Value, "target": owner, "repositories": []string{name}, "permissions": perms}, &resp)
	if IsStatus(err, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusForbidden) {
		return Token{}, who, ErrRepoUnreachable
	}
	if err != nil {
		return Token{}, who, err
	}
	if resp.Token == "" {
		return Token{}, who, errors.New("github returned no scoped token")
	}
	t := Token{Value: resp.Token, ExpiresAt: parent.ExpiresAt}
	if resp.ExpiresAt != nil {
		t.ExpiresAt = resp.ExpiresAt.UTC()
	}
	p.keepScopedToken(key, scopedToken{parent: parent.Value, token: t, workspaceID: workspaceID})
	return t, who, nil
}

func (p *Platform) scopedUsable(s scopedToken) bool {
	return s.token.ExpiresAt.IsZero() || p.now().Add(TokenRefreshMargin).Before(s.token.ExpiresAt)
}

// reusableScopedToken is the kept token for key when it comes from the person's current user token
// and GitHub still accepts it. When GitHub can't be asked it counts as accepted: git asks next.
func (p *Platform) reusableScopedToken(ctx context.Context, workspaceID string, key scopedTokenKey) (Token, GitHubUser, bool, error) {
	parent, who, err := p.UserAccessToken(ctx, workspaceID, key.userID)
	if err != nil {
		return Token{}, who, false, err
	}
	p.users.mu.Lock()
	s, ok := p.users.scoped[key]
	p.users.mu.Unlock()
	if !ok || s.parent != parent.Value || !p.scopedUsable(s) {
		return Token{}, who, false, nil
	}
	base, err := p.repoBase(key.repo)
	if err != nil {
		return Token{}, who, false, err
	}
	if err := p.call(ctx, http.MethodGet, base, bearer(s.token.Value), nil, nil); IsStatus(err, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound) {
		p.ForgetScopedToken(s.token.Value)
		return Token{}, who, false, nil
	}
	return s.token, who, true, nil
}

// callWithToken is call with a token of ScopedUserToken. When GitHub ended that token since it was
// handed out, the same person gets a new one and the request is sent once more: a 401 means GitHub
// did nothing yet.
func (p *Platform) callWithToken(ctx context.Context, method, url, token string, body, out any) error {
	err := p.call(ctx, method, url, bearer(token), body, out)
	if token == "" || !IsStatus(err, http.StatusUnauthorized) {
		return err
	}
	p.users.mu.Lock()
	var key scopedTokenKey
	workspaceID := ""
	for k, s := range p.users.scoped {
		if s.token.Value == token {
			key, workspaceID = k, s.workspaceID
		}
	}
	p.users.mu.Unlock()
	if key.userID == "" {
		return err
	}
	p.ForgetScopedToken(token)
	fresh, _, rerr := p.ScopedUserToken(ctx, workspaceID, key.userID, key.repo, key.write)
	if rerr != nil {
		return rerr
	}
	return p.call(ctx, method, url, bearer(fresh.Value), body, out)
}

// ForgetScopedToken makes the next request get a new token: git was refused with this one.
func (p *Platform) ForgetScopedToken(value string) {
	p.users.mu.Lock()
	defer p.users.mu.Unlock()
	for k, s := range p.users.scoped {
		if s.token.Value == value {
			delete(p.users.scoped, k)
		}
	}
}

func (p *Platform) keepScopedToken(key scopedTokenKey, s scopedToken) {
	p.users.mu.Lock()
	defer p.users.mu.Unlock()
	if p.users.scoped == nil {
		p.users.scoped = map[scopedTokenKey]scopedToken{}
	}
	for k, old := range p.users.scoped {
		if !p.scopedUsable(old) {
			delete(p.users.scoped, k)
		}
	}
	p.users.scoped[key] = s
}

// forgetScopedTokens drops a person's scoped tokens (disconnected, reconnected or revoked).
func (p *Platform) forgetScopedTokens(userID string) {
	p.users.mu.Lock()
	defer p.users.mu.Unlock()
	for k := range p.users.scoped {
		if k.userID == userID {
			delete(p.users.scoped, k)
		}
	}
}
