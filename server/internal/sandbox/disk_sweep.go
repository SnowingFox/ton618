package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// sweepOrphans compares what each service has with the rows (TON-362). It deletes nothing. A disk without a live row
// gets one, so that it counts, is listed and can end only with a permit: unused ones end that way in the next pass,
// the others are paused and kept until an operator decides. A create without an answer is settled here too. The rows
// are read again after the service answered, and a disk is taken in only when two passes in a row found it. A
// failed read proves nothing.
func (s *Service) sweepOrphans(ctx context.Context, readAt time.Time) {
	if s.scope == "" {
		return
	}
	now := s.now()
	s.mu.Lock()
	before := s.orphansSeen
	s.mu.Unlock()
	seen := map[string]bool{}
	defer func() {
		s.mu.Lock()
		s.orphansSeen = seen
		s.mu.Unlock()
	}()
	for _, e := range s.entries() {
		if e == nil || e.driver == nil || !s.reachable(e, now) {
			continue
		}
		list, err := e.driver.List(ctx, CallMeta{RequestID: NewRequestID()}, s.scope)
		if err != nil {
			continue
		}
		rows, err := s.db.ListLiveCloudSandboxes(ctx)
		if err != nil {
			s.logf("cloud: compare the disks on %s: %v", e.row.ID, err)
			continue
		}
		owned, open := map[string]bool{}, map[string]db.CloudSandboxRow{}
		for _, r := range rows {
			if r.ServiceID != e.row.ID {
				continue
			}
			if r.ProviderRef != "" {
				owned[r.ProviderRef] = true
			} else if r.State == protocol.CloudSandboxRequested || r.State == protocol.CloudSandboxCreating {
				open[r.ID] = r
			}
		}
		there := map[string]bool{}
		for _, info := range list {
			id := info.Metadata["ton618.sandbox"]
			there[id] = true
			// Defense in depth (TON-273): only what carries this server's scope is ours.
			if owned[info.Ref] || info.Metadata["ton618.scope"] != s.scope {
				continue
			}
			if r, ok := open[id]; ok && now.Sub(r.UpdatedAt) < s.cfg.StuckAfter {
				continue // its server may still wait for the answer
			}
			if (id == "" && !info.StartedAt.IsZero() && now.Sub(info.StartedAt) < s.cfg.StuckAfter) || !s.madeBefore(ctx, id, readAt) {
				continue
			}
			key := e.row.ID + "\x00" + info.Ref
			seen[key] = true
			if before[key] {
				s.takeIn(ctx, e, info)
			}
		}
		for id, r := range open {
			if key := "open\x00" + id; !there[id] && now.Sub(r.UpdatedAt) >= s.cfg.StuckAfter {
				if seen[key] = true; before[key] {
					s.endOpenCreate(ctx, r)
				}
			}
		}
	}
}

// madeBefore reports whether the row a disk was made for is older than this pass, or gone. A row that can't be read
// proves nothing.
func (s *Service) madeBefore(ctx context.Context, id string, readAt time.Time) bool {
	if id == "" {
		return true
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	return errors.Is(err, db.ErrNotFound) || (err == nil && r.RequestedAt.Before(readAt))
}

// takeIn gives a disk its row.
func (s *Service) takeIn(ctx context.Context, e *svcEntry, info Info) {
	m := info.Metadata
	r, err := s.db.KeepCloudDisk(ctx, db.CloudDisk{ServiceID: e.row.ID, Provider: e.row.Provider, Ref: info.Ref, Running: info.State == ProviderRunning,
		StartedAt: info.StartedAt, SandboxID: m["ton618.sandbox"], WorkspaceID: m["ton618.workspace"], ThreadID: m["ton618.thread"], Kind: m["ton618.kind"],
		NewID: NewSandboxID(), NewRequestID: NewRequestID()})
	if err != nil {
		if !errors.Is(err, db.ErrConflict) {
			s.logf("cloud: take in %s on %s: %v", info.Ref, e.row.ID, err)
		}
		return
	}
	s.logSandbox(r, "found on %s without a live row (%s), it has one now (used: %v)", e.row.ID, info.Ref, r.UseCount > 0)
	s.emit(r)
}

// endOpenCreate gives the place of a create back that never answered and left nothing.
func (s *Service) endOpenCreate(ctx context.Context, r db.CloudSandboxRow) {
	end, reason := s.now(), protocol.CloudEndCreateFailed
	if _, err := s.transition(ctx, r, protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, Error: strp(firstNonEmpty(r.Error, "create did not finish"))},
		&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, ActorKind: protocol.CloudActorSystem, Data: map[string]any{"error": "create did not finish, and the service has nothing of it"}}); err == nil {
		s.teardownNode(ctx, r.ID)
	}
}
