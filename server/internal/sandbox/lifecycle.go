package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// StartRequest asks for a thread's sandbox (the turn gate) or a prebuild sandbox.
type StartRequest struct {
	WorkspaceID string
	OwnerUserID string
	ThreadID    string // "" for prebuilds
	ProjectID   string
	TurnID      string
	Kind        protocol.CloudSandboxKind
	Size        string // "" = project's or default
	// Repo / Branch / DefaultBranch drive the snapshot lookup (thread branch, then default).
	Repo          string
	Branch        string
	DefaultBranch string
	// NoSnapshot forces a start from the template (prebuilds, broken-snapshot fallback).
	NoSnapshot bool
	// snapshot pins the snapshot to start from (the smoke; normal starts look it up by git key).
	snapshot *db.CloudSnapshotRow
	// Progress receives stage updates for the transcript.
	Progress func(stage, message string, sb *db.CloudSandboxRow)
	// SkipAgentBootstrap skips starting/waiting for the ton618-daemon over /ws/nodes (used by
	// interactive wakes when the server has no inbound URL sandboxes can dial, e.g. local dev).
	SkipAgentBootstrap bool
}

// Started is a ready sandbox: connected, daemon registered.
type Started struct {
	Row      db.CloudSandboxRow
	Conn     Conn
	NodeID   string
	Resumed  bool
	Snapshot *db.CloudSnapshotRow // the snapshot it started from (nil = template)
	// SnapshotUnavailable: a snapshot existed but could not be used (evicted/broken).
	SnapshotUnavailable bool
	// RestartedAgent: the daemon had to be started again (filesystem-only resume).
	RestartedAgent bool
	// Reused: the sandbox was already running (a later turn on the same sandbox).
	Reused bool
}

func (r *StartRequest) progress(stage, msg string, sb *db.CloudSandboxRow) {
	if r.Progress != nil {
		r.Progress(stage, msg, sb)
	}
}

func gateErr(code string, r db.CloudSandboxRow, err error) error {
	return &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: err}
}

// Ensure returns a ready sandbox for the thread: its live one (resumed if paused) or a new one.
// It never runs concurrently for one thread (the coordinator runs one turn at a time).
func (s *Service) Ensure(ctx context.Context, req StartRequest) (*Started, error) {
	if !s.Enabled() {
		return nil, &GateError{Code: protocol.CloudErrUnavailable, Err: ErrCloudOff}
	}
	if s.serverWS == "" && !req.SkipAgentBootstrap {
		return nil, &GateError{Code: protocol.CloudErrUnavailable, Err: ErrNoServerURL}
	}
	if req.Kind == "" {
		req.Kind = protocol.CloudSandboxKindThread
	}
	if req.ThreadID != "" && req.Kind == protocol.CloudSandboxKindThread {
		live, err := s.db.GetLiveThreadSandbox(ctx, req.ThreadID)
		if err == nil {
			started, rerr := s.resume(ctx, req, live)
			if rerr == nil {
				return started, nil
			}
			var ge *GateError
			if errors.As(rerr, &ge) && (ge.Code != protocol.CloudErrUnavailable || ge.transient) {
				return nil, rerr
			}
			// Its service is down or the sandbox is gone: end it (moved) and start fresh elsewhere.
			s.logSandbox(live, "unusable (%v); starting a fresh sandbox", rerr)
			req.progress(protocol.SandboxStageUnavailable, "Sandbox unavailable · starting a fresh one", &live)
			s.retire(ctx, live, protocol.CloudEndMoved, rerr.Error())
		} else if !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
	}
	return s.create(ctx, req)
}

// retire marks a sandbox ended without waiting for its service (it may be down); the
// reconciler kills it at the provider once the service is back (orphan GC by scope).
func (s *Service) retire(ctx context.Context, r db.CloudSandboxRow, reason, detail string) {
	end := s.now()
	_, err := s.forceTransition(ctx, r.ID, protocol.CloudSandboxKilled,
		db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, BusyHolder: strp(""), Error: strp(detail)},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, Reason: reason, ActorKind: protocol.CloudActorSystem, Data: map[string]any{"detail": detail}})
	if err != nil {
		s.logSandbox(r, "retire: %v", err)
	}
	s.releaseLease(r.ID)
	s.dropConn(r.ID)
	if s.tokens != nil {
		_ = s.tokens.RevokeNodeTokens(ctx, NodeIDFor(r.ID))
	}
	// Best effort: kill at the provider now when it is reachable.
	if e := s.entry(r.ServiceID); e != nil && e.driver != nil && r.ProviderRef != "" && s.reachable(e, s.now()) {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, _ = e.driver.Kill(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	}
}

// admit runs credit and concurrency admission (self = the sandbox being admitted, not counted).
func (s *Service) admit(ctx context.Context, workspaceID, self string) (code string, err error) {
	if ok, c, msg := s.billing.AdmitSandbox(ctx, workspaceID); !ok {
		if c == "" {
			c = protocol.CloudErrOutOfCredits
		}
		if msg == "" {
			msg = ErrOutOfCredits.Error()
		}
		return c, fmt.Errorf("%w: %s", ErrOutOfCredits, msg)
	}
	if s.cfg.MaxRunning > 0 {
		n, err := s.db.CountRunningCloudSandboxes(ctx, workspaceID, self)
		if err != nil {
			return protocol.CloudErrUnavailable, err
		}
		if n >= s.cfg.MaxRunning {
			return protocol.CloudErrLimitReached, fmt.Errorf("%w: %d of %d are running", ErrLimitReached, n, s.cfg.MaxRunning)
		}
	}
	return "", nil
}

// lookupSnapshot finds the snapshot a new sandbox should start from: the thread's branch, then
// the repo's default branch. A non-ready row is skipped.
func (s *Service) lookupSnapshot(ctx context.Context, req StartRequest) *db.CloudSnapshotRow {
	if req.snapshot != nil {
		return req.snapshot
	}
	if req.NoSnapshot || req.Repo == "" {
		return nil
	}
	try := func(branch string) *db.CloudSnapshotRow {
		if branch == "" {
			return nil
		}
		row, err := s.db.GetCloudSnapshotByKey(ctx, req.WorkspaceID, req.Repo, branch)
		if err != nil || row.SnapshotRef == "" {
			return nil
		}
		if e := s.entry(row.ServiceID); e == nil || e.driver == nil {
			return nil
		}
		return &row
	}
	if r := try(req.Branch); r != nil {
		return r
	}
	if req.DefaultBranch != req.Branch {
		return try(req.DefaultBranch)
	}
	return nil
}

// create admits, inserts the record and tries services in order until one creates the sandbox.
func (s *Service) create(ctx context.Context, req StartRequest) (*Started, error) {
	sizeID := req.Size
	if sizeID == "" {
		sizeID = s.cfg.DefaultSize
	}
	snap := s.lookupSnapshot(ctx, req)
	startedFrom := "template"
	snapRef := ""
	if snap != nil {
		startedFrom, snapRef = "snapshot", snap.SnapshotRef
	}
	row := db.CloudSandboxRow{
		ID: NewSandboxID(), RequestID: NewRequestID(), WorkspaceID: req.WorkspaceID, OwnerUserID: req.OwnerUserID,
		Kind: string(req.Kind), ThreadID: req.ThreadID, ProjectID: req.ProjectID, FirstTurnID: req.TurnID, Size: sizeID,
		StartedFrom: startedFrom, SnapshotRef: snapRef, RequestedAt: s.now(),
	}
	actor := protocol.CloudActorTurn
	if req.Kind == protocol.CloudSandboxKindPrebuild {
		actor = protocol.CloudActorSystem
	}
	created, err := s.db.CreateCloudSandbox(ctx, row, db.CloudEventRow{Type: protocol.CloudEventRequested, ToState: string(protocol.CloudSandboxRequested),
		ActorKind: actor, ActorID: req.OwnerUserID, TurnID: req.TurnID, Data: map[string]any{"size": sizeID, "started_from": startedFrom}})
	if err != nil {
		if errors.Is(err, db.ErrCloudThreadBusy) {
			// A concurrent start made one; use it.
			if live, lerr := s.db.GetLiveThreadSandbox(ctx, req.ThreadID); lerr == nil {
				return s.resume(ctx, req, live)
			}
		}
		return nil, err
	}
	row = created
	s.emit(row)
	req.progress(protocol.SandboxStageRequesting, "Requesting sandbox", &row)

	// Admission.
	if code, aerr := s.admit(ctx, req.WorkspaceID, row.ID); aerr != nil {
		end := s.now()
		reason := code
		row, _ = s.transition(ctx, row, protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, Error: strp(aerr.Error())},
			&db.CloudEventRow{Type: protocol.CloudEventAdmissionRefused, Reason: reason, Data: map[string]any{"error": aerr.Error()}})
		s.logSandbox(row, "admission refused: %v", aerr)
		req.progress(protocol.SandboxStageFailed, aerr.Error(), &row)
		return nil, gateErr(code, row, aerr)
	}

	// Candidate services: the snapshot's first (affinity), then by priority.
	prefer := ""
	if snap != nil {
		prefer = snap.ServiceID
	}
	cands := s.orderedCandidates(ctx, prefer)
	if len(cands) == 0 {
		end := s.now()
		reason := protocol.CloudEndProviderUnavailable
		row, _ = s.transition(ctx, row, protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, Error: strp(ErrNoService.Error())},
			&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, Data: map[string]any{"error": ErrNoService.Error()}})
		req.progress(protocol.SandboxStageFailed, ErrNoService.Error(), &row)
		return nil, gateErr(protocol.CloudErrUnavailable, row, ErrNoService)
	}
	row, err = s.transition(ctx, row, protocol.CloudSandboxCreating, db.CloudSandboxPatch{}, &db.CloudEventRow{Type: protocol.CloudEventCreating,
		Data: map[string]any{"started_from": startedFrom, "snapshot_ref": snapRef}})
	if err != nil {
		return nil, err
	}
	req.progress(protocol.SandboxStageStarting, "Starting sandbox", &row)

	var lastErr error
	var errs []string
	attempt := 0
	snapshotUnavailable := false
	for _, e := range cands {
		attempt++
		size, ok := s.sizeFor(e, sizeID)
		if !ok {
			size, _ = s.cfg.SizeByID(s.cfg.DefaultSize)
		}
		spec := CreateSpec{
			Key: row.ID + fmt.Sprintf("-%d", attempt), Template: firstNonEmpty(size.Template, s.serviceTemplate(e)), Size: size,
			Timeout: s.cfg.TurnLeaseTTL, OnTimeout: s.timeoutAction(e), PausedRetention: s.cfg.PausedRetention,
			Metadata: map[string]string{"ton618.scope": s.scope, "ton618.sandbox": row.ID, "ton618.workspace": row.WorkspaceID,
				"ton618.thread": row.ThreadID, "ton618.request": row.RequestID},
		}
		usedSnapshot := snap != nil && snap.ServiceID == e.row.ID
		if usedSnapshot {
			spec.FromSnapshot = snap.SnapshotRef
		}
		cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		conn, info, res, cerr := e.driver.Create(cctx, CallMeta{RequestID: row.RequestID}, spec)
		cancel()
		if cerr != nil && usedSnapshot && errors.Is(cerr, ErrNotFound) {
			// The service evicted the snapshot: mark it missing, retry this service from the template.
			snapshotUnavailable = true
			_ = s.db.MarkCloudSnapshotMissing(ctx, snap.ID, "the service no longer has this snapshot")
			s.snapshotChanged(ctx, snap.ID, false)
			if snap.IsDefaultBranch {
				s.QueuePrebuild(ctx, req.ProjectID, snap.ID, protocol.CloudTriggerBroken)
			}
			_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: row.ID, Type: protocol.CloudEventCreateAttemptFailed, ActorKind: protocol.CloudActorProvider,
				ServiceID: e.row.ID, ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(cerr), res.ProviderRequestID),
				Data: map[string]any{"error": "snapshot missing: " + cerr.Error(), "retryable": true, "attempt": attempt, "snapshot_ref": snap.SnapshotRef}})
			spec.FromSnapshot = ""
			snap, startedFrom, usedSnapshot = nil, "template", false
			attempt++
			spec.Key = row.ID + fmt.Sprintf("-%d", attempt)
			cctx, cancel = context.WithTimeout(ctx, 3*time.Minute)
			conn, info, res, cerr = e.driver.Create(cctx, CallMeta{RequestID: row.RequestID}, spec)
			cancel()
		}
		if cerr != nil {
			lastErr = cerr
			retryable := errors.Is(cerr, ErrRetryable) || errors.Is(cerr, ErrAuth) || errors.Is(cerr, ErrUnsupported)
			errs = append(errs, e.row.Name+": "+cerr.Error())
			_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: row.ID, Type: protocol.CloudEventCreateAttemptFailed, ActorKind: protocol.CloudActorProvider,
				ServiceID: e.row.ID, ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(cerr), res.ProviderRequestID),
				Data: map[string]any{"error": cerr.Error(), "retryable": retryable, "attempt": attempt}})
			s.logSandbox(row, "create on %s failed (attempt %d, retryable=%v): %v", e.row.ID, attempt, retryable, cerr)
			s.recordCallFailure(ctx, e, cerr)
			if !retryable {
				break
			}
			continue
		}
		// Created.
		now := s.now()
		expires := now.Add(s.cfg.TurnLeaseTTL)
		patch := db.CloudSandboxPatch{ServiceID: strp(e.row.ID), Provider: strp(e.row.Provider), ProviderRef: strp(conn.Ref),
			ProviderDomain: strp(conn.Domain), AccessToken: strp(conn.AccessToken), Template: strp(firstNonEmpty(info.Template, spec.Template)),
			StartedFrom: strp(startedFrom), SnapshotRef: strp(spec.FromSnapshot), AgentVersion: strp(info.AgentVersion),
			VCPU: intp(firstPositive(info.VCPU, size.VCPU)), MemoryMB: intp(firstPositive(info.MemoryMB, size.MemoryMB)), DiskMB: intp(firstPositive(info.DiskMB, size.DiskMB)),
			StartedAt: &now, LastRunningAt: &now, ExpiresAt: timepp(&expires), BumpExecution: true, Attempts: intp(attempt), Unavailable: boolp(false)}
		data := map[string]any{"attempt": attempt, "started_from": startedFrom, "template": spec.Template, "vcpu": size.VCPU, "memory_mb": size.MemoryMB}
		if spec.FromSnapshot != "" {
			data["snapshot_ref"] = spec.FromSnapshot
		}
		if snapshotUnavailable {
			data["snapshot_unavailable"] = true
		}
		row, err = s.transition(ctx, row, protocol.CloudSandboxRunning, patch, &db.CloudEventRow{Type: protocol.CloudEventCreated, ActorKind: protocol.CloudActorProvider,
			ServiceID: e.row.ID, ProviderRequestID: res.ProviderRequestID, Data: data})
		if err != nil {
			// Our row moved under us (killed concurrently): don't leak the provider sandbox.
			_, _ = e.driver.Kill(context.Background(), CallMeta{RequestID: row.RequestID}, conn.Ref)
			return nil, err
		}
		_ = s.db.SetCloudSandboxMetered(ctx, row.ID, now)
		s.setConn(row.ID, conn)
		if usedSnapshot && snap != nil {
			_ = s.db.TouchCloudSnapshot(ctx, snap.ID, now)
			s.snapshotChanged(ctx, snap.ID, false)
		}
		s.logSandbox(row, "created on %s (%s) from %s", e.row.ID, conn.Ref, startedFrom)
		started := &Started{Row: row, Conn: conn, NodeID: NodeIDFor(row.ID), Snapshot: snap, SnapshotUnavailable: snapshotUnavailable}
		if err := s.bootstrap(ctx, req, started); err != nil {
			return nil, err
		}
		return started, nil
	}
	// Every candidate failed.
	end := s.now()
	reason := protocol.CloudEndCreateFailed
	msg := "Every service refused the sandbox"
	if len(errs) == 1 {
		msg = "Couldn't start the sandbox"
	}
	if len(errs) > 0 {
		msg += ": " + strings.Join(errs, "; ")
	}
	row, _ = s.transition(ctx, row, protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, Error: strp(msg), Attempts: intp(attempt)},
		&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, Data: map[string]any{"error": msg, "attempts": attempt}})
	req.progress(protocol.SandboxStageFailed, msg, &row)
	if lastErr == nil {
		lastErr = ErrStartFailed
	}
	return nil, gateErr(protocol.CloudErrSandboxStartFailed, row, fmt.Errorf("%w: %s", ErrStartFailed, msg))
}

func firstPositive(v ...int) int {
	for _, n := range v {
		if n > 0 {
			return n
		}
	}
	return 0
}

func (s *Service) serviceTemplate(e *svcEntry) string {
	if e != nil && e.row.Provider == string(ProviderE2B) {
		var c protocol.CloudServiceE2BConfig
		_ = jsonUnmarshal(e.row.Config, &c)
		if c.Template != "" {
			return c.Template
		}
	}
	return s.cfg.Template
}

// timeoutAction is what the provider does at the TTL for a service.
func (s *Service) timeoutAction(e *svcEntry) TimeoutAction {
	if s.cfg.IdleAction == OnTimeoutKill || e.driver == nil || !e.driver.Capabilities().Pause {
		return OnTimeoutKill
	}
	return OnTimeoutPause
}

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
	switch r.State {
	case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating:
		// A create left half-way (server restart): give up on it and start fresh.
		return nil, gateErr(protocol.CloudErrUnavailable, r, errors.New("a previous start did not finish"))
	case protocol.CloudSandboxKilling:
		return nil, gateErr(protocol.CloudErrUnavailable, r, errors.New("the sandbox is ending"))
	}
	if code, aerr := s.admit(ctx, r.WorkspaceID, r.ID); aerr != nil && r.State != protocol.CloudSandboxRunning {
		req.progress(protocol.SandboxStageFailed, aerr.Error(), &r)
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventAdmissionRefused, Reason: code, Data: map[string]any{"error": aerr.Error()}})
		return nil, gateErr(code, r, aerr)
	}
	wasPaused := r.State == protocol.CloudSandboxPaused || r.State == protocol.CloudSandboxPausing
	if wasPaused {
		var err error
		r, err = s.transition(ctx, r, protocol.CloudSandboxResuming, db.CloudSandboxPatch{}, &db.CloudEventRow{Type: protocol.CloudEventResuming, ActorKind: protocol.CloudActorTurn, TurnID: req.TurnID})
		if err != nil {
			return nil, err
		}
		req.progress(protocol.SandboxStageResuming, "Resuming sandbox", &r)
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	t0 := s.now()
	conn, info, res, err := e.driver.Connect(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, s.cfg.TurnLeaseTTL)
	cancel()
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		if errors.Is(err, ErrNotFound) {
			end := s.now()
			reason := protocol.CloudEndLost
			r, _ = s.forceTransition(ctx, r.ID, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &end, EndReason: &reason, BusyHolder: strp("")},
				&db.CloudEventRow{Type: protocol.CloudEventKilled, Reason: reason, ActorKind: protocol.CloudActorProvider, ProviderRequestID: res.ProviderRequestID,
					Data: map[string]any{"error": err.Error()}})
			return nil, gateErr(protocol.CloudErrUnavailable, r, err)
		}
		if wasPaused {
			r, _ = s.forceTransition(ctx, r.ID, protocol.CloudSandboxPaused, db.CloudSandboxPatch{}, nil)
		}
		// A transient failure (timeout, 5xx) leaves the sandbox as it was: the turn fails with
		// the request id and the next message tries again. Only a gone sandbox or an
		// unreachable service retires it.
		return nil, &GateError{Code: protocol.CloudErrSandboxStartFailed, RequestID: r.RequestID, SandboxID: r.ID, Err: fmt.Errorf("resume: %w", err), transient: true}
	}
	now = s.now()
	expires := now.Add(s.cfg.TurnLeaseTTL)
	patch := db.CloudSandboxPatch{AccessToken: strp(conn.AccessToken), ExpiresAt: timepp(&expires), PausedAt: nilTime(), Unavailable: boolp(false)}
	if conn.Domain != "" {
		patch.ProviderDomain = strp(conn.Domain)
	}
	if wasPaused {
		patch.BumpExecution = true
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
		r, err = s.transition(ctx, r, "", patch, nil)
	}
	if err != nil {
		return nil, err
	}
	s.setConn(r.ID, conn)
	started := &Started{Row: r, Conn: conn, NodeID: NodeIDFor(r.ID), Resumed: wasPaused, Reused: !wasPaused}
	if err := s.bootstrap(ctx, req, started); err != nil {
		return nil, err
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
	if s.nodes != nil && s.nodes.Connected(nodeID) {
		return s.markAgent(ctx, st, false)
	}
	// With a memory resume the daemon is running and reconnects on its own; give it a moment.
	if st.Resumed {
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

// --- turn lease ---

type lease struct {
	s       *Service
	id      string
	holder  string
	once    sync.Once
	stopped chan struct{}
}

func (l *lease) stopHeartbeat() {
	l.once.Do(func() { close(l.stopped) })
}

// Hold marks the sandbox busy for holder (a turn id) and keeps the provider TTL refreshed
// until Release. If ton618 dies, the provider pauses (or kills) the sandbox on its own within
// TurnLeaseTTL.
func (s *Service) Hold(ctx context.Context, st *Started, holder, turnID string) (release func(context.Context)) {
	now := s.now()
	row, err := s.forceTransition(ctx, st.Row.ID, "", db.CloudSandboxPatch{BusyHolder: strp(holder), LastActiveAt: &now}, nil)
	if err == nil {
		st.Row = row
	}
	if turnID != "" {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: st.Row.ID, Type: protocol.CloudEventTurnStarted, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
	}
	l := &lease{s: s, id: st.Row.ID, holder: holder, stopped: make(chan struct{})}
	s.mu.Lock()
	if old := s.leases[st.Row.ID]; old != nil {
		old.stopHeartbeat()
	}
	s.leases[st.Row.ID] = l
	s.mu.Unlock()
	go l.heartbeat(st.Row.RequestID)
	return func(ctx context.Context) { s.release(ctx, l, turnID) }
}

func (l *lease) heartbeat(requestID string) {
	t := time.NewTicker(l.s.cfg.TurnLeaseHeartbeat)
	defer t.Stop()
	for {
		select {
		case <-l.stopped:
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			r, err := l.s.db.GetCloudSandbox(ctx, l.id)
			if err != nil || r.State != protocol.CloudSandboxRunning {
				cancel()
				return
			}
			if e := l.s.entry(r.ServiceID); e != nil && e.driver != nil {
				if _, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: requestID}, r.ProviderRef, l.s.cfg.TurnLeaseTTL); err == nil {
					// Broadcast the new deadline: the footer's "Ends in" follows the keep-alive
					// (TON-209; it used to be written silently and the popover froze).
					exp := l.s.now().Add(l.s.cfg.TurnLeaseTTL)
					_, _ = l.s.forceTransition(ctx, l.id, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp)}, nil)
				} else {
					l.s.logSandbox(r, "heartbeat: %v", err)
					l.s.recordCallFailure(ctx, e, err)
				}
			}
			cancel()
		}
	}
}

func (s *Service) release(ctx context.Context, l *lease, turnID string) {
	l.stopHeartbeat()
	s.mu.Lock()
	if s.leases[l.id] == l {
		delete(s.leases, l.id)
	}
	s.mu.Unlock()
	r, err := s.db.GetCloudSandbox(ctx, l.id)
	if err != nil {
		return
	}
	now := s.now()
	patch := db.CloudSandboxPatch{BusyHolder: strp(""), LastActiveAt: &now}
	if r.State == protocol.CloudSandboxRunning {
		// The idle timer starts now. ton618 acts at IdleAfter (the reconciler saves uncommitted
		// work as a WIP commit, then kills or pauses); the provider's own timeout is set a
		// grace period later, so it only acts when ton618 could not (server down).
		if e := s.entry(r.ServiceID); e != nil && e.driver != nil && s.reachable(e, now) {
			if _, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, s.cfg.IdleAfter+s.idleGrace()); err != nil {
				s.logSandbox(r, "set idle timeout: %v", err)
			}
		}
		exp := now.Add(s.cfg.IdleAfter)
		patch.ExpiresAt = timepp(&exp)
	}
	_, _ = s.forceTransition(ctx, r.ID, "", patch, nil)
	if turnID != "" {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventTurnEnded, ActorKind: protocol.CloudActorTurn, TurnID: turnID})
	}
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

// --- explicit actions (user / admin / policy) ---

// Actor identifies who asked for an action.
type Actor struct {
	Kind string // user | policy | system
	ID   string
}

// Pause pauses a running sandbox (filesystem or memory, as the service supports).
func (s *Service) Pause(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return r, errors.New(s.serviceProblem(e))
	}
	if !e.driver.Capabilities().Pause {
		return s.Kill(ctx, id, actor, protocol.CloudEndIdle)
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	r, err = s.transition(ctx, r, protocol.CloudSandboxPausing, db.CloudSandboxPatch{}, &db.CloudEventRow{Type: protocol.CloudEventPausing, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		return r, err
	}
	s.releaseLease(id)
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	pr, res, perr := e.driver.Pause(cctx, CallMeta{RequestID: reqID}, r.ProviderRef)
	cancel()
	if perr != nil {
		r, _ = s.forceTransition(ctx, id, protocol.CloudSandboxRunning, db.CloudSandboxPatch{},
			&db.CloudEventRow{Type: protocol.CloudEventPauseRefused, ActorKind: protocol.CloudActorProvider, RequestID: reqID,
				ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(perr), res.ProviderRequestID), Data: map[string]any{"error": perr.Error()}})
		s.recordCallFailure(ctx, e, perr)
		return r, perr
	}
	return s.markPaused(ctx, r.ID, pr.Mode, actor, reason, reqID, res.ProviderRequestID)
}

// markPaused records a finished pause (ours, or the provider's own auto-pause seen by the
// reconciler) and meters the run.
func (s *Service) markPaused(ctx context.Context, id, mode string, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	now := s.now()
	runMS := int64(0)
	if r.LastRunningAt != nil {
		runMS = now.Sub(*r.LastRunningAt).Milliseconds()
	}
	s.meter(ctx, r, now)
	exp := now.Add(s.cfg.PausedRetention)
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxPaused, db.CloudSandboxPatch{PauseMode: strp(mode), PausedAt: timepp(&now), ExpiresAt: timepp(&exp),
		BusyHolder: strp(""), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventPaused, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, ProviderRequestID: provReq,
			Data: map[string]any{"pause_mode": mode, "run_ms": runMS, "vcpu": r.VCPU, "memory_mb": r.MemoryMB}})
	s.dropConn(id)
	return r, err
}

// Kill ends a sandbox for good.
func (s *Service) Kill(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State.Terminal() {
		return r, nil
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	s.releaseLease(id)
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxKilling, db.CloudSandboxPatch{}, &db.CloudEventRow{Type: protocol.CloudEventKilling, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		return r, err
	}
	e := s.entry(r.ServiceID)
	var provReq string
	if e != nil && e.driver != nil && r.ProviderRef != "" {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		res, kerr := e.driver.Kill(cctx, CallMeta{RequestID: reqID}, r.ProviderRef)
		cancel()
		provReq = res.ProviderRequestID
		if kerr != nil {
			// Stay in killing; the reconciler drives it again.
			s.logSandbox(r, "kill: %v", kerr)
			s.recordCallFailure(ctx, e, kerr)
			return r, kerr
		}
	}
	return s.markKilled(ctx, id, reason, actor, reqID, provReq)
}

func (s *Service) markKilled(ctx context.Context, id, reason string, actor Actor, reqID, provReq string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	now := s.now()
	if r.State == protocol.CloudSandboxRunning || r.State == protocol.CloudSandboxKilling {
		s.meter(ctx, r, now)
	}
	runMS := int64(0)
	if r.LastRunningAt != nil && (r.State == protocol.CloudSandboxRunning || r.State == protocol.CloudSandboxKilling) {
		runMS = now.Sub(*r.LastRunningAt).Milliseconds()
	}
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &now, EndReason: strp(reason), BusyHolder: strp(""), ExpiresAt: nilTime(), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, ActorKind: actorOr(actor.Kind, protocol.CloudActorProvider), ActorID: actor.ID, Reason: reason,
			RequestID: reqID, ProviderRequestID: provReq, Data: map[string]any{"run_ms": runMS}})
	s.dropConn(id)
	if s.tokens != nil {
		_ = s.tokens.RevokeNodeTokens(ctx, NodeIDFor(id))
	}
	s.logSandbox(r, "killed (%s)", reason)
	return r, err
}

func actorOr(a, def string) string {
	if a == "" {
		return def
	}
	return a
}

// Resume resumes a paused sandbox on request (user action; turns resume through Ensure).
func (s *Service) Resume(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State == protocol.CloudSandboxRunning {
		return r, nil
	}
	if r.State != protocol.CloudSandboxPaused {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID}, r)
	if err != nil {
		return r, err
	}
	// Not held by a turn: start the idle clock now.
	now := s.now()
	if e := s.entry(st.Row.ServiceID); e != nil && e.driver != nil {
		_, _ = e.driver.SetTimeout(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Row.ProviderRef, s.cfg.IdleAfter)
	}
	exp := now.Add(s.cfg.IdleAfter)
	return s.forceTransition(ctx, id, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp), LastActiveAt: &now}, nil)
}

// Extend restarts a running sandbox's idle timer `minutes` from now (user action).
func (s *Service) Extend(ctx context.Context, id string, minutes int, actor Actor) (db.CloudSandboxRow, error) {
	if minutes < 1 || minutes > 240 {
		return db.CloudSandboxRow{}, errors.New("minutes must be 1..240")
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	d := time.Duration(minutes) * time.Minute
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		if left := s.cfg.MaxRun - s.now().Sub(*r.LastRunningAt); left < d {
			d = left
		}
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return r, errors.New(s.serviceProblem(e))
	}
	reqID := NewRequestID()
	res, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: reqID}, r.ProviderRef, d)
	if err != nil {
		return r, err
	}
	exp := s.now().Add(d)
	return s.forceTransition(ctx, id, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp)}, &db.CloudEventRow{Type: protocol.CloudEventExtended,
		ActorKind: actor.Kind, ActorID: actor.ID, RequestID: reqID, ProviderRequestID: res.ProviderRequestID,
		Data: map[string]any{"set_timeout": exp.UTC().Format(time.RFC3339), "minutes": minutes}})
}

// EndThread ends a thread's live sandbox (thread deleted, archived, or moved to a device).
// A running sandbox first saves uncommitted work as a WIP commit on the thread's branch (moved,
// archived); a deleted thread has nowhere to keep it.
func (s *Service) EndThread(ctx context.Context, threadID, reason string) {
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return
	}
	if reason != protocol.CloudEndThreadDeleted {
		s.saveWorkBeforeKill(ctx, live)
	}
	if _, err := s.Kill(ctx, live.ID, Actor{Kind: protocol.CloudActorSystem}, reason); err != nil {
		s.logSandbox(live, "end thread: %v", err)
	}
}

// Exec runs a command in a sandbox (prebuild setup, checkout helpers).
func (s *Service) Exec(ctx context.Context, st *Started, spec ExecSpec) (ExecResult, error) {
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil {
		return ExecResult{}, errors.New(s.serviceProblem(e))
	}
	return e.driver.Exec(ctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn, spec)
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

// startIdleClock sets the provider and DB idle deadlines on a running sandbox that is not held
// by a turn lease (e.g. after WakeForThread or ResumeForInteractive). It never shortens a
// user-extended deadline or an active turn lease.
func (s *Service) startIdleClock(ctx context.Context, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	if r.State != protocol.CloudSandboxRunning {
		return r, nil
	}
	now := s.now()
	if r.BusyHolder != "" {
		// Active turn lease owns ExpiresAt and provider TTL; only record activity.
		return s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LastActiveAt: &now}, nil)
	}
	d := s.cfg.IdleAfter
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		left := s.cfg.MaxRun - now.Sub(*r.LastRunningAt)
		if left <= 0 {
			return r, nil
		}
		if left < d {
			d = left
		}
	}
	exp := now.Add(d)
	if r.ExpiresAt != nil && r.ExpiresAt.After(exp) {
		// Respect a longer user-extended deadline (e.g. +1h); only bump LastActiveAt.
		return s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LastActiveAt: &now}, nil)
	}
	providerTTL := d + s.idleGrace()
	if s.cfg.MaxRun > 0 && r.LastRunningAt != nil {
		if left := s.cfg.MaxRun - now.Sub(*r.LastRunningAt); left > 0 && left < providerTTL {
			providerTTL = left
		}
	}
	if e := s.entry(r.ServiceID); e != nil && e.driver != nil && s.reachable(e, now) {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, _ = e.driver.SetTimeout(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, providerTTL)
		cancel()
	}
	return s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp), LastActiveAt: &now}, nil)
}

// TouchInteractive refreshes a running sandbox's idle timer while an interactive session
// (Shell or Desktop) is active, bounded by MaxRun.
func (s *Service) TouchInteractive(ctx context.Context, id string) error {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return err
	}
	if r.State != protocol.CloudSandboxRunning {
		return nil
	}
	_, err = s.startIdleClock(ctx, r)
	return err
}

// ResumeForInteractive wakes a paused (or pausing) sandbox for an interactive session (Shell / Desktop)
// and starts its idle clock. If already running, it refreshes the idle clock and returns it.
func (s *Service) ResumeForInteractive(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State == protocol.CloudSandboxRunning {
		return s.startIdleClock(ctx, r)
	}
	if r.State != protocol.CloudSandboxPaused && r.State != protocol.CloudSandboxPausing {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	req := StartRequest{
		WorkspaceID:        r.WorkspaceID,
		OwnerUserID:        actor.ID,
		ThreadID:           r.ThreadID,
		ProjectID:          r.ProjectID,
		SkipAgentBootstrap: s.serverWS == "",
	}
	st, err := s.resume(ctx, req, r)
	if err != nil {
		return r, err
	}
	return s.startIdleClock(ctx, st.Row)
}

// WakeForThread ensures a thread has a running cloud sandbox for interactive use (Shell / Desktop):
// verifies liveness of an existing sandbox (resuming if paused, retiring & recreating if externally
// evicted at the provider), or starts a fresh one, and sets its idle clock.
func (s *Service) WakeForThread(ctx context.Context, req StartRequest, actor Actor) (db.CloudSandboxRow, error) {
	if req.Kind == "" {
		req.Kind = protocol.CloudSandboxKindThread
	}
	if req.OwnerUserID == "" {
		req.OwnerUserID = actor.ID
	}
	if s.serverWS == "" {
		req.SkipAgentBootstrap = true
	}
	st, err := s.Ensure(ctx, req)
	if err != nil {
		return db.CloudSandboxRow{}, err
	}
	return s.startIdleClock(ctx, st.Row)
}

// idleGrace is how long the provider's timeout trails ton618's idle deadline: enough for a few
// reconcile passes and the WIP save (commit + push) before a kill.
func (s *Service) idleGrace() time.Duration {
	g := 3*s.cfg.ReconcileEvery + 2*time.Minute
	if g > 10*time.Minute {
		g = 10 * time.Minute
	}
	return g
}
