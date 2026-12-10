package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The telemetry tracer is what main.go installs with coordinator.SetTurnTracer (telemetry
// cannot import turn, so the signature match is checked here).
var _ turn.TurnTracer = (*telemetry.Tracer)(nil)

// openAdminTelemetryStore opens a dedicated *_test_* telemetry database for the api tests
// (auto-created by telemetry.Open). It is separate from the telemetry package's test database,
// which that package drops and re-creates.
func openAdminTelemetryStore(t *testing.T) *telemetry.Store {
	t.Helper()
	dsn := os.Getenv("TON618_TELEMETRY_DATABASE_URL")
	if dsn == "" {
		main := os.Getenv("DATABASE_URL")
		if main == "" {
			t.Skip("DATABASE_URL not set; skipping admin telemetry api test")
		}
		dsn = config.DeriveTelemetryDSN(main)
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse telemetry dsn: %v", err)
	}
	if !strings.Contains(cfg.Database, "_test_") {
		t.Skipf("telemetry database %q is not a *_test_* database; skipping", cfg.Database)
	}
	dsn = strings.Replace(dsn, "/"+cfg.Database, "/"+cfg.Database+"_api", 1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := telemetry.Open(ctx, dsn)
	if err != nil {
		t.Skipf("telemetry database unavailable: %v", err)
	}
	t.Cleanup(store.Close)
	if _, err := store.Pool().Exec(ctx, `TRUNCATE events, spans, machine_metrics, gateway_requests, audit_log, runs RESTART IDENTITY`); err != nil {
		t.Fatalf("truncate telemetry: %v", err)
	}
	return store
}

// seedAdminMainDB inserts machines (one awake with a run lease, one asleep) and billing
// ledger rows into the main database, removed on cleanup.
func seedAdminMainDB(t *testing.T, store *db.DB) (awakeID, asleepID string) {
	t.Helper()
	ctx := context.Background()
	pool := store.Pool()
	awakeID, asleepID = "w6m-"+uuid.NewString()[:8], "w6m-"+uuid.NewString()[:8]
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM machines WHERE id = ANY($1)`, []string{awakeID, asleepID})
		_, _ = pool.Exec(context.Background(), `DELETE FROM billing_ledger WHERE idempotency_key LIKE $1`, awakeID+"%")
	})
	if _, err := pool.Exec(ctx, `DELETE FROM machines WHERE workspace_id = $1 AND id LIKE 'w6m-%'`, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(ctx, `
		INSERT INTO machines (id, workspace_id, name, provider, size, state, last_active_at, awake_since)
		VALUES ($1, $3, 'Awake box', 'docker', 'small', 'ready', NOW(), NOW() - INTERVAL '10 minutes'),
		       ($2, $3, 'Sleepy box', 'docker', 'medium', 'sleeping', NOW() - INTERVAL '1 hour', NULL)`,
		awakeID, asleepID, db.DefaultWorkspaceID)
	if err != nil {
		t.Fatalf("insert machines: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE machines SET slept_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, asleepID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO machine_leases (id, machine_id, kind, holder, expires_at) VALUES ($1, $2, 'agent_run', 'turn-x', NOW() + INTERVAL '90 seconds')`,
		uuid.NewString(), awakeID); err != nil {
		t.Fatalf("insert lease: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO billing_ledger (workspace_id, entry_type, source, amount_micros, machine_minutes, machine_id, idempotency_key, created_at)
		VALUES ($1, 'machine_time', 'balance', -50000, 30, $2, $2 || ':1', NOW() - INTERVAL '1 hour'),
		       ($1, 'machine_time', 'balance', -25000, 15, $2, $2 || ':2', NOW() - INTERVAL '2 hours'),
		       ($1, 'model_usage', 'balance', -7000, 0, '', $2 || ':3', NOW() - INTERVAL '3 hours'),
		       ($1, 'topup', 'external', 99000000, 0, '', $2 || ':4', NOW() - INTERVAL '3 hours'),
		       ($1, 'machine_time', 'balance', -1, 1, $2, $2 || ':old', NOW() - INTERVAL '3 days')`,
		db.DefaultWorkspaceID, awakeID)
	if err != nil {
		t.Fatalf("insert ledger: %v", err)
	}
	return awakeID, asleepID
}

// tsInterfaceKeys reads the top-level keys of an interface in packages/core/protocol.
func tsInterfaceKeys(t *testing.T, file, iface string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../packages/core/protocol/" + file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	src := string(raw)
	start := strings.Index(src, "export interface "+iface+" ")
	if start < 0 {
		t.Fatalf("interface %s not in %s", iface, file)
	}
	body := src[start+strings.Index(src[start:], "{")+1:]
	depth := 1
	var keys []string
	for _, line := range strings.Split(body, "\n") {
		tr := strings.TrimSpace(line)
		if depth == 1 && tr != "" && !strings.HasPrefix(tr, "/") && !strings.HasPrefix(tr, "*") {
			if i := strings.IndexAny(tr, "?:"); i > 0 {
				keys = append(keys, tr[:i])
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth <= 0 {
			break
		}
	}
	sort.Strings(keys)
	return keys
}

func objectKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// assertKeys fails when obj has a key the TS interface does not declare, or lacks a
// required (non-optional) one.
func assertKeys(t *testing.T, what string, obj map[string]any, tsKeys []string, required ...string) {
	t.Helper()
	allowed := map[string]bool{}
	for _, k := range tsKeys {
		allowed[k] = true
	}
	for k := range obj {
		if !allowed[k] {
			t.Errorf("%s: key %q not in TS interface %v", what, k, tsKeys)
		}
	}
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			t.Errorf("%s: required key %q missing (got %v)", what, k, objectKeys(obj))
		}
	}
}

type adminClient struct {
	t      *testing.T
	router http.Handler
	p      *auth.Principal
}

func (c adminClient) get(path string, wantStatus int, out any) {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if c.p != nil {
		req = req.WithContext(auth.WithPrincipal(req.Context(), *c.p))
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		c.t.Fatalf("GET %s = %d, want %d: %s", path, rec.Code, wantStatus, rec.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			c.t.Fatalf("GET %s: decode %q: %v", path, rec.Body.String(), err)
		}
	}
}

func TestAdminAPIEndpoints(t *testing.T) {
	mainDB := openAPITestDB(t)
	tstore := openAdminTelemetryStore(t)
	awakeID, asleepID := seedAdminMainDB(t, mainDB)
	ctx := context.Background()

	sink := telemetry.NewPGSink(tstore, telemetry.PGSinkOptions{})
	t.Cleanup(func() { _ = sink.Close(context.Background()) })
	tracer := telemetry.NewTracer(sink)
	tracer.MachineForTarget = func(context.Context, string) string { return awakeID }
	sink.Event(telemetry.Event{Type: telemetry.EventServerStarted, Source: "server", Severity: "info", Data: map[string]any{"version": "test"}})
	traceID, span, finish := tracer.StartTurn(protocol.Thread{ID: "th-admin", WorkspaceID: db.DefaultWorkspaceID, TargetID: "tgt", Title: "Admin thread", Harness: "claude-code", ModelKey: "sonnet"}, "turn-admin-1")
	span(telemetry.SpanMachineEnsureReady, time.Now().Add(-1200*time.Millisecond), nil, map[string]any{"machineId": awakeID})
	span(telemetry.SpanHarnessStart, time.Now(), nil, nil)
	finish("failed", "machine node machine-x is not connected")
	sink.Gateway(telemetry.GatewayRequest{WorkspaceID: db.DefaultWorkspaceID, PrincipalKind: "turn", TurnID: "turn-admin-1", APIKeyID: "key-1", Route: "official", Endpoint: "/v1/messages", Model: "sonnet", Status: 200, LatencyMS: 321, CostMicros: 900})
	sink.Audit(telemetry.AuditEntry{WorkspaceID: db.DefaultWorkspaceID, ActorKind: "user", ActorID: "u", Action: "api_key.create", Resource: "key-1", Outcome: "allowed", Detail: map[string]any{"name": "ci"}})
	sink.Metric(telemetry.MetricSample{MachineID: awakeID, NodeID: "machine-" + awakeID, CPUPercent: 42, MemUsedBytes: 1 << 30, MemLimitBytes: 4 << 30})
	sink.Event(telemetry.Event{Type: telemetry.EventMachineError, Source: "controller", WorkspaceID: db.DefaultWorkspaceID, MachineID: awakeID, Severity: "error", Data: map[string]any{"error": "boot timeout"}})
	if err := sink.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}

	srv := NewServer(Dependencies{Config: config.Load(), DB: mainDB, Telemetry: sink, TelemetryQuery: telemetry.NewQuery(tstore)})
	c := adminClient{t: t, router: srv.Router()}

	// Overview: exact top-level keys, main-database machine counts and billing totals.
	var ov map[string]any
	c.get("/api/admin/overview?range=24h", http.StatusOK, &ov)
	if got, want := objectKeys(ov), tsInterfaceKeys(t, "admin.ts", "AdminOverview"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("overview keys %v != admin.ts %v", got, want)
	}
	machinesObj := ov["machines"].(map[string]any)
	byStatus := machinesObj["byStatus"].(map[string]any)
	if machinesObj["total"].(float64) != 2 || byStatus["active"].(float64) != 1 || byStatus["sleeping"].(float64) != 1 || machinesObj["awakeMemoryGb"].(float64) != 4 {
		t.Fatalf("overview machines: %+v", machinesObj)
	}
	billing := ov["billing"].(map[string]any)
	if billing["machineMinutes"].(float64) != 45 || billing["machineMicros"].(float64) != 75000 || billing["modelMicros"].(float64) != 7000 {
		t.Fatalf("overview billing: %+v", billing)
	}
	runs := ov["runs"].(map[string]any)
	if runs["total"].(float64) != 1 || runs["failed"].(float64) != 1 || runs["successRate"].(float64) != 0 {
		t.Fatalf("overview runs: %+v", runs)
	}
	assertKeys(t, "runs.durationMs", runs["durationMs"].(map[string]any), tsInterfaceKeys(t, "admin.ts", "Percentiles"), "p50", "p95", "p99", "count")
	wake := ov["wakeMs"].(map[string]any)
	if wake["count"].(float64) != 1 || wake["p50"].(float64) < 1100 {
		t.Fatalf("overview wakeMs: %+v", wake)
	}
	if len(ov["series"].([]any)) != 25 {
		t.Fatalf("24h series should have 25 hourly buckets, got %d", len(ov["series"].([]any)))
	}
	errs := ov["errors"].([]any)
	if len(errs) != 2 {
		t.Fatalf("overview errors = %d, want 2 (run.failed + machine.error)", len(errs))
	}

	// Events (server.started present), with filter, prefix and cursor.
	var events []map[string]any
	c.get("/api/admin/events", http.StatusOK, &events)
	evKeys := tsInterfaceKeys(t, "admin.ts", "TelemetryEvent")
	found := false
	for _, ev := range events {
		assertKeys(t, "event", ev, evKeys, "id", "type", "source", "time")
		if ev["type"] == telemetry.EventServerStarted {
			found = true
		}
	}
	if !found {
		t.Fatalf("server.started not in /api/admin/events: %+v", events)
	}
	var machineEvents []map[string]any
	c.get("/api/admin/events?type=machine.*&machineId="+awakeID+"&severity=error&limit=5", http.StatusOK, &machineEvents)
	if len(machineEvents) != 1 || machineEvents[0]["type"] != telemetry.EventMachineError {
		t.Fatalf("filtered events: %+v", machineEvents)
	}
	var older []map[string]any
	c.get("/api/admin/events?limit=1&before="+events[0]["id"].(string), http.StatusOK, &older)
	if len(older) != 1 || older[0]["id"] == events[0]["id"] {
		t.Fatalf("cursor page: %+v", older)
	}
	c.get("/api/admin/events?before=no-such-event", http.StatusBadRequest, nil)
	c.get("/api/admin/events?limit=-3", http.StatusBadRequest, nil)

	// Runs + trace.
	var runList []map[string]any
	c.get("/api/admin/runs?status=failed", http.StatusOK, &runList)
	if len(runList) != 1 {
		t.Fatalf("runs: %+v", runList)
	}
	assertKeys(t, "run", runList[0], tsInterfaceKeys(t, "admin.ts", "AdminRun"),
		"turnId", "threadId", "threadTitle", "targetKind", "harness", "model", "status", "startedAt", "machineId", "wakeMs", "traceId", "errorCode", "costMicros")
	if runList[0]["errorCode"] != "machine_unavailable" || runList[0]["traceId"] != traceID || runList[0]["costMicros"].(float64) != 900 {
		t.Fatalf("run row: %+v", runList[0])
	}
	var trace map[string]any
	c.get("/api/admin/runs/turn-admin-1/trace", http.StatusOK, &trace)
	if got, want := objectKeys(trace), tsInterfaceKeys(t, "admin.ts", "AdminTrace"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("trace keys %v != %v", got, want)
	}
	spans := trace["spans"].([]any)
	if len(spans) != 3 {
		t.Fatalf("trace spans = %d", len(spans))
	}
	spanKeys := tsInterfaceKeys(t, "admin.ts", "TraceSpan")
	for _, s := range spans {
		assertKeys(t, "span", s.(map[string]any), spanKeys, "traceId", "spanId", "name", "start", "end", "status")
	}
	c.get("/api/admin/runs/does-not-exist/trace", http.StatusNotFound, nil)

	// Stability.
	var st map[string]any
	c.get("/api/admin/stability?range=7d", http.StatusOK, &st)
	if got, want := objectKeys(st), tsInterfaceKeys(t, "admin.ts", "AdminStability"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("stability keys %v != %v", got, want)
	}
	me := st["machineErrors"].([]any)
	if len(me) != 1 || me[0].(map[string]any)["name"] != "Awake box" {
		t.Fatalf("stability machineErrors should carry the machine name from the main db: %+v", me)
	}
	if len(st["series"].([]any)) != 8 {
		t.Fatalf("7d stability series = %d buckets", len(st["series"].([]any)))
	}

	// Gateway and audit.
	var gw []map[string]any
	c.get("/api/admin/gateway?apiKeyId=key-1", http.StatusOK, &gw)
	if len(gw) != 1 {
		t.Fatalf("gateway: %+v", gw)
	}
	if got, want := objectKeys(gw[0]), tsInterfaceKeys(t, "admin.ts", "GatewayRequestLog"); strings.Join(got, ",") != strings.Join(remove(want, "error", "threadId"), ",") {
		t.Fatalf("gateway keys %v vs %v", got, want)
	}
	var audit []map[string]any
	c.get("/api/admin/audit?action=api_key.*", http.StatusOK, &audit)
	if len(audit) != 1 {
		t.Fatalf("audit: %+v", audit)
	}
	if got, want := objectKeys(audit[0]), tsInterfaceKeys(t, "admin.ts", "AuditLogEntry"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("audit keys %v != %v", got, want)
	}
	c.get("/api/admin/audit?before=abc", http.StatusBadRequest, nil)

	// Machines + metrics.
	var ms []map[string]any
	c.get("/api/admin/machines", http.StatusOK, &ms)
	if len(ms) != 2 {
		t.Fatalf("admin machines: %d", len(ms))
	}
	detailKeys := append(tsInterfaceKeys(t, "machines.ts", "MachineDetail"), tsInterfaceKeys(t, "machines.ts", "Machine")...)
	byID := map[string]map[string]any{}
	for _, m := range ms {
		assertKeys(t, "machine", m, detailKeys, "id", "workspaceId", "nodeId", "name", "provider", "size", "state", "displayStatus", "activeLeases", "stateVersion", "generation", "desiredState", "lastActiveAt", "createdAt", "updatedAt")
		byID[m["id"].(string)] = m
	}
	awake := byID[awakeID]
	if awake["displayStatus"] != "active" || len(awake["activeLeases"].([]any)) != 1 || awake["latestMetrics"] == nil || awake["sleepsInSeconds"] != nil {
		t.Fatalf("awake machine: %+v", awake)
	}
	assertKeys(t, "latestMetrics", awake["latestMetrics"].(map[string]any), tsInterfaceKeys(t, "machines.ts", "MachineMetricSample"), "time", "machineId", "cpuPercent")
	asleep := byID[asleepID]
	if asleep["displayStatus"] != "sleeping" || asleep["hibernatesAt"] == nil || asleep["reclaimsAt"] == nil {
		t.Fatalf("asleep machine: %+v", asleep)
	}
	var series map[string]any
	c.get("/api/admin/machines/"+awakeID+"/metrics?range=1h", http.StatusOK, &series)
	if got, want := objectKeys(series), tsInterfaceKeys(t, "admin.ts", "MachineMetricsSeries"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("metrics series keys %v != %v", got, want)
	}
	samples := series["samples"].([]any)
	if len(samples) != 1 {
		t.Fatalf("metric samples: %+v", samples)
	}
	if got, want := objectKeys(samples[0].(map[string]any)), tsInterfaceKeys(t, "machines.ts", "MachineMetricSample"); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sample keys %v != %v", got, want)
	}
	c.get("/api/admin/machines/nope/metrics", http.StatusNotFound, nil)

	// Validation.
	c.get("/api/admin/overview?range=forever", http.StatusBadRequest, nil)
	c.get("/api/admin/stability?range=0d", http.StatusBadRequest, nil)

	// Auth: admins and the local owner pass; nodes, turns and plain members are refused.
	for _, p := range []auth.Principal{
		{Kind: auth.PrincipalLocalOwner},
		{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, Role: auth.RoleAdmin, Scopes: []auth.Scope{auth.ScopeAdmin}},
	} {
		pc := p
		adminClient{t: t, router: c.router, p: &pc}.get("/api/admin/events?limit=1", http.StatusOK, nil)
	}
	for _, p := range []auth.Principal{
		{Kind: auth.PrincipalNode, NodeID: "machine-x"},
		{Kind: auth.PrincipalTurn, TurnID: "t"},
		{Kind: auth.PrincipalUser, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		{Kind: auth.PrincipalUser, Role: auth.RoleAdmin, Scopes: []auth.Scope{auth.ScopeRead}},
	} {
		pc := p
		var body map[string]any
		adminClient{t: t, router: c.router, p: &pc}.get("/api/admin/overview", http.StatusForbidden, &body)
		if body["code"] != "forbidden" {
			t.Fatalf("forbidden body: %+v", body)
		}
	}
	// Principals are scoped to their workspace.
	otherWS := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "other-ws-" + uuid.NewString()[:6], Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll, auth.ScopeAdmin}}
	var otherRuns []map[string]any
	adminClient{t: t, router: c.router, p: &otherWS}.get("/api/admin/runs", http.StatusOK, &otherRuns)
	if len(otherRuns) != 0 {
		t.Fatalf("runs leaked across workspaces: %+v", otherRuns)
	}
}

func remove(keys []string, drop ...string) []string {
	out := []string{}
	for _, k := range keys {
		skip := false
		for _, d := range drop {
			if k == d {
				skip = true
			}
		}
		if !skip {
			out = append(out, k)
		}
	}
	return out
}

func TestAdminAPIWithoutTelemetryDatabase(t *testing.T) {
	mainDB := openAPITestDB(t)
	awakeID, _ := seedAdminMainDB(t, mainDB)
	// No Telemetry / TelemetryQuery: the server still serves /api/admin from the main database.
	srv := NewServer(Dependencies{Config: config.Load(), DB: mainDB})
	c := adminClient{t: t, router: srv.Router()}

	var ov map[string]any
	c.get("/api/admin/overview?range=7d", http.StatusOK, &ov)
	m := ov["machines"].(map[string]any)
	if m["total"].(float64) != 2 || ov["runs"].(map[string]any)["total"].(float64) != 0 || len(ov["series"].([]any)) != 8 {
		t.Fatalf("overview without telemetry: %+v", ov)
	}
	if b := ov["billing"].(map[string]any); b["machineMinutes"].(float64) != 46 {
		t.Fatalf("7d billing should include the 3-day-old entry: %+v", b)
	}
	for _, path := range []string{"/api/admin/events", "/api/admin/runs", "/api/admin/gateway", "/api/admin/audit"} {
		var list []any
		c.get(path, http.StatusOK, &list)
		if list == nil || len(list) != 0 {
			t.Fatalf("%s should be an empty array, got %v", path, list)
		}
	}
	var st map[string]any
	c.get("/api/admin/stability", http.StatusOK, &st)
	var series map[string]any
	c.get(fmt.Sprintf("/api/admin/machines/%s/metrics", awakeID), http.StatusOK, &series)
	if samples := series["samples"].([]any); len(samples) != 0 {
		t.Fatalf("samples without telemetry: %v", samples)
	}
	c.get("/api/admin/runs/x/trace", http.StatusNotFound, nil)
}

func TestDisplayStatusFor(t *testing.T) {
	cases := map[string]string{
		"provisioning": "starting", "booting": "starting", "checkpointing": "saving", "stopping": "saving",
		"sleeping": "sleeping", "hibernated": "hibernated", "reclaimed": "reclaimed", "waking": "waking",
		"error": "error", "deleting": "deleting",
	}
	for state, want := range cases {
		if got := db.DisplayStatusFor(machines.State(state), false); got != want {
			t.Fatalf("%s → %s, want %s", state, got, want)
		}
	}
	if db.DisplayStatusFor("ready", true) != "active" || db.DisplayStatusFor("ready", false) != "idle" {
		t.Fatal("ready split by lease")
	}
}
