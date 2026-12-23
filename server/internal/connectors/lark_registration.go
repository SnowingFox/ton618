package connectors

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Feishu/Lark bot creation by QR code. The accounts service implements the RFC 8628 device
// authorization grant for a "PersonalAgent" app:
//
//  1. begin: POST <accounts>/oauth/v1/app/registration action=begin → device_code,
//     verification_uri_complete (the QR target), interval, expires_in.
//  2. poll:  POST the same URL action=poll&device_code=… until one of
//     authorization_pending (wait), slow_down (wait 5s longer), user_info.tenant_brand naming the
//     other cloud (re-aim at that cloud's accounts host and poll again at once), success
//     {client_id, client_secret, user_info.open_id}, access_denied or expired_token.
//
// Pending and slow_down arrive as HTTP 400 with a JSON body, so bodies are decoded whatever the
// status. The scanned user ends up owning a new bot app; its id and secret become a lark
// connector. The device code is a bearer credential: it never leaves this process or the logs.

const (
	// LarkAccountsFeishu and LarkAccountsLark are the device-flow hosts of the two clouds.
	LarkAccountsFeishu = "https://accounts.feishu.cn"
	LarkAccountsLark   = "https://accounts.larksuite.com"

	larkRegistrationPath = "/oauth/v1/app/registration"

	// Used when begin omits interval / expires_in (both clouds send 5 and 3600 today).
	larkRegDefaultIntervalSec = 5
	larkRegDefaultExpireSec   = 600
	larkRegSlowDownSec        = 5
)

// LarkRegionFeishu and LarkRegionLark are the regions (= connector domains) a bot can live in.
const (
	LarkRegionFeishu = "feishu"
	LarkRegionLark   = "lark"
)

// larkRegistrationAddons pre-fills what the connector needs on the app creation page: read direct
// messages and group @-mentions, read a chat's recent messages (group context) and their images
// and files, reply as the bot (text, cards, images, files), the "Typing" reaction, people's names
// and avatars (contact:user.base:readonly, plus contact:user.basic_profile:readonly for names
// outside the app's contact data range), group names (im:chat:readonly), and the message event.
// All are standard ("普通") app scopes that need no admin review; im:message.group_msg (every
// group message) is left out on purpose because it is a sensitive scope.
var larkRegistrationAddons = map[string]any{
	"scopes": map[string][]string{
		"tenant": LarkQRScopes,
	},
	"events": map[string]any{
		"items": map[string][]string{"tenant": {"im.message.receive_v1"}},
	},
}

// LarkQRScopes are the tenant scopes requested for a bot created by QR.
var LarkQRScopes = []string{
	"im:message.p2p_msg:readonly",
	"im:message.group_at_msg:readonly",
	"im:message:readonly",
	"im:message:send_as_bot",
	"im:resource",
	"im:message.reactions:write_only",
	// TON-90: names and avatars of people and group chats.
	"contact:user.base:readonly",
	"contact:user.basic_profile:readonly",
	"im:chat:readonly",
}

// LarkProfileScopes are the scopes added in TON-90 for names and avatars. Bots created before
// then lack them; LarkScopeGrantURL opens the console page that adds them in one step.
var LarkProfileScopes = []string{"contact:user.base:readonly", "contact:user.basic_profile:readonly", "im:chat:readonly"}

// LarkScopeGrantURL is the developer-console page that pre-selects scopes for an app (the link
// Feishu itself puts in "scope required" errors). The app owner confirms and publishes a version.
func LarkScopeGrantURL(region, appID string, scopes []string) string {
	return LarkConsoleURL(region, appID) + "/auth?q=" + strings.Join(scopes, ",") + "&op_from=openapi&token_type=tenant"
}

// LarkConsoleURL is the developer-console page of a Feishu or Lark app.
func LarkConsoleURL(region, appID string) string {
	host := "https://open.feishu.cn"
	if strings.EqualFold(region, LarkRegionLark) {
		host = "https://open.larksuite.com"
	}
	return host + "/app/" + url.PathEscape(appID)
}

// LarkBotNamePreset is the bot name pre-filled on the creation page ("<bot> · TON 618").
func LarkBotNamePreset(botName string) string {
	if name := strings.TrimSpace(botName); name != "" {
		return name + " · TON 618"
	}
	return "TON 618"
}

// --- Protocol client ---

// LarkRegistrationClientConfig configures the device-flow client. Zero values target the real
// accounts hosts.
type LarkRegistrationClientConfig struct {
	FeishuDomain string // default LarkAccountsFeishu
	LarkDomain   string // default LarkAccountsLark
	HTTPClient   *http.Client
	// Source tags the QR URL (`source=go-sdk/<Source>`); default "ton618".
	Source string
	// TimeUnit is the length of one protocol second (interval, expires_in, slow_down).
	// Default time.Second; tests shrink it.
	TimeUnit time.Duration
}

// LarkRegistrationClient speaks the begin/poll protocol; it keeps no session state.
type LarkRegistrationClient struct {
	cfg LarkRegistrationClientConfig
}

// NewLarkRegistrationClient builds a client with defaults filled in.
func NewLarkRegistrationClient(cfg LarkRegistrationClientConfig) *LarkRegistrationClient {
	if cfg.FeishuDomain == "" {
		cfg.FeishuDomain = LarkAccountsFeishu
	}
	if cfg.LarkDomain == "" {
		cfg.LarkDomain = LarkAccountsLark
	}
	cfg.FeishuDomain = strings.TrimRight(cfg.FeishuDomain, "/")
	cfg.LarkDomain = strings.TrimRight(cfg.LarkDomain, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = outgoingHTTP(30 * time.Second)
	}
	if cfg.Source == "" {
		cfg.Source = "ton618"
	}
	if cfg.TimeUnit <= 0 {
		cfg.TimeUnit = time.Second
	}
	return &LarkRegistrationClient{cfg: cfg}
}

// LarkRegistrationError is a protocol error (`error` / `error_description` of the response, or
// an unreadable body).
type LarkRegistrationError struct {
	Code        string
	Description string
	HTTPStatus  int
}

func (e *LarkRegistrationError) Error() string {
	if e.Description == "" {
		return "lark registration: " + e.Code
	}
	return "lark registration: " + e.Code + ": " + e.Description
}

// transient reports whether the error is worth another poll (a 5xx page from a proxy or gateway).
func (e *LarkRegistrationError) transient() bool {
	return e.HTTPStatus >= 500 && strings.HasPrefix(e.Code, "http_")
}

// LarkRegistrationBegin is an opened device-flow session.
type LarkRegistrationBegin struct {
	DeviceCode string
	// QRURL is verification_uri_complete decorated with the SDK params, the name preset and the
	// addons; render it as a QR code or open it on a desktop.
	QRURL     string
	Domain    string // accounts host to poll
	Region    string // LarkRegionFeishu | LarkRegionLark
	Interval  time.Duration
	ExpiresIn time.Duration
}

// LarkRegistrationPoll is one poll outcome; exactly one group of fields is set.
type LarkRegistrationPoll struct {
	// Success.
	AppID, AppSecret, OpenID string
	// The user belongs to the other cloud: poll SwitchDomain at once.
	SwitchDomain, SwitchRegion string
	// authorization_pending / slow_down.
	Pending, SlowDown bool
	// Terminal failure (access_denied, expired_token, unknown codes).
	Err *LarkRegistrationError
}

func (c *LarkRegistrationClient) domainFor(region string) string {
	if region == LarkRegionLark {
		return c.cfg.LarkDomain
	}
	return c.cfg.FeishuDomain
}

// Begin opens a session on the region's accounts host; namePreset pre-fills the bot name.
func (c *LarkRegistrationClient) Begin(ctx context.Context, region, namePreset string) (LarkRegistrationBegin, error) {
	if region != LarkRegionLark {
		region = LarkRegionFeishu
	}
	domain := c.domainFor(region)
	var resp struct {
		DeviceCode              string `json:"device_code"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		Interval                int    `json:"interval"`
		ExpiresIn               int    `json:"expires_in"`
		ExpireIn                int    `json:"expire_in"` // spelling used by the Lark SDK
		Error                   string `json:"error"`
		ErrorDescription        string `json:"error_description"`
	}
	form := url.Values{
		"action":            {"begin"},
		"archetype":         {"PersonalAgent"},
		"auth_method":       {"client_secret"},
		"request_user_info": {"open_id"},
	}
	if err := c.post(ctx, domain, form, &resp); err != nil {
		return LarkRegistrationBegin{}, err
	}
	if resp.Error != "" {
		return LarkRegistrationBegin{}, &LarkRegistrationError{Code: resp.Error, Description: resp.ErrorDescription}
	}
	if resp.DeviceCode == "" || resp.VerificationURIComplete == "" {
		return LarkRegistrationBegin{}, &LarkRegistrationError{Code: "invalid_response", Description: "device_code or verification_uri_complete is empty"}
	}
	qr, err := decorateLarkQRURL(resp.VerificationURIComplete, c.cfg.Source, namePreset)
	if err != nil {
		return LarkRegistrationBegin{}, &LarkRegistrationError{Code: "invalid_response", Description: "verification_uri_complete: " + err.Error()}
	}
	interval := resp.Interval
	if interval <= 0 {
		interval = larkRegDefaultIntervalSec
	}
	expires := resp.ExpiresIn
	if expires <= 0 {
		expires = resp.ExpireIn
	}
	if expires <= 0 {
		expires = larkRegDefaultExpireSec
	}
	return LarkRegistrationBegin{
		DeviceCode: resp.DeviceCode,
		QRURL:      qr,
		Domain:     domain,
		Region:     region,
		Interval:   time.Duration(interval) * c.cfg.TimeUnit,
		ExpiresIn:  time.Duration(expires) * c.cfg.TimeUnit,
	}, nil
}

// Poll asks domain once whether the user has finished.
func (c *LarkRegistrationClient) Poll(ctx context.Context, domain, deviceCode string) (LarkRegistrationPoll, error) {
	var resp struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		UserInfo     *struct {
			OpenID      string `json:"open_id"`
			TenantBrand string `json:"tenant_brand"`
		} `json:"user_info"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	form := url.Values{"action": {"poll"}, "device_code": {deviceCode}}
	if err := c.post(ctx, domain, form, &resp); err != nil {
		return LarkRegistrationPoll{}, err
	}
	if resp.UserInfo != nil {
		switch strings.ToLower(resp.UserInfo.TenantBrand) {
		case LarkRegionLark:
			if domain != c.cfg.LarkDomain {
				return LarkRegistrationPoll{SwitchDomain: c.cfg.LarkDomain, SwitchRegion: LarkRegionLark}, nil
			}
		case LarkRegionFeishu:
			if domain != c.cfg.FeishuDomain {
				return LarkRegistrationPoll{SwitchDomain: c.cfg.FeishuDomain, SwitchRegion: LarkRegionFeishu}, nil
			}
		}
	}
	if resp.ClientID != "" && resp.ClientSecret != "" {
		if resp.UserInfo == nil || resp.UserInfo.OpenID == "" {
			return LarkRegistrationPoll{Err: &LarkRegistrationError{Code: "invalid_response", Description: "success response has no installer open_id"}}, nil
		}
		return LarkRegistrationPoll{AppID: resp.ClientID, AppSecret: resp.ClientSecret, OpenID: resp.UserInfo.OpenID}, nil
	}
	switch resp.Error {
	case "authorization_pending", "":
		return LarkRegistrationPoll{Pending: true}, nil
	case "slow_down":
		return LarkRegistrationPoll{SlowDown: true}, nil
	default:
		return LarkRegistrationPoll{Err: &LarkRegistrationError{Code: resp.Error, Description: resp.ErrorDescription}}, nil
	}
}

func (c *LarkRegistrationClient) post(ctx context.Context, domain string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, domain+larkRegistrationPath, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("lark registration: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("lark registration: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("lark registration: read body: %w", err)
	}
	// Device-flow servers answer pending/slow_down with 400 + JSON: decode whatever the status.
	if len(bytes.TrimSpace(body)) > 0 && json.Unmarshal(body, out) == nil {
		return nil
	}
	return &LarkRegistrationError{
		Code:        fmt.Sprintf("http_%d", resp.StatusCode),
		Description: truncateRunes(strings.TrimSpace(string(body)), 200),
		HTTPStatus:  resp.StatusCode,
	}
}

// decorateLarkQRURL adds what the Lark SDK adds to the QR URL: from/tp=sdk, the source tag, the
// bot name preset and the addons (JSON → gzip → base64url).
func decorateLarkQRURL(raw, source, namePreset string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", errors.New("not an http(s) URL")
	}
	addons, err := encodeLarkAddons(larkRegistrationAddons)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("from", "sdk")
	q.Set("tp", "sdk")
	q.Set("source", "go-sdk/"+source)
	if namePreset != "" {
		q.Set("name", namePreset)
	}
	q.Set("addons", addons)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func encodeLarkAddons(addons map[string]any) (string, error) {
	body, err := json.Marshal(addons)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(body); err != nil {
		_ = zw.Close()
		return "", err
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

// --- Sessions ---

// Registration session states and failure reasons (stable strings the UI switches on).
const (
	LarkRegStatusPending = "pending"
	LarkRegStatusSuccess = "success"
	LarkRegStatusError   = "error"

	LarkRegReasonExpired       = "expired"
	LarkRegReasonAccessDenied  = "access_denied"
	LarkRegReasonCancelled     = "cancelled"
	LarkRegReasonProtocol      = "protocol_error"
	LarkRegReasonBotInfoFailed = "bot_info_failed"
	LarkRegReasonCreateFailed  = "create_failed"
)

// LarkRegistrationResult is what a finished device flow produced (validated with BotInfo).
type LarkRegistrationResult struct {
	AppID, AppSecret string
	Region           string // where the user's tenant lives (may differ from the begin region)
	InstallerOpenID  string
	BotOpenID        string
	BotName          string
}

// LarkRegistrationRequest opens a session. Finish persists the connector on a background goroutine.
type LarkRegistrationRequest struct {
	WorkspaceID, UserID, BotID, Region, NamePreset string
	Scope                                          protocol.ConnectorScope
	Finish                                         func(ctx context.Context, res LarkRegistrationResult) (string, error)
	// OnDone, when set, runs once the session reaches success or error (after status is recorded).
	OnDone func(view LarkRegistrationView)
}

// LarkRegistrationView is a snapshot of a session, safe to show its owner (no device code, no secret).
type LarkRegistrationView struct {
	ID, WorkspaceID, UserID, BotID, Region, QRURL string
	Scope                                         protocol.ConnectorScope
	ExpiresAt                                     time.Time
	Interval                                      time.Duration
	Status, Reason, Message                       string
	ConnectorID, AppID, BotName, InstallerOpenID  string
}

// LarkRegistrarConfig configures a LarkRegistrar.
type LarkRegistrarConfig struct {
	Client *LarkRegistrationClient // default: real accounts hosts
	// NewLarkAPI validates the new credentials (BotInfo). Default: the official SDK.
	NewLarkAPI func(cfg protocol.LarkConnectorConfig) LarkAPI
	Logger     *log.Logger
	Now        func() time.Time
	// SessionTTL keeps finished sessions readable this long (default 30m).
	SessionTTL time.Duration
	// BotInfoAttempts / BotInfoRetryDelay: a freshly created app can take a moment to answer.
	BotInfoAttempts   int           // default 4
	BotInfoRetryDelay time.Duration // default 2s
}

// LarkRegistrar runs QR device-flow sessions in-process: one polling goroutine per session,
// bounded by the device code's expiry.
type LarkRegistrar struct {
	cfg LarkRegistrarConfig

	mu       sync.Mutex
	sessions map[string]*larkRegSession
}

type larkRegSession struct {
	view       LarkRegistrationView
	deviceCode string
	domain     string
	finish     func(ctx context.Context, res LarkRegistrationResult) (string, error)
	onDone     func(view LarkRegistrationView)
	cancel     context.CancelFunc
	finishedAt time.Time
}

// NewLarkRegistrar builds a registrar with defaults filled in.
func NewLarkRegistrar(cfg LarkRegistrarConfig) *LarkRegistrar {
	if cfg.Client == nil {
		cfg.Client = NewLarkRegistrationClient(LarkRegistrationClientConfig{})
	}
	if cfg.NewLarkAPI == nil {
		cfg.NewLarkAPI = newSDKLarkAPI
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(log.Writer(), "[connectors] ", log.LstdFlags)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 30 * time.Minute
	}
	if cfg.BotInfoAttempts <= 0 {
		cfg.BotInfoAttempts = 4
	}
	if cfg.BotInfoRetryDelay <= 0 {
		cfg.BotInfoRetryDelay = 2 * time.Second
	}
	return &LarkRegistrar{cfg: cfg, sessions: make(map[string]*larkRegSession)}
}

// Begin opens a device-flow session and starts polling it in the background.
func (r *LarkRegistrar) Begin(ctx context.Context, req LarkRegistrationRequest) (LarkRegistrationView, error) {
	if req.WorkspaceID == "" || req.Finish == nil {
		return LarkRegistrationView{}, errors.New("lark registration: workspace and finish are required")
	}
	r.sweep()
	begin, err := r.cfg.Client.Begin(ctx, req.Region, req.NamePreset)
	if err != nil {
		return LarkRegistrationView{}, err
	}
	id, err := randomRegistrationID()
	if err != nil {
		return LarkRegistrationView{}, err
	}
	expiresAt := r.cfg.Now().Add(begin.ExpiresIn)
	pollCtx, cancel := context.WithDeadline(context.Background(), expiresAt)
	s := &larkRegSession{
		view: LarkRegistrationView{
			ID: id, WorkspaceID: req.WorkspaceID, UserID: req.UserID, BotID: req.BotID, Scope: req.Scope,
			Region: begin.Region, QRURL: begin.QRURL, ExpiresAt: expiresAt, Interval: begin.Interval,
			Status: LarkRegStatusPending,
		},
		deviceCode: begin.DeviceCode,
		domain:     begin.Domain,
		finish:     req.Finish,
		onDone:     req.OnDone,
		cancel:     cancel,
	}
	r.mu.Lock()
	r.sessions[id] = s
	view := s.view
	r.mu.Unlock()
	go r.poll(pollCtx, s)
	return view, nil
}

// Get returns the session if it belongs to workspaceID and userID.
func (r *LarkRegistrar) Get(id, workspaceID, userID string) (LarkRegistrationView, bool) {
	r.sweep()
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok || s.view.WorkspaceID != workspaceID || s.view.UserID != userID {
		return LarkRegistrationView{}, false
	}
	return s.view, true
}

// Cancel stops a pending session and forgets it; false when it is unknown or someone else's.
func (r *LarkRegistrar) Cancel(id, workspaceID, userID string) bool {
	r.mu.Lock()
	s, ok := r.sessions[id]
	if !ok || s.view.WorkspaceID != workspaceID || s.view.UserID != userID {
		r.mu.Unlock()
		return false
	}
	delete(r.sessions, id)
	r.mu.Unlock()
	s.cancel()
	return true
}

// Close stops every pending session.
func (r *LarkRegistrar) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.sessions {
		s.cancel()
		delete(r.sessions, id)
	}
}

// sweep drops finished sessions older than SessionTTL.
func (r *LarkRegistrar) sweep() {
	now := r.cfg.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, s := range r.sessions {
		if !s.finishedAt.IsZero() && now.Sub(s.finishedAt) > r.cfg.SessionTTL {
			delete(r.sessions, id)
		}
	}
}

func (r *LarkRegistrar) update(s *larkRegSession, fn func(v *LarkRegistrationView)) {
	r.mu.Lock()
	fn(&s.view)
	r.mu.Unlock()
}

func (r *LarkRegistrar) fail(s *larkRegSession, reason, msg string) {
	r.mu.Lock()
	s.view.Status, s.view.Reason, s.view.Message = LarkRegStatusError, reason, msg
	s.finishedAt = r.cfg.Now()
	view := s.view
	r.mu.Unlock()
	r.done(s, view)
}

// done tells the caller the session finished (a cancelled session is gone: nobody to tell).
func (r *LarkRegistrar) done(s *larkRegSession, view LarkRegistrationView) {
	if s.onDone == nil || view.Reason == LarkRegReasonCancelled {
		return
	}
	s.onDone(view)
}

func (r *LarkRegistrar) poll(ctx context.Context, s *larkRegSession) {
	defer s.cancel()
	r.mu.Lock()
	interval, domain, region, id := s.view.Interval, s.domain, s.view.Region, s.view.ID
	r.mu.Unlock()
	unit := r.cfg.Client.cfg.TimeUnit
	if interval <= 0 {
		interval = larkRegDefaultIntervalSec * unit
	}
	wait := true
	for {
		if wait {
			t := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				t.Stop()
				r.stopped(ctx, s)
				return
			case <-t.C:
			}
		}
		wait = true
		res, err := r.cfg.Client.Poll(ctx, domain, s.deviceCode)
		if err != nil {
			if ctx.Err() != nil {
				r.stopped(ctx, s)
				return
			}
			var re *LarkRegistrationError
			if errors.As(err, &re) && !re.transient() {
				r.cfg.Logger.Printf("lark registration %s: %s", id, errkind.Of(re))
				r.fail(s, LarkRegReasonProtocol, re.Error())
				return
			}
			// Network blips and 5xx pages: try again on the next tick.
			r.cfg.Logger.Printf("lark registration %s: poll failed, retrying: %s", id, errkind.Of(err))
			continue
		}
		switch {
		case res.SwitchDomain != "":
			domain, region = res.SwitchDomain, res.SwitchRegion
			s.domain = domain
			r.update(s, func(v *LarkRegistrationView) { v.Region = region })
			wait = false
		case res.AppID != "":
			r.succeed(s, res, region)
			return
		case res.Err != nil:
			reason := LarkRegReasonProtocol
			msg := res.Err.Error()
			switch res.Err.Code {
			case "access_denied":
				reason, msg = LarkRegReasonAccessDenied, "Authorization was cancelled in Feishu."
			case "expired_token":
				reason, msg = LarkRegReasonExpired, "The QR code expired before it was authorized."
			}
			r.fail(s, reason, msg)
			return
		case res.SlowDown:
			interval += larkRegSlowDownSec * unit
			r.update(s, func(v *LarkRegistrationView) { v.Interval = interval })
		}
	}
}

// stopped records why the polling context ended: the QR expired, or the session was cancelled.
func (r *LarkRegistrar) stopped(ctx context.Context, s *larkRegSession) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		r.fail(s, LarkRegReasonExpired, "The QR code expired before it was authorized.")
		return
	}
	r.fail(s, LarkRegReasonCancelled, "Setup was cancelled.")
}

// succeed validates the new credentials with BotInfo, then lets the caller persist the connector.
func (r *LarkRegistrar) succeed(s *larkRegSession, res LarkRegistrationPoll, region string) {
	// The polling context may be about to expire; the follow-up gets its own budget.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r.update(s, func(v *LarkRegistrationView) {
		v.AppID, v.InstallerOpenID, v.Region = res.AppID, res.OpenID, region
	})
	api := r.cfg.NewLarkAPI(protocol.LarkConnectorConfig{AppID: res.AppID, AppSecret: res.AppSecret, Domain: region})
	var bot LarkBot
	var err error
	for attempt := 1; attempt <= r.cfg.BotInfoAttempts; attempt++ {
		callCtx, callCancel := context.WithTimeout(ctx, 20*time.Second)
		bot, err = api.BotInfo(callCtx)
		callCancel()
		if err == nil {
			break
		}
		if attempt < r.cfg.BotInfoAttempts {
			time.Sleep(r.cfg.BotInfoRetryDelay)
		}
	}
	if err != nil {
		r.cfg.Logger.Printf("lark registration %s: bot info for new app %s: %s", s.view.ID, res.AppID, errkind.Of(err))
		r.fail(s, LarkRegReasonBotInfoFailed, "The app was created but its bot could not be reached: "+err.Error())
		return
	}
	r.update(s, func(v *LarkRegistrationView) { v.BotName = bot.Name })
	connectorID, err := s.finish(ctx, LarkRegistrationResult{
		AppID: res.AppID, AppSecret: res.AppSecret, Region: region,
		InstallerOpenID: res.OpenID, BotOpenID: bot.OpenID, BotName: bot.Name,
	})
	if err != nil {
		r.cfg.Logger.Printf("lark registration %s: save connector: %s", s.view.ID, errkind.Of(err))
		r.fail(s, LarkRegReasonCreateFailed, "The bot was created but the connector could not be saved: "+err.Error())
		return
	}
	r.mu.Lock()
	s.view.Status, s.view.ConnectorID, s.view.Reason, s.view.Message = LarkRegStatusSuccess, connectorID, "", ""
	s.finishedAt = r.cfg.Now()
	view := s.view
	r.mu.Unlock()
	r.cfg.Logger.Printf("lark registration %s: bot (%s app %s) connected as connector %s", view.ID, region, res.AppID, connectorID)
	r.done(s, view)
}

func randomRegistrationID() (string, error) {
	buf := make([]byte, 18)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
