package sandbox

import (
	"context"
	"time"
)

// teardownNode drops cached provider credentials, revokes the sandbox's node tokens, and
// disconnects any open /ws/nodes socket so a retiring, killing, or killed sandbox cannot keep
// sending frames (such as node.credential) to the server (TON-257).
func (s *Service) teardownNode(ctx context.Context, sandboxID string) {
	s.dropConn(sandboxID)
	s.exchanged.Delete(sandboxID)
	nodeID := NodeIDFor(sandboxID)
	if s.tokens != nil {
		rctx := ctx
		var cancel context.CancelFunc
		if rctx == nil || rctx.Err() != nil {
			rctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		_ = s.tokens.RevokeNodeTokens(rctx, nodeID)
	}
	if s.nodes != nil {
		s.nodes.Disconnect(nodeID)
	}
}

// Busy reports whether any active turn (main or side) currently holds a lease on sandboxID.
func (s *Service) Busy(sandboxID string) bool {
	return s.ActiveHolders(sandboxID) > 0
}

// ActiveHolders returns how many concurrent turns currently hold sandboxID.
func (s *Service) ActiveHolders(sandboxID string) int {
	if sandboxID == "" {
		return 0
	}
	s.mu.Lock()
	l := s.leases[sandboxID]
	n := 0
	if l != nil {
		n = len(l.holders)
	}
	s.mu.Unlock()
	return n
}

// Holders are the turns (or other holders) that hold sandboxID on this server.
func (s *Service) Holders(sandboxID string) (out []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.leases[sandboxID]; l != nil {
		for _, holder := range l.holders {
			out = append(out, holder)
		}
	}
	return out
}

// HasSideThreadHolder reports whether any active read-only side-thread turn currently holds a
// lease on sandboxID (TON-257).
func (s *Service) HasSideThreadHolder(sandboxID string) bool {
	if s == nil || sandboxID == "" {
		return false
	}
	s.mu.Lock()
	l := s.leases[sandboxID]
	has := l != nil && len(l.sideHolders) > 0
	s.mu.Unlock()
	return has
}

// SideThreadHolds is HasSideThreadHolder for all servers. When the database can't tell, it says yes: then nobody writes.
func (s *Service) SideThreadHolds(ctx context.Context, sandboxID string) bool {
	if s.HasSideThreadHolder(sandboxID) {
		return true
	}
	held, err := s.db.SideThreadHoldsCloudSandbox(ctx, sandboxID)
	return err != nil || held
}

// Hold marks the sandbox busy for holder (a turn id) and keeps the provider TTL refreshed until
// every concurrent holder releases. If the sandbox is no longer running, Hold does not attach a
// lease and returns a no-op release; turn callers that need to retry should use HoldChecked.
func (s *Service) Hold(ctx context.Context, st *Started, holder, turnID string) (release func(context.Context)) {
	rel, err := s.HoldChecked(ctx, st, holder, turnID)
	if err != nil {
		return func(context.Context) {}
	}
	return rel
}

// HoldChecked atomically verifies under lockSandboxOp that the sandbox is still running, adds
// holder to the refcounted lease, and on the 0 -> 1 transition refreshes the provider TTL and
// DB ExpiresAt to TurnLeaseTTL before starting the single shared heartbeat goroutine. Returns
// db.ErrConflict if the sandbox paused or ended before the hold could be acquired.
func (s *Service) HoldChecked(ctx context.Context, st *Started, holder, turnID string) (release func(context.Context), err error) {
	return s.holdChecked(ctx, st, holder, turnID, false)
}

// HoldSideChecked acquires a refcounted lease for a read-only side-thread turn (TON-217 /
// TON-257). While any side-thread lease is active on a sandbox, the server refuses write
// credentials from that sandbox regardless of the request's claimed thread ID.
func (s *Service) HoldSideChecked(ctx context.Context, st *Started, holder, turnID string) (release func(context.Context), err error) {
	return s.holdChecked(ctx, st, holder, turnID, true)
}

// HoldSide marks the sandbox busy for a read-only side-thread holder (convenience wrapper
// around HoldSideChecked, mirroring Hold).
func (s *Service) HoldSide(ctx context.Context, st *Started, holder, turnID string) (release func(context.Context)) {
	rel, err := s.HoldSideChecked(ctx, st, holder, turnID)
	if err != nil {
		return func(context.Context) {}
	}
	return rel
}

func (s *Service) releaseLease(id string) {
	s.mu.Lock()
	l := s.leases[id]
	delete(s.leases, id)
	s.mu.Unlock()
	if l != nil {
		l.stopHeartbeat()
	}
}
