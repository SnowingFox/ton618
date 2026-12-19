package automations

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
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

var (
	// Relative duration cue prefixes: match ONLY the cue so multiple cues on one line are all
	// inspected and decimal points / commas inside durations ("1.5 hours", "1 hour, 30 minutes")
	// are never truncated.
	reRelativeCuePrefix = regexp.MustCompile(`(?i)\b(resets?\s+(?:after|in)|try\s+again\s+(?:after|in)|available\s+again\s+in|retry(?:\s*-\s*|\s+)(?:after|in)\s*[:=]?)`)

	// Only HTTP `Retry-After:` / `Retry-After=` headers allow bare unitless integer seconds (RFC 9110).
	reRetryAfterHeaderCue = regexp.MustCompile(`(?i)^retry\s*-\s*after\s*[:=]$`)
	reRetryAfterSeconds   = regexp.MustCompile(`^\s*(\d+)(?:\s*$|\s*[,;)\]]|\.(?:\s|$))`)

	// Contiguous duration tokens: first token allows only leading whitespace; subsequent tokens
	// allow optional commas, spaces, and/or "and" connectors (e.g. "1 day, 2 hours, and 30 minutes").
	reDurationFirst = regexp.MustCompile(`(?i)^\s*(\d+(?:\.\d+)?)\s*(days?|hours?|hrs?|hr|minutes?|mins?|min|seconds?|secs?|sec|d|h|m|s)`)
	reDurationNext  = regexp.MustCompile(`(?i)^(?:\s*,\s*(?:and\s+)?|\s+and\s+|\s*)(\d+(?:\.\d+)?)\s*(days?|hours?|hrs?|hr|minutes?|mins?|min|seconds?|secs?|sec|d|h|m|s)`)

	// Absolute timestamps: "available again at ...", "resets at ...", "resets 3pm (UTC)",
	// "try again at ...", "reset at ..."
	reAbsoluteCue = regexp.MustCompile(`(?i)(?:available\s+again(?:\s+(?:at|on))?|resets?(?:\s+(?:at|on))?|try\s+again(?:\s+(?:at|on))?|retry\s+at)\s+([^\n;!]+)`)

	// RFC3339 anywhere inside the matched cue fragment.
	reRFC3339 = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})`)

	// SQL-style date+time with optional TZ: "2026-12-19 14:30:00 UTC" or "2026-12-19 14:30"
	reDateTime = regexp.MustCompile(`(?i)(\d{4}-\d{2}-\d{2})\s+(\d{1,2}:\d{2}(?::\d{2})?)(?:\s*\(?([A-Za-z_/+0-9-]+)\)?)?`)

	// Month Day [Year] Time [TZ]: "Dec 19, 2026 3:00 PM UTC", "Dec 19 at 14:30 (UTC)"
	reMonthDateTime = regexp.MustCompile(`(?i)\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+(\d{1,2})(?:,?\s+(\d{4}))?(?:\s+at|\s*,)?\s+(\d{1,2}(?::\d{2}(?::\d{2})?)?\s*(?:am|pm)?)(?:\s*\(?([A-Za-z_/+0-9-]+)\)?)?`)

	// Time of day with optional AM/PM and optional timezone: "3pm (UTC)", "14:30 UTC", "2:30 PM PST", "22:00 (Asia/Shanghai)"
	reTimeOfDay = regexp.MustCompile(`(?i)\b(\d{1,2})(?::(\d{2})(?::(\d{2}))?)?\s*(am|pm)?(?:\s*\(?([A-Za-z][A-Za-z0-9_/+:-]{1,32})\)?)?`)
)

// Common timezone abbreviations mapped to fixed offsets (seconds east of UTC) when time.LoadLocation
// doesn't recognize them on minimal tzdata systems.
var tzAbbrOffsets = map[string]int{
	"UTC":  0,
	"GMT":  0,
	"Z":    0,
	"PST":  -8 * 3600,
	"PDT":  -7 * 3600,
	"MST":  -7 * 3600,
	"MDT":  -6 * 3600,
	"CST":  -6 * 3600,
	"CDT":  -5 * 3600,
	"EST":  -5 * 3600,
	"EDT":  -4 * 3600,
	"BST":  1 * 3600,
	"CET":  1 * 3600,
	"CEST": 2 * 3600,
	"IST":  5*3600 + 1800,
	"SGT":  8 * 3600,
	"HKT":  8 * 3600,
	"JST":  9 * 3600,
	"KST":  9 * 3600,
}

func resolveZone(raw string) (*time.Location, bool) {
	z := strings.Trim(strings.TrimSpace(raw), "().,")
	if z == "" {
		return time.UTC, false
	}
	if loc, err := time.LoadLocation(z); err == nil {
		return loc, true
	}
	if off, ok := tzAbbrOffsets[strings.ToUpper(z)]; ok {
		return time.FixedZone(strings.ToUpper(z), off), true
	}
	// Numeric offset like +08:00, -0500, UTC+8, GMT+08:00, UTC-5
	trimmed := strings.ToUpper(z)
	if strings.HasPrefix(trimmed, "UTC") || strings.HasPrefix(trimmed, "GMT") {
		trimmed = trimmed[3:]
	}
	if len(trimmed) >= 2 && (trimmed[0] == '+' || trimmed[0] == '-') {
		sign := 1
		if trimmed[0] == '-' {
			sign = -1
		}
		rest := trimmed[1:]
		hStr, mStr, hasColon := strings.Cut(rest, ":")
		if !hasColon && len(rest) == 4 {
			hStr, mStr = rest[:2], rest[2:]
		}
		if h, err1 := strconv.Atoi(hStr); err1 == nil && h >= 0 && h <= 14 {
			m := 0
			if mStr != "" {
				if mv, err2 := strconv.Atoi(mStr); err2 == nil && mv >= 0 && mv < 60 {
					m = mv
				} else {
					return time.UTC, false
				}
			}
			return time.FixedZone(z, sign*(h*3600+m*60)), true
		}
	}
	return time.UTC, false
}

// ParseQuotaResetTime extracts the quota reset instant from provider error text (`reset after ...`,
// `available again at ...`, `resets at ...`, `retry after ...`). Returns ok=false if no reset
// timing was found.
func ParseQuotaResetTime(reason string, now time.Time) (time.Time, bool) {
	text := strings.TrimSpace(reason)
	if text == "" {
		return time.Time{}, false
	}
	now = now.UTC()

	// 1. Relative durations ("reset after 1.5 hours", "reset after 1 hour, 30 minutes", "Retry-After: 120").
	if matches := reRelativeCuePrefix.FindAllStringSubmatchIndex(text, -1); len(matches) > 0 {
		for _, m := range matches {
			cue := strings.TrimSpace(text[m[2]:m[3]])
			frag := text[m[1]:]
			if cut := strings.IndexAny(frag, ";\n"); cut >= 0 {
				frag = frag[:cut]
			}
			allowBareSeconds := reRetryAfterHeaderCue.MatchString(cue)
			if d, ok := parseHumanDuration(frag, allowBareSeconds); ok && d > 0 {
				return now.Add(d), true
			}
		}
	}

	// 2. Absolute timestamps ("available again at 2026-12-19T14:30:00Z", "resets at 3pm (UTC)").
	if matches := reAbsoluteCue.FindAllStringSubmatch(text, -1); len(matches) > 0 {
		for _, m := range matches {
			frag := strings.TrimSpace(m[1])
			if t, ok := parseAbsoluteTime(frag, now); ok {
				return t.UTC(), true
			}
		}
	}

	return time.Time{}, false
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func parseHumanDuration(frag string, allowBareSeconds bool) (time.Duration, bool) {
	// Consume ONLY contiguous duration tokens with strictly decreasing unit rank (d > h > m > s)
	// from the start of the fragment so trailing prose like "(24h cap reached)" or ", 24h cap"
	// never inflates the parsed retry delay.
	var total time.Duration
	rest := frag
	prevRank := 5
	first := true
	for len(rest) > 0 {
		re := reDurationNext
		if first {
			re = reDurationFirst
		}
		idx := re.FindStringSubmatchIndex(rest)
		if idx == nil {
			break
		}
		end := idx[1]
		// Reject unit prefixes inside longer words (e.g. "2 months" matching "m", "5 ms").
		if end < len(rest) && isASCIILetter(rest[end]) {
			break
		}
		val, err := strconv.ParseFloat(rest[idx[2]:idx[3]], 64)
		if err != nil || val < 0 {
			break
		}
		unit := strings.ToLower(rest[idx[4]:idx[5]])
		var rank int
		var mult time.Duration
		switch {
		case strings.HasPrefix(unit, "d"):
			rank, mult = 4, 24*time.Hour
		case strings.HasPrefix(unit, "h"):
			rank, mult = 3, time.Hour
		case strings.HasPrefix(unit, "m"):
			rank, mult = 2, time.Minute
		case strings.HasPrefix(unit, "s"):
			rank, mult = 1, time.Second
		}
		if rank == 0 || rank >= prevRank {
			break
		}
		prevRank = rank
		first = false
		total += time.Duration(val * float64(mult))
		rest = rest[end:]
	}
	if total > 0 {
		return total, true
	}
	// Bare unitless integers are ONLY interpreted as seconds for HTTP Retry-After headers.
	if allowBareSeconds {
		if bm := reRetryAfterSeconds.FindStringSubmatch(frag); bm != nil {
			if secs, err := strconv.Atoi(bm[1]); err == nil && secs > 0 {
				return time.Duration(secs) * time.Second, true
			}
		}
	}
	return 0, false
}

func parseAbsoluteTime(frag string, now time.Time) (time.Time, bool) {
	// 2a. RFC3339 / ISO-8601 with zone.
	if iso := reRFC3339.FindString(frag); iso != "" {
		cand := strings.Replace(iso, " ", "T", 1)
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05-0700", "2006-01-02T15:04-0700"} {
			if t, err := time.Parse(layout, cand); err == nil {
				return t.UTC(), true
			}
		}
	}
	// 2b. YYYY-MM-DD HH:MM[:SS] [TZ]
	if m := reDateTime.FindStringSubmatch(frag); m != nil {
		loc, _ := resolveZone(m[3])
		layout := "2006-01-02 15:04"
		if strings.Count(m[2], ":") == 2 {
			layout = "2006-01-02 15:04:05"
		}
		if t, err := time.ParseInLocation(layout, m[1]+" "+m[2], loc); err == nil {
			return t.UTC(), true
		}
	}
	// 2c. Month Day [Year] Time [TZ]
	if m := reMonthDateTime.FindStringSubmatch(frag); m != nil {
		loc, _ := resolveZone(m[5])
		year := now.In(loc).Year()
		explicitYear := m[3] != ""
		if explicitYear {
			if y, err := strconv.Atoi(m[3]); err == nil {
				year = y
			}
		}
		timeStr := strings.ToUpper(strings.Join(strings.Fields(m[4]), " "))
		parseForYear := func(yr int) (time.Time, bool) {
			dateHead := fmt.Sprintf("%s %s %d ", titleMonth(m[1]), m[2], yr)
			for _, layout := range []string{
				"Jan 2 2006 3:04:05 PM", "Jan 2 2006 3:04 PM", "Jan 2 2006 3 PM",
				"Jan 2 2006 3:04:05PM", "Jan 2 2006 3:04PM", "Jan 2 2006 3PM",
				"Jan 2 2006 15:04:05", "Jan 2 2006 15:04",
			} {
				if t, err := time.ParseInLocation(layout, dateHead+timeStr, loc); err == nil {
					return t.UTC(), true
				}
			}
			return time.Time{}, false
		}
		if t, ok := parseForYear(year); ok {
			// Roll yearless dates (e.g. "Jan 1 at 3am" parsed on Dec 31) forward to the next year.
			if !explicitYear && now.Sub(t) > 10*time.Minute {
				if next, ok2 := parseForYear(year + 1); ok2 {
					return next, true
				}
			}
			return t, true
		}
	}
	// 2d. Time of day: "3pm (UTC)", "14:30 UTC", "2:30 PM", "22:00 (Asia/Shanghai)"
	if m := reTimeOfDay.FindStringSubmatch(frag); m != nil {
		// Require either a colon ("14:30") OR an AM/PM suffix ("3pm") so we never match bare numbers.
		if m[2] == "" && m[4] == "" {
			return time.Time{}, false
		}
		hour, err := strconv.Atoi(m[1])
		if err != nil {
			return time.Time{}, false
		}
		min, sec := 0, 0
		if m[2] != "" {
			min, _ = strconv.Atoi(m[2])
		}
		if m[3] != "" {
			sec, _ = strconv.Atoi(m[3])
		}
		ampm := strings.ToLower(m[4])
		if ampm == "pm" && hour >= 1 && hour <= 11 {
			hour += 12
		} else if ampm == "am" && hour == 12 {
			hour = 0
		}
		if hour < 0 || hour > 23 || min < 0 || min > 59 || sec < 0 || sec > 59 {
			return time.Time{}, false
		}
		loc, _ := resolveZone(m[5])
		nowInLoc := now.In(loc)
		cand := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), hour, min, sec, 0, loc)
		if !cand.After(nowInLoc) {
			// If it passed only moments ago (<= 10m), treat as just reset; otherwise roll to tomorrow.
			if nowInLoc.Sub(cand) > 10*time.Minute {
				cand = cand.AddDate(0, 0, 1)
			}
		}
		return cand.UTC(), true
	}
	return time.Time{}, false
}

func titleMonth(s string) string {
	if len(s) < 3 {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:3])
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
