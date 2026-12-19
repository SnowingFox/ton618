package automations

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// MinInterval is the shortest gap a schedule may have between two runs.
const MinInterval = 5 * time.Minute

// MaxWakeAhead is how far out an agent may set a wake-up for itself (`galaxia wake`).
const MaxWakeAhead = 7 * 24 * time.Hour

// MinWakeAhead is the shortest wake-up an agent may set.
const MinWakeAhead = time.Minute

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Schedule is a parsed 5-field cron expression in an IANA timezone.
//
// DST: a schedule with a fixed hour ("30 2 * * *", "0 9 * * 1-5", "0 */2 * * *") is evaluated
// on the wall clock: a time that does not exist on a spring-forward day runs right after the
// gap (2:30 → 3:30), and a time that occurs twice on a fall-back day runs once. A schedule
// whose hour is `*` ("*/15 * * * *", "0 * * * *") runs on absolute time, so it keeps its
// interval across both changes.
type Schedule struct {
	Expr     string
	Location *time.Location
	spec     *cron.SpecSchedule // in Location (absolute-time evaluation)
	wall     *cron.SpecSchedule // the same fields in UTC, used as a wall clock
	fixed    bool
}

// ParseSchedule parses expr (5 fields or @hourly/@daily/@weekly/@monthly/@yearly) in tz
// ("" = UTC) and checks the minimum interval.
func ParseSchedule(expr, tz string) (*Schedule, error) {
	expr = strings.Join(strings.Fields(expr), " ")
	if expr == "" {
		return nil, errors.New("a schedule needs a cron expression")
	}
	low := strings.ToLower(expr)
	if strings.HasPrefix(low, "tz=") || strings.HasPrefix(low, "cron_tz=") {
		return nil, errors.New("set the timezone separately, not inside the cron expression")
	}
	if strings.HasPrefix(low, "@every") {
		return nil, errors.New("@every is not supported; use a cron expression like */15 * * * *")
	}
	if !strings.HasPrefix(expr, "@") && len(strings.Fields(expr)) != 5 {
		return nil, fmt.Errorf("cron %q needs 5 fields: minute hour day-of-month month day-of-week", expr)
	}
	loc, err := LoadLocation(tz)
	if err != nil {
		return nil, err
	}
	parsed, err := cronParser.Parse(expr)
	if err != nil {
		return nil, fmt.Errorf("cron %q: %v", expr, err)
	}
	spec, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return nil, fmt.Errorf("cron %q is not supported", expr)
	}
	inLoc := *spec
	inLoc.Location = loc
	inUTC := *spec
	inUTC.Location = time.UTC
	s := &Schedule{
		Expr:     expr,
		Location: loc,
		spec:     &inLoc,
		wall:     &inUTC,
		fixed:    spec.Hour&cronStarBit == 0,
	}
	if gap := s.minGapOverYear(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); gap > 0 && gap < MinInterval {
		return nil, fmt.Errorf("cron %q runs more often than every %d minutes", expr, int(MinInterval/time.Minute))
	}
	if s.Next(time.Now()).IsZero() {
		return nil, fmt.Errorf("cron %q never runs", expr)
	}
	return s, nil
}

// cronStarBit mirrors robfig/cron's starBit: the field was written as `*`.
const cronStarBit = 1 << 63

// LoadLocation loads an IANA zone ("" and "UTC" are UTC). Fixed-offset names are refused so
// schedules follow DST where people live.
func LoadLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" || strings.EqualFold(tz, "utc") {
		return time.UTC, nil
	}
	if strings.EqualFold(tz, "local") {
		return nil, errors.New(`timezone "Local" is ambiguous on a server; use an IANA name like Asia/Shanghai`)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q (use an IANA name like Europe/Berlin)", tz)
	}
	return loc, nil
}

// minGapOverYear is the smallest gap between consecutive runs, sampled for two days at the
// first run in each of the 12 months after start and on every weekday, so schedules limited to
// some days or months ("* * 15-31 * *", "* * * 7 *") are caught too. Within a sampled window the
// spacing of a cron is the same every day it runs, so this covers every allowed day.
func (s *Schedule) minGapOverYear(start time.Time) time.Duration {
	var gap time.Duration
	consider := func(d time.Duration) {
		if d > 0 && (gap == 0 || d < gap) {
			gap = d
		}
	}
	cur := start
	for month := 0; month < 13; month++ {
		first := s.Next(cur)
		if first.IsZero() {
			break
		}
		consider(s.minGap(first.Add(-time.Second), 2*24*time.Hour))
		next := time.Date(first.Year(), first.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		if !next.After(cur) {
			break
		}
		cur = next
	}
	return gap
}

// minGap is the smallest gap between consecutive runs within span after start (0 when it runs
// fewer than twice there).
func (s *Schedule) minGap(start time.Time, span time.Duration) time.Duration {
	var gap time.Duration
	prev := s.Next(start)
	end := start.Add(span)
	for i := 0; i < 5000 && !prev.IsZero() && prev.Before(end); i++ {
		next := s.Next(prev)
		if next.IsZero() {
			break
		}
		if d := next.Sub(prev); gap == 0 || d < gap {
			gap = d
		}
		prev = next
	}
	return gap
}

// Next is the first run strictly after after (zero when it never runs again).
func (s *Schedule) Next(after time.Time) time.Time {
	if !s.fixed {
		return s.spec.Next(after.In(s.Location)).UTC()
	}
	cur := after.In(s.Location)
	wall := time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour(), cur.Minute(), cur.Second(), 0, time.UTC)
	for i := 0; i < 1000; i++ {
		wn := s.wall.Next(wall)
		if wn.IsZero() {
			return time.Time{}
		}
		if abs := wallToAbs(wn, s.Location); abs.After(after) {
			return abs.UTC()
		}
		// The wall time already passed in absolute terms (the second pass of a fall-back hour).
		wall = wn
	}
	return time.Time{}
}

// wallToAbs maps a wall-clock time (fields of w, read as local to loc) to an instant. A time
// inside a spring-forward gap maps to the same wall reading with the offset from before the
// gap (2:30 → 3:30 the new time); an ambiguous one maps to its first occurrence.
func wallToAbs(w time.Time, loc *time.Location) time.Time {
	t := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), 0, 0, loc)
	if t.Hour() == w.Hour() && t.Minute() == w.Minute() {
		if early := t.Add(-time.Hour); early.Hour() == w.Hour() && early.Minute() == w.Minute() && early.Day() == w.Day() {
			return early // first occurrence of a repeated hour
		}
		return t
	}
	asUTC := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), 0, 0, time.UTC)
	_, before := asUTC.Add(-12 * time.Hour).In(loc).Zone()
	return asUTC.Add(-time.Duration(before) * time.Second)
}

// Fold walks the runs due at or before now, starting from the trigger's stored next time:
// it returns how many there were (missed while the server was down: they fold into one run),
// the latest of them, and the next run after now.
func (s *Schedule) Fold(due, now time.Time) (count int, latest, next time.Time) {
	if due.After(now) {
		return 0, time.Time{}, due
	}
	count, latest = 1, due
	cur := due
	for count < 100000 {
		n := s.Next(cur)
		if n.IsZero() || n.After(now) {
			return count, latest, n
		}
		count++
		latest = n
		cur = n
	}
	return count, latest, s.Next(now)
}

// Upcoming lists the next n runs after from.
func (s *Schedule) Upcoming(from time.Time, n int) []time.Time {
	var out []time.Time
	cur := from
	for len(out) < n {
		next := s.Next(cur)
		if next.IsZero() {
			break
		}
		out = append(out, next)
		cur = next
	}
	return out
}

/* -------------------------------------------------------------------------- */
/* Plain-language summaries                                                   */
/* -------------------------------------------------------------------------- */

var weekdayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// Describe is the plain-language form of a schedule ("Weekdays at 9:00 AM UTC"); unusual
// expressions fall back to "Cron <expr> (<tz>)".
func Describe(expr, tz string) string {
	expr = strings.Join(strings.Fields(expr), " ")
	zone := tzLabel(tz)
	switch strings.ToLower(expr) {
	case "@hourly":
		expr = "0 * * * *"
	case "@daily", "@midnight":
		expr = "0 0 * * *"
	case "@weekly":
		expr = "0 0 * * 0"
	case "@monthly":
		expr = "0 0 1 * *"
	case "@yearly", "@annually":
		expr = "0 0 1 1 *"
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return "Cron " + expr
	}
	min, hour, dom, mon, dow := f[0], f[1], f[2], f[3], f[4]
	m, mOK := atoiRange(min, 0, 59)
	h, hOK := atoiRange(hour, 0, 23)
	if dom == "*" && mon == "*" && dow == "*" {
		switch {
		case strings.HasPrefix(min, "*/") && hour == "*":
			if n, ok := atoiRange(strings.TrimPrefix(min, "*/"), 1, 59); ok {
				return fmt.Sprintf("Every %d minutes", n)
			}
		case mOK && hour == "*":
			return fmt.Sprintf("Hourly at :%02d", m)
		case mOK && strings.HasPrefix(hour, "*/"):
			if n, ok := atoiRange(strings.TrimPrefix(hour, "*/"), 1, 23); ok {
				return fmt.Sprintf("Every %d hours at :%02d", n, m)
			}
		case mOK && hOK:
			return "Daily at " + clock(h, m) + zone
		}
	}
	if mOK && hOK && dom == "*" && mon == "*" {
		switch dow {
		case "1-5", "MON-FRI", "mon-fri":
			return "Weekdays at " + clock(h, m) + zone
		case "0,6", "6,0", "SAT,SUN", "sat,sun":
			return "Weekends at " + clock(h, m) + zone
		}
		if days, ok := parseDays(dow); ok {
			if len(days) == 1 {
				return "Every " + weekdayNames[days[0]] + " at " + clock(h, m) + zone
			}
			names := make([]string, len(days))
			for i, d := range days {
				names[i] = weekdayNames[d][:3]
			}
			return strings.Join(names, ", ") + " at " + clock(h, m) + zone
		}
	}
	if mOK && hOK && mon == "*" && dow == "*" {
		if d, ok := atoiRange(dom, 1, 31); ok {
			return fmt.Sprintf("Monthly on day %d at %s%s", d, clock(h, m), zone)
		}
	}
	return "Cron " + expr + zone
}

// DescribeOnce is the plain-language form of a one-time trigger.
func DescribeOnce(at time.Time, tz string) string {
	loc, err := LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	t := at.In(loc)
	return "Once on " + t.Format("Jan 2, 2006") + " at " + clock(t.Hour(), t.Minute()) + tzLabel(tz)
}

func tzLabel(tz string) string {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = "UTC"
	}
	return " " + tz
}

func clock(h, m int) string {
	suffix := "AM"
	hh := h
	switch {
	case h == 0:
		hh = 12
	case h == 12:
		suffix = "PM"
	case h > 12:
		hh = h - 12
		suffix = "PM"
	}
	return fmt.Sprintf("%d:%02d %s", hh, m, suffix)
}

func atoiRange(s string, lo, hi int) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

func parseDays(dow string) ([]int, bool) {
	seen := map[int]bool{}
	for _, part := range strings.Split(dow, ",") {
		n, ok := atoiRange(part, 0, 7)
		if !ok {
			return nil, false
		}
		if n == 7 {
			n = 0
		}
		seen[n] = true
	}
	var out []int
	for d := range seen {
		out = append(out, d)
	}
	sort.Ints(out)
	return out, len(out) > 0
}
