package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// NewTraceID returns a W3C trace-context trace id (16 random bytes, 32 lowercase hex chars,
// never all zero).
func NewTraceID() string { return randomHexID(16) }

// NewSpanID returns a W3C span id (8 random bytes, 16 lowercase hex chars, never all zero).
func NewSpanID() string { return randomHexID(8) }

func randomHexID(n int) string {
	b := make([]byte, n)
	for {
		if _, err := rand.Read(b); err != nil {
			panic(fmt.Sprintf("telemetry: crypto/rand failed: %v", err))
		}
		for _, c := range b {
			if c != 0 {
				return hex.EncodeToString(b)
			}
		}
	}
}

// ValidTraceID reports whether id is a non-zero 32-char lowercase hex trace id.
func ValidTraceID(id string) bool { return validHexID(id, 32) }

// ValidSpanID reports whether id is a non-zero 16-char lowercase hex span id.
func ValidSpanID(id string) bool { return validHexID(id, 16) }

func validHexID(id string, n int) bool {
	if len(id) != n || strings.Trim(id, "0") == "" {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Traceparent formats a W3C traceparent header value (version 00, sampled).
func Traceparent(traceID, spanID string) string {
	return "00-" + traceID + "-" + spanID + "-01"
}

// ParseTraceparent parses a W3C traceparent header value.
func ParseTraceparent(h string) (traceID, spanID string, ok bool) {
	parts := strings.Split(strings.TrimSpace(strings.ToLower(h)), "-")
	if len(parts) < 4 || len(parts[0]) != 2 || parts[0] == "ff" || len(parts[3]) != 2 {
		return "", "", false
	}
	if parts[0] == "00" && len(parts) != 4 {
		return "", "", false
	}
	if !ValidTraceID(parts[1]) || !ValidSpanID(parts[2]) {
		return "", "", false
	}
	return parts[1], parts[2], true
}

// --- context propagation ---

// SpanContext identifies the current span; children of it share TraceID and use SpanID as parent.
type SpanContext struct {
	TraceID     string
	SpanID      string
	WorkspaceID string
	ThreadID    string
	TurnID      string
	MachineID   string
}

type spanCtxKey struct{}

// ContextWithTrace returns ctx carrying traceID with parentSpanID as the current span (empty
// parent = spans started from ctx are roots of that trace). An invalid traceID is ignored.
func ContextWithTrace(ctx context.Context, traceID, parentSpanID string) context.Context {
	if !ValidTraceID(traceID) {
		return ctx
	}
	sc := SpanContextFromContext(ctx)
	if sc.TraceID != traceID {
		sc = SpanContext{TraceID: traceID}
	}
	sc.SpanID = parentSpanID
	return ContextWithSpanContext(ctx, sc)
}

// ContextWithSpanContext stores sc in ctx.
func ContextWithSpanContext(ctx context.Context, sc SpanContext) context.Context {
	return context.WithValue(ctx, spanCtxKey{}, sc)
}

// SpanContextFromContext returns the span context in ctx (zero when none).
func SpanContextFromContext(ctx context.Context) SpanContext {
	if ctx == nil {
		return SpanContext{}
	}
	sc, _ := ctx.Value(spanCtxKey{}).(SpanContext)
	return sc
}

// TraceIDFromContext returns the trace id carried by ctx ("" when none).
func TraceIDFromContext(ctx context.Context) string { return SpanContextFromContext(ctx).TraceID }

// SpanIDFromContext returns the current span id carried by ctx ("" when none).
func SpanIDFromContext(ctx context.Context) string { return SpanContextFromContext(ctx).SpanID }

// Tracer records spans into a Sink. A nil *Tracer is valid and records nothing.
type Tracer struct {
	sink Sink

	// MachineForTarget resolves a thread's target to its managed machine id ("" for
	// persistent devboxes). Optional; used when spans don't carry a machineId attr.
	MachineForTarget func(ctx context.Context, targetID string) string
	// TargetKind resolves a target id to its kind (local|ssh|docker). Optional.
	TargetKind func(ctx context.Context, targetID string) string
	// TurnCost returns the harness-reported cost of a finished turn in micro-USD. Optional.
	TurnCost func(ctx context.Context, turnID string) (int64, bool)
	// TurnErrorCode returns the error code the coordinator stored on a failed turn ("" when
	// not stored yet). Optional; the tracer otherwise classifies the error message.
	TurnErrorCode func(ctx context.Context, turnID string) string

	now func() time.Time
}

// NewTracer returns a tracer writing to sink (NoopSink when nil).
func NewTracer(sink Sink) *Tracer {
	if sink == nil {
		sink = NoopSink{}
	}
	return &Tracer{sink: sink, now: func() time.Time { return time.Now().UTC() }}
}

var defaultTracer struct {
	sync.RWMutex
	t *Tracer
}

// SetDefault installs the tracer used by the package-level StartSpan (Setup does this).
func SetDefault(t *Tracer) {
	defaultTracer.Lock()
	defaultTracer.t = t
	defaultTracer.Unlock()
}

// Default returns the default tracer (one writing to NoopSink when none is installed).
func Default() *Tracer {
	defaultTracer.RLock()
	t := defaultTracer.t
	defaultTracer.RUnlock()
	if t == nil {
		return NewTracer(nil)
	}
	return t
}

// StartSpan starts a span on the default tracer; see (*Tracer).StartSpan. Components such as
// the gateway and the machine controller use it with ContextWithTrace / TraceIDFromContext:
//
//	ctx, end := telemetry.StartSpan(ctx, "machine.wake")
//	err := provider.Start(ctx, ...)
//	end(err, map[string]any{"machineId": id})
func StartSpan(ctx context.Context, name string) (context.Context, func(err error, attrs map[string]any)) {
	return Default().StartSpan(ctx, name)
}

// Sink returns the tracer's sink.
func (t *Tracer) Sink() Sink {
	if t == nil {
		return NoopSink{}
	}
	return t.sink
}

// StartSpan starts a span named name under the span in ctx (a new trace when ctx carries
// none). The returned context carries the new span so nested StartSpan calls become its
// children; end records it with status error when err != nil. attrs keys "machineId",
// "threadId", "turnId", "workspaceId" also fill the span's indexed columns. end is idempotent.
func (t *Tracer) StartSpan(ctx context.Context, name string) (context.Context, func(err error, attrs map[string]any)) {
	if ctx == nil {
		ctx = context.Background()
	}
	parent := SpanContextFromContext(ctx)
	sc := parent
	if !ValidTraceID(sc.TraceID) {
		sc = SpanContext{TraceID: NewTraceID()}
	}
	sc.SpanID = NewSpanID()
	start := t.clock()
	var once sync.Once
	end := func(err error, attrs map[string]any) {
		once.Do(func() {
			if t == nil {
				return
			}
			sp := Span{
				TraceID: sc.TraceID, SpanID: sc.SpanID, ParentSpanID: parent.SpanID, Name: name, Kind: "internal",
				Start: start, End: t.clock(), Status: "ok",
				WorkspaceID: sc.WorkspaceID, ThreadID: sc.ThreadID, TurnID: sc.TurnID, MachineID: sc.MachineID,
			}
			if err != nil {
				sp.Status, sp.StatusMsg = "error", err.Error()
			}
			applySpanAttrs(&sp, attrs)
			t.sink.Span(sp)
		})
	}
	return ContextWithSpanContext(ctx, sc), end
}

func (t *Tracer) clock() time.Time {
	if t == nil || t.now == nil {
		return time.Now().UTC()
	}
	return t.now()
}

// applySpanAttrs copies well-known attrs into indexed span fields and keeps the rest.
func applySpanAttrs(sp *Span, attrs map[string]any) {
	if len(attrs) == 0 {
		return
	}
	rest := make(map[string]any, len(attrs))
	for k, v := range attrs {
		s, isStr := v.(string)
		switch {
		case k == "machineId" && isStr:
			sp.MachineID = s
		case k == "threadId" && isStr:
			sp.ThreadID = s
		case k == "turnId" && isStr:
			sp.TurnID = s
		case k == "workspaceId" && isStr:
			sp.WorkspaceID = s
		default:
			rest[k] = v
			continue
		}
	}
	if sp.MachineID != "" {
		rest["machineId"] = sp.MachineID
	}
	if len(rest) > 0 {
		if sp.Attrs == nil {
			sp.Attrs = rest
		} else {
			for k, v := range rest {
				sp.Attrs[k] = v
			}
		}
	}
}

// turnTrace accumulates one turn's spans until finish.
type turnTrace struct {
	t       *Tracer
	thread  protocol.Thread
	turnID  string
	traceID string
	rootID  string
	start   time.Time

	mu         sync.Mutex
	targetKind string
	machineID  string
	wakeMS     *int64
	startupMS  *int64
	done       bool
}

// StartTurn implements turn.TurnTracer: it opens a trace with a root "turn" span, records a
// running row in runs and returns span (child spans, recorded immediately) and finish (closes
// the root span and completes the run with status, duration, wake time and machine id).
func (t *Tracer) StartTurn(thread protocol.Thread, turnID string) (string, func(name string, start time.Time, err error, attrs map[string]any), func(status, errMsg string)) {
	if t == nil {
		return "", func(string, time.Time, error, map[string]any) {}, func(string, string) {}
	}
	tt := &turnTrace{
		t: t, thread: thread, turnID: turnID,
		traceID: NewTraceID(), rootID: NewSpanID(), start: t.clock(),
	}
	if thread.TargetID != "" && (t.MachineForTarget != nil || t.TargetKind != nil) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if t.MachineForTarget != nil {
			tt.machineID = t.MachineForTarget(ctx, thread.TargetID)
		}
		if t.TargetKind != nil {
			tt.targetKind = t.TargetKind(ctx, thread.TargetID)
		}
		cancel()
	}
	t.recordRun(tt.run("running", ""))
	t.sink.Event(Event{
		Type: EventRunStarted, Source: "coordinator", Time: tt.start, WorkspaceID: thread.WorkspaceID,
		MachineID: tt.machineID, ThreadID: thread.ID, TurnID: turnID, TraceID: tt.traceID,
		Data: map[string]any{"harness": string(thread.Harness), "model": thread.ModelKey},
	})
	return tt.traceID, tt.span, tt.finish
}

func (t *Tracer) recordRun(r Run) {
	if rr, ok := t.sink.(RunRecorder); ok {
		rr.Run(r)
	}
}

// run builds the runs row for the current state.
func (tt *turnTrace) run(status, errMsg string) Run {
	tt.mu.Lock()
	defer tt.mu.Unlock()
	return Run{
		TurnID: tt.turnID, ThreadID: tt.thread.ID, ThreadTitle: tt.thread.Title, WorkspaceID: tt.thread.WorkspaceID,
		MachineID: tt.machineID, TargetKind: tt.targetKind, Harness: string(tt.thread.Harness), Model: tt.thread.ModelKey,
		Status: status, StartedAt: tt.start, WakeMS: tt.wakeMS, StartupMS: tt.startupMS,
		TraceID: tt.traceID, ErrorMessage: errMsg,
	}
}

func (tt *turnTrace) span(name string, start time.Time, err error, attrs map[string]any) {
	end := tt.t.clock()
	if start.IsZero() || start.After(end) {
		start = end
	}
	sp := Span{
		TraceID: tt.traceID, SpanID: NewSpanID(), ParentSpanID: tt.rootID, Name: name, Kind: "internal",
		Start: start.UTC(), End: end, Status: "ok",
		WorkspaceID: tt.thread.WorkspaceID, ThreadID: tt.thread.ID, TurnID: tt.turnID,
	}
	notMachine := errors.Is(err, machines.ErrNotMachine)
	if err != nil && !notMachine {
		sp.Status, sp.StatusMsg = "error", err.Error()
	}
	applySpanAttrs(&sp, attrs)
	if notMachine {
		if sp.Attrs == nil {
			sp.Attrs = map[string]any{}
		}
		sp.Attrs["managed"] = false
	}
	tt.mu.Lock()
	if sp.MachineID == "" {
		sp.MachineID = tt.machineID
		if sp.MachineID != "" {
			if sp.Attrs == nil {
				sp.Attrs = map[string]any{}
			}
			sp.Attrs["machineId"] = sp.MachineID
		}
	} else if tt.machineID == "" {
		tt.machineID = sp.MachineID
	}
	ms := end.Sub(start).Milliseconds()
	switch name {
	case SpanMachineEnsureReady:
		// The gate's ErrNotMachine (persistent devbox) is not a wake.
		if !notMachine {
			tt.wakeMS = &ms
		}
	case SpanHarnessStart:
		startup := end.Sub(tt.start).Milliseconds()
		tt.startupMS = &startup
	}
	tt.mu.Unlock()
	tt.t.sink.Span(sp)
}

func (tt *turnTrace) finish(status, errMsg string) {
	tt.mu.Lock()
	if tt.done {
		tt.mu.Unlock()
		return
	}
	tt.done = true
	tt.mu.Unlock()

	end := tt.t.clock()
	switch status {
	case "completed", "failed", "cancelled":
	case "":
		status = "completed"
	}
	r := tt.run(status, errMsg)
	r.CompletedAt = &end
	dur := end.Sub(tt.start).Milliseconds()
	r.DurationMS = &dur
	if tt.t.TurnCost != nil || (status == "failed" && tt.t.TurnErrorCode != nil) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if tt.t.TurnCost != nil {
			if c, ok := tt.t.TurnCost(ctx, tt.turnID); ok {
				r.CostMicros = &c
			}
		}
		if status == "failed" && tt.t.TurnErrorCode != nil {
			r.ErrorCode = tt.t.TurnErrorCode(ctx, tt.turnID)
		}
		cancel()
	}
	if status == "failed" && r.ErrorCode == "" {
		r.ErrorCode = errorCode(errMsg)
	}

	root := Span{
		TraceID: tt.traceID, SpanID: tt.rootID, Name: SpanTurn, Kind: "server",
		Start: tt.start, End: end, Status: "ok",
		WorkspaceID: tt.thread.WorkspaceID, ThreadID: tt.thread.ID, TurnID: tt.turnID, MachineID: r.MachineID,
		Attrs: map[string]any{
			"status": status, "harness": r.Harness, "model": r.Model, "targetId": tt.thread.TargetID,
		},
	}
	if r.TargetKind != "" {
		root.Attrs["targetKind"] = r.TargetKind
	}
	if r.MachineID != "" {
		root.Attrs["machineId"] = r.MachineID
	}
	if status == "failed" {
		root.Status, root.StatusMsg = "error", errMsg
	}
	tt.t.sink.Span(root)
	tt.t.recordRun(r)

	ev := Event{
		Type: EventRunCompleted, Source: "coordinator", Time: end, WorkspaceID: tt.thread.WorkspaceID,
		MachineID: r.MachineID, ThreadID: tt.thread.ID, TurnID: tt.turnID, TraceID: tt.traceID, Severity: "info",
		Data: map[string]any{"durationMs": dur},
	}
	switch status {
	case "failed":
		ev.Type, ev.Severity = EventRunFailed, "error"
		ev.Data["error"] = errMsg
		ev.Data["code"] = r.ErrorCode
	case "cancelled":
		ev.Type = EventRunCancelled
	}
	if r.WakeMS != nil {
		ev.Data["wakeMs"] = *r.WakeMS
	}
	tt.t.sink.Event(ev)
}

// errorCode derives a short failure code from a coordinator error message. The coordinator
// stores the precise code on the turn; the tracer only sees the message, so it classifies the
// well-known launch failures and otherwise reports "turn_failed".
func errorCode(msg string) string {
	m := strings.ToLower(msg)
	switch {
	case m == "":
		return "turn_failed"
	case strings.Contains(m, strings.ToLower(machines.ErrOutOfCredits.Error())), strings.Contains(m, "out of credits"):
		return "out_of_credits"
	case strings.Contains(m, strings.ToLower(machines.ErrCapacity.Error())), strings.Contains(m, "no capacity"):
		return "machine_capacity"
	case strings.Contains(m, "machine node") && strings.Contains(m, "not connected"):
		return "machine_unavailable"
	case strings.Contains(m, "machine"):
		return "machine_unavailable"
	case strings.Contains(m, "start harness turn"), strings.Contains(m, "start turn panicked"), strings.Contains(m, "build execution target"):
		return "start_turn_failed"
	case strings.Contains(m, "rate limit"), strings.Contains(m, "429"):
		return "rate_limited"
	case strings.Contains(m, "context deadline exceeded"), strings.Contains(m, "timed out"), strings.Contains(m, "timeout"):
		return "timeout"
	}
	return "turn_failed"
}

// ErrNoTrace is returned by AdminTrace when nothing was recorded for a turn.
var ErrNoTrace = errors.New("trace not found")
