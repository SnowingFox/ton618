package telemetry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// fakeWriter records batches; block makes writes wait until released.
type fakeWriter struct {
	mu      sync.Mutex
	batches []batch
	block   chan struct{}
	fail    error
}

func (f *fakeWriter) writeBatch(ctx context.Context, b *batch) error {
	if f.block != nil {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches = append(f.batches, *b)
	return f.fail
}

func (f *fakeWriter) totals() (batches, items int, sizes []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.batches {
		items += b.n
		sizes = append(sizes, b.n)
	}
	return len(f.batches), items, sizes
}

func quietLogger() *log.Logger { return log.New(&bytes.Buffer{}, "", 0) }

func TestAsyncSinkBatchesBySize(t *testing.T) {
	w := &fakeWriter{}
	s := newAsyncSink(w, PGSinkOptions{BatchSize: 10, FlushInterval: time.Hour, Logger: quietLogger()})
	for i := 0; i < 25; i++ {
		s.Event(Event{Type: "test.event"})
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	n, items, sizes := w.totals()
	if items != 25 {
		t.Fatalf("expected 25 items written, got %d (batches %v)", items, sizes)
	}
	if n != 3 || sizes[0] != 10 || sizes[1] != 10 || sizes[2] != 5 {
		t.Fatalf("expected batches [10 10 5], got %v", sizes)
	}
	if st := s.Stats(); st.Written != 25 || st.Dropped != 0 {
		t.Fatalf("unexpected stats %+v", st)
	}
	_ = s.Close(context.Background())
}

func TestAsyncSinkFlushesOnInterval(t *testing.T) {
	w := &fakeWriter{}
	s := newAsyncSink(w, PGSinkOptions{BatchSize: 500, FlushInterval: 20 * time.Millisecond, Logger: quietLogger()})
	defer s.Close(context.Background())
	s.Span(Span{TraceID: NewTraceID(), SpanID: NewSpanID(), Name: "x"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, items, _ := w.totals(); items == 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("partial batch was not written by the flush interval")
}

func TestAsyncSinkDropsWhenFullWithoutBlocking(t *testing.T) {
	w := &fakeWriter{block: make(chan struct{})}
	s := newAsyncSink(w, PGSinkOptions{BufferSize: 5, BatchSize: 1, FlushInterval: time.Hour, Logger: quietLogger()})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 1000; i++ {
			s.Metric(MetricSample{MachineID: "m"})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("enqueue blocked while the writer was stuck")
	}
	st := s.Stats()
	// One item may be held by the blocked writer, BufferSize are queued, the rest dropped.
	if st.Dropped < 1000-5-1 || st.Dropped > 1000-5 {
		t.Fatalf("expected ~994 drops, got %+v", st)
	}
	close(w.block)
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, items, _ := w.totals()
	if int64(items)+s.Stats().Dropped != 1000 {
		t.Fatalf("written %d + dropped %d != 1000", items, s.Stats().Dropped)
	}
}

func TestAsyncSinkCloseFlushesAndRejectsLaterWrites(t *testing.T) {
	w := &fakeWriter{}
	s := newAsyncSink(w, PGSinkOptions{BatchSize: 500, FlushInterval: time.Hour, Logger: quietLogger()})
	for i := 0; i < 7; i++ {
		s.Audit(AuditEntry{Action: "api_key.create"})
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, items, _ := w.totals(); items != 7 {
		t.Fatalf("expected Close to write 7 queued items, got %d", items)
	}
	s.Event(Event{Type: "late"})
	if s.Stats().Dropped != 1 {
		t.Fatalf("expected the post-close event to be dropped, stats %+v", s.Stats())
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatalf("Flush after Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestAsyncSinkCountsWriteFailures(t *testing.T) {
	var buf bytes.Buffer
	w := &fakeWriter{fail: errors.New("db down")}
	s := newAsyncSink(w, PGSinkOptions{BatchSize: 500, FlushInterval: time.Hour, Logger: log.New(&buf, "", 0)})
	s.Gateway(GatewayRequest{Model: "m"})
	s.Gateway(GatewayRequest{Model: "m"})
	if err := s.Flush(context.Background()); err == nil {
		t.Fatal("expected Flush to report the write error")
	}
	if st := s.Stats(); st.Failed != 2 || st.Written != 0 {
		t.Fatalf("unexpected stats %+v", st)
	}
	if !strings.Contains(buf.String(), "2 of 2 rows lost") || strings.Contains(buf.String(), "db down") {
		t.Fatalf("expected the lost rows and no error text in the log, got %q", buf.String())
	}
	_ = s.Close(context.Background())
}

func TestSinkDefaultsFillIDsAndTimes(t *testing.T) {
	w := &fakeWriter{}
	s := newAsyncSink(w, PGSinkOptions{Logger: quietLogger()})
	s.Event(Event{Type: "a"})
	s.Gateway(GatewayRequest{})
	s.Audit(AuditEntry{Action: "x"})
	s.Run(Run{}) // no turn id: ignored
	_ = s.Close(context.Background())
	b := w.batches[0]
	if b.n != 3 {
		t.Fatalf("expected 3 items (run without turn id dropped), got %d", b.n)
	}
	if b.events[0].ID == "" || b.events[0].Time.IsZero() || b.events[0].Severity != "info" {
		t.Fatalf("event defaults not applied: %+v", b.events[0])
	}
	if b.gateway[0].ID == "" || b.gateway[0].Time.IsZero() {
		t.Fatalf("gateway defaults not applied: %+v", b.gateway[0])
	}
	if b.audit[0].Outcome != "allowed" {
		t.Fatalf("audit outcome default not applied: %+v", b.audit[0])
	}
}

// recordingSink captures everything in memory.
type recordingSink struct {
	mu     sync.Mutex
	events []Event
	spans  []Span
	runs   []Run
}

func (r *recordingSink) Event(ev Event)              { r.mu.Lock(); r.events = append(r.events, ev); r.mu.Unlock() }
func (r *recordingSink) Span(s Span)                 { r.mu.Lock(); r.spans = append(r.spans, s); r.mu.Unlock() }
func (r *recordingSink) Run(run Run)                 { r.mu.Lock(); r.runs = append(r.runs, run); r.mu.Unlock() }
func (r *recordingSink) Metric(MetricSample)         {}
func (r *recordingSink) Gateway(GatewayRequest)      {}
func (r *recordingSink) Audit(AuditEntry)            {}
func (r *recordingSink) Flush(context.Context) error { return nil }
func (r *recordingSink) Close(context.Context) error { return nil }

func TestTracerTurnSpansAndRun(t *testing.T) {
	rec := &recordingSink{}
	tr := NewTracer(rec)
	tr.MachineForTarget = func(context.Context, string) string { return "mach-1" }
	tr.TargetKind = func(context.Context, string) string { return "local" }
	tr.TurnCost = func(context.Context, string) (int64, bool) { return 1234, true }

	thread := protocol.Thread{ID: "th-1", WorkspaceID: "ws", TargetID: "tgt-1", Title: "Fix bug", Harness: "claude-code", ModelKey: "sonnet"}
	traceID, span, finish := tr.StartTurn(thread, "turn-1")
	if !ValidTraceID(traceID) {
		t.Fatalf("invalid trace id %q", traceID)
	}
	if len(rec.runs) != 1 || rec.runs[0].Status != "running" || rec.runs[0].MachineID != "mach-1" {
		t.Fatalf("expected a running run row at start, got %+v", rec.runs)
	}
	wakeStart := time.Now().Add(-1500 * time.Millisecond)
	span(SpanMachineEnsureReady, wakeStart, nil, map[string]any{"machineId": "mach-1"})
	span(SpanHarnessStart, time.Now().Add(-10*time.Millisecond), nil, map[string]any{"harness": "claude-code"})
	finish("completed", "")
	finish("failed", "ignored second finish")

	if len(rec.spans) != 3 {
		t.Fatalf("expected 3 spans (2 children + root), got %d", len(rec.spans))
	}
	root := rec.spans[2]
	if root.Name != SpanTurn || root.ParentSpanID != "" || root.TraceID != traceID || !ValidSpanID(root.SpanID) || root.Status != "ok" {
		t.Fatalf("bad root span %+v", root)
	}
	for _, c := range rec.spans[:2] {
		if c.ParentSpanID != root.SpanID || c.TraceID != traceID || c.TurnID != "turn-1" || c.ThreadID != "th-1" || c.MachineID != "mach-1" {
			t.Fatalf("child not linked to root: %+v", c)
		}
		if c.SpanID == root.SpanID {
			t.Fatalf("child reuses root span id")
		}
	}
	if len(rec.runs) != 2 {
		t.Fatalf("expected start + finish run rows, got %d", len(rec.runs))
	}
	run := rec.runs[1]
	if run.Status != "completed" || run.TraceID != traceID || run.TargetKind != "local" || run.ThreadTitle != "Fix bug" {
		t.Fatalf("bad finished run %+v", run)
	}
	if run.WakeMS == nil || *run.WakeMS < 1400 || *run.WakeMS > 5000 {
		t.Fatalf("expected wakeMs ≈1500 from machine.ensure_ready, got %v", run.WakeMS)
	}
	if run.DurationMS == nil || run.CompletedAt == nil || run.StartupMS == nil || run.CostMicros == nil || *run.CostMicros != 1234 {
		t.Fatalf("missing finish fields: %+v", run)
	}
	types := []string{}
	for _, ev := range rec.events {
		types = append(types, ev.Type)
	}
	if strings.Join(types, ",") != "run.started,run.completed" {
		t.Fatalf("unexpected events %v", types)
	}
}

func TestTracerFailedTurnAndNotMachineGate(t *testing.T) {
	rec := &recordingSink{}
	tr := NewTracer(rec)
	_, span, finish := tr.StartTurn(protocol.Thread{ID: "th", WorkspaceID: "ws"}, "turn-2")
	span(SpanMachineEnsureReady, time.Now(), machines.ErrNotMachine, nil)
	finish("failed", machines.ErrOutOfCredits.Error())

	child := rec.spans[0]
	if child.Status != "ok" || child.Attrs["managed"] != false {
		t.Fatalf("ErrNotMachine must not mark the gate span failed: %+v", child)
	}
	run := rec.runs[len(rec.runs)-1]
	if run.WakeMS != nil {
		t.Fatalf("persistent devbox must not report wakeMs, got %d", *run.WakeMS)
	}
	if run.Status != "failed" || run.ErrorCode != "out_of_credits" || run.ErrorMessage == "" {
		t.Fatalf("bad failed run %+v", run)
	}
	root := rec.spans[len(rec.spans)-1]
	if root.Status != "error" || root.StatusMsg == "" {
		t.Fatalf("root span should be error: %+v", root)
	}
	last := rec.events[len(rec.events)-1]
	if last.Type != EventRunFailed || last.Severity != "error" {
		t.Fatalf("expected run.failed error event, got %+v", last)
	}

	tr.TurnErrorCode = func(context.Context, string) string { return "wait_error" }
	_, _, finish = tr.StartTurn(protocol.Thread{ID: "th"}, "turn-3")
	finish("failed", "boom")
	if got := rec.runs[len(rec.runs)-1].ErrorCode; got != "wait_error" {
		t.Fatalf("expected stored error code to win, got %q", got)
	}
}

func TestNilTracerIsSafe(t *testing.T) {
	var tr *Tracer
	id, span, finish := tr.StartTurn(protocol.Thread{}, "x")
	span("a", time.Now(), nil, nil)
	finish("completed", "")
	if id != "" {
		t.Fatalf("nil tracer returned trace id %q", id)
	}
	_, end := tr.StartSpan(context.Background(), "y")
	end(nil, nil)
}

func TestStartSpanContextPropagation(t *testing.T) {
	rec := &recordingSink{}
	tr := NewTracer(rec)
	ctx, endOuter := tr.StartSpan(context.Background(), "gateway.request")
	outer := SpanContextFromContext(ctx)
	if !ValidTraceID(outer.TraceID) || !ValidSpanID(outer.SpanID) || TraceIDFromContext(ctx) != outer.TraceID {
		t.Fatalf("bad outer span context %+v", outer)
	}
	inner, endInner := tr.StartSpan(ctx, "model.call")
	endInner(errors.New("upstream 500"), map[string]any{"machineId": "m1", "status": 500})
	endInner(nil, nil) // idempotent
	endOuter(nil, nil)

	if len(rec.spans) != 2 {
		t.Fatalf("expected 2 spans, got %d", len(rec.spans))
	}
	in, out := rec.spans[0], rec.spans[1]
	if in.TraceID != out.TraceID || in.ParentSpanID != out.SpanID || out.ParentSpanID != "" {
		t.Fatalf("spans not nested: inner=%+v outer=%+v", in, out)
	}
	if in.SpanID != SpanIDFromContext(inner) || in.Status != "error" || in.MachineID != "m1" || in.Attrs["status"] != 500 {
		t.Fatalf("bad inner span %+v", in)
	}

	// A trace carried in from elsewhere (e.g. the turn's trace id handed to a component).
	traceID := NewTraceID()
	parent := NewSpanID()
	ctx = ContextWithTrace(context.Background(), traceID, parent)
	_, end := tr.StartSpan(ctx, "machine.wake")
	end(nil, nil)
	got := rec.spans[2]
	if got.TraceID != traceID || got.ParentSpanID != parent {
		t.Fatalf("ContextWithTrace not honored: %+v", got)
	}
	if ContextWithTrace(context.Background(), "not-a-trace", "") != context.Background() {
		t.Fatal("invalid trace id should leave ctx unchanged")
	}

	SetDefault(tr)
	defer SetDefault(nil)
	_, end = StartSpan(context.Background(), "pkg.level")
	end(nil, nil)
	if rec.spans[3].Name != "pkg.level" {
		t.Fatalf("package StartSpan did not use the default tracer")
	}
}

func TestW3CIDs(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		tid, sid := NewTraceID(), NewSpanID()
		if !ValidTraceID(tid) || !ValidSpanID(sid) {
			t.Fatalf("invalid ids %q %q", tid, sid)
		}
		if seen[tid] {
			t.Fatalf("duplicate trace id")
		}
		seen[tid] = true
	}
	for _, bad := range []string{"", strings.Repeat("0", 32), strings.Repeat("A", 32), strings.Repeat("g", 32), strings.Repeat("a", 31)} {
		if ValidTraceID(bad) {
			t.Fatalf("%q accepted as trace id", bad)
		}
	}
	tid, sid := NewTraceID(), NewSpanID()
	h := Traceparent(tid, sid)
	gotT, gotS, ok := ParseTraceparent(h)
	if !ok || gotT != tid || gotS != sid {
		t.Fatalf("traceparent round trip failed: %q", h)
	}
	for _, bad := range []string{"", "00-abc-def-01", "ff-" + tid + "-" + sid + "-01", "00-" + tid + "-" + sid + "-01-extra"} {
		if _, _, ok := ParseTraceparent(bad); ok {
			t.Fatalf("%q parsed as traceparent", bad)
		}
	}
}

func TestParseRangeAndBuckets(t *testing.T) {
	cases := map[string]time.Duration{"": 24 * time.Hour, "1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30D": 30 * 24 * time.Hour, "2w": 14 * 24 * time.Hour, "15m": 15 * time.Minute}
	for in, want := range cases {
		_, d, err := ParseRange(in, "24h")
		if err != nil || d != want {
			t.Fatalf("ParseRange(%q) = %v, %v; want %v", in, d, err, want)
		}
	}
	for _, bad := range []string{"0h", "-1d", "abc", "1y", "9999d", "1.5h"} {
		if _, _, err := ParseRange(bad, "24h"); !errors.Is(err, ErrInvalidRange) {
			t.Fatalf("ParseRange(%q) should fail, got %v", bad, err)
		}
	}
	if u, _ := BucketFor(48 * time.Hour); u != "hour" {
		t.Fatalf("48h should bucket hourly, got %s", u)
	}
	if u, _ := BucketFor(49 * time.Hour); u != "day" {
		t.Fatalf("49h should bucket daily, got %s", u)
	}
	if ClampLimit(0) != DefaultLimit || ClampLimit(10_000) != MaxLimit || ClampLimit(7) != 7 {
		t.Fatal("ClampLimit")
	}
}

func TestRetentionCutoffs(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	c, m := RetentionCutoffs(now, 30)
	if !c.Equal(now.AddDate(0, 0, -30)) || !m.Equal(now.AddDate(0, 0, -7)) {
		t.Fatalf("30d: %v %v", c, m)
	}
	c, m = RetentionCutoffs(now, 3)
	if !c.Equal(now.AddDate(0, 0, -3)) || !m.Equal(now.AddDate(0, 0, -3)) {
		t.Fatalf("3d: %v %v", c, m)
	}
	c, _ = RetentionCutoffs(now, 0)
	if !c.Equal(now.AddDate(0, 0, -DefaultRetentionDays)) {
		t.Fatalf("default: %v", c)
	}
}

func TestMultiSinkAndFallback(t *testing.T) {
	a, b := &recordingSink{}, &recordingSink{}
	if _, ok := MultiSink().(NoopSink); !ok {
		t.Fatal("empty MultiSink should be NoopSink")
	}
	if MultiSink(nil, a) != Sink(a) {
		t.Fatal("single sink should be returned as is")
	}
	m := MultiSink(a, nil, MultiSink(b, NoopSink{}))
	m.Event(Event{Type: "x"})
	m.Span(Span{Name: "s"})
	m.(RunRecorder).Run(Run{TurnID: "t"})
	if len(a.events) != 1 || len(b.events) != 1 || len(a.spans) != 1 || len(b.runs) != 1 {
		t.Fatalf("fan-out failed: a=%+v b=%+v", a, b)
	}
	if err := m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	f := NewFallbackSink(log.New(&buf, "", 0))
	f.Event(Event{Type: "run.completed", Severity: "info"})
	f.Event(Event{Type: "machine.error", Severity: "error", MachineID: "m1", Data: map[string]any{"error": "boom"}})
	f.Audit(AuditEntry{Action: "api_key.create", Outcome: "allowed"})
	f.Audit(AuditEntry{Action: "credential.mint", Outcome: "denied", ActorKind: "node", ActorID: "n1"})
	out := buf.String()
	if strings.Contains(out, "run.completed") || strings.Contains(out, "api_key.create") {
		t.Fatalf("fallback logged routine records: %q", out)
	}
	if !strings.Contains(out, "machine.error") || !strings.Contains(out, "machine=m1") || !strings.Contains(out, "error=(unknown kind, 4 bytes of text)") || strings.Contains(out, "boom") || !strings.Contains(out, "credential.mint") {
		t.Fatalf("fallback missed warnings: %q", out)
	}
	for i := 0; i < 100; i++ {
		f.Event(Event{Type: "spam", Severity: "error"})
	}
	if c := strings.Count(buf.String(), "spam"); c > 30 {
		t.Fatalf("fallback not rate limited: %d lines", c)
	}
}

func TestOTLPSinkConstruction(t *testing.T) {
	ctx := context.Background()
	for _, ep := range []string{"http://127.0.0.1:4318", "https://collector.example.com/custom/v1/traces", "127.0.0.1:4318"} {
		s, err := NewOTLPSink(ctx, ep, "test", PGSinkOptions{Logger: quietLogger()})
		if err != nil {
			t.Fatalf("NewOTLPSink(%q): %v", ep, err)
		}
		s.Event(Event{Type: "ignored"})
		s.Metric(MetricSample{MachineID: "m"})
		if st := s.Stats(); st.Queued != 0 || st.Dropped != 0 {
			t.Fatalf("OTLP sink queued non-span records: %+v", st)
		}
		shutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if err := s.Close(shutCtx); err != nil {
			t.Fatalf("Close(%q): %v", ep, err)
		}
		cancel()
	}
	for _, bad := range []string{"", "ftp://x", "http://"} {
		if _, err := NewOTLPSink(ctx, bad, "test", PGSinkOptions{}); err == nil {
			t.Fatalf("NewOTLPSink(%q) should fail", bad)
		}
	}
	w := &otlpWriter{}
	tid, sid, pid := NewTraceID(), NewSpanID(), NewSpanID()
	stub, ok := w.stub(Span{TraceID: tid, SpanID: sid, ParentSpanID: pid, Name: "turn", Kind: "server", Status: "error", StatusMsg: "x",
		Start: time.Now(), End: time.Now(), TurnID: "t", Attrs: map[string]any{"n": 1, "nested": map[string]any{"a": 1}}})
	if !ok || stub.SpanContext.TraceID().String() != tid || stub.SpanContext.SpanID().String() != sid || stub.Parent.SpanID().String() != pid {
		t.Fatalf("stub ids not preserved: %+v", stub)
	}
	if _, ok := w.stub(Span{TraceID: "bad", SpanID: sid}); ok {
		t.Fatal("malformed ids should be skipped")
	}
	ro := stub.Snapshot()
	if ro.Name() != "turn" || fmt.Sprint(ro.Status().Code) != "Error" {
		t.Fatalf("snapshot mismatch: %v %v", ro.Name(), ro.Status())
	}
}

func TestSetupFallsBackWhenDatabaseUnreachable(t *testing.T) {
	var buf bytes.Buffer
	rt := Setup(context.Background(), SetupOptions{
		DSN:         "postgres://nobody@127.0.0.1:1/none?sslmode=disable&connect_timeout=1",
		OpenTimeout: 2 * time.Second,
		Logger:      log.New(&buf, "", 0),
	})
	defer SetDefault(nil)
	if rt.Store != nil {
		t.Fatal("expected no store")
	}
	if _, ok := rt.Sink.(*FallbackSink); !ok {
		t.Fatalf("expected FallbackSink, got %T", rt.Sink)
	}
	if !strings.Contains(buf.String(), "telemetry database unavailable") {
		t.Fatalf("expected a warning, got %q", buf.String())
	}
	rt.Sink.Event(Event{Type: EventServerStarted})
	rt.StartRetention(time.Hour) // no-op without a store
	ctx := context.Background()
	ov, err := rt.Query.Overview(ctx, "ws", "24h", 24*time.Hour)
	if err != nil || ov.Runs.Total != 0 || len(ov.Series) < 24 || ov.Errors == nil {
		t.Fatalf("overview without store: %+v err=%v", ov, err)
	}
	if evs, err := rt.Query.Events(ctx, "", EventFilter{}); err != nil || evs == nil || len(evs) != 0 {
		t.Fatalf("events without store: %v %v", evs, err)
	}
	if _, err := rt.Query.Trace(ctx, "", "turn"); !errors.Is(err, ErrNoTrace) {
		t.Fatalf("trace without store: %v", err)
	}
	if err := rt.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
