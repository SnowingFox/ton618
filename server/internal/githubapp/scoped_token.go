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
	parent  string // the user token it was narrowed from
	token   Token
	checked time.Time // when GitHub last confirmed that it reaches the repository
}

// scopedTokenRecheck is how long a cached token is trusted before GitHub is asked again whether
// it still reaches its repository, so that lost access is noticed within minutes.
const scopedTokenRecheck = 5 * time.Minute

// ScopedUserToken is the person's own access narrowed to one repository: the only GitHub token
// that is ever handed to a runtime or to git (TON-371). It reads, or with write pushes and opens
// pull requests, and nothing else. Errors: ErrNoUserToken, ErrReauthorize, ErrRepoUnreachable.
//
// Tokens are reused until TokenRefreshMargin before they expire, and only while the user token
// they came from is the current one: GitHub doesn't document whether refreshing it ends them.
func (p *Platform) ScopedUserToken(ctx context.Context, workspaceID, userID, ownerRepo string, write bool) (Token, GitHubUser, error) {
	owner, name, err := SplitRepo(ownerRepo)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	parent, who, err := p.UserAccessToken(ctx, workspaceID, userID)
	if err != nil {
		return Token{}, who, err
	}
	key := scopedTokenKey{userID: userID, repo: strings.ToLower(ownerRepo), write: write}
	if t, ok := p.reusableScopedToken(ctx, key, parent.Value); ok {
		return t, who, nil
	}
	a, err := p.loadApp(ctx)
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
		// A revoked user token is refused the same way as a repository it can't reach.
		if _, uerr := p.FetchUser(ctx, parent.Value); IsStatus(uerr, http.StatusUnauthorized) {
			p.endUserConnection(ctx, workspaceID, userID, who, parent.Value)
			return Token{}, who, ErrReauthorize
		}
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
	p.keepScopedToken(key, scopedToken{parent: parent.Value, token: t, checked: p.now()})
	return t, who, nil
}

func (p *Platform) scopedUsable(s scopedToken) bool {
	return s.token.ExpiresAt.IsZero() || p.now().Add(TokenRefreshMargin).Before(s.token.ExpiresAt)
}

func (p *Platform) reusableScopedToken(ctx context.Context, key scopedTokenKey, parent string) (Token, bool) {
	p.users.mu.Lock()
	s, ok := p.users.scoped[key]
	p.users.mu.Unlock()
	if !ok || s.parent != parent || !p.scopedUsable(s) {
		return Token{}, false
	}
	if p.now().Sub(s.checked) < scopedTokenRecheck {
		return s.token, true
	}
	base, err := p.repoBase(key.repo)
	if err != nil || p.call(ctx, http.MethodGet, base, bearer(s.token.Value), nil, nil) != nil {
		return Token{}, false
	}
	s.checked = p.now()
	p.keepScopedToken(key, s)
	return s.token, true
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
