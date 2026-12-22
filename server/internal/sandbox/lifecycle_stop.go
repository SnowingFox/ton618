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

// Pause pauses a running sandbox (filesystem or memory, as the service supports).
// Refuses with db.ErrConflict while any turn holds a lease on the sandbox (except max-run policy).
func (s *Service) Pause(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.pauseAt(ctx, id, anyVersion, actor, reason)
}

// pauseAt is Pause for a decision made on the row at version: it refuses with
// db.ErrCloudStateConflict when the sandbox changed since.
func (s *Service) pauseAt(ctx context.Context, id string, version int64, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.pauseSandbox(ctx, id, version, actor, reason, nil)
}

// pauseSandbox pauses at version. why (ErrNotPushed) = instead of a kill for reason: it marks the
// sandbox, and a running turn stops it only where it would have stopped the kill.
func (s *Service) pauseSandbox(ctx context.Context, id string, version int64, actor Actor, reason string, why error) (db.CloudSandboxRow, error) {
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
	force := reason == protocol.CloudEndMaxRun || (why != nil && reason != protocol.CloudEndIdle)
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
	patch.BusyHolder = strp("")
	r, err = s.transition(ctx, r, protocol.CloudSandboxPausing, patch, &db.CloudEventRow{Type: protocol.CloudEventPausing, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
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
		r, err = s.backToRunning(ctx, r, &db.CloudEventRow{Type: protocol.CloudEventPauseRefused, ActorKind: protocol.CloudActorProvider, RequestID: reqID,
			ProviderRequestID: firstNonEmpty(ProviderRequestIDOf(perr), res.ProviderRequestID), Data: map[string]any{"error": perr.Error()}})
		s.recordCallFailure(ctx, e, perr)
		if errors.Is(err, db.ErrCloudStateConflict) {
			return r, fmt.Errorf("%w (%w)", perr, err)
		}
		return r, perr
	}
	return s.markPaused(ctx, r.ID, anyVersion, pr.Mode, actor, reason, reqID, res.ProviderRequestID)
}

// backToRunning undoes the pausing state after the provider refused the pause, and returns the row as it
// is then. A sandbox that somebody woke or ended meanwhile is left alone (db.ErrCloudStateConflict).
func (s *Service) backToRunning(ctx context.Context, r db.CloudSandboxRow, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	for range 5 {
		out, err := s.transition(ctx, r, protocol.CloudSandboxRunning, db.CloudSandboxPatch{BusyHolder: strp("")}, ev)
		if !errors.Is(err, db.ErrCloudStateConflict) {
			return out, err
		}
		cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
		if gerr != nil {
			return r, gerr
		}
		if r = cur; r.State != protocol.CloudSandboxPausing {
			break
		}
	}
	return r, db.ErrCloudStateConflict
}

// markPaused records a finished pause (ours, or the provider's own auto-pause seen by the
// reconciler, at the version it looked at) and meters the run.
func (s *Service) markPaused(ctx context.Context, id string, version int64, mode string, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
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
	runMS := int64(0)
	if r.LastRunningAt != nil {
		runMS = now.Sub(*r.LastRunningAt).Milliseconds()
	}
	s.meter(ctx, r, now)
	exp := now.Add(s.cfg.PausedRetention)
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxPaused, db.CloudSandboxPatch{PauseMode: strp(mode), PausedAt: timepp(&now), ExpiresAt: timepp(&exp),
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

// Kill ends a sandbox for good.
func (s *Service) Kill(ctx context.Context, id string, actor Actor, reason string) (db.CloudSandboxRow, error) {
	return s.killAt(ctx, id, anyVersion, actor, reason)
}

// killAt is Kill for a decision made on the row at version: it refuses with
// db.ErrCloudStateConflict when the sandbox changed since (a turn took it, a person extended it).
func (s *Service) killAt(ctx context.Context, id string, version int64, actor Actor, reason string) (db.CloudSandboxRow, error) {
	// Refuse busy idle kills BEFORE running saveWorkBeforeKill (e.g. POST /pause falling back to
	// Kill on a provider without pause) so a refused kill never mutates/saves work mid-turn.
	if reason == protocol.CloudEndIdle && s.Busy(id) {
		r, _ := s.db.GetCloudSandbox(ctx, id)
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	// Save user work before taking lockSandboxOp so up to 90s of network I/O never blocks
	// concurrent lease transitions on this sandbox (TON-213 + TON-217).
	if reason != protocol.CloudEndThreadDeleted && actor.Kind == protocol.CloudActorUser {
		if pre, perr := s.db.GetCloudSandbox(ctx, id); perr == nil && pre.State == protocol.CloudSandboxRunning {
			if pre, why := s.saveWorkBeforeKill(ctx, pre); why != nil {
				return s.keepNotPushed(ctx, pre, version, actor, reason, why)
			}
		}
	}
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
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	// Transition to Killing FIRST so a failed/cancelled transition never drops an active turn's
	// lease/heartbeat; Service.View gates Busy on CloudSandboxRunning so Killing never emits busy=true.
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxKilling, db.CloudSandboxPatch{BusyHolder: strp(""), EndReason: strp(reason)}, &db.CloudEventRow{Type: protocol.CloudEventKilling, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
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
	return s.markKilled(ctx, id, anyVersion, reason, actor, reqID, provReq)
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

// EndThread ends a thread's live sandbox (thread deleted, archived, or moved to a device).
// A running sandbox first saves uncommitted work as a WIP commit on the thread's branch (moved,
// archived); a deleted thread has nowhere to keep it. A sandbox whose branch ton618 refuses to push
// stays paused (keepNotPushed).
func (s *Service) EndThread(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, reason != protocol.CloudEndThreadDeleted)
}

// EndThreadNoSave ends a thread's live sandbox without running saveWorkBeforeKill (used when
// the caller already captured the sandbox's work synchronously before mutating the thread).
func (s *Service) EndThreadNoSave(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, false)
}

func (s *Service) endThread(ctx context.Context, threadID, reason string, saveFirst bool) {
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return
	}
	system := Actor{Kind: protocol.CloudActorSystem}
	if reason != protocol.CloudEndThreadDeleted && notPushed(live) && live.State != protocol.CloudSandboxRunning {
		s.logSandbox(live, "end thread (%s): kept, %s", reason, live.Error)
		return
	}
	if saveFirst {
		if r, why := s.saveWorkBeforeKill(ctx, live); why != nil {
			_, _ = s.keepNotPushed(ctx, r, anyVersion, system, reason, why)
			return
		}
	}
	if _, err := s.Kill(ctx, live.ID, system, reason); err != nil {
		s.logSandbox(live, "end thread: %v", err)
	}
}
