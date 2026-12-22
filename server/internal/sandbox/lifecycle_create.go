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

// lookupSnapshot finds the snapshot a new sandbox should start from: the thread's branch, then
// the repo's default branch. A non-ready row is skipped.
func (s *Service) lookupSnapshot(ctx context.Context, req StartRequest) *db.CloudSnapshotRow {
	if req.snapshot != nil {
		return req.snapshot
	}
	if req.NoSnapshot || req.Repo == "" {
		return nil
	}
	if req.ThreadID != "" {
		// A thread on a copied folder (TON-368): the repository's snapshot has other files at the same path.
		if folder, err := s.db.CloudThreadWorksOnFolder(ctx, req.ThreadID); err != nil || folder {
			return nil
		}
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

// create admits atomically under workspace/service advisory locks, persists the chosen candidate
// service_id before driver.Create, and tries services in order until one creates and bootstraps
// the sandbox (TON-272).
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

	// Credit admission before inserting any row (a refused start is stored directly as 'failed').
	if code, aerr := s.admitBilling(ctx, req.WorkspaceID); aerr != nil {
		row = s.recordRefusedCreate(ctx, row, code, aerr.Error(), protocol.CloudEventAdmissionRefused, actor, req)
		s.logSandbox(row, "admission refused: %v", aerr)
		return nil, gateErr(code, row, aerr)
	}

	// Candidate services: the snapshot's first (affinity), then by priority.
	prefer := ""
	if snap != nil {
		prefer = snap.ServiceID
	}
	healthy := s.orderedHealthyServices(prefer, nil)
	if len(healthy) == 0 {
		row = s.recordRefusedCreate(ctx, row, protocol.CloudEndProviderUnavailable, ErrNoService.Error(), protocol.CloudEventCreateFailed, actor, req)
		return nil, gateErr(protocol.CloudErrUnavailable, row, ErrNoService)
	}

	reqEv := db.CloudEventRow{
		Type: protocol.CloudEventRequested, ToState: string(protocol.CloudSandboxRequested),
		ActorKind: actor, ActorID: req.OwnerUserID, TurnID: req.TurnID,
		Data: map[string]any{"size": sizeID, "started_from": startedFrom},
	}
	creatingEv := db.CloudEventRow{
		Type: protocol.CloudEventCreating, ActorKind: actor, ActorID: req.OwnerUserID, TurnID: req.TurnID,
		Data: map[string]any{"started_from": startedFrom, "snapshot_ref": snapRef},
	}
	outcome, err := s.db.AdmitCreateCloudSandbox(ctx, row, db.CloudLimits{WorkspaceRunning: s.cfg.MaxRunning, WorkspaceKept: s.cfg.MaxKept, ServiceKept: s.cfg.MaxKeptService}, serviceAdmissions(healthy), reqEv, creatingEv)
	if err != nil {
		if errors.Is(err, db.ErrCloudThreadBusy) {
			// A concurrent start made one; use it.
			if live, lerr := s.db.GetLiveThreadSandbox(ctx, req.ThreadID); lerr == nil {
				return s.resume(ctx, req, live)
			}
		}
		return nil, heldStart(err, db.CloudSandboxRow{})
	}
	row = outcome.Row
	s.emit(row)
	if outcome.RefusedCode != "" {
		if outcome.RefusedCode == protocol.CloudErrLimitReached {
			aerr := fmt.Errorf("%w: %d of %d are running", ErrLimitReached, outcome.WorkspaceCount, s.cfg.MaxRunning)
			s.logSandbox(row, "admission refused: %v", aerr)
			req.progress(protocol.SandboxStageFailed, aerr.Error(), &row)
			return nil, gateErr(protocol.CloudErrLimitReached, row, aerr)
		}
		if outcome.RefusedCode == protocol.CloudErrKeptLimitReached {
			s.logSandbox(row, "admission refused: %s", row.Error)
			req.progress(protocol.SandboxStageFailed, row.Error, &row)
			return nil, gateErr(protocol.CloudErrKeptLimitReached, row, fmt.Errorf("%w: %s", ErrKeptLimit, row.Error))
		}
		req.progress(protocol.SandboxStageFailed, ErrNoService.Error(), &row)
		return nil, gateErr(protocol.CloudErrUnavailable, row, ErrNoService)
	}
	req.progress(protocol.SandboxStageRequesting, "Requesting sandbox", &row)
	req.progress(protocol.SandboxStageStarting, "Starting sandbox", &row)

	var lastErr error
	var errs []string
	attempt := 0
	snapshotUnavailable := false
	tried := map[string]bool{}
	e := s.entry(row.ServiceID)
	for e != nil {
		tried[e.row.ID] = true
		attempt++
		size, ok := s.sizeFor(e, sizeID)
		if !ok {
			size, _ = s.cfg.SizeByID(s.cfg.DefaultSize)
		}
		spec := CreateSpec{
			Key: row.ID + fmt.Sprintf("-%d", attempt), Template: firstNonEmpty(size.Template, s.serviceTemplate(e)),
			Hostname: s.sandboxHostname(), Size: size,
			Timeout: s.cfg.TurnLeaseTTL, OnTimeout: s.timeoutAction(e), PausedRetention: s.providerRetention(),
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
			rem := s.orderedHealthyServices(prefer, tried)
			if len(rem) == 0 {
				break
			}
			nextRow, claimed, claimErr := s.db.ClaimNextCloudService(ctx, row.ID, row.StateVersion, s.cfg.MaxKeptService, serviceAdmissions(rem))
			if claimErr != nil || !claimed {
				break
			}
			row = nextRow
			e = s.entry(row.ServiceID)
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
			// Our row moved under us (killed concurrently) or ctx cancelled: don't leak the provider sandbox
			// or leave the row stuck in 'creating' holding a MaxRunning slot.
			kctx, kcancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = s.discardFresh(e, row.RequestID, conn.Ref)
			if ctx.Err() != nil {
				end := s.now()
				reason := protocol.CloudEndCreateFailed
				_, _ = s.transition(kctx, row, protocol.CloudSandboxFailed,
					db.CloudSandboxPatch{ServiceID: strp(""), EndedAt: &end, EndReason: &reason, Error: strp(ctx.Err().Error()), Attempts: intp(attempt)},
					&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, Data: map[string]any{"error": ctx.Err().Error(), "attempts": attempt}})
			}
			kcancel()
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
		if berr := s.bootstrap(ctx, req, started); berr != nil {
			// Immediately kill and retire the freshly created sandbox so it never leaks billing,
			// holds a MaxRunning slot, or pins the next turn to a broken service (TON-272).
			s.retireFailedBootstrap(row, berr.Error())
			return nil, berr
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
	failCtx, failCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	row, _ = s.transition(failCtx, row, protocol.CloudSandboxFailed, db.CloudSandboxPatch{ServiceID: strp(""), EndedAt: &end, EndReason: &reason, Error: strp(msg), Attempts: intp(attempt)},
		&db.CloudEventRow{Type: protocol.CloudEventCreateFailed, Reason: reason, Data: map[string]any{"error": msg, "attempts": attempt}})
	failCancel()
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

func (s *Service) sandboxHostname() string {
	h := strings.ToLower(strings.TrimSpace(s.cfg.Hostname))
	if ValidHostname(h) {
		return h
	}
	return DefaultSandboxHostname
}

func (s *Service) serviceTemplate(e *svcEntry) string {
	if e == nil || e.row.Provider != string(ProviderE2B) {
		return ""
	}
	var c protocol.CloudServiceE2BConfig
	_ = jsonUnmarshal(e.row.Config, &c)
	if c.Template != "" {
		return c.Template
	}
	return s.cfg.Template
}

// timeoutAction is what the provider does at the TTL: always pause where it can, whatever the idle action
// is. It acts when this server can't, and then nobody has saved the work.
func (s *Service) timeoutAction(e *svcEntry) TimeoutAction {
	if e.driver == nil || !e.driver.Capabilities().Pause {
		return OnTimeoutKill
	}
	return OnTimeoutPause
}

// providerRetention is how long the provider keeps a paused sandbox on its own: longer than the date we
// show, so it never deletes one before that.
func (s *Service) providerRetention() time.Duration {
	const day = 24 * time.Hour
	return max(s.cfg.PausedRetention, min(s.cfg.PausedRetention+2*day, 30*day))
}
