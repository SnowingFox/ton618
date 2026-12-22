package sandbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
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
	cfg.SaveRetryGap = 10 * time.Millisecond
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
	// One in our scope that no row knows, one in another scope.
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
	reconcileTwice(ctx, e.svc)
	refs := map[string]bool{}
	for _, r := range d.Refs() {
		refs[r] = true
	}
	if d.State("orphan1") != sandbox.ProviderPaused {
		t.Fatalf("a sandbox that no row knows may have work: it is %q, want it paused", d.State("orphan1"))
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

// The idle action "kill" ends only a sandbox that nobody used.
func TestIdleActionKill(t *testing.T) {
	for _, used := range []bool{false, true} {
		e := newEnv(t, func(c *sandbox.Config) { longLived(c); c.IdleAction = sandbox.OnTimeoutKill }, "a")
		st, err := e.ensure()
		if err != nil {
			t.Fatal(err)
		}
		want := protocol.CloudSandboxKilled
		if used {
			e.use(st)
			want = protocol.CloudSandboxPaused
		}
		e.idle(st.Row.ID)
		e.svc.Reconcile(context.Background())
		if r := e.get(st.Row.ID); r.State != want {
			t.Fatalf("used %v: sandbox %s (%s), want %s", used, r.State, r.EndReason, want)
		}
	}
}

// The server dies: the provider pauses the sandbox at its timeout, whatever the idle action is.
func TestMissedHeartbeatWithIdleActionKillPauses(t *testing.T) {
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
		if got := d.State(st.Row.ProviderRef); got != sandbox.ProviderPaused {
			t.Fatalf("the provider has it as %q, want paused", got)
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
	if r := e.get(st.Row.ID); r.State != protocol.CloudSandboxPaused {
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

	// Invalid desktop mode / port refused (including reserved envd port 49983).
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
	if _, err := svc.SaveService(ctx, saved.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{DesktopPort: sandbox.EnvdPort},
	}); err == nil {
		t.Fatal("reserved envd port 49983 must be rejected as desktopPort")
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

// Finding 10: bad E2B config with persisted DB capabilities (even if a factory returns a typed-nil
// *e2b.Driver alongside an error) must never panic LoadServices/ServiceViews/HealthCheckAll; only
// that service becomes misconfigured while healthy sibling services keep working.
func TestLoadServicesBadE2BConfigWithCachedCapsDoesNotPanic(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	badID := "svc_bad_" + suffix
	goodID := "svc_good_" + suffix

	badCfg, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: "ftp://invalid.example", Template: "ton618-agent"})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: badID, Name: "bad-" + suffix, Provider: "e2b", Enabled: true, Priority: 0, Source: "db",
		Config: badCfg, APIKey: "e2b_bad_key",
	}, false); err != nil {
		t.Fatal(err)
	}
	cachedCaps := json.RawMessage(`{"id":"e2b","template":"ton618-agent","desktop":true,"hints":{"configFingerprint":"abc","template":"ton618-agent","desktop":true,"detectedFSOnly":true}}`)
	if err := store.SetCloudServiceHealth(ctx, badID, db.CloudServiceHealthUpdate{
		Health: string(protocol.CloudServiceHealthy), CheckedAt: time.Now(), Capabilities: cachedCaps,
	}); err != nil {
		t.Fatal(err)
	}

	goodSrv := e2btest.New(e2btest.Options{APIKey: "e2b_good_key"})
	defer goodSrv.Close()
	goodCfg, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: goodSrv.URL, SandboxURL: goodSrv.URL, Template: "ton618-agent"})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: goodID, Name: "good-" + suffix, Provider: "e2b", Enabled: true, Priority: 1, Source: "db",
		Config: goodCfg, APIKey: "e2b_good_key",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = ANY($1)`, []string{badID, goodID})
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "test-bad-e2b-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			// Intentionally returns e2b.New directly (typed nil on error) to prove LoadServices guards it too.
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				var c protocol.CloudServiceE2BConfig
				_ = json.Unmarshal(row.Config, &c)
				return e2b.New(e2b.Config{APIKey: row.APIKey, APIURL: c.APIURL, SandboxURL: c.SandboxURL, Template: c.Template})
			},
		},
		Billing: NoopBillingForTest{},
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatalf("LoadServices: %v", err)
	}
	if !svc.Enabled() {
		t.Fatal("healthy sibling service must keep Cloud enabled")
	}
	svc.HealthCheckAll(ctx)
	views, err := svc.ServiceViews(ctx)
	if err != nil {
		t.Fatalf("ServiceViews: %v", err)
	}
	var sawBad, sawGood bool
	for _, v := range views {
		if v.ID == badID {
			sawBad = true
			if v.Health != protocol.CloudServiceMisconfig || v.HealthError == "" {
				t.Fatalf("bad service should be misconfigured, got %+v", v)
			}
		}
		if v.ID == goodID {
			sawGood = true
			if v.Health != protocol.CloudServiceHealthy {
				t.Fatalf("good sibling service should stay healthy, got %+v", v)
			}
		}
	}
	if !sawBad || !sawGood {
		t.Fatalf("missing services in views: bad=%v good=%v", sawBad, sawGood)
	}
}

type connectRecordingDriver struct {
	*fake.Driver
	mu          sync.Mutex
	connectTTLs []time.Duration
}

func (d *connectRecordingDriver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.mu.Lock()
	d.connectTTLs = append(d.connectTTLs, timeout)
	d.mu.Unlock()
	return d.Driver.Connect(ctx, meta, ref, timeout)
}

func (d *connectRecordingDriver) lastConnectTTL() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.connectTTLs) == 0 {
		return 0
	}
	return d.connectTTLs[len(d.connectTTLs)-1]
}

// Finding 31: WakeForThread on an already-running idle sandbox with a +60m manual Extend must
// preserve the extended DB ExpiresAt and pass at least remaining+idleGrace (bounded by MaxRun)
// to Connect instead of truncating to TurnLeaseTTL.
func TestWakePreservesManualTimeExtension(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "wake-ext-" + suffix, Slug: "wake-ext-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })

	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "wake-ext", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	svcID := "svc_wake_" + suffix
	baseDrv := fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond})
	defer baseDrv.Close()
	recDrv := &connectRecordingDriver{Driver: baseDrv}
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "wake-" + suffix, Provider: "fake", Enabled: true, Priority: 0, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAfter = 2 * time.Minute
	cfg.TurnLeaseTTL = 5 * time.Minute
	cfg.ReconcileEvery = 30 * time.Second
	cfg.MaxRun = 2 * time.Hour

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "wake-ext-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("not this test service")
				}
				return recDrv, nil
			},
		},
		Billing: NoopBillingForTest{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	req := sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID, OwnerUserID: "usr_1"}
	row, err := svc.WakeForThread(ctx, req, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr_1"})
	if err != nil {
		t.Fatalf("initial WakeForThread: %v", err)
	}

	// User manually extends running idle sandbox by +60m.
	extRow, err := svc.Extend(ctx, row.ID, 60, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr_1"})
	if err != nil {
		t.Fatalf("Extend: %v", err)
	}
	if extRow.ExpiresAt == nil || time.Until(*extRow.ExpiresAt) < 55*time.Minute {
		t.Fatalf("expected ~60m extension, got %v", extRow.ExpiresAt)
	}

	// Second WakeForThread reconnects to the already-running idle sandbox: must NOT shorten ExpiresAt or provider TTL!
	woken, err := svc.WakeForThread(ctx, req, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr_1"})
	if err != nil {
		t.Fatalf("second WakeForThread: %v", err)
	}
	if woken.ID != row.ID {
		t.Fatalf("expected same sandbox %s, got %s", row.ID, woken.ID)
	}
	if woken.ExpiresAt == nil || woken.ExpiresAt.Before(extRow.ExpiresAt.Add(-time.Second)) {
		t.Fatalf("WakeForThread shortened manual extension: before=%v after=%v", extRow.ExpiresAt, woken.ExpiresAt)
	}
	if gotTTL := recDrv.lastConnectTTL(); gotTTL < 59*time.Minute {
		t.Fatalf("Connect TTL must preserve extended remaining+idleGrace, got %s", gotTTL)
	}
}

// Finding 30 (service half): TouchInteractive keeps a sandbox alive past a short IdleAfter while
// respecting MaxRun (stops extending once MaxRun elapses).
func TestTouchInteractiveRefreshesShortIdleAndRespectsMaxRun(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]
	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "touch-" + suffix, Slug: "touch-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "touch", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	svcID := "svc_touch_" + suffix
	drv := fake.New(fake.Options{Record: true, Clock: clock, TickEvery: time.Hour})
	defer drv.Close()
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "touch-" + suffix, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.IdleAfter = 10 * time.Second
	cfg.MaxRun = 25 * time.Second
	cfg.ReconcileEvery = time.Second

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "touch-" + suffix, Clock: clock,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return drv, nil
			},
		},
		Billing: NoopBillingForTest{}, Nodes: &nodes{up: map[string]bool{"*": true}}, ServerWSURL: "ws://test/ws/nodes",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	row, err := svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID}, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	maxDeadline := row.LastRunningAt.Add(cfg.MaxRun)

	// Touch at +5s (well before 10s IdleAfter) extends ExpiresAt to +15s; reconciler keeps it alive at +12s.
	advance(5 * time.Second)
	if err := svc.TouchInteractive(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	advance(7 * time.Second) // now = +12s (> original 10s IdleAfter, < +15s refreshed deadline)
	svc.Reconcile(ctx)
	got, err := store.GetCloudSandbox(ctx, row.ID)
	if err != nil || got.State != protocol.CloudSandboxRunning {
		t.Fatalf("sandbox should stay running past initial IdleAfter when touched: state=%s err=%v", got.State, err)
	}

	// Touch at +20s must clamp ExpiresAt to MaxRun (+25s), never +30s!
	advance(8 * time.Second) // now = +20s
	if err := svc.TouchInteractive(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetCloudSandbox(ctx, row.ID)
	if got.ExpiresAt == nil || got.ExpiresAt.After(maxDeadline.Add(time.Second)) {
		t.Fatalf("TouchInteractive must clamp ExpiresAt to MaxRun (%v), got %v", maxDeadline, got.ExpiresAt)
	}
}

// Findings 33, 34, 36, 38: Service desktop lifecycle with real e2b.Driver against e2btest:
// - MarkDesktopUnavailable recovers on next HealthCheckAll when template probe reports Desktop:true;
// - PortTarget / DesktopPortTarget reject reserved envd port 49983;
// - Incomplete cached Conn (missing TrafficAccessToken) refreshes via Connect, and InvalidateConn drops cache;
// - Per-template capabilities: desktop size works under headless default, legacy headless sandbox is rejected under desktop default, snapshot sandbox inherits size/default template.
func TestServiceDesktopCapabilitiesConnRefreshAndEnvdPort(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "desk-" + suffix, Slug: "desk-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })

	e2bSrv := e2btest.New(e2btest.Options{
		APIKey:  "e2b_k",
		Desktop: true,
		Templates: map[string]e2btest.TemplateMeta{
			"headless-default": {
				OS:           "debian-12",
				Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: false, Ports: true},
			},
			"ubuntu-desktop": {
				OS:           "ubuntu-24.04",
				Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6090},
			},
		},
	})
	defer e2bSrv.Close()

	// 1. Service with headless default template + desktop per-size template override.
	headlessSvcID := "svc_hl_" + suffix
	headlessCfg, _ := json.Marshal(protocol.CloudServiceE2BConfig{
		APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL, Template: "headless-default", Desktop: "auto",
	})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: headlessSvcID, Name: "hl-" + suffix, Provider: "e2b", Enabled: true, Priority: 0, Source: "db",
		Config: headlessCfg, APIKey: "e2b_k",
		Sizes: []protocol.CloudSize{
			{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960},
			{ID: "desktop", Label: "Desktop", VCPU: 4, MemoryMB: 8192, DiskMB: 40960, Template: "ubuntu-desktop"},
		},
	}, false); err != nil {
		t.Fatal(err)
	}
	// 2. Service with desktop default template (used to test legacy headless sandbox + MarkDesktopUnavailable recovery).
	desktopSvcID := "svc_dk_" + suffix
	desktopCfg, _ := json.Marshal(protocol.CloudServiceE2BConfig{
		APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL, Template: "ubuntu-desktop", Desktop: "auto",
	})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: desktopSvcID, Name: "dk-" + suffix, Provider: "e2b", Enabled: true, Priority: 1, Source: "db",
		Config: desktopCfg, APIKey: "e2b_k",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = ANY($1)`, []string{headlessSvcID, desktopSvcID})
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = ANY($1)`, []string{headlessSvcID, desktopSvcID})
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.Sizes = []sandbox.Size{
		{ID: "large", Label: "Large", VCPU: 4, MemoryMB: 8192, DiskMB: 40960},
		{ID: "desktop", Label: "Desktop", VCPU: 4, MemoryMB: 8192, DiskMB: 40960, Template: "ubuntu-desktop"},
	}

	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "desk-caps-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				var c protocol.CloudServiceE2BConfig
				_ = json.Unmarshal(row.Config, &c)
				d, err := e2b.New(e2b.Config{
					APIKey: row.APIKey, APIURL: c.APIURL, SandboxURL: c.SandboxURL,
					Template: c.Template, Desktop: c.Desktop, DesktopPort: c.DesktopPort,
				})
				if err != nil {
					return nil, err
				}
				return d, nil
			},
		},
		Billing: NoopBillingForTest{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	svc.HealthCheckAll(ctx)

	// Finding 33: MarkDesktopUnavailable disables Desktop, and next HealthCheckAll recovers it when template reports Desktop:true.
	if info := svc.ProviderInfoFor(desktopSvcID); info == nil || !info.Desktop {
		t.Fatalf("desktop service should have Desktop=true after health check: %+v", info)
	}
	svc.MarkDesktopUnavailable(ctx, desktopSvcID)
	if info := svc.ProviderInfoFor(desktopSvcID); info == nil || info.Desktop {
		t.Fatalf("MarkDesktopUnavailable should disable Desktop: %+v", info)
	}
	svc.HealthCheckAll(ctx)
	if info := svc.ProviderInfoFor(desktopSvcID); info == nil || !info.Desktop {
		t.Fatalf("HealthCheckAll with trusted Desktop:true template probe must recover Desktop: %+v", info)
	}

	// Finding 38a: Under headless default service, a sandbox created with the "desktop" size override
	// (Template="ubuntu-desktop", DesktopPort=6090) MUST succeed on EnsureDesktop, CheckDesktopStatus,
	// ResizeDesktop, and DesktopPortTarget (targeting port 6090).
	thDesk, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "th-desk", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thDesk.ID) })
	deskSB, err := svc.WakeForThread(ctx, sandbox.StartRequest{
		WorkspaceID: wsRow.ID, ThreadID: thDesk.ID, Size: "desktop",
	}, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	if err != nil {
		t.Fatalf("WakeForThread desktop size: %v", err)
	}
	if deskSB.ServiceID != headlessSvcID || deskSB.Template != "ubuntu-desktop" {
		t.Fatalf("expected sandbox on headlessSvc with template ubuntu-desktop, got svc=%s tpl=%s", deskSB.ServiceID, deskSB.Template)
	}
	st, err := svc.EnsureDesktop(ctx, deskSB.ID, 1280, 800)
	if err != nil || !st.Running {
		t.Fatalf("EnsureDesktop on per-size desktop template under headless default failed: %v %+v", err, st)
	}
	if _, err := svc.CheckDesktopStatus(ctx, deskSB.ID); err != nil {
		t.Fatalf("CheckDesktopStatus on per-size desktop template failed: %v", err)
	}
	if _, err := svc.ResizeDesktop(ctx, deskSB.ID, 1024, 768); err != nil {
		t.Fatalf("ResizeDesktop on per-size desktop template failed: %v", err)
	}
	pt, err := svc.DesktopPortTarget(ctx, deskSB.ID, "", 0)
	if err != nil {
		t.Fatalf("DesktopPortTarget on per-size desktop template failed: %v", err)
	}
	if pt.Headers.Get("E2b-Sandbox-Port") != "6090" {
		t.Fatalf("expected per-size template port 6090, got %q", pt.Headers.Get("E2b-Sandbox-Port"))
	}

	// Finding 34: Service.PortTarget and Service.DesktopPortTarget must refuse reserved envd port 49983.
	if _, err := svc.PortTarget(ctx, deskSB.ID, sandbox.EnvdPort, "/", false); !errors.Is(err, sandbox.ErrReservedPort) {
		t.Fatalf("Service.PortTarget(49983) = %v, want ErrReservedPort", err)
	}
	if _, err := svc.DesktopPortTarget(ctx, deskSB.ID, "/websockify", sandbox.EnvdPort); !errors.Is(err, sandbox.ErrReservedPort) {
		t.Fatalf("Service.DesktopPortTarget(49983) = %v, want ErrReservedPort", err)
	}

	// Finding 38b: Under desktop default service, a legacy headless sandbox (Template="headless-default")
	// MUST be rejected cleanly with ErrDesktopUnsupported across all desktop endpoints.
	legacyRef := "fk-legacy-" + suffix
	e2bSrv.Inject(legacyRef, map[string]string{"ton618.scope": "desk-caps-" + suffix})
	legacyRow, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sandbox.NewSandboxID(), RequestID: sandbox.NewRequestID(), WorkspaceID: wsRow.ID,
		Kind: string(protocol.CloudSandboxKindPrebuild), Provider: "e2b", Template: "headless-default",
		StartedFrom: "template", Size: "large", RequestedAt: time.Now(),
	}, db.CloudEventRow{Type: protocol.CloudEventRequested})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := store.TransitionCloudSandbox(ctx, legacyRow.ID, legacyRow.StateVersion, protocol.CloudSandboxRunning, db.CloudSandboxPatch{
		ServiceID: strp(desktopSvcID), ProviderRef: strp(legacyRef), AccessToken: strp("tok-" + legacyRef),
		StartedAt: &now, LastRunningAt: &now,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnsureDesktop(ctx, legacyRow.ID, 1024, 768); !errors.Is(err, sandbox.ErrDesktopUnsupported) {
		t.Fatalf("EnsureDesktop on legacy headless sandbox = %v, want ErrDesktopUnsupported", err)
	}
	if _, err := svc.CheckDesktopStatus(ctx, legacyRow.ID); !errors.Is(err, sandbox.ErrDesktopUnsupported) {
		t.Fatalf("CheckDesktopStatus on legacy headless sandbox = %v, want ErrDesktopUnsupported", err)
	}
	if _, err := svc.ResizeDesktop(ctx, legacyRow.ID, 1024, 768); !errors.Is(err, sandbox.ErrDesktopUnsupported) {
		t.Fatalf("ResizeDesktop on legacy headless sandbox = %v, want ErrDesktopUnsupported", err)
	}
	if _, err := svc.DesktopPortTarget(ctx, legacyRow.ID, "", 0); !errors.Is(err, sandbox.ErrDesktopUnsupported) {
		t.Fatalf("DesktopPortTarget on legacy headless sandbox = %v, want ErrDesktopUnsupported", err)
	}

	// Finding 38c: Snapshot-started sandbox on desktop default service inherits default template capabilities.
	snapRef := "fk-snap-" + suffix
	e2bSrv.Inject(snapRef, map[string]string{"ton618.scope": "desk-caps-" + suffix})
	snapRow, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sandbox.NewSandboxID(), RequestID: sandbox.NewRequestID(), WorkspaceID: wsRow.ID,
		Kind: string(protocol.CloudSandboxKindPrebuild), Provider: "e2b", Template: "sandbox/my-repo:main",
		StartedFrom: "snapshot", SnapshotRef: "sandbox/my-repo:main", Size: "large", RequestedAt: time.Now(),
	}, db.CloudEventRow{Type: protocol.CloudEventRequested})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionCloudSandbox(ctx, snapRow.ID, snapRow.StateVersion, protocol.CloudSandboxRunning, db.CloudSandboxPatch{
		ServiceID: strp(desktopSvcID), ProviderRef: strp(snapRef), AccessToken: strp("tok-" + snapRef),
		StartedAt: &now, LastRunningAt: &now,
	}, nil); err != nil {
		t.Fatal(err)
	}
	if ptSnap, err := svc.DesktopPortTarget(ctx, snapRow.ID, "", 0); err != nil || ptSnap.Headers.Get("E2b-Sandbox-Port") != "6090" {
		t.Fatalf("DesktopPortTarget on snapshot sandbox under desktop default failed: err=%v hdr=%+v", err, ptSnap.Headers)
	}
}

type flakyTrafficConnDriver struct {
	sandbox.Driver
	connectCalls atomic.Int32
	tokenSeq     atomic.Int32
	omitToken    atomic.Bool
}

func (d *flakyTrafficConnDriver) UsesTrafficAccessToken() bool { return true }

func (d *flakyTrafficConnDriver) Create(ctx context.Context, meta sandbox.CallMeta, spec sandbox.CreateSpec) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	c, info, res, err := d.Driver.Create(ctx, meta, spec)
	if err == nil && d.omitToken.Load() {
		// Simulate initial Create/cache having Ref + AccessToken but empty TrafficAccessToken.
		c.TrafficAccessToken = ""
	}
	return c, info, res, err
}

func (d *flakyTrafficConnDriver) Connect(ctx context.Context, meta sandbox.CallMeta, ref string, timeout time.Duration) (sandbox.Conn, sandbox.Info, sandbox.CallResult, error) {
	d.connectCalls.Add(1)
	c, info, res, err := d.Driver.Connect(ctx, meta, ref, timeout)
	if err != nil {
		return c, info, res, err
	}
	if d.omitToken.Load() {
		c.TrafficAccessToken = ""
		return c, info, res, nil
	}
	n := d.tokenSeq.Add(1)
	c.TrafficAccessToken = "traffic-fresh-" + string(rune('0'+n))
	return c, info, res, nil
}

func (d *flakyTrafficConnDriver) PortTarget(c sandbox.Conn, meta sandbox.CallMeta, port int, path string, websocket bool) (sandbox.PortTarget, error) {
	return d.Driver.(sandbox.PortRouter).PortTarget(c, meta, port, path, websocket)
}

// Finding 36: An incomplete cached Conn (Ref!="" but TrafficAccessToken=="") must NOT short-circuit
// forever in ensureDesktopConn; it refreshes via Connect when needed, caches once recovered, and
// InvalidateConn drops the cache so the next call fetches a fresh token.
func TestEnsureDesktopConnRefreshesMissingTrafficTokenAndInvalidateConn(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	wsRow, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "conn-" + suffix, Slug: "conn-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsRow.ID) })
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: wsRow.ID, Title: "conn", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })

	e2bSrv := e2btest.New(e2btest.Options{APIKey: "k", Desktop: true})
	defer e2bSrv.Close()
	baseDrv, err := e2b.New(e2b.Config{APIKey: "k", APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL, Template: "ton618-agent", Desktop: "true"})
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyTrafficConnDriver{Driver: baseDrv}
	flaky.omitToken.Store(true)

	svcID := "svc_conn_" + suffix
	cfgJSON, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL, Template: "ton618-agent", Desktop: "true"})
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "conn-" + suffix, Provider: "e2b", Enabled: true, Source: "db", Config: cfgJSON, APIKey: "k",
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: store, Config: cfg, Scope: "conn-" + suffix,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
				if row.ID != svcID {
					return nil, errors.New("other")
				}
				return flaky, nil
			},
		},
		Billing: NoopBillingForTest{}, Nodes: &nodes{up: map[string]bool{"*": true}},
		ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// Create sandbox while TrafficAccessToken is omitted -> s.conns caches incomplete Conn (TrafficAccessToken == "").
	sb, err := svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: wsRow.ID, ThreadID: th.ID}, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	if err != nil {
		t.Fatal(err)
	}

	// Now upstream recovers and starts returning TrafficAccessToken on Connect.
	flaky.omitToken.Store(false)
	before := flaky.connectCalls.Load()
	pt1, err := svc.DesktopPortTarget(ctx, sb.ID, "", 0)
	if err != nil {
		t.Fatalf("DesktopPortTarget #1: %v", err)
	}
	if got := pt1.Headers.Get("e2b-traffic-access-token"); got != "traffic-fresh-1" {
		t.Fatalf("expected refreshed traffic token traffic-fresh-1, got %q", got)
	}
	if flaky.connectCalls.Load() != before+1 {
		t.Fatalf("expected 1 Connect refresh for incomplete cached conn, got %d", flaky.connectCalls.Load()-before)
	}

	// Second call must hit the now-complete cache without another Connect.
	pt2, err := svc.DesktopPortTarget(ctx, sb.ID, "", 0)
	if err != nil {
		t.Fatalf("DesktopPortTarget #2: %v", err)
	}
	if pt2.Headers.Get("e2b-traffic-access-token") != "traffic-fresh-1" || flaky.connectCalls.Load() != before+1 {
		t.Fatalf("expected cached token without extra Connect: tok=%q calls=%d", pt2.Headers.Get("e2b-traffic-access-token"), flaky.connectCalls.Load()-before)
	}

	// InvalidateConn drops the cached conn so the next call refreshes via Connect again.
	svc.InvalidateConn(sb.ID)
	pt3, err := svc.DesktopPortTarget(ctx, sb.ID, "", 0)
	if err != nil {
		t.Fatalf("DesktopPortTarget #3 after InvalidateConn: %v", err)
	}
	if got := pt3.Headers.Get("e2b-traffic-access-token"); got != "traffic-fresh-2" {
		t.Fatalf("expected fresh token traffic-fresh-2 after InvalidateConn, got %q", got)
	}
	if flaky.connectCalls.Load() != before+2 {
		t.Fatalf("expected Connect refresh after InvalidateConn, got %d", flaky.connectCalls.Load()-before)
	}
}

// Finding 39: Switching a service's memorySnapshots from "false" to "auto" (or changing endpoint/
// template/desktop config) must clear stale persisted capabilities on upsert AND never poison
// memory snapshots via SeedCapabilities; meanwhile rotating API key with unchanged config keeps
// runtime-detected FS-only hints.
func TestConfigChangeClearsStaleCapabilitiesAndPreservesMemorySnapshots(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	srvMem := e2btest.New(e2btest.Options{
		APIKey: "k1",
		Templates: map[string]e2btest.TemplateMeta{
			"ton618-agent": {OS: "ubuntu-24.04", Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080}},
		},
	})
	defer srvMem.Close()
	srvFS := e2btest.New(e2btest.Options{
		APIKey: "k1",
		FSOnly: true,
		Templates: map[string]e2btest.TemplateMeta{
			"ton618-agent": {OS: "ubuntu-24.04", Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080}},
		},
	})
	defer srvFS.Close()

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	cfg.Template = "ton618-agent"

	makeSvc := func() *sandbox.Service {
		s := sandbox.New(sandbox.Options{
			Store: store, Config: cfg, Scope: "cfg-caps-" + suffix,
			Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
				sandbox.ProviderE2B: func(row db.CloudServiceRow) (sandbox.Driver, error) {
					var c protocol.CloudServiceE2BConfig
					_ = json.Unmarshal(row.Config, &c)
					d, err := e2b.New(e2b.Config{
						APIKey: row.APIKey, APIURL: c.APIURL, SandboxURL: c.SandboxURL, Domain: c.Domain,
						MemorySnapshots: c.MemorySnapshots, Desktop: c.Desktop, DesktopPort: c.DesktopPort,
						Template: c.Template,
					})
					if err != nil {
						return nil, err
					}
					return d, nil
				},
			},
			Billing: NoopBillingForTest{},
		})
		if err := s.LoadServices(ctx); err != nil {
			t.Fatal(err)
		}
		return s
	}

	svc := makeSvc()
	name := "mem-" + suffix
	created, err := svc.SaveService(ctx, "", protocol.CloudServiceInput{
		Name: &name, Provider: "e2b", APIKey: "k1",
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL: srvMem.URL, SandboxURL: srvMem.URL, Template: "ton618-agent",
			MemorySnapshots: "false", Desktop: "auto",
		},
	})
	if err != nil {
		t.Fatalf("SaveService initial: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, created.ID)
	})

	// Run health check while memorySnapshots="false": persists capabilities with memoryPause=false.
	svc.HealthCheckAll(ctx)
	rowBefore, err := store.GetCloudService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	var prevInfo protocol.CloudProviderInfo
	if err := json.Unmarshal(rowBefore.Capabilities, &prevInfo); err != nil || prevInfo.ID != "e2b" || prevInfo.MemoryPause {
		t.Fatalf("expected persisted capabilities with memoryPause=false, got err=%v raw=%s", err, string(rowBefore.Capabilities))
	}

	// Switch memorySnapshots from "false" -> "auto": upsert must clear stale DB capabilities AND
	// driver must immediately advertise MemoryPause=true, MemorySnapshot=true (including after restart).
	updated, err := svc.SaveService(ctx, created.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL: srvMem.URL, SandboxURL: srvMem.URL, Template: "ton618-agent",
			MemorySnapshots: "auto", Desktop: "auto",
		},
	})
	if err != nil {
		t.Fatalf("SaveService switch to auto: %v", err)
	}
	if updated.Capabilities == nil || !updated.Capabilities.MemoryPause || !updated.Capabilities.MemorySnapshot {
		t.Fatalf("switching memorySnapshots false->auto must restore memory snapshots: %+v", updated.Capabilities)
	}
	rowAfter, err := store.GetCloudService(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(rowAfter.Capabilities) != "{}" {
		t.Fatalf("changing service config must clear stale DB capabilities, got %s", string(rowAfter.Capabilities))
	}

	// Reload on a fresh Service instance (simulating server restart): MemoryPause must stay true.
	svc2 := makeSvc()
	if info := svc2.ProviderInfoFor(created.ID); info == nil || !info.MemoryPause || !info.MemorySnapshot {
		t.Fatalf("after restart with auto mode, memory snapshots must stay enabled: %+v", info)
	}

	// Now point the service to an FS-only endpoint in "auto" mode, persist capabilities, and verify
	// that updating only the API key (config unchanged) preserves DB capabilities, while changing
	// apiUrl clears them again.
	if _, err := svc2.SaveService(ctx, created.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL: srvFS.URL, SandboxURL: srvFS.URL, Template: "ton618-agent",
			MemorySnapshots: "auto", Desktop: "auto",
		},
	}); err != nil {
		t.Fatal(err)
	}
	svc2.HealthCheckAll(ctx)
	rowFS, _ := store.GetCloudService(ctx, created.ID)
	if len(rowFS.Capabilities) <= 2 {
		t.Fatalf("expected capabilities persisted after health check, got %s", string(rowFS.Capabilities))
	}
	// API key rotation with unchanged config keeps persisted capabilities.
	if _, err := svc2.SaveService(ctx, created.ID, protocol.CloudServiceInput{APIKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	rowRotated, _ := store.GetCloudService(ctx, created.ID)
	if string(rowRotated.Capabilities) == "{}" {
		t.Fatalf("API key rotation with unchanged config should preserve capabilities, got %s", string(rowRotated.Capabilities))
	}
	// Changing endpoint clears persisted capabilities.
	if _, err := svc2.SaveService(ctx, created.ID, protocol.CloudServiceInput{
		E2B: &protocol.CloudServiceE2BConfig{
			APIURL: srvMem.URL, SandboxURL: srvMem.URL, Template: "ton618-agent",
			MemorySnapshots: "auto", Desktop: "auto",
		},
	}); err != nil {
		t.Fatal(err)
	}
	rowMoved, _ := store.GetCloudService(ctx, created.ID)
	if string(rowMoved.Capabilities) != "{}" {
		t.Fatalf("changing apiUrl/sandboxUrl must clear stale capabilities, got %s", string(rowMoved.Capabilities))
	}
}
