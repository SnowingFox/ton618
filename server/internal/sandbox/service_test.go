package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// Reclamation and failover acceptance tests (TON-203): the real Service and database, the fake
// provider (record mode: no processes), short timeouts from config.

type nodes struct {
	mu sync.Mutex
	up map[string]bool
}

func (n *nodes) Connected(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.up[id] || n.up["*"]
}

type tokens struct{}

func (tokens) IssueSandboxNodeToken(context.Context, string, string, string, int64, time.Duration) (string, error) {
	return "ton_nt_test", nil
}
func (tokens) RevokeNodeTokens(context.Context, string) error { return nil }

type billing struct {
	mu     sync.Mutex
	deny   bool
	usages []sandbox.SandboxUsage
}

func (b *billing) AdmitSandbox(context.Context, string) (bool, string, string) {
	if b.deny {
		return false, protocol.CloudErrOutOfCredits, "Out of credits"
	}
	return true, "", ""
}
func (b *billing) RecordSandboxUsage(_ context.Context, u sandbox.SandboxUsage) error {
	b.mu.Lock()
	b.usages = append(b.usages, u)
	b.mu.Unlock()
	return nil
}

type env struct {
	t       *testing.T
	store   *db.DB
	svc     *sandbox.Service
	drivers map[string]*fake.Driver
	bill    *billing
	thread  protocol.Thread
	ws      string
	cfg     sandbox.Config
}

func openStore(t *testing.T) *db.DB {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("Seed: %v", err)
	}
	return store
}

// newEnv makes a Service with the given fake services (name → priority).
func newEnv(t *testing.T, mutate func(*sandbox.Config), services ...string) *env {
	t.Helper()
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Provider = "e2b" // anything but off; services come from the DB
	cfg.IdleAfter = 300 * time.Millisecond
	cfg.TurnLeaseTTL = 2 * time.Second
	cfg.TurnLeaseHeartbeat = 100 * time.Millisecond
	cfg.PausedRetention = 400 * time.Millisecond
	cfg.ReconcileEvery = 50 * time.Millisecond
	cfg.StuckAfter = 300 * time.Millisecond
	cfg.AgentWait = time.Second
	cfg.CircuitAfter = 1
	cfg.CircuitOpenFor = time.Minute
	cfg.SnapshotExpireAfter = 500 * time.Millisecond
	cfg.MaxRunning = 5
	if mutate != nil {
		mutate(&cfg)
	}
	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "cloud-test-" + suffix, Slug: "cloud-test-" + suffix})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID)
	})
	e := &env{t: t, store: store, drivers: map[string]*fake.Driver{}, bill: &billing{}, ws: wsRow.ID, cfg: cfg}
	var ids []string
	for i, name := range services {
		id := "svc_t" + suffix + name
		d := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
		t.Cleanup(d.Close)
		e.drivers[id] = d
		cfgJSON, _ := json.Marshal(map[string]any{})
		if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{ID: id, Name: name + suffix, Provider: "fake", Enabled: true, Priority: i, Source: "db", Config: cfgJSON}, false); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_sandboxes WHERE service_id = ANY($1) OR thread_id = $2`, ids, e.thread.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_services WHERE id = ANY($1)`, ids)
	})
	factory := func(row db.CloudServiceRow) (sandbox.Driver, error) {
		if d, ok := e.drivers[row.ID]; ok {
			return d, nil
		}
		return nil, errors.New("not a test service")
	}
	e.svc = sandbox.New(sandbox.Options{Store: store, Config: cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: factory},
		Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: "test-" + suffix, ServerWSURL: "ws://test/ws/nodes"})
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	// Only this test's services: disable any others (another test's leftovers).
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: "cloud " + suffix, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	e.thread = th
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	return e
}

func (e *env) ensure() (*sandbox.Started, error) {
	return e.svc.Ensure(context.Background(), sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: e.thread.ID, TurnID: "trn_" + uuid.NewString()[:6]})
}

func (e *env) get(id string) db.CloudSandboxRow {
	r, err := e.store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		e.t.Fatalf("get %s: %v", id, err)
	}
	return r
}

func (e *env) events(id string) []db.CloudEventRow {
	evs, err := e.store.ListCloudSandboxEvents(context.Background(), id, 0, 500)
	if err != nil {
		e.t.Fatal(err)
	}
	return evs
}

func (e *env) waitState(id string, want protocol.CloudSandboxState, d time.Duration) db.CloudSandboxRow {
	e.t.Helper()
	deadline := time.Now().Add(d)
	for {
		e.svc.Reconcile(context.Background())
		r := e.get(id)
		if r.State == want {
			return r
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("sandbox %s: state %s, want %s (events: %v)", id, r.State, want, eventTypes(e.events(id)))
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func eventTypes(evs []db.CloudEventRow) []string {
	var out []string
	for _, ev := range evs {
		out = append(out, ev.Type)
	}
	return out
}

func hasEvent(evs []db.CloudEventRow, typ string, check func(db.CloudEventRow) bool) bool {
	for _, ev := range evs {
		if ev.Type == typ && (check == nil || check(ev)) {
			return true
		}
	}
	return false
}

// Every event of a sandbox carries a request id; lifecycle events carry the sandbox's own.
func assertRequestIDs(t *testing.T, r db.CloudSandboxRow, evs []db.CloudEventRow) {
	t.Helper()
	for _, ev := range evs {
		if ev.RequestID == "" {
			t.Fatalf("event %s has no request id", ev.Type)
		}
	}
	if r.RequestID == "" || r.RequestID[:4] != "req_" {
		t.Fatalf("sandbox request id %q", r.RequestID)
	}
}

func TestReclaimIdlePauseThenRetentionKill(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.IdleAction = sandbox.OnTimeoutPause }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	release := e.svc.Hold(context.Background(), st, "trn_1", "trn_1")
	time.Sleep(400 * time.Millisecond) // longer than IdleAfter, but the turn holds it
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxRunning {
		t.Fatalf("a held sandbox must keep running (heartbeat), got %s", r.State)
	}
	release(context.Background())
	// Idle → ton618 pauses at IdleAfter (the provider's own timeout trails it, for when ton618
	// is down).
	r := e.waitState(st.Row.ID, protocol.CloudSandboxPaused, 3*time.Second)
	if r.PauseMode == "" || r.ExpiresAt == nil || r.RunSeconds < 0 {
		t.Fatalf("paused row: %+v", r)
	}
	// Paused past retention → killed with end_reason retention.
	r = e.waitState(st.Row.ID, protocol.CloudSandboxKilled, 3*time.Second)
	if r.EndReason != protocol.CloudEndRetention {
		t.Fatalf("end reason = %q, want retention", r.EndReason)
	}
	evs := e.events(st.Row.ID)
	for _, typ := range []string{"requested", "creating", "created", "agent_connected", "turn_started", "turn_ended", "paused", "killed"} {
		if !hasEvent(evs, typ, nil) {
			t.Fatalf("missing event %s in %v", typ, eventTypes(evs))
		}
	}
	if !hasEvent(evs, "paused", func(ev db.CloudEventRow) bool { return ev.Reason == "idle" }) {
		t.Fatalf("paused event must say idle: %v", evs)
	}
	if !hasEvent(evs, "killed", func(ev db.CloudEventRow) bool { return ev.Reason == protocol.CloudEndRetention }) {
		t.Fatal("killed event must say retention")
	}
	assertRequestIDs(t, r, evs)
}

func TestReclaimMissedHeartbeatProviderPausesOnItsOwn(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.IdleAction = sandbox.OnTimeoutPause }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	// The turn holds it, then the server "dies": the heartbeat stops and the TTL fires.
	_ = e.svc.Hold(context.Background(), st, "trn_1", "trn_1")
	e.svc.Stop() // stops heartbeats (the service process died)
	for _, d := range e.drivers {
		d.Expire(st.Row.ProviderRef)
	}
	time.Sleep(100 * time.Millisecond)
	for _, d := range e.drivers {
		if got := d.State(st.Row.ProviderRef); got != sandbox.ProviderPaused {
			t.Fatalf("provider state %q: the provider must pause on its own", got)
		}
	}
	// A new server process reconciles and records the provider's pause.
	svc2 := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := e.drivers[row.ID]; ok {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}},
		Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope()})
	if err := svc2.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc2.Reconcile(context.Background())
	r := e.get(st.Row.ID)
	if r.State != protocol.CloudSandboxPaused {
		t.Fatalf("after restart: %s (events %v)", r.State, eventTypes(e.events(st.Row.ID)))
	}
}

func TestReclaimOrphansAndStuckRows(t *testing.T) {
	e := newEnv(t, nil, "a")
	ctx := context.Background()
	var svcID string
	var d *fake.Driver
	for id, drv := range e.drivers {
		svcID, d = id, drv
	}
	// An orphan in our scope, one in another scope.
	d.Inject("orphan1", map[string]string{"ton618.scope": e.svc.Scope(), "ton618.request": "req_orphan"})
	d.Inject("other1", map[string]string{"ton618.scope": "someone-else"})
	// A row stuck in creating.
	stuck, err := e.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{ID: "sbx_stuck" + uuid.NewString()[:6], RequestID: sandbox.NewRequestID(), WorkspaceID: e.ws, Kind: "prebuild"},
		db.CloudEventRow{Type: protocol.CloudEventRequested})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.store.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE id = $1`, stuck.ID) })
	if _, err := e.store.TransitionCloudSandbox(ctx, stuck.ID, -1, protocol.CloudSandboxCreating, db.CloudSandboxPatch{ServiceID: &svcID}, nil); err != nil {
		t.Fatal(err)
	}
	// A row stuck in killing whose provider sandbox still exists.
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.TransitionCloudSandbox(ctx, st.Row.ID, -1, protocol.CloudSandboxKilling, db.CloudSandboxPatch{EndReason: strp(protocol.CloudEndRequest)}, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(900 * time.Millisecond) // well past StuckAfter (DB and app clocks may differ slightly)
	e.svc.Reconcile(ctx)
	refs := map[string]bool{}
	for _, r := range d.Refs() {
		refs[r] = true
	}
	if refs["orphan1"] {
		t.Fatal("orphan in our scope must be killed")
	}
	if !refs["other1"] {
		t.Fatal("a sandbox in another scope must never be touched")
	}
	if r := e.get(stuck.ID); r.State != protocol.CloudSandboxFailed {
		t.Fatalf("stuck creating → failed, got %s", r.State)
	}
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxKilled || refs[st.Row.ProviderRef] {
		t.Fatalf("stuck killing → killed at the provider, got %s (ref alive %v)", r.State, refs[st.Row.ProviderRef])
	}
}

func strp(s string) *string { return &s }

func TestFailoverToNextServiceWithAttemptEvents(t *testing.T) {
	e := newEnv(t, nil, "a", "b")
	var first, second string
	for id := range e.drivers {
		if first == "" || id < first {
			first = id
		}
	}
	for id := range e.drivers {
		if id != first {
			second = id
		}
	}
	// Service order follows priority; find which one is tried first.
	svcs, _ := e.svc.ServiceViews(context.Background())
	var order []string
	for _, v := range svcs {
		if _, ok := e.drivers[v.ID]; ok {
			order = append(order, v.ID)
		}
	}
	first, second = order[0], order[1]
	e.drivers[first].FailNext("create", &sandbox.ProviderError{Op: "create sandbox", Status: 503, Message: "no capacity", ProviderRequestID: "prov-503", Kind: sandbox.ErrRetryable})
	st, err := e.ensure()
	if err != nil {
		t.Fatalf("Ensure must fail over: %v", err)
	}
	if st.Row.ServiceID != second || st.Row.Attempts != 2 {
		t.Fatalf("created on %s (attempts %d), want %s with 2 attempts", st.Row.ServiceID, st.Row.Attempts, second)
	}
	evs := e.events(st.Row.ID)
	if !hasEvent(evs, protocol.CloudEventCreateAttemptFailed, func(ev db.CloudEventRow) bool {
		return ev.ServiceID == first && ev.RequestID == st.Row.RequestID && ev.ProviderRequestID == "prov-503"
	}) {
		t.Fatalf("create_attempt_failed with service + request id + provider request id: %+v", evs)
	}
	// The failure opened the first service's circuit (CircuitAfter = 1): the next create skips it.
	e.svc.EndThread(context.Background(), e.thread.ID, protocol.CloudEndRequest)
	st2, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	if st2.Row.ServiceID != second || st2.Row.Attempts != 1 {
		t.Fatalf("an unhealthy service must be skipped: %s attempts %d", st2.Row.ServiceID, st2.Row.Attempts)
	}
	// Pinned: the sandbox's later calls go to its service; when it goes down the sandbox is
	// unavailable (not failed) and the thread starts fresh elsewhere.
	assertRequestIDs(t, st.Row, evs)
}

func TestAllServicesFailGivesRequestID(t *testing.T) {
	e := newEnv(t, nil, "a")
	for _, d := range e.drivers {
		d.FailNext("create", &sandbox.ProviderError{Op: "create sandbox", Status: 503, Kind: sandbox.ErrRetryable})
	}
	_, err := e.ensure()
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.Code != protocol.CloudErrSandboxStartFailed || ge.RequestID == "" {
		t.Fatalf("want GateError sandbox_start_failed with request id, got %v", err)
	}
	r := e.get(ge.SandboxID)
	if r.State != protocol.CloudSandboxFailed || r.EndReason != protocol.CloudEndCreateFailed || r.RequestID != ge.RequestID {
		t.Fatalf("failed row: %+v", r)
	}
}

func TestRunningLimitPerWorkspace(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.MaxRunning = 1 }, "a")
	ctx := context.Background()
	// Occupy the one slot with another thread's sandbox.
	other, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, Title: "other", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, other.ID)
		_ = e.store.DeleteThread(context.Background(), other.ID)
	})
	if _, err := e.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: e.ws, ThreadID: other.ID}); err != nil {
		t.Fatalf("first sandbox: %v", err)
	}
	_, err = e.ensure()
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.Code != protocol.CloudErrLimitReached {
		t.Fatalf("second sandbox must hit the limit, got %v", err)
	}
	if r := e.get(ge.SandboxID); r.State != protocol.CloudSandboxFailed || r.EndReason != protocol.CloudErrLimitReached {
		t.Fatalf("limit row: %+v", r)
	}
}

func rebuildWithLimit(t *testing.T, e *env, limit int) *sandbox.Service {
	cfg := e.cfg
	cfg.MaxRunning = limit
	svc := sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := e.drivers[row.ID]; ok {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}}, Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope()})
	if err := svc.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestOutOfCreditsRefusesWithRequestID(t *testing.T) {
	e := newEnv(t, nil, "a")
	e.bill.deny = true
	_, err := e.ensure()
	var ge *sandbox.GateError
	if !errors.As(err, &ge) || ge.Code != protocol.CloudErrOutOfCredits || ge.RequestID == "" {
		t.Fatalf("want out_of_credits with request id, got %v", err)
	}
	if evs := e.events(ge.SandboxID); !hasEvent(evs, protocol.CloudEventAdmissionRefused, nil) {
		t.Fatalf("admission_refused event: %v", eventTypes(evs))
	}
}

func TestResumeAfterPauseAndMetering(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.IdleAction = sandbox.OnTimeoutPause }, "a")
	ctx := context.Background()
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr"}, "request"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	r := e.get(st.Row.ID)
	if r.State != protocol.CloudSandboxPaused || r.RunSeconds < 1 || r.CostMicros <= 0 {
		t.Fatalf("paused + metered: %+v", r)
	}
	st2, err := e.ensure()
	if err != nil {
		t.Fatalf("resume via Ensure: %v", err)
	}
	if st2.Row.ID != st.Row.ID || !st2.Resumed || st2.Row.ExecutionSeq != 2 {
		t.Fatalf("resume must reuse the sandbox: %+v", st2.Row)
	}
	evs := e.events(st.Row.ID)
	if !hasEvent(evs, "resumed", nil) || !hasEvent(evs, "pausing", func(ev db.CloudEventRow) bool {
		return ev.ActorKind == protocol.CloudActorUser && ev.RequestID != r.RequestID
	}) {
		t.Fatalf("user pause gets its own request id; resumed event present: %v", eventTypes(evs))
	}
	e.bill.mu.Lock()
	n := len(e.bill.usages)
	e.bill.mu.Unlock()
	if n == 0 {
		t.Fatal("running time must be billed")
	}
}

func TestUnavailableServiceStartsFreshElsewhere(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.IdleAction = sandbox.OnTimeoutPause }, "a", "b")
	ctx := context.Background()
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	pinned := st.Row.ServiceID
	if _, err := e.svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorPolicy}, "idle"); err != nil {
		t.Fatal(err)
	}
	// Its service goes down (health check fails → circuit open).
	e.drivers[pinned].FailNext("check", errors.New("connect: connection refused"))
	e.svc.HealthCheckAll(ctx)
	e.svc.Reconcile(ctx)
	if r := e.get(st.Row.ID); !r.Unavailable || r.State != protocol.CloudSandboxPaused {
		t.Fatalf("a sandbox on a down service is unavailable, not failed: %+v", r)
	}
	if v := e.svc.View(e.get(st.Row.ID)); v.Display != protocol.CloudDisplayUnavailable || v.ServiceProblem == "" {
		t.Fatalf("view: %+v", v)
	}
	// The next turn starts a fresh sandbox on the other service.
	st2, err := e.ensure()
	if err != nil {
		t.Fatalf("fresh sandbox elsewhere: %v", err)
	}
	if st2.Row.ID == st.Row.ID || st2.Row.ServiceID == pinned {
		t.Fatalf("want a new sandbox on another service: %+v", st2.Row)
	}
	if old := e.get(st.Row.ID); old.State != protocol.CloudSandboxKilled || old.EndReason != protocol.CloudEndMoved {
		t.Fatalf("the old one ends as moved: %+v", old)
	}
}

func TestIdleActionKill(t *testing.T) {
	e := newEnv(t, func(c *sandbox.Config) { c.IdleAction = sandbox.OnTimeoutKill }, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	release := e.svc.Hold(context.Background(), st, "trn", "trn")
	release(context.Background())
	r := e.waitState(st.Row.ID, protocol.CloudSandboxKilled, 3*time.Second)
	if r.EndReason != protocol.CloudEndIdle && r.EndReason != protocol.CloudEndLost {
		t.Fatalf("idle kill end reason: %q", r.EndReason)
	}
}

func TestReclaimMissedHeartbeatProviderKillsByDefault(t *testing.T) {
	e := newEnv(t, nil, "a")
	st, err := e.ensure()
	if err != nil {
		t.Fatal(err)
	}
	_ = e.svc.Hold(context.Background(), st, "trn_1", "trn_1")
	e.svc.Stop() // the server died: no more heartbeats
	for _, d := range e.drivers {
		d.Expire(st.Row.ProviderRef)
	}
	time.Sleep(100 * time.Millisecond)
	for _, d := range e.drivers {
		if got := d.State(st.Row.ProviderRef); got != "" {
			t.Fatalf("with onTimeout kill the provider must end the sandbox on its own, got %q", got)
		}
	}
	svc2 := sandbox.New(sandbox.Options{Store: e.store, Config: e.cfg, Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
		sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if d, ok := e.drivers[row.ID]; ok {
				return d, nil
			}
			return nil, errors.New("not a test service")
		}},
		Billing: e.bill, Tokens: tokens{}, Nodes: &nodes{up: map[string]bool{"*": true}}, Scope: e.svc.Scope()})
	if err := svc2.LoadServices(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc2.Reconcile(context.Background())
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxKilled {
		t.Fatalf("after restart: %s (events %v)", r.State, eventTypes(e.events(st.Row.ID)))
	}
}

func TestAdminOverviewAndServiceCapabilitiesConfig(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	cfg, err := sandbox.LoadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	cfg.Provider = "e2b"
	cfg.Template = "ubuntu-24-04"
	svc := sandbox.New(sandbox.Options{
		Store:  store,
		Config: cfg,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				var ec protocol.CloudServiceE2BConfig
				_ = json.Unmarshal(row.Config, &ec)
				tpl := ec.Template
				if tpl == "" {
					tpl = cfg.Template
				}
				return fake.New(fake.Options{
					Record:      true,
					PTY:         true,
					Ports:       true,
					Desktop:     ec.Desktop == "true",
					DesktopPort: ec.DesktopPort,
					Template:    tpl,
					OS:          "ubuntu-24.04",
				}), nil
			},
		},
		Billing: NoopBillingForTest{},
		Scope:   "test-caps",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	name := "caps-" + uuid.NewString()[:8]
	sizes := []protocol.CloudSize{
		{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960, Template: "ubuntu-24-04"},
	}
	saved, err := svc.SaveService(ctx, "", protocol.CloudServiceInput{
		Name:     &name,
		Provider: "e2b",
		APIKey:   "e2b_test_secret_1234",
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL:      "https://api.sandbox.test",
			Template:    "ubuntu-24-04",
			Desktop:     "true",
			DesktopPort: 6080,
		},
		Sizes: &sizes,
	})
	if err != nil {
		t.Fatalf("SaveService: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, saved.ID)
	})
	if saved.Capabilities == nil || !saved.Capabilities.PTY || !saved.Capabilities.Desktop || !saved.Capabilities.Ports || saved.Capabilities.DesktopPort != 6080 || saved.Capabilities.Template != "ubuntu-24-04" {
		t.Fatalf("saved capabilities: %+v", saved.Capabilities)
	}
	if len(saved.Sizes) != 1 || saved.Sizes[0].Template != "ubuntu-24-04" {
		t.Fatalf("saved sizes: %+v", saved.Sizes)
	}

	// AdminOverview exposes deployment defaults + service capabilities.
	ov, err := svc.AdminOverview(ctx)
	if err != nil {
		t.Fatalf("AdminOverview: %v", err)
	}
	if ov.DefaultTemplate != "ubuntu-24-04" || ov.DefaultSize != "large" || len(ov.Sizes) < 2 {
		t.Fatalf("overview defaults: template=%q defaultSize=%q sizes=%+v", ov.DefaultTemplate, ov.DefaultSize, ov.Sizes)
	}

	// Updating desktop=false takes effect immediately on SaveService (no stale DB capabilities),
	// and uppercase/padded config strings are normalized before storing.
	updated, err := svc.SaveService(ctx, saved.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL:          " https://api.sandbox.test ",
			Template:        " debian-12 ",
			Desktop:         " FALSE ",
			MemorySnapshots: " Auto ",
		},
	})
	if err != nil {
		t.Fatalf("SaveService patch: %v", err)
	}
	if updated.Capabilities == nil || updated.Capabilities.Desktop || updated.Capabilities.DesktopPort != 0 || updated.Capabilities.Template != "debian-12" {
		t.Fatalf("patched capabilities: %+v", updated.Capabilities)
	}
	if updated.E2B == nil || updated.E2B.Desktop != "false" || updated.E2B.MemorySnapshots != "auto" || updated.E2B.Template != "debian-12" {
		t.Fatalf("normalized e2b config: %+v", updated.E2B)
	}

	// Non-E2B (fake) provider must not inherit TON618_E2B_TEMPLATE.
	fakeEnv := newEnv(t, func(c *sandbox.Config) { c.Template = "ubuntu-24-04" }, "local-fake")
	if info := fakeEnv.svc.PrimaryProviderInfo(); info == nil || info.Template != "" {
		t.Fatalf("fake provider must not inherit E2B default template: %+v", info)
	}

	// Env-seeded service preserves custom size overrides across LoadServices/seedEnvService,
	// and HealthCheckAll broadcasts OnServiceChange when detected capabilities change on a healthy service.
	cfgEnv, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfgEnv.Provider = "e2b"
	cfgEnv.Template = "ton618-agent"
	cfgEnv.EnvE2B.APIKey = "e2b_env_secret_1234"
	var serviceChanges int
	var detectDesktop bool
	envSvc := sandbox.New(sandbox.Options{
		Store:  store,
		Config: cfgEnv,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				return &dynamicCapsDriver{
					Driver: fake.New(fake.Options{Record: true, PTY: true, Ports: true}),
					check: func() sandbox.Capabilities {
						return sandbox.Capabilities{
							Isolation: sandbox.IsolationContainer,
							PTY:       true,
							Ports:     true,
							Desktop:   detectDesktop,
							Template:  "ton618-agent",
						}
					},
				}, nil
			},
		},
		OnServiceChange: func() { serviceChanges++ },
		Billing:         NoopBillingForTest{},
		Scope:           "test-env-caps",
	})
	if err := envSvc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, sandbox.EnvServiceID)
	})
	envSizes := []protocol.CloudSize{{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960, Template: "ubuntu-24-04"}}
	savedEnv, err := envSvc.SaveService(ctx, sandbox.EnvServiceID, protocol.CloudServiceInput{Sizes: &envSizes})
	if err != nil {
		t.Fatalf("SaveService env sizes: %v", err)
	}
	if len(savedEnv.Sizes) != 1 || savedEnv.Sizes[0].Template != "ubuntu-24-04" {
		t.Fatalf("env service sizes must survive seedEnvService reload: %+v", savedEnv.Sizes)
	}
	// First health check marks service healthy (desktop=false).
	envSvc.HealthCheckAll(ctx)
	beforeChanges := serviceChanges
	// Second health check keeps health="healthy" but detects desktop=true -> must still notify clients.
	detectDesktop = true
	envSvc.HealthCheckAll(ctx)
	if serviceChanges <= beforeChanges {
		t.Fatalf("HealthCheckAll must trigger OnServiceChange when detected capabilities change (before=%d after=%d)", beforeChanges, serviceChanges)
	}
	// Reloading from Postgres JSONB and re-running HealthCheckAll with unchanged capabilities must NOT emit a spurious broadcast.
	if err := envSvc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	afterReload := serviceChanges
	envSvc.HealthCheckAll(ctx)
	if serviceChanges != afterReload {
		t.Fatalf("unchanged capabilities after JSONB reload must not emit OnServiceChange (before=%d after=%d)", afterReload, serviceChanges)
	}

	// Invalid desktop mode / port refused.
	if _, err := svc.SaveService(ctx, saved.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{Desktop: "bogus"},
	}); err == nil {
		t.Fatal("invalid desktop mode must be rejected")
	}
	if _, err := svc.SaveService(ctx, saved.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{DesktopPort: 70000},
	}); err == nil {
		t.Fatal("invalid desktopPort must be rejected")
	}
}

type dynamicCapsDriver struct {
	*fake.Driver
	check func() sandbox.Capabilities
}

func (d *dynamicCapsDriver) Capabilities() sandbox.Capabilities { return d.check() }
func (d *dynamicCapsDriver) Check(ctx context.Context, meta sandbox.CallMeta) sandbox.CheckResult {
	caps := d.check()
	return sandbox.CheckResult{OK: true, Steps: []sandbox.CheckStep{{Name: "health", OK: true}}, Caps: &caps}
}

type NoopBillingForTest struct{}

func (NoopBillingForTest) AdmitSandbox(context.Context, string) (bool, string, string) {
	return true, "", ""
}
func (NoopBillingForTest) RecordSandboxUsage(context.Context, sandbox.SandboxUsage) error {
	return nil
}
