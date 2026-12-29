// Package quotareset reads from a provider's error text when its limit resets.
package quotareset

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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
	reMonthDateTime = regexp.MustCompile(`(?i)\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)[a-z]*\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?(?:\s+at|\s*,)?\s+(\d{1,2}(?::\d{2}(?::\d{2})?)?\s*(?:am|pm)?)(?:\s*\(?([A-Za-z_/+0-9-]+)\)?)?`)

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

// resolveZone also says whether the zone is beyond doubt.
func resolveZone(raw string) (*time.Location, bool) {
	z := strings.Trim(strings.TrimSpace(raw), "().,")
	if z == "" {
		return time.UTC, false
	}
	// Letters alone can mean several zones (CST: Chicago or Shanghai), and "Local" is this server's own.
	name := strings.ToUpper(z)
	certain := strings.Contains(z, "/") || name == "UTC" || name == "GMT" || name == "Z"
	if loc, err := time.LoadLocation(z); err == nil {
		return loc, certain
	}
	if off, ok := tzAbbrOffsets[name]; ok {
		return time.FixedZone(name, off), certain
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

// Time is the instant that provider error text names (`reset after ...`, `available again at ...`,
// `resets at ...`, `retry after ...`). A clock time without a zone counts as UTC, so it can be hours
// off: good enough to choose when to try again, not to tell a person (Certain).
func Time(text string, now time.Time) (time.Time, bool) {
	text, now = strings.TrimSpace(text), now.UTC()
	if after := durations(text); len(after) > 0 {
		return now.Add(after[0]), true
	}
	for _, m := range reAbsoluteCue.FindAllStringSubmatch(text, -1) {
		if t, _, ok := parseAbsoluteTime(strings.TrimSpace(m[1]), now); ok {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// maxAhead: no provider has a longer window than a month, so a later time is misread.
const maxAhead = 32 * 24 * time.Hour

// Certain is Time for a person to read: only a duration, or a time with its zone (Codex prints the
// local time of its computer without one). A gateway can add its own, capped wait to the provider's
// time, and before the later of the two nothing works, so the later one counts.
func Certain(text string, now time.Time) (time.Time, bool) {
	text, now = strings.TrimSpace(text), now.UTC()
	var latest time.Time
	for _, d := range durations(text) {
		if t := now.Add(d); t.After(latest) {
			latest = t
		}
	}
	for _, m := range reAbsoluteCue.FindAllStringSubmatch(text, -1) {
		if t, zoned, ok := parseAbsoluteTime(strings.TrimSpace(m[1]), now); ok && zoned && t.After(latest) {
			latest = t.UTC()
		}
	}
	return latest, latest.After(now) && latest.Before(now.Add(maxAhead))
}

// durations are the waits text names, in order ("reset after 1.5 hours", "Retry-After: 120").
func durations(text string) []time.Duration {
	var out []time.Duration
	for _, m := range reRelativeCuePrefix.FindAllStringSubmatchIndex(text, -1) {
		cue, frag := strings.TrimSpace(text[m[2]:m[3]]), text[m[1]:]
		if cut := strings.IndexAny(frag, ";\n"); cut >= 0 {
			frag = frag[:cut]
		}
		if d, ok := parseHumanDuration(frag, reRetryAfterHeaderCue.MatchString(cue)); ok && d > 0 {
			out = append(out, d)
		}
	}
	return out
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

// parseAbsoluteTime also says whether the text named the time zone.
func parseAbsoluteTime(frag string, now time.Time) (at time.Time, zoned, ok bool) {
	// 2a. RFC3339 / ISO-8601 with zone.
	if iso := reRFC3339.FindString(frag); iso != "" {
		cand := strings.Replace(iso, " ", "T", 1)
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04Z07:00", "2006-01-02T15:04:05-0700", "2006-01-02T15:04-0700"} {
			if t, err := time.Parse(layout, cand); err == nil {
				return t.UTC(), true, true
			}
		}
	}
	// 2b. YYYY-MM-DD HH:MM[:SS] [TZ]
	if m := reDateTime.FindStringSubmatch(frag); m != nil {
		loc, zoned := resolveZone(m[3])
		layout := "2006-01-02 15:04"
		if strings.Count(m[2], ":") == 2 {
			layout = "2006-01-02 15:04:05"
		}
		if t, err := time.ParseInLocation(layout, m[1]+" "+m[2], loc); err == nil {
			return t.UTC(), zoned, true
		}
	}
	// 2c. Month Day [Year] Time [TZ]
	if m := reMonthDateTime.FindStringSubmatch(frag); m != nil {
		loc, zoned := resolveZone(m[5])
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
					return next, zoned, true
				}
			}
			return t, zoned, true
		}
	}
	// 2d. Time of day: "3pm (UTC)", "14:30 UTC", "2:30 PM", "22:00 (Asia/Shanghai)"
	if m := reTimeOfDay.FindStringSubmatch(frag); m != nil {
		// Require either a colon ("14:30") OR an AM/PM suffix ("3pm") so we never match bare numbers.
		if m[2] == "" && m[4] == "" {
			return time.Time{}, false, false
		}
		hour, err := strconv.Atoi(m[1])
		if err != nil {
			return time.Time{}, false, false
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
			return time.Time{}, false, false
		}
		loc, zoned := resolveZone(m[5])
		nowInLoc := now.In(loc)
		cand := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), hour, min, sec, 0, loc)
		if !cand.After(nowInLoc) {
			// If it passed only moments ago (<= 10m), treat as just reset; otherwise roll to tomorrow.
			if nowInLoc.Sub(cand) > 10*time.Minute {
				cand = cand.AddDate(0, 0, 1)
			}
		}
		return cand.UTC(), zoned, true
	}
	return time.Time{}, false, false
}

func titleMonth(s string) string {
	if len(s) < 3 {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:3])
}
