package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- explicit actions (user / admin / policy) ---

// Actor identifies who asked for an action.
type Actor struct {
	Kind string // user | policy | system
	ID   string
}

// Pause saves a running sandbox's files and pauses it (filesystem or memory, as the service
// supports). Files that could not be saved don't stop the pause: it keeps the disk, and the row
// says they are unsaved. A service without pause ends it instead, which does need the save.
// Refuses with db.ErrConflict while any turn holds a lease on the sandbox.
func (s *Service) Pause(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	if s.Busy(id) {
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return r, errors.New(s.serviceProblem(e))
	}
	if !e.driver.Capabilities().Pause {
		return s.Kill(ctx, id, actor, protocol.CloudEndIdle)
	}
	unlock, err := s.lockThread(ctx, r.ThreadID)
	if err != nil {
		return r, err
	}
	defer unlock()
	if r, err = s.saveWork(ctx, r); err != nil {
		if ctx.Err() != nil {
			return r, err
		}
		reason = protocol.CloudPauseReasonNotSaved
	}
	return s.pause(ctx, id, actor, reason, false)
}

// pause pauses a running sandbox as it is. force pauses it even while a turn holds it (the longest
// run, or files that could not be saved).
func (s *Service) pause(ctx context.Context, id string, actor Actor, reason string, force bool) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return r, errors.New(s.serviceProblem(e))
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
	if !force && s.Busy(id) {
		unlockOp()
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	// Transition to Pausing FIRST so a CAS conflict never drops an active turn's lease/heartbeat;
	// Service.View already gates Busy on CloudSandboxRunning so Pausing never broadcasts busy=true.
	r, err = s.transition(ctx, r, protocol.CloudSandboxPausing, db.CloudSandboxPatch{BusyHolder: strp("")}, &db.CloudEventRow{Type: protocol.CloudEventPausing, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		unlockOp()
		return r, err
	}
	s.releaseLease(id)
	unlockOp()

	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	pr, res, perr := e.driver.Pause(cctx, CallMeta{RequestID: reqID}, r.ProviderRef)
	cancel()
	if perr != nil {
		r, _ = s.forceTransition(ctx, id, protocol.CloudSandboxRunning, db.CloudSandboxPatch{BusyHolder: strp("")},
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
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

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
	patch := db.CloudSandboxPatch{PauseMode: strp(mode), PausedAt: timepp(&now), BusyHolder: strp(""), AgentConnectedAt: nilTime(), StateReason: strp(reason)}
	if actor.Kind == protocol.CloudActorProvider && r.UsedAt != nil && r.SaveState != protocol.CloudSaveFailed {
		// Its provider paused it before ton618 could save it.
		r.SaveState = ""
		patch.SaveState = strp("")
	}
	exp := s.keepUntil(r, now)
	patch.ExpiresAt = timepp(&exp)
	s.releaseLease(id)
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxPaused, patch,
		&db.CloudEventRow{Type: protocol.CloudEventPaused, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, ProviderRequestID: provReq,
			Data: map[string]any{"pause_mode": mode, "run_ms": runMS, "vcpu": r.VCPU, "memory_mb": r.MemoryMB}})
	s.dropConn(id)
	return r, err
}

// Kill saves a sandbox's files and ends it for good. When they can't be saved the sandbox is kept
// (paused where the service can) and the error wraps ErrNotSaved.
func (s *Service) Kill(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.State.Terminal() {
		return r, err
	}
	// Refuse busy idle kills before saving, so a refused kill never touches the checkout mid-turn.
	if reason == protocol.CloudEndIdle && s.Busy(id) {
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	if reason == protocol.CloudEndThreadDeleted || (r.State != protocol.CloudSandboxRunning && r.State.Display() != protocol.CloudDisplayPaused) {
		return s.kill(ctx, id, actor, reason)
	}
	unlock, err := s.lockThread(ctx, r.ThreadID)
	if err != nil {
		return r, err
	}
	defer unlock()
	if r, err = s.db.GetCloudSandbox(ctx, id); err != nil {
		return r, err
	}
	return s.endSaved(ctx, r, actor, reason)
}

// kill ends a sandbox without looking at its files. Every caller has saved them, knows there are
// none, or was told to delete them.
func (s *Service) kill(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		unlockOp()
		return r, err
	}
	if r.State.Terminal() {
		unlockOp()
		return r, nil
	}
	if reason == protocol.CloudEndIdle && s.Busy(id) {
		unlockOp()
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	if reason == protocol.CloudEndIdle && unsaved(r) && r.SaveState == "" && s.workSaver() != nil {
		// Somebody opened a shell in it since the save (MarkUsed takes the same lock).
		unlockOp()
		return r, fmt.Errorf("%w: the sandbox was used again", db.ErrConflict)
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	// Transition to Killing FIRST so a failed/cancelled transition never drops an active turn's
	// lease/heartbeat; Service.View gates Busy on CloudSandboxRunning so Killing never emits busy=true.
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxKilling, db.CloudSandboxPatch{BusyHolder: strp("")}, &db.CloudEventRow{Type: protocol.CloudEventKilling, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		unlockOp()
		return r, err
	}
	s.releaseLease(id)
	unlockOp()
	s.teardownNode(ctx, id)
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
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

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
	s.releaseLease(id)
	r, err = s.forceTransition(ctx, id, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &now, EndReason: strp(reason), BusyHolder: strp(""), ExpiresAt: nilTime(), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, ActorKind: actorOr(actor.Kind, protocol.CloudActorProvider), ActorID: actor.ID, Reason: reason,
			RequestID: reqID, ProviderRequestID: provReq, Data: map[string]any{"run_ms": runMS}})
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

// EndThread ends a thread's live sandbox (thread deleted, archived, or moved to a device), after
// saving its files. When they can't be saved the sandbox is kept, paused. A deleted thread has
// nowhere to keep them.
func (s *Service) EndThread(ctx context.Context, threadID, reason string) {
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return
	}
	end := s.Kill
	if reason == protocol.CloudEndMoved && !unsaved(live) {
		end = s.kill // SaveThread ran before the move; the thread's paths are the device's now
	}
	if _, err := end(ctx, live.ID, Actor{Kind: protocol.CloudActorSystem}, reason); err != nil {
		s.logSandbox(live, "end thread: %v", err)
	}
}
