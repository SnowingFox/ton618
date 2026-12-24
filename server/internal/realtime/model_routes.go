package realtime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A batch lookup per snapshot or replay, outside the hub lock. Normal deltas
// contain no route and never touch the database.
type routeOwnerStore interface {
	PersonalRouteOwners(context.Context, []string) protocol.PersonalRoutes
}

func (h *Hub) routeOwners(ctx context.Context, ids []string) protocol.PersonalRoutes {
	store, ok := h.store.(routeOwnerStore)
	if !ok || len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return store.PersonalRouteOwners(ctx, ids)
}

// Only the private quota.updated event carries account balances and limits.
// Keep the retry message and sequence in the shared transcript, including replay.
func threadEventForViewers(ev protocol.StreamEvent) protocol.StreamEvent {
	if ev.Type == "rate_limit_updated" {
		ev.Quota, ev.Windows, ev.Provider = nil, nil, ""
	}
	return ev
}

func (h *Hub) replayRoutes(ctx context.Context, events []protocol.ThreadEventRecord, userID string) {
	var ids []string
	for _, rec := range events {
		if rec.Event.RouteID != "" {
			ids = append(ids, rec.Event.RouteID)
		}
	}
	owners := h.routeOwners(ctx, ids)
	for i := range events {
		ev := &events[i].Event
		*ev = threadEventForViewers(*ev)
		owners.HideModel(userID, &ev.RouteID, &ev.ModelKey)
	}
}

func (h *Hub) sendThreadSnapshot(ev protocol.WorkspaceEvent, payload []byte, targets []*wsClient) {
	var owners protocol.PersonalRoutes
	if ev.Thread != nil && len(targets) > 0 {
		owners = h.routeOwners(context.Background(), ev.Thread.AppendRouteIDs(nil))
	}
	for _, c := range targets {
		if len(owners) > 0 {
			cp := ev
			thread := owners.ThreadFor(c.userID, *ev.Thread)
			cp.Thread = &thread
			if data, err := json.Marshal(cp); err == nil {
				c.enqueue(data, 0)
			}
		} else {
			c.enqueue(payload, 0)
		}
	}
}
