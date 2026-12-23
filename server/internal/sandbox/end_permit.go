package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A disk is deleted only with a permit (TON-362). The database gives it, in the transaction that sets 'killing'
// (db.PermitCloudSandboxEnd), and Driver.Kill takes nothing else. 'killed' is written only when the provider
// confirms that the disk is gone. Nothing that can fail on the way deletes anything.

// EndPermit is the stored permit to delete one disk. Only PermitOf makes one.
type EndPermit struct{ ref string }

// Ref is the provider's sandbox that may be deleted.
func (p EndPermit) Ref() string { return p.ref }

// PermitOf reads the permit out of a row, also after a crash. It is for this use and this failure of its disk.
func PermitOf(r db.CloudSandboxRow) (EndPermit, error) {
	if r.State != protocol.CloudSandboxKilling || r.EndPermit == "" || r.EndPermit == db.CloudPermitGone ||
		r.ProviderRef == "" || r.EndPermitUse != r.UseCount || r.EndPermitFail != r.SaveFailure {
		return EndPermit{}, db.ErrCloudNoPermit
	}
	return EndPermit{ref: r.ProviderRef}, nil
}

// endAt ends a sandbox at version, when the database permits it. confirmed is a person's decision.
func (s *Service) endAt(ctx context.Context, id string, version int64, permit db.CloudEndPermit, confirmed db.CloudDiskUse, actor Actor, reason string) (db.CloudSandboxRow, error) {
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
	if _, perr := PermitOf(r); perr != nil {
		out, err := s.db.PermitCloudSandboxEnd(ctx, id, version, permit, confirmed, db.CloudSandboxPatch{BusyHolder: strp(""), EndReason: strp(reason)},
			&db.CloudEventRow{Type: protocol.CloudEventKilling, ActorKind: actor.Kind, ActorID: actor.ID, Reason: reason, RequestID: reqID, Data: map[string]any{"permit": string(permit)}})
		if err != nil {
			unlockOp()
			return r, err // a refused end leaves a running turn alone
		}
		r = out
		s.emit(r)
	}
	s.releaseLease(id)
	unlockOp()
	s.teardownNode(ctx, id)
	return s.finishEnd(ctx, r, actor, reqID)
}

// finishEnd deletes what r has a permit for. When the provider does not confirm it, the row stays 'killing' and
// the reconciler goes on.
func (s *Service) finishEnd(ctx context.Context, r db.CloudSandboxRow, actor Actor, reqID string) (db.CloudSandboxRow, error) {
	provReq := ""
	if r.ProviderRef != "" {
		permit, err := PermitOf(r)
		if err != nil {
			return r, err
		}
		e := s.entry(r.ServiceID)
		if e == nil || e.driver == nil || !s.reachable(e, s.now()) {
			return r, nil
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		res, err := e.driver.Kill(cctx, CallMeta{RequestID: reqID}, permit)
		cancel()
		if provReq = res.ProviderRequestID; err != nil {
			s.logSandbox(r, "delete: %v", err)
			s.recordCallFailure(ctx, e, err)
			return r, err
		}
	}
	return s.markKilled(ctx, r.ID, anyVersion, r.EndReason, actor, reqID, provReq)
}

// markGone records that the provider no longer has a sandbox. Nothing is deleted. When it was used, the
// event says that work may be lost, unless its end was permitted: then this is the answer that was missing.
func (s *Service) markGone(ctx context.Context, r db.CloudSandboxRow, version int64, reason, provReq string, cause error) (db.CloudSandboxRow, error) {
	if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err != nil || cur.State.Terminal() {
		return cur, err
	} else if _, perr := PermitOf(cur); perr == nil {
		return s.markKilled(ctx, r.ID, anyVersion, cur.EndReason, Actor{Kind: protocol.CloudActorSystem}, cur.RequestID, provReq)
	}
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
	out, err := s.db.PermitCloudSandboxEnd(ctx, r.ID, version, db.CloudPermitGone, db.CloudDiskUse{},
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

// Use counts a use of a running sandbox that is not a turn: a shell, a desktop or an edit in the browser. It
// comes before the use, and the database refuses it during a pause and after the date.
func (s *Service) Use(ctx context.Context, id string) error {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return err
	}
	_, err = s.countUse(ctx, r, "")
	return err
}

// countUse counts a use of r and gives holder the lease. A snapshot build is not somebody's work.
func (s *Service) countUse(ctx context.Context, r db.CloudSandboxRow, holder string) (db.CloudSandboxRow, error) {
	if r.Kind != string(protocol.CloudSandboxKindThread) {
		if holder == "" || r.BusyHolder != "" {
			return r, nil
		}
		return s.transition(ctx, r, "", db.CloudSandboxPatch{BusyHolder: &holder}, nil)
	}
	out, err := s.db.UseCloudSandbox(ctx, r.ID, holder)
	if err == nil {
		s.emit(out)
	}
	return out, err
}

// recoverUnpermitted looks at a 'killing' without a permit, from an older server for example: it says
// nothing about the disk. What the provider still has is paused and kept.
func (s *Service) recoverUnpermitted(ctx context.Context, e *svcEntry, r db.CloudSandboxRow) {
	info, err := s.providerInfo(ctx, e, r)
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		return
	}
	if info.State == ProviderGone {
		_, _ = s.markGone(ctx, r, r.StateVersion, firstNonEmpty(r.EndReason, protocol.CloudEndLost), "", nil)
		return
	}
	if info.State != ProviderPaused && info.State != ProviderStopped {
		pr, _, err := e.driver.Pause(ctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
		if err != nil && !errors.Is(err, ErrConflict) {
			s.logSandbox(r, "keep it, it was used and nothing allows its deletion: %v", err)
			return
		}
		info.PauseMode = pr.Mode
	}
	if _, err := s.markPaused(ctx, r.ID, r.StateVersion, info, Actor{Kind: protocol.CloudActorSystem}, "kept", r.RequestID, ""); err != nil {
		s.logSandbox(r, "keep it: %v", err)
	}
}
