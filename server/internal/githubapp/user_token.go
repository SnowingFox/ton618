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
	locks  map[string]chan struct{}
	scoped map[scopedTokenKey]scopedToken
}

// lockUser lets one request at a time do kind of work for a person. Who waits gives up with ctx: a
// GitHub that doesn't answer must not make them queue for each other's timeouts.
func (p *Platform) lockUser(ctx context.Context, kind, userID string) (unlock func(), err error) {
	key := kind + "\x00" + userID
	u := &p.users
	u.mu.Lock()
	if u.locks == nil {
		u.locks = map[string]chan struct{}{}
	}
	if u.locks[key] == nil {
		u.locks[key] = make(chan struct{}, 1)
	}
	l := u.locks[key]
	u.mu.Unlock()
	select {
	case l <- struct{}{}:
		return func() { <-l }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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

// connectedAccount is the GitHub account a person connected, also when they have to reconnect it.
func (p *Platform) connectedAccount(ctx context.Context, userID string) (GitHubUser, error) {
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return GitHubUser{}, ErrNoUserToken
	}
	return GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}, err
}

// userAccessToken is a connected person's current access token and the account it belongs to. It is
// renewed (and the new pair stored) when it expires within TokenRefreshMargin, or is dead: a token
// GitHub refused although it hasn't expired ("" = none). GitHub also ends tokens of people who are
// still connected, because it allows a limited number. ErrNoUserToken when they never connected;
// ErrReauthorize when the refresh token is gone or refused.
func (p *Platform) userAccessToken(ctx context.Context, workspaceID, userID, dead string) (Token, GitHubUser, error) {
	if p.box == nil {
		return Token{}, GitHubUser{}, errors.New("no secret key configured")
	}
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return Token{}, GitHubUser{}, ErrNoUserToken
	}
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	if t, ok, err := p.openUserToken(row); err != nil || (ok && t.Value != dead) {
		return t, GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}, err
	}
	// Nobody waits longer than ctx: the refresh goes on without them, and its pair is there for
	// whoever asks next.
	type answer struct {
		token   Token
		account GitHubUser
		err     error
	}
	done := make(chan answer, 1)
	go func() {
		t, account, err := p.renewUserToken(ctx, workspaceID, userID, dead)
		done <- answer{t, account, err}
	}()
	select {
	case a := <-done:
		return a.token, a.account, a.err
	case <-ctx.Done():
		return Token{}, GitHubUser{}, ctx.Err()
	}
}

// renewUserToken replaces a person's token pair under its row lock. GitHub ends the old pair as
// soon as it answers, so a refresh that started is finished and stored even when the caller went
// away. The account is the one of the row the token came from, never of an earlier read.
func (p *Platform) renewUserToken(ctx context.Context, workspaceID, userID, dead string) (Token, GitHubUser, error) {
	unlock, err := p.lockUser(ctx, "refresh", userID)
	if err != nil {
		return Token{}, GitHubUser{}, err
	}
	defer unlock()
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refreshTimeout)
	defer cancel()
	var (
		out     Token
		who     GitHubUser
		refused string // GitHub's reason for refusing the refresh token
		renewed bool
	)
	good := func(row db.UserGitHubTokenRow) (Token, bool, error) {
		t, ok, err := p.openUserToken(row)
		return t, ok && t.Value != dead, err
	}
	err = p.db.ReplaceUserGitHubToken(rctx, userID, func(row db.UserGitHubTokenRow) (*db.UserGitHubTokenRow, error) {
		who = GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}
		// Another server may have refreshed it while this one waited for the row.
		t, ok, err := good(row)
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
		renewed = true
		next, err := p.sealUserToken(userID, who, fresh)
		return &next, err
	})
	switch {
	case errors.Is(err, db.ErrNotFound):
		return Token{}, GitHubUser{}, ErrNoUserToken
	case errors.Is(err, ErrReauthorize):
		// A server from before the row lock may have spent the refresh token and be about to store
		// the new pair: that pair is good, and the person is still connected.
		if refused != refreshTokenGone {
			if t, account, ok := p.pairStoredMeanwhile(rctx, userID, good); ok {
				return t, account, nil
			}
		}
		p.endUserConnection(rctx, workspaceID, userID, who, dead)
		p.audit(workspaceID, "user", userID, "github.token_refresh", "error", map[string]any{"error": refused})
		return Token{}, who, ErrReauthorize
	case err != nil:
		return Token{}, who, err
	}
	if renewed {
		p.audit(workspaceID, "user", userID, "github.token_refresh", "allowed", map[string]any{"login": who.Login})
	}
	return out, who, nil
}

// pairStoredMeanwhile looks a few times for a usable pair stored by another server.
func (p *Platform) pairStoredMeanwhile(ctx context.Context, userID string, good func(db.UserGitHubTokenRow) (Token, bool, error)) (Token, GitHubUser, bool) {
	for i := 0; i < 4; i++ {
		if row, err := p.db.GetUserGitHubToken(ctx, userID); err == nil {
			if t, ok, err := good(row); err == nil && ok {
				return t, GitHubUser{ID: row.GitHubID, Login: row.GitHubLogin}, true
			}
		}
		select {
		case <-ctx.Done():
			return Token{}, GitHubUser{}, false
		case <-time.After(250 * time.Millisecond):
		}
	}
	return Token{}, GitHubUser{}, false
}

// endUserConnection records that a person must connect again. The token belongs to the person, not
// to a workspace, so the stored pair itself is voided: every workspace then shows "Reconnect
// needed". dead limits it to a pair whose access token is that value ("" = any pair that is no
// longer usable), so a pair stored in the meantime survives.
func (p *Platform) endUserConnection(ctx context.Context, workspaceID, userID string, who GitHubUser, dead string) {
	ended := false
	_ = p.db.ReplaceUserGitHubToken(ctx, userID, func(row db.UserGitHubTokenRow) (*db.UserGitHubTokenRow, error) {
		t, usable, err := p.openUserToken(row)
		if err != nil || (usable && t.Value != dead) {
			return nil, err
		}
		ended = true
		now := p.now()
		row.RefreshTokenEnc, row.RefreshExpiresAt, row.ExpiresAt = nil, nil, &now
		return &row, nil
	})
	if !ended {
		return
	}
	p.forgetScopedTokens(userID)
	if workspaceID != "" { // a webhook names the person only
		_ = p.upsertUserAccount(ctx, workspaceID, userID, who.ID, who.Login, "needs_reconnect")
	}
}
