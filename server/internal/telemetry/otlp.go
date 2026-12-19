package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// OTLPSink exports finished spans to an OpenTelemetry collector over OTLP/HTTP (protobuf),
// keeping the trace and span ids recorded in Postgres so both views line up. Other record
// kinds are ignored. Like PGSink it never blocks callers.
type OTLPSink struct {
	*asyncSink
	exporter sdktrace.SpanExporter
}

// otlpWriter adapts an exporter to the batch writer.
type otlpWriter struct {
	exporter sdktrace.SpanExporter
	res      *resource.Resource
	scope    instrumentation.Scope
}

// NewOTLPSink builds an OTLP/HTTP span exporter for endpoint: a full URL
// ("http://collector:4318", path defaults to /v1/traces; http = insecure) or host:port
// (insecure). serviceVersion goes on the resource. No connection is made until spans flow.
func NewOTLPSink(ctx context.Context, endpoint, serviceVersion string, opts PGSinkOptions) (*OTLPSink, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil, fmt.Errorf("otlp endpoint is empty")
	}
	var eopts []otlptracehttp.Option
	if strings.Contains(endpoint, "://") {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("invalid otlp endpoint %q", endpoint)
		}
		if u.Path == "" || u.Path == "/" {
			u.Path = "/v1/traces"
		}
		eopts = append(eopts, otlptracehttp.WithEndpointURL(u.String()))
	} else {
		eopts = append(eopts, otlptracehttp.WithEndpoint(endpoint), otlptracehttp.WithInsecure())
	}
	eopts = append(eopts, otlptracehttp.WithTimeout(10*time.Second))
	exp, err := otlptracehttp.New(ctx, eopts...)
	if err != nil {
		return nil, fmt.Errorf("create otlp exporter: %w", err)
	}
	w := &otlpWriter{
		exporter: exp,
		res: resource.NewSchemaless(
			attribute.String("service.name", "galaxia-server"),
			attribute.String("service.version", serviceVersion),
		),
		scope: instrumentation.Scope{Name: "github.com/SnowingFox/ton618/server/internal/telemetry"},
	}
	return &OTLPSink{asyncSink: newAsyncSink(w, opts), exporter: exp}, nil
}

// Only spans are exported over OTLP; other records never enter the queue.
func (*OTLPSink) Event(Event)            {}
func (*OTLPSink) Metric(MetricSample)    {}
func (*OTLPSink) Gateway(GatewayRequest) {}
func (*OTLPSink) Audit(AuditEntry)       {}
func (*OTLPSink) Run(Run)                {}

// Close drains queued spans, then shuts the exporter down.
func (s *OTLPSink) Close(ctx context.Context) error {
	err := s.asyncSink.Close(ctx)
	if serr := s.exporter.Shutdown(ctx); err == nil {
		err = serr
	}
	return err
}

func (w *otlpWriter) writeBatch(ctx context.Context, b *batch) error {
	if len(b.spans) == 0 {
		return nil
	}
	ro := make([]sdktrace.ReadOnlySpan, 0, len(b.spans))
	for _, sp := range b.spans {
		if stub, ok := w.stub(sp); ok {
			ro = append(ro, stub.Snapshot())
		}
	}
	if len(ro) == 0 {
		return nil
	}
	if err := w.exporter.ExportSpans(ctx, ro); err != nil {
		return &batchError{failed: b.n, err: fmt.Errorf("otlp export: %w", err)}
	}
	return nil
}

// stub converts a recorded span; spans with malformed ids are skipped.
func (w *otlpWriter) stub(sp Span) (tracetest.SpanStub, bool) {
	tid, err := trace.TraceIDFromHex(sp.TraceID)
	if err != nil {
		return tracetest.SpanStub{}, false
	}
	sid, err := trace.SpanIDFromHex(sp.SpanID)
	if err != nil {
		return tracetest.SpanStub{}, false
	}
	stub := tracetest.SpanStub{
		Name: sp.Name,
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled,
		}),
		SpanKind:             otelKind(sp.Kind),
		StartTime:            sp.Start,
		EndTime:              sp.End,
		Resource:             w.res,
		InstrumentationScope: w.scope,
		Status:               sdktrace.Status{Code: codes.Ok},
	}
	if sp.ParentSpanID != "" {
		if pid, err := trace.SpanIDFromHex(sp.ParentSpanID); err == nil {
			stub.Parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: pid, TraceFlags: trace.FlagsSampled})
		}
	}
	if sp.Status == "error" {
		stub.Status = sdktrace.Status{Code: codes.Error, Description: sp.StatusMsg}
	}
	add := func(k, v string) {
		if v != "" {
			stub.Attributes = append(stub.Attributes, attribute.String(k, v))
		}
	}
	add("ton618.workspace_id", sp.WorkspaceID)
	add("ton618.thread_id", sp.ThreadID)
	add("ton618.turn_id", sp.TurnID)
	add("ton618.machine_id", sp.MachineID)
	for k, v := range sp.Attrs {
		if k == "machineId" {
			continue
		}
		stub.Attributes = append(stub.Attributes, otelAttr("ton618."+k, v))
	}
	return stub, true
}

func otelKind(k string) trace.SpanKind {
	switch k {
	case "server":
		return trace.SpanKindServer
	case "client":
		return trace.SpanKindClient
	case "producer":
		return trace.SpanKindProducer
	case "consumer":
		return trace.SpanKindConsumer
	}
	return trace.SpanKindInternal
}

func otelAttr(k string, v any) attribute.KeyValue {
	switch x := v.(type) {
	case string:
		return attribute.String(k, x)
	case bool:
		return attribute.Bool(k, x)
	case int:
		return attribute.Int(k, x)
	case int64:
		return attribute.Int64(k, x)
	case float64:
		return attribute.Float64(k, x)
	case fmt.Stringer:
		return attribute.String(k, x.String())
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return attribute.String(k, fmt.Sprint(v))
	}
	return attribute.String(k, string(raw))
}
