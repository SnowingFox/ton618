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
	// ExtendStep: how far ahead of the running cost a stream's hold is kept (0 = 20,000 µ$).
	ExtendStep int64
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
	if cfg.ExtendStep <= 0 {
		cfg.ExtendStep = 20_000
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

	billed   bool      // charged to credits or the free allowance (false: operator subscription, estimate only)
	held     int64     // current hold
	limit    int64     // most output tokens that the hold or the free allowance permits (0 = the caller's own)
	renewed  time.Time // when the hold was last made or renewed
	prompt   int64     // input tokens, estimated
	servedBy string
	ttfb     time.Time
}

func (c *call) run(w http.ResponseWriter, r *http.Request, targets []string, key string, routes *Routes) {
	ctx := r.Context()
	// Try targets in order until one answers with a response that is not a supply problem.
	// Retries happen only before the first byte reaches the client.
	var lastStatus int
	var lastCode, lastMsg string
	for i, target := range targets {
		c.billed = !routes.IsSubscription(target)
		if c.billed && c.held == 0 {
			if !c.reserve(ctx, w) {
				return
			}
		}
		upstream, cancel := ctx, context.CancelFunc(func() {})
		if c.toTheEnd() {
			upstream, cancel = context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
		}
		defer cancel()
		resp, err := c.send(upstream, target, key)
		if err != nil {
			if ctx.Err() != nil && (!c.billed || neverSent(err)) {
				c.finish(gateway.Usage{}, 499, "client closed request")
				return
			}
			lastStatus, lastCode, lastMsg = http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable"
			c.g.cfg.Logger.Printf("official %s: magpie unreachable for %s: %v", c.p.RequestID, target, err)
			if c.billed && !neverSent(err) {
				// The provider may be answering, and charging, right now. So the hold isn't given back: the free part stays
				// counted for the month, and credits come back when it expires.
				c.g.cfg.Logger.Printf("official %s: no answer to a paid call; its hold of %d stays", c.p.RequestID, c.held)
				writeError(w, c.endpoint, lastStatus, lastCode, lastMsg)
				return
			}
			continue
		}
		if resp.StatusCode/100 != 2 {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			status, code, msg := Classify(resp.StatusCode, raw)
			c.g.cfg.Logger.Printf("official %s: %s answered %d (%s)", c.p.RequestID, target, resp.StatusCode, code)
			lastStatus, lastCode, lastMsg = status, code, msg
			if retryable(code) && i < len(targets)-1 {
				continue
			}
			if code == gatewayapi.CodeSupplyExhausted && resp.Header.Get("X-Magpie-Resets-At") != "" {
				w.Header().Set("X-Ton618-Resets-At", resp.Header.Get("X-Magpie-Resets-At"))
			}
			break
		}
		c.servedBy = servedBy(resp, target)
		if !c.billed && c.held > 0 {
			// Served by an operator subscription after an API-key attempt: nothing to charge.
			c.release()
		}
		c.stream2client(w, resp)
		return
	}
	if lastStatus == 0 {
		lastStatus, lastCode, lastMsg = http.StatusServiceUnavailable, gatewayapi.CodeOfficialUnavailable, "Official models are temporarily unavailable"
	}
	c.release()
	writeError(w, c.endpoint, lastStatus, lastCode, lastMsg)
	c.finish(gateway.Usage{}, lastStatus, lastCode)
}

// reserve holds credits for the call before anything is sent upstream.
func (c *call) reserve(ctx context.Context, w http.ResponseWriter) bool {
	if c.g.cfg.Ledger == nil {
		writeError(w, c.endpoint, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable, "Billing is unavailable")
		return false
	}
	res, err := c.g.cfg.Ledger.Reserve(ctx, gatewayapi.ReserveRequest{
		WorkspaceID: c.p.WorkspaceID, UserID: c.p.UserID, RequestID: c.p.RequestID, Micros: c.initialHold(),
		MinMicros: c.estimate(min(shortAnswer, c.mostOutput())),
	})
	if err != nil {
		writeError(w, c.endpoint, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable, "Billing is unavailable")
		c.finish(gateway.Usage{}, http.StatusServiceUnavailable, gatewayapi.CodeBillingUnavailable)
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
		c.finish(gateway.Usage{}, status, code)
		return false
	}
	c.held, c.renewed = res.Micros, c.g.cfg.Now()
	c.fitIntoHold(ctx, res.MaxOutputTokens)
	return true
}

// neverSent: the request didn't reach magpie, so nobody can have charged for it.
func neverSent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// toTheEnd: the answer is read to its end also when the caller has gone. The provider charges for what it generates, seen
// or not, and says how much only at the end. Otherwise hanging up early, during hidden reasoning or before a JSON body,
// would be a way around the allowance and the cap. A stream that credits pay in full stops with its caller.
func (c *call) toTheEnd() bool { return c.billed && (c.limit > 0 || !c.stream) }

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
// an answer costs shows only when it is over (unstreamed, or with hidden reasoning), and then it is too late to stop it.
// allowed is the most output tokens that the free allowance gives a call (0 = no such bound).
func (c *call) fitIntoHold(ctx context.Context, allowed int64) {
	most := c.mostOutput()
	if allowed > 0 && allowed < most {
		most, c.limit = allowed, allowed
	} else if c.maxOut <= 0 && c.model.MaxOutput == 0 {
		c.limit = most // the provider would take a limit of its own, and nobody knows it
	}
	want := c.estimate(most)
	if want > c.held {
		res, err := c.g.cfg.Ledger.Extend(ctx, gatewayapi.ExtendRequest{WorkspaceID: c.p.WorkspaceID, RequestID: c.p.RequestID, Micros: want})
		if err == nil {
			c.held = max(c.held, res.Micros)
		}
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

// stream2client copies the upstream response, metering usage and keeping the credit hold ahead
// of the running cost; when the hold can't grow (credits ran out) the stream stops.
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
	var firstByte time.Time
	var outBytes int64
	stopped, complete, gone := false, false, false
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if firstByte.IsZero() {
				firstByte = c.g.cfg.Now()
			}
			_, _ = meter.Write(buf[:n])
			outBytes += int64(n)
			// A JSON body is finished and paid for by now: stopping it would save nothing.
			if c.billed && sse && !c.keepAhead(meter.SoFar(), meter.StreamedTokens()) {
				stopped = true
				c.g.cfg.Logger.Printf("official %s: credits ran out mid-stream; stopping", c.p.RequestID)
				if sse {
					_, _ = w.Write(outOfCreditsEvent(c.endpoint))
					_ = rc.Flush()
				}
				break
			}
			if !gone {
				if _, werr := w.Write(buf[:n]); werr != nil {
					if gone = true; !c.toTheEnd() {
						break
					}
				}
				_ = rc.Flush()
			}
		}
		if err != nil {
			complete = err == io.EOF
			break
		}
	}
	u := meter.Usage()
	if outBytes > 0 && u.UpstreamMicros == 0 && (!complete || u.IsZero()) {
		// Cut off before the usage came: what was streamed counts, or leaving early would make an answer free.
		if u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens == 0 {
			u.InputTokens = c.prompt
		}
		streamed := meter.StreamedTokens()
		if !sse {
			streamed = outBytes / 4
		}
		u.OutputTokens = max(u.OutputTokens, streamed)
	}
	if c.billed {
		c.cover(u)
	}
	status := resp.StatusCode
	code := ""
	if stopped {
		code = gatewayapi.CodeOutOfCredits
	}
	c.ttfb = firstByte
	c.finish(u, status, code)
}

// keepAhead grows the hold so it stays ExtendStep ahead of the cost so far. It reports false
// when the credits can't cover what was already used.
func (c *call) keepAhead(u gateway.Usage, streamed int64) bool {
	if u.UpstreamMicros > 0 {
		return true // the answer is complete
	}
	if c.limit > 0 && streamed <= 2*c.limit {
		streamed = min(streamed, c.limit) // the provider stops there; the text is only an estimate
	}
	u.OutputTokens = max(u.OutputTokens, streamed)
	if u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens == 0 {
		u.InputTokens = c.prompt
	}
	cost := gateway.CostMicros(u, gateway.CatalogPrice(c.model, u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens))
	want := cost + c.g.cfg.ExtendStep
	if cost <= c.held {
		if c.g.cfg.Now().Sub(c.renewed) < 10*time.Minute {
			return true
		}
		want = c.held // only so that the hold doesn't expire under a long stream
	}
	res, err := c.g.cfg.Ledger.Extend(context.WithoutCancel(context.Background()), gatewayapi.ExtendRequest{
		WorkspaceID: c.p.WorkspaceID, RequestID: c.p.RequestID, Micros: want,
	})
	if err != nil {
		return true // billing blip: settlement still caps at the hold
	}
	c.held, c.renewed = res.Micros, c.g.cfg.Now()
	return res.Micros >= cost
}

// cover grows the hold to what the finished call really cost, for a provider that went beyond its limit.
func (c *call) cover(u gateway.Usage) {
	cost := u.UpstreamMicros
	if cost == 0 {
		cost = gateway.CostMicros(u, gateway.CatalogPrice(c.model, u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens))
	}
	if cost <= c.held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if res, err := c.g.cfg.Ledger.Extend(ctx, gatewayapi.ExtendRequest{WorkspaceID: c.p.WorkspaceID, RequestID: c.p.RequestID, Micros: cost}); err == nil {
		c.held = max(c.held, res.Micros)
	}
}

func (c *call) release() {
	if c.held == 0 || c.g.cfg.Ledger == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = c.g.cfg.Ledger.Report(ctx, gatewayapi.UsageReport{
		Kind: gatewayapi.UsageRelease, WorkspaceID: c.p.WorkspaceID, UserID: c.p.UserID, RequestID: c.p.RequestID,
		Tier: c.p.Tier, ModelKey: c.model.ID, Endpoint: "/v1" + c.endpoint,
	})
	c.held = 0
}

// finish reports the call: a settlement (billed), an estimate (operator subscription) or a
// release (no usage), plus the audit fields. Every report names the user.
func (c *call) finish(u gateway.Usage, status int, code string) {
	if c.g.cfg.Ledger == nil {
		return
	}
	list := gateway.CostMicros(u, gateway.CatalogPrice(c.model, u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens))
	kind := gatewayapi.UsageBilled
	switch {
	case u.IsZero():
		kind = gatewayapi.UsageRelease
	case !c.billed:
		kind = gatewayapi.UsageEstimate
	}
	if kind == gatewayapi.UsageRelease && c.held == 0 && status < 400 {
		return
	}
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
		rep.UpstreamMicros = u.UpstreamMicros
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
	// The hold expires on its own (billing.HoldTTL); the request log keeps the usage.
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

func outOfCreditsEvent(endpoint string) []byte {
	if endpoint == "/messages" {
		return []byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"out_of_credits\",\"message\":\"Out of credits\"}}\n\n")
	}
	return []byte("data: {\"error\":{\"code\":\"out_of_credits\",\"type\":\"out_of_credits\",\"message\":\"Out of credits\"}}\n\n")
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
