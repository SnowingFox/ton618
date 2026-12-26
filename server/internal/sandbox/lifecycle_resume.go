package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// resume brings a live sandbox to running (Connect) and makes sure its daemon is connected.
func (s *Service) resume(ctx context.Context, req StartRequest, r db.CloudSandboxRow) (*Started, error) {
	e := s.entry(r.ServiceID)
	now := s.now()
	if e == nil || e.driver == nil || !s.reachable(e, now) {
		if !r.Unavailable {
			r, _ = s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{Unavailable: boolp(true)},
				&db.CloudEventRow{Type: protocol.CloudEventUnavailable, Data: map[string]any{"error": s.serviceProblem(e)}})
		}
		return nil, gateErr(protocol.CloudErrUnavailable, r, errors.New(s.serviceProblem(e)))
	}
	admit := func() error {
		code, aerr := s.admitBilling(ctx, r.WorkspaceID, r.OwnerUserID)
		if aerr == nil {
			return nil
		}
		req.progress(protocol.SandboxStageFailed, aerr.Error(), &r)
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventAdmissionRefused, Reason: code, Data: map[string]any{"error": aerr.Error()}})
		return &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: aerr, transient: true} // it says nothing against the sandbox
	}
	var err error
	if req.TurnID != "" {
		// Every new turn asks, also on a sandbox that runs or that another turn holds. One that runs already goes on.
		if err = admit(); err != nil {
			return nil, err
		}
		if r, err = s.restBeforeTurn(ctx, req, r); err != nil {
			return nil, err
		}
	}
	// Fast-path attach (TON-217): if the sandbox is already running, actively held by another
	// turn (e.g. main turn while a side turn attaches), and its daemon is connected, reuse it
	// immediately without an extra provider Connect or CAS bump that could race its heartbeat.
	if r.State == protocol.CloudSandboxRunning && s.Busy(r.ID) && s.nodes != nil && s.nodes.Connected(NodeIDFor(r.ID)) {
		started := &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID), Resumed: false, Reused: true}
		_ = s.markAgent(ctx, started, false)
		return started, nil
	}
	if r, err = s.waitForOperation(ctx, req, e, r); err != nil {
		return nil, err
	}
	switch r.State {
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating:
		// A create left half-way (server restart): give up on it and start fresh.
		return nil, gateErr(protocol.CloudErrUnavailable, r, errors.New("a previous start did not finish"))
	}
	if r.AwakeAfterCopy() {
		if err := s.notItsTurn(req, r); err != nil {
			return nil, err
		}
		if r, err = s.takeOver(ctx, r); err != nil {
			if !req.Waits {
				req.progress(protocol.SandboxStageFailed, err.Error(), &r)
			}
			return nil, err
		}
	}
	wasPaused := r.State == protocol.CloudSandboxPaused || r.State == protocol.CloudSandboxResuming
	if wasPaused {
		if !s.hasDisk(e, wakeDiskFloor) {
			return nil, &GateError{Code: protocol.CloudErrFull, RequestID: r.RequestID, SandboxID: r.ID, Err: ErrCloudFull, transient: true}
		}
		if err := admit(); err != nil { // again for a turn: a pause since then has metered what ran before it
			return nil, err
		}
		if err := s.notItsTurn(req, r); err != nil {
			return nil, err
		}
		outcome, err := s.admitWake(ctx, req, e, r)
		if err != nil {
			return nil, heldStart(err, r)
		}
		if outcome.RefusedCode != "" {
			if !req.Waits {
				s.logSandbox(outcome.Row, "no wake: %s of the %s is full", outcome.Place.Unit, outcome.Place.Scope)
				req.progress(protocol.SandboxStageFailed, outcome.RefusedText, &outcome.Row)
			}
			return nil, placeErr(outcome.Place, r)
		}
		r = outcome.Row
		s.emit(r)
		req.progress(protocol.SandboxStageResuming, "Resuming sandbox", &r)
		if s.nodes != nil {
			// The agent slept too, so its connection from before the pause is dead. It takes the server's heartbeats a minute to
			// notice, and until then every command on it waits (TON-488). The agent opens a new one, or is started again.
			s.nodes.Drop(NodeIDFor(r.ID), "its sandbox was paused")
		}
	} else if req.TurnID == "" {
		// The provider may have paused it since we last looked: Connect would wake it.
		done, err := s.beginStart(ctx, r)
		if err != nil {
			return nil, err
		}
		defer done()
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	t0 := s.now()
	connectTTL, answered := s.cfg.TurnLeaseTTL, func(error) {}
	if !wasPaused {
		if answered, err = s.meterBeforeWake(ctx, r); err != nil {
			cancel()
			return nil, err
		}
		if r.ExpiresAt != nil {
			if rem := r.ExpiresAt.Sub(t0); rem > 0 {
				if candidate := rem + s.idleGrace(); candidate > connectTTL {
					connectTTL = candidate
				}
			}
		}
		if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
			if left := s.cfg.MaxRun - t0.Sub(*r.LastRunningAt); left > 0 && connectTTL > left {
				connectTTL = left
			}
		}
	}
	meta := CallMeta{RequestID: r.RequestID}
	var conn Conn
	var info Info
	var res CallResult
	err = ErrUnsupported
	if fresh, can := e.driver.(FreshStarter); can && req.Fresh && wasPaused {
		conn, info, res, err = fresh.StartFresh(cctx, meta, r.ProviderRef, connectTTL)
	}
	startedFresh := err == nil
	if errors.Is(err, ErrUnsupported) { // it wakes up as it was
		conn, info, res, err = e.driver.Connect(cctx, meta, r.ProviderRef, connectTTL)
	}
	cancel()
	answered(err)
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		if errors.Is(err, ErrNotFound) {
			if out, gerr := s.markGone(ctx, r, anyVersion, protocol.CloudEndLost, res.ProviderRequestID, err); gerr == nil {
				r = out
			}
			return nil, gateErr(protocol.CloudErrUnavailable, r, err)
		}
		if wasPaused {
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			if unclear(err) { // it may still wake up: the next wake or the next pass finds out
				r, _ = s.transition(rbCtx, r, "", db.CloudSandboxPatch{ClaimFor: durp(0)}, nil)
			} else {
				r, _ = s.transition(rbCtx, r, protocol.CloudSandboxPaused, db.CloudSandboxPatch{Op: &r.OpSeq}, nil)
			}
			rbCancel()
		}
		// A transient failure (timeout, 5xx) leaves the sandbox as it was: the turn fails with
		// the request id and the next message tries again. Only a gone sandbox or an
		// unreachable service retires it.
		code := protocol.CloudErrSandboxStartFailed
		if p := noRoomPlace(err, r.ServiceID); p != nil && req.Waits {
			return nil, &GateError{Code: protocol.CloudErrLimitReached, RequestID: r.RequestID, SandboxID: r.ID, Err: err, Place: p, transient: true}
		}
		if errors.Is(err, ErrNoRoom) {
			code, err = protocol.CloudErrFull, fmt.Errorf("%w (%w)", ErrCloudFull, err)
		}
		return nil, &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: fmt.Errorf("resume: %w", err), transient: true}
	}
	now = s.now()
	expires := now.Add(s.cfg.TurnLeaseTTL)
	if !wasPaused && s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		if maxExp := r.LastRunningAt.Add(s.cfg.MaxRun); maxExp.After(now) && maxExp.Before(expires) {
			expires = maxExp
		}
	}
	patch := db.CloudSandboxPatch{AccessToken: strp(conn.AccessToken), PausedAt: nilTime(), Unavailable: boolp(false)}
	if conn.Domain != "" {
		patch.ProviderDomain = strp(conn.Domain)
	}
	memoryLost := wasPaused && (startedFresh || r.PauseMode == "filesystem" || !e.driver.Capabilities().MemoryPause)
	if wasPaused {
		patch.ExpiresAt = timepp(&expires)
		patch.BumpExecution = true
		patch.Op = &r.OpSeq
		patch.LastRunningAt = &now
		mode := "restore"
		if memoryLost {
			mode = "reboot"
		}
		r, err = s.transition(ctx, r, protocol.CloudSandboxRunning, patch, &db.CloudEventRow{Type: protocol.CloudEventResumed, ActorKind: protocol.CloudActorProvider,
			TurnID: req.TurnID, ProviderRequestID: res.ProviderRequestID, Data: map[string]any{"resume_mode": mode, "duration_ms": now.Sub(t0).Milliseconds(), "vcpu": info.VCPU}})
		if err == nil {
			_ = s.db.SetCloudSandboxMetered(ctx, r.ID, now)
		}
	} else {
		// Retry CAS while still running so a concurrent meter or heartbeat version bump does not
		// look like an unusable sandbox. Never shorten an existing valid time extension.
		cur := r
		for attempt := 0; attempt < 3; attempt++ {
			p := patch
			exp := expires
			keepExisting := false
			if cur.ExpiresAt != nil && cur.ExpiresAt.After(exp) {
				if s.cfg.MaxRun > 0 && cur.LastRunningAt != nil {
					if maxExp := cur.LastRunningAt.Add(s.cfg.MaxRun); cur.ExpiresAt.After(maxExp) {
						if maxExp.After(exp) {
							exp = maxExp
						}
					} else {
						keepExisting = true
					}
				} else {
					keepExisting = true
				}
			}
			if !keepExisting {
				p.ExpiresAt = timepp(&exp)
			}
			r, err = s.transition(ctx, cur, "", p, nil)
			if !errors.Is(err, db.ErrCloudStateConflict) {
				break
			}
			fresh, ferr := s.db.GetCloudSandbox(ctx, cur.ID)
			if ferr != nil || fresh.State != protocol.CloudSandboxRunning {
				break
			}
			cur = fresh
		}
	}
	if err != nil {
		if wasPaused {
			s.cleanupFailedPausedResume(r, e, err.Error(), false)
		}
		return nil, err
	}
	s.setConn(r.ID, conn)
	started := &Started{Row: r, Conn: conn, NodeID: NodeIDFor(r.ID), Resumed: wasPaused, Reused: !wasPaused, MemoryLost: memoryLost}
	if berr := s.bootstrap(ctx, req, started); berr != nil {
		if wasPaused {
			s.cleanupFailedPausedResume(started.Row, e, berr.Error(), ctx.Err() == nil && r.UseCount == 0)
		}
		return nil, berr
	}
	return started, nil
}

func (s *Service) markAgent(ctx context.Context, st *Started, started bool) error {
	if st.forCopy || st.Row.AgentConnectedAt != nil && !started {
		return nil
	}
	now := s.now()
	row, err := s.forceTransition(ctx, st.Row.ID, "", db.CloudSandboxPatch{AgentConnectedAt: timepp(&now), NodeID: strp(st.NodeID)},
		&db.CloudEventRow{Type: protocol.CloudEventAgentConnected, Data: map[string]any{"restarted": st.RestartedAgent}})
	if err == nil {
		st.Row = row
	}
	return nil
}

func (s *Service) waitAgent(ctx context.Context, nodeID string, d time.Duration) bool {
	if s.nodes == nil {
		return true
	}
	deadline := time.Now().Add(d)
	for {
		if s.nodes.Connected(nodeID) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// AgentDisconnected records that a sandbox's daemon dropped (node hub callback).
func (s *Service) AgentDisconnected(ctx context.Context, nodeID string) {
	id := SandboxIDFromNode(nodeID)
	if id == "" {
		return
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.AgentConnectedAt == nil {
		return
	}
	_, _ = s.forceTransition(ctx, id, "", db.CloudSandboxPatch{AgentConnectedAt: nilTime()}, &db.CloudEventRow{Type: protocol.CloudEventAgentDisconnected})
}

// ensureWorkspaceDir ensures /workspace exists and is writable by the sandbox user on bare
// templates when interactive wake skips full agent bootstrap.
func (s *Service) ensureWorkspaceDir(ctx context.Context, st *Started) error {
	e := s.entry(st.Row.ServiceID)
	if s.noPrepare || e == nil || e.driver == nil || e.driver.Capabilities().Isolation == IsolationNone {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, ExecSpec{
		Cmd:     []string{"/bin/bash", "-c", `u=$(getent passwd 1000 | cut -d: -f1 || true); [ -n "$u" ] || u=user; mkdir -p /workspace && chown "$u:$u" /workspace 2>/dev/null || true`},
		User:    "root",
		Cwd:     "/",
		Timeout: 20 * time.Second,
	})
	return err
}
