package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Proving who is at the browser (TON-131). A binding link only names the Lark sender it was sent
// to; before it links anyone, the person who opened it signs in to Feishu/Lark for the
// connector's own app, and the open_id Lark returns must equal that sender.
//
// It is Lark's OAuth device flow (RFC 8628), the one `lark-cli auth login` uses:
// POST /oauth/v1/device_authorization → the person approves on Lark's page → POST /oauth/v3/token
// → GET /open-apis/authen/v1/user_info for the open_id. The authorization-code redirect would need
// our callback under the app's Security settings › Redirect URLs, which bots created by QR don't
// have and can't add for themselves (that needs application:application:patch); the device flow
// works for every bot as is. The user token is used once for user_info and never stored.

const (
	larkDeviceAuthorizationPath = "/oauth/v1/device_authorization"
	larkOAuthTokenPath          = "/oauth/v3/token"
	larkUserInfoPath            = "/open-apis/authen/v1/user_info"
	larkDeviceCodeGrant         = "urn:ietf:params:oauth:grant-type:device_code"
)

// LarkUserAuth proves which Lark user is at the browser, for the connector's own app.
type LarkUserAuth interface {
	// Begin opens a device flow for the connector's app.
	Begin(ctx context.Context, cfg protocol.LarkConnectorConfig) (LarkUserAuthBegin, error)
	// Poll asks once whether the person approved; on success it returns their open_id.
	Poll(ctx context.Context, cfg protocol.LarkConnectorConfig, deviceCode string) (LarkUserAuthPoll, error)
}

// LarkUserAuthBegin is an opened device flow.
type LarkUserAuthBegin struct {
	DeviceCode string
	// VerifyURL is verification_uri_complete, to open as returned (Lark asks not to modify it).
	VerifyURL string
	UserCode  string
	Interval  time.Duration
	ExpiresIn time.Duration
}

// LarkUserAuthPoll is one poll outcome; exactly one group of fields is set.
type LarkUserAuthPoll struct {
	// Approved: the person's open_id for this app, and their Lark name.
	OpenID, Name string
	// authorization_pending / slow_down.
	Pending, SlowDown bool
	// Terminal: access_denied, expired_token, anything else.
	Err *LarkOAuthError
}

// LarkOAuthError is an `error` / `error_description` answer of Lark's OAuth endpoints.
type LarkOAuthError struct {
	Code        string
	Description string
	HTTPStatus  int
}

func (e *LarkOAuthError) Error() string {
	if e.Description == "" {
		return "lark oauth: " + e.Code
	}
	return "lark oauth: " + e.Code + ": " + e.Description
}

// Transient reports whether the call is worth repeating (a 5xx page from a proxy or gateway).
func (e *LarkOAuthError) Transient() bool {
	return e.HTTPStatus >= 500 && strings.HasPrefix(e.Code, "http_")
}

// LarkUserAuthConfig configures LarkUserAuthClient; zero values target the real hosts.
type LarkUserAuthConfig struct {
	FeishuAccounts, LarkAccounts string // default LarkAccountsFeishu / LarkAccountsLark
	FeishuOpen, LarkOpen         string // default https://open.feishu.cn / https://open.larksuite.com
	HTTPClient                   *http.Client
	// TimeUnit is the length of one protocol second (interval, expires_in). Tests shrink it.
	TimeUnit time.Duration
}

// LarkUserAuthClient is the real LarkUserAuth.
type LarkUserAuthClient struct{ cfg LarkUserAuthConfig }

// NewLarkUserAuthClient fills in defaults.
func NewLarkUserAuthClient(cfg LarkUserAuthConfig) *LarkUserAuthClient {
	def := func(v *string, d string) {
		if strings.TrimSpace(*v) == "" {
			*v = d
		}
		*v = strings.TrimRight(*v, "/")
	}
	def(&cfg.FeishuAccounts, LarkAccountsFeishu)
	def(&cfg.LarkAccounts, LarkAccountsLark)
	def(&cfg.FeishuOpen, LarkBaseURL("feishu"))
	def(&cfg.LarkOpen, LarkBaseURL("lark"))
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	if cfg.TimeUnit <= 0 {
		cfg.TimeUnit = time.Second
	}
	return &LarkUserAuthClient{cfg: cfg}
}

func (c *LarkUserAuthClient) hosts(domain string) (accounts, open string) {
	if strings.EqualFold(strings.TrimSpace(domain), LarkRegionLark) {
		return c.cfg.LarkAccounts, c.cfg.LarkOpen
	}
	return c.cfg.FeishuAccounts, c.cfg.FeishuOpen
}

// Begin implements LarkUserAuth.
func (c *LarkUserAuthClient) Begin(ctx context.Context, cfg protocol.LarkConnectorConfig) (LarkUserAuthBegin, error) {
	if strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.AppSecret) == "" {
		return LarkUserAuthBegin{}, &LarkOAuthError{Code: "not_configured", Description: "the bot has no app credentials"}
	}
	accounts, _ := c.hosts(cfg.Domain)
	var resp struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
		ExpiresIn               int    `json:"expires_in"`
		Error                   string `json:"error"`
		ErrorDescription        string `json:"error_description"`
	}
	form := url.Values{"client_id": {cfg.AppID}}
	if err := c.postForm(ctx, accounts+larkDeviceAuthorizationPath, form, cfg.AppID, cfg.AppSecret, &resp); err != nil {
		return LarkUserAuthBegin{}, err
	}
	if resp.Error != "" {
		return LarkUserAuthBegin{}, &LarkOAuthError{Code: resp.Error, Description: resp.ErrorDescription}
	}
	verify := firstNonEmpty(resp.VerificationURIComplete, resp.VerificationURI)
	if resp.DeviceCode == "" || verify == "" {
		return LarkUserAuthBegin{}, &LarkOAuthError{Code: "invalid_response", Description: "device_code or verification_uri is empty"}
	}
	if u, err := url.Parse(verify); err != nil || u.Scheme != "https" {
		return LarkUserAuthBegin{}, &LarkOAuthError{Code: "invalid_response", Description: "verification_uri is not an https URL"}
	}
	interval, expires := resp.Interval, resp.ExpiresIn
	if interval <= 0 {
		interval = 5
	}
	if expires <= 0 {
		expires = 240
	}
	return LarkUserAuthBegin{
		DeviceCode: resp.DeviceCode,
		VerifyURL:  verify,
		UserCode:   resp.UserCode,
		Interval:   time.Duration(interval) * c.cfg.TimeUnit,
		ExpiresIn:  time.Duration(expires) * c.cfg.TimeUnit,
	}, nil
}

// Poll implements LarkUserAuth.
func (c *LarkUserAuthClient) Poll(ctx context.Context, cfg protocol.LarkConnectorConfig, deviceCode string) (LarkUserAuthPoll, error) {
	accounts, open := c.hosts(cfg.Domain)
	var resp struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	form := url.Values{
		"grant_type":    {larkDeviceCodeGrant},
		"device_code":   {deviceCode},
		"client_id":     {cfg.AppID},
		"client_secret": {cfg.AppSecret},
	}
	if err := c.postForm(ctx, accounts+larkOAuthTokenPath, form, "", "", &resp); err != nil {
		return LarkUserAuthPoll{}, err
	}
	switch {
	case resp.Error == "" && resp.AccessToken != "":
		openID, name, err := c.userInfo(ctx, open, resp.AccessToken)
		if err != nil {
			return LarkUserAuthPoll{}, err
		}
		return LarkUserAuthPoll{OpenID: openID, Name: name}, nil
	case resp.Error == "authorization_pending":
		return LarkUserAuthPoll{Pending: true}, nil
	case resp.Error == "slow_down":
		return LarkUserAuthPoll{SlowDown: true}, nil
	case resp.Error == "invalid_grant":
		// Lark answers a used or timed-out device code this way.
		return LarkUserAuthPoll{Err: &LarkOAuthError{Code: "expired_token", Description: resp.ErrorDescription}}, nil
	case resp.Error != "":
		return LarkUserAuthPoll{Err: &LarkOAuthError{Code: resp.Error, Description: resp.ErrorDescription}}, nil
	}
	return LarkUserAuthPoll{}, &LarkOAuthError{Code: "invalid_response", Description: "no access_token and no error"}
}

// userInfo reads the approving user's open_id (no scope needed beyond the user token).
func (c *LarkUserAuthClient) userInfo(ctx context.Context, open, userToken string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, open+larkUserInfoPath, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set("Accept", "application/json")
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			OpenID string `json:"open_id"`
			Name   string `json:"name"`
		} `json:"data"`
	}
	if err := c.do(req, &out); err != nil {
		return "", "", err
	}
	if out.Code != 0 || strings.TrimSpace(out.Data.OpenID) == "" {
		return "", "", &LarkOAuthError{Code: fmt.Sprintf("user_info_%d", out.Code), Description: out.Msg}
	}
	return strings.TrimSpace(out.Data.OpenID), strings.TrimSpace(out.Data.Name), nil
}

func (c *LarkUserAuthClient) postForm(ctx context.Context, endpoint string, form url.Values, user, pass string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	return c.do(req, out)
}

// do sends req and decodes a JSON body whatever the status (OAuth errors come back as 400 + JSON).
func (c *LarkUserAuthClient) do(req *http.Request, out any) error {
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("lark oauth: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("lark oauth: read body: %w", err)
	}
	if len(bytes.TrimSpace(body)) > 0 && json.Unmarshal(body, out) == nil {
		return nil
	}
	return &LarkOAuthError{
		Code:        fmt.Sprintf("http_%d", resp.StatusCode),
		Description: truncateRunes(strings.TrimSpace(string(body)), 200),
		HTTPStatus:  resp.StatusCode,
	}
}
