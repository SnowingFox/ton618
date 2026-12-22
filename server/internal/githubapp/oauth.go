package githubapp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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
	row, err := p.sealUserToken(userID, u, t)
	if err != nil {
		return err
	}
	if err := p.db.SaveUserGitHubToken(ctx, row); err != nil {
		return err
	}
	p.forgetScopedTokens(userID)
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

// ForgetUser ends a person's connection: the App's authorization on GitHub, which ends every token
// issued for them (tokens already handed to a running turn too), and the stored pair. When GitHub
// can't be asked the pair is still dropped; what was handed out then ends by itself.
func (p *Platform) ForgetUser(ctx context.Context, workspaceID, userID string) error {
	row, err := p.db.GetUserGitHubToken(ctx, userID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if t, usable, err := p.openUserToken(row); err == nil && usable {
		if err := p.deleteGrant(ctx, t.Value); err != nil && !IsStatus(err, http.StatusNotFound) {
			p.audit(workspaceID, "user", userID, "github.grant_delete", "error", map[string]any{"error": err.Error()})
		}
	}
	if err := p.db.DeleteUserGitHubToken(ctx, userID); err != nil {
		return err
	}
	p.forgetScopedTokens(userID)
	return p.upsertUserAccount(ctx, workspaceID, userID, row.GitHubID, row.GitHubLogin, "needs_reconnect")
}

func (p *Platform) deleteGrant(ctx context.Context, accessToken string) error {
	a, err := p.loadApp(ctx)
	if err != nil {
		return err
	}
	return p.call(ctx, http.MethodDelete, fmt.Sprintf("%s/applications/%s/grant", p.api, url.PathEscape(a.row.ClientID)), clientBasic(a), map[string]string{"access_token": accessToken}, nil)
}

// clientBasic authenticates as the App's OAuth client.
func clientBasic(a *loadedApp) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(a.row.ClientID+":"+a.clientSecret))
}

func (p *Platform) audit(workspaceID, actorKind, actorID, action, outcome string, detail map[string]any) {
	p.sink.Audit(auditEntry(p.now(), workspaceID, actorKind, actorID, action, outcome, detail))
}
