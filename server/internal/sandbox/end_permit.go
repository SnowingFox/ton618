package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sandbox that somebody used is deleted only with a permit (db.CloudEndPermit, TON-362). The permit is
// stored in the transaction that sets 'killing', and only this file asks a provider to delete. No save
// is a permit: until a saved copy can be verified, a used sandbox is paused and kept until its date.

// permitFor is the permit there is to end r now ("" = none: keep it).
func (s *Service) permitFor(r db.CloudSandboxRow, actor Actor, reason string) db.CloudEndPermit {
	switch {
	case reason == protocol.CloudEndThreadDeleted || actor.Kind == protocol.CloudActorUser:
		return db.CloudPermitPerson
	case r.UseCount == 0:
		return db.CloudPermitUnused
	case s.datePassed(r):
		return db.CloudPermitDate
	}
	return ""
}

// datePassed reports whether r is past the date until which it is kept.
func (s *Service) datePassed(r db.CloudSandboxRow) bool {
	return r.KeepUntil != nil && !s.now().Before(*r.KeepUntil)
}

// permitted reports whether r carries a permit for exactly this disk and use.
func permitted(r db.CloudSandboxRow) bool {
	return r.EndPermit != "" && r.EndPermit != db.CloudPermitGone && r.EndPermitRef == r.ProviderRef && r.EndPermitUse == r.UseCount
}

// endAt ends a sandbox at version with permit: the state and the permit first, then the provider.
func (s *Service) endAt(ctx context.Context, id string, version int64, permit db.CloudEndPermit, actor Actor, reason string) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil || r.State.Terminal() {
		unlockOp()
		return r, err
	}
	reqID := r.RequestID
	if actor.Kind == protocol.CloudActorUser {
		reqID = NewRequestID()
	}
	// The state first, so a refused end never drops an active turn's lease or heartbeat.
	if r.State != protocol.CloudSandboxKilling || !permitted(r) {
		out, err := s.db.PermitCloudSandboxEnd(ctx, id, version, permit, db.CloudSandboxPatch{BusyHolder: strp(""), EndReason: strp(reason)},
			&db.CloudEventRow{Type: protocol.CloudEventKilling, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, Data: map[string]any{"permit": string(permit)}})
		if err != nil {
			unlockOp()
			return r, err
		}
		r = out
		s.emit(r)
	}
	s.releaseLease(id)
	unlockOp()
	s.teardownNode(ctx, id)
	var provReq string
	if e := s.entry(r.ServiceID); e != nil && e.driver != nil && r.ProviderRef != "" {
		res, err := s.killPermitted(ctx, e, r, reqID)
		if provReq = res.ProviderRequestID; err != nil {
			s.logSandbox(r, "kill: %v", err) // it stays in killing, the reconciler goes on
			s.recordCallFailure(ctx, e, err)
			return r, err
		}
	}
	return s.markKilled(ctx, id, anyVersion, reason, actor, reqID, provReq)
}

// killPermitted deletes r's sandbox at the provider.
func (s *Service) killPermitted(ctx context.Context, e *svcEntry, r db.CloudSandboxRow, reqID string) (CallResult, error) {
	if !permitted(r) {
		return CallResult{}, db.ErrCloudNoPermit
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return e.driver.Kill(cctx, CallMeta{RequestID: reqID}, r.ProviderRef)
}

// discardFresh deletes a provider sandbox that this server made and never handed to anybody: a create
// that nobody waits for any more, or a connection test.
func (s *Service) discardFresh(e *svcEntry, reqID, ref string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := e.driver.Kill(ctx, CallMeta{RequestID: reqID}, ref)
	return err
}

// settleLeftover deals with a provider sandbox that runs although its row has ended: it is deleted when
// nobody ever used it or the row has a permit for it, else paused and kept.
func (s *Service) settleLeftover(ctx context.Context, r db.CloudSandboxRow, e *svcEntry, op string) {
	if e == nil || e.driver == nil || r.ProviderRef == "" {
		return
	}
	var err error
	if r.UseCount == 0 {
		err = s.discardFresh(e, r.RequestID, r.ProviderRef)
	} else if permitted(r) {
		_, err = s.killPermitted(ctx, e, r, r.RequestID)
	} else if e.driver.Capabilities().Pause {
		_, _, err = e.driver.Pause(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	}
	if err != nil {
		s.logSandbox(r, "%s: %v", op, err)
	}
}

// markGone records that the provider no longer has a sandbox. Nothing is deleted. When it was used, the
// event says that work may be lost.
func (s *Service) markGone(ctx context.Context, r db.CloudSandboxRow, version int64, reason, provReq string, cause error) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(r.ID)
	defer unlockOp()
	now := s.now()
	runMS := int64(0)
	if r.State == protocol.CloudSandboxRunning || r.State == protocol.CloudSandboxKilling {
		s.meter(ctx, r, now)
		if r.LastRunningAt != nil {
			runMS = now.Sub(*r.LastRunningAt).Milliseconds()
		}
	}
	data := map[string]any{"run_ms": runMS, "used": r.UseCount > 0}
	if cause != nil {
		data["error"] = cause.Error()
	}
	out, err := s.db.PermitCloudSandboxEnd(ctx, r.ID, version, db.CloudPermitGone,
		db.CloudSandboxPatch{EndedAt: &now, EndReason: strp(reason), BusyHolder: strp(""), ExpiresAt: nilTime(), AgentConnectedAt: nilTime()},
		&db.CloudEventRow{Type: protocol.CloudEventKilled, ActorKind: protocol.CloudActorProvider, Reason: reason, ProviderRequestID: provReq, Data: data})
	if err != nil {
		return r, err
	}
	s.emit(out)
	s.releaseLease(r.ID)
	s.teardownNode(context.WithoutCancel(ctx), r.ID)
	s.logSandbox(out, "gone at the provider (%s, used: %v)", reason, r.UseCount > 0)
	return out, nil
}

// markUsed counts a use before it begins. A snapshot build is not somebody's work.
func (s *Service) markUsed(ctx context.Context, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	if r.Kind != string(protocol.CloudSandboxKindThread) {
		return r, nil
	}
	return s.db.MarkCloudSandboxUsed(ctx, r.ID)
}

// Use counts a use of a running sandbox that is not a turn: a shell, a desktop or an edit in the browser. It
// comes before the use, and fails when the sandbox is not running any more.
func (s *Service) Use(ctx context.Context, id string) error {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.markUsed(ctx, r)
	return err
}

// keepDate is until when a sandbox that is paused now is kept. A date that a failed save set stays. So does the
// date of one whose wake did not get through: the provider still counts from the pause before, and would delete
// it before a later date.
func (s *Service) keepDate(r db.CloudSandboxRow) time.Time {
	waking := r.State == protocol.CloudSandboxResuming
	if r.KeepUntil != nil && (waking || notPushed(r)) {
		return *r.KeepUntil
	}
	if waking && r.PausedAt != nil {
		return r.PausedAt.Add(s.cfg.PausedRetention)
	}
	return s.now().Add(s.cfg.PausedRetention)
}

// recoverUnpermitted looks at a 'killing' without a permit, from an older server for example: it says
// nothing about the disk. What the provider still has is paused and kept.
func (s *Service) recoverUnpermitted(ctx context.Context, e *svcEntry, r db.CloudSandboxRow) {
	info, err := e.driver.Info(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		return
	}
	if info.State == ProviderGone {
		_, _ = s.markGone(ctx, r, r.StateVersion, firstNonEmpty(r.EndReason, protocol.CloudEndLost), "", nil)
		return
	}
	mode := info.PauseMode
	if info.State != ProviderPaused && info.State != ProviderStopped {
		pr, _, err := e.driver.Pause(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
		if err != nil && !errors.Is(err, ErrConflict) {
			s.logSandbox(r, "keep it, it was used and nothing allows its deletion: %v", err)
			return
		}
		mode = pr.Mode
	}
	if _, err := s.markPaused(ctx, r.ID, r.StateVersion, firstNonEmpty(mode, "filesystem"), Actor{Kind: protocol.CloudActorSystem}, "kept", r.RequestID, ""); err != nil {
		s.logSandbox(r, "keep it: %v", err)
	}
}
