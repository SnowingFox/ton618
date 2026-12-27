package billing

import (
	"context"
	"fmt"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

// Usage summary: the data behind Settings > Usage's "What's left" and "Spend and tokens".
//
// Three metrics, each from its own source of truth:
//   - Billed by ton618: what model usage and machine time drew from workspace credits (included
//     model credits and purchased balance), summed from the credit ledger.
//   - Est. API value: tokens that ran on the user's own plans and keys (Claude/Codex
//     subscriptions, Magpie, BYOK) priced at the catalog list price. Nothing is billed for them;
//     it is an estimate of what the same tokens would cost at API prices.
//   - Tokens: every token in turn_usage (input + output + cache read + cache write).
//
// A turn counts as "billed by ton618" when it ran on the Official route (route id "official" or
// a model key under "official/"); every other route is the user's own plan or key.
//
// Splits: by model (catalog display name, so routing aliases of one model merge), by member
// (the turn's user, else the thread creator; ledger rows carry their own user id) and by
// private work. Private work is a thread marked private, or one outside any project (scratch
// threads and chats that belong to no shared project); everything else is project work. Machine
// time has no model, so it shows as "Cloud machines" in the model split.

// Usage summary sources (the page's "All sources" dropdown).
const (
	SummarySourceAll    = "all"
	SummarySourceTon618 = "ton618" // billed by ton618: Official route and credits
	SummarySourceOwn    = "own"    // own plans and keys: subscription, Magpie, BYOK
)

// Usage summary bucket sizes.
const (
	SummaryBucketHour = "hour"
	SummaryBucketDay  = "day"
)

// MaxSummaryHourSpan bounds hourly buckets; MaxSummarySpan bounds any summary.
const (
	MaxSummaryHourSpan = 31 * 24 * time.Hour
	MaxSummarySpan     = 400 * 24 * time.Hour
	// AutoHourSpan: ranges of this length or less default to hourly buckets.
	AutoHourSpan = 48 * time.Hour
)

// Private split keys.
const (
	SplitPrivate = "private"
	SplitProject = "project"
	// SplitMachines is the model-split key of machine time paid from credits.
	SplitMachines = "machines"
	// SplitUnattributed is the member-split key of usage with no user.
	SplitUnattributed = "unattributed"
)

// TokenCounts are the token counters of one usage group.
type TokenCounts struct {
	Input, Output, CacheRead, CacheWrite int64
}

// PriceFunc prices tokens of modelKey at its catalog list price in micro-USD; ok is false when
// no catalog prices the model.
type PriceFunc func(modelKey string, t TokenCounts) (micros int64, ok bool)

// SummaryMetrics are the three selectable metrics.
type SummaryMetrics struct {
	BilledMicros int64 `json:"billedMicros"`
	EstAPIMicros int64 `json:"estApiMicros"`
	Tokens       int64 `json:"tokens"`
}

func (m *SummaryMetrics) add(o SummaryMetrics) {
	m.BilledMicros += o.BilledMicros
	m.EstAPIMicros += o.EstAPIMicros
	m.Tokens += o.Tokens
}

// SummaryTotals are the range totals plus what the stat cards' captions need.
type SummaryTotals struct {
	SummaryMetrics
	// Billed split by what drew the credits.
	ModelBilledMicros   int64 `json:"modelBilledMicros"`
	MachineBilledMicros int64 `json:"machineBilledMicros"`
	// Prompt tokens (input + cache read + cache write) and the cache-read part of them.
	PromptTokens    int64   `json:"promptTokens"`
	CacheReadTokens int64   `json:"cacheReadTokens"`
	CacheReadShare  float64 `json:"cacheReadShare"`
	// Own-plan tokens on models no catalog prices (left out of EstAPIMicros).
	UnpricedTokens int64    `json:"unpricedTokens"`
	UnpricedModels []string `json:"unpricedModels"`
}

// SummaryBucketPoint is one chart bucket ([Start, next Start)).
type SummaryBucketPoint struct {
	Start time.Time `json:"start"`
	SummaryMetrics
}

// SummarySeries is one stacked series: its totals and per-bucket values aligned with
// UsageSummary.Buckets.
type SummarySeries struct {
	Key    string         `json:"key"`
	Label  string         `json:"label"`
	Totals SummaryMetrics `json:"totals"`
	Billed []int64        `json:"billed"`
	EstAPI []int64        `json:"estApi"`
	Tokens []int64        `json:"tokens"`
}

// SummarySplits are the chart's Models / Members / Private work toggles. Series are ordered by
// total (billed, then est. value, then tokens) descending, then key.
type SummarySplits struct {
	Model   []SummarySeries `json:"model"`
	Member  []SummarySeries `json:"member"`
	Private []SummarySeries `json:"private"`
}

// AllowanceCard is one "What's left" card.
type AllowanceCard struct {
	Key   string `json:"key"`  // credits | machine_minutes
	Unit  string `json:"unit"` // micros | minutes
	Label string `json:"label"`
	// Remaining of Total; Total is 0 when the plan includes none (the card says so).
	Remaining    int64     `json:"remaining"`
	Total        int64     `json:"total"`
	FractionLeft float64   `json:"fractionLeft"`
	ResetsAt     time.Time `json:"resetsAt"`
	RunsOutFirst bool      `json:"runsOutFirst"`
	// Credits only: the included plan credits left and the purchased balance (which does not
	// reset) that make up Remaining.
	IncludedRemaining int64 `json:"includedRemaining,omitempty"`
	BalanceMicros     int64 `json:"balanceMicros,omitempty"`
}

// SummaryPeriod is the current billing period.
type SummaryPeriod struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	DaysLeft int       `json:"daysLeft"`
}

// UsageSummary is GET /api/usage/summary.
type UsageSummary struct {
	From       time.Time            `json:"from"`
	To         time.Time            `json:"to"`
	Bucket     string               `json:"bucket"`
	Source     string               `json:"source"`
	TimeZone   string               `json:"timeZone"`
	PlanID     string               `json:"planId"`
	PlanName   string               `json:"planName"`
	Period     SummaryPeriod        `json:"period"`
	Allowances []AllowanceCard      `json:"allowances"`
	Totals     SummaryTotals        `json:"totals"`
	Buckets    []SummaryBucketPoint `json:"buckets"`
	Splits     SummarySplits        `json:"splits"`
	// Cloud is sandbox running time, count and cost over the range (TON-203); nil when Cloud
	// is off on this server.
	Cloud *protocol.CloudUsage `json:"cloud,omitempty"`
	// CloudPeriod is the same for the billing period, whatever range was asked for, with what paid for it (TON-426).
	CloudPeriod *protocol.CloudPeriod `json:"cloudPeriod,omitempty"`
}

// SummaryQuery selects a usage summary. Zero From defaults to the current period start, zero To
// to now; an empty Bucket picks hours for ranges of two days or less, days otherwise.
type SummaryQuery struct {
	From, To time.Time
	Source   string
	Bucket   string
	Location *time.Location
	// ViewerUserID hides other members' private threads from the token metrics.
	ViewerUserID string
	// Threads says what the Cloud blocks may say about threads. nil: only sums.
	Threads   ThreadsForReader
	Price     PriceFunc
	ModelName func(modelKey string) string
}

// UsageSummary builds the usage summary for workspaceID.
func (l *Ledger) UsageSummary(ctx context.Context, workspaceID string, q SummaryQuery) (UsageSummary, error) {
	acct, plan, err := l.current(ctx, workspaceID)
	if err != nil {
		return UsageSummary{}, err
	}
	now := l.now().UTC()
	in, err := ResolveSummaryQuery(q, acct.PeriodStart, now)
	if err != nil {
		return UsageSummary{}, err
	}
	turns, err := l.store.UsageSummaryTurns(ctx, workspaceID, q.ViewerUserID, in.From, in.To)
	if err != nil {
		return UsageSummary{}, err
	}
	credits, err := l.store.UsageSummaryCredits(ctx, workspaceID, in.From, in.To)
	if err != nil {
		return UsageSummary{}, err
	}
	// Cloud sandbox time drawn from credits counts as billed, like machine time (TON-203).
	cloudCredits, err := l.store.UsageSummaryCloudCredits(ctx, workspaceID, in.From, in.To)
	if err != nil {
		return UsageSummary{}, err
	}
	credits = append(credits, cloudCredits...)
	in.Turns, in.Credits = turns, credits
	in.Account, in.Plan, in.Now = acct, plan, now
	if l.cloud.on(q.ViewerUserID) {
		rows, err := l.store.CloudUsageRows(ctx, workspaceID, in.From, in.To)
		if err != nil {
			return UsageSummary{}, err
		}
		started, err := l.store.CountCloudSandboxesStarted(ctx, workspaceID, in.From, in.To)
		if err != nil {
			return UsageSummary{}, err
		}
		in.Cloud = &cloudSummary{Rows: rows, Sandboxes: started}
	}
	out := BuildUsageSummary(in)
	if in.Cloud != nil {
		if out.CloudPeriod, err = l.cloudPeriod(ctx, workspaceID, q, acct, plan); err != nil {
			return UsageSummary{}, err
		}
	}
	return out, nil
}

// SummaryInput is everything BuildUsageSummary needs (a resolved query plus the rows).
type SummaryInput struct {
	From, To  time.Time
	Bucket    string
	Source    string
	Location  *time.Location
	Price     PriceFunc
	ModelName func(string) string
	Account   db.BillingAccount
	Plan      db.BillingPlan
	Now       time.Time
	Turns     []db.UsageSummaryTurnRow
	Credits   []db.UsageSummaryCreditRow
	// Cloud is the metered sandbox time; nil when Cloud is off (the summary has no Cloud block).
	Cloud *cloudSummary
}

// ResolveSummaryQuery fills defaults and validates the range, source and bucket.
func ResolveSummaryQuery(q SummaryQuery, periodStart, now time.Time) (SummaryInput, error) {
	from, to := q.From, q.To
	if from.IsZero() {
		from = periodStart
	}
	if to.IsZero() {
		to = now
	}
	from, to = from.UTC(), to.UTC()
	if !to.After(from) {
		return SummaryInput{}, fmt.Errorf("%w: from must be before to", ErrInvalidRange)
	}
	span := to.Sub(from)
	if span > MaxSummarySpan {
		return SummaryInput{}, fmt.Errorf("%w: at most %d days", ErrInvalidRange, int(MaxSummarySpan/(24*time.Hour)))
	}
	source := strings.ToLower(strings.TrimSpace(q.Source))
	switch source {
	case "":
		source = SummarySourceAll
	case SummarySourceAll, SummarySourceTon618, SummarySourceOwn:
	default:
		return SummaryInput{}, fmt.Errorf("%w: source %q (use all, ton618 or own)", ErrInvalidRange, q.Source)
	}
	bucket := strings.ToLower(strings.TrimSpace(q.Bucket))
	switch bucket {
	case "":
		bucket = SummaryBucketDay
		if span <= AutoHourSpan {
			bucket = SummaryBucketHour
		}
	case SummaryBucketHour:
		if span > MaxSummaryHourSpan {
			return SummaryInput{}, fmt.Errorf("%w: hourly buckets cover at most %d days", ErrInvalidRange, int(MaxSummaryHourSpan/(24*time.Hour)))
		}
	case SummaryBucketDay:
	default:
		return SummaryInput{}, fmt.Errorf("%w: bucket %q (use hour or day)", ErrInvalidGroup, q.Bucket)
	}
	loc := q.Location
	if loc == nil {
		loc = time.UTC
	}
	return SummaryInput{From: from, To: to, Bucket: bucket, Source: source, Location: loc, Price: q.Price, ModelName: q.ModelName}, nil
}

// IsTon618Route reports whether a turn ran on the Official route (billed from credits).
func IsTon618Route(routeID, modelKey string) bool {
	return strings.TrimSpace(routeID) == "official" || strings.HasPrefix(strings.TrimSpace(modelKey), "official/")
}

// BucketStarts returns the bucket starts covering [from, to): local hours or local midnights in
// loc. Day steps use the calendar, so DST days are 23 or 25 hours long.
func BucketStarts(from, to time.Time, bucket string, loc *time.Location) []time.Time {
	if loc == nil {
		loc = time.UTC
	}
	l := from.In(loc)
	out := make([]time.Time, 0, 64)
	if bucket == SummaryBucketHour {
		for cur := time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), 0, 0, 0, loc); cur.Before(to); cur = cur.Add(time.Hour) {
			out = append(out, cur.UTC())
		}
		return out
	}
	// The dates are counted without a clock, so every step is one day, whatever the clocks do in loc.
	for day := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC); ; day = day.AddDate(0, 0, 1) {
		start := startOfDay(day, loc)
		if !start.Before(to) {
			return out
		}
		if len(out) == 0 || start.After(out[len(out)-1]) { // a date that loc left out has no start of its own
			out = append(out, start.UTC())
		}
	}
}

// startOfDay is the first moment of a date in loc. It isn't midnight where the clocks go from midnight to one o'clock.
func startOfDay(date time.Time, loc *time.Location) time.Time {
	t := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if t.Day() != date.Day() { // time.Date gave an hour of the day before: this day begins when the clocks change
		_, t = t.ZoneBounds()
	}
	return t
}

// bucketIndex finds t's bucket, or -1 when t falls before the first start.
func bucketIndex(starts []time.Time, t time.Time) int {
	return sort.Search(len(starts), func(i int) bool { return starts[i].After(t) }) - 1
}

// AllowanceCards builds the "What's left" cards and flags the one with the smallest fraction
// left as running out first (only when at least two cards have an allowance and one is
// strictly lowest).
func AllowanceCards(a db.BillingAccount, p db.BillingPlan) []AllowanceCard {
	balance := max(0, a.BalanceMicros)
	includedLeft := remainingModel(a, p)
	credits := AllowanceCard{
		Key: "credits", Unit: "micros", Label: "Workspace credits",
		Remaining: includedLeft + balance, Total: p.IncludedModelMicros + balance,
		ResetsAt: a.PeriodEnd, IncludedRemaining: includedLeft, BalanceMicros: balance,
	}
	minutes := AllowanceCard{
		Key: "machine_minutes", Unit: "minutes", Label: "Machine minutes",
		Remaining: remainingMinutes(a, p), Total: p.IncludedMachineMinutes, ResetsAt: a.PeriodEnd,
	}
	cards := []AllowanceCard{credits, minutes}
	lowest, eligible, tie := -1, 0, false
	for i := range cards {
		c := &cards[i]
		if c.Total <= 0 {
			continue
		}
		c.FractionLeft = math.Min(1, math.Max(0, float64(c.Remaining)/float64(c.Total)))
		eligible++
		switch {
		case lowest < 0 || c.FractionLeft < cards[lowest].FractionLeft:
			lowest, tie = i, false
		case c.FractionLeft == cards[lowest].FractionLeft:
			tie = true
		}
	}
	if eligible >= 2 && lowest >= 0 && !tie {
		cards[lowest].RunsOutFirst = true
	}
	return cards
}

// DaysLeft is the whole days until end, rounded up (0 once it has passed).
func DaysLeft(now, end time.Time) int {
	if !end.After(now) {
		return 0
	}
	return int(math.Ceil(end.Sub(now).Hours() / 24))
}

// splitAcc accumulates one split's series.
type splitAcc struct {
	n      int
	series map[string]*SummarySeries
}

func newSplitAcc(n int) *splitAcc { return &splitAcc{n: n, series: map[string]*SummarySeries{}} }

func (s *splitAcc) add(key, label string, idx int, m SummaryMetrics) {
	if m == (SummaryMetrics{}) {
		return
	}
	ser, ok := s.series[key]
	if !ok {
		ser = &SummarySeries{Key: key, Label: label, Billed: make([]int64, s.n), EstAPI: make([]int64, s.n), Tokens: make([]int64, s.n)}
		s.series[key] = ser
	}
	if ser.Label == "" || ser.Label == ser.Key {
		ser.Label = label
	}
	ser.Totals.add(m)
	ser.Billed[idx] += m.BilledMicros
	ser.EstAPI[idx] += m.EstAPIMicros
	ser.Tokens[idx] += m.Tokens
}

func (s *splitAcc) list() []SummarySeries {
	out := make([]SummarySeries, 0, len(s.series))
	for _, ser := range s.series {
		out = append(out, *ser)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Totals, out[j].Totals
		if a.BilledMicros != b.BilledMicros {
			return a.BilledMicros > b.BilledMicros
		}
		if a.EstAPIMicros != b.EstAPIMicros {
			return a.EstAPIMicros > b.EstAPIMicros
		}
		if a.Tokens != b.Tokens {
			return a.Tokens > b.Tokens
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func memberKey(userID, name string) (string, string) {
	if strings.TrimSpace(userID) == "" {
		return SplitUnattributed, "Unattributed"
	}
	if strings.TrimSpace(name) == "" {
		return userID, userID
	}
	return userID, name
}

func privateKey(private bool) (string, string) {
	if private {
		return SplitPrivate, "Private work"
	}
	return SplitProject, "Project work"
}

// BuildUsageSummary aggregates turn and credit rows into the summary. Pure: the caller resolves
// the query (ResolveSummaryQuery) and loads the rows.
func BuildUsageSummary(in SummaryInput) UsageSummary {
	loc := in.Location
	if loc == nil {
		loc = time.UTC
	}
	name := in.ModelName
	if name == nil {
		name = func(k string) string { return k }
	}
	starts := BucketStarts(in.From, in.To, in.Bucket, loc)
	n := len(starts)
	out := UsageSummary{
		From: in.From, To: in.To, Bucket: in.Bucket, Source: in.Source, TimeZone: loc.String(),
		PlanID: in.Plan.ID, PlanName: in.Plan.Name,
		Period: SummaryPeriod{
			Start: in.Account.PeriodStart, End: in.Account.PeriodEnd,
			DaysLeft: DaysLeft(in.Now, in.Account.PeriodEnd),
		},
		Allowances: AllowanceCards(in.Account, in.Plan),
		Buckets:    make([]SummaryBucketPoint, n),
	}
	for i, s := range starts {
		out.Buckets[i].Start = s
	}
	models, members, private := newSplitAcc(n), newSplitAcc(n), newSplitAcc(n)
	unpriced := map[string]bool{}

	add := func(idx int, m SummaryMetrics, modelKey, modelLabel, userID, userName string, isPrivate bool) {
		out.Buckets[idx].add(m)
		out.Totals.add(m)
		models.add(modelKey, modelLabel, idx, m)
		mk, ml := memberKey(userID, userName)
		members.add(mk, ml, idx, m)
		pk, pl := privateKey(isPrivate)
		private.add(pk, pl, idx, m)
	}

	for _, r := range in.Turns {
		ton618 := IsTon618Route(r.RouteID, r.ModelKey)
		if (in.Source == SummarySourceTon618 && !ton618) || (in.Source == SummarySourceOwn && ton618) {
			continue
		}
		idx := bucketIndex(starts, r.Hour)
		if idx < 0 || !r.Hour.Before(in.To) {
			continue
		}
		tokens := max(r.TotalTokens, r.InputTokens+r.OutputTokens+r.CacheReadTokens+r.CacheWriteTokens)
		m := SummaryMetrics{Tokens: tokens}
		if !ton618 {
			counts := TokenCounts{Input: r.InputTokens, Output: r.OutputTokens, CacheRead: r.CacheReadTokens, CacheWrite: r.CacheWriteTokens}
			priced := false
			if in.Price != nil {
				if micros, ok := in.Price(r.ModelKey, counts); ok {
					m.EstAPIMicros, priced = micros, true
				}
			}
			if !priced && tokens > 0 {
				out.Totals.UnpricedTokens += tokens
				key := r.ModelKey
				if key == "" {
					key = "unknown"
				}
				unpriced[key] = true
			}
		}
		out.Totals.PromptTokens += r.InputTokens + r.CacheReadTokens + r.CacheWriteTokens
		out.Totals.CacheReadTokens += r.CacheReadTokens
		label := modelLabelFor(r.ModelKey, name)
		add(idx, m, label, label, r.UserID, r.UserName, r.Private)
	}

	if in.Source != SummarySourceOwn {
		for _, r := range in.Credits {
			idx := bucketIndex(starts, r.Hour)
			if idx < 0 || !r.Hour.Before(in.To) || r.Micros <= 0 {
				continue
			}
			m := SummaryMetrics{BilledMicros: r.Micros}
			key, label := SplitMachines, "Cloud machines"
			if r.EntryType == EntrySandboxTime {
				label = "Cloud"
			}
			if r.EntryType == EntryModelUsage {
				out.Totals.ModelBilledMicros += r.Micros
				label = modelLabelFor(r.ModelKey, name)
				key = label
			} else {
				out.Totals.MachineBilledMicros += r.Micros
			}
			add(idx, m, key, label, r.UserID, r.UserName, r.Private)
		}
	}

	if out.Totals.PromptTokens > 0 {
		out.Totals.CacheReadShare = float64(out.Totals.CacheReadTokens) / float64(out.Totals.PromptTokens)
	}
	out.Totals.UnpricedModels = make([]string, 0, len(unpriced))
	for k := range unpriced {
		out.Totals.UnpricedModels = append(out.Totals.UnpricedModels, k)
	}
	sort.Strings(out.Totals.UnpricedModels)
	out.Splits = SummarySplits{Model: models.list(), Member: members.list(), Private: private.list()}
	if in.Cloud != nil {
		out.Cloud = BuildCloudUsage(starts, in.To, in.Cloud.Rows, in.Cloud.Sandboxes, in.Account, in.Plan)
	}
	return out
}

// modelLabelFor names a model for the split; keys without a catalog name fall back to the key
// ("Unknown model" when empty).
func modelLabelFor(key string, name func(string) string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return "Unknown model"
	}
	if label := strings.TrimSpace(name(key)); label != "" {
		return label
	}
	return key
}
