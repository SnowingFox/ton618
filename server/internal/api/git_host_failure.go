package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// What a request answers when a Git host refused it or didn't answer (TON-632). Never with a 502 or 504: Cloudflare replaces
// those with a page of its own, and then nobody learns why. No client takes 424 or 429 for a missing sign-in, and none asks
// again by itself.

// limitWithoutEnd is the Retry-After of a limit whose end the host doesn't tell: GitHub asks for at least a minute.
const limitWithoutEnd = time.Minute

// hostLimit reads a request limit out of err: when it ends (zero: not known), and whether an account of their own helps the person.
func hostLimit(err error) (until time.Time, connect, limited bool) {
	var github *githubapp.APIError
	var other *githost.APIError
	switch {
	case errors.As(err, &github):
		return github.Until, github.Nobody, github.Limited
	case errors.As(err, &other):
		return other.Until, false, other.StatusCode == http.StatusTooManyRequests
	}
	return time.Time{}, false, false
}

// limitMessage says until when a host takes no requests, and what helps. The time is in UTC, because nobody knows here where the
// reader is, and in minutes from now.
func limitMessage(host string, err error, now time.Time) string {
	until, connect, _ := hostLimit(err)
	end := ""
	if until.After(now) {
		minutes := int(math.Ceil(until.Sub(now).Minutes()))
		in := fmt.Sprintf("in %d minutes", minutes)
		if minutes == 1 {
			in = "in a minute"
		}
		end = fmt.Sprintf("until %s UTC (%s)", until.Add(time.Minute-1).UTC().Format("15:04"), in)
	}
	switch {
	case connect && end != "":
		return host + "'s limit for people without a connected account is used up " + end + ". Connect GitHub: Settings → Integrations → GitHub"
	case connect:
		return host + "'s limit for people without a connected account is used up. Try again in a few minutes, or connect GitHub: Settings → Integrations → GitHub"
	case end != "":
		return host + " takes no more requests " + end + ". Try again then"
	}
	return host + " is limiting requests right now. Try again in a few minutes"
}

// writeGitHostFailure answers a request that failed with err at a Git host: 429 for a limit, with when it ends, else 424.
func writeGitHostFailure(w http.ResponseWriter, code, message string, err error) {
	until, _, limited := hostLimit(err)
	if !limited {
		writeError(w, http.StatusFailedDependency, code, message)
		return
	}
	seconds := setRetryAfter(w, until)
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"code": code, "error": message, "message": message, "retryAfterSeconds": seconds})
}

// setRetryAfter says when a limit ends, and returns it in seconds.
func setRetryAfter(w http.ResponseWriter, until time.Time) int {
	wait := limitWithoutEnd
	if left := time.Until(until); left > 0 {
		wait = left
	}
	seconds := int(math.Ceil(wait.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	return seconds
}
