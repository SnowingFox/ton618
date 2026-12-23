package billing_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

func TestSandboxUnits(t *testing.T) {
	cases := []struct {
		vcpu, mem int
		want      int64
	}{
		{0, 0, 1}, {1, 4096, 1}, {2, 4096, 2}, {4, 8192, 4}, {2, 16384, 4}, {1, 4097, 2}, {8, 16384, 8},
	}
	for _, c := range cases {
		if got := billing.SandboxUnits(c.vcpu, c.mem); got != c.want {
			t.Errorf("SandboxUnits(%d, %d) = %d, want %d", c.vcpu, c.mem, got, c.want)
		}
	}
}

func sandboxWindow(ws, sbx string, end time.Time, secs, micros int64) sandbox.SandboxUsage {
	return sandbox.SandboxUsage{WorkspaceID: ws, SandboxID: sbx, RequestID: "req_" + sbx, Seconds: secs, VCPU: 4, MemoryMB: 8192,
		Micros: micros, From: end.Add(-time.Duration(secs) * time.Second), To: end}
}

func sandboxEntries(t *testing.T, l *billing.Ledger, ws string) []billing.LedgerEntry {
	t.Helper()
	var out []billing.LedgerEntry
	for _, e := range ledger(t, l, ws) {
		if e.EntryType == billing.EntrySandboxTime {
			out = append(out, e)
		}
	}
	return out
}

// TestSandboxUsageDrawdown: included machine minutes first (rounded up over the sandbox's whole
// life, not per window), then the window's cost from included model credits, then balance.
func TestSandboxUsageDrawdown(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	clk := newClock(time.Now().UTC())
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	// 4 units (4 vCPU / 8 GiB). Two 20 s windows = 160 unit-seconds = 3 included minutes in
	// total (60 s windows would have been 2 + 2 if rounded per window).
	end := clk.Now()
	for i, w := range []int64{20, 20} {
		u := sandboxWindow(ws, "sbx_a", end.Add(time.Duration(i*20)*time.Second), w, 1_000)
		if err := cb.RecordSandboxUsage(ctx, u); err != nil {
			t.Fatalf("record window %d: %v", i, err)
		}
	}
	a := account(t, l, ws)
	if a.MachineMinutesUsed != 3 || a.ModelMicrosUsed != 0 || a.BalanceMicros != 0 {
		t.Fatalf("after included windows: minutes=%d model=%d balance=%d", a.MachineMinutesUsed, a.ModelMicrosUsed, a.BalanceMicros)
	}
	es := sandboxEntries(t, l, ws)
	if len(es) != 2 || es[0].Source != billing.SourceIncludedMinutes || es[0].MachineID != "sbx_a" {
		t.Fatalf("entries: %+v", es)
	}
	// Idempotent: the same window again changes nothing.
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_a", end, 20, 1_000)); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if got := len(sandboxEntries(t, l, ws)); got != 2 {
		t.Fatalf("replay wrote %d entries", got)
	}

	// Two included minutes left: a 60 s window needs 4; half its cost comes from model credits.
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 29998 WHERE workspace_id = $1`, ws)
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_b", end.Add(time.Minute), 60, 8_000)); err != nil {
		t.Fatalf("record split window: %v", err)
	}
	a = account(t, l, ws)
	if a.MachineMinutesUsed != 30_000 || a.ModelMicrosUsed != 4_000 {
		t.Fatalf("split window: minutes=%d model=%d", a.MachineMinutesUsed, a.ModelMicrosUsed)
	}
	var sawIncluded, sawModel bool
	for _, e := range sandboxEntries(t, l, ws) {
		if e.MachineID != "sbx_b" {
			continue
		}
		switch e.Source {
		case billing.SourceIncludedMinutes:
			sawIncluded = e.MachineMinutes == 2 && e.Quantity["seconds"] != nil
		case billing.SourceIncludedModel:
			// Window totals live on the first row only.
			sawModel = e.AmountMicros == -4_000 && e.Quantity["seconds"] == nil
		}
	}
	if !sawIncluded || !sawModel {
		t.Fatalf("split window rows: %+v", sandboxEntries(t, l, ws))
	}

	// Out of included model credits and balance: block policy clamps, overdraft goes negative.
	exec(t, store, `UPDATE billing_accounts SET model_micros_used = 20000000 WHERE workspace_id = $1`, ws)
	if _, err := l.TopUp(ctx, ws, 3_000, "test", billing.Actor{Kind: "user", ID: "admin"}, "topup-sbx"); err != nil {
		t.Fatalf("TopUp: %v", err)
	}
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_c", end.Add(2*time.Minute), 60, 5_000)); err != nil {
		t.Fatalf("record balance window: %v", err)
	}
	a = account(t, l, ws)
	if a.BalanceMicros != 0 || !a.OutOfCredits {
		t.Fatalf("block policy: %+v", a)
	}
	if got := balanceFromLedger(ledger(t, l, ws)); got != a.BalanceMicros {
		t.Fatalf("ledger balance %d != account %d", got, a.BalanceMicros)
	}
	if ok, code, _ := cb.AdmitSandbox(ctx, ws, ""); ok || code != protocol.CloudErrOutOfCredits {
		t.Fatalf("admit when out of credits: ok=%v code=%q", ok, code)
	}
	exec(t, store, `UPDATE billing_accounts SET out_of_credits_policy = 'allow_overdraft' WHERE workspace_id = $1`, ws)
	if ok, _, _ := cb.AdmitSandbox(ctx, ws, ""); !ok {
		t.Fatal("overdraft account refused")
	}
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_c", end.Add(3*time.Minute), 60, 5_000)); err != nil {
		t.Fatalf("record overdraft window: %v", err)
	}
	if a = account(t, l, ws); a.BalanceMicros != -5_000 {
		t.Fatalf("overdraft balance = %d", a.BalanceMicros)
	}
}

// TestSandboxAdmissionNotEnforced: a self-hosted server admits sandboxes with no credits and
// still meters them (without charging past what's there).
func TestSandboxAdmissionNotEnforced(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	l := newLedger(store, billing.Options{NotEnforced: true})
	cb := billing.NewCloudBilling(l)
	if ok, code, msg := cb.AdmitSandbox(ctx, ws, ""); !ok {
		t.Fatalf("self-hosted refused: %s %s", code, msg)
	}
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_free", time.Now().UTC(), 30, 700)); err != nil {
		t.Fatalf("record: %v", err)
	}
	es := sandboxEntries(t, l, ws)
	if len(es) != 1 || es[0].AmountMicros != 0 {
		t.Fatalf("free plan, not enforced: %+v", es)
	}
	if es[0].Quantity["outOfCredits"] != nil {
		t.Fatalf("not-enforced row flagged out of credits: %+v", es[0].Quantity)
	}
	if a := account(t, l, ws); a.BalanceMicros != 0 || a.OutOfCredits {
		t.Fatalf("account: %+v", a)
	}
	// Enforced server, Free plan, no balance: refused.
	l2 := newLedger(store, billing.Options{})
	if ok, code, _ := billing.NewCloudBilling(l2).AdmitSandbox(ctx, ws, ""); ok || code != protocol.CloudErrOutOfCredits {
		t.Fatalf("enforced free: ok=%v code=%q", ok, code)
	}
	// A nil ledger admits and bills nothing.
	if ok, _, _ := billing.NewCloudBilling(nil).AdmitSandbox(ctx, ws, ""); !ok {
		t.Fatal("nil ledger refused")
	}
}

// TestUsageSummaryCloudBlock: the Cloud block appears only while Cloud is on, sums seconds and
// cost once per window, counts sandboxes started in the range and reports included machine minutes.
func TestUsageSummaryCloudBlock(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	now := time.Now().UTC().Truncate(time.Hour).Add(30 * time.Minute)
	clk := newClock(now)
	l := newLedger(store, billing.Options{Now: clk.Now})
	cb := billing.NewCloudBilling(l)
	if _, err := l.ChangePlan(ctx, ws, billing.PlanLite, billing.Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatalf("ChangePlan: %v", err)
	}
	// Sandbox rows + events so "started in range" counts them.
	for _, id := range []string{"sbx_s1", "sbx_s2"} {
		exec(t, store, `INSERT INTO cloud_sandboxes (id, request_id, workspace_id, kind, state, requested_at)
			VALUES ($1, $2, $3, 'thread', 'running', $4)`, id+"-"+ws, "req_"+id+"-"+ws, ws, now.Add(-time.Hour))
		exec(t, store, `INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, at) VALUES ($1, $2, 'created', $3)`,
			id+"-"+ws, ws, now.Add(-50*time.Minute))
	}
	// One included window and one that splits across included minutes and model credits.
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_s1-"+ws, now.Add(-10*time.Minute), 60, 2_000)); err != nil {
		t.Fatalf("record 1: %v", err)
	}
	exec(t, store, `UPDATE billing_accounts SET machine_minutes_used = 29998 WHERE workspace_id = $1`, ws)
	if err := cb.RecordSandboxUsage(ctx, sandboxWindow(ws, "sbx_s2-"+ws, now.Add(-5*time.Minute), 60, 8_000)); err != nil {
		t.Fatalf("record 2: %v", err)
	}

	q := billing.SummaryQuery{From: now.Add(-2 * time.Hour), To: now.Add(time.Minute)}
	s, err := l.UsageSummary(ctx, ws, q)
	if err != nil {
		t.Fatalf("UsageSummary: %v", err)
	}
	if s.Cloud != nil {
		t.Fatalf("Cloud block while Cloud is off: %+v", s.Cloud)
	}
	// Cloud credits count as billed either way (sandbox time drawn from model credits).
	if s.Totals.MachineBilledMicros != 4_000 || s.Totals.BilledMicros != 4_000 {
		t.Fatalf("billed: %+v", s.Totals)
	}
	var cloudSeries *billing.SummarySeries
	for i := range s.Splits.Model {
		if s.Splits.Model[i].Key == billing.SplitMachines {
			cloudSeries = &s.Splits.Model[i]
		}
	}
	if cloudSeries == nil || cloudSeries.Label != "Cloud" {
		t.Fatalf("model split: %+v", s.Splits.Model)
	}

	l.SetCloudEnabled(func(string) bool { return true })
	s, err = l.UsageSummary(ctx, ws, q)
	if err != nil {
		t.Fatalf("UsageSummary (cloud on): %v", err)
	}
	c := s.Cloud
	if c == nil {
		t.Fatal("no Cloud block while Cloud is on")
	}
	if c.Seconds != 120 || c.Micros != 10_000 || c.Sandboxes != 2 {
		t.Fatalf("cloud totals: %+v", c)
	}
	if len(c.SecondsSeries) != len(s.Buckets) || len(c.MicrosSeries) != len(s.Buckets) {
		t.Fatalf("series not aligned: %d/%d vs %d buckets", len(c.SecondsSeries), len(c.MicrosSeries), len(s.Buckets))
	}
	var sumS, sumM int64
	for i := range c.SecondsSeries {
		sumS += c.SecondsSeries[i]
		sumM += c.MicrosSeries[i]
	}
	if sumS != 120 || sumM != 10_000 {
		t.Fatalf("series sums: %d %d", sumS, sumM)
	}
	if c.IncludedSeconds != 30_000*60 || c.IncludedRemaining != 0 {
		t.Fatalf("included: %+v", c)
	}
	// A range before any usage: zero block, still present.
	s, err = l.UsageSummary(ctx, ws, billing.SummaryQuery{From: now.Add(-72 * time.Hour), To: now.Add(-48 * time.Hour)})
	if err != nil {
		t.Fatalf("UsageSummary (empty range): %v", err)
	}
	if s.Cloud == nil || s.Cloud.Seconds != 0 || s.Cloud.Sandboxes != 0 {
		t.Fatalf("empty range cloud: %+v", s.Cloud)
	}
}

func TestBuildCloudUsagePure(t *testing.T) {
	starts := billing.BucketStarts(at(0), at(3), billing.SummaryBucketHour, time.UTC)
	rows := []db.CloudUsageRow{{Hour: at(0), Seconds: 60, Micros: 100}, {Hour: at(2), Seconds: 30, Micros: 50}, {Hour: at(5), Seconds: 999}}
	acct := db.BillingAccount{MachineMinutesUsed: 100}
	c := billing.BuildCloudUsage(starts, at(3), rows, 3, acct, plan)
	if c.Seconds != 90 || c.Micros != 150 || c.Sandboxes != 3 {
		t.Fatalf("totals: %+v", c)
	}
	if c.SecondsSeries[0] != 60 || c.SecondsSeries[1] != 0 || c.SecondsSeries[2] != 30 {
		t.Fatalf("series: %v", c.SecondsSeries)
	}
	if c.IncludedSeconds != 30_000*60 || c.IncludedRemaining != 29_900*60 {
		t.Fatalf("included: %+v", c)
	}
}
