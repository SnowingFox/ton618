// Package telemetry records observability data in a separate Postgres database
// (GALAXIA_TELEMETRY_DATABASE_URL, default: <main db>_telemetry, auto-created), kept apart
// from user data: CloudEvents-style platform events, OTel-shaped spans, machine metric
// samples, gateway request logs and the audit log. Writes are async and batched; the sink
// never blocks or fails the caller.
package telemetry

import (
	"context"
	"time"
)

// Event is a platform event (CloudEvents-ish). Types: machine.created|ready|sleeping|waking|
// hibernated|reclaimed|error|deleted, lease.acquired|released|expired, checkpoint.started|
// committed|failed|restored, prebuild.queued|started|ready|failed, run.started|completed|failed,
// gateway.request, billing.usage|admission_denied|topup, auth.denied, grant.used|denied, ...
type Event struct {
	ID          string         `json:"id"`
	Type        string         `json:"type"`
	Source      string         `json:"source"` // component: controller|gateway|coordinator|daemon|...
	Time        time.Time      `json:"time"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	MachineID   string         `json:"machineId,omitempty"`
	InstanceID  string         `json:"instanceId,omitempty"`
	ThreadID    string         `json:"threadId,omitempty"`
	TurnID      string         `json:"turnId,omitempty"`
	TraceID     string         `json:"traceId,omitempty"`
	Severity    string         `json:"severity,omitempty"` // info|warn|error
	Data        map[string]any `json:"data,omitempty"`
}

// Span is a finished trace span (OTel-compatible fields).
type Span struct {
	TraceID      string         `json:"traceId"`
	SpanID       string         `json:"spanId"`
	ParentSpanID string         `json:"parentSpanId,omitempty"`
	Name         string         `json:"name"` // turn|machine.wake|checkpoint.restore|harness.run|tool.Bash|model.call|...
	Kind         string         `json:"kind,omitempty"`
	Start        time.Time      `json:"start"`
	End          time.Time      `json:"end"`
	Status       string         `json:"status"` // ok|error
	StatusMsg    string         `json:"statusMessage,omitempty"`
	WorkspaceID  string         `json:"workspaceId,omitempty"`
	ThreadID     string         `json:"threadId,omitempty"`
	TurnID       string         `json:"turnId,omitempty"`
	MachineID    string         `json:"machineId,omitempty"`
	Attrs        map[string]any `json:"attrs,omitempty"`
}

// MetricSample is one machine resource sample (daemon node.metrics frames, cgroup v2).
type MetricSample struct {
	Time           time.Time `json:"time"`
	MachineID      string    `json:"machineId"`
	NodeID         string    `json:"nodeId"`
	CPUPercent     float64   `json:"cpuPercent"`
	MemUsedBytes   int64     `json:"memUsedBytes"`
	MemLimitBytes  int64     `json:"memLimitBytes"`
	DiskUsedBytes  int64     `json:"diskUsedBytes"`
	DiskTotalBytes int64     `json:"diskTotalBytes"`
	Processes      int       `json:"processes"`
	OOMKills       int64     `json:"oomKills"`
	NetRxBytes     int64     `json:"netRxBytes"`
	NetTxBytes     int64     `json:"netTxBytes"`
}

// GatewayRequest is one model gateway call.
type GatewayRequest struct {
	ID               string    `json:"id"`
	Time             time.Time `json:"time"`
	WorkspaceID      string    `json:"workspaceId"`
	PrincipalKind    string    `json:"principalKind"`
	APIKeyID         string    `json:"apiKeyId,omitempty"`
	ThreadID         string    `json:"threadId,omitempty"`
	TurnID           string    `json:"turnId,omitempty"`
	Route            string    `json:"route"` // official|magpie|byok:<id>
	Endpoint         string    `json:"endpoint"`
	Model            string    `json:"model"`
	Status           int       `json:"status"`
	Stream           bool      `json:"stream"`
	LatencyMS        int64     `json:"latencyMs"`
	TTFBMS           int64     `json:"ttfbMs"`
	InputTokens      int64     `json:"inputTokens"`
	OutputTokens     int64     `json:"outputTokens"`
	CacheReadTokens  int64     `json:"cacheReadTokens"`
	CacheWriteTokens int64     `json:"cacheWriteTokens"`
	CostMicros       int64     `json:"costMicros"`
	Error            string    `json:"error,omitempty"`
}

// AuditEntry records a security-relevant action.
type AuditEntry struct {
	Time        time.Time      `json:"time"`
	WorkspaceID string         `json:"workspaceId"`
	ActorKind   string         `json:"actorKind"`
	ActorID     string         `json:"actorId"`
	Action      string         `json:"action"` // api_key.create|revoke, node.pair|revoke, grant.create|delete, credential.mint|deny, billing.topup|plan_change, machine.delete ...
	Resource    string         `json:"resource"`
	Outcome     string         `json:"outcome"` // allowed|denied|error
	Detail      map[string]any `json:"detail,omitempty"`
}

// Sink accepts telemetry. Implementations must be non-blocking and goroutine-safe.
type Sink interface {
	Event(ev Event)
	Span(s Span)
	Metric(m MetricSample)
	Gateway(g GatewayRequest)
	Audit(a AuditEntry)
	Flush(ctx context.Context) error
	Close(ctx context.Context) error
}

// NoopSink drops everything.
type NoopSink struct{}

func (NoopSink) Event(Event)                 {}
func (NoopSink) Span(Span)                   {}
func (NoopSink) Metric(MetricSample)         {}
func (NoopSink) Gateway(GatewayRequest)      {}
func (NoopSink) Audit(AuditEntry)            {}
func (NoopSink) Flush(context.Context) error { return nil }
func (NoopSink) Close(context.Context) error { return nil }
