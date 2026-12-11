package telemetry

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// MachineCountsFunc reads machine counts from the main database: machines by display status,
// total (not deleted), memory of awake machines and the plan's memory cap, in GB.
type MachineCountsFunc func(ctx context.Context, workspaceID string) (byStatus map[string]int, total int, awakeMemGB, capGB int)

// BillingTotalsFunc totals the billing ledger in [from, to): machine-minutes, machine cost and
// model cost in micro-USD.
type BillingTotalsFunc func(ctx context.Context, workspaceID string, from, to time.Time) (machineMinutes, machineMicros, modelMicros int64)

// MachineNamesFunc maps machine ids to display names.
type MachineNamesFunc func(ctx context.Context, workspaceID string, ids []string) map[string]string

// Query answers the admin API from the telemetry database. A Query with a nil Store returns
// empty results (and machine/billing numbers from the injected funcs), so /api/admin keeps
// working when the telemetry database is unavailable.
type Query struct {
	store *Store

	// Optional main-database collaborators; nil = zero values.
	MachineCounts MachineCountsFunc
	BillingTotals BillingTotalsFunc
	MachineNames  MachineNamesFunc

	now func() time.Time
}

// NewQuery returns a Query over store (nil allowed).
func NewQuery(store *Store) *Query {
	return &Query{store: store, now: func() time.Time { return time.Now().UTC() }}
}

// Available reports whether the telemetry database is connected.
func (q *Query) Available() bool { return q != nil && q.store != nil }

func (q *Query) clock() time.Time {
	if q.now == nil {
		return time.Now().UTC()
	}
	return q.now().UTC()
}

// ErrInvalidCursor is returned when a `before` cursor names no row.
var ErrInvalidCursor = errors.New("invalid cursor")

// ErrInvalidRange is returned for an unparseable or out-of-bounds range.
var ErrInvalidRange = errors.New("invalid range")

// MaxRange bounds range parameters (beyond any sensible retention).
const MaxRange = 366 * 24 * time.Hour

var rangeRE = regexp.MustCompile(`^(\d+)(m|h|d|w)$`)

// ParseRange parses "15m", "1h", "24h", "7d", "30d", "2w" (a missing value takes def).
func ParseRange(raw, def string) (label string, d time.Duration, err error) {
	label = strings.ToLower(strings.TrimSpace(raw))
	if label == "" {
		label = def
	}
	m := rangeRE.FindStringSubmatch(label)
	if m == nil {
		return "", 0, fmt.Errorf("%w %q (use e.g. 1h, 24h, 7d, 30d)", ErrInvalidRange, raw)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return "", 0, fmt.Errorf("%w %q", ErrInvalidRange, raw)
	}
	unit := map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
	if time.Duration(n) > MaxRange/unit {
		return "", 0, fmt.Errorf("%w %q (max %s)", ErrInvalidRange, raw, "366d")
	}
	return label, time.Duration(n) * unit, nil
}

// BucketFor returns the series bucket unit for a range: hourly up to 48h, daily beyond.
func BucketFor(d time.Duration) (unit string, step time.Duration) {
	if d <= 48*time.Hour {
		return "hour", time.Hour
	}
	return "day", 24 * time.Hour
}

// Page limits.
const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// ClampLimit applies DefaultLimit / MaxLimit.
func ClampLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultLimit
	case n > MaxLimit:
		return MaxLimit
	}
	return n
}

// --- small SQL builder (positional args) ---

type where struct {
	conds []string
	args  []any
}

// add appends cond, replacing each '?' with the next positional parameter.
func (w *where) add(cond string, vals ...any) {
	var b strings.Builder
	i := 0
	for _, r := range cond {
		if r == '?' && i < len(vals) {
			w.args = append(w.args, vals[i])
			fmt.Fprintf(&b, "$%d", len(w.args))
			i++
			continue
		}
		b.WriteRune(r)
	}
	w.conds = append(w.conds, b.String())
}

// ws restricts col to the workspace (platform-level rows with ” are always included).
func (w *where) ws(col, workspaceID string) {
	if workspaceID != "" {
		w.add("("+col+" = ? OR "+col+" = '')", workspaceID)
	}
}

func (w *where) sql() string {
	if len(w.conds) == 0 {
		return "TRUE"
	}
	return strings.Join(w.conds, " AND ")
}

// arg appends a parameter and returns its placeholder.
func (w *where) arg(v any) string {
	w.args = append(w.args, v)
	return fmt.Sprintf("$%d", len(w.args))
}

// prefixOrExact matches "a.b" exactly, "a.*" / "a." as a prefix.
func (w *where) prefixOrExact(col, v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	if strings.HasSuffix(v, "*") || strings.HasSuffix(v, ".") {
		p := strings.TrimSuffix(v, "*")
		w.add(col+" LIKE ?", escapeLike(p)+"%")
		return
	}
	w.add(col+" = ?", v)
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// --- percentiles ---

const pctSQL = `COALESCE(percentile_cont(ARRAY[0.5,0.95,0.99]) WITHIN GROUP (ORDER BY %s)%s, ARRAY[0,0,0]::float8[])`

func pctExpr(col, filter string) string {
	if filter != "" {
		filter = " FILTER (WHERE " + filter + ")"
	}
	return fmt.Sprintf(pctSQL, col, filter)
}

func toPercentiles(vals []float64, count int64) Percentiles {
	p := Percentiles{Count: count}
	if count == 0 || len(vals) < 3 {
		return p
	}
	p.P50, p.P95, p.P99 = round1(vals[0]), round1(vals[1]), round1(vals[2])
	return p
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

func ratio(num, den int64, empty float64) float64 {
	if den <= 0 {
		return empty
	}
	return math.Round(float64(num)/float64(den)*10000) / 10000
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// --- overview ---

// Overview builds AdminOverview for the window ending now.
func (q *Query) Overview(ctx context.Context, workspaceID, rangeLabel string, d time.Duration) (AdminOverview, error) {
	to := q.clock()
	from := to.Add(-d)
	ov := AdminOverview{
		Range:    rangeLabel,
		Machines: OverviewMachines{ByStatus: map[string]int{}},
		Runs:     OverviewRuns{SuccessRate: 1},
		Checkpoint: OverviewCheckpoint{
			RestoreSuccessRate: 1,
		},
		Errors: []Event{},
		Series: []OverviewSeriesPoint{},
	}
	if q.MachineCounts != nil {
		by, total, awake, capGB := q.MachineCounts(ctx, workspaceID)
		for k, v := range by {
			ov.Machines.ByStatus[k] = v
		}
		ov.Machines.Total, ov.Machines.AwakeMemoryGB, ov.Machines.MemoryCapGB = total, awake, capGB
	}
	if q.BillingTotals != nil {
		mm, mmic, model := q.BillingTotals(ctx, workspaceID, from, to)
		ov.Billing = OverviewBilling{MachineMinutes: mm, MachineMicros: mmic, ModelMicros: model}
	}
	if q.store == nil {
		ov.Series = emptySeries(from, to, d)
		return ov, nil
	}
	pool := q.store.pool

	// Runs, cold start, wake.
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("started_at >= ? AND started_at < ?", from, to)
		var durP, startP, wakeP []float64
		var durN, startN, wakeN int64
		err := pool.QueryRow(ctx, `SELECT count(*),
			count(*) FILTER (WHERE status = 'completed'),
			count(*) FILTER (WHERE status = 'failed'),
			count(*) FILTER (WHERE status = 'cancelled'),
			`+pctExpr("duration_ms::float8", "duration_ms IS NOT NULL AND status <> 'running'")+`,
			count(duration_ms) FILTER (WHERE status <> 'running'),
			`+pctExpr("startup_ms::float8", "startup_ms IS NOT NULL")+`,
			count(startup_ms),
			`+pctExpr("wake_ms::float8", "wake_ms IS NOT NULL")+`,
			count(wake_ms)
			FROM runs WHERE `+w.sql(), w.args...).Scan(
			&ov.Runs.Total, &ov.Runs.Completed, &ov.Runs.Failed, &ov.Runs.Cancelled,
			&durP, &durN, &startP, &startN, &wakeP, &wakeN)
		if err != nil {
			return ov, fmt.Errorf("overview runs: %w", err)
		}
		ov.Runs.SuccessRate = ratio(ov.Runs.Completed, ov.Runs.Completed+ov.Runs.Failed, 1)
		ov.Runs.DurationMS = toPercentiles(durP, durN)
		ov.ColdStartMS = toPercentiles(startP, startN)
		ov.WakeMS = toPercentiles(wakeP, wakeN)
	}

	// Gateway.
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("time >= ? AND time < ?", from, to)
		var lat []float64
		var errs int64
		err := pool.QueryRow(ctx, `SELECT count(*),
			count(*) FILTER (WHERE status >= 400 OR error <> ''),
			`+pctExpr("latency_ms::float8", "")+`,
			COALESCE(sum(cost_micros), 0)::bigint
			FROM gateway_requests WHERE `+w.sql(), w.args...).Scan(&ov.Gateway.Requests, &errs, &lat, &ov.Gateway.CostMicros)
		if err != nil {
			return ov, fmt.Errorf("overview gateway: %w", err)
		}
		ov.Gateway.ErrorRate = ratio(errs, ov.Gateway.Requests, 0)
		ov.Gateway.LatencyMS = toPercentiles(lat, ov.Gateway.Requests)
	}

	// Checkpoints and prebuilds (lifecycle events).
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("time >= ? AND time < ?", from, to)
		w.add("(type LIKE 'checkpoint.%' OR type LIKE 'prebuild.%' OR type = 'machine.created')")
		var committed, captureFailed, restored, restoreFailed, created, fromPrebuild int64
		err := pool.QueryRow(ctx, `SELECT
			count(*) FILTER (WHERE type = 'checkpoint.committed'),
			count(*) FILTER (WHERE type = 'checkpoint.failed' AND COALESCE(data->>'phase', 'capture') <> 'restore'),
			count(*) FILTER (WHERE type = 'checkpoint.restored'),
			count(*) FILTER (WHERE type = 'checkpoint.restore_failed' OR (type = 'checkpoint.failed' AND data->>'phase' = 'restore')),
			COALESCE(round(avg(CASE WHEN type = 'checkpoint.committed' AND jsonb_typeof(data->'sizeBytes') = 'number' THEN (data->>'sizeBytes')::numeric END)), 0)::bigint,
			count(*) FILTER (WHERE type = 'prebuild.ready'),
			count(*) FILTER (WHERE type = 'prebuild.failed'),
			count(*) FILTER (WHERE type = 'machine.created'),
			count(*) FILTER (WHERE type = 'machine.created' AND COALESCE(data->>'prebuildId', '') <> '')
			FROM events WHERE `+w.sql(), w.args...).Scan(
			&committed, &captureFailed, &restored, &restoreFailed, &ov.Checkpoint.AvgSizeBytes,
			&ov.Prebuild.Ready, &ov.Prebuild.Failed, &created, &fromPrebuild)
		if err != nil {
			return ov, fmt.Errorf("overview lifecycle: %w", err)
		}
		ov.Checkpoint.Count = committed + captureFailed
		ov.Checkpoint.Failed = captureFailed
		ov.Checkpoint.RestoreSuccessRate = ratio(restored, restored+restoreFailed, 1)
		ov.Prebuild.HitRate = ratio(fromPrebuild, created, 0)
	}

	// Recent errors.
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("severity = 'error' AND time >= ? AND time < ?", from, to)
		evs, err := q.queryEvents(ctx, `SELECT `+eventCols+` FROM events WHERE `+w.sql()+` ORDER BY time DESC, id DESC LIMIT 20`, w.args...)
		if err != nil {
			return ov, fmt.Errorf("overview errors: %w", err)
		}
		ov.Errors = evs
	}

	series, err := q.overviewSeries(ctx, workspaceID, from, to, d)
	if err != nil {
		return ov, err
	}
	ov.Series = series
	return ov, nil
}

// bucketSQL returns the date_trunc unit and generate_series step as SQL literals (internal
// constants, never user input).
func bucketSQL(d time.Duration) (unit, step string) {
	if _, s := BucketFor(d); s == time.Hour {
		return "'hour'", "'1 hour'::interval"
	}
	return "'day'", "'1 day'::interval"
}

// machineScope restricts a machine_id column to machines seen in the workspace's events
// (machine metric samples carry no workspace id). Empty workspace = all machines.
func machineScope(w *where, col, workspaceID string) string {
	if workspaceID == "" {
		return "TRUE"
	}
	return col + " IN (SELECT DISTINCT machine_id FROM events WHERE workspace_id = " + w.arg(workspaceID) + " AND machine_id <> '')"
}

func emptySeries(from, to time.Time, d time.Duration) []OverviewSeriesPoint {
	_, step := BucketFor(d)
	out := []OverviewSeriesPoint{}
	for t := truncUTC(from, step); !t.After(to); t = t.Add(step) {
		out = append(out, OverviewSeriesPoint{T: rfc3339(t)})
	}
	return out
}

func truncUTC(t time.Time, step time.Duration) time.Time {
	t = t.UTC()
	if step >= 24*time.Hour {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	return t.Truncate(step)
}

func (q *Query) overviewSeries(ctx context.Context, workspaceID string, from, to time.Time, d time.Duration) ([]OverviewSeriesPoint, error) {
	pu, ps := bucketSQL(d)
	w := &where{}
	pf, pt := w.arg(from), w.arg(to)
	wsCond := func(col string) string {
		if workspaceID == "" {
			return "TRUE"
		}
		p := w.arg(workspaceID)
		return "(" + col + " = " + p + " OR " + col + " = '')"
	}
	bucket := func(col string) string { return "date_trunc(" + pu + ", " + col + ", 'UTC')" }
	inRange := func(col string) string {
		return col + " >= " + pf + "::timestamptz AND " + col + " < " + pt + "::timestamptz"
	}
	sql := `WITH b AS (
		SELECT g AS t FROM generate_series(` + bucket(pf+"::timestamptz") + `, ` + bucket(pt+"::timestamptz") + `, ` + ps + `) g
	), r AS (
		SELECT ` + bucket("started_at") + ` AS t, count(*) AS runs, count(*) FILTER (WHERE status = 'failed') AS failures
		FROM runs WHERE ` + wsCond("workspace_id") + ` AND ` + inRange("started_at") + ` GROUP BY 1
	), rc AS (
		SELECT ` + bucket("r.started_at") + ` AS t, sum(r.cost_micros) AS cost
		FROM runs r WHERE ` + wsCond("r.workspace_id") + ` AND ` + inRange("r.started_at") + ` AND r.cost_micros IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM gateway_requests g WHERE g.turn_id = r.turn_id)
		GROUP BY 1
	), gw AS (
		SELECT ` + bucket("time") + ` AS t, count(*) AS n, sum(cost_micros) AS cost
		FROM gateway_requests WHERE ` + wsCond("workspace_id") + ` AND ` + inRange("time") + ` GROUP BY 1
	), am AS (
		SELECT t, count(DISTINCT machine_id) AS n FROM (
			SELECT ` + bucket("time") + ` AS t, machine_id FROM machine_metrics WHERE ` + inRange("time") + ` AND ` + machineScope(w, "machine_id", workspaceID) + `
			UNION ALL
			SELECT ` + bucket("started_at") + `, machine_id FROM runs WHERE machine_id <> '' AND ` + wsCond("workspace_id") + ` AND ` + inRange("started_at") + `
		) x GROUP BY t
	)
	SELECT b.t, COALESCE(r.runs, 0), COALESCE(r.failures, 0), COALESCE(am.n, 0), COALESCE(gw.n, 0),
		(COALESCE(gw.cost, 0) + COALESCE(rc.cost, 0))::bigint
	FROM b
	LEFT JOIN r ON r.t = b.t
	LEFT JOIN rc ON rc.t = b.t
	LEFT JOIN gw ON gw.t = b.t
	LEFT JOIN am ON am.t = b.t
	ORDER BY b.t`
	rows, err := q.store.pool.Query(ctx, sql, w.args...)
	if err != nil {
		return nil, fmt.Errorf("overview series: %w", err)
	}
	defer rows.Close()
	out := []OverviewSeriesPoint{}
	for rows.Next() {
		var t time.Time
		var p OverviewSeriesPoint
		if err := rows.Scan(&t, &p.Runs, &p.Failures, &p.AwakeMachines, &p.GatewayRequests, &p.CostMicros); err != nil {
			return nil, err
		}
		p.T = rfc3339(t)
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- events ---

const eventCols = `id, type, source, time, workspace_id, machine_id, instance_id, thread_id, turn_id, trace_id, severity, data`

func (q *Query) queryEvents(ctx context.Context, sql string, args ...any) ([]Event, error) {
	rows, err := q.store.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.ID, &ev.Type, &ev.Source, &ev.Time, &ev.WorkspaceID, &ev.MachineID, &ev.InstanceID,
			&ev.ThreadID, &ev.TurnID, &ev.TraceID, &ev.Severity, &ev.Data); err != nil {
			return nil, err
		}
		ev.Time = ev.Time.UTC()
		out = append(out, ev)
	}
	return out, rows.Err()
}

// EventFilter filters GET /api/admin/events. Type "machine.*" matches a prefix.
type EventFilter struct {
	Type      string
	MachineID string
	ThreadID  string
	TurnID    string
	TraceID   string
	Severity  string
	Limit     int
	Before    string // event id or RFC3339 time; returns strictly older events
}

// Events lists events newest first.
func (q *Query) Events(ctx context.Context, workspaceID string, f EventFilter) ([]Event, error) {
	if q.store == nil {
		return []Event{}, nil
	}
	w := &where{}
	w.ws("workspace_id", workspaceID)
	w.prefixOrExact("type", f.Type)
	for col, v := range map[string]string{"machine_id": f.MachineID, "thread_id": f.ThreadID, "turn_id": f.TurnID, "trace_id": f.TraceID, "severity": f.Severity} {
		if v = strings.TrimSpace(v); v != "" {
			w.add(col+" = ?", v)
		}
	}
	if err := q.cursor(ctx, w, f.Before, "events", "id", "time"); err != nil {
		return nil, err
	}
	return q.queryEvents(ctx, `SELECT `+eventCols+` FROM events WHERE `+w.sql()+` ORDER BY time DESC, id DESC LIMIT `+strconv.Itoa(ClampLimit(f.Limit)), w.args...)
}

// MachineEvents lists a machine's events newest first (W2: GET /api/machines/{id}/events).
func (q *Query) MachineEvents(ctx context.Context, machineID string, limit int) ([]Event, error) {
	return q.Events(ctx, "", EventFilter{MachineID: machineID, Limit: limit})
}

// cursor adds a keyset condition for `before`: an RFC3339 time (timeCol < t) or a row id
// ((timeCol, idCol) < that row's).
func (q *Query) cursor(ctx context.Context, w *where, before, table, idCol, timeCol string) error {
	before = strings.TrimSpace(before)
	if before == "" {
		return nil
	}
	if t, err := time.Parse(time.RFC3339Nano, before); err == nil {
		w.add(timeCol+" < ?", t)
		return nil
	}
	var t time.Time
	err := q.store.pool.QueryRow(ctx, `SELECT `+timeCol+` FROM `+table+` WHERE `+idCol+` = $1`, before).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %q", ErrInvalidCursor, before)
	}
	if err != nil {
		return err
	}
	w.add("("+timeCol+", "+idCol+") < (?, ?)", t, before)
	return nil
}

// --- runs ---

// RunFilter filters GET /api/admin/runs.
type RunFilter struct {
	Status    string
	MachineID string
	ThreadID  string
	Limit     int
	Before    string // turn id or RFC3339 time (startedAt)
}

const runCols = `r.turn_id, r.thread_id, r.thread_title, r.machine_id, r.target_kind, r.harness, r.model, r.status,
	r.started_at, r.duration_ms, r.wake_ms,
	COALESCE((SELECT sum(g.cost_micros) FROM gateway_requests g WHERE g.turn_id = r.turn_id HAVING count(*) > 0), r.cost_micros)::bigint,
	r.trace_id, r.error_code`

// Runs lists executions newest first.
func (q *Query) Runs(ctx context.Context, workspaceID string, f RunFilter) ([]AdminRun, error) {
	if q.store == nil {
		return []AdminRun{}, nil
	}
	w := &where{}
	w.ws("r.workspace_id", workspaceID)
	for col, v := range map[string]string{"r.status": f.Status, "r.machine_id": f.MachineID, "r.thread_id": f.ThreadID} {
		if v = strings.TrimSpace(v); v != "" {
			w.add(col+" = ?", v)
		}
	}
	if err := q.cursor(ctx, w, f.Before, "runs r", "r.turn_id", "r.started_at"); err != nil {
		return nil, err
	}
	rows, err := q.store.pool.Query(ctx, `SELECT `+runCols+` FROM runs r WHERE `+w.sql()+
		` ORDER BY r.started_at DESC, r.turn_id DESC LIMIT `+strconv.Itoa(ClampLimit(f.Limit)), w.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminRun{}
	for rows.Next() {
		var r AdminRun
		var started time.Time
		if err := rows.Scan(&r.TurnID, &r.ThreadID, &r.ThreadTitle, &r.MachineID, &r.TargetKind, &r.Harness, &r.Model, &r.Status,
			&started, &r.DurationMS, &r.WakeMS, &r.CostMicros, &r.TraceID, &r.ErrorCode); err != nil {
			return nil, err
		}
		r.StartedAt = started.UTC().Format(time.RFC3339Nano)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Trace returns the spans and events of a turn (turnID may also be a trace id).
func (q *Query) Trace(ctx context.Context, workspaceID, turnID string) (AdminTrace, error) {
	if q.store == nil {
		return AdminTrace{}, ErrNoTrace
	}
	pool := q.store.pool
	tr := AdminTrace{TurnID: turnID, Spans: []TraceSpan{}, Events: []Event{}}
	w := &where{}
	w.ws("workspace_id", workspaceID)
	w.add("turn_id = ?", turnID)
	err := pool.QueryRow(ctx, `SELECT trace_id FROM runs WHERE `+w.sql(), w.args...).Scan(&tr.TraceID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return tr, err
	}
	runFound := err == nil
	if tr.TraceID == "" {
		err := pool.QueryRow(ctx, `SELECT trace_id FROM spans WHERE `+w.sql()+` ORDER BY start_time LIMIT 1`, w.args...).Scan(&tr.TraceID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return tr, err
		}
	}
	if tr.TraceID == "" && ValidTraceID(turnID) {
		tr.TraceID, tr.TurnID = turnID, ""
	}
	if tr.TraceID != "" || tr.TurnID != "" {
		sw := &where{}
		sw.ws("workspace_id", workspaceID)
		switch {
		case tr.TraceID != "" && tr.TurnID != "":
			sw.add("(trace_id = ? OR turn_id = ?)", tr.TraceID, tr.TurnID)
		case tr.TraceID != "":
			sw.add("trace_id = ?", tr.TraceID)
		default:
			sw.add("turn_id = ?", tr.TurnID)
		}
		rows, err := pool.Query(ctx, `SELECT trace_id, span_id, parent_span_id, name, kind, start_time, end_time, status, status_message,
			thread_id, turn_id, machine_id, attrs FROM spans WHERE `+sw.sql()+` ORDER BY start_time, (parent_span_id = '') DESC, span_id`, sw.args...)
		if err != nil {
			return tr, err
		}
		var rootSpanID string
		for rows.Next() {
			var sp TraceSpan
			var start, end time.Time
			if err := rows.Scan(&sp.TraceID, &sp.SpanID, &sp.ParentSpanID, &sp.Name, &sp.Kind, &start, &end, &sp.Status, &sp.StatusMsg,
				&sp.ThreadID, &sp.TurnID, &sp.MachineID, &sp.Attrs); err != nil {
				rows.Close()
				return tr, err
			}
			sp.Start, sp.End = start.UTC().Format(time.RFC3339Nano), end.UTC().Format(time.RFC3339Nano)
			if tr.TurnID == "" && sp.TurnID != "" {
				tr.TurnID = sp.TurnID
			}
			if rootSpanID == "" && sp.ParentSpanID == "" && sp.Name == "turn" {
				rootSpanID = sp.SpanID
			}
			tr.Spans = append(tr.Spans, sp)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return tr, err
		}
		// Spans associated by turn_id whose caller did not forward W3C traceparent (e.g.
		// gateway `model.call` spans from a CLI harness) start with an empty parent_span_id;
		// nest them under the root `turn` span so waterfalls render one tree.
		if rootSpanID != "" {
			for i := range tr.Spans {
				if tr.Spans[i].ParentSpanID == "" && tr.Spans[i].SpanID != rootSpanID {
					tr.Spans[i].ParentSpanID = rootSpanID
				}
			}
		}
	}
	ew := &where{}
	ew.ws("workspace_id", workspaceID)
	switch {
	case tr.TraceID != "" && tr.TurnID != "":
		ew.add("(trace_id = ? OR turn_id = ?)", tr.TraceID, tr.TurnID)
	case tr.TraceID != "":
		ew.add("trace_id = ?", tr.TraceID)
	default:
		ew.add("turn_id = ?", turnID)
	}
	evs, err := q.queryEvents(ctx, `SELECT `+eventCols+` FROM events WHERE `+ew.sql()+` ORDER BY time, id LIMIT 1000`, ew.args...)
	if err != nil {
		return tr, err
	}
	tr.Events = evs
	if tr.TraceID == "" {
		for _, ev := range tr.Events {
			if ev.TraceID != "" {
				tr.TraceID = ev.TraceID
				break
			}
		}
	}
	if !runFound && len(tr.Spans) == 0 && len(tr.Events) == 0 {
		return tr, ErrNoTrace
	}
	return tr, nil
}

// --- stability ---

// Stability builds AdminStability for the window ending now.
func (q *Query) Stability(ctx context.Context, workspaceID, rangeLabel string, d time.Duration) (AdminStability, error) {
	to := q.clock()
	from := to.Add(-d)
	st := AdminStability{
		Range:         rangeLabel,
		MachineErrors: []MachineErrorCount{},
		FailureCodes:  []FailureCodeCount{},
		Lifecycle:     []LifecycleStat{},
		Series:        []StabilitySeriesPoint{},
	}
	if q.store == nil {
		_, step := BucketFor(d)
		for t := truncUTC(from, step); !t.After(to); t = t.Add(step) {
			st.Series = append(st.Series, StabilitySeriesPoint{T: rfc3339(t)})
		}
		return st, nil
	}
	pool := q.store.pool

	// Machine errors (top 20).
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("severity = 'error' AND machine_id <> '' AND time >= ? AND time < ?", from, to)
		rows, err := pool.Query(ctx, `SELECT machine_id, count(*),
			(array_agg(COALESCE(NULLIF(data->>'error', ''), NULLIF(data->>'message', ''), type) ORDER BY time DESC))[1]
			FROM events WHERE `+w.sql()+` GROUP BY machine_id ORDER BY count(*) DESC, machine_id LIMIT 20`, w.args...)
		if err != nil {
			return st, fmt.Errorf("stability machine errors: %w", err)
		}
		var ids []string
		for rows.Next() {
			var m MachineErrorCount
			if err := rows.Scan(&m.MachineID, &m.Errors, &m.LastError); err != nil {
				rows.Close()
				return st, err
			}
			ids = append(ids, m.MachineID)
			st.MachineErrors = append(st.MachineErrors, m)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return st, err
		}
		var names map[string]string
		if q.MachineNames != nil && len(ids) > 0 {
			names = q.MachineNames(ctx, workspaceID, ids)
		}
		for i := range st.MachineErrors {
			if n := names[st.MachineErrors[i].MachineID]; n != "" {
				st.MachineErrors[i].Name = n
			} else {
				st.MachineErrors[i].Name = st.MachineErrors[i].MachineID
			}
		}
	}

	// Failure codes.
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("status = 'failed' AND started_at >= ? AND started_at < ?", from, to)
		rows, err := pool.Query(ctx, `SELECT COALESCE(NULLIF(error_code, ''), 'turn_failed') AS code, count(*)
			FROM runs WHERE `+w.sql()+` GROUP BY 1 ORDER BY 2 DESC, 1`, w.args...)
		if err != nil {
			return st, fmt.Errorf("stability failure codes: %w", err)
		}
		for rows.Next() {
			var c FailureCodeCount
			if err := rows.Scan(&c.Code, &c.Count); err != nil {
				rows.Close()
				return st, err
			}
			st.FailureCodes = append(st.FailureCodes, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return st, err
		}
	}

	// Lifecycle: spans by name and lifecycle events by type, merged on the name.
	{
		w := &where{}
		ws := "TRUE"
		if workspaceID != "" {
			p := w.arg(workspaceID)
			ws = "(workspace_id = " + p + " OR workspace_id = '')"
		}
		pf, pt := w.arg(from), w.arg(to)
		rows, err := pool.Query(ctx, `SELECT type, sum(cnt)::bigint, sum(failed)::bigint, COALESCE(max(p95), 0) FROM (
			SELECT name AS type, count(*) AS cnt, count(*) FILTER (WHERE status = 'error') AS failed,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY duration_ms) AS p95
			FROM spans WHERE `+ws+` AND start_time >= `+pf+`::timestamptz AND start_time < `+pt+`::timestamptz
				AND (name LIKE 'machine.%' OR name LIKE 'checkpoint.%' OR name LIKE 'prebuild.%' OR name LIKE 'lease.%')
			GROUP BY name
			UNION ALL
			SELECT type, count(*), count(*) FILTER (WHERE severity = 'error' OR type LIKE '%failed' OR type LIKE '%.error'),
				percentile_cont(0.95) WITHIN GROUP (ORDER BY (data->>'durationMs')::float8) FILTER (WHERE jsonb_typeof(data->'durationMs') = 'number')
			FROM events WHERE `+ws+` AND time >= `+pf+`::timestamptz AND time < `+pt+`::timestamptz
				AND (type LIKE 'machine.%' OR type LIKE 'checkpoint.%' OR type LIKE 'prebuild.%' OR type LIKE 'lease.%')
			GROUP BY type
		) x GROUP BY type ORDER BY sum(cnt) DESC, type`, w.args...)
		if err != nil {
			return st, fmt.Errorf("stability lifecycle: %w", err)
		}
		for rows.Next() {
			var l LifecycleStat
			if err := rows.Scan(&l.Type, &l.Count, &l.Failed, &l.P95MS); err != nil {
				rows.Close()
				return st, err
			}
			l.P95MS = round1(l.P95MS)
			st.Lifecycle = append(st.Lifecycle, l)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return st, err
		}
	}

	// Counters.
	{
		w := &where{}
		w.ws("workspace_id", workspaceID)
		w.add("time >= ? AND time < ?", from, to)
		var oomEvents int64
		err := pool.QueryRow(ctx, `SELECT
			COALESCE(sum(CASE WHEN type = 'machine.oom' THEN CASE WHEN jsonb_typeof(data->'count') = 'number' THEN (data->>'count')::numeric ELSE 1 END END), 0)::bigint,
			count(*) FILTER (WHERE type = 'node.disconnected'),
			count(*) FILTER (WHERE type LIKE 'reconciler.%')
			FROM events WHERE `+w.sql(), w.args...).Scan(&oomEvents, &st.DaemonDisconnects, &st.ReconcilerRepairs)
		if err != nil {
			return st, fmt.Errorf("stability counters: %w", err)
		}
		var oomMetrics int64
		mw := &where{}
		mf, mt := mw.arg(from), mw.arg(to)
		scope := machineScope(mw, "machine_id", workspaceID)
		if err := pool.QueryRow(ctx, `SELECT COALESCE(sum(d), 0)::bigint FROM (`+oomDeltaSQL(mf, mt, "", scope)+`) x`, mw.args...).Scan(&oomMetrics); err != nil {
			return st, fmt.Errorf("stability oom: %w", err)
		}
		st.OOMKills = max(oomEvents, oomMetrics)
	}

	series, err := q.stabilitySeries(ctx, workspaceID, from, to, d)
	if err != nil {
		return st, err
	}
	st.Series = series
	return st, nil
}

// oomDeltaSQL yields rows (t, d): OOM kills added between consecutive samples of a machine
// (cumulative counter; a drop means a new instance, whose count is all new).
func oomDeltaSQL(from, to, bucketUnit, scope string) string {
	t := "NULL::timestamptz"
	if bucketUnit != "" {
		t = "date_trunc(" + bucketUnit + ", time, 'UTC')"
	}
	return `SELECT ` + t + ` AS t, CASE WHEN prev IS NULL THEN 0 WHEN oom_kills >= prev THEN oom_kills - prev ELSE oom_kills END AS d
		FROM (SELECT time, oom_kills, lag(oom_kills) OVER (PARTITION BY machine_id, node_id ORDER BY time) AS prev
			FROM machine_metrics WHERE time >= ` + from + `::timestamptz AND time < ` + to + `::timestamptz AND ` + scope + `) s`
}

func (q *Query) stabilitySeries(ctx context.Context, workspaceID string, from, to time.Time, d time.Duration) ([]StabilitySeriesPoint, error) {
	pu, ps := bucketSQL(d)
	w := &where{}
	pf, pt := w.arg(from), w.arg(to)
	ws := "TRUE"
	if workspaceID != "" {
		p := w.arg(workspaceID)
		ws = "(workspace_id = " + p + " OR workspace_id = '')"
	}
	bucket := func(col string) string { return "date_trunc(" + pu + ", " + col + ", 'UTC')" }
	scope := machineScope(w, "machine_id", workspaceID)
	sql := `WITH b AS (
		SELECT g AS t FROM generate_series(` + bucket(pf+"::timestamptz") + `, ` + bucket(pt+"::timestamptz") + `, ` + ps + `) g
	), e AS (
		SELECT ` + bucket("time") + ` AS t,
			count(*) FILTER (WHERE severity = 'error') AS errors,
			count(*) FILTER (WHERE type = 'machine.waking') AS wakes,
			count(*) FILTER (WHERE type = 'machine.sleeping') AS sleeps,
			COALESCE(sum(CASE WHEN type = 'machine.oom' THEN CASE WHEN jsonb_typeof(data->'count') = 'number' THEN (data->>'count')::numeric ELSE 1 END END), 0) AS oom
		FROM events WHERE ` + ws + ` AND time >= ` + pf + `::timestamptz AND time < ` + pt + `::timestamptz GROUP BY 1
	), m AS (
		SELECT t, sum(d) AS oom FROM (` + oomDeltaSQL(pf, pt, pu, scope) + `) x GROUP BY t
	)
	SELECT b.t, COALESCE(e.errors, 0), COALESCE(e.wakes, 0), COALESCE(e.sleeps, 0),
		GREATEST(COALESCE(e.oom, 0), COALESCE(m.oom, 0))::bigint
	FROM b LEFT JOIN e ON e.t = b.t LEFT JOIN m ON m.t = b.t ORDER BY b.t`
	rows, err := q.store.pool.Query(ctx, sql, w.args...)
	if err != nil {
		return nil, fmt.Errorf("stability series: %w", err)
	}
	defer rows.Close()
	out := []StabilitySeriesPoint{}
	for rows.Next() {
		var t time.Time
		var p StabilitySeriesPoint
		if err := rows.Scan(&t, &p.Errors, &p.Wakes, &p.Sleeps, &p.OOM); err != nil {
			return nil, err
		}
		p.T = rfc3339(t)
		out = append(out, p)
	}
	return out, rows.Err()
}

// --- gateway & audit ---

// GatewayFilter filters GET /api/admin/gateway.
type GatewayFilter struct {
	APIKeyID string
	ThreadID string
	TurnID   string
	Model    string
	Limit    int
	Before   string // request id or RFC3339 time
}

// GatewayRequests lists gateway calls newest first.
func (q *Query) GatewayRequests(ctx context.Context, workspaceID string, f GatewayFilter) ([]GatewayRequest, error) {
	if q.store == nil {
		return []GatewayRequest{}, nil
	}
	w := &where{}
	w.ws("workspace_id", workspaceID)
	for col, v := range map[string]string{"api_key_id": f.APIKeyID, "thread_id": f.ThreadID, "turn_id": f.TurnID, "model": f.Model} {
		if v = strings.TrimSpace(v); v != "" {
			w.add(col+" = ?", v)
		}
	}
	if err := q.cursor(ctx, w, f.Before, "gateway_requests", "id", "time"); err != nil {
		return nil, err
	}
	rows, err := q.store.pool.Query(ctx, `SELECT id, time, workspace_id, principal_kind, api_key_id, thread_id, turn_id, route, endpoint, model,
		status, stream, latency_ms, ttfb_ms, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micros, error
		FROM gateway_requests WHERE `+w.sql()+` ORDER BY time DESC, id DESC LIMIT `+strconv.Itoa(ClampLimit(f.Limit)), w.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GatewayRequest{}
	for rows.Next() {
		var g GatewayRequest
		var status int32
		if err := rows.Scan(&g.ID, &g.Time, &g.WorkspaceID, &g.PrincipalKind, &g.APIKeyID, &g.ThreadID, &g.TurnID, &g.Route, &g.Endpoint, &g.Model,
			&status, &g.Stream, &g.LatencyMS, &g.TTFBMS, &g.InputTokens, &g.OutputTokens, &g.CacheReadTokens, &g.CacheWriteTokens, &g.CostMicros, &g.Error); err != nil {
			return nil, err
		}
		g.Status = int(status)
		g.Time = g.Time.UTC()
		out = append(out, g)
	}
	return out, rows.Err()
}

// AuditFilter filters GET /api/admin/audit. Action "api_key.*" matches a prefix.
type AuditFilter struct {
	Action  string
	ActorID string
	Outcome string
	Limit   int
	Before  string // entry id (numeric) or RFC3339 time
}

// Audit lists audit entries newest first.
func (q *Query) Audit(ctx context.Context, workspaceID string, f AuditFilter) ([]AuditLogEntry, error) {
	if q.store == nil {
		return []AuditLogEntry{}, nil
	}
	w := &where{}
	w.ws("workspace_id", workspaceID)
	w.prefixOrExact("action", f.Action)
	if v := strings.TrimSpace(f.ActorID); v != "" {
		w.add("actor_id = ?", v)
	}
	if v := strings.TrimSpace(f.Outcome); v != "" {
		w.add("outcome = ?", v)
	}
	if b := strings.TrimSpace(f.Before); b != "" {
		if id, err := strconv.ParseInt(b, 10, 64); err == nil {
			w.add("id < ?", id)
		} else if t, err := time.Parse(time.RFC3339Nano, b); err == nil {
			w.add("time < ?", t)
		} else {
			return nil, fmt.Errorf("%w: %q", ErrInvalidCursor, b)
		}
	}
	rows, err := q.store.pool.Query(ctx, `SELECT id, time, workspace_id, actor_kind, actor_id, action, resource, outcome, detail
		FROM audit_log WHERE `+w.sql()+` ORDER BY id DESC LIMIT `+strconv.Itoa(ClampLimit(f.Limit)), w.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditLogEntry{}
	for rows.Next() {
		var a AuditLogEntry
		var t time.Time
		if err := rows.Scan(&a.ID, &t, &a.WorkspaceID, &a.ActorKind, &a.ActorID, &a.Action, &a.Resource, &a.Outcome, &a.Detail); err != nil {
			return nil, err
		}
		a.Time = t.UTC().Format(time.RFC3339Nano)
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- machine metrics ---

// MaxMetricPoints caps a metrics series; denser samples are averaged (cpu) or maxed
// (memory, disk, counters) per bucket.
const MaxMetricPoints = 360

// MachineMetrics returns a machine's samples since `since`, oldest first, downsampled to at
// most MaxMetricPoints (W2: GET /api/machines/{id}/metrics).
func (q *Query) MachineMetrics(ctx context.Context, machineID string, since time.Time) ([]MetricSample, error) {
	if q.store == nil {
		return []MetricSample{}, nil
	}
	now := q.clock()
	if since.IsZero() || since.After(now) {
		since = now.Add(-time.Hour)
	}
	bucket := now.Sub(since) / MaxMetricPoints
	if bucket < time.Second {
		bucket = time.Second
	}
	rows, err := q.store.pool.Query(ctx, `SELECT max(time), max(node_id), avg(cpu_percent), max(mem_used), max(mem_limit), max(disk_used), max(disk_total),
		max(processes), max(oom_kills), max(net_rx), max(net_tx)
		FROM machine_metrics WHERE machine_id = $1 AND time >= $2
		GROUP BY date_bin($3::interval, time, TIMESTAMPTZ 'epoch') ORDER BY 1 LIMIT $4`,
		machineID, since, fmt.Sprintf("%d milliseconds", bucket.Milliseconds()), MaxMetricPoints+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MetricSample{}
	for rows.Next() {
		m := MetricSample{MachineID: machineID}
		var procs int32
		if err := rows.Scan(&m.Time, &m.NodeID, &m.CPUPercent, &m.MemUsedBytes, &m.MemLimitBytes, &m.DiskUsedBytes, &m.DiskTotalBytes,
			&procs, &m.OOMKills, &m.NetRxBytes, &m.NetTxBytes); err != nil {
			return nil, err
		}
		m.Processes = int(procs)
		m.Time = m.Time.UTC()
		m.CPUPercent = round1(m.CPUPercent)
		out = append(out, m)
	}
	return out, rows.Err()
}

// MachineMetricsSeries is GET /api/admin/machines/{id}/metrics for the window ending now.
func (q *Query) MachineMetricsSeries(ctx context.Context, machineID string, d time.Duration) (MachineMetricsSeries, error) {
	samples, err := q.MachineMetrics(ctx, machineID, q.clock().Add(-d))
	return MachineMetricsSeries{MachineID: machineID, Samples: samples}, err
}

// LatestMetrics returns the newest sample per machine.
func (q *Query) LatestMetrics(ctx context.Context, machineIDs []string) (map[string]MetricSample, error) {
	out := map[string]MetricSample{}
	if q.store == nil || len(machineIDs) == 0 {
		return out, nil
	}
	rows, err := q.store.pool.Query(ctx, `SELECT DISTINCT ON (machine_id) time, machine_id, node_id, cpu_percent, mem_used, mem_limit,
		disk_used, disk_total, processes, oom_kills, net_rx, net_tx
		FROM machine_metrics WHERE machine_id = ANY($1) AND time > now() - interval '1 day'
		ORDER BY machine_id, time DESC`, machineIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MetricSample
		var procs int32
		if err := rows.Scan(&m.Time, &m.MachineID, &m.NodeID, &m.CPUPercent, &m.MemUsedBytes, &m.MemLimitBytes,
			&m.DiskUsedBytes, &m.DiskTotalBytes, &procs, &m.OOMKills, &m.NetRxBytes, &m.NetTxBytes); err != nil {
			return nil, err
		}
		m.Processes = int(procs)
		m.Time = m.Time.UTC()
		out[m.MachineID] = m
	}
	return out, rows.Err()
}
