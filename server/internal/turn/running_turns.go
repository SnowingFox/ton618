package turn

import (
	"context"
	"slices"
	"time"
)

// RunningTurn is a turn that runs at the moment somebody looked.
type RunningTurn struct {
	ThreadID string
	// StopAll ends this turn with its background work, and never a later one of the thread.
	StopAll func(ctx context.Context) error
	// Wait returns when this turn has ended, or with the error of ctx.
	Wait func(ctx context.Context) error
}

// RunningTurns are the turns that run on these threads now, here or on a draining server. None of them goes on by itself
// after a restart. A deletion stops them after it has answered, and a thread can be restored and run again meanwhile.
func (c *Coordinator) RunningTurns(threads []string) []RunningTurn {
	var out []RunningTurn
	var elsewhere []string
	c.mu.RLock()
	for _, id := range threads {
		m := c.active[id]
		if m == nil {
			elsewhere = append(elsewhere, id)
			continue
		}
		m.stopped.Store(true)
		out = append(out, RunningTurn{ThreadID: id, StopAll: func(ctx context.Context) error {
			select {
			case <-m.done:
				return ErrNoActiveTurn
			default:
				return c.endTurn(ctx, m, true)
			}
		}, Wait: func(ctx context.Context) error {
			select {
			case <-m.done:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}})
	}
	for _, e := range c.unwritten {
		if e.goOn.Stopped != nil && slices.Contains(threads, e.threadID) {
			e.goOn.Stopped.Store(true)
		}
	}
	c.mu.RUnlock()

	p := c.peerProxy()
	if p == nil {
		return out
	}
	for _, id := range elsewhere {
		turnID := p.ActiveTurnID(id)
		if turnID == "" {
			continue
		}
		out = append(out, RunningTurn{ThreadID: id, StopAll: func(ctx context.Context) error {
			if p.ActiveTurnID(id) != turnID {
				return ErrNoActiveTurn
			}
			if full, ok := p.(FullStopPeer); ok {
				return full.StopAll(ctx, id)
			}
			return p.CancelTurn(ctx, id)
		}, Wait: func(ctx context.Context) error {
			for p.ActiveTurnID(id) == turnID {
				select {
				case <-time.After(100 * time.Millisecond):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}})
	}
	return out
}
