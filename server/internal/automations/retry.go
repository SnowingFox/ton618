package automations

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/quotareset"
)

// MaxQuotaRetries caps how many automatic retries a single scheduled automation failure gets
// after hitting a quota/429 limit (1 initial run + up to 3 retries).
const MaxQuotaRetries = 3

// QuotaRetryBuffer is added after a parsed reset timestamp/duration so the retry does not race
// the provider's quota window boundary.
const QuotaRetryBuffer = 30 * time.Second

// MaxQuotaRetryDelay bounds inferred/fallback automatic retry delays when no explicit reset time
// was provided by the upstream error.
const MaxQuotaRetryDelay = 24 * time.Hour

// MaxExplicitQuotaRetryDelay bounds automatic retries when a provider reports an explicit reset
// timestamp or duration (e.g. a 7-day weekly quota window), so we wait for the actual reset
// instead of exhausting retries early while still capping absurd dates.
const MaxExplicitQuotaRetryDelay = 14 * 24 * time.Hour

// MinQuotaRetryDelay prevents tight retry loops if a provider reports 0s or a timestamp just past.
const MinQuotaRetryDelay = 30 * time.Second

// IsQuotaOrRateLimitError reports whether a failed turn / delivery error is a transient provider
// quota or 429 rate limit that should be retried automatically after reset.
func IsQuotaOrRateLimitError(errorCode, reason string) bool {
	code := strings.ToLower(strings.TrimSpace(errorCode))
	low := strings.ToLower(strings.TrimSpace(reason))
	// Never treat ton618's own crew concurrency cap or OS disk quota as an LLM quota error.
	if strings.Contains(low, "crew_limit") || strings.Contains(low, "maxconcurrentcrew") || strings.Contains(low, "disk quota") {
		return false
	}
	switch code {
	case "rate_limited", "rate_limit", "rate_limit_error", "quota_exceeded",
		"insufficient_quota", "usage_limit_reached", "supply_exhausted",
		"upstream_busy", "too_many_requests", "overloaded", "overloaded_error":
		return true
	}
	if low == "" {
		return false
	}
	for _, needle := range []string{
		"429",
		"too many requests",
		"rate limit",
		"rate_limit",
		"quota",
		"usage limit",
		"usage_limit",
		"hit your limit",
		"capacity",
		"reset after",
		"resets after",
		"available again at",
		"available again in",
		"supply_exhausted",
		"upstream_busy",
		"overloaded_error",
		"resource_exhausted",
		"resource exhausted",
	} {
		if strings.Contains(low, needle) {
			return true
		}
	}
	return false
}

// ParseQuotaResetTime extracts the quota reset instant from provider error text (`reset after ...`,
// `available again at ...`, `resets at ...`, `retry after ...`). Returns ok=false if no reset
// timing was found.
func ParseQuotaResetTime(reason string, now time.Time) (time.Time, bool) {
	return quotareset.Time(reason, now)
}

// ComputeQuotaRetryAt chooses when to retry a quota/429-failed automation run.
// When the error names an explicit reset time/duration, retries QuotaRetryBuffer after it (clamped
// to [MinQuotaRetryDelay, MaxExplicitQuotaRetryDelay] so multi-day weekly resets wake right after
// reset instead of burning retries early); otherwise backs off exponentially (5m, 15m, 45m),
// bounded by MaxQuotaRetryDelay.
func ComputeQuotaRetryAt(reason string, retryCount int, now time.Time) (retryAt time.Time, parsed bool) {
	now = now.UTC()
	if t, ok := ParseQuotaResetTime(reason, now); ok {
		delay := t.Sub(now) + QuotaRetryBuffer
		if delay < MinQuotaRetryDelay {
			delay = MinQuotaRetryDelay
		}
		if delay > MaxExplicitQuotaRetryDelay {
			delay = MaxExplicitQuotaRetryDelay
		}
		return now.Add(delay), true
	}
	backoff := []time.Duration{5 * time.Minute, 15 * time.Minute, 45 * time.Minute}
	idx := retryCount
	if idx < 0 {
		idx = 0
	}
	if idx >= len(backoff) {
		idx = len(backoff) - 1
	}
	delay := backoff[idx]
	if delay < MinQuotaRetryDelay {
		delay = MinQuotaRetryDelay
	}
	if delay > MaxQuotaRetryDelay {
		delay = MaxQuotaRetryDelay
	}
	return now.Add(delay), false
}
