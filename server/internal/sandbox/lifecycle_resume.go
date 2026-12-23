package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	wasPaused := r.State == protocol.CloudSandboxPaused || r.State == protocol.CloudSandboxResuming
	if wasPaused {
		if !s.hasDisk(e, wakeDiskFloor) {
			return nil, &GateError{Code: protocol.CloudErrFull, RequestID: r.RequestID, SandboxID: r.ID, Err: ErrCloudFull, transient: true}
		}
		if req.TurnID == "" {
			if err := admit(); err != nil {
				return nil, err
			}
		}
		outcome, err := s.db.AdmitResumeCloudSandbox(ctx, r.ID, r.StateVersion, r.WorkspaceID, r.ServiceID, s.limitsFor(r.OwnerUserID), e.row.MaxRunning,
			db.CloudEventRow{Type: protocol.CloudEventResuming, ActorKind: protocol.CloudActorTurn, TurnID: req.TurnID})
		if err != nil {
			return nil, heldStart(err, r)
		}
		if outcome.RefusedCode != "" {
			var aerr error
			switch {
			case outcome.ServiceLimit > 0: // all of them together, not this workspace
				s.logSandbox(outcome.Row, "no wake: %d of %d are running on the service", outcome.ServiceCount, outcome.ServiceLimit)
				aerr, outcome.RefusedCode = ErrCloudFull, protocol.CloudErrFull
			case outcome.RefusedCode == protocol.CloudErrKeptLimitReached:
				aerr = fmt.Errorf("%w: %s", ErrKeptLimit, outcome.RefusedText)
			default:
				aerr = fmt.Errorf("%w: %d of %d are running", ErrLimitReached, outcome.WorkspaceCount, s.cfg.MaxRunning)
			}
			req.progress(protocol.SandboxStageFailed, aerr.Error(), &outcome.Row)
			return nil, gateErr(outcome.RefusedCode, outcome.Row, aerr)
		}
		r = outcome.Row
		s.emit(r)
		req.progress(protocol.SandboxStageResuming, "Resuming sandbox", &r)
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
	connectTTL := s.cfg.TurnLeaseTTL
	if !wasPaused {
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
	conn, info, res, err := e.driver.Connect(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, connectTTL)
	cancel()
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
	if wasPaused {
		patch.ExpiresAt = timepp(&expires)
		patch.BumpExecution = true
		patch.Op = &r.OpSeq
		patch.LastRunningAt = &now
		mode := "restore"
		if r.PauseMode == "filesystem" || !e.driver.Capabilities().MemoryPause {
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
	started := &Started{Row: r, Conn: conn, NodeID: NodeIDFor(r.ID), Resumed: wasPaused, Reused: !wasPaused}
	if berr := s.bootstrap(ctx, req, started); berr != nil {
		if wasPaused {
			s.cleanupFailedPausedResume(r, e, berr.Error(), ctx.Err() == nil && r.UseCount == 0)
		}
		return nil, berr
	}
	return started, nil
}

// bootstrap makes sure the daemon inside is connected: start it (fresh sandbox or a resume that
// lost processes) and wait for it to register.
func (s *Service) bootstrap(ctx context.Context, req StartRequest, st *Started) error {
	if req.SkipAgentBootstrap {
		return s.ensureWorkspaceDir(ctx, st)
	}
	nodeID := st.NodeID
	two := s.mayHaveTwoAgents(ctx, st) // then a connected one says nothing: start over with one
	if !two && s.nodes != nil && s.nodes.Connected(nodeID) {
		return s.markAgent(ctx, st, false)
	}
	// With a memory resume the daemon is running and reconnects on its own; give it a moment.
	if !two && st.Resumed {
		if s.waitAgent(ctx, nodeID, 8*time.Second) {
			return s.markAgent(ctx, st, false)
		}
	}
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return gateErr(protocol.CloudErrUnavailable, st.Row, errors.New(s.serviceProblem(e)))
	}
	req.progress(protocol.SandboxStageConnecting, "Starting the agent", &st.Row)
	if err := s.prepare(ctx, st, e); err != nil {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventAgentDisconnected, Data: map[string]any{"error": "prepare: " + err.Error()}})
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, fmt.Errorf("%w: prepare: %v", ErrStartFailed, err))
	}
	env := map[string]string{
		"TON618_SERVER_WS":     s.serverWS,
		"TON618_NODE_ID":       nodeID,
		"TON618_SANDBOX_ID":    st.Row.ID,
		"TON618_REQUEST_ID":    st.Row.RequestID,
		"TON618_WORKSPACE_ID":  st.Row.WorkspaceID,
		"TON618_NO_SELFUPDATE": "1", // sandbox daemons never self-update; the template pins them
	}
	if s.tokens != nil {
		if err := s.endEarlierAgent(ctx, st, e); err != nil {
			return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, err)
		}
		tok, err := s.tokens.IssueSandboxNodeToken(ctx, st.Row.WorkspaceID, nodeID, st.Row.ID, int64(st.Row.ExecutionSeq), s.cfg.PausedRetention+s.cfg.MaxRun)
		if err != nil {
			return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, fmt.Errorf("issue node token: %w", err))
		}
		env["TON618_NODE_TOKEN"] = tok
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, ExecSpec{Cmd: s.daemonCmd, Env: env, Background: true, Cwd: "/workspace"})
	cancel()
	if err != nil || res.ExitCode != 0 {
		msg := "exec failed"
		if err != nil {
			msg = err.Error()
		} else if strings.TrimSpace(res.Stderr) != "" {
			msg = strings.TrimSpace(res.Stderr)
		}
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventAgentDisconnected, Data: map[string]any{"error": "start agent: " + msg}})
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, fmt.Errorf("%w: start agent: %s", ErrStartFailed, msg))
	}
	if st.Resumed {
		st.RestartedAgent = true
	}
	if s.nodes != nil && !s.waitAgent(ctx, nodeID, s.cfg.AgentWait) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventAgentDisconnected,
			Data: map[string]any{"error": "the agent did not connect within " + s.cfg.AgentWait.String()}})
		return gateErr(protocol.CloudErrSandboxStartFailed, st.Row, ErrAgentTimeout)
	}
	return s.markAgent(ctx, st, true)
}

func (s *Service) markAgent(ctx context.Context, st *Started, started bool) error {
	if st.Row.AgentConnectedAt != nil && !started {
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
