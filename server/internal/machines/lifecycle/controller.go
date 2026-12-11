// Package lifecycle is the machine lifecycle controller: it creates machines, wakes them for
// turns (machines.Gate), holds keep-awake leases, puts idle machines to sleep, hibernates and
// reclaims them, meters awake time and reconciles provider state (docs/machines/PLAN.md,
// "Lifecycle").
//
// It lives below internal/machines rather than in it because it needs billing, telemetry and
// auth-shaped collaborators, and those packages import internal/machines (an import cycle).
// It never imports internal/db: *db.DB satisfies Store, checked in the api package tests.
package lifecycle

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Store is the persistence the controller uses (implemented by *db.DB, repo_machines.go).
// Machine lookups return an error matching machines.ErrMachineNotFound for unknown ids;
// RenewLease returns machines.ErrLeaseGone for released or expired leases; TransitionMachine
// returns machines.ErrStateConflict when the state version moved.
type Store interface {
	CreateMachine(ctx context.Context, m machines.Machine, tgt *protocol.ExecutionTarget) (machines.Machine, error)
	GetMachine(ctx context.Context, id string) (machines.Machine, error)
	GetMachineByTarget(ctx context.Context, targetID string) (machines.Machine, error)
	ListMachines(ctx context.Context, workspaceID, projectID string) ([]machines.Machine, error)
	TransitionMachine(ctx context.Context, id string, expectVersion int64, mutate func(*machines.Machine)) (machines.Machine, error)
	UpdateMachineFields(ctx context.Context, id string, p machines.MachinePatch) (machines.Machine, error)
	SoftDeleteMachine(ctx context.Context, id string) (machines.Machine, error)

	CreateInstance(ctx context.Context, inst machines.Instance) (machines.Instance, error)
	UpdateInstance(ctx context.Context, inst machines.Instance) (machines.Instance, error)
	ListInstances(ctx context.Context, machineID string, limit int) ([]machines.Instance, error)

	AcquireLease(ctx context.Context, l machines.Lease) (machines.Lease, error)
	RenewLease(ctx context.Context, id string, expiresAt, now time.Time) (machines.Lease, error)
	ReleaseLease(ctx context.Context, id string, now time.Time) error
	ReleaseMachineLeases(ctx context.Context, machineID string, kind machines.LeaseKind, now time.Time) (int64, error)
	ActiveLeases(ctx context.Context, machineID string, now time.Time) ([]machines.Lease, error)
	ActiveLeasesFor(ctx context.Context, machineIDs []string, now time.Time) (map[string][]machines.Lease, error)
	ExpireLeases(ctx context.Context, workspaceID string, now time.Time) ([]machines.Lease, error)

	ListThreadIDsForMachine(ctx context.Context, machineID string) ([]string, error)
	ListThreadIDsForMachines(ctx context.Context, machineIDs []string) (map[string][]string, error)
	RemoveMachineTarget(ctx context.Context, targetID, nodeID, reason string) (bool, error)
}

// NodeHub is the part of node.NodeHub the controller needs: is the machine's daemon connected,
// drop it when its generation is retired, and hear about daemons that drop on their own.
type NodeHub interface {
	GetNode(id string) (node.NodeRuntime, bool)
	Disconnect(id string)
	AddDisconnectListener(fn func(nodeID string))
}

// TokenIssuer mints and revokes daemon node tokens (auth.Service).
type TokenIssuer interface {
	IssueNodeToken(ctx context.Context, workspaceID, nodeID, kind, machineID string, generation int64, ttl time.Duration) (string, error)
	RevokeNodeTokens(ctx context.Context, nodeID string) error
}

// Deps are the controller's collaborators. Only Store is required; nil fields get no-op or
// in-memory defaults.
type Deps struct {
	Store         Store
	Registry      *machines.Registry
	Nodes         NodeHub
	Tokens        TokenIssuer
	Billing       billing.Service
	Telemetry     telemetry.Sink
	Checkpoints   machines.CheckpointService
	Env           machines.EnvironmentService
	KV            kv.Store
	Broadcast     func(protocol.WorkspaceEvent)
	LatestMetrics func(machineID string) *telemetry.MetricSample
	Policy        machines.Policy // zero value: PolicyFromConfig(Config.Machines)
	Config        config.Config
	Logger        *log.Logger
	Now           func() time.Time
}

var (
	// ErrInvalidInput means a create/update request named an unknown size or provider, or a
	// size the provider does not offer.
	ErrInvalidInput = errors.New("invalid machine request")
	// ErrMachineBusy means a turn holds the machine awake (manual sleep refused).
	ErrMachineBusy = errors.New("machine is running a turn")
	// ErrNotReady means the operation needs an awake machine.
	ErrNotReady = errors.New("machine is not awake")

	errLockedElsewhere = errors.New("another server is operating on this machine")
)

const (
	machineTokenTTL = 30 * 24 * time.Hour
	lockTTL         = 15 * time.Minute
	workspaceDir    = "/workspace"
	claudeConfigDir = "/workspace/.ton618/claude"
	// nodeGrace is how long a ready machine's daemon may stay disconnected before the
	// reconciler recovers it through the wake path.
	nodeGrace = 60 * time.Second
	// reconnectGrace is how long EnsureReady waits for a dropped daemon to come back on its
	// own before recreating the instance.
	reconnectGrace = 15 * time.Second
	// keepAliveEvery throttles provider KeepAlive calls (ManagedLifecycle providers).
	keepAliveEvery = 30 * time.Second
	// sleepBackoff delays the next idle-sleep attempt after a failed one.
	sleepBackoff = 5 * time.Minute
	// restartTokenAge: a stopped docker instance older than this is recreated instead of
	// restarted, so its baked-in node token (machineTokenTTL) never expires under it.
	restartTokenAge = 25 * 24 * time.Hour
	// metaRunningSize records the size the current instance was created with (a size change
	// applies on the next boot; metering bills the running size).
	metaRunningSize = "runningSize"
	// metaServerWS records the TON618_SERVER_WS URL baked into the current instance's
	// environment so a wake recreates the instance (keeping its volume) if the machine
	// listener URL changed.
	metaServerWS = "serverWS"
)

// Operation kinds (one in-process flight per machine at a time).
const (
	opWake       = "wake"
	opSleep      = "sleep"
	opHibernate  = "hibernate"
	opReclaim    = "reclaim"
	opDelete     = "delete"
	opCheckpoint = "checkpoint"
	opRestore    = "restore"
	opRecover    = "recover"
)

// Controller drives machine lifecycles. It implements machines.Gate.
type Controller struct {
	store         Store
	reg           *machines.Registry
	nodes         NodeHub
	tokens        TokenIssuer
	billing       billing.Service
	tel           telemetry.Sink
	cps           machines.CheckpointService
	env           machines.EnvironmentService
	kv            kv.Store
	broadcast     func(protocol.WorkspaceEvent)
	latestMetrics func(string) *telemetry.MetricSample
	policy        machines.Policy
	cfg           config.Config
	log           *log.Logger
	now           func() time.Time

	poll           time.Duration // node / state polling interval
	meterEvery     time.Duration
	reconnectGrace time.Duration

	meterMu      sync.Mutex // serializes billing windows (tick vs. sleep)
	mu           sync.Mutex
	flights      map[string]*flight
	disconnected map[string]time.Time // ready machine id → when its node was first seen gone
	sleepFailed  map[string]time.Time
	retried      map[string]int64     // machine id → state version the reconciler retried
	keepAliveAt  map[string]time.Time // machine id → last provider KeepAlive
	metered      map[string]time.Time // machine id → end of the last metered window

	ckptMu     sync.Mutex             // guards ckptTimers (checkpoints.go)
	ckptTimers map[string]*time.Timer // machine id → debounced post-turn checkpoint

	// Crash recovery (recovery.go).
	recoveries         map[string][]time.Time // machine id → automatic recoveries in the crash-loop window
	crashResetBy       map[string]string      // machine id → turn that last reset its crash-loop counter
	handlingDisconnect map[string]bool        // machine id → a disconnect is being handled
	recoverBackoff     []time.Duration

	runCtx  context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool
}

// NewController builds a controller. Call Start to run the reconciler and metering loops.
func NewController(d Deps) *Controller {
	c := &Controller{
		store: d.Store, reg: d.Registry, nodes: d.Nodes, tokens: d.Tokens, billing: d.Billing,
		tel: d.Telemetry, cps: d.Checkpoints, env: d.Env, kv: d.KV, broadcast: d.Broadcast,
		latestMetrics: d.LatestMetrics, policy: d.Policy, cfg: d.Config, log: d.Logger, now: d.Now,
		poll: 250 * time.Millisecond, meterEvery: time.Minute, reconnectGrace: reconnectGrace,
		flights: map[string]*flight{}, disconnected: map[string]time.Time{}, sleepFailed: map[string]time.Time{},
		retried: map[string]int64{}, keepAliveAt: map[string]time.Time{}, metered: map[string]time.Time{},
		recoveries: map[string][]time.Time{}, crashResetBy: map[string]string{}, handlingDisconnect: map[string]bool{},
		recoverBackoff: defaultRecoverBackoff,
	}
	if c.reg == nil {
		c.reg = machines.NewRegistry()
	}
	if c.nodes == nil {
		c.nodes = noNodes{}
	}
	if c.tokens == nil {
		c.tokens = noTokens{}
	}
	if c.billing == nil {
		c.billing = billing.NoopService{}
	}
	if c.tel == nil {
		c.tel = telemetry.NoopSink{}
	}
	if c.cps == nil {
		c.cps = machines.NoopCheckpoints{}
	}
	if c.env == nil {
		c.env = machines.BaseImageEnvironment{Image: d.Config.Machines.Image}
	}
	if c.kv == nil {
		c.kv = kv.NewMemory()
	}
	if c.broadcast == nil {
		c.broadcast = func(protocol.WorkspaceEvent) {}
	}
	if c.policy.IdleSleepAfter <= 0 {
		c.policy = machines.PolicyFromConfig(d.Config.Machines)
	}
	if c.policy.DisconnectGrace > 0 {
		c.reconnectGrace = c.policy.DisconnectGrace
	}
	if c.log == nil {
		c.log = log.Default()
	}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	c.runCtx, c.cancel = context.WithCancel(context.Background())
	return c
}

// Start runs the reconciler (now and every Policy.ReconcileInterval) and the minute metering
// tick until Stop, and recovers machines whose daemon drops (recovery.go).
func (c *Controller) Start(ctx context.Context) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()
	c.watchDisconnects()
	c.loop(c.policy.ReconcileInterval, true, c.reconcile)
	c.loop(c.meterEvery, false, c.meterTick)
	c.loop(checkpointRetentionEvery, false, c.checkpointRetention)
}

func (c *Controller) loop(every time.Duration, now bool, fn func(context.Context)) {
	if every <= 0 {
		every = 30 * time.Second
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		if now {
			fn(c.runCtx)
		}
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-c.runCtx.Done():
				return
			case <-t.C:
				fn(c.runCtx)
			}
		}
	}()
}

// Stop cancels the loops and in-flight operations and waits for them (bounded by ctx).
func (c *Controller) Stop(ctx context.Context) {
	c.cancel()
	c.stopCheckpointTimers()
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// --- single flight ---

// flight is one lifecycle operation on a machine. Concurrent EnsureReady callers join the
// running wake and see its progress.
type flight struct {
	kind   string
	done   chan struct{}
	err    error
	cancel context.CancelFunc
	// graceSpent: the daemon already had its reconnect grace before this recovery started, so
	// a still-running instance is restarted without waiting again.
	graceSpent bool

	mu   sync.Mutex
	subs map[int]machines.ProgressFunc
	next int
	hist [][2]string // stages so far, replayed to callers that join late
}

func (f *flight) progress(stage, msg string) {
	f.mu.Lock()
	if len(f.hist) < 64 {
		f.hist = append(f.hist, [2]string{stage, msg})
	}
	subs := make([]machines.ProgressFunc, 0, len(f.subs))
	for _, s := range f.subs {
		subs = append(subs, s)
	}
	f.mu.Unlock()
	for _, s := range subs {
		s(stage, msg)
	}
}

// subscribe replays the stages so far to p and forwards later ones until the returned
// function is called.
func (f *flight) subscribe(p machines.ProgressFunc) func() {
	if p == nil {
		return func() {}
	}
	f.mu.Lock()
	id := f.next
	f.next++
	f.subs[id] = p
	hist := append([][2]string(nil), f.hist...)
	f.mu.Unlock()
	for _, h := range hist {
		p(h[0], h[1])
	}
	return func() {
		f.mu.Lock()
		delete(f.subs, id)
		f.mu.Unlock()
	}
}

func (f *flight) wait(ctx context.Context) error {
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// startFlight runs op for machine id unless an operation is already in flight, in which case
// that one is returned (started=false). op runs detached from the caller's cancellation but
// keeps its values (trace context), under the machine's KV lock.
func (c *Controller) startFlight(parent context.Context, id, kind string, op func(ctx context.Context, f *flight) error) (f *flight, started bool) {
	c.mu.Lock()
	if cur := c.flights[id]; cur != nil {
		c.mu.Unlock()
		return cur, false
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*c.policy.BootTimeout+5*time.Minute)
	stop := context.AfterFunc(c.runCtx, cancel)
	f = &flight{kind: kind, done: make(chan struct{}), cancel: cancel, subs: map[int]machines.ProgressFunc{}}
	c.flights[id] = f
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		defer func() {
			stop()
			cancel()
			c.mu.Lock()
			delete(c.flights, id)
			c.mu.Unlock()
			close(f.done)
		}()
		unlock, err := c.lockMachine(ctx, id)
		if err != nil {
			f.err = err
			return
		}
		defer unlock()
		f.err = op(ctx, f)
	}()
	return f, true
}

// currentFlight returns the operation in flight on the machine in this process, if any.
func (c *Controller) currentFlight(id string) *flight {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flights[id]
}

// busy reports whether an operation on the machine is in flight in this process.
func (c *Controller) busy(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.flights[id] != nil
}

// runExclusive runs op as a flight of kind and waits for it. A different operation already
// in flight is waited out first; another server holding the lock is retried until ctx ends.
func (c *Controller) runExclusive(ctx context.Context, id, kind string, op func(ctx context.Context, f *flight) error) error {
	for {
		f, started := c.startFlight(ctx, id, kind, op)
		err := f.wait(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !started {
			continue
		}
		if errors.Is(err, errLockedElsewhere) {
			if serr := sleepCtx(ctx, c.poll); serr != nil {
				return serr
			}
			continue
		}
		return err
	}
}

// lockMachine takes the cross-server lock "machine:<id>" and keeps extending it. When the KV
// store fails (not merely held) the in-process flight map alone serializes operations.
func (c *Controller) lockMachine(ctx context.Context, id string) (func(), error) {
	key := "machine:" + id
	token, err := c.kv.TryLock(ctx, key, lockTTL)
	if errors.Is(err, kv.ErrLockHeld) {
		return nil, errLockedElsewhere
	}
	if err != nil {
		c.log.Printf("machines: lock %s: %v (continuing with the in-process lock)", key, err)
		return func() {}, nil
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(lockTTL / 3)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := c.kv.Extend(context.Background(), key, token, lockTTL); err != nil {
					c.log.Printf("machines: extend lock %s: %v", key, err)
				}
			}
		}
	}()
	return func() {
		close(stop)
		wg.Wait()
		_ = c.kv.Unlock(context.Background(), key, token)
	}, nil
}

// --- shared helpers ---

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Controller) get(ctx context.Context, id string) (machines.Machine, error) {
	return c.store.GetMachine(ctx, id)
}

// transition CAS-writes mutate on m and broadcasts the result.
func (c *Controller) transition(ctx context.Context, m machines.Machine, mutate func(*machines.Machine)) (machines.Machine, error) {
	out, err := c.store.TransitionMachine(ctx, m.ID, m.StateVersion, func(x *machines.Machine) {
		mutate(x)
		x.UpdatedAt = c.now()
	})
	if err != nil {
		return out, err
	}
	c.publish(ctx, out.ID)
	return out, nil
}

// publish broadcasts machine.updated with the machine's (list-shaped) detail.
func (c *Controller) publish(ctx context.Context, id string) {
	d, err := c.Detail(context.WithoutCancel(ctx), id, false)
	if err != nil {
		return
	}
	c.broadcast(protocol.WorkspaceEvent{
		Type: "machine.updated", MachineID: id, Machine: d, TS: c.now().UTC().Format(time.RFC3339Nano),
	})
}

func (c *Controller) event(typ string, m machines.Machine, severity string, data map[string]any) {
	if severity == "" {
		severity = "info"
	}
	c.tel.Event(telemetry.Event{
		ID: uuid.NewString(), Type: typ, Source: "controller", Time: c.now().UTC(),
		WorkspaceID: m.WorkspaceID, MachineID: m.ID, Severity: severity, Data: data,
	})
}

func (c *Controller) connected(m machines.Machine) bool {
	_, ok := c.nodes.GetNode(machines.NodeIDFor(m.ID))
	return ok
}

// waitNode waits until the machine's daemon is connected.
func (c *Controller) waitNode(ctx context.Context, m machines.Machine, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		if c.connected(m) {
			return nil
		}
		if err := sleepCtx(ctx, c.poll); err != nil {
			return errors.New("the machine's daemon did not connect within " + timeout.String())
		}
	}
}

// currentInstance returns the machine's highest-generation instance.
func (c *Controller) currentInstance(ctx context.Context, id string) (machines.Instance, bool) {
	list, err := c.store.ListInstances(ctx, id, 1)
	if err != nil || len(list) == 0 {
		return machines.Instance{}, false
	}
	return list[0], true
}

func instanceGone(inst machines.Instance) bool {
	return inst.State == machines.InstanceDestroyed || inst.State == machines.InstanceMissing
}

func (c *Controller) defaultProvider() machines.ProviderID {
	if id := strings.TrimSpace(c.cfg.Machines.DefaultProvider); id != "" {
		return machines.ProviderID(id)
	}
	if list := c.reg.List(); len(list) > 0 {
		return list[0].ID()
	}
	return machines.ProviderDocker
}

// poolNode returns the pool node an instance lives on (from its ref when the provider can
// parse it).
func poolNode(p machines.Provider, ref, fallback string) string {
	if ri, ok := p.(machines.RefInspector); ok {
		if _, _, pool, ok := ri.MachineRef(ref); ok && pool != "" {
			return pool
		}
	}
	return fallback
}

func timePtr(t time.Time) *time.Time { return &t }

type noNodes struct{}

func (noNodes) GetNode(string) (node.NodeRuntime, bool) { return nil, false }
func (noNodes) Disconnect(string)                       {}
func (noNodes) AddDisconnectListener(func(string))      {}

type noTokens struct{}

func (noTokens) IssueNodeToken(context.Context, string, string, string, string, int64, time.Duration) (string, error) {
	return "", nil
}
func (noTokens) RevokeNodeTokens(context.Context, string) error { return nil }
