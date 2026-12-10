package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/SnowingFox/ton618/server/internal/kv"
)

// RateLimiter enforces per-API-key requests-per-minute in fixed one-minute windows on a kv
// store, so limits hold across server instances when kv is Redis. Shared by the /api
// middleware and the model gateway (one budget per key).
type RateLimiter struct {
	kv  kv.Store
	now func() time.Time
}

// NewRateLimiter returns a limiter on store (nil store = no limiting).
func NewRateLimiter(store kv.Store) *RateLimiter {
	return &RateLimiter{kv: store, now: func() time.Time { return time.Now().UTC() }}
}

// SetClock overrides the clock (tests).
func (l *RateLimiter) SetClock(now func() time.Time) {
	if l != nil && now != nil {
		l.now = now
	}
}

// Allow counts one request for p and reports whether it is within p's limit. Only API-key
// principals are limited; retryAfter is the seconds until the current window resets. A kv
// failure fails open (the limiter must never take the API down).
func (l *RateLimiter) Allow(ctx context.Context, p Principal) (ok bool, retryAfter int) {
	if l == nil || l.kv == nil || p.Kind != PrincipalUser || p.APIKeyID == "" {
		return true, 0
	}
	rpm := p.RateLimitRPM
	if rpm <= 0 {
		rpm = DefaultAPIRateLimitRPM
	}
	now := l.now()
	window := now.Unix() / 60
	n, err := l.kv.Incr(ctx, "ratelimit:apikey:"+p.APIKeyID+":"+strconv.FormatInt(window, 10), 2*time.Minute)
	if err != nil {
		return true, 0
	}
	if n <= int64(rpm) {
		return true, 0
	}
	retryAfter = int((window+1)*60 - now.Unix())
	if retryAfter < 1 {
		retryAfter = 1
	}
	return false, retryAfter
}

// WriteRateLimited writes the 429 response (Capy style): Retry-After plus a tagged JSON body
// that also carries the usual {code,error,message} fields.
func WriteRateLimited(w http.ResponseWriter, retryAfter int) {
	msg := "Rate limit exceeded for this API key; retry in " + strconv.Itoa(retryAfter) + "s"
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"_tag":              "ton618/RateLimited",
		"retryAfterSeconds": retryAfter,
		"code":              "rate_limited",
		"error":             msg,
		"message":           msg,
	})
}
