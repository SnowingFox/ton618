package lifecycle

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// buildMachinePrefix marks prebuild build machines (envs.BuildMachineIDPrefix). They are never
// machines rows, so orphan collection must leave them alone. Hardcoded because envs imports
// internal/machines and this package (an import cycle if it imported envs).
const buildMachinePrefix = "prebuild-"

// Reconciler repair events (telemetry counts every "reconciler.*" as a repair).
const (
	evReconcilerRetry   = telemetry.EventReconcilerPrefix + "retry"
	evReconcilerStuck   = telemetry.EventReconcilerPrefix + "stuck"
	evReconcilerRecover = telemetry.EventReconcilerPrefix + "recover"
	evReconcilerOrphan  = telemetry.EventReconcilerPrefix + "orphan_destroyed"
)

// reconcile runs one reconciler pass: expire leases, then per machine idle sleep, hibernate
// and reclaim timers, stuck transitional states and lost daemons, then orphan instances.
func (c *Controller) reconcile(ctx context.Context) {
	c.expireLeases(ctx)
	list, err := c.store.ListMachines(ctx, "", "")
	if err != nil {
		c.log.Printf("machines: reconcile: %v", err)
		return
	}
	now := c.now()
	for _, m := range list {
		if ctx.Err() != nil {
			return
		}
		if c.busy(m.ID) {
			continue
		}
		c.reconcileMachine(ctx, m, now)
	}
	c.collectOrphans(ctx, list)
}

func (c *Controller) reconcileMachine(ctx context.Context, m machines.Machine, now time.Time) {
	if inCrashLoop(m) {
		// Stopped by the crash-loop breaker: only a new turn or a manual wake restarts it.
		return
	}
	switch m.State {
	case machines.StateReady, machines.StateSleeping, machines.StateHibernated, machines.StateReclaimed, machines.StateError:
		c.mu.Lock()
		delete(c.retried, m.ID)
		c.mu.Unlock()
	}
	switch m.State {
	case machines.StateReady:
		c.reconcileReady(ctx, m, now)
	case machines.StateSleeping:
		if m.SleptAt == nil {
			return
		}
		switch {
		case now.Sub(*m.SleptAt) >= c.policy.ReclaimAfter:
			c.startFlight(ctx, m.ID, opReclaim, func(ctx context.Context, _ *flight) error { return c.reclaimOp(ctx, m.ID) })
		case now.Sub(*m.SleptAt) >= c.policy.HibernateAfter:
			c.startFlight(ctx, m.ID, opHibernate, func(ctx context.Context, _ *flight) error { return c.hibernateOp(ctx, m.ID) })
		}
	case machines.StateHibernated:
		if m.SleptAt != nil && now.Sub(*m.SleptAt) >= c.policy.ReclaimAfter {
			c.startFlight(ctx, m.ID, opReclaim, func(ctx context.Context, _ *flight) error { return c.reclaimOp(ctx, m.ID) })
		}
	case machines.StateProvisioning, machines.StateBooting, machines.StateWaking,
		machines.StateCheckpointing, machines.StateStopping, machines.StateDeleting:
		if now.Sub(m.UpdatedAt) >= c.policy.BootTimeout {
			c.unstick(ctx, m)
		}
	}
}

func (c *Controller) reconcileReady(ctx context.Context, m machines.Machine, now time.Time) {
	if m.KeepAwakeUntil != nil && !m.KeepAwakeUntil.After(now) {
		if _, err := c.store.UpdateMachineFields(ctx, m.ID, machines.MachinePatch{ClearKeepAwake: true}); err == nil {
			c.publish(ctx, m.ID)
		}
	}
	if !c.connected(m) {
		c.mu.Lock()
		first, seen := c.disconnected[m.ID]
		if !seen {
			c.disconnected[m.ID] = now
			first = now
		}
		c.mu.Unlock()
		if now.Sub(first) < nodeGrace {
			return
		}
		c.mu.Lock()
		delete(c.disconnected, m.ID)
		c.mu.Unlock()
		c.event(telemetry.EventNodeDisconnected, m, "warn", map[string]any{"nodeId": m.NodeID, "generation": m.Generation, "since": first})
		c.event(evReconcilerRecover, m, "warn", map[string]any{"reason": "daemon disconnected", "generation": m.Generation})
		st, _ := c.inspectCurrent(ctx, m)
		c.recoverAuto(ctx, m, st, "reconciler")
		return
	}
	c.mu.Lock()
	delete(c.disconnected, m.ID)
	failedAt, failed := c.sleepFailed[m.ID]
	c.mu.Unlock()
	if failed && now.Sub(failedAt) < sleepBackoff {
		return
	}
	if c.idleNow(ctx, m) {
		c.startFlight(ctx, m.ID, opSleep, func(ctx context.Context, _ *flight) error { return c.sleepOp(ctx, m.ID, "idle", true) })
	}
}

// unstick retries an operation left in a transitional state (a crashed server or a lost
// provider call) once; when it is still stuck on the same state version the machine moves to
// error. Deletes are always retried.
func (c *Controller) unstick(ctx context.Context, m machines.Machine) {
	c.mu.Lock()
	retriedVer, alreadyRetried := c.retried[m.ID]
	c.mu.Unlock()
	if m.State != machines.StateDeleting && alreadyRetried && retriedVer == m.StateVersion {
		if _, started := c.startFlight(ctx, m.ID, opRecover, func(ctx context.Context, _ *flight) error {
			cur, err := c.get(ctx, m.ID)
			if err != nil || cur.StateVersion != m.StateVersion {
				return err
			}
			c.event(evReconcilerStuck, cur, "error", map[string]any{"state": string(cur.State), "since": cur.UpdatedAt})
			c.fail(ctx, m.ID, fmt.Errorf("machine was stuck %s for over %s", cur.State, c.policy.BootTimeout))
			return nil
		}); !started {
			return
		}
		return
	}
	var started bool
	switch m.State {
	case machines.StateDeleting:
		_, started = c.startFlight(ctx, m.ID, opDelete, func(ctx context.Context, _ *flight) error { return c.deleteOp(ctx, m.ID) })
	case machines.StateCheckpointing, machines.StateStopping:
		_, started = c.startFlight(ctx, m.ID, opSleep, func(ctx context.Context, _ *flight) error { return c.sleepOp(ctx, m.ID, "idle", false) })
	default:
		_, started = c.startFlight(ctx, m.ID, opRecover, c.wakeFn(m.ID))
	}
	if !started {
		return
	}
	c.event(evReconcilerRetry, m, "warn", map[string]any{"state": string(m.State), "since": m.UpdatedAt})
	if m.State != machines.StateDeleting {
		c.mu.Lock()
		c.retried[m.ID] = m.StateVersion
		c.mu.Unlock()
	}
}

// collectOrphans destroys provider instances no live machine owns (machine deleted or unknown)
// and retired generations left running. Build machines (prebuilds) are skipped.
func (c *Controller) collectOrphans(ctx context.Context, live []machines.Machine) {
	byID := make(map[string]machines.Machine, len(live))
	for _, m := range live {
		byID[m.ID] = m
	}
	for _, prov := range c.reg.List() {
		ri, ok := prov.(machines.RefInspector)
		if !ok {
			continue
		}
		lctx, cancel := context.WithTimeout(ctx, time.Minute)
		refs, err := prov.List(lctx)
		cancel()
		if err != nil {
			c.log.Printf("machines: list %s instances: %v", prov.ID(), err)
			continue
		}
		for _, st := range refs {
			id, gen, pool, ok := ri.MachineRef(st.ProviderRef)
			if !ok || id == "" || strings.HasPrefix(id, buildMachinePrefix) {
				continue
			}
			inst := machines.Instance{
				MachineID: id, Generation: gen, Provider: prov.ID(), ProviderRef: st.ProviderRef, VolumeRef: st.VolumeRef,
			}
			m, known := byID[id]
			if !known {
				// Created after the list was read, or really gone? Ask the store.
				cur, err := c.get(ctx, id)
				switch {
				case err == nil && cur.State != machines.StateDeleted:
					continue
				case err != nil && !isNotFound(err):
					continue
				}
				if c.busy(id) {
					continue
				}
				c.destroyOrphan(ctx, prov, inst, pool, false, "machine deleted")
				continue
			}
			if m.Provider != prov.ID() {
				c.destroyOrphan(ctx, prov, inst, pool, false, "machine moved to "+string(m.Provider))
				continue
			}
			if gen > 0 && gen < m.Generation && !c.busy(id) {
				if cur, ok := c.currentInstance(ctx, id); ok && cur.ProviderRef == st.ProviderRef {
					continue
				}
				c.destroyOrphan(ctx, prov, inst, pool, true, fmt.Sprintf("retired generation %d (current %d)", gen, m.Generation))
			}
		}
	}
}

func (c *Controller) destroyOrphan(ctx context.Context, prov machines.Provider, inst machines.Instance, pool string, keepVolume bool, reason string) {
	dctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := prov.Destroy(dctx, inst, keepVolume)
	sev, data := "warn", map[string]any{
		"provider": string(prov.ID()), "providerRef": inst.ProviderRef, "generation": inst.Generation,
		"poolNodeId": pool, "reason": reason, "keepVolume": keepVolume,
	}
	if err != nil {
		sev, data["error"] = "error", err.Error()
		c.log.Printf("machines: destroy orphan %s: %v", inst.ProviderRef, err)
	}
	c.tel.Event(telemetry.Event{
		ID: uuid.NewString(), Type: evReconcilerOrphan, Source: "controller", Time: c.now().UTC(),
		MachineID: inst.MachineID, Severity: sev, Data: data,
	})
}
