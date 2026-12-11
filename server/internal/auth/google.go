package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	googleAuthEndpoint     = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenEndpoint    = "https://oauth2.googleapis.com/token"
	googleUserInfoEndpoint = "https://openidconnect.googleapis.com/v1/userinfo"
)

// GoogleOAuth handles Google OAuth2 + PKCE S256 sign-in when configured.
type GoogleOAuth struct {
	ClientID     string
	ClientSecret string
	Client       *http.Client
}

// GoogleUser is the verified OpenID Connect profile returned by Google.
type GoogleUser struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
}

func (g *GoogleOAuth) Enabled() bool {
	return g != nil && strings.TrimSpace(g.ClientID) != "" && strings.TrimSpace(g.ClientSecret) != ""
}

func (g *GoogleOAuth) httpClient() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (g *GoogleOAuth) AuthorizeURL(redirectURI, state, codeVerifier string) string {
	sum := sha256.Sum256([]byte(codeVerifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{}
	q.Set("client_id", g.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("prompt", "select_account")
	return googleAuthEndpoint + "?" + q.Encode()
}

func (g *GoogleOAuth) ExchangeAndFetchUser(ctx context.Context, code, redirectURI, codeVerifier string) (GoogleUser, error) {
	if !g.Enabled() {
		return GoogleUser{}, errors.New("google oauth is not configured")
	}
	form := url.Values{}
	form.Set("client_id", g.ClientID)
	form.Set("client_secret", g.ClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", codeVerifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return GoogleUser{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.httpClient().Do(req)
	if err != nil {
		return GoogleUser{}, fmt.Errorf("google token exchange: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return GoogleUser{}, fmt.Errorf("google token exchange status %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil || tok.AccessToken == "" {
		return GoogleUser{}, fmt.Errorf("google token response invalid: %s", tok.Error)
	}

	uReq, err := http.NewRequestWithContext(ctx, http.MethodGet, googleUserInfoEndpoint, nil)
	if err != nil {
		return GoogleUser{}, err
	}
	uReq.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	uReq.Header.Set("Accept", "application/json")
	uResp, err := g.httpClient().Do(uReq)
	if err != nil {
		return GoogleUser{}, fmt.Errorf("google userinfo: %w", err)
	}
	defer uResp.Body.Close()
	uRaw, _ := io.ReadAll(io.LimitReader(uResp.Body, 64<<10))
	if uResp.StatusCode < 200 || uResp.StatusCode >= 300 {
		return GoogleUser{}, fmt.Errorf("google userinfo status %d", uResp.StatusCode)
	}
	var gu GoogleUser
	if err := json.Unmarshal(uRaw, &gu); err != nil {
		return GoogleUser{}, err
	}
	if gu.Sub == "" || gu.Email == "" {
		return GoogleUser{}, errors.New("google userinfo missing sub or email")
	}
	if !gu.EmailVerified {
		return GoogleUser{}, errors.New("google email is not verified")
	}
	return gu, nil
}
