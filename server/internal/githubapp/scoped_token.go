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

// ErrTokenRefused: GitHub refused a repository token and the new one too, or a question made as many as
// it may (Person.AtMost). It is an ErrRepoUnreachable.
var ErrTokenRefused = fmt.Errorf("%w: GitHub refused a new token too", ErrRepoUnreachable)

type scopedTokenKey struct {
	userID, repo string
	write        bool
}

type scopedToken struct {
	parent string // the user token it was narrowed from
	token  Token
}

// repoToken is the person's token narrowed to x's repository, other than dead ("" = none). A kept one
// is used again while it comes from their current user token, so that ton618 isn't what reaches the
// number of tokens GitHub allows a person. Requests that were refused with the same token share the
// next one. ErrRepoUnreachable when GitHub gives none.
func (x *Person) repoToken(ctx context.Context, dead string) (Token, error) {
	if dead != "" {
		x.p.forgetScopedToken(dead)
	}
	if t, ok, err := x.keptToken(ctx); ok || err != nil {
		return t, err
	}
	unlock, err := x.p.lockUser(ctx, "scope", x.userID)
	if err != nil {
		return Token{}, err
	}
	defer unlock()
	if t, ok, err := x.keptToken(ctx); ok || err != nil {
		return t, err
	}
	return x.narrow(ctx)
}

func (x *Person) keptToken(ctx context.Context) (Token, bool, error) {
	parent, err := x.accountToken(ctx, "")
	if err != nil {
		return Token{}, false, err
	}
	x.p.users.mu.Lock()
	s, ok := x.p.users.scoped[x.scopedKey()]
	x.p.users.mu.Unlock()
	return s.token, ok && s.parent == parent.Value && x.p.scopedUsable(s), nil
}

func (x *Person) scopedKey() scopedTokenKey {
	return scopedTokenKey{userID: x.userID, repo: strings.ToLower(x.repo), write: x.write}
}

// narrow asks GitHub for a token for x's repository only.
func (x *Person) narrow(ctx context.Context) (Token, error) {
	p := x.p
	if x.left != nil && x.left.Load() <= 0 {
		return Token{}, ErrTokenRefused
	}
	owner, name, err := SplitRepo(x.repo)
	if err != nil {
		return Token{}, err
	}
	a, err := p.loadApp(ctx)
	if err != nil {
		return Token{}, err
	}
	perms := AgentReadPermissions(p.appPermissions(ctx, a))
	if x.write {
		perms = WritePermissions(p.appPermissions(ctx, a))
	}
	all := x.Only("", false)
	// Using their own token first keeps it from being the least recently used one, which GitHub ends
	// first.
	_, parent, err := all.whoAmI(ctx)
	if err != nil {
		return Token{}, err
	}
	for range 2 {
		var resp struct {
			Token     string     `json:"token"`
			ExpiresAt *time.Time `json:"expires_at"`
		}
		err = p.call(ctx, http.MethodPost, fmt.Sprintf("%s/applications/%s/token/scoped", p.api, url.PathEscape(a.row.ClientID)), clientBasic(a),
			map[string]any{"access_token": parent.Value, "target": owner, "repositories": []string{name}, "permissions": perms}, &resp)
		if IsStatus(err, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusForbidden) {
			// GitHub answers the same for a user token it ended meanwhile. Then there is a new one.
			_, now, err := all.whoAmI(ctx)
			if err != nil {
				return Token{}, err
			}
			if now.Value == parent.Value {
				return Token{}, ErrRepoUnreachable
			}
			parent = now
			continue
		}
		if err != nil {
			return Token{}, err
		}
		if resp.Token == "" {
			return Token{}, errors.New("github returned no scoped token")
		}
		t := Token{Value: resp.Token, ExpiresAt: parent.ExpiresAt}
		if resp.ExpiresAt != nil {
			t.ExpiresAt = resp.ExpiresAt.UTC()
		}
		if x.left != nil {
			x.left.Add(-1)
		}
		p.keepScopedToken(x.scopedKey(), scopedToken{parent: parent.Value, token: t})
		return t, nil
	}
	return Token{}, ErrRepoUnreachable
}

func (p *Platform) scopedUsable(s scopedToken) bool {
	return s.token.ExpiresAt.IsZero() || p.now().Add(TokenRefreshMargin).Before(s.token.ExpiresAt)
}

// forgetScopedToken drops a token GitHub refused.
func (p *Platform) forgetScopedToken(value string) {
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
