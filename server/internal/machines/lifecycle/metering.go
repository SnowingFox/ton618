package lifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/machines"
)

// meterWindow is the billing tick: awake time is recorded in whole windows aligned to the
// machine's awake_since, plus a final partial window when it stops being awake.
const meterWindow = time.Minute

// maxCatchUpWindows bounds the windows one metering tick records for a machine (after a
// server restart the in-memory cursor is gone and windows are replayed from awake_since; the
// ledger's idempotency keys make the replay harmless).
const maxCatchUpWindows = 120

// meterTick records the completed windows of every awake machine.
func (c *Controller) meterTick(ctx context.Context) {
	list, err := c.store.ListMachines(ctx, "", "")
	if err != nil {
		c.log.Printf("machines: metering: %v", err)
		return
	}
	now := c.now()
	for _, m := range list {
		if m.AwakeSince == nil || m.State.Asleep() || m.State == machines.StateDeleted {
			continue
		}
		c.meter(ctx, m, now, false)
	}
}

// closeAwake records everything up to at (the final partial window included) for a machine
// that stops being awake.
func (c *Controller) closeAwake(ctx context.Context, m machines.Machine, at time.Time) {
	if m.AwakeSince == nil {
		return
	}
	c.meter(context.WithoutCancel(ctx), m, at, true)
	c.mu.Lock()
	delete(c.metered, m.ID)
	c.mu.Unlock()
}

// meter records m's awake windows up to `to`: whole windows only, unless final.
func (c *Controller) meter(ctx context.Context, m machines.Machine, to time.Time, final bool) {
	c.meterMu.Lock()
	defer c.meterMu.Unlock()
	since := m.AwakeSince.UTC()
	c.mu.Lock()
	from, ok := c.metered[m.ID]
	c.mu.Unlock()
	if !ok || from.Before(since) {
		from = since
	}
	ws := m.WorkspaceID
	if ws == "" {
		ws = defaultWorkspaceID
	}
	size := runningSize(m)
	limit := maxCatchUpWindows
	if final {
		limit = -1
	}
	for n := 0; limit < 0 || n < limit; n++ {
		end := from.Add(meterWindow)
		if end.After(to) {
			if !final || !to.After(from) {
				break
			}
			end = to
		}
		u := billing.MachineUsage{
			WorkspaceID: ws, MachineID: m.ID, Size: size,
			AwakeSeconds: int64((end.Sub(from) + time.Second - 1) / time.Second),
			From:         from, To: end,
			IdempotencyKey: fmt.Sprintf("machine:%s:%d", m.ID, from.Unix()),
		}
		if err := c.billing.RecordMachineUsage(ctx, u); err != nil {
			c.log.Printf("machines: record usage of %s: %v", m.ID, err)
			break
		}
		from = end
		c.mu.Lock()
		c.metered[m.ID] = from
		c.mu.Unlock()
		if !end.Before(to) {
			break
		}
	}
}

// windDown records the post-sleep wind-down charge (Policy.WindDown).
func (c *Controller) windDown(ctx context.Context, m machines.Machine, sleptAt time.Time) {
	if c.policy.WindDown <= 0 {
		return
	}
	ws := m.WorkspaceID
	if ws == "" {
		ws = defaultWorkspaceID
	}
	u := billing.MachineUsage{
		WorkspaceID: ws, MachineID: m.ID, Size: runningSize(m),
		AwakeSeconds: int64(c.policy.WindDown / time.Second),
		From:         sleptAt, To: sleptAt.Add(c.policy.WindDown), WindDown: true,
		IdempotencyKey: fmt.Sprintf("machine:%s:winddown:%d", m.ID, sleptAt.Unix()),
	}
	if err := c.billing.RecordMachineUsage(context.WithoutCancel(ctx), u); err != nil {
		c.log.Printf("machines: record wind-down of %s: %v", m.ID, err)
	}
}
