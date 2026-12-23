package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// Run is one execution (turn) row, upserted by the turn tracer: once when the turn starts
// (status "running") and again when it finishes. Empty/nil fields never overwrite stored ones.
type Run struct {
	TurnID       string
	ThreadID     string
	ThreadTitle  string
	WorkspaceID  string
	MachineID    string
	TargetKind   string
	Harness      string
	Model        string
	Status       string // running|completed|failed|cancelled
	StartedAt    time.Time
	CompletedAt  *time.Time
	DurationMS   *int64
	WakeMS       *int64 // time spent in machine.ensure_ready
	StartupMS    *int64 // turn start → harness started
	CostMicros   *int64 // harness-reported cost (gateway-metered cost wins at query time)
	TraceID      string
	ErrorCode    string
	ErrorMessage string
}

// RunRecorder is implemented by sinks that persist execution rows.
type RunRecorder interface {
	Run(r Run)
}

// multiSink fans out to several sinks.
type multiSink []Sink

// MultiSink fans every record out to all non-nil sinks.
func MultiSink(sinks ...Sink) Sink {
	var out multiSink
	for _, s := range sinks {
		switch v := s.(type) {
		case nil:
		case multiSink:
			out = append(out, v...)
		default:
			out = append(out, s)
		}
	}
	switch len(out) {
	case 0:
		return NoopSink{}
	case 1:
		return out[0]
	}
	return out
}

func (m multiSink) Event(ev Event) {
	for _, s := range m {
		s.Event(ev)
	}
}

func (m multiSink) Span(sp Span) {
	for _, s := range m {
		s.Span(sp)
	}
}

func (m multiSink) Metric(ms MetricSample) {
	for _, s := range m {
		s.Metric(ms)
	}
}

func (m multiSink) Gateway(g GatewayRequest) {
	for _, s := range m {
		s.Gateway(g)
	}
}

func (m multiSink) Audit(a AuditEntry) {
	for _, s := range m {
		s.Audit(a)
	}
}

func (m multiSink) Run(r Run) {
	for _, s := range m {
		if rr, ok := s.(RunRecorder); ok {
			rr.Run(r)
		}
	}
}

func (m multiSink) Flush(ctx context.Context) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Flush(ctx))
	}
	return errors.Join(errs...)
}

func (m multiSink) Close(ctx context.Context) error {
	var errs []error
	for _, s := range m {
		errs = append(errs, s.Close(ctx))
	}
	return errors.Join(errs...)
}

// FallbackSink is used when the telemetry database is unavailable: it stores nothing but
// logs warn/error events and denied/failed audit entries to stderr (rate limited), so
// problems stay visible while the server keeps running.
type FallbackSink struct {
	NoopSink
	logger  *log.Logger
	limiter *burstLimiter
}

// NewFallbackSink logs to logger (stderr when nil).
func NewFallbackSink(logger *log.Logger) *FallbackSink {
	if logger == nil {
		logger = log.New(os.Stderr, "[telemetry] ", log.LstdFlags)
	}
	return &FallbackSink{logger: logger, limiter: newBurstLimiter(30, time.Minute)}
}

func (f *FallbackSink) Event(ev Event) {
	if ev.Severity != "error" && ev.Severity != "warn" {
		return
	}
	if !f.limiter.allow() {
		return
	}
	f.logger.Printf("%s %s source=%s%s%s", ev.Severity, ev.Type, ev.Source, idsSuffix(ev.MachineID, ev.ThreadID, ev.TurnID), dataSuffix(ev.Data))
}

func (f *FallbackSink) Audit(a AuditEntry) {
	if a.Outcome == "" || a.Outcome == "allowed" {
		return
	}
	if !f.limiter.allow() {
		return
	}
	f.logger.Printf("audit %s %s by %s:%s%s", a.Outcome, a.Action, a.ActorKind, a.ActorID, dataSuffix(a.Detail))
}

func idsSuffix(machineID, threadID, turnID string) string {
	var b strings.Builder
	if machineID != "" {
		b.WriteString(" machine=" + machineID)
	}
	if threadID != "" {
		b.WriteString(" thread=" + threadID)
	}
	if turnID != "" {
		b.WriteString(" turn=" + turnID)
	}
	return b.String()
}

// plainData are the fields whose texts are the server's own words.
var plainData = []string{"code", "nodeId", "phase", "since", "state"}

func dataSuffix(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := m[k]
		switch v.(type) {
		case bool, int, int64, float64, time.Time:
		default:
			if !slices.Contains(plainData, k) {
				v = "(" + errkind.Text(fmt.Sprint(v)) + ")"
			}
		}
		fmt.Fprintf(&b, " %s=%v", k, v)
	}
	return b.String()
}

// burstLimiter allows max events per window.
type burstLimiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	start   time.Time
	count   int
	dropped int
}

func newBurstLimiter(max int, window time.Duration) *burstLimiter {
	return &burstLimiter{max: max, window: window}
}

func (l *burstLimiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Sub(l.start) >= l.window {
		l.start, l.count, l.dropped = now, 0, 0
	}
	if l.count >= l.max {
		l.dropped++
		return false
	}
	l.count++
	return true
}
