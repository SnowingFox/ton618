package sandbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- explicit actions (user / admin / policy) ---

// Actor identifies who asked for an action.
type Actor struct {
	Kind string // user | policy | system
	ID   string
}

// Pause pauses a running sandbox (filesystem or memory, as the service supports).
// Refuses with db.ErrConflict while any turn holds a lease on the sandbox (except max-run policy).
func (s *Service) Pause(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.pauseAt(ctx, id, anyVersion, actor, reason)
}

// pauseAt is Pause for a decision made on the row at version: it refuses with
// db.ErrCloudStateConflict when the sandbox changed since.
func (s *Service) pauseAt(ctx context.Context, id string, version int64, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.pauseSandbox(ctx, id, version, actor, reason, false, nil)
}

// pauseSandbox pauses at version. keep: instead of an end for reason, so a running turn stops it only
// where it would have stopped the end. why (ErrNotPushed) marks the sandbox.
func (s *Service) pauseSandbox(ctx context.Context, id string, version int64, actor Actor, reason string, keep bool, why error) (db.CloudSandboxRow, error) {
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
		if s.Busy(id) && reason != protocol.CloudEndMaxRun {
			return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
		}
		if r.UseCount > 0 {
			return r, fmt.Errorf("%w: this service can't pause a sandbox", ErrUnsupported)
		}
		killReason := protocol.CloudEndIdle
		if reason == protocol.CloudEndMaxRun {
			killReason = protocol.CloudEndMaxRun
		}
		return s.killAt(ctx, id, version, actor, killReason)
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	unlockOp := s.lockSandboxOp(id)
	r, err = s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		unlockOp()
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		unlockOp()
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	if version != anyVersion && r.StateVersion != version {
		unlockOp()
		return r, db.ErrCloudStateConflict
	}
	force := reason == protocol.CloudEndMaxRun || (keep && reason != protocol.CloudEndIdle)
	if !force && s.Busy(id) {
		unlockOp()
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	// Transition to Pausing FIRST so a CAS conflict never drops an active turn's lease/heartbeat;
	// Service.View already gates Busy on CloudSandboxRunning so Pausing never broadcasts busy=true.
	patch := db.CloudSandboxPatch{}
	if why != nil {
		patch = notPushedPatch(why)
	}
	patch.BusyHolder, patch.ClaimFor = strp(""), durp(pauseClaim)
	r, err = s.transition(ctx, r, protocol.CloudSandboxPausing, patch, &db.CloudEventRow{Type: protocol.CloudEventPausing, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		unlockOp()
		return r, err
	}
	s.releaseLease(id)
	unlockOp()

	return s.finishPause(ctx, e, r, actor, reason, reqID, false)
}

// backToRunning undoes the pausing state after the provider refused the pause, and returns the row as it
// is then. A sandbox that somebody woke or ended meanwhile is left alone (db.ErrCloudStateConflict).
func (s *Service) backToRunning(ctx context.Context, r db.CloudSandboxRow, why string, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	op := r.OpSeq
	for range 5 {
		out, err := s.transition(ctx, r, protocol.CloudSandboxRunning, db.CloudSandboxPatch{BusyHolder: strp(""), PauseError: &why, Op: &op}, ev)
		if !errors.Is(err, db.ErrCloudStateConflict) {
			return out, err
		}
		cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
		if gerr != nil {
			return r, gerr
		}
		if r = cur; r.OpSeq != op || !underway(r) {
			break
		}
	}
	return r, db.ErrCloudStateConflict
}

// markPaused records a finished pause (ours, or the provider's own auto-pause seen by the
// reconciler, at the version it looked at) and meters the run.
func (s *Service) markPaused(ctx context.Context, id string, version int64, mode string, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	return s.writePaused(ctx, id, version, nil, mode, actor, reason, reqID, provReq)
}

// markPausedBy is markPaused for the server that holds r's claim. Another one's claim refuses it.
func (s *Service) markPausedBy(ctx context.Context, r db.CloudSandboxRow, mode string, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	return s.writePaused(ctx, r.ID, anyVersion, &r.OpSeq, mode, actor, reason, reqID, provReq)
}

func (s *Service) writePaused(ctx context.Context, id string, version int64, op *int64, mode string, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if (version != anyVersion && r.StateVersion != version) || (op != nil && r.OpSeq != *op) {
		return r, db.ErrCloudStateConflict
	}
	now := s.now()
	runMS := int64(0)
	if r.LastRunningAt != nil {
		runMS = now.Sub(*r.LastRunningAt).Milliseconds()
	}
	s.meter(ctx, r, now)
	exp := s.keepDate(r)
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxPaused, db.CloudSandboxPatch{PauseMode: strp(mode), PauseError: strp(""), PausedAt: timepp(&now), ExpiresAt: timepp(&exp), KeepUntil: timepp(&exp), Op: op,
		BusyHolder: strp(""), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventPaused, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, ProviderRequestID: provReq,
			Data: map[string]any{"pause_mode": mode, "run_ms": runMS, "vcpu": r.VCPU, "memory_mb": r.MemoryMB}})
	if err != nil {
		return r, err
	}
	s.releaseLease(id)
	s.dropConn(id)
	return r, nil
}

// Kill ends a sandbox: for good when a person asked for it or nobody ever used it. Otherwise a used one is
// paused and kept (keepUsed).
func (s *Service) Kill(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.killAt(ctx, id, anyVersion, actor, reason)
}

// killAt is Kill for a decision made on the row at version: it refuses with
// db.ErrCloudStateConflict when the sandbox changed since (a turn took it, a person extended it).
func (s *Service) killAt(ctx context.Context, id string, version int64, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.State.Terminal() {
		return r, err
	}
	// Before any save, so a refused end never touches the work in the middle of a turn.
	if reason == protocol.CloudEndIdle && s.Busy(id) {
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	permit := s.permitFor(r, actor, reason)
	// A person ends a running sandbox: its work is saved first. When that fails, they hear why, and the
	// sandbox is kept. Ending it again is their choice to delete it without saving.
	if permit == db.CloudPermitPerson && reason != protocol.CloudEndThreadDeleted && r.State == protocol.CloudSandboxRunning && r.UseCount > 0 {
		saved, why := s.saveWorkBeforeKill(ctx, r, version)
		if errors.Is(why, db.ErrCloudStateConflict) {
			return saved, why
		}
		if why != nil {
			return s.keepUsed(ctx, saved, keepVersion(version, saved), actor, reason, why)
		}
		version = keepVersion(version, saved)
	}
	if permit == "" {
		return s.keepUsed(ctx, r, version, actor, reason, nil)
	}
	return s.endAt(ctx, id, version, permit, actor, reason)
}

// keepVersion is the version for the next step after r was written: a decision made at a version goes on with
// the new one.
func keepVersion(version int64, r db.CloudSandboxRow) int64 {
	if version == anyVersion {
		return anyVersion
	}
	return r.StateVersion
}

func (s *Service) markKilled(ctx context.Context, id string, version int64, reason string, actor Actor, reqID, provReq string) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if version != anyVersion && r.StateVersion != version {
		return r, db.ErrCloudStateConflict
	}
	now := s.now()
	if r.State == protocol.CloudSandboxRunning || r.State == protocol.CloudSandboxKilling {
		s.meter(ctx, r, now)
	}
	runMS := int64(0)
	if r.LastRunningAt != nil && (r.State == protocol.CloudSandboxRunning || r.State == protocol.CloudSandboxKilling) {
		runMS = now.Sub(*r.LastRunningAt).Milliseconds()
	}
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &now, EndReason: strp(reason), BusyHolder: strp(""), ExpiresAt: nilTime(), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, ActorKind: actorOr(actor.Kind, protocol.CloudActorProvider), ActorID: actor.ID, Reason: reason,
			RequestID: reqID, ProviderRequestID: provReq, Data: map[string]any{"run_ms": runMS}})
	if err != nil {
		return r, err
	}
	s.releaseLease(id)
	s.teardownNode(ctx, id)
	s.logSandbox(r, "killed (%s)", reason)
	return r, err
}

func actorOr(a, def string) string {
	if a == "" {
		return def
	}
	return a
}

// EndThread is called when a thread no longer runs in its sandbox. A deleted thread takes its sandbox along.
// A thread that was archived or moved to a device leaves it: its work is saved to the thread's branch as
// far as that goes, and a used sandbox is paused and kept until its date.
func (s *Service) EndThread(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, reason != protocol.CloudEndThreadDeleted)
}

// EndThreadNoSave is EndThread for a caller that has already captured the sandbox's work.
func (s *Service) EndThreadNoSave(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, false)
}

func (s *Service) endThread(ctx context.Context, threadID, reason string, saveFirst bool) {
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return
	}
	system := Actor{Kind: protocol.CloudActorSystem}
	if s.permitFor(live, system, reason) == "" {
		if live.State != protocol.CloudSandboxRunning {
			return // it is kept already
		}
		var why error
		if saveFirst {
			live, why = s.saveWorkBeforeKill(ctx, live, anyVersion)
		}
		if _, err := s.keepUsed(ctx, live, anyVersion, system, reason, why); err != nil && why == nil {
			s.logSandbox(live, "end thread (%s): %v", reason, err)
		}
		return
	}
	if _, err := s.Kill(ctx, live.ID, system, reason); err != nil {
		s.logSandbox(live, "end thread: %v", err)
	}
}
