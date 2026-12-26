package billing_test

import (
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
)

var (
	day0 = time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	plan = db.BillingPlan{ID: "lite", Name: "Lite", IncludedModelMicros: 20_000_000, IncludedMachineMinutes: 30_000}
)

func at(h int) time.Time { return day0.Add(time.Duration(h) * time.Hour) }

// flatPrice prices every known model at $1 per 1M input and $2 per 1M output (cache = input).
func flatPrice(model string, t billing.TokenCounts) (int64, bool) {
	if model == "mystery/model" {
		return 0, false
	}
	return t.Input + 2*t.Output + t.CacheRead + t.CacheWrite, true
}

func resolve(t *testing.T, q billing.SummaryQuery) billing.SummaryInput {
	t.Helper()
	in, err := billing.ResolveSummaryQuery(q, day0, at(60))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return in
}

func TestResolveSummaryQueryDefaultsAndValidation(t *testing.T) {
	in := resolve(t, billing.SummaryQuery{})
	if !in.From.Equal(day0) || !in.To.Equal(at(60)) || in.Source != "all" || in.Bucket != "day" {
		t.Fatalf("defaults: %+v", in)
	}
	in = resolve(t, billing.SummaryQuery{From: at(0), To: at(48)})
	if in.Bucket != "hour" {
		t.Fatalf("a 2-day range should default to hourly buckets, got %s", in.Bucket)
	}
	in = resolve(t, billing.SummaryQuery{From: at(0), To: at(49)})
	if in.Bucket != "day" {
		t.Fatalf("a range over 2 days should default to daily buckets, got %s", in.Bucket)
	}
	for name, q := range map[string]billing.SummaryQuery{
		"reversed":    {From: at(5), To: at(1)},
		"bad source":  {Source: "stripe"},
		"long hourly": {From: at(0), To: at(24 * 40), Bucket: "hour"},
		"too long":    {From: at(0), To: at(24 * 500)},
		"bad bucket":  {Bucket: "week"},
	} {
		_, err := billing.ResolveSummaryQuery(q, day0, at(60))
		if !errors.Is(err, billing.ErrInvalidRange) && !errors.Is(err, billing.ErrInvalidGroup) {
			t.Fatalf("%s: want a validation error, got %v", name, err)
		}
	}
}

func TestBucketStartsLocalDaysAndHours(t *testing.T) {
	shanghai := time.FixedZone("CST", 8*3600)
	// 2026-12-11 00:00 UTC is 08:00 in Shanghai: the first local day starts 2026-12-10 16:00 UTC.
	days := billing.BucketStarts(at(0), at(48), "day", shanghai)
	if len(days) != 3 || !days[0].Equal(at(-8)) || !days[1].Equal(at(16)) || !days[2].Equal(at(40)) {
		t.Fatalf("local days: %v", days)
	}
	hours := billing.BucketStarts(at(0).Add(30*time.Minute), at(3), "hour", time.UTC)
	if len(hours) != 3 || !hours[0].Equal(at(0)) || !hours[2].Equal(at(2)) {
		t.Fatalf("hours: %v", hours)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 2026-11-01 is the DST end day in New York: 25 hours long.
	dst := billing.BucketStarts(time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC), time.Date(2026, 11, 3, 5, 0, 0, 0, time.UTC), "day", ny)
	if len(dst) != 2 || dst[1].Sub(dst[0]) != 25*time.Hour {
		t.Fatalf("DST day: %v", dst)
	}
}

// Some days have no midnight, and Samoa once left out a whole day (TON-557). Every day of the range has one start, its first moment.
func TestBucketStartsWhereTheClocksChangeAtMidnight(t *testing.T) {
	// A step that doesn't get to the next day would go on until the memory is full.
	stuck := time.AfterFunc(5*time.Second, func() { panic("BucketStarts doesn't return") })
	defer stuck.Stop()
	for _, tc := range []struct {
		zone string
		to   time.Time
	}{
		{"America/Santiago", time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)},
		{"America/Havana", time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)},
		{"Atlantic/Azores", time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)},
		{"Asia/Beirut", time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)},
		{"Australia/Lord_Howe", time.Date(2026, 12, 27, 7, 0, 0, 0, time.UTC)},
		{"Pacific/Apia", time.Date(2012, 2, 1, 7, 0, 0, 0, time.UTC)},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		date := func(at time.Time) string { return at.In(loc).Format(time.DateOnly) }
		from := tc.to.AddDate(0, 0, -400)
		want := map[string]bool{}
		for at := from; at.Before(tc.to); at = at.Add(30 * time.Minute) {
			want[date(at)] = true
		}
		starts := billing.BucketStarts(from, tc.to, "day", loc)
		if len(starts) != len(want) {
			t.Errorf("%s: %d starts for %d days", tc.zone, len(starts), len(want))
		}
		for i, start := range starts {
			if !want[date(start)] || date(start.Add(-time.Nanosecond)) >= date(start) || i > 0 && !start.After(starts[i-1]) {
				t.Errorf("%s: %s is not the first moment of a day in the range", tc.zone, start.In(loc))
			}
		}
	}
}

func TestAllowanceCardsRunsOutFirst(t *testing.T) {
	end := day0.AddDate(0, 1, 0)
	acct := db.BillingAccount{PeriodStart: day0, PeriodEnd: end, ModelMicrosUsed: 16_160_000, MachineMinutesUsed: 672}
	cards := billing.AllowanceCards(acct, plan)
	if len(cards) != 2 {
		t.Fatalf("cards: %+v", cards)
	}
	credits, minutes := cards[0], cards[1]
	if credits.Remaining != 3_840_000 || credits.Total != 20_000_000 || !credits.RunsOutFirst || !credits.ResetsAt.Equal(end) {
		t.Fatalf("credits: %+v", credits)
	}
	if minutes.Remaining != 29_328 || minutes.Total != 30_000 || minutes.RunsOutFirst {
		t.Fatalf("minutes: %+v", minutes)
	}

	// Purchased balance counts as credits left (and to the total), so it can flip the badge.
	acct.BalanceMicros = 100_000_000
	acct.MachineMinutesUsed = 29_000
	cards = billing.AllowanceCards(acct, plan)
	if cards[0].Remaining != 103_840_000 || cards[0].BalanceMicros != 100_000_000 || cards[0].IncludedRemaining != 3_840_000 {
		t.Fatalf("credits with balance: %+v", cards[0])
	}
	if cards[0].RunsOutFirst || !cards[1].RunsOutFirst {
		t.Fatalf("minutes should run out first now: %+v", cards)
	}

	// A plan with no allowances: nothing to run out, no badge.
	free := billing.AllowanceCards(db.BillingAccount{PeriodEnd: end}, db.BillingPlan{ID: "free"})
	if free[0].RunsOutFirst || free[1].RunsOutFirst || free[0].Total != 0 {
		t.Fatalf("free: %+v", free)
	}
	// Equal fractions: no single card runs out first.
	tie := billing.AllowanceCards(db.BillingAccount{ModelMicrosUsed: 10_000_000, MachineMinutesUsed: 15_000}, plan)
	if tie[0].RunsOutFirst || tie[1].RunsOutFirst {
		t.Fatalf("tie: %+v", tie)
	}
}

func TestDaysLeft(t *testing.T) {
	if got := billing.DaysLeft(at(0), at(24*5)); got != 5 {
		t.Fatalf("whole days: %d", got)
	}
	if got := billing.DaysLeft(at(1), at(24*5)); got != 5 {
		t.Fatalf("partial day rounds up: %d", got)
	}
	if got := billing.DaysLeft(at(10), at(5)); got != 0 {
		t.Fatalf("past: %d", got)
	}
}

func summaryFixture() ([]db.UsageSummaryTurnRow, []db.UsageSummaryCreditRow) {
	turns := []db.UsageSummaryTurnRow{
		// Own plan (Magpie), Alice, project work, hour 1.
		{Hour: at(1), ModelKey: "claude-2/claude-opus-5-5", RouteID: "magpie", UserID: "u-alice", UserName: "Alice",
			InputTokens: 100, OutputTokens: 50, CacheReadTokens: 800, CacheWriteTokens: 50, TotalTokens: 1000},
		// Same model under another alias, Bob, private, hour 1.
		{Hour: at(1), ModelKey: "auto/claude-opus-5-5", RouteID: "magpie", UserID: "u-bob", UserName: "Bob", Private: true,
			InputTokens: 10, OutputTokens: 10, TotalTokens: 20},
		// Official route: billed from credits, so no est. API value.
		{Hour: at(30), ModelKey: "official/anthropic/claude-sonnet-5-5", RouteID: "official", UserID: "u-alice", UserName: "Alice",
			InputTokens: 200, OutputTokens: 100, TotalTokens: 300},
		// Unpriced own-plan model, no user.
		{Hour: at(30), ModelKey: "mystery/model", RouteID: "byok-1", InputTokens: 5, OutputTokens: 5, TotalTokens: 10},
		// Outside the range: ignored.
		{Hour: at(80), ModelKey: "claude-opus-5-5", RouteID: "magpie", InputTokens: 999, TotalTokens: 999},
	}
	credits := []db.UsageSummaryCreditRow{
		{Hour: at(30), EntryType: billing.EntryModelUsage, ModelKey: "official/anthropic/claude-sonnet-5-5", UserID: "u-alice", UserName: "Alice", Micros: 1_500},
		{Hour: at(31), EntryType: billing.EntryMachineTime, UserID: "", Private: true, Micros: 3_332},
	}
	return turns, credits
}

func modelName(key string) string {
	switch key {
	case "claude-2/claude-opus-5-5", "auto/claude-opus-5-5", "claude-opus-5-5":
		return "Claude Opus 5.5"
	case "official/anthropic/claude-sonnet-5-5":
		return "Claude Sonnet 5.5"
	}
	return key
}

func build(t *testing.T, source, bucket string) billing.UsageSummary {
	t.Helper()
	in := resolve(t, billing.SummaryQuery{From: at(0), To: at(48), Source: source, Bucket: bucket, Price: flatPrice, ModelName: modelName})
	in.Turns, in.Credits = summaryFixture()
	in.Account = db.BillingAccount{PeriodStart: day0, PeriodEnd: day0.AddDate(0, 1, 0), ModelMicrosUsed: 1_500}
	in.Plan, in.Now = plan, at(40)
	return billing.BuildUsageSummary(in)
}

func TestBuildUsageSummaryAllSources(t *testing.T) {
	s := build(t, "all", "")
	if s.Bucket != "hour" || len(s.Buckets) != 48 {
		t.Fatalf("buckets: %s × %d", s.Bucket, len(s.Buckets))
	}
	tot := s.Totals
	// Billed: credit ledger only (model 1,500 + machine 3,332).
	if tot.BilledMicros != 4_832 || tot.ModelBilledMicros != 1_500 || tot.MachineBilledMicros != 3_332 {
		t.Fatalf("billed: %+v", tot)
	}
	// Est. API value: own-plan priced turns only. Alice: 100+100+800+50 = 1,050; Bob: 10+20 = 30.
	if tot.EstAPIMicros != 1_080 {
		t.Fatalf("est api: %d", tot.EstAPIMicros)
	}
	if tot.Tokens != 1_330 {
		t.Fatalf("tokens: %d", tot.Tokens)
	}
	if tot.UnpricedTokens != 10 || len(tot.UnpricedModels) != 1 || tot.UnpricedModels[0] != "mystery/model" {
		t.Fatalf("unpriced: %+v", tot)
	}
	// Prompt = (100+800+50) + 10 + 200 + 5 = 1,165; cache read 800.
	if tot.PromptTokens != 1_165 || tot.CacheReadTokens != 800 {
		t.Fatalf("prompt: %+v", tot)
	}
	if tot.CacheReadShare < 0.686 || tot.CacheReadShare > 0.687 {
		t.Fatalf("cache share: %v", tot.CacheReadShare)
	}
	if s.Buckets[1].Tokens != 1_020 || s.Buckets[30].BilledMicros != 1_500 || s.Buckets[31].BilledMicros != 3_332 {
		t.Fatalf("bucket values: %+v %+v %+v", s.Buckets[1], s.Buckets[30], s.Buckets[31])
	}
	if s.Period.DaysLeft != 30 || !s.Allowances[0].RunsOutFirst || s.Allowances[1].RunsOutFirst {
		t.Fatalf("period / allowances: %+v %+v", s.Period, s.Allowances)
	}

	// Model split: aliases merge under the catalog name; machine time is its own series.
	byKey := map[string]billing.SummarySeries{}
	for _, ser := range s.Splits.Model {
		byKey[ser.Key] = ser
		if len(ser.Billed) != 48 || len(ser.EstAPI) != 48 || len(ser.Tokens) != 48 {
			t.Fatalf("series %s not aligned with buckets", ser.Key)
		}
	}
	if opus := byKey["Claude Opus 5.5"]; opus.Totals.Tokens != 1_020 || opus.Totals.EstAPIMicros != 1_080 || opus.Tokens[1] != 1_020 {
		t.Fatalf("opus: %+v", opus)
	}
	if sonnet := byKey["Claude Sonnet 5.5"]; sonnet.Totals.BilledMicros != 1_500 || sonnet.Totals.Tokens != 300 {
		t.Fatalf("sonnet: %+v", sonnet)
	}
	if m := byKey["machines"]; m.Label != "Cloud machines" || m.Totals.BilledMicros != 3_332 {
		t.Fatalf("machines: %+v", m)
	}
	// Ordered by billed first.
	if s.Splits.Model[0].Key != "machines" || s.Splits.Model[1].Key != "Claude Sonnet 5.5" {
		t.Fatalf("model order: %v", keys(s.Splits.Model))
	}

	members := map[string]billing.SummarySeries{}
	for _, ser := range s.Splits.Member {
		members[ser.Key] = ser
	}
	if a := members["u-alice"]; a.Label != "Alice" || a.Totals.Tokens != 1_300 || a.Totals.BilledMicros != 1_500 {
		t.Fatalf("alice: %+v", a)
	}
	if b := members["u-bob"]; b.Label != "Bob" || b.Totals.Tokens != 20 {
		t.Fatalf("bob: %+v", b)
	}
	if u := members["unattributed"]; u.Totals.Tokens != 10 || u.Totals.BilledMicros != 3_332 {
		t.Fatalf("unattributed: %+v", u)
	}

	priv := map[string]billing.SummarySeries{}
	for _, ser := range s.Splits.Private {
		priv[ser.Key] = ser
	}
	if p := priv["private"]; p.Totals.Tokens != 20 || p.Totals.BilledMicros != 3_332 || p.Label != "Private work" {
		t.Fatalf("private: %+v", p)
	}
	if p := priv["project"]; p.Totals.Tokens != 1_310 || p.Totals.BilledMicros != 1_500 {
		t.Fatalf("project: %+v", p)
	}
}

func TestBuildUsageSummarySourceFilters(t *testing.T) {
	ton := build(t, "ton618", "")
	if ton.Totals.BilledMicros != 4_832 || ton.Totals.EstAPIMicros != 0 || ton.Totals.Tokens != 300 {
		t.Fatalf("ton618: %+v", ton.Totals)
	}
	own := build(t, "own", "")
	if own.Totals.BilledMicros != 0 || own.Totals.EstAPIMicros != 1_080 || own.Totals.Tokens != 1_030 {
		t.Fatalf("own: %+v", own.Totals)
	}
	for _, ser := range own.Splits.Model {
		if ser.Key == "machines" {
			t.Fatal("own plans must not include machine time paid from credits")
		}
	}
}

func TestBuildUsageSummaryDailyBucketsAndEmpty(t *testing.T) {
	s := build(t, "all", "day")
	if len(s.Buckets) != 2 || s.Buckets[0].Tokens != 1_020 || s.Buckets[1].Tokens != 310 || s.Buckets[1].BilledMicros != 4_832 {
		t.Fatalf("days: %+v", s.Buckets)
	}

	in := resolve(t, billing.SummaryQuery{From: at(0), To: at(24)})
	in.Plan, in.Now = plan, at(1)
	empty := billing.BuildUsageSummary(in)
	if len(empty.Buckets) != 24 || empty.Totals.Tokens != 0 || empty.Totals.CacheReadShare != 0 {
		t.Fatalf("empty: %+v", empty.Totals)
	}
	if empty.Splits.Model == nil || empty.Splits.Member == nil || empty.Splits.Private == nil || empty.Totals.UnpricedModels == nil {
		t.Fatal("empty splits must encode as [] not null")
	}
}

func keys(series []billing.SummarySeries) []string {
	out := make([]string, len(series))
	for i, s := range series {
		out[i] = s.Key
	}
	return out
}
