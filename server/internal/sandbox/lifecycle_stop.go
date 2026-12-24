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
	return s.pauseSandbox(ctx, id, anyVersion, actor, reason, false)
}

// pauseSandbox pauses at version. keep: instead of an end for reason, so a running turn stops it only where it
// would have stopped the end.
func (s *Service) pauseSandbox(ctx context.Context, id string, version int64, actor Actor, reason string, keep bool) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	r, err := s.db.GetCloudSandbox(ctx, id)
	force := reason == protocol.CloudEndMaxRun || (keep && reason != protocol.CloudEndIdle)
	e := s.entry(r.ServiceID)
	switch {
	case err != nil:
	case r.State != protocol.CloudSandboxRunning:
		err = fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	case version != anyVersion && r.StateVersion != version:
		err = db.ErrCloudStateConflict
	case !force && (s.Busy(id) || r.BusyHolder != ""): // here, or on another server
		err = fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	case e == nil || e.driver == nil:
		err = errors.New(s.serviceProblem(e))
	case !e.driver.Capabilities().Pause:
		err = fmt.Errorf("%w: this service can't pause a sandbox", ErrUnsupported)
	}
	if err != nil {
		unlockOp()
		return r, err
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	// The state first, so a conflict never drops an active turn's lease or heartbeat. Without keep no save came before.
	r, err = s.transition(ctx, r, protocol.CloudSandboxPausing, db.CloudSandboxPatch{EndHolds: true, LookAgain: !keep, ClaimFor: durp(pauseClaim)},
		&db.CloudEventRow{Type: protocol.CloudEventPausing, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID})
	if err != nil {
		unlockOp()
		return r, err
	}
	s.releaseLease(id)
	unlockOp()
	return s.finishPause(ctx, e, r, actor, reason, reqID)
}

// backToRunning undoes the pausing state after the provider refused the pause, and returns the row as it
// is then. A sandbox that somebody woke or ended meanwhile is left alone (db.ErrCloudStateConflict).
func (s *Service) backToRunning(ctx context.Context, r db.CloudSandboxRow, why string, ev *db.CloudEventRow) (db.CloudSandboxRow, error) {
	op := r.OpSeq
	for range 5 {
		out, err := s.transition(ctx, r, protocol.CloudSandboxRunning, db.CloudSandboxPatch{EndHolds: true, LookAgain: true, PauseError: &why, Op: &op}, ev)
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

// markPaused records a finished pause (ours, or the provider's own one seen by the reconciler, at the version it
// looked at) and meters the run. info is what the provider says about it.
func (s *Service) markPaused(ctx context.Context, id string, version int64, info Info, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	return s.writePaused(ctx, id, version, nil, info, actor, reason, reqID, provReq)
}

// markPausedBy is markPaused for the server that holds r's claim. Another one's claim refuses it.
func (s *Service) markPausedBy(ctx context.Context, r db.CloudSandboxRow, info Info, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
	return s.writePaused(ctx, r.ID, anyVersion, &r.OpSeq, info, actor, reason, reqID, provReq)
}

func (s *Service) writePaused(ctx context.Context, id string, version int64, op *int64, info Info, actor Actor, reason, reqID, provReq string) (db.CloudSandboxRow, error) {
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
	// A wake that did not get through left it paused all along.
	at := info.PausedAt
	if at.IsZero() && r.State == protocol.CloudSandboxResuming && r.PausedAt != nil {
		at = *r.PausedAt
	}
	if at.IsZero() || at.After(now) {
		at = now
	}
	runMS := int64(0)
	if r.LastRunningAt != nil {
		runMS = at.Sub(*r.LastRunningAt).Milliseconds()
	}
	s.meter(ctx, r, at)
	r.ProviderUntil = s.providerUntil(r, info)
	exp := shownDate(r)
	if exp.IsZero() {
		exp = at.Add(s.cfg.PausedRetention) // nobody used it
	}
	mode := firstNonEmpty(info.PauseMode, "filesystem")
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxPaused, db.CloudSandboxPatch{PauseMode: strp(mode), PauseError: strp(""), PausedAt: timepp(&at),
		ExpiresAt: timepp(&exp), ProviderUntil: timepp(r.ProviderUntil), Op: op, EndHolds: true, AgentConnectedAt: nilTime(),
		LookAgain: r.State != protocol.CloudSandboxPausing}, // it ran until the provider paused it
		&db.CloudEventRow{Type: protocol.CloudEventPaused, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, ProviderRequestID: provReq,
			Data: map[string]any{"pause_mode": mode, "run_ms": runMS, "vcpu": r.VCPU, "memory_mb": r.MemoryMB}})
	if err != nil {
		return r, err
	}
	s.releaseLease(id)
	s.dropConn(id)
	return r, nil
}

// legacyRetention is what a provider that does not confirm "kept without an end" gives a paused sandbox at least.
const legacyRetention = 7 * 24 * time.Hour

// providerUntil is when the provider itself may delete a paused sandbox (nil = never). When it doesn't say since
// when it is paused, that counts from the last moment we know it ran.
func (s *Service) providerUntil(r db.CloudSandboxRow, info Info) *time.Time {
	if !info.DeletesAt.IsZero() {
		return &info.DeletesAt
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil || e.driver.Capabilities().KeepsPaused {
		return nil
	}
	from := info.PausedAt
	for _, t := range []*time.Time{r.PausedAt, r.LastActiveAt, r.LastRunningAt} {
		if from.IsZero() && t != nil {
			from = *t
		}
	}
	if from.IsZero() {
		from = r.RequestedAt
	}
	at := from.Add(legacyRetention)
	return &at
}

// Seen is what a person saw when they chose to end a sandbox: this disk, its use and what was not saved, and NoSave when
// they were told that the work in it is not saved first.
type Seen struct {
	Disk   db.CloudDiskUse
	NoSave bool
}

// Kill ends a sandbox for the person who asked, or for this server. seen is what the person decided about. The work of a running one is saved first. When that fails, they hear why and it is paused;
// ending it again is their choice to delete it without saving. A used one that no person decided about is kept.
func (s *Service) Kill(ctx context.Context, id string, seen Seen, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.State.Terminal() {
		return r, err
	}
	if reason == protocol.CloudEndIdle && s.Busy(id) {
		return r, fmt.Errorf("%w: sandbox is busy with an active turn", db.ErrConflict)
	}
	person := actor.Kind == protocol.CloudActorUser
	switch {
	case r.UseCount == 0:
		return s.endAt(ctx, id, anyVersion, db.CloudPermitUnused, db.CloudDiskUse{}, actor, reason)
	case !person:
		return s.keepUsed(ctx, r, anyVersion, actor, reason, nil)
	case !seen.Disk.Covers(r.Disk()), !savesFirst(r) && !seen.NoSave && r.SaveOutcome != db.CloudSaveSaved: // the save they counted on can't run any more
		return r, &DisksInUseError{Disks: []db.CloudDiskUse{r.Disk()}}
	case savesFirst(r):
		out, why := s.saveWork(ctx, r, anyVersion)
		if errors.Is(why, db.ErrConflict) || errors.Is(why, db.ErrCloudStateConflict) {
			return out, why
		}
		if why != nil {
			return s.keepUsed(ctx, out, anyVersion, actor, reason, why)
		}
	}
	return s.endAt(ctx, id, anyVersion, db.CloudPermitPerson, seen.Disk, actor, reason)
}

// savesFirst reports whether the work of a running sandbox is saved before a person ends it. Not when a full save of it
// has shown that something stays behind: then they know that, and ending it is their choice. A failed push at the end of
// a turn is no such save.
func savesFirst(r db.CloudSandboxRow) bool {
	return r.State == protocol.CloudSandboxRunning && !r.Spare && r.SaveOutcome != db.CloudSaveRefused && r.SaveOutcome != db.CloudSaveUnproven &&
		(r.SaveFailure == 0 || r.SaveTries == 0 || r.StateReason == protocol.CloudStateLeftOut)
}

// DisksInUseError: the person has not decided about these disks, or about work that came later.
type DisksInUseError struct{ Disks []db.CloudDiskUse }

func (e *DisksInUseError) Error() string {
	return "the sandbox has work that may be only there: confirm that it is deleted too"
}
func (e *DisksInUseError) Is(target error) bool { return target == db.ErrCloudNoPermit }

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
	r, err = s.transitionAt(ctx, id, version, protocol.CloudSandboxKilled, db.CloudSandboxPatch{EndedAt: &now, EndReason: strp(reason), EndHolds: true, ExpiresAt: nilTime(), AgentConnectedAt: nilTime()},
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

// EndThread is called when a thread no longer runs in its sandbox, because it was archived or moved to a device. Its
// work is saved to the thread's branch as far as that goes, and a used sandbox is paused and kept until its date.
func (s *Service) EndThread(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, true)
}

// EndThreadNoSave is EndThread for a caller that has already captured the sandbox's work.
func (s *Service) EndThreadNoSave(ctx context.Context, threadID, reason string) {
	s.endThread(ctx, threadID, reason, false)
}

func (s *Service) endThread(ctx context.Context, threadID, reason string, saveFirst bool) {
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return // there is none
	}
	if left, err := s.leaveShared(ctx, live, threadID, saveFirst); err != nil || left {
		if err != nil {
			s.logSandbox(live, "a thread leaves it: %v", err) // it stays a member, and the disk stays
		}
		return
	}
	if live.UseCount > 0 && live.State != protocol.CloudSandboxRunning {
		return // it is kept already
	}
	system := Actor{Kind: protocol.CloudActorSystem}
	if live.UseCount == 0 {
		if _, err := s.endAt(ctx, live.ID, anyVersion, db.CloudPermitUnused, db.CloudDiskUse{}, system, reason); err != nil {
			s.logSandbox(live, "end thread: %v", err)
		}
		return
	}
	var why error
	if saveFirst {
		if live, why = s.saveWork(ctx, live, anyVersion); errors.Is(why, db.ErrConflict) || errors.Is(why, db.ErrCloudStateConflict) {
			return // another server saves it and then pauses it, or somebody uses it
		}
	}
	if _, err := s.keepUsed(ctx, live, anyVersion, system, reason, why); err != nil && why == nil {
		s.logSandbox(live, "end thread (%s): %v", reason, err)
	}
}

// EndDeletedThreads deletes the sandboxes whose permit the deletion of their threads stored.
func (s *Service) EndDeletedThreads(ctx context.Context, rows []db.CloudSandboxRow) {
	for _, r := range rows {
		s.emit(r)
		s.releaseLease(r.ID)
		s.teardownNode(ctx, r.ID)
		_, _ = s.finishEnd(ctx, r, Actor{Kind: protocol.CloudActorUser}, r.RequestID)
	}
}
