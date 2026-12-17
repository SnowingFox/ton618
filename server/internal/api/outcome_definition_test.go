package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// testOutcomeDefinition is a point-in-time definition with no minimum sample: readings conform
// without a window, so tests written before definitions (TON-169/179/185) keep their behaviour.
func testOutcomeDefinition() *protocol.OutcomeDefinitionInput {
	return &protocol.OutcomeDefinitionInput{Statistic: "value", Window: "point", Source: "test fixture"}
}

func intPtr(n int) *int { return &n }

// TestCheckOutcomeReadingEdges: the window must be within ±10% of the defined one, the sample at
// least the minimum, the version the current one; a point-in-time definition needs no window.
func TestCheckOutcomeReadingEdges(t *testing.T) {
	def := protocol.OutcomeDefinition{Statistic: "p90", Window: protocol.OutcomeWindow{Kind: "rolling", Days: 14}, Population: "merged MRs", MinSample: 100}
	end := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	win := func(days float64) (*time.Time, *time.Time) {
		s := end.Add(-time.Duration(days * 24 * float64(time.Hour)))
		e := end
		return &s, &e
	}
	check := func(days float64, n *int, version int) string {
		s, e := win(days)
		return protocol.CheckOutcomeReading(def, 1, protocol.OutcomeReadingCheck{WindowStart: s, WindowEnd: e, SampleSize: n, Version: version})
	}
	for _, tc := range []struct {
		name    string
		days    float64
		n       *int
		version int
		wantOff string // substring; "" = conforms
	}{
		{"exact", 14, intPtr(360), 0, ""},
		{"+10% edge", 15.4, intPtr(360), 1, ""},
		{"-10% edge", 12.6, intPtr(100), 0, ""},
		{"just over +10%", 15.5, intPtr(360), 0, "window was 15.5 days, the definition is rolling 14 days"},
		{"one day (a 302 s reading over ~1 day)", 1, intPtr(32), 0, "window was 1 day"},
		{"below min n", 14, intPtr(32), 0, "n=32 is below the minimum of 100"},
		{"no n", 14, nil, 0, "no sample size recorded"},
		{"old version", 14, intPtr(360), 2, "measured under definition v2; the current one is v1"},
	} {
		got := check(tc.days, tc.n, tc.version)
		if tc.wantOff == "" && got != "" {
			t.Errorf("%s: off = %q, want it to conform", tc.name, got)
		}
		if tc.wantOff != "" && !strings.Contains(got, tc.wantOff) {
			t.Errorf("%s: off = %q, want %q", tc.name, got, tc.wantOff)
		}
	}
	if got := protocol.CheckOutcomeReading(def, 1, protocol.OutcomeReadingCheck{SampleSize: intPtr(400)}); !strings.Contains(got, "no window recorded") {
		t.Errorf("no window = %q", got)
	}
	point := protocol.OutcomeDefinition{Statistic: "value", Window: protocol.OutcomeWindow{Kind: "point"}, Source: "gh api"}
	if got := protocol.CheckOutcomeReading(point, 1, protocol.OutcomeReadingCheck{}); got != "" {
		t.Errorf("point in time without a window = %q, want ok", got)
	}
	// A calendar month is its own length (28–31 days).
	month := protocol.OutcomeDefinition{Statistic: "count", Window: protocol.OutcomeWindow{Kind: "calendar", Period: "month"}, Population: "bugs"}
	fs, fe := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	if got := protocol.CheckOutcomeReading(month, 1, protocol.OutcomeReadingCheck{WindowStart: &fs, WindowEnd: &fe}); got != "" {
		t.Errorf("February as a calendar month = %q, want ok", got)
	}
}

// TestNormalizeOutcomeDefinition: statistics and window specs are canonicalized; a definition
// says what is counted or where the numbers come from.
func TestNormalizeOutcomeDefinition(t *testing.T) {
	d, err := protocol.NormalizeOutcomeDefinition(&protocol.OutcomeDefinitionInput{
		Statistic: "P90", Window: "rolling 14d", Population: "  merged MRs   that ran typecheck ", Source: "GitLab CI", MinSample: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Statistic != "p90" || d.Window != (protocol.OutcomeWindow{Kind: "rolling", Days: 14}) || d.Population != "merged MRs that ran typecheck" {
		t.Fatalf("normalized = %+v", d)
	}
	if got := d.Summary(); got != "p90 · rolling 14 days · merged MRs that ran typecheck · n ≥ 100 · source: GitLab CI" {
		t.Fatalf("summary = %q", got)
	}
	for spec, want := range map[string]protocol.OutcomeWindow{
		"14d": {Kind: "rolling", Days: 14}, "7 days": {Kind: "rolling", Days: 7}, "week": {Kind: "calendar", Period: "week"},
		"calendar month": {Kind: "calendar", Period: "month"}, "point": {Kind: "point"}, "point-in-time": {Kind: "point"},
	} {
		if got, ok := protocol.ParseOutcomeWindow(spec); !ok || got != want {
			t.Errorf("window %q = %+v %v, want %+v", spec, got, ok, want)
		}
	}
	for _, bad := range []protocol.OutcomeDefinitionInput{
		{Statistic: "p42", Window: "14d", Source: "x"},
		{Statistic: "p90", Window: "fortnight", Source: "x"},
		{Statistic: "p90", Window: "14d"},
		{Statistic: "p90", Window: "14d", Source: "x", MinSample: -1},
	} {
		if _, err := protocol.NormalizeOutcomeDefinition(&bad); err == nil {
			t.Errorf("%+v: want an error", bad)
		}
	}
	derived := protocol.DeriveOutcomeDefinition("web-app MR CI push→绿灯 p90（14 天滚动）", "", "s")
	if derived.Statistic != "p90" || derived.Window != (protocol.OutcomeWindow{Kind: "rolling", Days: 14}) || !derived.Derived {
		t.Fatalf("derived = %+v", derived)
	}
}

// TestOutcomeMeasurementDefinitionFlow (TON-192): a proposal must say how it is measured and the
// owner approves that with Track goal; a reading measured differently is stored off-definition
// (in Activity, off the chart and the weekly change, never moving the status) and the captain is
// told why; a definition change is a card the owner approves: the version bumps, old readings stop
// counting, the baseline waits for a re-measure under the new definition.
func TestOutcomeMeasurementDefinitionFlow(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-def-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode: %v (%s)", err, raw)
		}
		return o
	}
	detail := func(id string) protocol.OutcomeDetail {
		t.Helper()
		rec := f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+id, nil)
		var d protocol.OutcomeDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatalf("detail: %v (%s)", err, rec.Body)
		}
		return d
	}
	day := 24 * time.Hour

	// 1. Agents must state a definition.
	base, target := 366.0, 150.0
	if rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "MR CI push→green p90", Unit: "s", Direction: "lower", Baseline: &base, Target: &target, Kind: "ongoing",
	}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "--stat") {
		t.Fatalf("propose without a definition: %d %s, want 400 naming --stat", rec.Code, rec.Body)
	}
	baselineN := 339
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "MR CI push→green p90", Unit: "s", Direction: "lower", Baseline: &base, Target: &target, Kind: "ongoing",
		Definition: &protocol.OutcomeDefinitionInput{Statistic: "p90", Window: "14d", Population: "merged MRs that ran Frontend typecheck, main",
			Source: "GitLab CI", Command: "python measure_ci_wall.py --days 14 --stat p90", MinSample: 100},
		BaselineWindow: &protocol.ReadingWindowInput{WindowDays: 14, SampleSize: &baselineN},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	if o.Definition == nil || o.Definition.Statistic != "p90" || o.DefinitionVersion != 1 || len(o.Definitions) != 1 {
		t.Fatalf("proposed definition = %+v v%d %+v", o.Definition, o.DefinitionVersion, o.Definitions)
	}
	// The proposal card carries it ("How it's measured").
	reqs, _ := f.store.ListOutcomeRequests(ctx, o.ID)
	if len(reqs) != 1 || reqs[0].Payload["definition"] == nil {
		t.Fatalf("track card payload = %+v", reqs)
	}
	// Track goal approves it; the baseline reading carries the proposal's window and sample.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil); rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body)
	}
	d := detail(o.ID)
	if len(d.Readings) != 1 || d.Readings[0].Conformance != protocol.ReadingConformanceOK || d.Readings[0].SampleSize == nil || *d.Readings[0].SampleSize != 339 {
		t.Fatalf("baseline reading = %+v", d.Readings)
	}
	if d.Outcome.Definitions[0].ApprovedBy == "" {
		t.Fatalf("Track goal should approve v1: %+v", d.Outcome.Definitions)
	}
	// Readings from here on are measured after the baseline (recorded at Track goal).
	now := time.Now().UTC().Truncate(time.Second).Add(time.Second)
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 40})
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true})
	if o = decode(rec.Body.Bytes()); o.Status != protocol.OutcomeRunning {
		t.Fatalf("approved = %s", o.Status)
	}

	record := func(v float64, in protocol.ReadingWindowInput, at time.Time) (protocol.OutcomeReading, int) {
		t.Helper()
		req := protocol.RecordOutcomeReadingRequest{Value: &v, MeasuredAt: at.Format(time.RFC3339), ReadingWindowInput: in}
		rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", req)
		var rd protocol.OutcomeReading
		_ = json.Unmarshal(rec.Body.Bytes(), &rd)
		return rd, rec.Code
	}

	// 2. A reading over ~1 day with n=32 (a 302 s fake dip) is off-definition: stored, flagged,
	// off the numbers. Even below the 150 s target it doesn't move the status.
	off, code := record(140, protocol.ReadingWindowInput{WindowDays: 1, SampleSize: intPtr(32)}, now.Add(time.Minute))
	if code != http.StatusCreated || off.Conformance != protocol.ReadingConformanceOff ||
		!strings.Contains(off.OffReason, "window was 1 day") || !strings.Contains(off.OffReason, "n=32 is below the minimum of 100") {
		t.Fatalf("1-day reading = %d %+v", code, off)
	}
	d = detail(o.ID)
	if d.Outcome.Status != protocol.OutcomeRunning || d.Outcome.Current == nil || *d.Outcome.Current != 366 {
		t.Fatalf("after the off-definition reading: status %s current %v, want running at 366", d.Outcome.Status, d.Outcome.Current)
	}
	if d.Outcome.WeekChange != nil {
		t.Fatalf("week change %v counts the off-definition reading", *d.Outcome.WeekChange)
	}
	var offEvent *protocol.OutcomeEvent
	for i := range d.Events {
		if d.Events[i].Kind == "reading" && d.Events[i].Data["conformance"] == "off" {
			offEvent = &d.Events[i]
		}
	}
	if offEvent == nil || !strings.Contains(offEvent.Data["offReason"].(string), "n=32") {
		t.Fatalf("Activity has no flagged reading: %+v", d.Events)
	}
	// A conforming reading under the target moves it.
	ok, _ := record(140, protocol.ReadingWindowInput{WindowDays: 14, SampleSize: intPtr(360)}, now.Add(2*time.Minute))
	if ok.Conformance != protocol.ReadingConformanceOK {
		t.Fatalf("14-day reading = %+v", ok)
	}
	if d = detail(o.ID); d.Outcome.Status != protocol.OutcomeMetMonitoring || *d.Outcome.Current != 140 {
		t.Fatalf("conforming reading at target: %s %v", d.Outcome.Status, *d.Outcome.Current)
	}
	// An off-definition reading above the target doesn't knock it off either.
	_, _ = record(900, protocol.ReadingWindowInput{WindowDays: 3, SampleSize: intPtr(400)}, now.Add(3*time.Minute))
	if d = detail(o.ID); d.Outcome.Status != protocol.OutcomeMetMonitoring || *d.Outcome.Current != 140 {
		t.Fatalf("off reading above target moved it: %s %v", d.Outcome.Status, *d.Outcome.Current)
	}
	// Window flags are validated.
	if _, code := record(200, protocol.ReadingWindowInput{WindowStart: now.Format(time.RFC3339), WindowEnd: now.Add(-day).Format(time.RFC3339)}, now); code != http.StatusBadRequest {
		t.Fatalf("inverted window: %d", code)
	}
	if _, code := record(200, protocol.ReadingWindowInput{WindowDays: 14, WindowStart: now.Add(-day).Format(time.RFC3339)}, now); code != http.StatusBadRequest {
		t.Fatalf("days and start together: %d", code)
	}
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &base, DefinitionVersion: 5}); rec.Code != http.StatusBadRequest {
		t.Fatalf("future version: %d", rec.Code)
	}
	// Backfilling the window on an old reading re-checks it.
	edited := f.do(capTok, ws, "PATCH", "/api/outcomes/"+o.ID+"/readings/"+ok.ID, protocol.EditOutcomeReadingRequest{ReadingWindowInput: protocol.ReadingWindowInput{WindowDays: 2}})
	if edited.Code != http.StatusOK {
		t.Fatalf("edit window: %d %s", edited.Code, edited.Body)
	}
	d = detail(o.ID)
	for _, rd := range d.Readings {
		if rd.ID == ok.ID && rd.Conformance != protocol.ReadingConformanceOff {
			t.Fatalf("re-checked reading = %+v", rd)
		}
	}
	if d.Outcome.Status != protocol.OutcomeRunning || *d.Outcome.Current != 366 {
		t.Fatalf("after re-check: %s %v, want running at 366 again", d.Outcome.Status, *d.Outcome.Current)
	}

	// 3. The captain proposes a definition change: a card, nothing changes until the owner approves.
	rec = f.do(capTok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{
		Definition:       &protocol.OutcomeDefinitionInput{Statistic: "p90", Window: "7d", Population: "merged MRs that ran Frontend typecheck, main", Source: "GitLab CI", MinSample: 50},
		DefinitionReason: "post-!2672 merges only; 14 days mixes the old pipeline",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("propose definition: %d %s", rec.Code, rec.Body)
	}
	if o = decode(rec.Body.Bytes()); o.DefinitionVersion != 1 || o.PendingDefinition == nil || o.PendingDefinition.Definition.Window.Days != 7 {
		t.Fatalf("pending definition = v%d %+v", o.DefinitionVersion, o.PendingDefinition)
	}
	// Agents can't decide it.
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/definition/decide", protocol.DecideOutcomeDefinitionRequest{Approve: true}); rec.Code != http.StatusForbidden {
		t.Fatalf("captain deciding its own definition: %d", rec.Code)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/definition/decide", protocol.DecideOutcomeDefinitionRequest{Approve: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve definition: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.DefinitionVersion != 2 || len(o.Definitions) != 2 || o.Definition.Window.Days != 7 || o.PendingDefinition != nil {
		t.Fatalf("after approval: v%d %+v %+v", o.DefinitionVersion, o.Definitions, o.PendingDefinition)
	}
	if o.Baseline != nil || o.Current != nil {
		t.Fatalf("v1 numbers still count under v2: baseline %v current %v", o.Baseline, o.Current)
	}
	// The first conforming reading under v2 is its baseline.
	v2, _ := record(210, protocol.ReadingWindowInput{WindowDays: 7, SampleSize: intPtr(60)}, now.Add(5*time.Minute))
	if v2.Conformance != protocol.ReadingConformanceOK || v2.DefinitionVersion != 2 {
		t.Fatalf("v2 reading = %+v", v2)
	}
	d = detail(o.ID)
	if d.Outcome.Baseline == nil || *d.Outcome.Baseline != 210 || *d.Outcome.Current != 210 || d.Outcome.Definitions[1].Baseline == nil {
		t.Fatalf("v2 baseline = %v current %v defs %+v", d.Outcome.Baseline, d.Outcome.Current, d.Outcome.Definitions)
	}
	// v1 readings stay in the history, marked with their version.
	v1 := 0
	for _, rd := range d.Readings {
		if rd.DefinitionVersion == 1 {
			v1++
		}
	}
	if v1 != 4 {
		t.Fatalf("v1 readings kept = %d, want 4", v1)
	}
	// A reading measured under v1 now is off-definition.
	stale, _ := record(220, protocol.ReadingWindowInput{WindowDays: 14, SampleSize: intPtr(300)}, now.Add(6*time.Minute))
	if stale.Conformance != protocol.ReadingConformanceOff {
		t.Fatalf("14-day reading under v2 = %+v", stale)
	}
	// Declining a change keeps the version.
	_ = f.do(capTok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{
		Definition: &protocol.OutcomeDefinitionInput{Statistic: "p50", Window: "7d", Source: "GitLab CI"},
	})
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/definition/decide", protocol.DecideOutcomeDefinitionRequest{Approve: false, Note: "keep p90"})
	if o = decode(rec.Body.Bytes()); o.DefinitionVersion != 2 || o.PendingDefinition != nil || o.Definition.Statistic != "p90" {
		t.Fatalf("declined: v%d %+v", o.DefinitionVersion, o.Definition)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)
}

// TestOutcomeCheckPromptFollowsDefinition (TON-192): the scheduled check says to measure as the
// definition says, with the window and sample, or to say it can't, and sets no pace.
func TestOutcomeCheckPromptFollowsDefinition(t *testing.T) {
	got := OutcomeCheckPrompt(protocol.Outcome{Code: "OC-7", Metric: "Flaky tests"})
	for _, want := range []string{
		"measure exactly as the outcome's definition says (window, statistic, population",
		"--window-start <t> --window-end <t> --n <n>",
		"If you can't measure it that way, say so instead of recording a number.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("check prompt missing %q:\n%s", want, got)
		}
	}
}

// TestOutcomeDefinitionReviewEdges (TON-192 review): a baseline set in the same update as a
// definition bump belongs to the new version; a proposal's rewritten definition reaches its Track
// goal card; a direct change withdraws a pending definition card and a stale one can't bump again;
// a backfill under an older version is checked against that version; a baseline with only a
// sample stays on the chart; rewriting a proposal's definition re-checks windowless readings.
func TestOutcomeDefinitionReviewEdges(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode: %v (%s)", err, raw)
		}
		return o
	}
	readings := func(id string) []protocol.OutcomeReading {
		t.Helper()
		var d protocol.OutcomeDetail
		_ = json.Unmarshal(f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+id, nil).Body.Bytes(), &d)
		return d.Readings
	}
	newCaptain := func() (protocol.Thread, string) {
		t.Helper()
		c := f.thread("workspace", true)
		tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, c.ID, "tu-rev-"+randomHex(3), "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return c, tok
	}
	def14 := &protocol.OutcomeDefinitionInput{Statistic: "p90", Window: "14d", Population: "merged MRs", MinSample: 100}

	// A baseline with only a sample (no window) is the approved baseline: unknown, not off.
	_, tok := newCaptain()
	base := 366.0
	o := decode(f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90", Unit: "s", Baseline: &base,
		Definition: def14, BaselineWindow: &protocol.ReadingWindowInput{SampleSize: intPtr(339)}}).Body.Bytes())
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil)
	if rs := readings(o.ID); len(rs) != 1 || rs[0].Conformance != protocol.ReadingConformanceUnknown {
		t.Fatalf("baseline with only n = %+v, want unknown", rs)
	}

	// A person's update that bumps the definition and sets a baseline: the baseline is v2's.
	rec := f.do(f.creatorTok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{
		Definition: &protocol.OutcomeDefinitionInput{Statistic: "p95", Window: "7d", Population: "merged MRs"}, Baseline: floatPtr(30),
	})
	o = decode(rec.Body.Bytes())
	if o.DefinitionVersion != 2 || len(o.Definitions) != 2 || o.Definitions[1].Baseline == nil || *o.Definitions[1].Baseline != 30 ||
		o.Definitions[0].Baseline == nil || *o.Definitions[0].Baseline != 366 {
		t.Fatalf("bump + baseline: v%d %+v", o.DefinitionVersion, o.Definitions)
	}

	// A backfill under v1 is checked against v1 (14 days, n ≥ 100), not v2.
	v := 360.0
	in := protocol.RecordOutcomeReadingRequest{Value: &v, DefinitionVersion: 1}
	in.WindowDays, in.SampleSize = 14, intPtr(300)
	var rd protocol.OutcomeReading
	_ = json.Unmarshal(f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", in).Body.Bytes(), &rd)
	if rd.DefinitionVersion != 1 || rd.Conformance != protocol.ReadingConformanceOK {
		t.Fatalf("v1 backfill = %+v, want ok under v1", rd)
	}

	// A stale definition card: the captain proposes, the owner changes it directly, the card is
	// withdrawn and can't bump the version again.
	_ = f.do(tok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{
		Definition: &protocol.OutcomeDefinitionInput{Statistic: "p90", Window: "14d", Population: "merged MRs"},
	})
	rec = f.do(f.creatorTok, ws, "PATCH", "/api/outcomes/"+o.ID, protocol.UpdateOutcomeRequest{
		Definition: &protocol.OutcomeDefinitionInput{Statistic: "p50", Window: "7d", Population: "merged MRs"},
	})
	if o = decode(rec.Body.Bytes()); o.DefinitionVersion != 3 || o.PendingDefinition != nil {
		t.Fatalf("direct change: v%d pending %+v, want v3 with the card withdrawn", o.DefinitionVersion, o.PendingDefinition)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/definition/decide", protocol.DecideOutcomeDefinitionRequest{Approve: true}); rec.Code != http.StatusConflict {
		t.Fatalf("deciding a withdrawn card: %d", rec.Code)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)

	// A proposal: the captain rewrites its definition; the Track goal card shows the new one, and a
	// reading recorded windowless under the old point-in-time definition is checked again.
	_, tok2 := newCaptain()
	p := decode(f.do(tok2, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Flaky tests", Definition: testOutcomeDefinition()}).Body.Bytes())
	nine := 9.0
	_ = f.do(tok2, ws, "POST", "/api/outcomes/"+p.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &nine})
	if rs := readings(p.ID); len(rs) != 1 || rs[0].Conformance != protocol.ReadingConformanceOK {
		t.Fatalf("point-in-time reading = %+v", rs)
	}
	_ = f.do(tok2, ws, "PATCH", "/api/outcomes/"+p.ID, protocol.UpdateOutcomeRequest{Definition: def14})
	if rs := readings(p.ID); rs[0].Conformance != protocol.ReadingConformanceOff {
		t.Fatalf("windowless reading after the definition became 14d = %+v, want off", rs[0])
	}
	reqs, _ := f.store.ListOutcomeRequests(ctx, p.ID)
	var card map[string]any
	for _, rq := range reqs {
		if rq.Kind == "track" && rq.State == "pending" {
			card, _ = rq.Payload["definition"].(map[string]any)
		}
	}
	if card == nil || card["statistic"] != "p90" {
		t.Fatalf("Track goal card definition = %+v, want the rewritten p90", card)
	}
}

func floatPtr(v float64) *float64 { return &v }
