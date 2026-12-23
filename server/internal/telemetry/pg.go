package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// PGSinkOptions tunes the async writer. Zero values take the defaults.
type PGSinkOptions struct {
	BufferSize    int           // queued items before new ones are dropped (default 10000)
	BatchSize     int           // items per write (default 500)
	FlushInterval time.Duration // max time an item waits in a partial batch (default 1s)
	WriteTimeout  time.Duration // per batch (default 10s)
	Logger        *log.Logger   // write errors and drops, rate limited (default stderr)
}

func (o PGSinkOptions) withDefaults() PGSinkOptions {
	if o.BufferSize <= 0 {
		o.BufferSize = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = time.Second
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = 10 * time.Second
	}
	if o.Logger == nil {
		o.Logger = log.New(os.Stderr, "[telemetry] ", log.LstdFlags)
	}
	return o
}

// batch is one group of queued items, in arrival order per kind.
type batch struct {
	events  []Event
	spans   []Span
	metrics []MetricSample
	gateway []GatewayRequest
	audit   []AuditEntry
	runs    []Run
	n       int
}

func (b *batch) add(it any) {
	switch v := it.(type) {
	case Event:
		b.events = append(b.events, v)
	case Span:
		b.spans = append(b.spans, v)
	case MetricSample:
		b.metrics = append(b.metrics, v)
	case GatewayRequest:
		b.gateway = append(b.gateway, v)
	case AuditEntry:
		b.audit = append(b.audit, v)
	case Run:
		b.runs = append(b.runs, v)
	default:
		return
	}
	b.n++
}

// batchWriter persists a batch. Implemented by the Store; faked in tests.
type batchWriter interface {
	writeBatch(ctx context.Context, b *batch) error
}

// PGSink is the Postgres-backed Sink: callers enqueue into a bounded channel (never blocking;
// items are dropped and counted when it is full) and a single goroutine writes batches of up
// to BatchSize items at least every FlushInterval. It also records execution rows (Run).
type PGSink struct{ *asyncSink }

// NewPGSink starts a sink writing to store.
func NewPGSink(store *Store, opts PGSinkOptions) *PGSink {
	return &PGSink{newAsyncSink(store, opts)}
}

// asyncSink is the bounded queue + single batch-writer goroutine shared by PGSink and OTLPSink.
type asyncSink struct {
	w    batchWriter
	opts PGSinkOptions

	ch      chan any
	flushCh chan chan error
	stopCh  chan struct{}
	doneCh  chan struct{}
	closed  atomic.Bool
	once    sync.Once

	dropped  atomic.Int64
	written  atomic.Int64
	failed   atomic.Int64
	errLimit *logLimiter
}

func newAsyncSink(w batchWriter, opts PGSinkOptions) *asyncSink {
	opts = opts.withDefaults()
	s := &asyncSink{
		w:        w,
		opts:     opts,
		ch:       make(chan any, opts.BufferSize),
		flushCh:  make(chan chan error),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
		errLimit: newLogLimiter(30 * time.Second),
	}
	go s.run()
	return s
}

// SinkStats are cumulative counters.
type SinkStats struct {
	Dropped int64 `json:"dropped"` // queue full or sink closed
	Written int64 `json:"written"`
	Failed  int64 `json:"failed"` // rows lost to write errors
	Queued  int   `json:"queued"`
}

// Stats returns the sink counters.
func (s *asyncSink) Stats() SinkStats {
	return SinkStats{Dropped: s.dropped.Load(), Written: s.written.Load(), Failed: s.failed.Load(), Queued: len(s.ch)}
}

func (s *asyncSink) enqueue(it any) {
	if s.closed.Load() {
		s.dropped.Add(1)
		return
	}
	select {
	case s.ch <- it:
	default:
		if n := s.dropped.Add(1); s.errLimit.allow() {
			s.opts.Logger.Printf("telemetry queue full (%d); dropped %d item(s) so far", cap(s.ch), n)
		}
	}
}

func (s *asyncSink) Event(ev Event) {
	if ev.ID == "" {
		ev.ID = uuid.NewString()
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now().UTC()
	}
	if ev.Severity == "" {
		ev.Severity = "info"
	}
	s.enqueue(ev)
}

func (s *asyncSink) Span(sp Span) {
	if sp.Status == "" {
		sp.Status = "ok"
	}
	if sp.End.IsZero() {
		sp.End = time.Now().UTC()
	}
	if sp.Start.IsZero() {
		sp.Start = sp.End
	}
	s.enqueue(sp)
}

func (s *asyncSink) Metric(m MetricSample) {
	if m.Time.IsZero() {
		m.Time = time.Now().UTC()
	}
	s.enqueue(m)
}

func (s *asyncSink) Gateway(g GatewayRequest) {
	if g.ID == "" {
		g.ID = uuid.NewString()
	}
	if g.Time.IsZero() {
		g.Time = time.Now().UTC()
	}
	s.enqueue(g)
}

func (s *asyncSink) Audit(a AuditEntry) {
	if a.Time.IsZero() {
		a.Time = time.Now().UTC()
	}
	if a.Outcome == "" {
		a.Outcome = "allowed"
	}
	s.enqueue(a)
}

// Run upserts an execution row (RunRecorder).
func (s *asyncSink) Run(r Run) {
	if r.TurnID == "" {
		return
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Now().UTC()
	}
	s.enqueue(r)
}

// Flush writes everything enqueued before the call.
func (s *asyncSink) Flush(ctx context.Context) error {
	if s.closed.Load() {
		return nil
	}
	reply := make(chan error, 1)
	select {
	case s.flushCh <- reply:
	case <-s.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting items, writes what is queued and stops the writer. It does not close
// the Store.
func (s *asyncSink) Close(ctx context.Context) error {
	s.once.Do(func() {
		s.closed.Store(true)
		close(s.stopCh)
	})
	select {
	case <-s.doneCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *asyncSink) run() {
	defer close(s.doneCh)
	ticker := time.NewTicker(s.opts.FlushInterval)
	defer ticker.Stop()
	b := &batch{}
	write := func() error {
		if b.n == 0 {
			return nil
		}
		err := s.write(b)
		b = &batch{}
		return err
	}
	// drain moves everything currently queued into batches, writing full ones.
	drain := func() error {
		var errs []error
		for {
			select {
			case it := <-s.ch:
				b.add(it)
				if b.n >= s.opts.BatchSize {
					errs = append(errs, write())
				}
			default:
				return errors.Join(errs...)
			}
		}
	}
	for {
		select {
		case it := <-s.ch:
			b.add(it)
			if b.n >= s.opts.BatchSize {
				_ = write()
			}
		case <-ticker.C:
			_ = write()
		case reply := <-s.flushCh:
			err := drain()
			reply <- errors.Join(err, write())
		case <-s.stopCh:
			_ = drain()
			_ = write()
			return
		}
	}
}

func (s *asyncSink) write(b *batch) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.opts.WriteTimeout)
	defer cancel()
	err := s.w.writeBatch(ctx, b)
	if err != nil {
		var be *batchError
		lost := int64(b.n)
		if errors.As(err, &be) {
			lost = int64(be.failed)
		}
		s.failed.Add(lost)
		s.written.Add(int64(b.n) - lost)
		if s.errLimit.allow() {
			s.opts.Logger.Printf("telemetry write failed (%d of %d rows lost): %s", lost, b.n, errkind.Of(err))
		}
		return err
	}
	s.written.Add(int64(b.n))
	return nil
}

// --- Store batch writes ---

type stmt struct {
	sql  string
	args []any
}

// batchError reports how many rows of a batch could not be written.
type batchError struct {
	failed int
	err    error
}

func (e *batchError) Error() string { return e.err.Error() }
func (e *batchError) Unwrap() error { return e.err }

const insertEventSQL = `INSERT INTO events (id, type, source, time, workspace_id, machine_id, instance_id, thread_id, turn_id, trace_id, severity, data)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (id) DO NOTHING`

const insertSpanSQL = `INSERT INTO spans (trace_id, span_id, parent_span_id, name, kind, start_time, end_time, status, status_message, workspace_id, thread_id, turn_id, machine_id, attrs)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT (trace_id, span_id) DO NOTHING`

const insertGatewaySQL = `INSERT INTO gateway_requests (id, time, workspace_id, principal_kind, api_key_id, thread_id, turn_id, route, endpoint, model, status, stream, latency_ms, ttfb_ms, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micros, error)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20) ON CONFLICT (id) DO NOTHING`

const upsertRunSQL = `INSERT INTO runs (turn_id, thread_id, thread_title, machine_id, target_kind, harness, model, status, started_at, completed_at, duration_ms, wake_ms, startup_ms, cost_micros, trace_id, error_code, error_message, workspace_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
ON CONFLICT (turn_id) DO UPDATE SET
	thread_id     = COALESCE(NULLIF(EXCLUDED.thread_id, ''), runs.thread_id),
	thread_title  = COALESCE(NULLIF(EXCLUDED.thread_title, ''), runs.thread_title),
	machine_id    = COALESCE(NULLIF(EXCLUDED.machine_id, ''), runs.machine_id),
	target_kind   = COALESCE(NULLIF(EXCLUDED.target_kind, ''), runs.target_kind),
	harness       = COALESCE(NULLIF(EXCLUDED.harness, ''), runs.harness),
	model         = COALESCE(NULLIF(EXCLUDED.model, ''), runs.model),
	status        = CASE WHEN EXCLUDED.status = 'running' AND runs.status <> 'running' THEN runs.status ELSE EXCLUDED.status END,
	started_at    = LEAST(runs.started_at, EXCLUDED.started_at),
	completed_at  = COALESCE(EXCLUDED.completed_at, runs.completed_at),
	duration_ms   = COALESCE(EXCLUDED.duration_ms, runs.duration_ms),
	wake_ms       = COALESCE(EXCLUDED.wake_ms, runs.wake_ms),
	startup_ms    = COALESCE(EXCLUDED.startup_ms, runs.startup_ms),
	cost_micros   = COALESCE(EXCLUDED.cost_micros, runs.cost_micros),
	trace_id      = COALESCE(NULLIF(EXCLUDED.trace_id, ''), runs.trace_id),
	error_code    = COALESCE(NULLIF(EXCLUDED.error_code, ''), runs.error_code),
	error_message = COALESCE(NULLIF(EXCLUDED.error_message, ''), runs.error_message),
	workspace_id  = COALESCE(NULLIF(EXCLUDED.workspace_id, ''), runs.workspace_id)`

func (s *Store) writeBatch(ctx context.Context, b *batch) error {
	var stmts []stmt
	for _, ev := range b.events {
		stmts = append(stmts, stmt{insertEventSQL, []any{
			clean(ev.ID), clean(ev.Type), clean(ev.Source), ev.Time.UTC(), clean(ev.WorkspaceID), clean(ev.MachineID),
			clean(ev.InstanceID), clean(ev.ThreadID), clean(ev.TurnID), clean(ev.TraceID), cleanSeverity(ev.Severity), jsonObject(ev.Data),
		}})
	}
	for _, sp := range b.spans {
		end := sp.End
		if end.Before(sp.Start) {
			end = sp.Start
		}
		stmts = append(stmts, stmt{insertSpanSQL, []any{
			clean(sp.TraceID), clean(sp.SpanID), clean(sp.ParentSpanID), clean(sp.Name), clean(sp.Kind), sp.Start.UTC(), end.UTC(),
			cleanStatus(sp.Status), clean(sp.StatusMsg), clean(sp.WorkspaceID), clean(sp.ThreadID), clean(sp.TurnID), clean(sp.MachineID), jsonObject(sp.Attrs),
		}})
	}
	for _, g := range b.gateway {
		stmts = append(stmts, stmt{insertGatewaySQL, []any{
			clean(g.ID), g.Time.UTC(), clean(g.WorkspaceID), clean(g.PrincipalKind), clean(g.APIKeyID), clean(g.ThreadID), clean(g.TurnID),
			clean(g.Route), clean(g.Endpoint), clean(g.Model), g.Status, g.Stream, g.LatencyMS, g.TTFBMS,
			g.InputTokens, g.OutputTokens, g.CacheReadTokens, g.CacheWriteTokens, g.CostMicros, clean(g.Error),
		}})
	}
	for _, r := range b.runs {
		var completed *time.Time
		if r.CompletedAt != nil {
			t := r.CompletedAt.UTC()
			completed = &t
		}
		status := r.Status
		if status == "" {
			status = "running"
		}
		stmts = append(stmts, stmt{upsertRunSQL, []any{
			clean(r.TurnID), clean(r.ThreadID), clean(r.ThreadTitle), clean(r.MachineID), clean(r.TargetKind), clean(r.Harness),
			clean(r.Model), clean(status), r.StartedAt.UTC(), completed, r.DurationMS, r.WakeMS, r.StartupMS, r.CostMicros,
			clean(r.TraceID), clean(r.ErrorCode), clean(r.ErrorMessage), clean(r.WorkspaceID),
		}})
	}

	failed := 0
	var errs []error
	if len(stmts) > 0 {
		if n, err := s.execStatements(ctx, stmts); err != nil {
			failed += n
			errs = append(errs, err)
		}
	}
	if len(b.metrics) > 0 {
		rows := make([][]any, 0, len(b.metrics))
		for _, m := range b.metrics {
			rows = append(rows, []any{m.Time.UTC(), clean(m.MachineID), clean(m.NodeID), m.CPUPercent, m.MemUsedBytes, m.MemLimitBytes,
				m.DiskUsedBytes, m.DiskTotalBytes, int32(m.Processes), m.OOMKills, m.NetRxBytes, m.NetTxBytes})
		}
		if _, err := s.pool.CopyFrom(ctx, pgx.Identifier{"machine_metrics"},
			[]string{"time", "machine_id", "node_id", "cpu_percent", "mem_used", "mem_limit", "disk_used", "disk_total", "processes", "oom_kills", "net_rx", "net_tx"},
			pgx.CopyFromRows(rows)); err != nil {
			failed += len(rows)
			errs = append(errs, fmt.Errorf("copy machine_metrics: %w", err))
		}
	}
	if len(b.audit) > 0 {
		rows := make([][]any, 0, len(b.audit))
		for _, a := range b.audit {
			rows = append(rows, []any{a.Time.UTC(), clean(a.WorkspaceID), clean(a.ActorKind), clean(a.ActorID), clean(a.Action), clean(a.Resource), cleanOutcome(a.Outcome), jsonObject(a.Detail)})
		}
		if _, err := s.pool.CopyFrom(ctx, pgx.Identifier{"audit_log"},
			[]string{"time", "workspace_id", "actor_kind", "actor_id", "action", "resource", "outcome", "detail"},
			pgx.CopyFromRows(rows)); err != nil {
			failed += len(rows)
			errs = append(errs, fmt.Errorf("copy audit_log: %w", err))
		}
	}
	if len(errs) > 0 {
		return &batchError{failed: failed, err: errors.Join(errs...)}
	}
	return nil
}

// execStatements sends stmts in one pipelined batch. A pipeline runs as one implicit
// transaction, so if any statement fails they are retried one by one to keep the good rows.
func (s *Store) execStatements(ctx context.Context, stmts []stmt) (failed int, err error) {
	pb := &pgx.Batch{}
	for _, st := range stmts {
		pb.Queue(st.sql, st.args...)
	}
	if err := s.pool.SendBatch(ctx, pb).Close(); err == nil {
		return 0, nil
	} else if ctx.Err() != nil {
		return len(stmts), err
	}
	var first error
	for _, st := range stmts {
		if _, err := s.pool.Exec(ctx, st.sql, st.args...); err != nil {
			failed++
			if first == nil {
				first = err
			}
		}
	}
	return failed, first
}

// clean strips NUL bytes, which Postgres text columns reject.
func clean(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		return strings.ReplaceAll(s, "\x00", "")
	}
	return s
}

func cleanSeverity(s string) string {
	switch s {
	case "warn", "error":
		return s
	case "warning":
		return "warn"
	}
	return "info"
}

// cleanOutcome maps an audit outcome onto allowed|denied|error.
func cleanOutcome(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "allowed", "allow", "ok", "success":
		return "allowed"
	case "denied", "deny", "forbidden", "unauthorized", "rejected":
		return "denied"
	}
	return "error"
}

func cleanStatus(s string) string {
	if s == "error" {
		return "error"
	}
	return "ok"
}

// jsonObject encodes m for a JSONB column ({} when empty or unencodable). \u0000 is removed
// because jsonb rejects it.
func jsonObject(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	out := string(raw)
	if strings.Contains(out, `\u0000`) {
		out = strings.ReplaceAll(out, `\u0000`, "")
	}
	return out
}

// logLimiter allows one log line per window and counts the rest.
type logLimiter struct {
	mu     sync.Mutex
	window time.Duration
	last   time.Time
}

func newLogLimiter(window time.Duration) *logLimiter { return &logLimiter{window: window} }

func (l *logLimiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.last.IsZero() || now.Sub(l.last) >= l.window {
		l.last = now
		return true
	}
	return false
}
