package officialgw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Ledger is the gateway's view of ton618-server's credit ledger (reserve, extend, settle).
type Ledger interface {
	Reserve(ctx context.Context, r gatewayapi.ReserveRequest) (gatewayapi.ReserveResponse, error)
	Extend(ctx context.Context, r gatewayapi.ExtendRequest) (gatewayapi.ExtendResponse, error)
	Report(ctx context.Context, u gatewayapi.UsageReport) (gatewayapi.UsageResponse, error)
}

// Keys are the magpie gateway keys, one per tier. Each key's allow-list in magpie only reaches
// that tier's supply (magpie-supply sync), so a gateway bug still can't send a shared caller
// to a subscription account.
type Keys struct {
	Shared, Team, Owner, ReadOnly string
}

func (k Keys) forTier(t gatewayapi.Tier) string {
	switch t {
	case gatewayapi.TierOwner:
		return k.Owner
	case gatewayapi.TierTeam:
		return k.Team
	case gatewayapi.TierShared:
		return k.Shared
	}
	return ""
}

// Config configures the gateway.
type Config struct {
	MagpieURL    string
	Keys         Keys
	ServiceToken string
	PrincipalKey []byte
	Routes       *Routes
	Ledger       Ledger
	Client       *http.Client
	Now          func() time.Time
	Logger       *log.Logger
	// DefaultRPM is the per-user requests-per-minute cap when the principal names none.
	DefaultRPM int
	// MaxConcurrentPerUser bounds a user's in-flight Official calls (0 = 8).
	MaxConcurrentPerUser int
	// AnswerTimeout is how long the answer to a paid call may take, whether its caller waits or not (0 = 1 hour).
	AnswerTimeout time.Duration
	// RenewHold is how often the hold of a call that runs is renewed (0 = 10 minutes; it expires after billing.HoldTTL).
	RenewHold time.Duration
}

// Gateway serves Official model calls from operator supply in magpie.
type Gateway struct {
	cfg    Config
	mu     sync.RWMutex
	routes *Routes
	keys   Keys
	rl     *limiter
	seen   *replayCache
	status *statusCache
}

// New builds a gateway.
func New(cfg Config) *Gateway {
	if cfg.Client == nil {
		cfg.Client = &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(io.Discard, "", 0)
	}
	if cfg.DefaultRPM <= 0 {
		cfg.DefaultRPM = 120
	}
	if cfg.MaxConcurrentPerUser <= 0 {
		cfg.MaxConcurrentPerUser = 8
	}
	if cfg.AnswerTimeout <= 0 {
		cfg.AnswerTimeout = time.Hour
	}
	if cfg.RenewHold <= 0 {
		cfg.RenewHold = 10 * time.Minute
	}
	cfg.MagpieURL = strings.TrimRight(strings.TrimSpace(cfg.MagpieURL), "/")
	g := &Gateway{cfg: cfg, routes: cfg.Routes, keys: cfg.Keys, rl: newLimiter(cfg.Now), seen: newReplayCache(cfg.Now)}
	g.status = newStatusCache(g)
	return g
}

// Reload swaps routes and keys (SIGHUP).
func (g *Gateway) Reload(r *Routes, k Keys) {
	g.mu.Lock()
	g.routes, g.keys = r, k
	g.mu.Unlock()
	g.status.invalidate()
}

func (g *Gateway) snapshot() (*Routes, Keys) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.routes, g.keys
}

// Handler returns the gateway's HTTP routes.
func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", g.serveHealth)
	mux.HandleFunc("/internal/status", g.requireService(g.serveStatus))
	mux.HandleFunc("/v1/", g.requireService(g.serveModel))
	return mux
}

func (g *Gateway) requireService(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if g.cfg.ServiceToken == "" || !constantTimeEqual(tok, g.cfg.ServiceToken) {
			writeError(w, r.URL.Path, http.StatusUnauthorized, gatewayapi.CodeUnauthorized, "invalid service token")
			return
		}
		next(w, r)
	}
}

// --- model calls ---

func (g *Gateway) serveModel(w http.ResponseWriter, r *http.Request) {
	start := g.cfg.Now()
	endpoint := strings.TrimPrefix(r.URL.Path, "/v1")
	switch endpoint {
	case "/messages", "/chat/completions", "/responses":
		if r.Method != http.MethodPost {
			writeError(w, endpoint, http.StatusMethodNotAllowed, gatewayapi.CodeInvalidRequest, "method not allowed")
			return
		}
	default:
		writeError(w, endpoint, http.StatusNotFound, gatewayapi.CodeInvalidRequest, "unsupported endpoint")
		return
	}
	p, err := gatewayapi.VerifyPrincipal(r.Header.Get(gatewayapi.PrincipalHeader), g.cfg.PrincipalKey, start)
	if err != nil {
		writeError(w, endpoint, http.StatusUnauthorized, gatewayapi.CodeUnauthorized, "invalid principal")
		return
	}
	if !g.seen.add(p.RequestID, time.Unix(p.Expires, 0)) {
		writeError(w, endpoint, http.StatusUnauthorized, gatewayapi.CodeUnauthorized, "principal replayed")
		return
	}
	w.Header().Set(gatewayapi.RequestIDHeader, p.RequestID)

	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20+1))
	if err != nil || len(body) > 32<<20 {
		writeError(w, endpoint, http.StatusBadRequest, gatewayapi.CodeInvalidRequest, "request body too large or unreadable")
		return
	}
	var info struct {
		Model     string `json:"model"`
		Stream    bool   `json:"stream"`
		MaxTokens int64  `json:"max_tokens"`
		MaxOut    int64  `json:"max_output_tokens"`
		MaxCompl  int64  `json:"max_completion_tokens"`
	}
	if json.Unmarshal(body, &info) != nil || strings.TrimSpace(info.Model) == "" {
		writeError(w, endpoint, http.StatusBadRequest, gatewayapi.CodeInvalidRequest, "model is required")
		return
	}
	m, ok := provider.LookupOfficialModel(info.Model)
	routes, keys := g.snapshot()
	var targets []string
	if ok && routes != nil {
		targets = routes.Targets(m.ID, p.Tier)
	}
	if len(targets) == 0 {
		writeError(w, endpoint, http.StatusNotFound, gatewayapi.CodeModelNotAvailable, fmt.Sprintf("%s is not available on Official", info.Model))
		return
	}
	key := keys.forTier(p.Tier)
	if key == "" || g.cfg.MagpieURL == "" {
		writeError(w, endpoint, http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable")
		return
	}
	rpm := p.RateLimitRPM
	if rpm <= 0 {
		rpm = g.cfg.DefaultRPM
	}
	release, retry, ok := g.rl.acquire(p.WorkspaceID+"/"+p.UserID, rpm, g.cfg.MaxConcurrentPerUser)
	if !ok {
		w.Header().Set("Retry-After", fmt.Sprint(retry))
		writeError(w, endpoint, http.StatusTooManyRequests, gatewayapi.CodeRateLimited, "Rate limit reached")
		return
	}
	defer release()

	c := &call{
		g: g, p: p, endpoint: endpoint, model: m, stream: info.Stream, start: start, body: body,
		maxOut: max(info.MaxTokens, info.MaxOut, info.MaxCompl), prompt: promptTokens(body),
	}
	c.run(w, r, targets, key, routes)
}

// call is one Official request in flight.
type call struct {
	g        *Gateway
	p        gatewayapi.Principal
	endpoint string
	model    provider.OfficialCatalogModel
	stream   bool
	start    time.Time
	body     []byte
	maxOut   int64

	billed   bool  // charged to credits or the free allowance (false: operator subscription, estimate only)
	held     int64 // current hold
	limit    int64 // most output tokens that the hold or the free allowance permits (0 = the caller's own)
	prompt   int64 // input tokens, estimated
	servedBy string
	ttfb     time.Time
}

func (c *call) run(w http.ResponseWriter, r *http.Request, targets []string, key string, routes *Routes) {
	// Try targets in order until one answers with a response that is not a supply problem.
	// Retries happen only before the first byte reaches the client.
	status, code, msg := http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable"
	for i, target := range targets {
		c.billed = !routes.IsSubscription(target)
		if c.billed && c.held == 0 && !c.reserve(r.Context(), w) {
			return
		}
		ctx, cancel := r.Context(), context.CancelFunc(func() {})
		if c.billed {
			// Read to its end also when the caller has gone: the provider charges for what it generates, seen or not, and says
			// how much only there.
			ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), c.g.cfg.AnswerTimeout)
			go c.keepHold(ctx, c.held)
		}
		resp, err := c.send(ctx, target, key)
		if err != nil {
			cancel()
			c.g.cfg.Logger.Printf("official %s: no answer from %s: %v", c.p.RequestID, target, err)
			if neverSent(err) {
				continue
			}
			if r.Context().Err() != nil {
				status, code, msg = 499, "client closed request", "client closed request"
			}
			if c.billed {
				c.end(gatewayapi.UsageUnknown, gateway.Usage{}, status, code)
			} else {
				c.end(gatewayapi.UsageRelease, gateway.Usage{}, status, code)
			}
			writeError(w, c.endpoint, status, code, msg)
			return
		}
		if resp.StatusCode/100 == 2 {
			c.servedBy = servedBy(resp, target)
			c.stream2client(w, resp)
			cancel()
			return
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		cancel()
		status, code, msg = Classify(resp.StatusCode, raw)
		c.g.cfg.Logger.Printf("official %s: %s answered %d (%s)", c.p.RequestID, target, resp.StatusCode, code)
		if c.billed && (readErr != nil || !refused(resp.StatusCode, raw)) {
			c.end(gatewayapi.UsageUnknown, gateway.Usage{}, status, code)
			writeError(w, c.endpoint, status, code, msg)
			return
		}
		if retryable(code) && i < len(targets)-1 {
			continue
		}
		if code == gatewayapi.CodeSupplyExhausted && resp.Header.Get("X-Magpie-Resets-At") != "" {
			w.Header().Set("X-Ton618-Resets-At", resp.Header.Get("X-Magpie-Resets-At"))
		}
		break
	}
	c.end(gatewayapi.UsageRelease, gateway.Usage{}, status, code)
	writeError(w, c.endpoint, status, code, msg)
}

// reserve holds credits for the call before anything is sent upstream.
func (c *call) reserve(ctx context.Context, w http.ResponseWriter) bool {
	if c.g.cfg.Ledger == nil {
		writeError(w, c.endpoint, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable, "Billing is unavailable")
		return false
	}
	res, err := c.g.cfg.Ledger.Reserve(ctx, gatewayapi.ReserveRequest{
		WorkspaceID: c.p.WorkspaceID, UserID: c.p.UserID, RequestID: c.p.RequestID, TurnID: c.p.TurnID, Micros: c.initialHold(),
		MinMicros: c.estimate(min(shortAnswer, c.mostOutput())),
	})
	if err != nil {
		writeError(w, c.endpoint, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable, "Billing is unavailable")
		c.end(gatewayapi.UsageRelease, gateway.Usage{}, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable)
		return false
	}
	if !res.Allowed {
		code := res.Code
		if code == "" {
			code = gatewayapi.CodeOutOfCredits
		}
		status, msg := http.StatusPaymentRequired, res.Message
		switch code {
		case gatewayapi.CodeBillingUnavailable:
			status, msg = http.StatusServiceUnavailable, "Billing is unavailable" // the reason is ours, not theirs
		case gatewayapi.CodeRateLimited:
			status = http.StatusTooManyRequests
			w.Header().Set("Retry-After", "5")
		}
		if msg == "" {
			msg = "Out of credits"
		}
		writeError(w, c.endpoint, status, code, msg)
		c.end(gatewayapi.UsageRelease, gateway.Usage{}, status, code)
		return false
	}
	c.held = res.Micros
	c.fitIntoHold(res.MaxOutputTokens)
	return true
}

// neverSent: the request didn't reach magpie, so nobody can have charged for it.
func neverSent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// refused reports whether an error answer proves that the call cost nothing. OpenRouter answers with an error status only
// before a model has begun (its docs, "Pre-stream errors"); after that every failure is part of a 200. magpie answers the same
// way when it lost the provider, in words of its own, and then nobody knows, unless it never got a connection.
func refused(status int, body []byte) bool {
	var env struct {
		Error struct {
			Code     any    `json:"code"`
			Message  string `json:"message"`
			Type     string `json:"error_type"`
			Metadata struct {
				Type string `json:"error_type"`
			} `json:"metadata"`
		} `json:"error"`
		Type string `json:"error_type"`
	}
	if status < 500 && status != http.StatusRequestTimeout {
		return true
	}
	if json.Unmarshal(body, &env) != nil {
		return false
	}
	_, numbered := env.Error.Code.(float64)
	return numbered || env.Type != "" || env.Error.Type != "" || env.Error.Metadata.Type != "" || strings.Contains(env.Error.Message, ": dial tcp ")
}

// shortAnswer is the least a call must be able to answer, in tokens. A reservation always covers it.
const shortAnswer = 1_000

// unknownOutput bounds the answer of a call that names no limit, on a model whose own limit isn't known.
const unknownOutput = 128_000

// mostOutput is the longest answer the call can get, in tokens.
func (c *call) mostOutput() int64 {
	most := int64(c.model.MaxOutput)
	if c.maxOut > 0 && (most == 0 || c.maxOut < most) {
		return c.maxOut
	}
	if most == 0 {
		return unknownOutput
	}
	return most
}

// fitIntoHold holds what the call can cost at most, and where that much isn't there, bounds the answer to what is held. What
// an answer costs shows only when it is over, and nothing cuts it before.
// allowed is the most output tokens that the free allowance gives a call (0 = no such bound).
func (c *call) fitIntoHold(allowed int64) {
	most := c.mostOutput()
	if allowed > 0 && allowed < most {
		most, c.limit = allowed, allowed
	} else if c.maxOut <= 0 && c.model.MaxOutput == 0 {
		c.limit = most // the provider would take a limit of its own, and nobody knows it
	}
	want := c.estimate(most)
	if want > c.held {
		c.hold(want)
	}
	if c.held < want {
		perThousand := max(1, c.estimate(1000)-c.estimate(0))
		c.limit = max(1, min(most, (c.held-c.estimate(0))*1000/perThousand))
	}
}

// estimate is what the call costs at most with an answer of out tokens: with OpenAI, writing the prompt to the cache costs
// more than reading it as input.
func (c *call) estimate(out int64) int64 {
	u := gateway.Usage{CacheWriteTokens: c.prompt, OutputTokens: out}
	return max(1, gateway.CostMicros(u, gateway.CatalogPrice(c.model, c.prompt)))
}

// initialHold is a first, moderate reservation; fitIntoHold asks for the rest once it knows which bounds apply.
func (c *call) initialHold() int64 { return c.estimate(min(4_000, c.mostOutput())) }

func (c *call) send(ctx context.Context, target, key string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.g.cfg.MagpieURL+"/v1"+c.endpoint, bytes.NewReader(c.upstreamBody(target)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	if c.endpoint == "/messages" {
		req.Header.Set("Anthropic-Version", "2023-06-01")
	}
	if c.p.ThreadID != "" {
		req.Header.Set("X-Magpie-Session", c.p.ThreadID) // keep a conversation on one upstream (prompt cache)
	}
	req.Header.Set("X-Magpie-Caller-Name", "ton618:"+c.p.WorkspaceID+":"+c.p.UserID)
	return c.g.cfg.Client.Do(req)
}

// stream2client copies the upstream response to the caller and reads it to its end. It never cuts an answer: what it can
// cost at most was held, and bounded, before the call.
func (c *call) stream2client(w http.ResponseWriter, resp *http.Response) {
	defer resp.Body.Close()
	h := w.Header()
	for k, vs := range resp.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-magpie-") || lk == "content-length" || lk == "content-encoding" || lk == "set-cookie" ||
			lk == "connection" || lk == "transfer-encoding" {
			continue
		}
		h[k] = vs
	}
	h.Set(gatewayapi.RequestIDHeader, c.p.RequestID)
	sse := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	if sse {
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(resp.StatusCode)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	meter := gateway.NewUsageMeter(gateway.WireFormatFor("/v1"+c.endpoint), sse)
	gone := false
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if c.ttfb.IsZero() {
				c.ttfb = c.g.cfg.Now()
			}
			_, _ = meter.Write(buf[:n])
			if !gone {
				if _, werr := w.Write(buf[:n]); werr != nil {
					gone = true
				}
				_ = rc.Flush()
			}
			if gone && !c.billed {
				break
			}
		}
		if err != nil {
			break
		}
	}
	u := meter.Usage()
	switch {
	case !c.billed && u.IsZero():
		c.end(gatewayapi.UsageRelease, u, resp.StatusCode, "")
	case !c.billed:
		c.end(gatewayapi.UsageEstimate, u, resp.StatusCode, "")
	case u.Priced:
		c.end(gatewayapi.UsageBilled, u, resp.StatusCode, "")
	default: // no price came: broken off, or out of time
		c.end(gatewayapi.UsageUnknown, u, resp.StatusCode, "no_final_cost")
	}
}

// hold grows the hold to micros, or to what there is.
func (c *call) hold(micros int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := c.g.cfg.Ledger.Extend(ctx, gatewayapi.ExtendRequest{WorkspaceID: c.p.WorkspaceID, RequestID: c.p.RequestID, Micros: micros})
	if err != nil {
		c.g.cfg.Logger.Printf("official %s: could not extend the hold: %v", c.p.RequestID, err)
		return
	}
	c.held = max(c.held, res.Micros)
}

// keepHold keeps a hold of micros from expiring until ctx ends, also while the provider says nothing.
func (c *call) keepHold(ctx context.Context, micros int64) {
	tick := time.NewTicker(c.g.cfg.RenewHold)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_, err := c.g.cfg.Ledger.Extend(ctx, gatewayapi.ExtendRequest{WorkspaceID: c.p.WorkspaceID, RequestID: c.p.RequestID, Micros: micros})
			if err != nil && ctx.Err() == nil {
				c.g.cfg.Logger.Printf("official %s: could not renew the hold: %v", c.p.RequestID, err)
			}
		}
	}
}

// end settles the call, exactly once, by what is known about it:
//   - billed: the provider's final cost arrived. That is booked, for the person and for the service.
//   - release: the call surely cost nothing. Everything is given back.
//   - unknown: anything else. The person pays nothing, and the service counts the whole hold as spent.
//   - estimate: the operator's own subscription answered; there is nothing to pay.
//
// It also reports the audit fields. Every report names the user.
func (c *call) end(kind string, u gateway.Usage, status int, code string) {
	if c.g.cfg.Ledger == nil {
		return
	}
	list := gateway.CostMicros(u, gateway.CatalogPrice(c.model, u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens))
	now := c.g.cfg.Now()
	ttfb := now.Sub(c.start)
	if !c.ttfb.IsZero() {
		ttfb = c.ttfb.Sub(c.start)
	}
	rep := gatewayapi.UsageReport{
		Kind: kind, WorkspaceID: c.p.WorkspaceID, UserID: c.p.UserID, APIKeyID: c.p.APIKeyID, ThreadID: c.p.ThreadID,
		TurnID: c.p.TurnID, RequestID: c.p.RequestID, Tier: c.p.Tier, ModelKey: c.model.ID, Endpoint: "/v1" + c.endpoint,
		ServedBy: c.servedBy, Status: status, ErrorCode: code, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, ListCostMicros: list, Stream: c.stream,
		LatencyMS: now.Sub(c.start).Milliseconds(), TTFBMS: ttfb.Milliseconds(), Started: c.start,
	}
	if kind == gatewayapi.UsageBilled {
		rep.UpstreamMicros = &u.UpstreamMicros
		if u.UpstreamMicros > c.held {
			c.hold(u.UpstreamMicros) // more than it could cost: take what credits still have, the rest is the service's
		}
	}
	if kind == gatewayapi.UsageUnknown {
		c.g.cfg.Logger.Printf("official %s: nobody knows what this call cost; the service counts its hold of %d", c.p.RequestID, c.held)
	}
	for attempt := 0; attempt < 3; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := c.g.cfg.Ledger.Report(ctx, rep)
		cancel()
		if err == nil {
			c.held = 0
			return
		}
		c.g.cfg.Logger.Printf("official %s: usage report failed (attempt %d): %v", c.p.RequestID, attempt+1, err)
		time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
	}
	// Not settled: when the hold expires (billing.HoldTTL) the person gets theirs back, and the service counts all of it.
	c.g.cfg.Logger.Printf("official %s: usage NOT recorded: kind=%s user=%s tokens=%d/%d list=%d", c.p.RequestID, kind, c.p.UserID, u.InputTokens, u.OutputTokens, list)
}

// --- helpers ---

func servedBy(resp *http.Response, target string) string {
	p := resp.Header.Get("X-Magpie-Provider")
	a := resp.Header.Get("X-Magpie-Account")
	switch {
	case p != "" && a != "":
		return p + "/" + a
	case p != "":
		return p
	}
	prov, _, _ := strings.Cut(target, "/")
	return prov
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
