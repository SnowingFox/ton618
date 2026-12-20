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

// retireFailedBootstrap immediately kills and retires a freshly created sandbox whose bootstrap
// failed, freeing billing, MaxRunning slots, and thread ownership (TON-272).
func (s *Service) retireFailedBootstrap(r db.CloudSandboxRow, e *svcEntry, providerRef, detail string) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	unlockOp := s.lockSandboxOp(r.ID)
	s.releaseLease(r.ID)
	end := s.now()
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
	unlockOp()

	s.teardownNode(cleanupCtx, r.ID)
	if e != nil && e.driver != nil && providerRef != "" {
		kctx, kcancel := context.WithTimeout(cleanupCtx, 15*time.Second)
		defer kcancel()
		if _, kerr := e.driver.Kill(kctx, CallMeta{RequestID: r.RequestID}, providerRef); kerr != nil {
			s.logSandbox(r, "kill after failed bootstrap: %v", kerr)
		}
	}
}
