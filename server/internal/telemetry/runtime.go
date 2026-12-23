package telemetry

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// SetupOptions configures Setup.
type SetupOptions struct {
	DSN            string        // telemetry database URL (config.Config.TelemetryDSN())
	OTLPEndpoint   string        // optional OTLP/HTTP collector (config.TelemetryOTLPEndpoint)
	RetentionDays  int           // config.TelemetryRetentionDays (≤0 = 30)
	ServiceVersion string        // resource attribute on exported spans
	OpenTimeout    time.Duration // connect + migrate budget (default 10s)
	Logger         *log.Logger   // default stderr
	Sink           PGSinkOptions // queue tuning
}

// Runtime is the wired telemetry stack: Sink for writers, Query for the admin API, Tracer
// for turns and components. Store is nil when the telemetry database is unavailable; Sink
// then only logs warnings/errors and Query returns empty results.
type Runtime struct {
	Store  *Store
	Sink   Sink
	Query  *Query
	Tracer *Tracer

	retention int
	logger    *log.Logger
	stopOnce  sync.Once
	stop      chan struct{}
	loopDone  chan struct{}
}

// Setup opens the telemetry database (creating and migrating it when needed). It never fails:
// when the database is unreachable it logs a warning and falls back to a stderr-only sink so
// the server still boots.
func Setup(ctx context.Context, opts SetupOptions) *Runtime {
	logger := opts.Logger
	if logger == nil {
		logger = log.New(os.Stderr, "[telemetry] ", log.LstdFlags)
	}
	if opts.OpenTimeout <= 0 {
		opts.OpenTimeout = 10 * time.Second
	}
	if opts.Sink.Logger == nil {
		opts.Sink.Logger = logger
	}
	rt := &Runtime{retention: opts.RetentionDays, logger: logger, stop: make(chan struct{})}

	var sinks []Sink
	openCtx, cancel := context.WithTimeout(ctx, opts.OpenTimeout)
	store, err := Open(openCtx, opts.DSN)
	cancel()
	if err != nil {
		logger.Printf("warning: telemetry database unavailable, telemetry is not persisted (admin views stay empty): %v", err)
		sinks = append(sinks, NewFallbackSink(logger))
	} else {
		rt.Store = store
		sinks = append(sinks, NewPGSink(store, opts.Sink))
	}
	if opts.OTLPEndpoint != "" {
		if otlp, err := NewOTLPSink(ctx, opts.OTLPEndpoint, opts.ServiceVersion, opts.Sink); err != nil {
			logger.Printf("warning: OTLP export disabled: %v", err)
		} else {
			sinks = append(sinks, otlp)
		}
	}
	rt.Sink = MultiSink(sinks...)
	rt.Query = NewQuery(store)
	rt.Tracer = NewTracer(rt.Sink)
	SetDefault(rt.Tracer)
	return rt
}

// StartRetention runs the retention job now and then every interval (default 24h) until
// Close. No-op without a store.
func (rt *Runtime) StartRetention(interval time.Duration) {
	if rt == nil || rt.Store == nil || rt.loopDone != nil {
		return
	}
	if interval <= 0 {
		interval = 24 * time.Hour
	}
	rt.loopDone = make(chan struct{})
	go func() {
		defer close(rt.loopDone)
		rt.runRetention()
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-rt.stop:
				return
			case <-t.C:
				rt.runRetention()
			}
		}
	}()
}

func (rt *Runtime) runRetention() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-rt.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	res, err := rt.Store.ApplyRetention(ctx, rt.retention)
	if err != nil && !errors.Is(err, context.Canceled) {
		rt.logger.Printf("telemetry retention failed: %s", errkind.Of(err))
		return
	}
	if n := res.Total(); n > 0 {
		rt.logger.Printf("telemetry retention removed %d row(s) (events=%d spans=%d metrics=%d gateway=%d audit=%d runs=%d)",
			n, res.Events, res.Spans, res.Metrics, res.Gateway, res.Audit, res.Runs)
	}
}

// Close stops the retention loop, flushes and closes the sink, then closes the store.
func (rt *Runtime) Close(ctx context.Context) error {
	if rt == nil {
		return nil
	}
	var err error
	rt.stopOnce.Do(func() {
		close(rt.stop)
		if rt.loopDone != nil {
			select {
			case <-rt.loopDone:
			case <-ctx.Done():
			}
		}
		if rt.Sink != nil {
			err = rt.Sink.Close(ctx)
		}
		rt.Store.Close()
	})
	return err
}
