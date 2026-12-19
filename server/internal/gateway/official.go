package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// RequestIDHeader carries the gateway request id on the response and the upstream request.
// LegacyRequestIDHeader is its pre-rename (TON-187) name: read and written alongside the new
// one so a server and gateway of different vintages keep talking during a rolling deploy.
const RequestIDHeader = "X-Galaxia-Request-Id"
const LegacyRequestIDHeader = "X-Ton618-Request-Id"

// setRequestIDHeader sets the request id under the current and the pre-rename header name.
func setRequestIDHeader(h http.Header, id string) {
	h.Set(RequestIDHeader, id)
	h.Set(LegacyRequestIDHeader, id)
}

// OfficialRouteID is the route id of official-gateway models (provider.OfficialSource).
const OfficialRouteID = "official"

// TokenResolver resolves bearer tokens (auth.Authenticator satisfies it).
type TokenResolver interface {
	ResolveToken(ctx context.Context, token string) (auth.Principal, error)
}

// RouteTarget is where a model route sends calls, with the credentials the server holds.
type RouteTarget struct {
	Kind        protocol.ModelRouteKind
	BaseURL     string
	APIKey      string
	Headers     map[string]string
	Provider    string // anthropic | openai | openrouter | custom | ...
	WireAPI     string // anthropic_messages | responses | chat_completions
	OwnerUserID string
	Scope       string // "personal" | "workspace"
}

// RouteResolver resolves a workspace's model route (wired from api.Server.ResolveModelRoute).
type RouteResolver func(ctx context.Context, workspaceID, routeID, modelKey string) (RouteTarget, error)

// ModelGatewayConfig configures NewModelGateway.
type ModelGatewayConfig struct {
	// UpstreamURL / UpstreamKey: the official gateway's upstream (config.Config.OfficialUpstream).
	UpstreamURL string
	UpstreamKey string
	// Official routes built-in catalog models (provider.OfficialCatalog) to upstreams; its
	// Default falls back to UpstreamURL/UpstreamKey.
	Official OfficialRouting
	// OfficialOff (GALAXIA_OFFICIAL_ROUTES=off): this server has no Official provider at all.
	// /gateway/official is not mounted and OfficialStatus reports OfficialReasonOff.
	OfficialOff          bool
	Auth                 TokenResolver
	Limiter              *auth.RateLimiter
	Billing              billing.Service
	Telemetry            telemetry.Sink
	Routes               RouteResolver
	RouteResolverForUser func(ctx context.Context, workspaceID, userID, routeID, modelKey string) (RouteTarget, error)
	// Relay forwards magpie-route calls through a node when the server cannot reach the
	// route's Magpie directly (optional).
	Relay     *Relay
	LocalMode bool
	// OnTurnAdmissionDenied fires when a mid-turn model call is refused admission (e.g. 402 out_of_credits).
	OnTurnAdmissionDenied func(threadID, turnID, code, message string)
	// Client is the upstream HTTP client (default: no overall timeout; the request context
	// bounds every call).
	Client *http.Client
	// BYOKClient carries calls to members' BYOK base URLs (default: Client in local mode,
	// a public-addresses-only client otherwise; tests override it).
	BYOKClient *http.Client
	PriceTTL   time.Duration
	Now        func() time.Time
}

// ModelGateway serves the metered model gateway: /gateway/official/v1/* (API keys with the
// gateway scope, and turn tokens of official-route turns; billed to workspace credits) and
// /gateway/r/{routeId}/v1/* (turn tokens only; the route's Magpie or BYOK upstream with the
// key held server-side; recorded at $0).
type ModelGateway struct {
	upstreamURL           string
	upstreamKey           string
	official              OfficialRouting
	officialOff           bool
	auth                  TokenResolver
	limiter               *auth.RateLimiter
	billing               billing.Service
	sink                  telemetry.Sink
	routes                RouteResolver
	routesForUser         func(ctx context.Context, workspaceID, userID, routeID, modelKey string) (RouteTarget, error)
	relay                 *Relay
	localMode             bool
	onTurnAdmissionDenied func(threadID, turnID, code, message string)
	client                *http.Client
	byokClient            *http.Client // BYOK upstreams: public addresses only outside local mode (TON-20)
	prices                *priceCatalog
	now                   func() time.Time

	routeMu    sync.Mutex
	routeCache map[string]cachedRoute

	// remote: Official served by galaxia-gateway (TON-66); nil keeps the in-process path.
	remote      *RemoteOfficial
	remoteState *remoteState
}

type cachedRoute struct {
	target RouteTarget
	at     time.Time
}

const routeCacheTTL = time.Minute

// NewModelGateway builds the gateway.
func NewModelGateway(cfg ModelGatewayConfig) *ModelGateway {
	g := &ModelGateway{
		upstreamURL:           strings.TrimRight(strings.TrimSpace(cfg.UpstreamURL), "/"),
		upstreamKey:           strings.TrimSpace(cfg.UpstreamKey),
		auth:                  cfg.Auth,
		limiter:               cfg.Limiter,
		billing:               cfg.Billing,
		sink:                  cfg.Telemetry,
		routes:                cfg.Routes,
		routesForUser:         cfg.RouteResolverForUser,
		relay:                 cfg.Relay,
		localMode:             cfg.LocalMode,
		onTurnAdmissionDenied: cfg.OnTurnAdmissionDenied,
		client:                cfg.Client,
		now:                   cfg.Now,
		routeCache:            map[string]cachedRoute{},
		official:              cfg.Official,
		officialOff:           cfg.OfficialOff,
	}
	if strings.TrimSpace(g.official.Default.URL) == "" {
		g.official.Default = OfficialUpstream{URL: g.upstreamURL, Key: g.upstreamKey}
	}
	g.official.Default.URL = strings.TrimRight(strings.TrimSpace(g.official.Default.URL), "/")
	if g.billing == nil {
		g.billing = billing.NoopService{}
	}
	if g.sink == nil {
		g.sink = telemetry.NoopSink{}
	}
	if g.client == nil {
		g.client = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	g.byokClient = cfg.BYOKClient
	if g.byokClient == nil {
		g.byokClient = g.client
	}
	if !g.localMode && cfg.BYOKClient == nil {
		// A member's BYOK base URL must not reach the server's loopback, private network or
		// cloud metadata endpoint. Operator-configured upstreams keep the default client.
		g.byokClient = &http.Client{Transport: netguard.NewTransport()}
	}
	if g.now == nil {
		g.now = func() time.Time { return time.Now().UTC() }
	}
	ttl := cfg.PriceTTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	g.prices = &priceCatalog{baseURL: g.upstreamURL, key: g.upstreamKey, client: g.client, ttl: ttl, now: g.now}
	return g
}

// Mount registers the gateway routes on r (alongside the /gateway/v1 relay).
func (g *ModelGateway) Mount(r chi.Router) {
	if g.officialOff {
		// No Official provider on this server: the official gateway does not exist (404), and
		// the relay's catch-all must not answer for it either.
		r.Handle("/gateway/official", http.NotFoundHandler())
		r.Handle("/gateway/official/*", http.NotFoundHandler())
	} else {
		r.Handle("/gateway/official", http.HandlerFunc(g.ServeOfficial))
		r.Handle("/gateway/official/*", http.HandlerFunc(g.ServeOfficial))
	}
	r.Handle("/gateway/r/{routeId}", http.HandlerFunc(g.ServeRoute))
	r.Handle("/gateway/r/{routeId}/*", http.HandlerFunc(g.ServeRoute))
	g.MountInternal(r)
}

// Warm loads the official price catalog (call once at boot, off the request path).
func (g *ModelGateway) Warm(ctx context.Context) { g.prices.refresh(ctx) }

// OfficialAvailable reports whether the official gateway can serve calls: an upstream is
// configured and, when it is a single default upstream, it answered recently. It never blocks:
// a stale answer triggers a background refresh.
func (g *ModelGateway) OfficialAvailable() bool {
	ok, _ := g.OfficialStatus("")
	return ok
}

// Reasons the official models can't run, shown on disabled picker entries.
const (
	OfficialReasonNotConfigured = "Official gateway not configured"
	OfficialReasonUnreachable   = "Official gateway unreachable"
	OfficialReasonOff           = "Official models are not offered on this server"
)

// OfficialOff reports whether this server has the Official provider turned off
// (GALAXIA_OFFICIAL_ROUTES=off).
func (g *ModelGateway) OfficialOff() bool { return g.officialOff }

// OfficialConfigured reports whether any official upstream is set.
func (g *ModelGateway) OfficialConfigured() bool {
	if g.officialOff {
		return false
	}
	return g.remote.Configured() || g.official.Configured()
}

// OfficialStatus reports whether a maker's catalog models can run on the official gateway
// ("" = any maker), with the reason when they can't. Never blocks.
func (g *ModelGateway) OfficialStatus(maker string) (bool, string) {
	if g.officialOff {
		return false, OfficialReasonOff
	}
	if g.remote.Configured() {
		return g.remoteOfficialStatus(maker)
	}
	if !g.official.Configured() {
		return false, OfficialReasonNotConfigured
	}
	if maker != "" {
		if u, ok := g.official.Makers[maker]; ok && u.URL != "" {
			return true, "" // a maker's own API: not probed
		}
		if g.official.Default.URL == "" {
			return false, OfficialReasonNotConfigured
		}
	} else if g.official.Default.URL == "" {
		return true, "" // per-maker upstreams only
	}
	if !g.prices.fresh() {
		go g.prices.refresh(context.Background())
	}
	if !g.prices.healthy() {
		return false, OfficialReasonUnreachable
	}
	return true, ""
}

// --- endpoints ---

// gatewayEndpoint returns the normalized endpoint ("/messages") of a request below a gateway
// base, accepting both "<base>/v1/messages" and "<base>/messages" (OpenAI SDKs are pointed
// at <base>/v1, Anthropic SDKs at <base>).
func gatewayEndpoint(rest string) string {
	e := "/" + strings.Trim(rest, "/")
	if e == "/v1" {
		return "/"
	}
	return strings.TrimPrefix(e, "/v1")
}

func allowedEndpoint(method, endpoint string) (allowed, methodOK bool) {
	want := ""
	switch endpoint {
	case "/models":
		want = http.MethodGet
	case "/messages", "/messages/count_tokens", "/chat/completions", "/responses":
		want = http.MethodPost
	default:
		return false, false
	}
	return true, method == want
}

// meteredEndpoint reports whether calls to endpoint consume tokens.
func meteredEndpoint(endpoint string) bool {
	switch endpoint {
	case "/messages", "/chat/completions", "/responses":
		return true
	}
	return false
}

var versionSuffix = regexp.MustCompile(`/v\d+$`)

// upstreamURL joins an upstream base and a "/v1/..." path: a base that already ends in a
// version segment ("https://api.openai.com/v1", ".../api/v3") keeps it.
func upstreamURL(base, v1Path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if u, err := url.Parse(base); err == nil && versionSuffix.MatchString(strings.TrimRight(u.Path, "/")) {
		return base + strings.TrimPrefix(v1Path, "/v1")
	}
	return base + v1Path
}

func newRequestID() string { return "gwr_" + strings.ReplaceAll(uuid.NewString(), "-", "") }

// --- official ---

// ServeOfficial handles /gateway/official/*.
func (g *ModelGateway) ServeOfficial(w http.ResponseWriter, r *http.Request) {
	start := g.now()
	reqID := newRequestID()
	setRequestIDHeader(w.Header(), reqID)
	endpoint, ok := checkEndpoint(w, r, chi.URLParam(r, "*"))
	if !ok {
		return
	}
	p, ok := g.authenticate(w, r)
	if !ok {
		return
	}
	switch {
	case p.Kind == auth.PrincipalUser && p.HasScope(auth.ScopeGateway):
	case p.Kind == auth.PrincipalTurn && p.RouteID == OfficialRouteID:
	default:
		writeGatewayError(w, http.StatusForbidden, "forbidden", "this token cannot use the official gateway (API keys need the gateway scope)")
		return
	}
	if !g.allowRate(w, r, p, reqID, start, "official", endpoint) {
		return
	}
	if g.remote.Configured() {
		g.serveRemoteOfficial(w, r, p, reqID, start, endpoint)
		return
	}
	if !g.official.Configured() {
		writeGatewayError(w, http.StatusServiceUnavailable, "upstream_unavailable", "the official gateway has no upstream configured")
		return
	}
	if endpoint == "/models" {
		g.serveOfficialModels(w, r)
		return
	}
	body, info, ok := readModelRequest(w, r)
	if !ok {
		return
	}
	if m, found := provider.LookupOfficialModel(info.Model); found {
		g.serveOfficialCatalog(w, r, p, reqID, start, endpoint, body, info, m)
		return
	}
	if g.upstreamURL == "" {
		writeGatewayError(w, http.StatusBadRequest, "model_not_found", fmt.Sprintf("model %q is not available on the official gateway", info.Model))
		return
	}
	c := call{
		p: p, reqID: reqID, start: start, route: "official", endpoint: endpoint, model: info.Model, stream: info.Stream,
		baseURL: g.upstreamURL, body: body, provider: "official",
		setAuth: func(h http.Header) { h.Set("Authorization", "Bearer "+g.upstreamKey) },
	}
	if meteredEndpoint(endpoint) {
		price, known := g.prices.lookup(r.Context(), info.Model)
		if !known {
			if !g.prices.available(r.Context()) {
				writeGatewayError(w, http.StatusServiceUnavailable, "upstream_unavailable", "the official gateway upstream is unreachable")
				return
			}
			writeGatewayError(w, http.StatusBadRequest, "model_not_found", fmt.Sprintf("model %q is not available on the official gateway", info.Model))
			return
		}
		c.price, c.billed = price, true
		if adm := g.billing.AdmitModel(r.Context(), p.WorkspaceID); !adm.Allowed {
			g.refuseAdmission(w, c, adm)
			return
		}
		if endpoint == "/chat/completions" && info.Stream {
			c.body = withStreamUsage(c.body)
		}
	}
	g.forward(w, r, c)
}

// serveOfficialCatalog forwards a call for a built-in catalog model to its upstream, with the
// model renamed to the upstream's id, billed at the catalog's list price.
func (g *ModelGateway) serveOfficialCatalog(w http.ResponseWriter, r *http.Request, p auth.Principal, reqID string, start time.Time,
	endpoint string, body []byte, info modelRequestInfo, m provider.OfficialCatalogModel) {
	up, ok := g.official.upstreamFor(m)
	if !ok {
		writeGatewayError(w, http.StatusServiceUnavailable, "upstream_unavailable", fmt.Sprintf("the official gateway has no upstream for %s models", m.Maker))
		return
	}
	upstreamModel := g.official.upstreamModelID(m)
	if up == g.official.Default && strings.TrimSpace(g.official.Aliases[m.ID]) == "" {
		upstreamModel = g.prices.resolveAlias(r.Context(), m)
	}
	key := up.Key
	c := call{
		p: p, reqID: reqID, start: start, route: "official", endpoint: endpoint, model: m.ID, stream: info.Stream,
		baseURL: up.URL, body: rewriteModel(body, upstreamModel), provider: "official", catalog: &m,
		setAuth: func(h http.Header) {
			if key == "" {
				return
			}
			h.Set("Authorization", "Bearer "+key)
			if endpoint == "/messages" || endpoint == "/messages/count_tokens" {
				h.Set("X-Api-Key", key) // Anthropic's own API authenticates with x-api-key
			}
		},
	}
	if meteredEndpoint(endpoint) {
		c.price, c.billed = CatalogPrice(m, 0), true
		if adm := g.billing.AdmitModel(r.Context(), p.WorkspaceID); !adm.Allowed {
			g.refuseAdmission(w, c, adm)
			return
		}
		if endpoint == "/chat/completions" && info.Stream {
			c.body = withStreamUsage(c.body)
		}
	}
	g.forward(w, r, c)
}

// serveOfficialModels lists the official models: the built-in catalog (for the makers an
// upstream covers) plus, with a default upstream, its own priced models under their upstream ids.
func (g *ModelGateway) serveOfficialModels(w http.ResponseWriter, r *http.Request) {
	catalog := officialModelsListing(g.official)
	if g.upstreamURL == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(catalog)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstreamURL(g.upstreamURL, "/v1/models"), nil)
	if err != nil {
		writeGatewayError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.upstreamKey)
	resp, err := g.client.Do(req)
	if err != nil {
		writeGatewayError(w, http.StatusBadGateway, "upstream_unavailable", "the official gateway upstream is unreachable")
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || resp.StatusCode/100 != 2 {
		writeGatewayError(w, http.StatusBadGateway, "upstream_error", fmt.Sprintf("upstream /v1/models returned %d", resp.StatusCode))
		return
	}
	out, err := filterPricedModels(raw)
	if err != nil {
		writeGatewayError(w, http.StatusBadGateway, "upstream_error", err.Error())
		return
	}
	out = mergeModelListings(catalog, out)
	if prices, perr := ParseModelPrices(raw); perr == nil {
		g.prices.store(prices)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// filterPricedModels keeps entries of an OpenAI-style model list that carry a pricing object,
// preserving every other field.
func filterPricedModels(raw []byte) ([]byte, error) {
	var env map[string]json.RawMessage
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse upstream /v1/models: %w", err)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(env["data"], &items); err != nil {
		return nil, fmt.Errorf("parse upstream /v1/models data: %w", err)
	}
	kept := make([]json.RawMessage, 0, len(items))
	for _, it := range items {
		var probe struct {
			Pricing json.RawMessage `json:"pricing"`
		}
		if json.Unmarshal(it, &probe) == nil && len(probe.Pricing) > 0 && string(probe.Pricing) != "null" {
			kept = append(kept, it)
		}
	}
	data, _ := json.Marshal(kept)
	env["data"] = data
	return json.Marshal(env)
}

func (g *ModelGateway) refuseAdmission(w http.ResponseWriter, c call, adm billing.Admission) {
	code := adm.Code
	if code == "" {
		code = "out_of_credits"
	}
	status := http.StatusPaymentRequired
	if code == "billing_unavailable" {
		status = http.StatusServiceUnavailable
	}
	msg := adm.Message
	if msg == "" {
		msg = "Out of credits"
	}
	writeGatewayError(w, status, code, msg)
	g.recordRequest(c, status, false, 0, 0, Usage{}, 0, code)
	if c.p.Kind == auth.PrincipalTurn && c.p.ThreadID != "" && g.onTurnAdmissionDenied != nil {
		g.onTurnAdmissionDenied(c.p.ThreadID, c.p.TurnID, code, msg)
	}
}

// --- shared request plumbing ---

func checkEndpoint(w http.ResponseWriter, r *http.Request, rest string) (string, bool) {
	endpoint := gatewayEndpoint(rest)
	allowed, methodOK := allowedEndpoint(r.Method, endpoint)
	if !allowed {
		writeGatewayError(w, http.StatusNotFound, "not_found", "unsupported gateway endpoint")
		return "", false
	}
	if !methodOK {
		writeGatewayError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed for gateway endpoint")
		return "", false
	}
	return endpoint, true
}

func (g *ModelGateway) authenticate(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	tok := auth.BearerToken(r)
	if tok == "" {
		writeGatewayError(w, http.StatusUnauthorized, "unauthorized", "missing API key: send Authorization: Bearer galaxia_sk_…")
		return auth.Principal{}, false
	}
	if g.auth == nil {
		writeGatewayError(w, http.StatusServiceUnavailable, "auth_unavailable", "authentication is not configured")
		return auth.Principal{}, false
	}
	p, err := g.auth.ResolveToken(r.Context(), tok)
	if err != nil {
		if errors.Is(err, auth.ErrUnauthorized) {
			g.sink.Audit(telemetry.AuditEntry{
				Time: g.now(), ActorKind: string(auth.PrincipalAnonymous), ActorID: auth.DisplayPrefix(tok), Action: "auth.denied",
				Resource: "gateway:" + r.URL.Path, Outcome: "denied", Detail: map[string]any{"reason": err.Error()},
			})
			writeGatewayError(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return auth.Principal{}, false
		}
		writeGatewayError(w, http.StatusServiceUnavailable, "auth_unavailable", "could not verify the token")
		return auth.Principal{}, false
	}
	return p, true
}

func (g *ModelGateway) allowRate(w http.ResponseWriter, r *http.Request, p auth.Principal, reqID string, start time.Time, route, endpoint string) bool {
	ok, retry := g.limiter.Allow(r.Context(), p)
	if ok {
		return true
	}
	auth.WriteRateLimited(w, retry)
	g.recordRequest(call{p: p, reqID: reqID, start: start, route: route, endpoint: endpoint}, http.StatusTooManyRequests, false, 0, 0, Usage{}, 0, "rate_limited")
	return false
}

type modelRequestInfo struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}

func readModelRequest(w http.ResponseWriter, r *http.Request) ([]byte, modelRequestInfo, bool) {
	var info modelRequestInfo
	body, err := io.ReadAll(io.LimitReader(r.Body, node.MaxProxyBodyBytes+1))
	if err != nil {
		writeGatewayError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return nil, info, false
	}
	if len(body) > node.MaxProxyBodyBytes {
		writeGatewayError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body exceeds the gateway limit")
		return nil, info, false
	}
	if err := json.Unmarshal(body, &info); err != nil {
		writeGatewayError(w, http.StatusBadRequest, "invalid_json", "request body must be a JSON object")
		return nil, info, false
	}
	info.Model = strings.TrimSpace(info.Model)
	if info.Model == "" {
		writeGatewayError(w, http.StatusBadRequest, "validation_error", "model is required")
		return nil, info, false
	}
	return body, info, true
}

// withStreamUsage asks an OpenAI chat stream for its final usage chunk (metering needs it)
// unless the client already chose stream_options.
func withStreamUsage(body []byte) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return body
	}
	if _, set := obj["stream_options"]; set {
		return body
	}
	obj["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}

// --- forwarding ---

// call is one gateway request on its way upstream.
type call struct {
	p        auth.Principal
	reqID    string
	start    time.Time
	route    string // telemetry route: official | magpie | byok:<id>
	endpoint string // "/messages"
	model    string
	stream   bool
	provider string
	billed   bool // official: drawn from workspace credits
	byok     bool // the user's own key / subscription: recorded at $0
	price    ModelPrice
	hasPrice bool
	// catalog is the built-in Official model of the call: its long-context tier is picked from
	// the reported usage.
	catalog *provider.OfficialCatalogModel

	baseURL        string
	setAuth        func(h http.Header)
	headers        map[string]string
	body           []byte
	relayFallback  bool // magpie: retry through a node when the server can't dial it
	forceRelayOnly bool // magpie in multi-tenant remote mode: never dial server host loopback
	ownerUserID    string
}

func (g *ModelGateway) forward(w http.ResponseWriter, r *http.Request, c call) {
	ctx := r.Context()
	if traceID, spanID, ok := telemetry.ParseTraceparent(r.Header.Get("traceparent")); ok {
		ctx = telemetry.ContextWithTrace(ctx, traceID, spanID)
	}
	ctx, endSpan := telemetry.StartSpan(ctx, "model.call")
	sc := telemetry.SpanContextFromContext(ctx)

	mw := newMeteredWriter(w, WireFormatFor("/v1"+c.endpoint), g.now)
	var status int
	var errMsg string
	if (c.baseURL == "" || c.forceRelayOnly) && c.relayFallback && g.relay != nil {
		// The route's Magpie is only known to a node (or remote mode forbids dialing host
		// loopback directly): relay strictly through the caller's own node.
		g.viaRelay(mw, r, c)
		status = mw.status
	} else {
		target := upstreamURL(c.baseURL, "/v1"+c.endpoint)
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		upReq, err := http.NewRequestWithContext(ctx, r.Method, target, bytes.NewReader(c.body))
		if err != nil {
			status, errMsg = http.StatusBadGateway, err.Error()
			writeGatewayError(w, status, "upstream_error", "invalid upstream URL")
		} else {
			copyRequestHeaders(upReq.Header, r.Header)
			if c.setAuth != nil {
				c.setAuth(upReq.Header)
			}
			for k, v := range c.headers {
				if k = strings.TrimSpace(k); k != "" {
					upReq.Header.Set(k, v)
				}
			}
			setRequestIDHeader(upReq.Header, c.reqID)
			upReq.Header.Set("Traceparent", telemetry.Traceparent(sc.TraceID, sc.SpanID))
			if len(c.body) > 0 && upReq.Header.Get("Content-Type") == "" {
				upReq.Header.Set("Content-Type", "application/json")
			}
			client := g.client
			if c.byok && c.route != "magpie" {
				client = g.byokClient
			}
			resp, doErr := client.Do(upReq)
			switch {
			case doErr == nil:
				status, errMsg = g.copyResponse(mw, resp, c.reqID)
			case c.relayFallback && g.relay != nil && isDialError(doErr) && ctx.Err() == nil:
				g.viaRelay(mw, r, c)
				status = mw.status
			case r.Context().Err() != nil:
				status, errMsg = 499, "client closed request"
			default:
				status, errMsg = http.StatusBadGateway, doErr.Error()
				writeGatewayError(w, status, "upstream_unavailable", "the model upstream is unreachable")
			}
		}
	}
	if r.Context().Err() != nil && errMsg == "" {
		status, errMsg = 499, "client closed request"
	}

	usage := mw.usage()
	listCost := int64(0)
	if c.catalog != nil {
		c.price = CatalogPrice(*c.catalog, usage.InputTokens+usage.CacheReadTokens+usage.CacheWriteTokens)
	}
	if c.billed || c.hasPrice {
		listCost = CostMicros(usage, c.price)
	}
	billedCost := listCost
	if c.byok {
		billedCost = 0
	}
	latency := g.now().Sub(c.start)
	ttfb := latency
	if !mw.firstByte.IsZero() {
		ttfb = mw.firstByte.Sub(c.start)
	}
	if !usage.IsZero() {
		recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		if err := g.billing.RecordModelUsage(recCtx, billing.ModelUsage{
			WorkspaceID: c.p.WorkspaceID, UserID: c.p.UserID, APIKeyID: c.p.APIKeyID, ThreadID: c.p.ThreadID, TurnID: c.p.TurnID,
			ModelKey: c.model, Provider: c.provider, InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
			CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens, CostMicros: listCost,
			BYOK: c.byok, IdempotencyKey: "gw:" + c.reqID,
		}); err != nil && errMsg == "" {
			errMsg = "billing: " + err.Error()
		}
		cancel()
	}
	if errMsg == "" && status >= 400 {
		errMsg = http.StatusText(status)
	}
	g.recordRequest(c, status, c.stream || mw.sse, latency, ttfb, usage, billedCost, errMsg)
	var spanErr error
	if status >= 400 {
		spanErr = errors.New(errMsg)
	}
	endSpan(spanErr, map[string]any{
		"model": c.model, "route": c.route, "endpoint": "/v1" + c.endpoint, "status": status, "requestId": c.reqID,
		"inputTokens": usage.InputTokens, "outputTokens": usage.OutputTokens, "cacheReadTokens": usage.CacheReadTokens,
		"cacheWriteTokens": usage.CacheWriteTokens, "costMicros": billedCost, "ttfbMs": ttfb.Milliseconds(),
		"workspaceId": c.p.WorkspaceID, "threadId": c.p.ThreadID, "turnId": c.p.TurnID,
	})
}

func (g *ModelGateway) recordRequest(c call, status int, stream bool, latency, ttfb time.Duration, u Usage, cost int64, errMsg string) {
	g.sink.Gateway(telemetry.GatewayRequest{
		ID: c.reqID, Time: c.start, WorkspaceID: c.p.WorkspaceID, PrincipalKind: string(c.p.Kind), APIKeyID: c.p.APIKeyID,
		ThreadID: c.p.ThreadID, TurnID: c.p.TurnID, Route: c.route, Endpoint: "/v1" + c.endpoint, Model: c.model,
		Status: status, Stream: stream, LatencyMS: latency.Milliseconds(), TTFBMS: ttfb.Milliseconds(),
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheReadTokens: u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens, CostMicros: cost, Error: errMsg,
	})
}

// copyResponse streams an upstream response to the client chunk by chunk, flushing each one
// (SSE must never be buffered).
func (g *ModelGateway) copyResponse(mw *meteredWriter, resp *http.Response, reqID string) (int, string) {
	defer resp.Body.Close()
	h := mw.Header()
	for k, vs := range resp.Header {
		if skipResponseHeader(k) {
			continue
		}
		h[k] = vs
	}
	setRequestIDHeader(h, reqID)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		h.Set("X-Accel-Buffering", "no")
		h.Set("Cache-Control", "no-cache")
	}
	mw.WriteHeader(resp.StatusCode)
	mw.Flush()
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := mw.Write(buf[:n]); werr != nil {
				return resp.StatusCode, "client closed request"
			}
			mw.Flush()
		}
		if err == io.EOF {
			return resp.StatusCode, ""
		}
		if err != nil {
			return resp.StatusCode, "upstream read: " + err.Error()
		}
	}
}

// viaRelay sends a magpie-route call through the node relay (/gateway/v1/*), metering the
// relayed response like a direct one.
func (g *ModelGateway) viaRelay(mw *meteredWriter, r *http.Request, c call) {
	req := r.Clone(r.Context())
	req.URL.Path = "/gateway/v1" + c.endpoint
	req.URL.RawPath = ""
	req.Body = io.NopCloser(bytes.NewReader(c.body))
	req.ContentLength = int64(len(c.body))
	req.Header = http.Header{}
	copyRequestHeaders(req.Header, r.Header)
	if c.setAuth != nil {
		c.setAuth(req.Header)
	}
	setRequestIDHeader(req.Header, c.reqID)
	setRequestIDHeader(mw.Header(), c.reqID)
	userID := c.ownerUserID
	if userID == "" {
		userID = c.p.UserID
	}
	g.relay.ServeHTTPFor(mw, req, c.p.WorkspaceID, userID)
	if !mw.wroteHeader {
		mw.WriteHeader(http.StatusOK)
	}
}

func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// copyRequestHeaders forwards client headers except hop-by-hop, credentials, forwarding and
// encoding headers (the transport negotiates compression and decodes it, so usage parsing
// always sees plain bytes).
func copyRequestHeaders(dst, src http.Header) {
	for k, vs := range src {
		switch strings.ToLower(k) {
		case "authorization", "x-api-key", "cookie", "accept-encoding", "traceparent", "tracestate",
			"x-forwarded-for", "x-forwarded-host", "x-forwarded-proto", "x-real-ip", "true-client-ip", "forwarded",
			strings.ToLower(RequestIDHeader), strings.ToLower(LegacyRequestIDHeader):
			continue
		}
		if isHopByHop(k) {
			continue
		}
		dst[k] = append([]string(nil), vs...)
	}
}

func skipResponseHeader(k string) bool {
	if isHopByHop(k) {
		return true
	}
	switch strings.ToLower(k) {
	case "set-cookie", "content-encoding":
		return true
	}
	return false
}

func writeGatewayError(w http.ResponseWriter, status int, code, msg string) {
	writeRelayJSON(w, status, map[string]any{"code": code, "error": msg, "message": msg})
}

// --- metered response writer ---

// meteredWriter passes a response through to the client while feeding the body to a usage
// meter and timing the first byte.
type meteredWriter struct {
	w           http.ResponseWriter
	rc          *http.ResponseController
	wire        WireFormat
	now         func() time.Time
	meter       *UsageMeter
	status      int
	sse         bool
	wroteHeader bool
	firstByte   time.Time
}

func newMeteredWriter(w http.ResponseWriter, wire WireFormat, now func() time.Time) *meteredWriter {
	return &meteredWriter{w: w, rc: http.NewResponseController(w), wire: wire, now: now}
}

func (m *meteredWriter) Header() http.Header { return m.w.Header() }

func (m *meteredWriter) WriteHeader(code int) {
	if m.wroteHeader {
		return
	}
	m.wroteHeader, m.status = true, code
	m.sse = strings.Contains(strings.ToLower(m.w.Header().Get("Content-Type")), "text/event-stream")
	if code/100 == 2 {
		m.meter = NewUsageMeter(m.wire, m.sse)
	}
	m.w.WriteHeader(code)
}

func (m *meteredWriter) Write(p []byte) (int, error) {
	if !m.wroteHeader {
		m.WriteHeader(http.StatusOK)
	}
	if len(p) > 0 && m.firstByte.IsZero() {
		m.firstByte = m.now()
	}
	if m.meter != nil {
		_, _ = m.meter.Write(p)
	}
	return m.w.Write(p)
}

// Flush sends buffered bytes to the client now.
func (m *meteredWriter) Flush() { _ = m.rc.Flush() }

func (m *meteredWriter) usage() Usage {
	if m.meter == nil {
		return Usage{}
	}
	return m.meter.Usage()
}
