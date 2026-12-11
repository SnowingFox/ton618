package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Lease telemetry events (the admin lifecycle view aggregates "lease.*").
const (
	evLeaseAcquired = "lease.acquired"
	evLeaseReleased = "lease.released"
	evLeaseExpired  = "lease.expired"
)

// runLease is the agent_run lease a turn holds (machines.TurnLease). A heartbeat renews it
// every RunLeaseHeartbeat for RunLeaseTTL, up to RunLeaseMax after it was taken.
type runLease struct {
	c         *Controller
	machineID string
	holder    string
	maxUntil  time.Time

	mu    sync.Mutex
	lease machines.Lease
	gen   int64

	stop chan struct{}
	done chan struct{}
	once sync.Once
}

var _ machines.TurnLease = (*runLease)(nil)

func (l *runLease) MachineID() string { return l.machineID }

func (l *runLease) Generation() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.gen
}

// LeaseID returns the current lease row id (it changes when an expired lease is re-taken).
func (l *runLease) LeaseID() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lease.ID
}

// Release stops the heartbeat, releases the lease and restarts the idle countdown.
func (l *runLease) Release(ctx context.Context) {
	l.once.Do(func() {
		close(l.stop)
		<-l.done
		ctx = context.WithoutCancel(ctx)
		now := l.c.now()
		l.mu.Lock()
		id := l.lease.ID
		l.mu.Unlock()
		if err := l.c.store.ReleaseLease(ctx, id, now); err != nil {
			l.c.log.Printf("machines: release lease %s: %v", id, err)
		}
		if _, err := l.c.store.UpdateMachineFields(ctx, l.machineID, machines.MachinePatch{LastActiveAt: &now}); err != nil && !isNotFound(err) {
			l.c.log.Printf("machines: touch %s: %v", l.machineID, err)
		}
		if m, err := l.c.get(ctx, l.machineID); err == nil {
			l.c.event(evLeaseReleased, m, "", map[string]any{"kind": string(machines.LeaseAgentRun), "leaseId": id, "holder": l.holder})
		}
		l.c.publish(ctx, l.machineID)
	})
}

func (l *runLease) setGeneration(gen int64) {
	l.mu.Lock()
	l.gen = gen
	l.mu.Unlock()
}

func (l *runLease) heartbeat() {
	defer close(l.done)
	every := l.c.policy.RunLeaseHeartbeat
	if every <= 0 {
		every = 30 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-l.c.runCtx.Done():
			return
		case <-t.C:
		}
		now := l.c.now()
		if !now.Before(l.maxUntil) {
			return
		}
		l.renew(now)
	}
}

func (l *runLease) renew(now time.Time) {
	ctx, cancel := context.WithTimeout(l.c.runCtx, 15*time.Second)
	defer cancel()
	l.mu.Lock()
	cur := l.lease
	l.mu.Unlock()
	next, err := l.c.store.RenewLease(ctx, cur.ID, now.Add(l.c.policy.RunLeaseTTL), now)
	if errors.Is(err, machines.ErrLeaseGone) {
		// Re-acquire only if the machine is still active on the same generation (never
		// revive a lease on a sleeping, stopped, deleted, or replaced machine).
		m, gerr := l.c.get(ctx, l.machineID)
		if gerr != nil || m.State.Asleep() || m.State == machines.StateDeleting || m.State == machines.StateDeleted ||
			(cur.Generation > 0 && m.Generation > cur.Generation) {
			return
		}
		next, err = l.c.store.AcquireLease(ctx, machines.Lease{
			ID: uuid.NewString(), MachineID: l.machineID, Kind: machines.LeaseAgentRun, Holder: l.holder,
			Generation: m.Generation, ExpiresAt: now.Add(l.c.policy.RunLeaseTTL), MaxUntil: timePtr(l.maxUntil),
		})
	}
	if err != nil {
		l.c.log.Printf("machines: renew run lease on %s: %v", l.machineID, err)
		return
	}
	l.mu.Lock()
	l.lease = next
	l.mu.Unlock()
	if m, err := l.c.get(ctx, l.machineID); err == nil {
		l.c.keepAlive(ctx, m, next.ExpiresAt)
	}
}

// AcquireRunLease takes an agent_run lease on a machine for holder (a turn) and heartbeats it
// until Release. It does not wake the machine (Gate.EnsureReady does).
func (c *Controller) AcquireRunLease(ctx context.Context, machineID, holder string) (machines.TurnLease, error) {
	m, err := c.get(ctx, machineID)
	if err != nil {
		return nil, err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return nil, machines.ErrDeleted
	}
	now := c.now()
	maxUntil := now.Add(c.policy.RunLeaseMax)
	lease, err := c.store.AcquireLease(ctx, machines.Lease{
		ID: uuid.NewString(), MachineID: machineID, Kind: machines.LeaseAgentRun, Holder: holder,
		Generation: m.Generation, ExpiresAt: now.Add(c.policy.RunLeaseTTL), MaxUntil: &maxUntil, CreatedAt: now,
	})
	if err != nil {
		return nil, fmt.Errorf("acquire run lease: %w", err)
	}
	l := &runLease{
		c: c, machineID: machineID, holder: holder, maxUntil: maxUntil, lease: lease, gen: m.Generation,
		stop: make(chan struct{}), done: make(chan struct{}),
	}
	go l.heartbeat()
	c.event(evLeaseAcquired, m, "", map[string]any{"kind": string(machines.LeaseAgentRun), "leaseId": lease.ID, "holder": holder})
	c.keepAlive(ctx, m, lease.ExpiresAt)
	c.publish(ctx, machineID)
	return l, nil
}

// KeepAwake holds a machine awake for hours (1..4; 0 = Policy.ManualKeepAwake), replacing an
// earlier keep-awake, and wakes it when it is asleep.
func (c *Controller) KeepAwake(ctx context.Context, id string, hours int) (MachineDetail, error) {
	d := c.policy.ManualKeepAwake
	if hours != 0 {
		if hours < 1 || hours > 4 {
			return MachineDetail{}, fmt.Errorf("%w: keep-awake hours must be 1..4", ErrInvalidInput)
		}
		d = time.Duration(hours) * time.Hour
	}
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return MachineDetail{}, machines.ErrDeleted
	}
	if !m.State.Awake() {
		if err := c.admit(ctx, m); err != nil {
			return MachineDetail{}, err
		}
	}
	c.resetCrashLoop(id, "") // keeping it awake is user intent: clear the crash-loop breaker
	now := c.now()
	until := now.Add(d)
	if _, err := c.store.ReleaseMachineLeases(ctx, id, machines.LeaseManual, now); err != nil {
		return MachineDetail{}, err
	}
	lease, err := c.store.AcquireLease(ctx, machines.Lease{
		ID: uuid.NewString(), MachineID: id, Kind: machines.LeaseManual, Holder: "manual",
		Generation: m.Generation, ExpiresAt: until, MaxUntil: &until, CreatedAt: now,
	})
	if err != nil {
		return MachineDetail{}, err
	}
	if _, err := c.store.UpdateMachineFields(ctx, id, machines.MachinePatch{KeepAwakeUntil: &until, LastActiveAt: &now}); err != nil {
		return MachineDetail{}, err
	}
	c.event(evLeaseAcquired, m, "", map[string]any{"kind": string(machines.LeaseManual), "leaseId": lease.ID, "until": until})
	if !(m.State == machines.StateReady && c.connected(m)) && !m.State.Awake() {
		c.wakeAsync(ctx, id)
	}
	c.keepAlive(ctx, m, until)
	c.publish(ctx, id)
	return c.Detail(ctx, id, false)
}

// CancelKeepAwake releases the manual keep-awake; the idle countdown starts now.
func (c *Controller) CancelKeepAwake(ctx context.Context, id string) (MachineDetail, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	now := c.now()
	n, err := c.store.ReleaseMachineLeases(ctx, id, machines.LeaseManual, now)
	if err != nil {
		return MachineDetail{}, err
	}
	if _, err := c.store.UpdateMachineFields(ctx, id, machines.MachinePatch{ClearKeepAwake: true, LastActiveAt: &now}); err != nil {
		return MachineDetail{}, err
	}
	if n > 0 {
		c.event(evLeaseReleased, m, "", map[string]any{"kind": string(machines.LeaseManual)})
	}
	c.publish(ctx, id)
	return c.Detail(ctx, id, false)
}

// holdLease takes an internal lease (checkpoint, boot, prebuild) for at most ttl and returns
// its release.
func (c *Controller) holdLease(ctx context.Context, m machines.Machine, kind machines.LeaseKind, holder string, ttl time.Duration) func() {
	now := c.now()
	until := now.Add(ttl)
	l, err := c.store.AcquireLease(ctx, machines.Lease{
		ID: uuid.NewString(), MachineID: m.ID, Kind: kind, Holder: holder, Generation: m.Generation,
		ExpiresAt: until, MaxUntil: &until, CreatedAt: now,
	})
	if err != nil {
		c.log.Printf("machines: %s lease on %s: %v", kind, m.ID, err)
		return func() {}
	}
	c.keepAlive(ctx, m, until)
	return func() {
		if err := c.store.ReleaseLease(context.WithoutCancel(ctx), l.ID, c.now()); err != nil {
			c.log.Printf("machines: release %s lease on %s: %v", kind, m.ID, err)
		}
	}
}

// keepAlive tells ManagedLifecycle providers (Cloudflare) that the instance is wanted until
// `until`, at most every keepAliveEvery per machine.
func (c *Controller) keepAlive(ctx context.Context, m machines.Machine, until time.Time) {
	prov, err := c.reg.Get(m.Provider)
	if err != nil || !prov.Capabilities().ManagedLifecycle || !m.State.Awake() {
		return
	}
	now := c.now()
	c.mu.Lock()
	if last, ok := c.keepAliveAt[m.ID]; ok && now.Sub(last) < keepAliveEvery {
		c.mu.Unlock()
		return
	}
	c.keepAliveAt[m.ID] = now
	c.mu.Unlock()
	inst, ok := c.currentInstance(ctx, m.ID)
	if !ok || instanceGone(inst) {
		return
	}
	if err := prov.KeepAlive(ctx, inst, until); err != nil {
		c.log.Printf("machines: keepalive %s: %v", m.ID, err)
	}
}

// expireLeases closes leases whose holders stopped renewing them.
func (c *Controller) expireLeases(ctx context.Context) {
	expired, err := c.store.ExpireLeases(ctx, "", c.now())
	if err != nil {
		c.log.Printf("machines: expire leases: %v", err)
		return
	}
	for _, l := range expired {
		c.tel.Event(telemetry.Event{
			ID: uuid.NewString(), Type: evLeaseExpired, Source: "controller", Time: c.now().UTC(), MachineID: l.MachineID,
			Severity: "info", Data: map[string]any{"kind": string(l.Kind), "leaseId": l.ID, "holder": l.Holder},
		})
	}
}
