package githubapp

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// refreshTimeout bounds one refresh, including the wait for another server that is refreshing
// the same person's token.
const refreshTimeout = 45 * time.Second

// refreshTokenGone: the stored refresh token is missing or past its own expiry.
const refreshTokenGone = "refresh_token_expired"

// userTokenState is what this process keeps per connected person (zero value usable).
type userTokenState struct {
	mu     sync.Mutex
	locks  map[string]*sync.Mutex
	scoped map[scopedTokenKey]scopedToken
}

func (p *Platform) userLock(userID string) *sync.Mutex {
	u := &p.users
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.locks == nil {
		u.locks = map[string]*sync.Mutex{}
	}
	if u.locks[userID] == nil {
		u.locks[userID] = &sync.Mutex{}
	}
	return u.locks[userID]
}

// sealUserToken is the stored form of a user's token pair.
func (p *Platform) sealUserToken(userID string, u GitHubUser, t UserToken) (db.UserGitHubTokenRow, error) {
	row := db.UserGitHubTokenRow{UserID: userID, GitHubID: u.ID, GitHubLogin: u.Login, ExpiresAt: t.ExpiresAt, RefreshExpiresAt: t.RefreshExpiresAt}
	var err error
	if row.AccessTokenEnc, err = p.box.Seal([]byte(t.AccessToken), userAAD(userID)); err != nil {
		return row, err
	}
	if t.RefreshToken != "" {
		row.RefreshTokenEnc, err = p.box.Seal([]byte(t.RefreshToken), userAAD(userID))
	}
	return row, err
}

// openUserToken is the row's access token when it is still good for TokenRefreshMargin.
func (p *Platform) openUserToken(row db.UserGitHubTokenRow) (Token, bool, error) {
	if row.ExpiresAt != nil && !p.now().Add(TokenRefreshMargin).Before(*row.ExpiresAt) {
		return Token{}, false, nil
	}
	access, err := p.box.Open(row.AccessTokenEnc, userAAD(row.UserID))
	if err != nil {
		return Token{}, false, err
	}
	t := Token{Value: string(access)}
	if row.ExpiresAt != nil {
		t.ExpiresAt = *row.ExpiresAt
	}
	return t, true, nil
}

// UserAccessToken returns a usable access token for a connected person, refreshing it (and
// storing the new pair) when it expires within TokenRefreshMargin. ErrNoUserToken when they never
// connected; ErrReauthorize when the refresh token is gone or rejected (their github_user account
// is then marked needs_reconnect).
func (p *Platform) UserAccessToken(ctx context.Context, workspaceID, userID string) (Token, GitHubUser, error) {
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return Token{}, GitHubUser{}, ErrNoUserToken
	}
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	if p.box == nil {
		return Token{}, GitHubUser{}, errors.New("no secret key configured")
	}
	who := GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}
	if t, ok, err := p.openUserToken(row); err != nil || ok {
		return t, who, err
	}
	l := p.userLock(userID)
	l.Lock()
	defer l.Unlock()
	t, err := p.refreshUserToken(ctx, workspaceID, userID)
	return t, who, err
}

// refreshUserToken replaces a person's token pair under its row lock. GitHub ends the old pair as
// soon as it answers, so a refresh that started is finished and stored even when the caller went
// away.
func (p *Platform) refreshUserToken(ctx context.Context, workspaceID, userID string) (Token, error) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	var (
		out     Token
		who     GitHubUser
		refused string // GitHub's reason for refusing the refresh token
	)
	err := p.db.ReplaceUserGitHubToken(rctx, userID, func(row db.UserGitHubTokenRow) (*db.UserGitHubTokenRow, error) {
		who = GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}
		// Another server may have refreshed it while this one waited for the row.
		t, ok, err := p.openUserToken(row)
		if err != nil || ok {
			out = t
			return nil, err
		}
		if len(row.RefreshTokenEnc) == 0 || (row.RefreshExpiresAt != nil && !p.now().Before(*row.RefreshExpiresAt)) {
			refused = refreshTokenGone
			return nil, ErrReauthorize
		}
		refresh, err := p.box.Open(row.RefreshTokenEnc, userAAD(userID))
		if err != nil {
			return nil, err
		}
		fresh, err := p.refresh(rctx, string(refresh))
		var oe *OAuthError
		if errors.As(err, &oe) {
			refused = oe.Code
			return nil, ErrReauthorize
		}
		if err != nil {
			return nil, err
		}
		out = Token{Value: fresh.AccessToken}
		if fresh.ExpiresAt != nil {
			out.ExpiresAt = *fresh.ExpiresAt
		}
		next, err := p.sealUserToken(userID, who, fresh)
		return &next, err
	})
	switch {
	case errors.Is(err, db.ErrNotFound):
		return Token{}, ErrNoUserToken
	case errors.Is(err, ErrReauthorize):
		// A server from before the row lock may have spent the refresh token and be about to store
		// the new pair: that pair is good, and the person is still connected.
		if refused != refreshTokenGone {
			if t, ok := p.pairStoredMeanwhile(rctx, userID); ok {
				return t, nil
			}
		}
		p.endUserConnection(rctx, workspaceID, userID, who, "")
		p.audit(workspaceID, "user", userID, "github.token_refresh", "error", map[string]any{"error": refused})
		return Token{}, ErrReauthorize
	case err != nil:
		return Token{}, err
	}
	if out.Value != "" {
		p.audit(workspaceID, "user", userID, "github.token_refresh", "allowed", map[string]any{"login": who.Login})
	}
	return out, nil
}

// pairStoredMeanwhile looks a few times for a usable pair stored by another server.
func (p *Platform) pairStoredMeanwhile(ctx context.Context, userID string) (Token, bool) {
	for i := 0; i < 4; i++ {
		if row, err := p.db.GetUserGitHubToken(ctx, userID); err == nil {
			if t, ok, err := p.openUserToken(row); err == nil && ok {
				return t, true
			}
		}
		select {
		case <-ctx.Done():
			return Token{}, false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return Token{}, false
}

// endUserConnection records that a person must connect again. The token belongs to the person, not
// to a workspace, so the stored pair itself is voided: every workspace then shows "Reconnect
// needed". dead limits it to a pair whose access token is that value ("" = any pair that is no
// longer usable), so a pair stored in the meantime survives.
func (p *Platform) endUserConnection(ctx context.Context, workspaceID, userID string, who GitHubUser, dead string) {
	_ = p.db.ReplaceUserGitHubToken(ctx, userID, func(row db.UserGitHubTokenRow) (*db.UserGitHubTokenRow, error) {
		t, usable, err := p.openUserToken(row)
		if err != nil || (usable && t.Value != dead) {
			return nil, err
		}
		now := p.now()
		row.RefreshTokenEnc, row.RefreshExpiresAt, row.ExpiresAt = nil, nil, &now
		return &row, nil
	})
	p.forgetScopedTokens(userID)
	if workspaceID != "" { // a webhook names the person only
		_ = p.upsertUserAccount(ctx, workspaceID, userID, who.ID, who.Login, "needs_reconnect")
	}
}
