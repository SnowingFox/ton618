package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// testDSN returns the telemetry test database URL. Tests only run against databases whose
// name contains "_test_", so they never create or drop anything else.
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("TON618_TELEMETRY_DATABASE_URL")
	if dsn == "" {
		main := os.Getenv("DATABASE_URL")
		if main == "" {
			t.Skip("DATABASE_URL / TON618_TELEMETRY_DATABASE_URL not set; skipping telemetry database tests")
		}
		dsn = config.DeriveTelemetryDSN(main)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse telemetry dsn: %v", err)
	}
	if !strings.Contains(cfg.Database, "_test_") {
		t.Skipf("telemetry test database %q is not a *_test_* database; skipping", cfg.Database)
	}
	return dsn
}

// dropTestDatabase drops the *_test_* database named in dsn (if it exists).
func dropTestDatabase(t *testing.T, dsn string) bool {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || !strings.Contains(cfg.Database, "_test_") {
		t.Fatalf("refusing to drop %q", cfg.Database)
	}
	name := cfg.Database
	cfg.Database = "postgres"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
		return false
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
		t.Fatalf("drop %s: %v", name, err)
	}
	return true
}

var storeOnce struct {
	done  bool
	store *Store
	err   error
}

// openTestStore opens the shared test store. The first call drops and re-creates the
// database to exercise Open's auto-create path.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := testDSN(t)
	if !storeOnce.done {
		storeOnce.done = true
		dropTestDatabase(t, dsn)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		storeOnce.store, storeOnce.err = Open(ctx, dsn)
	}
	if storeOnce.err != nil {
		t.Fatalf("Open telemetry store: %v", storeOnce.err)
	}
	return storeOnce.store
}

func TestMain(m *testing.M) {
	code := m.Run()
	if storeOnce.store != nil {
		storeOnce.store.Close()
	}
	os.Exit(code)
}

func truncateAll(t *testing.T, s *Store) {
	t.Helper()
	_, err := s.pool.Exec(context.Background(), `TRUNCATE events, spans, machine_metrics, gateway_requests, audit_log, runs RESTART IDENTITY`)
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func TestOpenCreatesDatabaseAndMigrationsAreIdempotent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if !strings.Contains(s.Database(), "_test_") {
		t.Fatalf("unexpected database %q", s.Database())
	}
	for i := 0; i < 2; i++ {
		if err := s.Migrate(ctx); err != nil {
			t.Fatalf("Migrate #%d: %v", i+2, err)
		}
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("schema_migrations rows = %d, err %v", n, err)
	}
	for _, tbl := range []string{"events", "spans", "machine_metrics", "gateway_requests", "audit_log", "runs"} {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+tbl).Scan(&exists); err != nil || !exists {
			t.Fatalf("table %s missing (err %v)", tbl, err)
		}
	}
	// Re-opening an existing database works too (no CREATE DATABASE).
	s2, err := Open(ctx, testDSN(t))
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	s2.Close()
}

func TestPGSinkWritesAllKinds(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	ctx := context.Background()
	sink := NewPGSink(s, PGSinkOptions{BatchSize: 3, FlushInterval: time.Hour, Logger: quietLogger()})
	now := time.Now().UTC().Truncate(time.Millisecond)
	tid, sid := NewTraceID(), NewSpanID()

	sink.Event(Event{ID: "ev-1", Type: "machine.error", Source: "controller", Time: now, WorkspaceID: "ws", MachineID: "m1", Severity: "error",
		Data: map[string]any{"error": "bad\x00byte"}})
	sink.Event(Event{ID: "ev-1", Type: "duplicate is ignored", Time: now})
	sink.Span(Span{TraceID: tid, SpanID: sid, Name: "machine.wake", Start: now.Add(-1500 * time.Millisecond), End: now, Status: "error", StatusMsg: "x", MachineID: "m1"})
	sink.Metric(MetricSample{Time: now, MachineID: "m1", NodeID: "machine-m1", CPUPercent: 12.5, MemUsedBytes: 1 << 30, Processes: 7, OOMKills: 1})
	sink.Gateway(GatewayRequest{ID: "g1", Time: now, WorkspaceID: "ws", Route: "official", Model: "sonnet", Status: 200, Stream: true, LatencyMS: 900, CostMicros: 4200, InputTokens: 10})
	sink.Audit(AuditEntry{Time: now, WorkspaceID: "ws", ActorKind: "user", ActorID: "u1", Action: "api_key.create", Resource: "key-1", Outcome: "weird", Detail: map[string]any{"name": "ci"}})
	sink.Run(Run{TurnID: "turn-1", ThreadID: "th", ThreadTitle: "first", Status: "running", StartedAt: now, WorkspaceID: "ws"})
	dur := int64(5000)
	sink.Run(Run{TurnID: "turn-1", Status: "completed", StartedAt: now, CompletedAt: &now, DurationMS: &dur})
	sink.Run(Run{TurnID: "turn-1", Status: "running", StartedAt: now}) // late "running" must not regress status
	if err := sink.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := sink.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}

	count := func(tbl string) int {
		var n int
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM `+tbl).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		return n
	}
	for tbl, want := range map[string]int{"events": 1, "spans": 1, "machine_metrics": 1, "gateway_requests": 1, "audit_log": 1, "runs": 1} {
		if got := count(tbl); got != want {
			t.Fatalf("%s rows = %d, want %d", tbl, got, want)
		}
	}
	var durMS float64
	if err := s.pool.QueryRow(ctx, `SELECT duration_ms FROM spans`).Scan(&durMS); err != nil || durMS != 1500 {
		t.Fatalf("span duration_ms = %v err %v", durMS, err)
	}
	var status, title, outcome string
	var runDur *int64
	if err := s.pool.QueryRow(ctx, `SELECT status, thread_title, duration_ms FROM runs WHERE turn_id = 'turn-1'`).Scan(&status, &title, &runDur); err != nil {
		t.Fatal(err)
	}
	if status != "completed" || title != "first" || runDur == nil || *runDur != 5000 {
		t.Fatalf("run upsert merged wrongly: status=%s title=%q dur=%v", status, title, runDur)
	}
	if err := s.pool.QueryRow(ctx, `SELECT outcome FROM audit_log`).Scan(&outcome); err != nil || outcome != "error" {
		t.Fatalf("audit outcome = %q err %v", outcome, err)
	}
	if st := sink.Stats(); st.Written != 9 || st.Failed != 0 {
		t.Fatalf("sink stats %+v", st)
	}
}

func TestTracerPersistsTraceAndRun(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	ctx := context.Background()
	sink := NewPGSink(s, PGSinkOptions{Logger: quietLogger()})
	tr := NewTracer(sink)
	tr.MachineForTarget = func(context.Context, string) string { return "mach-9" }
	tr.TargetKind = func(context.Context, string) string { return "local" }

	thread := protocol.Thread{ID: "th-9", WorkspaceID: "ws", TargetID: "tgt", Title: "Ship it", Harness: "codex", ModelKey: "gpt-5"}
	traceID, span, finish := tr.StartTurn(thread, "turn-9")
	span(SpanMachineEnsureReady, time.Now().Add(-2*time.Second), nil, map[string]any{"machineId": "mach-9"})
	span(SpanHarnessStart, time.Now().Add(-5*time.Millisecond), nil, nil)
	finish("completed", "")
	if err := sink.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	defer sink.Close(ctx)

	q := NewQuery(s)
	runs, err := q.Runs(ctx, "ws", RunFilter{})
	if err != nil || len(runs) != 1 {
		t.Fatalf("Runs: %+v err %v", runs, err)
	}
	r := runs[0]
	if r.TurnID != "turn-9" || r.TraceID != traceID || r.MachineID != "mach-9" || r.Status != "completed" || r.TargetKind != "local" || r.Harness != "codex" || r.Model != "gpt-5" {
		t.Fatalf("unexpected run %+v", r)
	}
	if r.WakeMS == nil || *r.WakeMS < 1900 || r.DurationMS == nil {
		t.Fatalf("wakeMs/durationMs missing: %+v", r)
	}

	trace, err := q.Trace(ctx, "ws", "turn-9")
	if err != nil {
		t.Fatalf("Trace: %v", err)
	}
	if trace.TraceID != traceID || len(trace.Spans) != 3 {
		t.Fatalf("expected 3 spans in trace, got %+v", trace)
	}
	var root TraceSpan
	for _, sp := range trace.Spans {
		if sp.ParentSpanID == "" {
			root = sp
		}
	}
	if root.Name != SpanTurn {
		t.Fatalf("root span missing: %+v", trace.Spans)
	}
	for _, sp := range trace.Spans {
		if sp.SpanID != root.SpanID && sp.ParentSpanID != root.SpanID {
			t.Fatalf("span %s not a child of root", sp.Name)
		}
	}
	if len(trace.Events) != 2 || trace.Events[0].Type != EventRunStarted || trace.Events[1].Type != EventRunCompleted {
		t.Fatalf("expected run.started + run.completed events, got %+v", trace.Events)
	}
	// Lookup by trace id works too; unknown ids are not found.
	if tr2, err := q.Trace(ctx, "ws", traceID); err != nil || tr2.TurnID != "turn-9" {
		t.Fatalf("Trace by trace id: %+v %v", tr2, err)
	}
	if _, err := q.Trace(ctx, "ws", "nope"); err != ErrNoTrace {
		t.Fatalf("expected ErrNoTrace, got %v", err)
	}
	if _, err := q.Trace(ctx, "other-ws", "turn-9"); err != ErrNoTrace {
		t.Fatalf("trace leaked across workspaces: %v", err)
	}
}

func TestRetentionDeletesOldRows(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	old, recent := now.AddDate(0, 0, -40), now.Add(-time.Hour)
	oldMetric := now.AddDate(0, 0, -8)
	w := &batch{}
	for i, at := range []time.Time{old, recent} {
		w.add(Event{ID: fmt.Sprintf("e%d", i), Type: "x", Time: at})
		w.add(Span{TraceID: NewTraceID(), SpanID: NewSpanID(), Name: "s", Start: at, End: at})
		w.add(GatewayRequest{ID: fmt.Sprintf("g%d", i), Time: at})
		w.add(AuditEntry{Time: at, Action: "a"})
		w.add(Run{TurnID: fmt.Sprintf("r%d", i), StartedAt: at})
	}
	w.add(MetricSample{Time: oldMetric, MachineID: "m"}) // older than 7d: metrics retention
	w.add(MetricSample{Time: recent, MachineID: "m"})
	if err := s.writeBatch(ctx, w); err != nil {
		t.Fatalf("seed: %v", err)
	}
	res, err := s.ApplyRetention(ctx, 30)
	if err != nil {
		t.Fatalf("ApplyRetention: %v", err)
	}
	want := RetentionResult{Events: 1, Spans: 1, Metrics: 1, Gateway: 1, Audit: 1, Runs: 1}
	if res != want {
		t.Fatalf("deleted %+v, want %+v", res, want)
	}
	for _, tbl := range []string{"events", "spans", "machine_metrics", "gateway_requests", "audit_log", "runs"} {
		var n int
		_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM `+tbl).Scan(&n)
		if n != 1 {
			t.Fatalf("%s: %d rows left, want 1", tbl, n)
		}
	}
}

// seedAdmin writes a fixed data set relative to now for the query tests.
func seedAdmin(t *testing.T, s *Store, now time.Time) {
	t.Helper()
	b := &batch{}
	ms := func(v int64) *int64 { return &v }
	// 10 runs in the last 10 hours: durations 1000..10000ms; 7 completed, 2 failed, 1 cancelled.
	for i := 0; i < 10; i++ {
		started := now.Add(-time.Duration(i)*time.Hour - 30*time.Minute)
		completed := started.Add(time.Duration(i+1) * time.Second)
		status := "completed"
		code := ""
		switch i {
		case 3, 6:
			status, code = "failed", "machine_unavailable"
		case 8:
			status = "cancelled"
		}
		r := Run{TurnID: fmt.Sprintf("turn-%02d", i), ThreadID: "th-1", ThreadTitle: "Thread", WorkspaceID: "ws", Harness: "claude-code", Model: "sonnet",
			TargetKind: "local", Status: status, StartedAt: started, CompletedAt: &completed, DurationMS: ms(int64((i + 1) * 1000)),
			StartupMS: ms(int64(100 * (i + 1))), TraceID: NewTraceID(), ErrorCode: code, CostMicros: ms(1000)}
		if i < 4 {
			r.MachineID = "mach-a"
			r.WakeMS = ms(int64(2000 + i*1000)) // 2000, 3000, 4000, 5000
		}
		b.add(r)
	}
	// Another workspace's run must never show up.
	b.add(Run{TurnID: "other-turn", WorkspaceID: "ws-other", Status: "failed", ErrorCode: "secret", StartedAt: now.Add(-time.Hour)})
	// An old run outside the 24h window.
	b.add(Run{TurnID: "turn-old", WorkspaceID: "ws", Status: "completed", StartedAt: now.Add(-72 * time.Hour), DurationMS: ms(99_000)})

	// Gateway: 4 requests (1 error) in the last 2h; turn-00 is metered here so its cost comes from the gateway.
	for i, lat := range []int64{100, 200, 300, 400} {
		g := GatewayRequest{ID: fmt.Sprintf("gw-%d", i), Time: now.Add(-time.Duration(i+1) * 10 * time.Minute), WorkspaceID: "ws", PrincipalKind: "turn",
			Route: "official", Endpoint: "/v1/messages", Model: "sonnet", Status: 200, LatencyMS: lat, CostMicros: 2500}
		if i == 0 {
			g.TurnID = "turn-00"
			g.APIKeyID = "key-1"
		}
		if i == 3 {
			g.Status, g.Error = 502, "upstream"
		}
		b.add(g)
	}
	// Lifecycle events.
	evs := []Event{
		{Type: EventCheckpointCommitted, MachineID: "mach-a", Data: map[string]any{"sizeBytes": 1000}},
		{Type: EventCheckpointCommitted, MachineID: "mach-a", Data: map[string]any{"sizeBytes": 3000}},
		{Type: EventCheckpointFailed, MachineID: "mach-a", Severity: "error", Data: map[string]any{"phase": "capture", "error": "disk full"}},
		{Type: EventCheckpointRestored, MachineID: "mach-a"},
		{Type: EventCheckpointRestoreFailed, MachineID: "mach-a", Severity: "error", Data: map[string]any{"error": "bundle"}},
		{Type: EventCheckpointRestored, MachineID: "mach-a"},
		{Type: EventCheckpointRestored, MachineID: "mach-a"},
		{Type: EventPrebuildReady},
		{Type: EventPrebuildFailed, Severity: "error"},
		{Type: EventMachineCreated, MachineID: "mach-a", Data: map[string]any{"prebuildId": "pb-1"}},
		{Type: EventMachineCreated, MachineID: "mach-b"},
		{Type: EventMachineWaking, MachineID: "mach-a"},
		{Type: EventMachineWaking, MachineID: "mach-a"},
		{Type: EventMachineSleep, MachineID: "mach-a"},
		{Type: EventMachineError, MachineID: "mach-b", Severity: "error", Data: map[string]any{"error": "boot timeout"}},
		{Type: EventMachineError, MachineID: "mach-b", Severity: "error", Data: map[string]any{"error": "daemon never connected"}},
		{Type: EventMachineOOM, MachineID: "mach-a", Data: map[string]any{"count": 2}},
		{Type: EventNodeDisconnected, MachineID: "mach-a"},
		{Type: "reconciler.orphan_destroyed"},
		{Type: "reconciler.state_fixed", MachineID: "mach-b"},
	}
	for i, ev := range evs {
		ev.ID = fmt.Sprintf("ev-%02d", i)
		ev.Source = "controller"
		ev.WorkspaceID = "ws"
		ev.Time = now.Add(-time.Duration(len(evs)-i) * time.Minute)
		if ev.Severity == "" {
			ev.Severity = "info"
		}
		b.add(ev)
	}
	b.add(Event{ID: "ev-platform", Type: EventServerStarted, Source: "server", Time: now.Add(-30 * time.Second), Severity: "info"})
	b.add(Event{ID: "ev-other", Type: "machine.error", WorkspaceID: "ws-other", MachineID: "x", Severity: "error", Time: now.Add(-time.Minute)})
	// Lifecycle spans: 3 machine.wake spans (1 failed).
	tid := NewTraceID()
	for i, d := range []time.Duration{time.Second, 2 * time.Second, 10 * time.Second} {
		sp := Span{TraceID: tid, SpanID: NewSpanID(), Name: "machine.wake", Start: now.Add(-time.Hour), End: now.Add(-time.Hour + d), Status: "ok", WorkspaceID: "ws", MachineID: "mach-a"}
		if i == 2 {
			sp.Status = "error"
		}
		b.add(sp)
	}
	// Metrics: mach-a samples with a cumulative OOM counter 0 → 1 → 3.
	for i, oom := range []int64{0, 1, 3} {
		b.add(MetricSample{Time: now.Add(-time.Duration(30-i*10) * time.Minute), MachineID: "mach-a", NodeID: "machine-mach-a", CPUPercent: float64(10 * (i + 1)), MemUsedBytes: int64(i+1) << 20, OOMKills: oom})
	}
	// Audit.
	for i, a := range []string{"api_key.create", "api_key.revoke", "credential.mint", "grant.create"} {
		b.add(AuditEntry{Time: now.Add(-time.Duration(10-i) * time.Minute), WorkspaceID: "ws", ActorKind: "user", ActorID: "u1", Action: a, Resource: "r", Outcome: "allowed"})
	}
	b.add(AuditEntry{Time: now.Add(-time.Minute), WorkspaceID: "ws-other", Action: "api_key.create", Outcome: "allowed"})
	if err := s.writeBatch(context.Background(), b); err != nil {
		t.Fatalf("seed admin data: %v", err)
	}
}

// pctCont reproduces percentile_cont over a sorted slice.
func pctCont(sorted []float64, p float64) float64 {
	pos := p * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

func TestAdminOverviewAggregates(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	now := time.Now().UTC()
	seedAdmin(t, s, now)
	q := NewQuery(s)
	q.MachineCounts = func(ctx context.Context, ws string) (map[string]int, int, int, int) {
		return map[string]int{"active": 1, "sleeping": 2}, 3, 4, 128
	}
	var billedRange time.Duration
	q.BillingTotals = func(ctx context.Context, ws string, from, to time.Time) (int64, int64, int64) {
		billedRange = to.Sub(from)
		return 60, 100_000, 7_500
	}
	ov, err := q.Overview(context.Background(), "ws", "24h", 24*time.Hour)
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.Range != "24h" || ov.Machines.Total != 3 || ov.Machines.ByStatus["sleeping"] != 2 || ov.Machines.AwakeMemoryGB != 4 || ov.Machines.MemoryCapGB != 128 {
		t.Fatalf("machines: %+v", ov.Machines)
	}
	if ov.Billing != (OverviewBilling{MachineMinutes: 60, MachineMicros: 100_000, ModelMicros: 7_500}) || billedRange != 24*time.Hour {
		t.Fatalf("billing: %+v", ov.Billing)
	}
	r := ov.Runs
	if r.Total != 10 || r.Completed != 7 || r.Failed != 2 || r.Cancelled != 1 {
		t.Fatalf("runs counts: %+v", r)
	}
	if math.Abs(r.SuccessRate-7.0/9.0) > 0.0001 {
		t.Fatalf("successRate = %v", r.SuccessRate)
	}
	durs := []float64{1000, 2000, 3000, 4000, 5000, 6000, 7000, 8000, 9000, 10000}
	if r.DurationMS.Count != 10 || r.DurationMS.P50 != round1(pctCont(durs, 0.5)) || r.DurationMS.P95 != round1(pctCont(durs, 0.95)) || r.DurationMS.P99 != round1(pctCont(durs, 0.99)) {
		t.Fatalf("duration percentiles: %+v (want p50=%v p95=%v p99=%v)", r.DurationMS, pctCont(durs, .5), pctCont(durs, .95), pctCont(durs, .99))
	}
	wakes := []float64{2000, 3000, 4000, 5000}
	if ov.WakeMS.Count != 4 || ov.WakeMS.P50 != 3500 || ov.WakeMS.P95 != round1(pctCont(wakes, 0.95)) {
		t.Fatalf("wake percentiles: %+v", ov.WakeMS)
	}
	if ov.ColdStartMS.Count != 10 || ov.ColdStartMS.P50 != 550 {
		t.Fatalf("cold start: %+v", ov.ColdStartMS)
	}
	g := ov.Gateway
	if g.Requests != 4 || g.ErrorRate != 0.25 || g.CostMicros != 10_000 || g.LatencyMS.P50 != 250 || g.LatencyMS.Count != 4 {
		t.Fatalf("gateway: %+v", g)
	}
	c := ov.Checkpoint
	if c.Count != 3 || c.Failed != 1 || c.AvgSizeBytes != 2000 || c.RestoreSuccessRate != 0.75 {
		t.Fatalf("checkpoint: %+v", c)
	}
	if ov.Prebuild != (OverviewPrebuild{HitRate: 0.5, Ready: 1, Failed: 1}) {
		t.Fatalf("prebuild: %+v", ov.Prebuild)
	}
	if len(ov.Errors) != 5 {
		t.Fatalf("expected 5 error events in ws, got %d: %+v", len(ov.Errors), ov.Errors)
	}
	for _, e := range ov.Errors {
		if e.WorkspaceID == "ws-other" || e.Severity != "error" {
			t.Fatalf("bad error event %+v", e)
		}
	}
	if !ov.Errors[0].Time.After(ov.Errors[len(ov.Errors)-1].Time) {
		t.Fatal("errors not newest first")
	}

	// Hourly series for 24h: 25 buckets (both ends inclusive), contiguous, sums match.
	if len(ov.Series) != 25 {
		t.Fatalf("expected 25 hourly buckets, got %d", len(ov.Series))
	}
	var runs, fails, gw, cost int64
	var prev time.Time
	for i, p := range ov.Series {
		ts, err := time.Parse(time.RFC3339, p.T)
		if err != nil || ts.Minute() != 0 || ts.Second() != 0 || ts.Location() != time.UTC {
			t.Fatalf("bucket %q not an hour boundary in UTC (%v)", p.T, err)
		}
		if i > 0 && ts.Sub(prev) != time.Hour {
			t.Fatalf("buckets not contiguous at %d", i)
		}
		prev = ts
		runs += p.Runs
		fails += p.Failures
		gw += p.GatewayRequests
		cost += p.CostMicros
	}
	if runs != 10 || fails != 2 || gw != 4 {
		t.Fatalf("series sums runs=%d fails=%d gw=%d", runs, fails, gw)
	}
	// 4 gateway requests (10_000) + 9 harness-cost runs (turn-00 is metered by the gateway).
	if cost != 10_000+9*1000 {
		t.Fatalf("series cost = %d", cost)
	}
	// mach-a reports metrics 10–30 minutes ago, so it is awake in the bucket(s) covering that
	// window — the current hour, or the previous one when the test runs early in an hour.
	metricsBucket := now.Add(-10 * time.Minute).UTC().Truncate(time.Hour).Format(time.RFC3339)
	var awakeIn *OverviewSeriesPoint
	for i := range ov.Series {
		if ov.Series[i].T == metricsBucket {
			awakeIn = &ov.Series[i]
		}
	}
	if awakeIn == nil || awakeIn.AwakeMachines != 1 {
		t.Fatalf("expected mach-a awake in bucket %s, got %+v", metricsBucket, awakeIn)
	}

	// Daily series for 7d: 8 buckets at midnight UTC.
	ov7, err := q.Overview(context.Background(), "ws", "7d", 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov7.Series) != 8 {
		t.Fatalf("expected 8 daily buckets, got %d", len(ov7.Series))
	}
	var runs7 int64
	for _, p := range ov7.Series {
		ts, _ := time.Parse(time.RFC3339, p.T)
		if ts.Hour() != 0 || ts.Minute() != 0 {
			t.Fatalf("daily bucket %q not midnight UTC", p.T)
		}
		runs7 += p.Runs
	}
	if runs7 != 11 || ov7.Runs.Total != 11 {
		t.Fatalf("7d runs = %d / %d, want 11 (incl. the 72h-old run)", runs7, ov7.Runs.Total)
	}

	// Empty range: rates take their neutral values, percentiles are zero.
	empty, err := q.Overview(context.Background(), "nobody", "1h", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Runs.Total != 0 || empty.Runs.SuccessRate != 1 || empty.Runs.DurationMS != (Percentiles{}) || empty.Gateway.ErrorRate != 0 || empty.Checkpoint.RestoreSuccessRate != 1 {
		t.Fatalf("empty overview: %+v", empty)
	}
}

func TestAdminListsFiltersAndCursors(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	now := time.Now().UTC()
	seedAdmin(t, s, now)
	q := NewQuery(s)
	ctx := context.Background()

	// Events: workspace scoping includes platform events, excludes other workspaces.
	all, err := q.Events(ctx, "ws", EventFilter{Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 21 {
		t.Fatalf("events = %d, want 21 (20 ws + server.started)", len(all))
	}
	if all[0].Type != EventServerStarted {
		t.Fatalf("newest event should be server.started, got %s", all[0].Type)
	}
	machineEvs, _ := q.Events(ctx, "ws", EventFilter{Type: "machine.*"})
	for _, e := range machineEvs {
		if !strings.HasPrefix(e.Type, "machine.") {
			t.Fatalf("prefix filter leaked %s", e.Type)
		}
	}
	if len(machineEvs) != 8 {
		t.Fatalf("machine.* events = %d, want 8", len(machineEvs))
	}
	errs, _ := q.Events(ctx, "ws", EventFilter{Severity: "error", MachineID: "mach-b"})
	if len(errs) != 2 {
		t.Fatalf("mach-b errors = %d", len(errs))
	}
	// Cursor pagination walks every event exactly once.
	seen := map[string]bool{}
	before := ""
	for page := 0; page < 10; page++ {
		evs, err := q.Events(ctx, "ws", EventFilter{Limit: 6, Before: before})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, e := range evs {
			if seen[e.ID] {
				t.Fatalf("event %s returned twice", e.ID)
			}
			seen[e.ID] = true
		}
		if len(evs) < 6 {
			break
		}
		before = evs[len(evs)-1].ID
	}
	if len(seen) != 21 {
		t.Fatalf("pagination saw %d events, want 21", len(seen))
	}
	if byTime, err := q.Events(ctx, "ws", EventFilter{Before: now.Add(-10 * time.Minute).Format(time.RFC3339Nano), Limit: 500}); err != nil || len(byTime) != 10 {
		t.Fatalf("time cursor: %d %v", len(byTime), err)
	}
	if _, err := q.Events(ctx, "ws", EventFilter{Before: "missing-id"}); err == nil || !strings.Contains(err.Error(), "invalid cursor") {
		t.Fatalf("expected invalid cursor, got %v", err)
	}
	mev, err := q.MachineEvents(ctx, "mach-a", 3)
	if err != nil || len(mev) != 3 || mev[0].MachineID != "mach-a" {
		t.Fatalf("MachineEvents: %+v %v", mev, err)
	}

	// Runs.
	failed, _ := q.Runs(ctx, "ws", RunFilter{Status: "failed"})
	if len(failed) != 2 || failed[0].ErrorCode != "machine_unavailable" {
		t.Fatalf("failed runs: %+v", failed)
	}
	page1, _ := q.Runs(ctx, "ws", RunFilter{Limit: 4})
	page2, _ := q.Runs(ctx, "ws", RunFilter{Limit: 4, Before: page1[3].TurnID})
	if len(page1) != 4 || len(page2) != 4 || page2[0].TurnID != "turn-04" || page1[0].TurnID != "turn-00" {
		t.Fatalf("run pages: %v / %v", ids(page1), ids(page2))
	}
	if page1[0].CostMicros == nil || *page1[0].CostMicros != 2500 {
		t.Fatalf("turn-00 cost should come from the gateway (2500), got %v", page1[0].CostMicros)
	}
	if page1[1].CostMicros == nil || *page1[1].CostMicros != 1000 {
		t.Fatalf("turn-01 cost should fall back to harness cost, got %v", page1[1].CostMicros)
	}
	for _, r := range append(page1, page2...) {
		if r.TurnID == "other-turn" {
			t.Fatal("run from another workspace leaked")
		}
	}

	// Gateway and audit.
	gw, _ := q.GatewayRequests(ctx, "ws", GatewayFilter{APIKeyID: "key-1"})
	if len(gw) != 1 || gw[0].ID != "gw-0" || !gw[0].Time.Before(now) {
		t.Fatalf("gateway by key: %+v", gw)
	}
	gwAll, _ := q.GatewayRequests(ctx, "ws", GatewayFilter{Limit: 2})
	gwNext, _ := q.GatewayRequests(ctx, "ws", GatewayFilter{Limit: 2, Before: gwAll[1].ID})
	if len(gwAll) != 2 || len(gwNext) != 2 || gwNext[0].ID != "gw-2" {
		t.Fatalf("gateway pages: %+v %+v", gwAll, gwNext)
	}
	audit, _ := q.Audit(ctx, "ws", AuditFilter{Action: "api_key.*"})
	if len(audit) != 2 || audit[0].Action != "api_key.revoke" || audit[0].ID <= audit[1].ID {
		t.Fatalf("audit prefix: %+v", audit)
	}
	auditPage, _ := q.Audit(ctx, "ws", AuditFilter{Before: fmt.Sprint(audit[0].ID)})
	if len(auditPage) != 1 || auditPage[0].Action != "api_key.create" {
		t.Fatalf("audit cursor: %+v", auditPage)
	}
	if _, err := q.Audit(ctx, "ws", AuditFilter{Before: "x"}); err == nil {
		t.Fatal("expected invalid audit cursor")
	}

	// Machine metrics.
	samples, err := q.MachineMetrics(ctx, "mach-a", now.Add(-time.Hour))
	if err != nil || len(samples) != 3 || samples[0].CPUPercent != 10 || !samples[0].Time.Before(samples[2].Time) {
		t.Fatalf("metrics: %+v %v", samples, err)
	}
	latest, _ := q.LatestMetrics(ctx, []string{"mach-a", "nope"})
	if len(latest) != 1 || latest["mach-a"].OOMKills != 3 {
		t.Fatalf("latest metrics: %+v", latest)
	}
}

func ids(rs []AdminRun) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.TurnID)
	}
	return out
}

func TestAdminStability(t *testing.T) {
	s := openTestStore(t)
	truncateAll(t, s)
	now := time.Now().UTC()
	seedAdmin(t, s, now)
	q := NewQuery(s)
	q.MachineNames = func(ctx context.Context, ws string, ids []string) map[string]string {
		return map[string]string{"mach-b": "Builder"}
	}
	st, err := q.Stability(context.Background(), "ws", "7d", 7*24*time.Hour)
	if err != nil {
		t.Fatalf("Stability: %v", err)
	}
	// mach-a: checkpoint.failed + checkpoint.restore_failed; mach-b: 2× machine.error. Ties sort by id.
	want := []MachineErrorCount{
		{MachineID: "mach-a", Name: "mach-a", Errors: 2, LastError: "bundle"},
		{MachineID: "mach-b", Name: "Builder", Errors: 2, LastError: "daemon never connected"},
	}
	if len(st.MachineErrors) != 2 || st.MachineErrors[0] != want[0] || st.MachineErrors[1] != want[1] {
		t.Fatalf("machine errors: %+v", st.MachineErrors)
	}
	if len(st.FailureCodes) != 1 || st.FailureCodes[0] != (FailureCodeCount{Code: "machine_unavailable", Count: 2}) {
		t.Fatalf("failure codes: %+v", st.FailureCodes)
	}
	life := map[string]LifecycleStat{}
	for _, l := range st.Lifecycle {
		life[l.Type] = l
	}
	wake := life["machine.wake"]
	if wake.Count != 3 || wake.Failed != 1 || wake.P95MS != round1(pctCont([]float64{1000, 2000, 10000}, 0.95)) {
		t.Fatalf("machine.wake lifecycle: %+v", wake)
	}
	if life["checkpoint.failed"].Failed != 1 || life["machine.waking"].Count != 2 {
		t.Fatalf("lifecycle events: %+v", st.Lifecycle)
	}
	if st.OOMKills != 3 || st.DaemonDisconnects != 1 || st.ReconcilerRepairs != 2 {
		t.Fatalf("counters: oom=%d disc=%d repairs=%d", st.OOMKills, st.DaemonDisconnects, st.ReconcilerRepairs)
	}
	if len(st.Series) != 8 {
		t.Fatalf("7d stability series should be daily (8), got %d", len(st.Series))
	}
	var e, w, sl int64
	for _, p := range st.Series {
		e += p.Errors
		w += p.Wakes
		sl += p.Sleeps
	}
	if e != 5 || w != 2 || sl != 1 {
		t.Fatalf("stability series sums errors=%d wakes=%d sleeps=%d", e, w, sl)
	}
	st24, _ := q.Stability(context.Background(), "ws", "24h", 24*time.Hour)
	if len(st24.Series) != 25 {
		t.Fatalf("24h stability series should be hourly (25), got %d", len(st24.Series))
	}
}

// adminTSKeys extracts interface field names from packages/core/protocol/admin.ts.
func adminTSKeys(t *testing.T, iface string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../packages/core/protocol/" + tsFileFor(iface))
	if err != nil {
		t.Fatalf("read protocol ts: %v", err)
	}
	src := string(raw)
	start := strings.Index(src, "export interface "+iface+" ")
	if start < 0 {
		t.Fatalf("interface %s not found", iface)
	}
	body := src[strings.Index(src[start:], "{")+start+1:]
	depth := 1
	var keys []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if depth == 1 && trimmed != "" && !strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "*") {
			if i := strings.IndexAny(trimmed, "?:"); i > 0 {
				keys = append(keys, trimmed[:i])
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth <= 0 {
			break
		}
	}
	return keys
}

func tsFileFor(iface string) string {
	if iface == "MachineMetricSample" {
		return "machines.ts"
	}
	return "admin.ts"
}

// jsonKeys returns the keys Go would emit for v with every optional field populated.
func jsonKeys(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sameKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := map[string]bool{}
	for _, k := range a {
		set[k] = true
	}
	for _, k := range b {
		if !set[k] {
			return false
		}
	}
	return true
}

func TestAdminJSONMatchesProtocolTS(t *testing.T) {
	n := int64(1)
	full := map[string]any{
		"TelemetryEvent":       Event{ID: "e", Type: "t", Source: "s", Time: time.Now(), WorkspaceID: "w", MachineID: "m", InstanceID: "i", ThreadID: "th", TurnID: "tu", TraceID: "tr", Severity: "info", Data: map[string]any{"a": 1}},
		"TraceSpan":            TraceSpan{TraceID: "t", SpanID: "s", ParentSpanID: "p", Name: "n", Kind: "k", Start: "x", End: "y", Status: "ok", StatusMsg: "m", ThreadID: "th", TurnID: "tu", MachineID: "m", Attrs: map[string]any{"a": 1}},
		"GatewayRequestLog":    GatewayRequest{ID: "g", WorkspaceID: "w", PrincipalKind: "p", APIKeyID: "k", ThreadID: "t", TurnID: "u", Route: "r", Endpoint: "e", Model: "m", Error: "x"},
		"AuditLogEntry":        AuditLogEntry{ID: 1, Time: "t", WorkspaceID: "w", ActorKind: "k", ActorID: "a", Action: "x", Resource: "r", Outcome: "allowed", Detail: map[string]any{"a": 1}},
		"Percentiles":          Percentiles{},
		"AdminOverview":        AdminOverview{},
		"AdminRun":             AdminRun{TurnID: "t", MachineID: "m", DurationMS: &n, WakeMS: &n, CostMicros: &n, TraceID: "x", ErrorCode: "e"},
		"AdminTrace":           AdminTrace{},
		"AdminStability":       AdminStability{},
		"MachineMetricsSeries": MachineMetricsSeries{},
		"MachineMetricSample":  MetricSample{},
	}
	for iface, v := range full {
		want := adminTSKeys(t, iface)
		got := jsonKeys(t, v)
		if !sameKeys(want, got) {
			t.Errorf("%s: Go JSON keys %v != admin.ts keys %v", iface, got, want)
		}
	}
	// Nested object shapes.
	nested := map[string][2]any{
		"machines":   {OverviewMachines{}, []string{"total", "byStatus", "awakeMemoryGb", "memoryCapGb"}},
		"runs":       {OverviewRuns{}, []string{"total", "completed", "failed", "cancelled", "successRate", "durationMs"}},
		"checkpoint": {OverviewCheckpoint{}, []string{"count", "failed", "restoreSuccessRate", "avgSizeBytes"}},
		"prebuild":   {OverviewPrebuild{}, []string{"hitRate", "ready", "failed"}},
		"gateway":    {OverviewGateway{}, []string{"requests", "errorRate", "latencyMs", "costMicros"}},
		"billing":    {OverviewBilling{}, []string{"machineMinutes", "machineMicros", "modelMicros"}},
		"series":     {OverviewSeriesPoint{}, []string{"t", "runs", "failures", "awakeMachines", "gatewayRequests", "costMicros"}},
		"machineErr": {MachineErrorCount{LastError: "x"}, []string{"machineId", "name", "errors", "lastError"}},
		"failure":    {FailureCodeCount{}, []string{"code", "count"}},
		"lifecycle":  {LifecycleStat{}, []string{"type", "count", "failed", "p95Ms"}},
		"stabSeries": {StabilitySeriesPoint{}, []string{"t", "errors", "wakes", "sleeps", "oom"}},
	}
	for name, pair := range nested {
		if got := jsonKeys(t, pair[0]); !sameKeys(got, pair[1].([]string)) {
			t.Errorf("%s: keys %v want %v", name, got, pair[1])
		}
	}
}
