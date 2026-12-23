package sandbox

import (
	"context"
	"fmt"
	"time"
)

// teardownNode drops cached provider credentials, revokes the sandbox's node tokens, and
// disconnects any open /ws/nodes socket so a retiring, killing, or killed sandbox cannot keep
// sending frames (such as node.credential) to the server (TON-257).
func (s *Service) teardownNode(ctx context.Context, sandboxID string) {
	s.dropConn(sandboxID)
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

// endEarlierAgent makes room for a new agent: a sandbox has one (TON-429). After a memory resume the earlier one
// may still run and only be slow to reconnect. Two agents share one node id, so they replace each other for ever
// and every turn ends with "disconnected by the server". Without its token the earlier one is refused, whatever
// happens to its process; stopping the process as well keeps it from using memory and holding the agent's socket.
func (s *Service) endEarlierAgent(ctx context.Context, st *Started, e *svcEntry) error {
	if err := s.tokens.RevokeNodeTokens(ctx, st.NodeID); err != nil {
		return fmt.Errorf("revoke the earlier agent's token: %w", err)
	}
	if s.nodes != nil {
		s.nodes.Disconnect(st.NodeID) // it may have connected since we looked
	}
	if s.noPrepare || !st.Resumed && !st.Reused || e.driver.Capabilities().Isolation == IsolationNone {
		return nil // a new sandbox has no earlier agent, and without isolation these are the server's own processes
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", stopAgentScript}, User: "root", Cwd: "/", Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 {
		s.logSandbox(st.Row, "stop the earlier agent: exit %d, %v (its token is revoked)", res.ExitCode, err)
	}
	return nil
}

// mayHaveTwoAgents finds a sandbox from before TON-429, whose second agent got a token beside the first one's.
func (s *Service) mayHaveTwoAgents(ctx context.Context, st *Started) bool {
	if s.tokens == nil {
		return false
	}
	n, err := s.tokens.LiveNodeTokens(ctx, st.NodeID)
	if err != nil {
		s.logSandbox(st.Row, "count agent tokens: %v", err)
	}
	return n > 1
}

// stopAgentScript stops every "ton618-daemon sandbox" by its exact program name and first argument, and waits
// until it is gone: SIGTERM first, SIGKILL after 5 s.
const stopAgentScript = `agents() {
  for d in /proc/[0-9]*; do
    { mapfile -d '' -t a < "$d/cmdline"; } 2>/dev/null || continue
    [ "${a[0]##*/}" = ton618-daemon ] && [ "${a[1]:-}" = sandbox ] && echo "${d#/proc/}"
  done
  return 0
}
pids=$(agents); [ -n "$pids" ] || exit 0
kill -TERM $pids 2>/dev/null
for _ in $(seq 1 25); do pids=$(agents); [ -n "$pids" ] || exit 0; sleep 0.2; done
kill -KILL $pids 2>/dev/null; sleep 0.2
[ -z "$(agents)" ]`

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
