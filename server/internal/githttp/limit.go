package githttp

import (
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var limitTextRe = regexp.MustCompile(`(?i)rate limit|abuse detection|too many requests|has been spammed`)

// Limited reports whether an answer is a request limit. GitHub also sends it as a 403 or 422, and
// then its headers or its text say so.
func Limited(status int, h http.Header, text string) bool {
	switch status {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden, http.StatusUnprocessableEntity:
		return h.Get("Retry-After") != "" || h.Get("X-RateLimit-Remaining") == "0" || limitTextRe.MatchString(text)
	}
	return false
}

// LimitedUntil is when a host that answered with a request limit takes requests again, as far as it says so (zero: it doesn't).
func LimitedUntil(h http.Header, now time.Time) time.Time {
	var at time.Time
	if after := h.Get("Retry-After"); after != "" {
		if n, err := strconv.Atoi(after); err == nil {
			at = now.Add(time.Duration(n) * time.Second)
		} else if t, err := http.ParseTime(after); err == nil {
			at = t
		}
	} else if n, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil && h.Get("X-RateLimit-Remaining") == "0" {
		at = time.Unix(n, 0)
	}
	if !at.After(now) || at.After(now.Add(24*time.Hour)) {
		return time.Time{}
	}
	return at
}
