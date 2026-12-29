package sandbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
		if err != nil || row.SnapshotRef == "" || row.Image != s.ImageHere(req.image) {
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

// create starts a sandbox at the first service that takes it.
func (s *Service) create(ctx context.Context, req StartRequest) (*Started, error) {
	return s.createAt(ctx, req, map[string]bool{}, nil)
}

// createAt makes one try at one service, with a row of its own: the place is reserved before the provider hears of it
// (TON-272, TON-362). When the service clearly refuses, the row ends and the next service gets a try. Without a
// clear answer there may be a disk: the row keeps its place, without the thread, until the sweep has settled it.
func (s *Service) createAt(ctx context.Context, req StartRequest, tried map[string]bool, failed []error) (*Started, error) {
	sizeID, sizeErr := s.planSize(ctx, req.WorkspaceID, req.Size)
	req.image = s.projectImage(ctx, req.ProjectID)
	snap := s.lookupSnapshot(ctx, req)
	startedFrom, snapRef, prefer := "template", "", ""
	if snap != nil {
		startedFrom, snapRef, prefer = "snapshot", snap.SnapshotRef, snap.ServiceID
	}
	row := db.CloudSandboxRow{
		ID: NewSandboxID(), RequestID: NewRequestID(), WorkspaceID: req.WorkspaceID, OwnerUserID: req.OwnerUserID,
		Kind: string(req.Kind), ThreadID: req.ThreadID, ProjectID: req.ProjectID, FirstTurnID: req.TurnID, Size: sizeID,
		StartedFrom: startedFrom, SnapshotRef: snapRef, RequestedAt: s.now(), KeepFor: s.cfg.PausedRetention,
	}
	actor := protocol.CloudActorTurn
	if req.Kind == protocol.CloudSandboxKindPrebuild {
		actor = protocol.CloudActorSystem
	}
	refuse := func(code, reason, evType string, err error) (*Started, error) {
		row = s.recordRefusedCreate(ctx, row, reason, err.Error(), evType, actor, req)
		s.logSandbox(row, "no sandbox: %v", err)
		return nil, gateErr(code, row, err)
	}
	if sizeErr != nil {
		return refuse(gateCode(sizeErr), protocol.CloudEndLimitReached, protocol.CloudEventAdmissionRefused, errors.Unwrap(sizeErr))
	}
	if code, aerr := s.admitBilling(ctx, req.WorkspaceID, req.OwnerUserID); aerr != nil {
		if req.Waits {
			return nil, creditsErr(code, db.CloudSandboxRow{}, aerr)
		}
		return refuse(code, code, protocol.CloudEventAdmissionRefused, aerr)
	}
	var usable []*svcEntry
	var deletes, full bool
	for _, e := range s.withImages(req.image, s.orderedHealthyServices(req.WorkspaceID, prefer, tried)) {
		switch {
		case !s.keepsWork(ctx, e):
			deletes = true
			s.logf("cloud: service %s gets no sandbox: %v", e.row.ID, ErrServiceDeletes)
		case !s.hasDisk(e, createDiskFloor), !s.balanceFor(ctx, e, req.OwnerUserID):
			full = true
		default:
			usable = append(usable, e)
		}
	}
	if len(usable) == 0 {
		if len(failed) == 0 {
			if ending, err := s.db.EndingThreadSandbox(ctx, req.ThreadID); err != nil {
				return nil, err
			} else if ending != "" {
				return nil, endingError{ending}
			}
		}
		switch {
		case len(failed) > 0:
			if p := noRoomPlace(failed[len(failed)-1], ""); p != nil && req.Waits {
				return nil, &GateError{Code: protocol.CloudErrLimitReached, Err: failed[len(failed)-1], Place: p, transient: true}
			}
			if !slices.ContainsFunc(failed, func(err error) bool { return !errors.Is(err, ErrNoRoom) }) {
				if req.Waits {
					return nil, accountFull(req, db.CloudSandboxRow{}, ErrCloudFull)
				}
				return refuse(protocol.CloudErrFull, protocol.CloudEndLimitReached, protocol.CloudEventAdmissionRefused, ErrCloudFull)
			}
			err := fmt.Errorf("%w: %s", ErrStartFailed, strings.ReplaceAll(errors.Join(failed...).Error(), "\n", "; "))
			return refuse(protocol.CloudErrSandboxStartFailed, protocol.CloudEndCreateFailed, protocol.CloudEventCreateFailed, err)
		case full && req.Waits:
			return nil, accountFull(req, db.CloudSandboxRow{}, ErrCloudFull)
		case full:
			return refuse(protocol.CloudErrFull, protocol.CloudEndLimitReached, protocol.CloudEventAdmissionRefused, ErrCloudFull)
		case deletes:
			return refuse(protocol.CloudErrUnavailable, protocol.CloudEndProviderUnavailable, protocol.CloudEventCreateFailed, ErrServiceDeletes)
		}
		return refuse(protocol.CloudErrUnavailable, protocol.CloudEndProviderUnavailable, protocol.CloudEventCreateFailed, ErrNoService)
	}

	if usable, sizeErr = s.fitsPlan(ctx, req.WorkspaceID, sizeID, usable); sizeErr != nil {
		return refuse(gateCode(sizeErr), protocol.CloudEndLimitReached, protocol.CloudEventAdmissionRefused, errors.Unwrap(sizeErr))
	}
	if err := s.notItsTurn(req, db.CloudSandboxRow{}); err != nil {
		return nil, err
	}
	limits, err := s.limitsIn(ctx, req.WorkspaceID, req.OwnerUserID)
	if err != nil {
		return nil, err
	}
	limits.Waits, limits.KeptTaken = req.Waits, s.keptTaken(req)
	outcome, err := s.admitCreate(ctx, row, limits, s.serviceAdmissions(usable, sizeID),
		db.CloudEventRow{Type: protocol.CloudEventRequested, ToState: string(protocol.CloudSandboxRequested),
			ActorKind: actor, ActorID: req.OwnerUserID, TurnID: req.TurnID, Data: map[string]any{"size": sizeID, "started_from": startedFrom}},
		db.CloudEventRow{Type: protocol.CloudEventCreating, ActorKind: actor, ActorID: req.OwnerUserID, TurnID: req.TurnID,
			Data: map[string]any{"started_from": startedFrom, "snapshot_ref": snapRef, "attempt": len(tried) + 1}})
	if err != nil {
		if errors.Is(err, db.ErrCloudThreadBusy) {
			// A concurrent start made one; use it.
			if live, lerr := s.db.GetLiveThreadSandbox(ctx, req.ThreadID); lerr == nil {
				return s.resume(ctx, req, live)
			}
		}
		return nil, heldStart(err, db.CloudSandboxRow{})
	}
	if outcome.Ending != "" {
		return nil, endingError{outcome.Ending}
	}
	if outcome.Place != nil && req.Waits {
		return nil, placeErr(outcome.Place, db.CloudSandboxRow{})
	}
	row = outcome.Row
	s.emit(row)
	if outcome.RefusedCode != "" {
		if outcome.Place != nil && outcome.Place.PauseHelps() {
			s.logSandbox(row, "admission refused: %s", outcome.RefusedCode)
			req.progress(protocol.SandboxStageFailed, row.Error, &row)
			return nil, placeErr(outcome.Place, row)
		}
		aerr := map[string]error{
			protocol.CloudErrKeptLimitReached: fmt.Errorf("%w: %s", ErrKeptLimit, row.Error),
			protocol.CloudErrFull:             ErrCloudFull,
		}[outcome.RefusedCode]
		if aerr == nil {
			aerr = ErrNoService
		}
		s.logSandbox(row, "admission refused: %v", aerr)
		req.progress(protocol.SandboxStageFailed, row.Error, &row)
		return nil, gateErr(outcome.RefusedCode, row, aerr)
	}
	req.progress(protocol.SandboxStageRequesting, "Requesting sandbox", &row)
	req.progress(protocol.SandboxStageStarting, "Starting sandbox", &row)

	e := s.entry(row.ServiceID)
	tried[row.ServiceID] = true
	started, cerr := s.callCreate(ctx, req, e, row, snap, len(tried))
	if cerr != nil {
		if started != nil || ctx.Err() != nil { // there is a sandbox, or nobody waits any more
			return nil, cerr
		}
		var pe *ProviderError
		if errors.As(cerr, &pe) && pe.Kind == nil && !unclear(cerr) {
			return nil, gateErr(protocol.CloudErrSandboxStartFailed, row, fmt.Errorf("%w: %w", ErrStartFailed, cerr)) // our own mistake: the same everywhere
		}
		return s.createAt(ctx, req, tried, append(failed, fmt.Errorf("%s: %w", e.row.Name, cerr)))
	}
	if started.Row.Spare {
		s.discard(started.Row, protocol.CloudEndThreadDeleted, "its thread was deleted while it started")
		return nil, fmt.Errorf("%w: the thread was deleted", db.ErrNotFound)
	}
	if berr := s.bootstrap(ctx, req, started); berr != nil {
		s.discard(started.Row, protocol.CloudEndCreateFailed, berr.Error())
		return nil, berr
	}
	return started, nil
}

// callCreate asks the service for the sandbox of row and stores what came of it. It goes on when the caller is gone:
// whatever the provider made has to be in the row. It never deletes. started is set also with an error, when there is
// a sandbox and the database could not be told.
func (s *Service) callCreate(ctx context.Context, req StartRequest, e *svcEntry, row db.CloudSandboxRow, snap *db.CloudSnapshotRow, attempt int) (started *Started, err error) {
	size := s.sizeAt(e, row.Size)
	spec := CreateSpec{
		Key: row.ID + "-1", Template: firstNonEmpty(size.Template, s.serviceTemplate(e)), Hostname: s.sandboxHostname(), Size: size, Timeout: s.cfg.TurnLeaseTTL,
		Metadata: map[string]string{"ton618.scope": s.scope, "ton618.sandbox": row.ID, "ton618.workspace": row.WorkspaceID,
			"ton618.thread": row.ThreadID, "ton618.request": row.RequestID, "ton618.kind": row.Kind},
	}
	usedSnapshot := snap != nil && snap.ServiceID == e.row.ID
	if usedSnapshot {
		spec.FromSnapshot = snap.SnapshotRef
	}
	if s.startsImages(e) {
		spec.Image = req.image
	}
	bg := context.WithoutCancel(ctx)
	call := func() (Conn, Info, CallResult, error) {
		limit := 3 * time.Minute
		if spec.Image != "" && spec.FromSnapshot == "" {
			limit = imageCreateTime
		}
		cctx, cancel := context.WithTimeout(bg, limit)
		defer cancel()
		if limit > s.cfg.StuckAfter {
			go s.keepCreateOpen(cctx, row.ID)
		}
		// Nobody waits any more: a few seconds for the answer, else the sweep finds out.
		defer context.AfterFunc(ctx, func() { time.AfterFunc(createGrace, cancel) })()
		return e.driver.Create(cctx, CallMeta{RequestID: row.RequestID}, spec)
	}
	store := func(to protocol.CloudSandboxState, patch db.CloudSandboxPatch, ev db.CloudEventRow) (db.CloudSandboxRow, error) {
		sctx, cancel := context.WithTimeout(bg, 15*time.Second)
		defer cancel()
		out, err := s.transition(sctx, row, to, patch, &ev)
		if errors.Is(err, db.ErrCloudStateConflict) { // its thread was deleted meanwhile
			if cur, gerr := s.db.GetCloudSandbox(sctx, row.ID); gerr == nil && cur.State == protocol.CloudSandboxCreating {
				return s.transition(sctx, cur, to, patch, &ev)
			}
		}
		return out, err
	}
	attemptFailed := func(cerr error, data map[string]any) db.CloudEventRow {
		data["error"], data["attempt"] = cerr.Error(), attempt
		return db.CloudEventRow{Type: protocol.CloudEventCreateAttemptFailed, ActorKind: protocol.CloudActorProvider, ServiceID: e.row.ID,
			ProviderRequestID: ProviderRequestIDOf(cerr), Data: data}
	}
	conn, info, res, cerr := call()
	snapshotGone := false
	if cerr != nil && usedSnapshot && errors.Is(cerr, ErrNotFound) {
		// The service evicted the snapshot: mark it missing and start from the template.
		snapshotGone = true
		_ = s.db.MarkCloudSnapshotMissing(bg, snap.ID, "the service no longer has this snapshot")
		s.snapshotChanged(bg, snap.ID, false)
		if snap.IsDefaultBranch {
			s.QueuePrebuild(bg, req.ProjectID, snap.ID, protocol.CloudTriggerBroken)
		}
		ev := attemptFailed(fmt.Errorf("snapshot missing: %w", cerr), map[string]any{"retryable": true, "snapshot_ref": snap.SnapshotRef})
		ev.SandboxID = row.ID
		_ = s.db.AppendCloudSandboxEvent(bg, ev)
		spec.FromSnapshot, spec.Key = "", row.ID+"-2"
		snap, usedSnapshot = nil, false
		conn, info, res, cerr = call()
	}
	imageError := ""
	if cerr != nil && spec.Image != "" && spec.FromSnapshot == "" && refusesImage(cerr) {
		// A sandbox with the default image is better than none, and the thread says so.
		imageError = cerr.Error()
		ev := attemptFailed(fmt.Errorf("the project's image: %w", cerr), map[string]any{"retryable": true, "image": spec.Image})
		ev.SandboxID = row.ID
		_ = s.db.AppendCloudSandboxEvent(bg, ev)
		s.logSandbox(row, "%s can't start the project's image, so it gets the default one: %v", e.row.ID, cerr)
		spec.Image, spec.Key = "", row.ID+"-3"
		conn, info, res, cerr = call()
	}
	if cerr != nil {
		s.recordCallFailure(bg, e, cerr)
		maybe := unclear(cerr)
		s.logSandbox(row, "create on %s failed (attempt %d, there may be a sandbox: %v): %v", e.row.ID, attempt, maybe, cerr)
		ev := attemptFailed(cerr, map[string]any{"unclear": maybe})
		if maybe {
			_, err = store("", db.CloudSandboxPatch{Spare: boolp(true), Error: strp(cerr.Error()), Attempts: &attempt}, ev)
		} else {
			end := s.now()
			_, err = store(protocol.CloudSandboxFailed, db.CloudSandboxPatch{EndedAt: &end, EndReason: strp(protocol.CloudEndCreateFailed), Error: strp(cerr.Error()), Attempts: &attempt}, ev)
		}
		if err != nil {
			s.logSandbox(row, "record the failed create: %v", err) // it stays 'creating', the sweep settles it
		}
		return nil, cerr
	}
	now := s.now()
	expires := now.Add(s.cfg.TurnLeaseTTL)
	startedFrom := "template"
	if usedSnapshot {
		startedFrom = "snapshot"
	}
	data := map[string]any{"attempt": attempt, "started_from": startedFrom, "template": spec.Template, "vcpu": size.VCPU, "memory_mb": size.MemoryMB}
	if spec.FromSnapshot != "" {
		data["snapshot_ref"] = spec.FromSnapshot
	}
	if snapshotGone {
		data["snapshot_unavailable"] = true
	}
	started = &Started{Row: row, Conn: conn, NodeID: NodeIDFor(row.ID), Snapshot: snap, SnapshotUnavailable: snapshotGone, Image: spec.Image, ImageLeftOut: req.image != spec.Image, ImageError: imageError}
	out, err := store(protocol.CloudSandboxRunning, db.CloudSandboxPatch{Provider: strp(e.row.Provider), ProviderRef: strp(conn.Ref),
		ProviderDomain: strp(conn.Domain), AccessToken: strp(conn.AccessToken), Template: strp(firstNonEmpty(info.Template, spec.Template)),
		StartedFrom: strp(startedFrom), SnapshotRef: strp(spec.FromSnapshot), AgentVersion: strp(info.AgentVersion),
		VCPU: intp(firstPositive(info.VCPU, size.VCPU)), MemoryMB: intp(firstPositive(info.MemoryMB, size.MemoryMB)), DiskMB: intp(firstPositive(info.DiskMB, size.DiskMB)),
		StartedAt: &now, LastRunningAt: &now, ExpiresAt: timepp(&expires), BumpExecution: true, Attempts: &attempt, Unavailable: boolp(false), SettingsVersion: intp(info.SettingsVersion)},
		db.CloudEventRow{Type: protocol.CloudEventCreated, ActorKind: protocol.CloudActorProvider, ServiceID: e.row.ID, ProviderRequestID: res.ProviderRequestID, Data: data})
	if err != nil {
		// Either the row says it although we didn't hear that, and then somebody may use it already. Or it doesn't,
		// and the sweep finds the disk. Neither is a reason to delete.
		s.logSandbox(row, "sandbox %s was created, but that could not be stored: %v", conn.Ref, err)
		return started, err
	}
	started.Row = out
	_ = s.db.SetCloudSandboxMetered(bg, row.ID, now)
	s.setConn(row.ID, conn)
	if usedSnapshot {
		_ = s.db.TouchCloudSnapshot(bg, snap.ID, now)
		s.snapshotChanged(bg, snap.ID, false)
	}
	s.logSandbox(out, "created on %s (%s) from %s", e.row.ID, conn.Ref, startedFrom)
	return started, nil
}

// createGrace is how long a create still gets for its answer after its caller has gone.
const createGrace = 10 * time.Second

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
