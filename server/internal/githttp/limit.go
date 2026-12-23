package githttp

import (
	"net/http"
	"regexp"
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
