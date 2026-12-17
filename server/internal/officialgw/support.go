package officialgw

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Classify maps a magpie / provider error response to the gateway's error codes. The message
// returned is ours, never the upstream's (which can name accounts or keys).
func Classify(status int, body []byte) (int, string, string) {
	var env struct {
		Type  string `json:"type"`
		Error struct {
			Type    string `json:"type"`
			Code    any    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	typ := strings.ToLower(env.Error.Type)
	code := strings.ToLower(fmt.Sprint(env.Error.Code))
	msg := strings.ToLower(env.Error.Message)
	switch {
	case typ == "usage_limit_reached" || code == "usage_limit_reached" || strings.Contains(msg, "usage limit reached"):
		return http.StatusTooManyRequests, gatewayapi.CodeSupplyExhausted, "Official models are temporarily unavailable"
	case typ == "context_length_exceeded" || code == "context_length_exceeded" || strings.Contains(msg, "context length") ||
		strings.Contains(msg, "context window") || strings.Contains(msg, "prompt is too long"):
		return http.StatusBadRequest, gatewayapi.CodeContextLength, "The conversation is longer than the model's context window"
	case status == http.StatusNotFound || strings.Contains(msg, "knows no model"):
		return http.StatusNotFound, gatewayapi.CodeModelNotAvailable, "This model is not available on Official"
	case typ == "permission_error" && strings.Contains(msg, "gateway key"):
		// magpie refused the tier's key for this model: supply not configured for the caller.
		return http.StatusNotFound, gatewayapi.CodeModelNotAvailable, "This model is not available on Official"
	case status == http.StatusTooManyRequests || typ == "rate_limit_error" || typ == "overloaded_error" || status == 529:
		return http.StatusTooManyRequests, gatewayapi.CodeUpstreamBusy, "The model is busy; try again shortly"
	case status == http.StatusUnauthorized || status == http.StatusForbidden || typ == "authentication_error":
		return http.StatusBadGateway, gatewayapi.CodeUpstreamAuth, "Official models are temporarily unavailable"
	case status == http.StatusBadRequest:
		m := env.Error.Message
		if m == "" {
			m = "The model rejected the request"
		}
		return http.StatusBadRequest, gatewayapi.CodeInvalidRequest, m
	case status >= 500:
		return http.StatusBadGateway, gatewayapi.CodeUpstreamError, "The model request failed; try again"
	}
	return http.StatusBadGateway, gatewayapi.CodeUpstreamError, "The model request failed; try again"
}

// retryable: worth trying the next operator target for the same model.
func retryable(code string) bool {
	switch code {
	case gatewayapi.CodeSupplyExhausted, gatewayapi.CodeUpstreamBusy, gatewayapi.CodeUpstreamAuth,
		gatewayapi.CodeOfficialUnavailable, gatewayapi.CodeUpstreamError, gatewayapi.CodeModelNotAvailable:
		return true
	}
	return false
}

// writeError writes a gateway error in the endpoint's own envelope, with the code also in
// X-Galaxia-Error-Code.
func writeError(w http.ResponseWriter, endpoint string, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	gatewayapi.SetHeaderBoth(w.Header(), gatewayapi.ErrorCodeHeader, gatewayapi.LegacyErrorCodeHeader, code)
	w.WriteHeader(status)
	var body any
	if strings.HasSuffix(endpoint, "/messages") {
		body = map[string]any{"type": "error", "error": map[string]any{"type": code, "code": code, "message": msg}}
	} else {
		body = map[string]any{"error": map[string]any{"type": code, "code": code, "message": msg}, "code": code, "message": msg}
	}
	_ = json.NewEncoder(w).Encode(body)
}

// --- per-user rate limit and concurrency ---

type limiter struct {
	now      func() time.Time
	mu       sync.Mutex
	windows  map[string]*window
	inflight map[string]int
}

type window struct {
	minute int64
	count  int
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{now: now, windows: map[string]*window{}, inflight: map[string]int{}}
}

// acquire counts one request for user against rpm and the concurrency cap.
func (l *limiter) acquire(user string, rpm, maxConcurrent int) (release func(), retryAfter int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	minute := now.Unix() / 60
	w := l.windows[user]
	if w == nil || w.minute != minute {
		w = &window{minute: minute}
		l.windows[user] = w
		if len(l.windows) > 10_000 {
			for k, v := range l.windows {
				if v.minute != minute {
					delete(l.windows, k)
				}
			}
		}
	}
	if w.count >= rpm {
		return nil, int((minute+1)*60 - now.Unix()), false
	}
	if l.inflight[user] >= maxConcurrent {
		return nil, 1, false
	}
	w.count++
	l.inflight[user]++
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.inflight[user]--
			if l.inflight[user] <= 0 {
				delete(l.inflight, user)
			}
			l.mu.Unlock()
		})
	}, 0, true
}

// --- replay protection ---

type replayCache struct {
	now  func() time.Time
	mu   sync.Mutex
	seen map[string]time.Time
}

func newReplayCache(now func() time.Time) *replayCache {
	return &replayCache{now: now, seen: map[string]time.Time{}}
}

// add records a request id until it expires; false if it was seen already.
func (c *replayCache) add(id string, until time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.seen) > 50_000 {
		for k, t := range c.seen {
			if now.After(t) {
				delete(c.seen, k)
			}
		}
	}
	if t, ok := c.seen[id]; ok && now.Before(t) {
		return false
	}
	c.seen[id] = until
	return true
}

// --- health and status ---

func (g *Gateway) serveHealth(w http.ResponseWriter, r *http.Request) {
	st := g.status.get(r.Context())
	code := http.StatusOK
	if !st.OK {
		code = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": st.OK, "reason": st.Reason})
}

func (g *Gateway) serveStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(g.status.get(r.Context()))
}

type statusCache struct {
	g  *Gateway
	mu sync.Mutex
	at time.Time
	st gatewayapi.Status
}

func newStatusCache(g *Gateway) *statusCache { return &statusCache{g: g} }

func (s *statusCache) invalidate() {
	s.mu.Lock()
	s.at = time.Time{}
	s.mu.Unlock()
}

// get reports which catalog models each tier can run: a route target whose magpie model the
// tier's key lists in /v1/models. Cached 15 s.
func (s *statusCache) get(ctx context.Context) gatewayapi.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && s.g.cfg.Now().Sub(s.at) < 15*time.Second {
		return s.st
	}
	s.st = s.g.computeStatus(ctx)
	s.at = s.g.cfg.Now()
	return s.st
}

func (g *Gateway) computeStatus(ctx context.Context) gatewayapi.Status {
	routes, keys := g.snapshot()
	st := gatewayapi.Status{Makers: map[string]gatewayapi.Makers{}, Models: map[gatewayapi.Tier][]string{}}
	if routes == nil || g.cfg.MagpieURL == "" {
		st.Reason = "not configured"
		return st
	}
	tiers := []gatewayapi.Tier{gatewayapi.TierShared, gatewayapi.TierTeam, gatewayapi.TierOwner}
	reachable := false
	for _, tier := range tiers {
		key := keys.forTier(tier)
		if key == "" {
			continue
		}
		listed, err := g.magpieModels(ctx, key)
		if err != nil {
			continue
		}
		reachable = true
		ids := []string{}
		for _, id := range routes.ModelIDs(tier) {
			for _, t := range routes.Targets(id, tier) {
				if listed[t] {
					ids = append(ids, id)
					break
				}
			}
		}
		st.Models[tier] = ids
		for _, id := range ids {
			m, _ := provider.LookupOfficialModel(id)
			mk := st.Makers[m.Maker]
			switch tier {
			case gatewayapi.TierShared:
				mk.Shared = true
			case gatewayapi.TierTeam:
				mk.Team = true
			case gatewayapi.TierOwner:
				mk.Owner = true
			}
			st.Makers[m.Maker] = mk
		}
	}
	st.OK = reachable
	if !reachable {
		st.Reason = "unreachable"
	}
	return st
}

// magpieModels lists the model ids a magpie key may use.
func (g *Gateway) magpieModels(ctx context.Context, key string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.cfg.MagpieURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := g.cfg.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("magpie /v1/models: %d", resp.StatusCode)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(list.Data))
	for _, m := range list.Data {
		out[m.ID] = true
	}
	return out, nil
}
