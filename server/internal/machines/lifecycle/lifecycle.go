package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Event types the controller emits besides the ones in telemetry/events.go.
const (
	evMachineReady      = "machine.ready"
	evMachineHibernated = "machine.hibernated"
	evMachineReclaimed  = "machine.reclaimed"
	evMachineDeleted    = "machine.deleted"
	evAdmissionDenied   = "billing.admission_denied"
)

const defaultWorkspaceID = "default"

// CreateInput creates a machine (a thread's sandbox: handleCreateThread / runOn cloud).
type CreateInput struct {
	WorkspaceID   string
	OwnerUserID   string
	Name          string
	ProjectID     string
	EnvironmentID string
	Size          string
	Provider      string
	// ThreadID binds the sandbox to the one thread it runs (per-thread sandboxes).
	ThreadID string
	Start    bool
}

// Create validates the size and provider, inserts the machine with its daemon node and
// `local` execution target, and (Start) provisions it in the background. A machine created
// without Start sleeps until its first wake.
func (c *Controller) Create(ctx context.Context, in CreateInput) (MachineDetail, error) {
	ws := strings.TrimSpace(in.WorkspaceID)
	if ws == "" {
		ws = defaultWorkspaceID
	}
	provID := machines.ProviderID(strings.TrimSpace(in.Provider))
	if provID == "" {
		provID = c.defaultProvider()
	}
	prov, err := c.reg.Get(provID)
	if err != nil {
		return MachineDetail{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	sizeID := strings.TrimSpace(in.Size)
	if sizeID == "" {
		sizeID = DefaultSizeFor(prov.Capabilities())
	}
	size, ok := machines.SizeByID(sizeID)
	if !ok {
		return MachineDetail{}, fmt.Errorf("%w: unknown machine size %q", ErrInvalidInput, sizeID)
	}
	if !prov.Capabilities().Fits(size) {
		return MachineDetail{}, fmt.Errorf("%w: the %s provider does not offer the %s size", ErrInvalidInput, provID, size.Label)
	}
	if in.Start {
		if err := c.admit(ctx, machines.Machine{WorkspaceID: ws, Size: size.ID}); err != nil {
			return MachineDetail{}, err
		}
	}

	id := uuid.NewString()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Machine " + id[:8]
	}
	now := c.now()
	tgt := &protocol.ExecutionTarget{
		ID: uuid.NewString(), WorkspaceID: ws, NodeID: machines.NodeIDFor(id), Name: name,
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOffline, DefaultCwd: workspaceDir,
		Env: map[string]string{"TON618_API_URL": c.cfg.MachineBaseURL(), "TON618_MACHINE_ID": id},
	}
	m := machines.Machine{
		ID: id, WorkspaceID: ws, OwnerUserID: in.OwnerUserID, ProjectID: strings.TrimSpace(in.ProjectID),
		ThreadID:      strings.TrimSpace(in.ThreadID),
		EnvironmentID: strings.TrimSpace(in.EnvironmentID), NodeID: machines.NodeIDFor(id), Name: name,
		Provider: provID, Size: size.ID, State: machines.StateProvisioning, DesiredState: machines.StateReady,
		LastActiveAt: now, CreatedAt: now, UpdatedAt: now,
	}
	if !in.Start {
		m.State, m.DesiredState = machines.StateSleeping, machines.StateSleeping
	}
	if _, err := c.store.CreateMachine(ctx, m, tgt); err != nil {
		return MachineDetail{}, err
	}
	c.publish(ctx, id)
	if in.Start {
		c.wakeAsync(ctx, id)
	}
	return c.Detail(ctx, id, false)
}

// DefaultSizeFor returns machines.DefaultSize (Large) when the provider offers it, else the
// largest size up to it that the provider fits (Cloudflare tops out at Medium).
func DefaultSizeFor(caps machines.Capabilities) string {
	best := ""
	for _, s := range machines.Sizes {
		if caps.Fits(s) {
			best = s.ID
		}
		if s.ID == machines.DefaultSize {
			break
		}
	}
	if best == "" {
		return machines.DefaultSize
	}
	return best
}

// Update renames a machine or changes its size (applied on its next boot).
func (c *Controller) Update(ctx context.Context, id string, name, size *string) (MachineDetail, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return MachineDetail{}, machines.ErrDeleted
	}
	var p machines.MachinePatch
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return MachineDetail{}, fmt.Errorf("%w: name must not be empty", ErrInvalidInput)
		}
		p.Name = &n
	}
	if size != nil {
		s, ok := machines.SizeByID(strings.TrimSpace(*size))
		if !ok {
			return MachineDetail{}, fmt.Errorf("%w: unknown machine size %q", ErrInvalidInput, *size)
		}
		if prov, err := c.reg.Get(m.Provider); err == nil && !prov.Capabilities().Fits(s) {
			return MachineDetail{}, fmt.Errorf("%w: the %s provider does not offer the %s size", ErrInvalidInput, m.Provider, s.Label)
		}
		p.Size = &s.ID
	}
	if _, err := c.store.UpdateMachineFields(ctx, id, p); err != nil {
		return MachineDetail{}, err
	}
	c.publish(ctx, id)
	return c.Detail(ctx, id, false)
}

// Wake starts waking a machine in the background (after a synchronous admission check) and
// returns its detail; follow it through machine.updated.
func (c *Controller) Wake(ctx context.Context, id string) (MachineDetail, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return MachineDetail{}, machines.ErrDeleted
	}
	c.resetCrashLoop(id, "") // a manual wake clears the crash-loop breaker
	if !(m.State == machines.StateReady && c.connected(m)) {
		if !m.State.Awake() {
			if err := c.admit(ctx, m); err != nil {
				return MachineDetail{}, err
			}
		}
		c.wakeAsync(ctx, id)
	}
	return c.Detail(ctx, id, false)
}

// Sleep checkpoints and stops a ready machine in the background. A machine running a turn
// (agent_run, checkpoint or boot lease) refuses with ErrMachineBusy; keep-awake is cancelled.
func (c *Controller) Sleep(ctx context.Context, id, reason string) (MachineDetail, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return MachineDetail{}, err
	}
	switch {
	case m.State == machines.StateDeleted || m.State == machines.StateDeleting:
		return MachineDetail{}, machines.ErrDeleted
	case m.State.Asleep():
		return c.Detail(ctx, id, false)
	case m.State != machines.StateReady:
		return MachineDetail{}, fmt.Errorf("%w: machine is %s", ErrNotReady, m.State)
	}
	if err := c.checkNotBusy(ctx, id); err != nil {
		return MachineDetail{}, err
	}
	if reason == "" {
		reason = "manual"
	}
	f, started := c.startFlight(ctx, id, opSleep, func(ctx context.Context, f *flight) error {
		return c.sleepOp(ctx, id, reason, false)
	})
	if !started && f.kind != opSleep {
		return MachineDetail{}, ErrMachineBusy
	}
	return c.Detail(ctx, id, false)
}

func (c *Controller) checkNotBusy(ctx context.Context, id string) error {
	leases, err := c.store.ActiveLeases(ctx, id, c.now())
	if err != nil {
		return err
	}
	for _, l := range leases {
		switch l.Kind {
		case machines.LeaseAgentRun, machines.LeaseCheckpoint, machines.LeaseBoot, machines.LeasePrebuild:
			return ErrMachineBusy
		}
	}
	return nil
}

// Delete destroys a machine's instances and volume, revokes its node tokens and soft-deletes
// it. An in-flight wake or sleep is cancelled first.
func (c *Controller) Delete(ctx context.Context, id string) error {
	m, err := c.get(ctx, id)
	if err != nil {
		return err
	}
	if m.State == machines.StateDeleted {
		return nil
	}
	c.mu.Lock()
	if f := c.flights[id]; f != nil && f.kind != opDelete {
		f.cancel()
	}
	c.mu.Unlock()
	return c.runExclusive(ctx, id, opDelete, func(ctx context.Context, f *flight) error {
		return c.deleteOp(ctx, id)
	})
}

// Checkpoint captures a portable checkpoint of a ready machine.
func (c *Controller) Checkpoint(ctx context.Context, id string) (machines.Checkpoint, error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return machines.Checkpoint{}, err
	}
	if m.State != machines.StateReady || !c.connected(m) {
		return machines.Checkpoint{}, fmt.Errorf("%w: wake the machine to checkpoint it", ErrNotReady)
	}
	release := c.holdLease(ctx, m, machines.LeaseCheckpoint, "manual", 30*time.Minute)
	defer release()
	cp, err := c.cps.Capture(ctx, m, "manual")
	if err != nil {
		return machines.Checkpoint{}, err
	}
	c.recordCheckpoint(ctx, id, cp)
	return cp, nil
}

// Restore restores one of the machine's checkpoints into it, waking it first when needed.
func (c *Controller) Restore(ctx context.Context, id, checkpointID string) error {
	cp, err := c.cps.Get(ctx, checkpointID)
	if err != nil {
		return err
	}
	if cp.MachineID != id {
		return fmt.Errorf("%w: checkpoint %s belongs to another machine", machines.ErrCheckpointNotFound, checkpointID)
	}
	m, err := c.get(ctx, id)
	if err != nil {
		return err
	}
	if m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return machines.ErrDeleted
	}
	if !(m.State == machines.StateReady && c.connected(m)) {
		if !m.State.Awake() {
			if err := c.admit(ctx, m); err != nil {
				return err
			}
		}
		if err := c.runExclusive(ctx, id, opWake, c.wakeFn(id)); err != nil {
			return err
		}
		if m, err = c.get(ctx, id); err != nil {
			return err
		}
	}
	release := c.holdLease(ctx, m, machines.LeaseCheckpoint, "restore", 30*time.Minute)
	defer release()
	return c.cps.Restore(ctx, m, cp)
}

func (c *Controller) recordCheckpoint(ctx context.Context, id string, cp machines.Checkpoint) {
	if cp.ID == "" {
		return
	}
	cpID := cp.ID
	if _, err := c.store.UpdateMachineFields(ctx, id, machines.MachinePatch{LastCheckpointID: &cpID}); err != nil {
		c.log.Printf("machines: record checkpoint %s on %s: %v", cpID, id, err)
	}
}

// --- admission ---

type admissionError struct {
	base error
	msg  string
	code string
}

func (e *admissionError) Error() string { return e.msg }
func (e *admissionError) Unwrap() error { return e.base }

// admit asks billing whether m may be awake: out_of_credits/no_plan → ErrOutOfCredits,
// plan_size_locked/memory_cap/unknown_size → ErrCapacity.
func (c *Controller) admit(ctx context.Context, m machines.Machine) error {
	ws := m.WorkspaceID
	if ws == "" {
		ws = defaultWorkspaceID
	}
	a := c.billing.AdmitMachine(ctx, ws, m.Size, -1)
	if a.Allowed {
		return nil
	}
	var base error
	switch a.Code {
	case "out_of_credits", "no_plan":
		base = machines.ErrOutOfCredits
	case "plan_size_locked", "memory_cap", "unknown_size":
		base = machines.ErrCapacity
	default:
		base = errors.New("billing refused the machine")
	}
	msg := strings.TrimSpace(a.Message)
	if msg == "" {
		msg = base.Error()
	}
	if m.ID != "" {
		c.event(evAdmissionDenied, m, "warn", map[string]any{"code": a.Code, "message": msg, "size": m.Size})
	}
	return &admissionError{base: base, msg: msg, code: a.Code}
}

// --- wake ---

func (c *Controller) wakeFn(id string) func(context.Context, *flight) error {
	return func(ctx context.Context, f *flight) error { return c.wakeOp(ctx, f, id) }
}

// wakeAsync starts a wake in the background. When another operation (a sleep) is in flight,
// a waiter starts the wake once it finishes.
func (c *Controller) wakeAsync(ctx context.Context, id string) {
	f, started := c.startFlight(ctx, id, opWake, c.wakeFn(id))
	if started || f.kind == opWake || f.kind == opRecover || c.runCtx.Err() != nil {
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.policy.BootTimeout)
		defer cancel()
		defer context.AfterFunc(c.runCtx, cancel)()
		_ = c.runExclusive(wctx, id, opWake, c.wakeFn(id))
	}()
}

// errRecreate asks wakeOp to create a new generation (the instance vanished).
var errRecreate = errors.New("instance must be recreated")

// wakeOp brings a machine to ready: admission, scheduling, then either restarting its
// stopped instance (StopStart providers) or creating a new generation (from the kept volume
// or native snapshot, else from the boot plan plus the latest portable checkpoint), waiting
// for the daemon, restoring and running the boot hooks.
func (c *Controller) wakeOp(ctx context.Context, f *flight, id string) (err error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case m.State == machines.StateDeleted || m.State == machines.StateDeleting:
		return machines.ErrDeleted
	case m.State == machines.StateReady && c.connected(m):
		return nil
	}
	spanName := "machine.wake"
	if m.Generation == 0 {
		spanName = "machine.create"
	}
	ctx, end := telemetry.StartSpan(ctx, spanName)
	start := c.now()
	from := m.State
	touched := false // provider or state changed: failures move the machine to error
	defer func() {
		end(err, map[string]any{"machineId": id, "workspaceId": m.WorkspaceID, "from": string(from)})
		if err != nil {
			f.progress("failed", err.Error())
			if touched || !from.Asleep() {
				c.fail(context.WithoutCancel(ctx), id, err)
			}
		}
	}()

	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return fmt.Errorf("%w: %v", machines.ErrCapacity, err)
	}
	caps := prov.Capabilities()
	if !m.State.Awake() {
		f.progress("admission", "Checking credits…")
		if err := c.admit(ctx, m); err != nil {
			return err
		}
	}
	f.progress("scheduling", "Finding capacity…")
	if err := prov.Available(ctx); err != nil {
		return fmt.Errorf("%w: %s: %v", machines.ErrCapacity, prov.ID(), err)
	}
	size, ok := machines.SizeByID(m.Size)
	if !ok || !caps.Fits(size) {
		return fmt.Errorf("%w: the %s provider does not offer the %s size", machines.ErrCapacity, prov.ID(), m.Size)
	}
	plan, perr := c.env.ResolveBoot(ctx, m)
	if perr != nil {
		c.log.Printf("machines: resolve boot plan for %s: %v (using the base image)", id, perr)
		plan = machines.BootPlan{Image: c.cfg.Machines.Image}
	}
	if plan.Image == "" {
		plan.Image = strings.TrimSpace(m.Image)
	}
	if plan.Image == "" {
		plan.Image = c.cfg.Machines.Image
	}

	cur, hasInst := c.currentInstance(ctx, id)
	var st machines.InstanceStatus
	if hasInst && !instanceGone(cur) {
		if s, ierr := prov.Inspect(ctx, cur); ierr == nil {
			st = s
		} else {
			st.State = cur.State
		}
	}
	wsMatch := m.Metadata[metaServerWS] == c.cfg.MachineWSURL()
	reusable := caps.StopStart && hasInst && !instanceGone(cur) && cur.Generation == m.Generation &&
		st.State != machines.InstanceMissing && st.State != machines.InstanceDestroyed && st.State != machines.InstanceFailed &&
		m.State != machines.StateHibernated && m.State != machines.StateReclaimed && m.State != machines.StateError &&
		runningSize(m) == m.Size && wsMatch && c.now().Sub(cur.CreatedAt) < restartTokenAge
	touched = true
	if reusable {
		err = c.restartInstance(ctx, f, m, prov, cur, st, plan, from)
		if !errors.Is(err, errRecreate) {
			if err == nil {
				c.readyEvent(id, start)
			}
			return err
		}
		if m, err = c.get(ctx, id); err != nil {
			return err
		}
	}
	err = c.recreateInstance(ctx, f, m, prov, cur, hasInst, st, plan, from)
	if err == nil {
		c.readyEvent(id, start)
	}
	return err
}

func (c *Controller) readyEvent(id string, start time.Time) {
	if m, err := c.get(context.Background(), id); err == nil {
		c.event(evMachineReady, m, "", map[string]any{"generation": m.Generation, "durationMs": c.now().Sub(start).Milliseconds()})
	}
}

func runningSize(m machines.Machine) string {
	if s := m.Metadata[metaRunningSize]; s != "" {
		return s
	}
	return m.Size
}

// restartInstance starts the machine's stopped instance again (same generation, same token).
func (c *Controller) restartInstance(ctx context.Context, f *flight, m machines.Machine, prov machines.Provider,
	cur machines.Instance, st machines.InstanceStatus, plan machines.BootPlan, from machines.State) error {
	m, err := c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.DesiredState, x.Error, x.StateReason = machines.StateWaking, machines.StateReady, "", ""
		if x.AwakeSince == nil {
			x.AwakeSince = timePtr(c.now())
		}
	})
	if err != nil {
		return err
	}
	f.progress("waking", "Waking machine…")
	c.event(telemetry.EventMachineWaking, m, "", map[string]any{"from": string(from), "generation": m.Generation, "mode": "restart"})
	if st.State == machines.InstanceRunning {
		// The container runs but its daemon is gone: give it a moment, then restart it.
		grace := c.reconnectGrace
		if f.graceSpent {
			grace = c.poll
		}
		if c.waitNode(ctx, m, grace) == nil {
			return c.bootInstance(ctx, f, m, prov, cur, plan, false, nil)
		}
		// Prefer an in-place restart: a provider's Stop may keep processes (agent37 sleeps the
		// instance and restores the same, wedged, processes on Start).
		if r, ok := prov.(machines.Restarter); ok {
			out, err := r.Restart(ctx, cur)
			if err == nil {
				cur.State, cur.StartedAt, cur.StoppedAt = machines.InstanceRunning, timePtr(c.now()), nil
				if out.ProviderRef != "" {
					cur.ProviderRef = out.ProviderRef
				}
				if cur, err = c.store.UpdateInstance(ctx, cur); err != nil {
					return err
				}
				return c.bootInstance(ctx, f, m, prov, cur, plan, false, nil)
			}
			c.log.Printf("machines: restart %s in place: %v (stopping and starting it instead)", m.ID, err)
		}
		if err := prov.Stop(ctx, cur); err != nil {
			return err
		}
	}
	out, err := prov.Start(ctx, cur)
	if err != nil {
		if out.State == machines.InstanceMissing {
			cur.State = machines.InstanceMissing
			_, _ = c.store.UpdateInstance(ctx, cur)
			return errRecreate
		}
		return err
	}
	cur.State, cur.StartedAt, cur.StoppedAt = machines.InstanceRunning, timePtr(c.now()), nil
	if out.VolumeRef != "" {
		cur.VolumeRef = out.VolumeRef
	}
	if out.ProviderRef != "" {
		cur.ProviderRef = out.ProviderRef
	}
	if cur, err = c.store.UpdateInstance(ctx, cur); err != nil {
		return err
	}
	return c.bootInstance(ctx, f, m, prov, cur, plan, false, nil)
}

// recreateInstance retires the current generation and creates generation+1.
func (c *Controller) recreateInstance(ctx context.Context, f *flight, m machines.Machine, prov machines.Provider,
	cur machines.Instance, hasInst bool, st machines.InstanceStatus, plan machines.BootPlan, from machines.State) error {
	caps := prov.Capabilities()
	size, _ := machines.SizeByID(m.Size)
	gen := m.Generation + 1
	nodeID := machines.NodeIDFor(m.ID)
	volume := strings.TrimSpace(st.VolumeRef)
	if volume == "" && hasInst {
		volume = strings.TrimSpace(cur.VolumeRef)
	}
	if hasInst && !instanceGone(cur) && cur.State != machines.InstanceStopped && !caps.PersistentDisk && caps.NativeSnapshot {
		// A live instance whose disk does not survive (Cloudflare): snapshot it on the way
		// down so the new generation starts from its latest state.
		if err := prov.Stop(ctx, cur); err != nil {
			return fmt.Errorf("save generation %d: %w", cur.Generation, err)
		}
		cur.State, cur.StoppedAt = machines.InstanceStopped, timePtr(c.now())
		if s, ierr := prov.Inspect(ctx, cur); ierr == nil && s.VolumeRef != "" {
			volume, cur.VolumeRef = s.VolumeRef, s.VolumeRef
		}
		_, _ = c.store.UpdateInstance(ctx, cur)
	}
	keep := from != machines.StateReclaimed && hasInst && volume != "" && (caps.PersistentDisk || caps.NativeSnapshot)
	if keep && caps.PersistentDisk && c.volumeLost(ctx, prov, m, cur, volume) {
		// The disk is gone (removed, or lost with its host): start over from the project
		// snapshot (boot plan) plus the thread's latest checkpoint, like a reclaimed machine,
		// instead of booting an empty volume under the old name.
		keep, volume = false, ""
	}

	// Retire the old generation: its token and daemon, then its instance (volume kept).
	if err := c.tokens.RevokeNodeTokens(ctx, nodeID); err != nil {
		c.log.Printf("machines: revoke node tokens of %s: %v", nodeID, err)
	}
	c.nodes.Disconnect(nodeID)
	if hasInst && !instanceGone(cur) {
		if err := prov.Destroy(ctx, cur, true); err != nil {
			return fmt.Errorf("retire generation %d: %w", cur.Generation, err)
		}
		cur.State, cur.StoppedAt = machines.InstanceDestroyed, timePtr(c.now())
		_, _ = c.store.UpdateInstance(ctx, cur)
	}

	req := machines.CreateRequest{
		MachineID: m.ID, WorkspaceID: m.WorkspaceID, Generation: gen, IdempotencyKey: fmt.Sprintf("%s/%d", m.ID, gen),
		Size: size, Image: plan.Image, PoolNodeID: m.PoolNodeID,
	}
	prebuildID := m.PrebuildID
	var restore *machines.Checkpoint
	switch {
	case keep && caps.PersistentDisk:
		req.VolumeRef = volume
	case keep:
		req.NativeSnapshot = volume
	default:
		prebuildID = ""
		if plan.NativeSnapshot != "" {
			req.NativeSnapshot, prebuildID = plan.NativeSnapshot, plan.PrebuildID
		}
		if m.Generation > 0 {
			if cp, ok := c.cps.Latest(ctx, machines.CheckpointKey(m)); ok {
				restore = &cp
			}
		}
	}

	state := machines.StateWaking
	if m.Generation == 0 {
		state = machines.StateProvisioning
	}
	m, err := c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.DesiredState, x.Generation, x.Error, x.StateReason = state, machines.StateReady, gen, "", ""
		x.PrebuildID = prebuildID
		if state == machines.StateWaking && x.AwakeSince == nil {
			x.AwakeSince = timePtr(c.now())
		}
		if !keep {
			x.ReclaimedAt = nil
		}
		x.HibernatedAt = nil
	})
	if err != nil {
		return err
	}
	if state == machines.StateProvisioning {
		f.progress("provisioning", "Creating machine…")
	} else {
		f.progress("waking", "Waking machine…")
		c.event(telemetry.EventMachineWaking, m, "", map[string]any{"from": string(from), "generation": gen, "mode": "recreate"})
	}
	token, err := c.tokens.IssueNodeToken(ctx, m.WorkspaceID, nodeID, "machine", m.ID, gen, machineTokenTTL)
	if err != nil {
		return fmt.Errorf("issue node token: %w", err)
	}
	req.Env = c.daemonEnv(m, plan, gen, token)
	inst, err := c.store.CreateInstance(ctx, machines.Instance{
		MachineID: m.ID, Generation: gen, Provider: prov.ID(), VolumeRef: firstNonEmpty(req.VolumeRef, req.NativeSnapshot),
		State: machines.InstanceCreating, CreatedAt: c.now(),
	})
	if err != nil {
		return err
	}
	out, err := prov.Create(ctx, req)
	if err != nil {
		inst.State, inst.Error = machines.InstanceFailed, err.Error()
		_, _ = c.store.UpdateInstance(ctx, inst)
		return err
	}
	inst.ProviderRef = out.ProviderRef
	// Keep the volume/snapshot we restored from when the provider reports none, so a failed
	// boot never loses the machine's data.
	inst.VolumeRef = firstNonEmpty(out.VolumeRef, inst.VolumeRef)
	inst.State, inst.StartedAt = machines.InstanceRunning, timePtr(c.now())
	if inst, err = c.store.UpdateInstance(ctx, inst); err != nil {
		return err
	}
	if gen == 1 {
		c.event(telemetry.EventMachineCreated, m, "", map[string]any{"size": m.Size, "provider": string(m.Provider), "prebuildId": prebuildID})
	}
	fresh := !keep && restore == nil
	return c.bootInstance(ctx, f, m, prov, inst, plan, fresh, restore)
}

// bootInstance waits for the daemon, restores a checkpoint, runs the boot hooks and marks
// the machine ready.
func (c *Controller) bootInstance(ctx context.Context, f *flight, m machines.Machine, prov machines.Provider,
	inst machines.Instance, plan machines.BootPlan, fresh bool, restore *machines.Checkpoint) error {
	pool := poolNode(prov, inst.ProviderRef, m.PoolNodeID)
	m, err := c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.PoolNodeID = machines.StateBooting, pool
		if x.AwakeSince == nil {
			x.AwakeSince = timePtr(c.now())
		}
	})
	if err != nil {
		return err
	}
	f.progress("booting", "Waiting for the machine to connect…")
	if err := c.waitNode(ctx, m, c.policy.BootTimeout); err != nil {
		return err
	}
	release := c.holdLease(ctx, m, machines.LeaseBoot, "boot", c.policy.BootTimeout+5*time.Minute)
	defer release()
	if restore != nil {
		f.progress("restoring", "Restoring checkpoint…")
		if err := c.cps.Restore(ctx, m, *restore); err != nil {
			// A failed restore leaves the workspace untouched; the machine still boots.
			c.log.Printf("machines: restore checkpoint %s into %s: %v", restore.ID, m.ID, err)
			f.progress("restoring", "Couldn't restore the last checkpoint: "+err.Error())
		}
	}
	f.progress("setup", "Setting up the environment…")
	if err := c.env.RunBoot(ctx, m, plan, fresh, f.progress); err != nil {
		return fmt.Errorf("boot hooks: %w", err)
	}
	sizeID := m.Size
	serverWS := c.cfg.MachineWSURL()
	if _, err := c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.DesiredState, x.Error, x.StateReason = machines.StateReady, machines.StateReady, "", ""
		x.LastActiveAt = c.now()
		x.Metadata = withMeta(x.Metadata, metaRunningSize, sizeID)
		x.Metadata = withMeta(x.Metadata, metaServerWS, serverWS)
	}); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.disconnected, m.ID)
	c.mu.Unlock()
	f.progress("ready", "Machine ready")
	return nil
}

func (c *Controller) daemonEnv(m machines.Machine, plan machines.BootPlan, gen int64, token string) map[string]string {
	env := map[string]string{}
	for k, v := range plan.Env {
		env[k] = v
	}
	env["TON618_SERVER_WS"] = c.cfg.MachineWSURL()
	env["TON618_NODE_ID"] = machines.NodeIDFor(m.ID)
	env["TON618_MACHINE_ID"] = m.ID
	env["TON618_MACHINE_GENERATION"] = strconv.FormatInt(gen, 10)
	env["TON618_WORKSPACE_ID"] = m.WorkspaceID
	env["TON618_NODE_NAME"] = m.Name
	env["CLAUDE_CONFIG_DIR"] = claudeConfigDir
	if token != "" {
		env["TON618_NODE_TOKEN"] = token
	}
	return env
}

// fail moves a machine to error after a failed operation (awake time stops being billed).
func (c *Controller) fail(ctx context.Context, id string, cause error) {
	c.failWith(ctx, id, cause, "failed", "")
}

// failWith is fail with the StateReason to record and the machine.error code (derived from an
// admission refusal when empty).
func (c *Controller) failWith(ctx context.Context, id string, cause error, reason, code string) {
	if errors.Is(cause, context.Canceled) || errors.Is(cause, machines.ErrDeleted) {
		return
	}
	m, err := c.get(ctx, id)
	if err != nil || m.State == machines.StateDeleted || m.State == machines.StateDeleting {
		return
	}
	now := c.now()
	c.closeAwake(ctx, m, now)
	c.stopRunning(ctx, m)
	var ae *admissionError
	if code == "" && errors.As(cause, &ae) {
		code = ae.code
	}
	if _, err := c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.Error, x.StateReason, x.AwakeSince = machines.StateError, cause.Error(), reason, nil
	}); err != nil {
		c.log.Printf("machines: mark %s error: %v", id, err)
	}
	c.event(telemetry.EventMachineError, m, "error", map[string]any{"error": cause.Error(), "code": code})
}

// stopRunning stops a failed machine's running instance so it does not keep running unbilled.
func (c *Controller) stopRunning(ctx context.Context, m machines.Machine) {
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return
	}
	cur, ok := c.currentInstance(ctx, m.ID)
	if !ok || cur.State != machines.InstanceRunning {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := prov.Stop(sctx, cur); err != nil {
		c.log.Printf("machines: stop failed machine %s: %v", m.ID, err)
		return
	}
	cur.State, cur.StoppedAt = machines.InstanceStopped, timePtr(c.now())
	_, _ = c.store.UpdateInstance(ctx, cur)
	c.nodes.Disconnect(machines.NodeIDFor(m.ID))
}

// move CAS-transitions m, re-reading after a conflict that left state and generation as they
// were (a non-lifecycle write). Any other concurrent change returns ErrStateConflict.
func (c *Controller) move(ctx context.Context, m machines.Machine, mutate func(*machines.Machine)) (machines.Machine, error) {
	for i := 0; i < 5; i++ {
		out, err := c.transition(ctx, m, mutate)
		if !errors.Is(err, machines.ErrStateConflict) {
			return out, err
		}
		cur, gerr := c.get(ctx, m.ID)
		if gerr != nil {
			return m, gerr
		}
		if cur.State != m.State || cur.Generation != m.Generation {
			return cur, machines.ErrStateConflict
		}
		m = cur
	}
	return m, machines.ErrStateConflict
}

// --- sleep, hibernate, reclaim, delete ---

// sleepOp checkpoints a ready machine and stops its instance. idle re-checks that nothing
// holds the machine (and aborts quietly otherwise).
func (c *Controller) sleepOp(ctx context.Context, id, reason string, idle bool) (err error) {
	m, err := c.get(ctx, id)
	if err != nil {
		return err
	}
	switch m.State {
	case machines.StateReady, machines.StateCheckpointing, machines.StateStopping:
	default:
		if idle {
			return nil
		}
		return fmt.Errorf("%w: machine is %s", ErrNotReady, m.State)
	}
	if idle && m.State == machines.StateReady && !c.idleNow(ctx, m) {
		return nil
	}
	if !idle {
		if err := c.checkNotBusy(ctx, id); err != nil && m.State == machines.StateReady {
			return err
		}
		_, _ = c.store.ReleaseMachineLeases(ctx, id, machines.LeaseManual, c.now())
	}
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return err
	}
	caps := prov.Capabilities()
	ctx, end := telemetry.StartSpan(ctx, "machine.sleep")
	defer func() { end(err, map[string]any{"machineId": id, "workspaceId": m.WorkspaceID, "reason": reason}) }()

	if m.State == machines.StateReady {
		if m, err = c.move(ctx, m, func(x *machines.Machine) {
			x.State, x.StateReason, x.DesiredState = machines.StateCheckpointing, reason, machines.StateSleeping
		}); err != nil {
			return err
		}
		// A turn may have taken a lease between the idle check and the transition.
		if idle && c.held(ctx, id) {
			_, err = c.move(ctx, m, func(x *machines.Machine) {
				x.State, x.StateReason, x.DesiredState = machines.StateReady, "", machines.StateReady
			})
			return err
		}
	}
	cur, hasInst := c.currentInstance(ctx, id)
	if m.State == machines.StateCheckpointing {
		if c.connected(m) {
			release := c.holdLease(ctx, m, machines.LeaseCheckpoint, "sleep", 30*time.Minute)
			cp, cerr := c.cps.Capture(ctx, m, sleepCaptureReason(idle))
			release()
			if cerr == nil {
				c.recordCheckpoint(ctx, id, cp)
			} else if _, noop := c.cps.(machines.NoopCheckpoints); !noop {
				c.log.Printf("machines: checkpoint %s before sleep: %v", id, cerr)
			}
		}
		if m, err = c.move(ctx, m, func(x *machines.Machine) { x.State = machines.StateStopping }); err != nil {
			return err
		}
	}
	if hasInst && !instanceGone(cur) {
		if err := prov.Stop(ctx, cur); err != nil {
			c.mu.Lock()
			c.sleepFailed[id] = c.now()
			c.mu.Unlock()
			_, _ = c.move(ctx, m, func(x *machines.Machine) {
				x.State, x.StateReason, x.DesiredState = machines.StateReady, "sleep failed: "+err.Error(), machines.StateReady
				x.LastActiveAt = c.now()
			})
			c.event(telemetry.EventMachineError, m, "warn", map[string]any{"error": err.Error(), "phase": "sleep"})
			return err
		}
		if st, ierr := prov.Inspect(ctx, cur); ierr == nil && st.VolumeRef != "" {
			cur.VolumeRef = st.VolumeRef
		}
		cur.State, cur.StoppedAt = machines.InstanceStopped, timePtr(c.now())
		_, _ = c.store.UpdateInstance(ctx, cur)
	}
	nodeID := machines.NodeIDFor(id)
	if !caps.StopStart {
		// The instance is gone (snapshotted); the next wake is a new generation with a new token.
		if err := c.tokens.RevokeNodeTokens(ctx, nodeID); err != nil {
			c.log.Printf("machines: revoke node tokens of %s: %v", nodeID, err)
		}
	}
	c.nodes.Disconnect(nodeID)
	sleptAt := c.now()
	c.closeAwake(ctx, m, sleptAt)
	c.windDown(ctx, m, sleptAt)
	if _, err = c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.StateReason, x.DesiredState = machines.StateSleeping, reason, machines.StateSleeping
		x.SleptAt, x.AwakeSince, x.KeepAwakeUntil = timePtr(sleptAt), nil, nil
	}); err != nil {
		return err
	}
	_, _ = c.store.ReleaseMachineLeases(ctx, id, "", sleptAt)
	c.mu.Lock()
	delete(c.sleepFailed, id)
	delete(c.disconnected, id)
	c.mu.Unlock()
	c.event(telemetry.EventMachineSleep, m, "", map[string]any{"reason": reason})
	return nil
}

// idleNow reports whether a ready machine has had no lease and no activity for IdleSleepAfter.
func (c *Controller) idleNow(ctx context.Context, m machines.Machine) bool {
	now := c.now()
	if m.KeepAwakeUntil != nil && m.KeepAwakeUntil.After(now) {
		return false
	}
	if now.Sub(m.LastActiveAt) < c.policy.IdleSleepAfter {
		return false
	}
	return !c.held(ctx, m.ID)
}

// held reports whether any active lease keeps the machine awake.
func (c *Controller) held(ctx context.Context, id string) bool {
	leases, err := c.store.ActiveLeases(ctx, id, c.now())
	return err != nil || len(leases) > 0
}

// hibernateOp destroys a sleeping machine's instance and keeps its volume (PersistentDisk
// providers); elsewhere the native snapshot already is the machine and only the state moves.
func (c *Controller) hibernateOp(ctx context.Context, id string) (err error) {
	m, err := c.get(ctx, id)
	if err != nil || m.State != machines.StateSleeping {
		return err
	}
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return err
	}
	ctx, end := telemetry.StartSpan(ctx, "machine.hibernate")
	defer func() { end(err, map[string]any{"machineId": id, "workspaceId": m.WorkspaceID}) }()
	if prov.Capabilities().PersistentDisk {
		if cur, ok := c.currentInstance(ctx, id); ok && !instanceGone(cur) {
			if err := prov.Destroy(ctx, cur, true); err != nil {
				return err
			}
			cur.State = machines.InstanceDestroyed
			_, _ = c.store.UpdateInstance(ctx, cur)
		}
		if err := c.tokens.RevokeNodeTokens(ctx, machines.NodeIDFor(id)); err != nil {
			c.log.Printf("machines: revoke node tokens of %s: %v", id, err)
		}
	}
	if _, err = c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.StateReason, x.HibernatedAt = machines.StateHibernated, "asleep", timePtr(c.now())
	}); err != nil {
		return err
	}
	c.event(evMachineHibernated, m, "", nil)
	return nil
}

// reclaimOp deletes a long-asleep machine's instance and volume (or native snapshot); only
// the portable checkpoint remains and the next wake starts from it. No capture runs here: the
// sandbox is asleep (no daemon), and the capture at sleep already holds its last state.
func (c *Controller) reclaimOp(ctx context.Context, id string) (err error) {
	m, err := c.get(ctx, id)
	if err != nil || (m.State != machines.StateSleeping && m.State != machines.StateHibernated) {
		return err
	}
	prov, err := c.reg.Get(m.Provider)
	if err != nil {
		return err
	}
	ctx, end := telemetry.StartSpan(ctx, "machine.reclaim")
	defer func() { end(err, map[string]any{"machineId": id, "workspaceId": m.WorkspaceID}) }()
	if cur, ok := c.currentInstance(ctx, id); ok {
		if err := c.destroyAll(ctx, prov, m, cur); err != nil {
			return err
		}
	}
	if err := c.tokens.RevokeNodeTokens(ctx, machines.NodeIDFor(id)); err != nil {
		c.log.Printf("machines: revoke node tokens of %s: %v", id, err)
	}
	if _, err = c.move(ctx, m, func(x *machines.Machine) {
		x.State, x.StateReason, x.ReclaimedAt = machines.StateReclaimed, "asleep", timePtr(c.now())
	}); err != nil {
		return err
	}
	c.event(evMachineReclaimed, m, "", map[string]any{"lastCheckpointId": m.LastCheckpointID})
	return nil
}

// destroyAll destroys an instance with its volume. Errors saying the provider cannot delete
// (snapshot deletion not configured, 501) are logged and ignored: the data expires on its own.
func (c *Controller) destroyAll(ctx context.Context, prov machines.Provider, m machines.Machine, cur machines.Instance) error {
	if !instanceGone(cur) {
		if err := prov.Destroy(ctx, cur, false); err != nil {
			if !unavailable(err) {
				return err
			}
			c.log.Printf("machines: destroy %s generation %d: %v (ignored)", m.ID, cur.Generation, err)
		}
	}
	if cur.VolumeRef != "" {
		if err := prov.DeleteVolume(ctx, cur.VolumeRef, poolNode(prov, cur.ProviderRef, m.PoolNodeID)); err != nil {
			if !unavailable(err) {
				return err
			}
			c.log.Printf("machines: delete volume %s of %s: %v (ignored)", cur.VolumeRef, m.ID, err)
		}
	}
	cur.State, cur.VolumeRef = machines.InstanceDestroyed, ""
	_, _ = c.store.UpdateInstance(ctx, cur)
	return nil
}

func unavailable(err error) bool {
	if errors.Is(err, errors.ErrUnsupported) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not configured") || strings.Contains(s, "unavailable") ||
		strings.Contains(s, "501") || strings.Contains(s, "not implemented")
}

func (c *Controller) deleteOp(ctx context.Context, id string) error {
	m, err := c.get(ctx, id)
	if err != nil || m.State == machines.StateDeleted {
		return err
	}
	if m.State != machines.StateDeleting {
		if m, err = c.move(ctx, m, func(x *machines.Machine) {
			x.State, x.DesiredState, x.StateReason = machines.StateDeleting, machines.StateDeleted, "deleted"
		}); err != nil {
			return err
		}
	}
	now := c.now()
	c.closeAwake(ctx, m, now)
	if prov, perr := c.reg.Get(m.Provider); perr == nil {
		insts, _ := c.store.ListInstances(ctx, id, 50)
		for _, inst := range insts {
			if instanceGone(inst) && inst.VolumeRef == "" {
				continue
			}
			if err := c.destroyAll(ctx, prov, m, inst); err != nil {
				// The orphan collector removes what is left once the row is deleted.
				c.log.Printf("machines: delete %s: %v", id, err)
			}
		}
	}
	_, _ = c.store.ReleaseMachineLeases(ctx, id, "", now)
	nodeID := machines.NodeIDFor(id)
	if err := c.tokens.RevokeNodeTokens(ctx, nodeID); err != nil {
		c.log.Printf("machines: revoke node tokens of %s: %v", nodeID, err)
	}
	c.nodes.Disconnect(nodeID)
	if _, err := c.store.SoftDeleteMachine(ctx, id); err != nil {
		return err
	}
	if m.TargetID != "" {
		if _, err := c.store.RemoveMachineTarget(ctx, m.TargetID, nodeID, "machine deleted"); err != nil {
			c.log.Printf("machines: remove target of %s: %v", id, err)
		}
	}
	c.mu.Lock()
	delete(c.disconnected, id)
	delete(c.retried, id)
	delete(c.sleepFailed, id)
	delete(c.keepAliveAt, id)
	delete(c.metered, id)
	delete(c.recoveries, id)
	delete(c.crashResetBy, id)
	c.mu.Unlock()
	c.broadcast(protocol.WorkspaceEvent{Type: "machine.deleted", MachineID: id, TS: c.now().UTC().Format(time.RFC3339Nano)})
	c.event(evMachineDeleted, m, "", nil)
	return nil
}

// --- small helpers ---

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func withMeta(meta map[string]string, k, v string) map[string]string {
	out := make(map[string]string, len(meta)+1)
	for mk, mv := range meta {
		out[mk] = mv
	}
	out[k] = v
	return out
}
