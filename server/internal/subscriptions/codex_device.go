// Package subscriptions holds model subscriptions a user signs in to on the web, with no local
// CLI: Codex (ChatGPT) by OpenAI's device-code flow and Claude by a `claude setup-token` token.
// A connection is user-level and reused by every thread, bot and crew the user runs; its tokens
// are sealed at rest, refreshed by the server and injected into harness runs on any machine.
package subscriptions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Codex device-code sign-in, the flow `codex login --device-auth` uses (OpenAI's own public
// Codex client id). It is the sign-in OpenAI documents for headless and remote machines; a
// ChatGPT user must turn on "Enable device code authorization for Codex" (Settings → Security),
// and a workspace owner must allow it for managed workspaces.
//
//  1. POST <issuer>/api/accounts/deviceauth/usercode {client_id} → device_auth_id, user_code,
//     interval, expires_at. The user enters user_code at <issuer>/codex/device.
//  2. POST <issuer>/api/accounts/deviceauth/token {device_auth_id, user_code} until approved:
//     403/404 + code deviceauth_authorization_pending while waiting; on approval
//     {authorization_code, code_verifier}.
//  3. POST <issuer>/oauth/token grant_type=authorization_code, redirect_uri
//     <issuer>/deviceauth/callback, PKCE code_verifier → id_token, access_token, refresh_token.
const (
	CodexIssuer        = "https://auth.openai.com"
	CodexClientID      = "app_EMoamEEZ73f0CkXaXp7hrann"
	codexDevicePath    = "/codex/device"
	codexUserCodePath  = "/api/accounts/deviceauth/usercode"
	codexDevTokenPath  = "/api/accounts/deviceauth/token"
	codexCallbackPath  = "/deviceauth/callback"
	codexOAuthToken    = "/oauth/token"
	codexDefaultPoll   = 5 * time.Second
	codexDefaultExpiry = 15 * time.Minute
)

// CodexTokens are a ChatGPT sign-in's OAuth tokens (the `tokens` object of ~/.codex/auth.json).
type CodexTokens struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	AccountID    string `json:"account_id,omitempty"`
}

// CodexDeviceCode is an opened device-code session.
type CodexDeviceCode struct {
	DeviceAuthID    string
	UserCode        string
	VerificationURL string
	Interval        time.Duration
	ExpiresAt       time.Time
}

// CodexClient speaks OpenAI's device-code and token endpoints.
type CodexClient struct {
	Issuer   string
	ClientID string
	HTTP     *http.Client
	Now      func() time.Time
}

// NewCodexClient returns a client for the real OpenAI issuer.
func NewCodexClient() *CodexClient {
	return &CodexClient{Issuer: CodexIssuer, ClientID: CodexClientID, HTTP: &http.Client{Timeout: 20 * time.Second}, Now: time.Now}
}

func (c *CodexClient) issuer() string { return strings.TrimRight(c.Issuer, "/") }

func (c *CodexClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// ErrCodexPending means the user hasn't approved the device code yet.
var ErrCodexPending = errors.New("codex device authorization pending")

// CodexAPIError is an error response from OpenAI's auth service.
type CodexAPIError struct {
	Status  int
	Code    string
	Message string
}

func (e *CodexAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("openai auth: %s (%d)", e.Code, e.Status)
	}
	return fmt.Sprintf("openai auth: status %d", e.Status)
}

// Denied reports a terminal refusal (denied, expired or revoked) rather than a transient failure.
func (e *CodexAPIError) Denied() bool {
	c := strings.ToLower(e.Code)
	return strings.Contains(c, "denied") || strings.Contains(c, "expired") || strings.Contains(c, "invalid_grant") ||
		strings.Contains(c, "revoked")
}

func (c *CodexClient) postJSON(ctx context.Context, path string, in, out any) error {
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer()+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return c.do(req, out)
}

func (c *CodexClient) do(req *http.Request, out any) error {
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("openai auth unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return parseCodexError(resp.StatusCode, raw)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("openai auth: unreadable response (%d)", resp.StatusCode)
	}
	return nil
}

// parseCodexError reads `{"error":{"code","message"}}`, `{"error":"code","error_description"}`
// or `{"detail":…}`. Messages are kept short and never echo request data.
func parseCodexError(status int, raw []byte) error {
	e := &CodexAPIError{Status: status}
	var nested struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var flat struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
		Detail      any    `json:"detail"`
	}
	if json.Unmarshal(raw, &nested) == nil && nested.Error.Code != "" {
		e.Code, e.Message = nested.Error.Code, nested.Error.Message
	} else if json.Unmarshal(raw, &flat) == nil && flat.Error != "" {
		e.Code, e.Message = flat.Error, flat.Description
	}
	if strings.Contains(e.Code, "authorization_pending") || strings.Contains(e.Code, "deviceauth_authorization_pending") {
		return ErrCodexPending
	}
	return e
}

// StartDevice opens a device-code session.
func (c *CodexClient) StartDevice(ctx context.Context) (CodexDeviceCode, error) {
	var resp struct {
		DeviceAuthID string `json:"device_auth_id"`
		UserCode     string `json:"user_code"`
		UserCodeAlt  string `json:"usercode"`
		Interval     any    `json:"interval"`
		ExpiresAt    string `json:"expires_at"`
	}
	if err := c.postJSON(ctx, codexUserCodePath, map[string]string{"client_id": c.ClientID}, &resp); err != nil {
		return CodexDeviceCode{}, err
	}
	code := resp.UserCode
	if code == "" {
		code = resp.UserCodeAlt
	}
	if resp.DeviceAuthID == "" || code == "" {
		return CodexDeviceCode{}, errors.New("openai auth: device code response is missing the code")
	}
	out := CodexDeviceCode{
		DeviceAuthID:    resp.DeviceAuthID,
		UserCode:        code,
		VerificationURL: c.issuer() + codexDevicePath,
		Interval:        codexDefaultPoll,
		ExpiresAt:       c.now().Add(codexDefaultExpiry),
	}
	if n := anyInt(resp.Interval); n > 0 {
		out.Interval = time.Duration(n) * time.Second
	}
	if t, err := time.Parse(time.RFC3339Nano, resp.ExpiresAt); err == nil {
		out.ExpiresAt = t
	}
	return out, nil
}

func anyInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	}
	return 0
}

// PollDevice checks once whether the user approved the code; ErrCodexPending while waiting.
func (c *CodexClient) PollDevice(ctx context.Context, dc CodexDeviceCode) (CodexTokens, error) {
	var approved struct {
		AuthorizationCode string `json:"authorization_code"`
		CodeVerifier      string `json:"code_verifier"`
	}
	err := c.postJSON(ctx, codexDevTokenPath, map[string]string{"device_auth_id": dc.DeviceAuthID, "user_code": dc.UserCode}, &approved)
	if err != nil {
		var apiErr *CodexAPIError
		// The endpoint answers 403/404 without a code while the user hasn't approved yet.
		if errors.As(err, &apiErr) && apiErr.Code == "" && (apiErr.Status == http.StatusForbidden || apiErr.Status == http.StatusNotFound) {
			return CodexTokens{}, ErrCodexPending
		}
		return CodexTokens{}, err
	}
	if approved.AuthorizationCode == "" {
		return CodexTokens{}, ErrCodexPending
	}
	return c.exchange(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {approved.AuthorizationCode},
		"redirect_uri":  {c.issuer() + codexCallbackPath},
		"client_id":     {c.ClientID},
		"code_verifier": {approved.CodeVerifier},
	})
}

// Refresh trades a refresh token for fresh tokens (OpenAI rotates the refresh token).
func (c *CodexClient) Refresh(ctx context.Context, t CodexTokens) (CodexTokens, error) {
	if t.RefreshToken == "" {
		return CodexTokens{}, &CodexAPIError{Status: http.StatusUnauthorized, Code: "invalid_grant"}
	}
	body, _ := json.Marshal(map[string]string{
		"client_id": c.ClientID, "grant_type": "refresh_token", "refresh_token": t.RefreshToken, "scope": "openid profile email",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer()+codexOAuthToken, bytes.NewReader(body))
	if err != nil {
		return CodexTokens{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	var resp codexTokenResponse
	if err := c.do(req, &resp); err != nil {
		return CodexTokens{}, err
	}
	out := t
	if resp.IDToken != "" {
		out.IDToken = resp.IDToken
	}
	if resp.AccessToken != "" {
		out.AccessToken = resp.AccessToken
	}
	if resp.RefreshToken != "" {
		out.RefreshToken = resp.RefreshToken
	}
	if id := CodexAccountID(out.IDToken); id != "" {
		out.AccountID = id
	}
	return out, nil
}

type codexTokenResponse struct {
	IDToken      string `json:"id_token"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func (c *CodexClient) exchange(ctx context.Context, form url.Values) (CodexTokens, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer()+codexOAuthToken, strings.NewReader(form.Encode()))
	if err != nil {
		return CodexTokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var resp codexTokenResponse
	if err := c.do(req, &resp); err != nil {
		return CodexTokens{}, err
	}
	if resp.AccessToken == "" || resp.RefreshToken == "" {
		return CodexTokens{}, errors.New("openai auth: token response is missing tokens")
	}
	return CodexTokens{IDToken: resp.IDToken, AccessToken: resp.AccessToken, RefreshToken: resp.RefreshToken, AccountID: CodexAccountID(resp.IDToken)}, nil
}

// codexClaims are the parts of the id_token / access_token we read (unverified: the token came
// straight from OpenAI over TLS, and we only use these for display and the account id).
type codexClaims struct {
	Email string `json:"email"`
	Exp   int64  `json:"exp"`
	Auth  struct {
		AccountID string `json:"chatgpt_account_id"`
		PlanType  string `json:"chatgpt_plan_type"`
	} `json:"https://api.openai.com/auth"`
}

func parseJWTClaims(token string) (codexClaims, bool) {
	var c codexClaims
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return c, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return c, false
	}
	return c, json.Unmarshal(raw, &c) == nil
}

// CodexAccountID is the ChatGPT workspace/account id in an id_token.
func CodexAccountID(idToken string) string {
	c, _ := parseJWTClaims(idToken)
	return c.Auth.AccountID
}

// CodexIdentity returns the email and plan of a sign-in, for display.
func CodexIdentity(t CodexTokens) (email, plan string) {
	c, _ := parseJWTClaims(t.IDToken)
	return c.Email, c.Auth.PlanType
}

// CodexAccessExpiry is the access token's expiry (zero when unknown).
func CodexAccessExpiry(t CodexTokens) time.Time {
	if c, ok := parseJWTClaims(t.AccessToken); ok && c.Exp > 0 {
		return time.Unix(c.Exp, 0)
	}
	return time.Time{}
}

// CodexAuthJSON is the ~/.codex/auth.json a harness run gets for this sign-in.
func CodexAuthJSON(t CodexTokens, now time.Time) ([]byte, error) {
	return json.Marshal(map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens":         t,
		"last_refresh":   now.UTC().Format(time.RFC3339Nano),
	})
}
