package telemetry

// Admin API response shapes. JSON field names mirror packages/core/protocol/admin.ts exactly
// (tests check the marshalled keys against that file).

// TraceSpan is a span as returned by the admin trace API (no workspace id).
type TraceSpan struct {
	TraceID      string         `json:"traceId"`
	SpanID       string         `json:"spanId"`
	ParentSpanID string         `json:"parentSpanId,omitempty"`
	Name         string         `json:"name"`
	Kind         string         `json:"kind,omitempty"`
	Start        string         `json:"start"`
	End          string         `json:"end"`
	Status       string         `json:"status"`
	StatusMsg    string         `json:"statusMessage,omitempty"`
	ThreadID     string         `json:"threadId,omitempty"`
	TurnID       string         `json:"turnId,omitempty"`
	MachineID    string         `json:"machineId,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
}

// AuditLogEntry is an audit row with its sequence id.
type AuditLogEntry struct {
	ID          int64          `json:"id"`
	Time        string         `json:"time"`
	WorkspaceID string         `json:"workspaceId"`
	ActorKind   string         `json:"actorKind"`
	ActorID     string         `json:"actorId"`
	Action      string         `json:"action"`
	Resource    string         `json:"resource"`
	Outcome     string         `json:"outcome"`
	Detail      map[string]any `json:"detail,omitempty"`
}

// Percentiles summarizes a distribution (values in ms; zero when Count is 0).
type Percentiles struct {
	P50   float64 `json:"p50"`
	P95   float64 `json:"p95"`
	P99   float64 `json:"p99"`
	Count int64   `json:"count"`
}

// AdminOverview is GET /api/admin/overview. Rates are fractions in [0,1].
type AdminOverview struct {
	Range       string                `json:"range"`
	Machines    OverviewMachines      `json:"machines"`
	Runs        OverviewRuns          `json:"runs"`
	ColdStartMS Percentiles           `json:"coldStartMs"`
	WakeMS      Percentiles           `json:"wakeMs"`
	Checkpoint  OverviewCheckpoint    `json:"checkpoint"`
	Prebuild    OverviewPrebuild      `json:"prebuild"`
	Gateway     OverviewGateway       `json:"gateway"`
	Billing     OverviewBilling       `json:"billing"`
	Errors      []Event               `json:"errors"`
	Series      []OverviewSeriesPoint `json:"series"`
}

// OverviewMachines counts machines by display status (from the main database).
type OverviewMachines struct {
	Total         int            `json:"total"`
	ByStatus      map[string]int `json:"byStatus"`
	AwakeMemoryGB int            `json:"awakeMemoryGb"`
	MemoryCapGB   int            `json:"memoryCapGb"`
}

// OverviewRuns summarizes executions in the range. SuccessRate = completed/(completed+failed),
// 1 when nothing finished.
type OverviewRuns struct {
	Total       int64       `json:"total"`
	Completed   int64       `json:"completed"`
	Failed      int64       `json:"failed"`
	Cancelled   int64       `json:"cancelled"`
	SuccessRate float64     `json:"successRate"`
	DurationMS  Percentiles `json:"durationMs"`
}

// OverviewCheckpoint summarizes checkpoint captures (Count = attempts) and restores.
type OverviewCheckpoint struct {
	Count              int64   `json:"count"`
	Failed             int64   `json:"failed"`
	RestoreSuccessRate float64 `json:"restoreSuccessRate"`
	AvgSizeBytes       int64   `json:"avgSizeBytes"`
}

// OverviewPrebuild: HitRate = machines created from a prebuild / machines created.
type OverviewPrebuild struct {
	HitRate float64 `json:"hitRate"`
	Ready   int64   `json:"ready"`
	Failed  int64   `json:"failed"`
}

// OverviewGateway summarizes model gateway calls. ErrorRate = (status ≥ 400 or error) / requests.
type OverviewGateway struct {
	Requests   int64       `json:"requests"`
	ErrorRate  float64     `json:"errorRate"`
	LatencyMS  Percentiles `json:"latencyMs"`
	CostMicros int64       `json:"costMicros"`
}

// OverviewBilling totals the billing ledger over the range (from the main database).
type OverviewBilling struct {
	MachineMinutes int64 `json:"machineMinutes"`
	MachineMicros  int64 `json:"machineMicros"`
	ModelMicros    int64 `json:"modelMicros"`
}

// OverviewSeriesPoint is one hourly (range ≤ 48h) or daily bucket.
type OverviewSeriesPoint struct {
	T               string `json:"t"`
	Runs            int64  `json:"runs"`
	Failures        int64  `json:"failures"`
	AwakeMachines   int64  `json:"awakeMachines"`
	GatewayRequests int64  `json:"gatewayRequests"`
	CostMicros      int64  `json:"costMicros"`
}

// AdminRun is one execution in GET /api/admin/runs.
type AdminRun struct {
	TurnID      string `json:"turnId"`
	ThreadID    string `json:"threadId"`
	ThreadTitle string `json:"threadTitle"`
	MachineID   string `json:"machineId,omitempty"`
	TargetKind  string `json:"targetKind"`
	Harness     string `json:"harness"`
	Model       string `json:"model"`
	Status      string `json:"status"`
	StartedAt   string `json:"startedAt"`
	DurationMS  *int64 `json:"durationMs,omitempty"`
	WakeMS      *int64 `json:"wakeMs,omitempty"`
	CostMicros  *int64 `json:"costMicros,omitempty"`
	TraceID     string `json:"traceId,omitempty"`
	ErrorCode   string `json:"errorCode,omitempty"`
}

// AdminTrace is GET /api/admin/runs/{turnId}/trace.
type AdminTrace struct {
	TraceID string      `json:"traceId"`
	TurnID  string      `json:"turnId"`
	Spans   []TraceSpan `json:"spans"`
	Events  []Event     `json:"events"`
}

// AdminStability is GET /api/admin/stability.
type AdminStability struct {
	Range             string                 `json:"range"`
	MachineErrors     []MachineErrorCount    `json:"machineErrors"`
	FailureCodes      []FailureCodeCount     `json:"failureCodes"`
	Lifecycle         []LifecycleStat        `json:"lifecycle"`
	OOMKills          int64                  `json:"oomKills"`
	DaemonDisconnects int64                  `json:"daemonDisconnects"`
	ReconcilerRepairs int64                  `json:"reconcilerRepairs"`
	Series            []StabilitySeriesPoint `json:"series"`
}

// MachineErrorCount is error events per machine.
type MachineErrorCount struct {
	MachineID string `json:"machineId"`
	Name      string `json:"name"`
	Errors    int64  `json:"errors"`
	LastError string `json:"lastError,omitempty"`
}

// FailureCodeCount is failed runs per error code.
type FailureCodeCount struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}

// LifecycleStat aggregates lifecycle spans (machine.*, checkpoint.*, prebuild.*) by name.
type LifecycleStat struct {
	Type   string  `json:"type"`
	Count  int64   `json:"count"`
	Failed int64   `json:"failed"`
	P95MS  float64 `json:"p95Ms"`
}

// StabilitySeriesPoint is one stability bucket.
type StabilitySeriesPoint struct {
	T      string `json:"t"`
	Errors int64  `json:"errors"`
	Wakes  int64  `json:"wakes"`
	Sleeps int64  `json:"sleeps"`
	OOM    int64  `json:"oom"`
}

// MachineMetricsSeries is GET /api/admin/machines/{id}/metrics.
type MachineMetricsSeries struct {
	MachineID string         `json:"machineId"`
	Samples   []MetricSample `json:"samples"`
}
