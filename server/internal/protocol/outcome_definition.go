package protocol

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Outcome measurement definitions (TON-192): how the metric is measured (its 口径). Set when the
// captain proposes, approved with Track goal, versioned; changing it is a decision the owner
// approves. Every reading records the window and sample size it was measured over and is checked
// against the definition: a reading measured differently is kept but flagged "off-definition",
// stays off the chart and the weekly change, and never moves the status.
// Mirrors packages/core/protocol/outcomes.ts.

// Statistics a definition can name.
var OutcomeStatistics = []string{"p50", "p90", "p95", "p99", "mean", "count", "sum", "rate", "value"}

// Window kinds.
const (
	OutcomeWindowRolling  = "rolling"  // the last N days, ending when measured
	OutcomeWindowCalendar = "calendar" // one calendar day / week / month / quarter
	OutcomeWindowPoint    = "point"    // a point-in-time value (no window)
)

// Reading conformance.
const (
	ReadingConformanceOK      = "ok"      // checked against its definition and passed
	ReadingConformanceOff     = "off"     // measured differently: kept, flagged, off the chart
	ReadingConformanceUnknown = "unknown" // recorded before definitions existed: no window known
)

// OutcomeWindowTolerance is how far a reading's window may be from the defined one (±10%).
const OutcomeWindowTolerance = 0.10

// OutcomeWindow is the period one reading summarizes.
type OutcomeWindow struct {
	// Kind: rolling | calendar | point.
	Kind string `json:"kind"`
	// Days of a rolling window.
	Days int `json:"days,omitempty"`
	// Period of a calendar window: day | week | month | quarter.
	Period string `json:"period,omitempty"`
}

// OutcomeDefinition is how an outcome's metric is measured.
type OutcomeDefinition struct {
	// Statistic: p50 | p90 | p95 | p99 | mean | count | sum | rate | value.
	Statistic string        `json:"statistic"`
	Window    OutcomeWindow `json:"window"`
	// Population: what is counted, in plain words ("merged MRs that ran Frontend typecheck, main").
	Population string `json:"population,omitempty"`
	// Source: where the numbers come from (CI system, query, script path).
	Source string `json:"source,omitempty"`
	// Command: an optional reproducible command (`python measure_ci_wall.py --days 14 --stat p90`).
	Command string `json:"command,omitempty"`
	// MinSample: the smallest sample a reading may use (0 = no minimum).
	MinSample int `json:"minSample,omitempty"`
	// Derived: ton618 guessed it from the title (outcomes from before definitions); the captain
	// should confirm it with `ton outcomes update --definition`.
	Derived bool `json:"derived,omitempty"`
}

// OutcomeDefinitionVersion is one approved version of the definition (the chart marks the change).
type OutcomeDefinitionVersion struct {
	Version     int               `json:"version"`
	Definition  OutcomeDefinition `json:"definition"`
	Baseline    *float64          `json:"baseline,omitempty"`
	EffectiveAt string            `json:"effectiveAt"`
	ApprovedBy  string            `json:"approvedByName,omitempty"`
}

// OutcomePendingDefinition is a definition change waiting for the owner.
type OutcomePendingDefinition struct {
	RequestID   string            `json:"requestId"`
	Definition  OutcomeDefinition `json:"definition"`
	Reason      string            `json:"reason,omitempty"`
	RequestedAt string            `json:"requestedAt"`
	ThreadID    string            `json:"threadId,omitempty"`
	TurnID      string            `json:"turnId,omitempty"`
}

// OutcomeDefinitionInput is a definition as the CLI and API send it. Window is a short spec:
// "14d" / "rolling 14d", "week" / "calendar month", "point".
type OutcomeDefinitionInput struct {
	Statistic  string `json:"statistic"`
	Window     string `json:"window"`
	Population string `json:"population,omitempty"`
	Source     string `json:"source,omitempty"`
	Command    string `json:"command,omitempty"`
	MinSample  int    `json:"minSample,omitempty"`
}

// NormalizeOutcomeStatistic canonicalizes a statistic ("" stays "", unknown is "invalid").
func NormalizeOutcomeStatistic(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "":
		return ""
	case "median":
		return "p50"
	case "average", "avg":
		return "mean"
	case "total":
		return "sum"
	case "ratio", "percent", "percentage", "share":
		return "rate"
	case "latest", "point", "gauge":
		return "value"
	}
	for _, ok := range OutcomeStatistics {
		if s == ok {
			return s
		}
	}
	return "invalid"
}

// ParseOutcomeWindow reads a window spec: "14d", "rolling 14d", "14 days", "rolling:14",
// "week", "calendar month", "point". ok=false for anything else.
func ParseOutcomeWindow(raw string) (OutcomeWindow, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.NewReplacer(":", " ", "-", " ", "_", " ").Replace(s)
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return OutcomeWindow{}, false
	}
	switch fields[0] {
	case "point", "pit", "instant", "now", "snapshot":
		return OutcomeWindow{Kind: OutcomeWindowPoint}, len(fields) == 1 || (len(fields) == 3 && fields[1] == "in" && fields[2] == "time")
	case "calendar":
		fields = fields[1:]
		if len(fields) != 1 {
			return OutcomeWindow{}, false
		}
		if p := calendarPeriod(fields[0]); p != "" {
			return OutcomeWindow{Kind: OutcomeWindowCalendar, Period: p}, true
		}
		return OutcomeWindow{}, false
	case "rolling", "last", "trailing":
		fields = fields[1:]
	}
	if len(fields) == 1 {
		if p := calendarPeriod(fields[0]); p != "" {
			return OutcomeWindow{Kind: OutcomeWindowCalendar, Period: p}, true
		}
	}
	spec := strings.Join(fields, "")
	spec = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(spec, "days"), "day"), "d")
	if n, err := strconv.Atoi(spec); err == nil && n >= 1 && n <= 3650 {
		return OutcomeWindow{Kind: OutcomeWindowRolling, Days: n}, true
	}
	return OutcomeWindow{}, false
}

func calendarPeriod(s string) string {
	switch s {
	case "day", "daily":
		return "day"
	case "week", "weekly":
		return "week"
	case "month", "monthly":
		return "month"
	case "quarter", "quarterly":
		return "quarter"
	}
	return ""
}

// NormalizeOutcomeDefinition validates a definition input. A nil input is nil (no definition).
func NormalizeOutcomeDefinition(in *OutcomeDefinitionInput) (*OutcomeDefinition, error) {
	if in == nil {
		return nil, nil
	}
	d := OutcomeDefinition{
		Population: oneLine(in.Population, 300),
		Source:     oneLine(in.Source, 300),
		Command:    oneLine(in.Command, 500),
		MinSample:  in.MinSample,
	}
	switch st := NormalizeOutcomeStatistic(in.Statistic); st {
	case "":
		return nil, fmt.Errorf("a definition needs a statistic (%s)", strings.Join(OutcomeStatistics, ", "))
	case "invalid":
		return nil, fmt.Errorf("statistic %q: use %s", in.Statistic, strings.Join(OutcomeStatistics, ", "))
	default:
		d.Statistic = st
	}
	w, ok := ParseOutcomeWindow(in.Window)
	if !ok {
		return nil, fmt.Errorf("window %q: use a rolling window (14d), a calendar period (week, month) or point", in.Window)
	}
	d.Window = w
	if d.MinSample < 0 || d.MinSample > 10_000_000 {
		return nil, fmt.Errorf("minimum sample is between 0 and 10,000,000")
	}
	if d.Population == "" && d.Source == "" && d.Command == "" {
		return nil, fmt.Errorf("say what is counted (population) or where it comes from (source or command)")
	}
	return &d, nil
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// ConfirmsDerived reports whether next only confirms (and details) a definition ton618 guessed:
// cur is derived and next keeps its statistic and window. That refines the same version in place
// (its readings keep counting) instead of starting a new one.
func ConfirmsDerived(cur *OutcomeDefinition, next OutcomeDefinition) bool {
	return cur != nil && cur.Derived && cur.Statistic == next.Statistic && cur.Window == next.Window
}

// SameOutcomeDefinition reports whether two definitions measure the same way.
func SameOutcomeDefinition(a, b OutcomeDefinition) bool {
	a.Derived, b.Derived = false, false
	return a == b
}

// WindowLabel is the window in words: "rolling 14 days", "calendar week", "point in time".
func (w OutcomeWindow) Label() string {
	switch w.Kind {
	case OutcomeWindowRolling:
		if w.Days == 1 {
			return "rolling 1 day"
		}
		return fmt.Sprintf("rolling %d days", w.Days)
	case OutcomeWindowCalendar:
		return "calendar " + w.Period
	case OutcomeWindowPoint:
		return "point in time"
	}
	return ""
}

// Spec is the window as the CLI writes it ("14d", "calendar week", "point").
func (w OutcomeWindow) Spec() string {
	switch w.Kind {
	case OutcomeWindowRolling:
		return fmt.Sprintf("%dd", w.Days)
	case OutcomeWindowCalendar:
		return "calendar " + w.Period
	}
	return "point"
}

// Summary is the definition on one line: "p90 · rolling 14 days · merged MRs that ran typecheck ·
// n ≥ 100 · source: measure_ci_wall.py".
func (d OutcomeDefinition) Summary() string {
	parts := []string{d.Statistic, d.Window.Label()}
	if d.Population != "" {
		parts = append(parts, d.Population)
	}
	if d.MinSample > 0 {
		parts = append(parts, fmt.Sprintf("n ≥ %d", d.MinSample))
	}
	if d.Source != "" {
		parts = append(parts, "source: "+d.Source)
	}
	return strings.Join(parts, " · ")
}

// expectedSpan is the defined window length and whether it is a fixed length (rolling) or a
// calendar period (checked against its own bounds).
func (w OutcomeWindow) expectedSpan(start time.Time) (time.Duration, bool) {
	switch w.Kind {
	case OutcomeWindowRolling:
		return time.Duration(w.Days) * 24 * time.Hour, true
	case OutcomeWindowCalendar:
		var end time.Time
		switch w.Period {
		case "day":
			end = start.AddDate(0, 0, 1)
		case "week":
			end = start.AddDate(0, 0, 7)
		case "month":
			end = start.AddDate(0, 1, 0)
		case "quarter":
			end = start.AddDate(0, 3, 0)
		default:
			return 0, false
		}
		return end.Sub(start), true
	}
	return 0, false
}

// OutcomeReadingCheck is what a reading carries for the check.
type OutcomeReadingCheck struct {
	WindowStart *time.Time
	WindowEnd   *time.Time
	SampleSize  *int
	// Version the reading says it was measured under (0 = the current one).
	Version int
}

// CheckOutcomeReading checks a reading against the outcome's current definition and version.
// It returns "" when the reading conforms, else why it is off-definition (one line, shown in
// Activity and told to the captain). A point-in-time definition needs no window; every other
// needs one within ±10% of the defined length. The sample must reach the minimum.
func CheckOutcomeReading(def OutcomeDefinition, currentVersion int, in OutcomeReadingCheck) string {
	var why []string
	if in.Version != 0 && in.Version != currentVersion {
		why = append(why, fmt.Sprintf("measured under definition v%d; the current one is v%d", in.Version, currentVersion))
	}
	if def.Window.Kind != OutcomeWindowPoint {
		if in.WindowStart == nil || in.WindowEnd == nil {
			why = append(why, "no window recorded (the definition is "+def.Window.Label()+")")
		} else if !in.WindowEnd.After(*in.WindowStart) {
			why = append(why, "the window ends before it starts")
		} else if want, ok := def.Window.expectedSpan(*in.WindowStart); ok {
			got := in.WindowEnd.Sub(*in.WindowStart)
			// One second of slack: windows given in days lose nanoseconds on the way to a duration.
			if math.Abs(float64(got-want)) > OutcomeWindowTolerance*float64(want)+float64(time.Second) {
				why = append(why, fmt.Sprintf("window was %s, the definition is %s (±10%%)", formatSpan(got), def.Window.Label()))
			}
		}
	}
	if def.MinSample > 0 {
		switch {
		case in.SampleSize == nil:
			why = append(why, fmt.Sprintf("no sample size recorded (the minimum is %d)", def.MinSample))
		case *in.SampleSize < def.MinSample:
			why = append(why, fmt.Sprintf("n=%d is below the minimum of %d", *in.SampleSize, def.MinSample))
		}
	}
	return strings.Join(why, "; ")
}

// formatSpan renders a window length: "14 days", "1.3 days", "20 hours".
func formatSpan(d time.Duration) string {
	days := d.Hours() / 24
	switch {
	case days >= 1.95 || math.Abs(days-math.Round(days)) < 0.05:
		n := strconv.FormatFloat(math.Round(days*10)/10, 'f', -1, 64)
		if n == "1" {
			return "1 day"
		}
		return n + " days"
	case d >= time.Hour:
		return fmt.Sprintf("%.0f hours", d.Hours())
	}
	return fmt.Sprintf("%.0f minutes", d.Minutes())
}

// MeasureFlagsHint is the measure command for a definition: which window flags it needs.
func MeasureFlagsHint(code string, def *OutcomeDefinition) string {
	base := "ton outcomes measure " + code + " <value>"
	if def == nil {
		return base + " --note '<how>'"
	}
	switch def.Window.Kind {
	case OutcomeWindowRolling:
		base += fmt.Sprintf(" --days %d", def.Window.Days)
	case OutcomeWindowCalendar:
		base += " --window-start <t> --window-end <t>"
	}
	if def.MinSample > 0 || def.Window.Kind != OutcomeWindowPoint {
		base += " --n <n>"
	}
	return base + " --note '<how>'"
}

var (
	reDerivePercentile = regexp.MustCompile(`p(50|90|95|99)`)
	reDeriveDays       = regexp.MustCompile(`(\d+)\s*-?\s*(?:天|日|days?\b|d\b)`)
)

// DeriveOutcomeDefinition guesses a definition from the title, metric and unit (outcomes from
// before definitions, and proposals without one). It is marked Derived; migration 055 runs the
// same rules in SQL.
func DeriveOutcomeDefinition(title, metric, unit string) OutcomeDefinition {
	t := strings.ToLower(title + " " + metric)
	u := strings.ToLower(strings.TrimSpace(unit))
	d := OutcomeDefinition{Statistic: "value", Window: OutcomeWindow{Kind: OutcomeWindowPoint}, Derived: true}
	switch {
	case reDerivePercentile.MatchString(t):
		d.Statistic = "p" + reDerivePercentile.FindStringSubmatch(t)[1]
	case containsAny(t, "median", "中位"):
		d.Statistic = "p50"
	case containsAny(t, "mean", "average", "avg", "平均"):
		d.Statistic = "mean"
	case u == "%" || u == "pct" || u == "percent" || containsAny(t, "rate", "ratio", "percent", "%", "率"):
		d.Statistic = "rate"
	case containsAny(t, "count", "number of", "数量", "个数", "次数"):
		d.Statistic = "count"
	}
	if m := reDeriveDays.FindStringSubmatch(t); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 && n <= 3650 {
			d.Window = OutcomeWindow{Kind: OutcomeWindowRolling, Days: n}
			return d
		}
	}
	switch {
	case containsAny(t, "weekly", "per week", "每周", "周度"):
		d.Window = OutcomeWindow{Kind: OutcomeWindowCalendar, Period: "week"}
	case containsAny(t, "monthly", "per month", "每月", "月度"):
		d.Window = OutcomeWindow{Kind: OutcomeWindowCalendar, Period: "month"}
	case containsAny(t, "daily", "per day", "每天", "每日"):
		d.Window = OutcomeWindow{Kind: OutcomeWindowCalendar, Period: "day"}
	}
	return d
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
