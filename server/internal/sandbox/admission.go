package sandbox

import (
	"context"
	"errors"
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

// retireFailedBootstrap ends a fresh sandbox whose agent never came up, so it holds no slot and no
// thread, and costs nothing (TON-272). Nobody has used it.
func (s *Service) retireFailedBootstrap(r db.CloudSandboxRow, detail string) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cur, err := s.db.GetCloudSandbox(ctx, r.ID)
	if err == nil && cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || s.Busy(r.ID)) {
		return
	}
	if err == nil && cur.State == protocol.CloudSandboxRunning {
		s.meter(ctx, cur, s.now())
	}
	s.retire(ctx, r, protocol.CloudEndCreateFailed, detail)
}

// cleanupFailedPausedResume puts a sandbox back to sleep whose provider woke it, when the wake could not be
// recorded or its agent did not come up (TON-272), so it costs nothing and holds no slot. Its own context,
// because the caller may be gone. One that nobody ever used is ended when forceRetire says so or when it
// can't be paused.
func (s *Service) cleanupFailedPausedResume(r db.CloudSandboxRow, e *svcEntry, detail string, forceRetire bool) {
	ctx, cancel := context.WithTimeout(context.Background(), pauseClaim)
	defer cancel()
	cur, err := s.db.GetCloudSandbox(ctx, r.ID)
	if err != nil || (cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || s.Busy(r.ID))) {
		return
	}
	s.releaseLease(r.ID)
	s.teardownNode(ctx, r.ID)
	if cur.State.Terminal() || cur.State == protocol.CloudSandboxKilling {
		s.settleLeftover(ctx, cur, e, "end after a failed wake")
		return
	}
	if forceRetire && cur.UseCount == 0 {
		s.retireFailedBootstrap(cur, detail)
		return
	}
	if cur.OpSeq != r.OpSeq {
		return // another server is at it
	}
	if cur, err = s.transition(ctx, cur, protocol.CloudSandboxPausing, db.CloudSandboxPatch{BusyHolder: strp(""), ClaimFor: durp(pauseClaim)}, nil); err == nil {
		cur, err = s.finishPause(ctx, e, cur, Actor{Kind: protocol.CloudActorSystem}, "resume_failed", r.RequestID, false)
	}
	if err == nil {
		return
	}
	s.logSandbox(r, "couldn't wake it (%s) or pause it again: %v", detail, err)
	if fresh, gerr := s.db.GetCloudSandbox(ctx, r.ID); gerr == nil && (fresh.State.Terminal() || fresh.State == protocol.CloudSandboxKilling) {
		s.settleLeftover(ctx, fresh, e, "end after a failed wake")
	} else if cur.UseCount == 0 && !errors.Is(err, db.ErrCloudStateConflict) {
		s.retireFailedBootstrap(cur, detail)
	}
}
