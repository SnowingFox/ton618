package sandbox

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// admitBilling checks workspace credit admission before creating or resuming a sandbox.
func (s *Service) admitBilling(ctx context.Context, workspaceID string) (code string, err error) {
	if ok, c, msg := s.billing.AdmitSandbox(ctx, workspaceID); !ok {
		if c == "" {
			c = protocol.CloudErrOutOfCredits
		}
		if msg == "" {
			msg = ErrOutOfCredits.Error()
		}
		return c, fmt.Errorf("%w: %s", ErrOutOfCredits, msg)
	}
	return "", nil
}

// orderedHealthyServices returns enabled, healthy services sorted with prefer first, then by
// priority. Per-service MaxRunning caps are enforced atomically in Postgres under advisory locks
// (TON-272), not via an unlocked pre-read.
func (s *Service) orderedHealthyServices(prefer string, exclude map[string]bool) []*svcEntry {
	now := s.now()
	var out []*svcEntry
	for _, e := range s.entries() {
		if e == nil || exclude[e.row.ID] || !s.healthy(e, now) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := out[i].row.ID == prefer, out[j].row.ID == prefer
		if pi != pj {
			return pi
		}
		return out[i].row.Priority < out[j].row.Priority
	})
	return out
}

func serviceAdmissions(entries []*svcEntry) []db.CloudServiceAdmission {
	out := make([]db.CloudServiceAdmission, 0, len(entries))
	for _, e := range entries {
		out = append(out, db.CloudServiceAdmission{
			ServiceID:  e.row.ID,
			Provider:   e.row.Provider,
			MaxRunning: e.row.MaxRunning,
		})
	}
	return out
}

// recordRefusedCreate inserts a directly-failed sandbox record (never 'requested') so refused
// starts preserve their request ID and lifecycle event without ever occupying a live slot.
func (s *Service) recordRefusedCreate(
	ctx context.Context,
	row db.CloudSandboxRow,
	reason, errMsg, evType, actor string,
	req StartRequest,
) db.CloudSandboxRow {
	end := s.now()
	row.State = protocol.CloudSandboxFailed
	row.EndedAt = &end
	row.EndReason = reason
	row.Error = errMsg
	created, err := s.db.CreateCloudSandbox(ctx, row, db.CloudEventRow{
		Type:      evType,
		ToState:   string(protocol.CloudSandboxFailed),
		Reason:    reason,
		ActorKind: actor,
		ActorID:   req.OwnerUserID,
		TurnID:    req.TurnID,
		Data:      map[string]any{"error": errMsg},
	})
	if err == nil {
		row = created
		s.emit(row)
	}
	req.progress(protocol.SandboxStageFailed, errMsg, &row)
	return row
}

// killProviderRef best-effort terminates providerRef at e.driver with a bounded timeout.
func (s *Service) killProviderRef(ctx context.Context, r db.CloudSandboxRow, e *svcEntry, providerRef, op string) {
	if e == nil || e.driver == nil || providerRef == "" {
		return
	}
	kctx, kcancel := context.WithTimeout(ctx, 15*time.Second)
	defer kcancel()
	if _, kerr := e.driver.Kill(kctx, CallMeta{RequestID: r.RequestID}, providerRef); kerr != nil {
		s.logSandbox(r, "%s: %v", op, kerr)
	}
}

// retireFailedBootstrap immediately kills and retires a sandbox whose bootstrap failed, freeing
// billing, MaxRunning slots, cached connection, live node, and thread ownership (TON-272).
func (s *Service) retireFailedBootstrap(r db.CloudSandboxRow, e *svcEntry, providerRef, detail string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	unlockOp := s.lockSandboxOp(r.ID)
	cur, cerr := s.db.GetCloudSandbox(cleanupCtx, r.ID)
	if cerr == nil && cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || s.Busy(r.ID)) {
		unlockOp()
		return
	}
	s.releaseLease(r.ID)
	if cerr != nil || !cur.State.Terminal() {
		end := s.now()
		if cerr == nil && cur.State == protocol.CloudSandboxRunning {
			s.meter(cleanupCtx, cur, end)
		}
		reason := protocol.CloudEndCreateFailed
		_, err := s.forceTransition(cleanupCtx, r.ID, protocol.CloudSandboxKilled,
			db.CloudSandboxPatch{
				EndedAt:          &end,
				EndReason:        &reason,
				BusyHolder:       strp(""),
				ExpiresAt:        nilTime(),
				AgentConnectedAt: nilTime(),
				Error:            strp(detail),
			},
			&db.CloudEventRow{
				Type:      protocol.CloudEventKilled,
				Reason:    reason,
				ActorKind: protocol.CloudActorSystem,
				Data:      map[string]any{"detail": detail},
			})
		if err != nil {
			s.logSandbox(r, "retire failed bootstrap: %v", err)
		}
	}
	unlockOp()

	s.teardownNode(cleanupCtx, r.ID)
	s.killProviderRef(cleanupCtx, r, e, providerRef, "kill after failed bootstrap")
}

// cleanupFailedPausedResume cleans up after a paused/pausing/resuming sandbox's provider Connect
// succeeded but the DB transition to 'running' or daemon bootstrap failed (TON-272 / YM-1).
// Uses an independent bounded context so caller cancellation cannot abort cleanup: tears down
// cached conn & node, and either pauses & restores 'paused' (when !forceRetire and Pause is
// supported) or retires & kills the sandbox so no billed running sandbox or MaxRunning slot leaks.
func (s *Service) cleanupFailedPausedResume(r db.CloudSandboxRow, e *svcEntry, providerRef, detail string, forceRetire bool) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	fresh, gerr := s.db.GetCloudSandbox(cleanupCtx, r.ID)
	if gerr == nil && fresh.State == protocol.CloudSandboxRunning && (fresh.BusyHolder != "" || s.Busy(r.ID)) {
		return
	}
	s.releaseLease(r.ID)
	s.teardownNode(cleanupCtx, r.ID)

	if gerr == nil && (fresh.State.Terminal() || fresh.State == protocol.CloudSandboxKilling) {
		s.killProviderRef(cleanupCtx, r, e, providerRef, "kill after failed resume")
		return
	}

	// Files that exist only on its disk: never delete it for an agent that didn't start.
	keep := unsaved(r)
	if (!forceRetire || keep) && e != nil && e.driver != nil && e.driver.Capabilities().Pause && providerRef != "" {
		pctx, pcancel := context.WithTimeout(cleanupCtx, 15*time.Second)
		pr, pres, perr := e.driver.Pause(pctx, CallMeta{RequestID: r.RequestID}, providerRef)
		pcancel()
		if perr == nil {
			unlockOp := s.lockSandboxOp(r.ID)
			cur, cerr := s.db.GetCloudSandbox(cleanupCtx, r.ID)
			if cerr == nil && (cur.State.Terminal() || cur.State == protocol.CloudSandboxKilling) {
				unlockOp()
				s.killProviderRef(cleanupCtx, r, e, providerRef, "kill after concurrent end during resume cleanup")
				return
			}
			if cerr == nil && cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || s.Busy(r.ID)) {
				unlockOp()
				return
			}
			if cerr == nil {
				s.releaseLease(r.ID)
				now := s.now()
				if cur.State == protocol.CloudSandboxRunning {
					s.meter(cleanupCtx, cur, now)
				}
				exp := s.keepUntil(cur, now)
				_, terr := s.transition(cleanupCtx, cur, protocol.CloudSandboxPaused,
					db.CloudSandboxPatch{
						PauseMode:        strp(pr.Mode),
						PausedAt:         timepp(&now),
						ExpiresAt:        timepp(&exp),
						BusyHolder:       strp(""),
						AgentConnectedAt: nilTime(),
					},
					&db.CloudEventRow{
						Type:              protocol.CloudEventPaused,
						ActorKind:         protocol.CloudActorSystem,
						Reason:            "resume_failed",
						RequestID:         r.RequestID,
						ProviderRequestID: pres.ProviderRequestID,
						Data:              map[string]any{"pause_mode": pr.Mode, "error": detail},
					})
				unlockOp()
				if terr == nil {
					s.teardownNode(cleanupCtx, r.ID)
					return
				}
			} else {
				unlockOp()
			}
		}
	}

	if keep {
		// It couldn't be paused either. Its provider pauses it at the timeout, and the reconciler
		// tries the save again.
		s.logSandbox(r, "failed resume (%s): kept for its unsaved files", detail)
		return
	}
	s.retireFailedBootstrap(r, e, providerRef, detail)
}
