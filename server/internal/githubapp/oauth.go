package githubapp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// --- OAuth web flow (Sign in with GitHub) ---

// formBody marks a request body as form values.
type formBody struct{ url.Values }

// PKCEChallenge returns the S256 code challenge for verifier.
func PKCEChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return b64url(sum[:])
}

// NewPKCEVerifier returns a random 43+ character code verifier.
func NewPKCEVerifier() string { return b64url([]byte(randomHex(32))) }

// AuthorizeURL is where the browser goes to sign in (GitHub's web application flow, with
// PKCE S256).
func (p *Platform) AuthorizeURL(ctx context.Context, redirectURI, state, verifier string) (string, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("client_id", a.row.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", PKCEChallenge(verifier))
	q.Set("code_challenge_method", "S256")
	q.Set("allow_signup", "true")
	return p.web + "/login/oauth/authorize?" + q.Encode(), nil
}

// UserToken is a user-to-server token pair.
type UserToken struct {
	AccessToken      string
	RefreshToken     string
	ExpiresAt        *time.Time
	RefreshExpiresAt *time.Time
}

type oauthTokenResponse struct {
	AccessToken           string `json:"access_token"`
	RefreshToken          string `json:"refresh_token"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
	Error                 string `json:"error"`
	ErrorDescription      string `json:"error_description"`
}

func (p *Platform) oauthToken(ctx context.Context, form url.Values) (UserToken, error) {
	var resp oauthTokenResponse
	// GitHub answers OAuth errors with 200 and an error field.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.web+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return UserToken{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", userAgent)
	res, err := p.http.Do(req)
	if err != nil {
		return UserToken{}, fmt.Errorf("github oauth: %w", err)
	}
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(&resp); err != nil {
		return UserToken{}, fmt.Errorf("github oauth: decode: %w (status %d)", err, res.StatusCode)
	}
	if resp.Error != "" {
		return UserToken{}, &OAuthError{Code: resp.Error, Description: resp.ErrorDescription}
	}
	if res.StatusCode != http.StatusOK || resp.AccessToken == "" {
		return UserToken{}, fmt.Errorf("github oauth: no access token (status %d)", res.StatusCode)
	}
	now := p.now()
	t := UserToken{AccessToken: resp.AccessToken, RefreshToken: resp.RefreshToken}
	if resp.ExpiresIn > 0 {
		t.ExpiresAt = timePtr(now.Add(time.Duration(resp.ExpiresIn) * time.Second))
	}
	if resp.RefreshTokenExpiresIn > 0 {
		t.RefreshExpiresAt = timePtr(now.Add(time.Duration(resp.RefreshTokenExpiresIn) * time.Second))
	}
	return t, nil
}

// OAuthError is GitHub's OAuth error (bad_verification_code, bad_refresh_token, ...).
type OAuthError struct {
	Code        string
	Description string
}

func (e *OAuthError) Error() string {
	if e.Description != "" {
		return "github oauth: " + e.Code + ": " + e.Description
	}
	return "github oauth: " + e.Code
}

// ExchangeCode trades an authorization code (+ PKCE verifier) for a user token.
func (p *Platform) ExchangeCode(ctx context.Context, code, redirectURI, verifier string) (UserToken, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return UserToken{}, err
	}
	form := url.Values{}
	form.Set("client_id", a.row.ClientID)
	form.Set("client_secret", a.clientSecret)
	form.Set("code", code)
	if redirectURI != "" {
		form.Set("redirect_uri", redirectURI)
	}
	if verifier != "" {
		form.Set("code_verifier", verifier)
	}
	return p.oauthToken(ctx, form)
}

// refresh trades a refresh token for a new pair.
func (p *Platform) refresh(ctx context.Context, refreshToken string) (UserToken, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return UserToken{}, err
	}
	form := url.Values{}
	form.Set("client_id", a.row.ClientID)
	form.Set("client_secret", a.clientSecret)
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	return p.oauthToken(ctx, form)
}

// GitHubUser is GET /user.
type GitHubUser struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	AvatarURL string `json:"avatar_url"`
}

// NoReplyEmail is GitHub's private commit email for a user.
func (u GitHubUser) NoReplyEmail() string { return NoReplyEmail(u.ID, u.Login) }

// NoReplyEmail is <id>+<login>@users.noreply.github.com.
func NoReplyEmail(id int64, login string) string {
	return fmt.Sprintf("%d+%s@users.noreply.github.com", id, login)
}

// FetchUser returns the user a token belongs to.
func (p *Platform) FetchUser(ctx context.Context, token string) (GitHubUser, error) {
	var u GitHubUser
	err := p.call(ctx, http.MethodGet, p.api+"/user", bearer(token), nil, &u)
	if err == nil && (u.ID == 0 || u.Login == "") {
		err = errors.New("github /user returned no account")
	}
	return u, err
}

// PrimaryEmail returns the user's primary verified email ("" when the app may not read
// emails or none is verified).
func (p *Platform) PrimaryEmail(ctx context.Context, token string) string {
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := p.call(ctx, http.MethodGet, p.api+"/user/emails", bearer(token), nil, &emails); err != nil {
		return ""
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return e.Email
		}
	}
	return ""
}

// OrgMember reports whether the token's user is an active member of org.
func (p *Platform) OrgMember(ctx context.Context, token, org string) bool {
	var m struct {
		State string `json:"state"`
	}
	err := p.call(ctx, http.MethodGet, p.api+"/user/memberships/orgs/"+url.PathEscape(org), bearer(token), nil, &m)
	return err == nil && m.State == "active"
}

// --- stored user tokens ---

func userAAD(userID string) []byte { return []byte("user_github_tokens/" + userID) }

// SaveUserToken seals and stores a user's token pair, and records the user's github_user
// connector account (label user:<login>) so the broker can pick it.
func (p *Platform) SaveUserToken(ctx context.Context, workspaceID, userID string, u GitHubUser, t UserToken) error {
	if p.box == nil {
		return errors.New("no secret key configured: can't store GitHub tokens")
	}
	access, err := p.box.Seal([]byte(t.AccessToken), userAAD(userID))
	if err != nil {
		return err
	}
	var refresh []byte
	if t.RefreshToken != "" {
		if refresh, err = p.box.Seal([]byte(t.RefreshToken), userAAD(userID)); err != nil {
			return err
		}
	}
	if err := p.db.SaveUserGitHubToken(ctx, db.UserGitHubTokenRow{
		UserID: userID, GitHubID: u.ID, GitHubLogin: u.Login, AccessTokenEnc: access, RefreshTokenEnc: refresh,
		ExpiresAt: t.ExpiresAt, RefreshExpiresAt: t.RefreshExpiresAt,
	}); err != nil {
		return err
	}
	return p.upsertUserAccount(ctx, workspaceID, userID, u.ID, u.Login, "connected")
}

func (p *Platform) upsertUserAccount(ctx context.Context, workspaceID, userID string, githubID int64, login, status string) error {
	now := p.now()
	_, err := p.db.UpsertConnectorAccount(ctx, db.ConnectorAccountRow{
		WorkspaceID: workspaceID, Connector: "github", AccountLabel: UserAccountLabel(login), Source: SourceUser,
		OwnerUserID: userID, Status: status, Scopes: []string{}, LastCheckedAt: &now,
		Metadata: map[string]any{"userId": userID, "githubId": githubID, "login": login},
	})
	return err
}

func (p *Platform) userLock(userID string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.userLocks[userID]
	if l == nil {
		l = &sync.Mutex{}
		p.userLocks[userID] = l
	}
	return l
}

// UserAccessToken returns a usable access token for a signed-in user, refreshing it (and
// storing the new pair) when it expires within TokenRefreshMargin. ErrNoUserToken when the
// user never signed in; ErrReauthorize when the refresh token is gone or rejected (the
// user's github_user account is then marked needs_reconnect).
func (p *Platform) UserAccessToken(ctx context.Context, workspaceID, userID string) (Token, GitHubUser, error) {
	l := p.userLock(userID)
	l.Lock()
	defer l.Unlock()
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
	access, err := p.box.Open(row.AccessTokenEnc, userAAD(userID))
	if err != nil {
		return Token{}, who, err
	}
	now := p.now()
	if row.ExpiresAt == nil {
		return Token{Value: string(access)}, who, nil
	}
	if now.Add(TokenRefreshMargin).Before(*row.ExpiresAt) {
		return Token{Value: string(access), ExpiresAt: *row.ExpiresAt}, who, nil
	}
	if len(row.RefreshTokenEnc) == 0 || (row.RefreshExpiresAt != nil && !now.Before(*row.RefreshExpiresAt)) {
		_ = p.upsertUserAccount(ctx, workspaceID, userID, row.GitHubID, row.GitHubLogin, "needs_reconnect")
		return Token{}, who, ErrReauthorize
	}
	refresh, err := p.box.Open(row.RefreshTokenEnc, userAAD(userID))
	if err != nil {
		return Token{}, who, err
	}
	fresh, err := p.refresh(ctx, string(refresh))
	var oe *OAuthError
	if errors.As(err, &oe) {
		_ = p.upsertUserAccount(ctx, workspaceID, userID, row.GitHubID, row.GitHubLogin, "needs_reconnect")
		p.audit(workspaceID, "user", userID, "github.token_refresh", "error", map[string]any{"error": oe.Code})
		return Token{}, who, ErrReauthorize
	}
	if err != nil {
		return Token{}, who, err
	}
	if err := p.SaveUserToken(ctx, workspaceID, userID, who, fresh); err != nil {
		return Token{}, who, err
	}
	p.audit(workspaceID, "user", userID, "github.token_refresh", "allowed", map[string]any{"login": row.GitHubLogin})
	out := Token{Value: fresh.AccessToken}
	if fresh.ExpiresAt != nil {
		out.ExpiresAt = *fresh.ExpiresAt
	}
	return out, who, nil
}

// ForgetUser drops a user's stored token and marks its account needs_reconnect.
func (p *Platform) ForgetUser(ctx context.Context, workspaceID, userID string) error {
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := p.db.DeleteUserGitHubToken(ctx, userID); err != nil {
		return err
	}
	return p.upsertUserAccount(ctx, workspaceID, userID, row.GitHubID, row.GitHubLogin, "needs_reconnect")
}

// UserInstallations lists the app's installations the user can access (with repositories of
// selected installations) and stores them for the workspace, attributed to the user.
func (p *Platform) UserInstallations(ctx context.Context, workspaceID, userID string) ([]Installation, error) {
	tok, _, err := p.UserAccessToken(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Installations []ghInstallation `json:"installations"`
	}
	if err := p.call(ctx, http.MethodGet, p.api+"/user/installations?per_page=100", bearer(tok.Value), nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Installation, 0, len(resp.Installations))
	for _, g := range resp.Installations {
		in := g.toInstallation()
		if in.SuspendedAt == nil {
			repos, err := p.listRepos(ctx, fmt.Sprintf("%s/user/installations/%d/repositories", p.api, in.ID), bearer(tok.Value))
			if err != nil {
				return nil, err
			}
			in.Repositories = repos
		}
		out = append(out, in)
	}
	stored := make([]Installation, 0, len(out))
	for _, in := range out {
		s := in
		if s.RepositorySelection != "selected" {
			// "all" installations cover every repo of the account; keep the table small.
			s.Repositories = []string{}
		}
		stored = append(stored, s)
	}
	if err := p.storeInstallations(ctx, workspaceID, stored, userID, false); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *Platform) audit(workspaceID, actorKind, actorID, action, outcome string, detail map[string]any) {
	p.sink.Audit(auditEntry(p.now(), workspaceID, actorKind, actorID, action, outcome, detail))
}
