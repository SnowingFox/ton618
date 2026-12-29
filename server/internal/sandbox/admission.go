package sandbox

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// admitBilling checks credit admission of the workspace and the person before creating or resuming a sandbox.
func (s *Service) admitBilling(ctx context.Context, workspaceID, userID string) (code string, err error) {
	if s.OwnService(workspaceID) {
		return "", nil
	}
	return s.askBilling(ctx, workspaceID, userID)
}

func (s *Service) askBilling(ctx context.Context, workspaceID, userID string) (code string, err error) {
	if ok, c, msg := s.billing.AdmitSandbox(ctx, workspaceID, userID); !ok {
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

// admitUse asks billing before r runs for its person. The refusal is an event of the sandbox and says nothing against it. A turn
// that waits asks again, so its refusal is no event.
func (s *Service) admitUse(ctx context.Context, r db.CloudSandboxRow, waits bool) error {
	if s.onOwnService(r) {
		return nil
	}
	code, err := s.askBilling(ctx, r.WorkspaceID, r.OwnerUserID)
	if err == nil {
		return nil
	}
	if waits {
		return creditsErr(code, r, err)
	}
	_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventAdmissionRefused, Reason: code, Data: map[string]any{"error": err.Error()}})
	return &GateError{Code: code, RequestID: r.RequestID, SandboxID: r.ID, Err: err, transient: true}
}

// keepsWork reports whether a service may get somebody's work (TON-362): it can pause, and it says that no timer of
// its own deletes a paused sandbox. One that has not said so yet is asked now.
func (s *Service) keepsWork(ctx context.Context, e *svcEntry) bool {
	if c := e.driver.Capabilities(); c.Pause && !c.KeepsPaused {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		e.driver.Check(cctx, CallMeta{RequestID: NewRequestID()})
	}
	c := e.driver.Capabilities()
	return c.Pause && c.KeepsPaused
}

// createDiskFloor is how much of a provider's disk must be free for a new sandbox, wakeDiskFloor for a wake: kept
// ones can always be woken, and saved, when no new one starts any more.
const (
	createDiskFloor = 30.0
	wakeDiskFloor   = 5.0
)

// hasDisk reports whether the service has that much of its disk free, as far as it says so.
func (s *Service) hasDisk(e *svcEntry, percent float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return e.diskFree == nil || *e.diskFree >= percent
}

// orderedHealthyServices returns the enabled, healthy services for a workspace, sorted with prefer first, then by
// priority. Per-service MaxRunning caps are enforced atomically in Postgres under advisory locks
// (TON-272), not via an unlocked pre-read.
func (s *Service) orderedHealthyServices(workspaceID, prefer string, exclude map[string]bool) []*svcEntry {
	now := s.now()
	var out []*svcEntry
	for _, e := range s.entries() {
		if e == nil || exclude[e.row.ID] || !s.servesWorkspace(e, workspaceID) || !s.healthy(e, now) {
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

func (s *Service) serviceAdmissions(entries []*svcEntry, sizeID string) []db.CloudServiceAdmission {
	out := make([]db.CloudServiceAdmission, 0, len(entries))
	for _, e := range entries {
		size := s.sizeAt(e, sizeID)
		a := s.serviceAdmission(e)
		a.VCPU, a.MemoryMB, a.DiskMB = size.VCPU, size.MemoryMB, size.DiskMB
		out = append(out, a)
	}
	return out
}

func (s *Service) serviceAdmission(e *svcEntry) db.CloudServiceAdmission {
	s.mu.Lock()
	defer s.mu.Unlock()
	return db.CloudServiceAdmission{ServiceID: e.row.ID, Provider: e.row.Provider, MaxRunning: e.row.MaxRunning, MaxMemoryMB: e.balance.MemoryMB, Own: e.row.WorkspaceID != ""}
}

// sizeAt is the size a sandbox really gets at a service.
func (s *Service) sizeAt(e *svcEntry, id string) Size {
	size, ok := s.sizeFor(e, id)
	if !ok {
		size, _ = s.sizeFor(e, s.cfg.DefaultSize)
	}
	return size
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

// discard ends a sandbox that nobody ever used: its agent never came up, or its service is down. The thread is free
// at once; the reconciler goes on when the provider doesn't answer. A used one stays.
func (s *Service) discard(r db.CloudSandboxRow, reason, detail string) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cur, err := s.db.GetCloudSandbox(ctx, r.ID)
	if err != nil || (cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || s.Busy(r.ID))) {
		return
	}
	s.logSandbox(cur, "discard it (%s): %s", reason, errkind.Text(detail))
	if _, err := s.endAt(ctx, r.ID, anyVersion, db.CloudPermitUnused, db.CloudDiskUse{}, Actor{Kind: protocol.CloudActorSystem}, reason); err != nil {
		s.logSandbox(cur, "discard: %v", err)
	}
}

// cleanupFailedPausedResume puts a sandbox back to sleep whose provider woke it, when the wake could not be
// recorded or its agent did not come up (TON-272), so it costs nothing and holds no slot. Its own context,
// because the caller may be gone. One that nobody ever used is ended when forceRetire says so.
func (s *Service) cleanupFailedPausedResume(r db.CloudSandboxRow, e *svcEntry, detail string, forceRetire bool) {
	ctx, cancel := context.WithTimeout(context.Background(), pauseClaim)
	defer cancel()
	cur, err := s.db.GetCloudSandbox(ctx, r.ID)
	if err != nil || cur.State.Terminal() || cur.State == protocol.CloudSandboxKilling ||
		(cur.State == protocol.CloudSandboxRunning && (cur.BusyHolder != "" || cur.OpOpen || s.Busy(r.ID))) {
		return // the sweep looks at what the provider still has
	}
	s.releaseLease(r.ID)
	s.teardownNode(ctx, r.ID)
	if forceRetire && cur.UseCount == 0 {
		s.discard(cur, protocol.CloudEndCreateFailed, detail)
		return
	}
	if cur.OpSeq != r.OpSeq {
		return // another server is at it
	}
	if cur, err = s.transition(ctx, cur, protocol.CloudSandboxPausing, db.CloudSandboxPatch{EndHolds: true, ClaimFor: durp(pauseClaim)}, nil); err == nil {
		_, err = s.finishPause(ctx, e, cur, Actor{Kind: protocol.CloudActorSystem}, "resume_failed", r.RequestID)
	}
	if err != nil {
		s.logSandbox(r, "couldn't wake it (%s) or pause it again: %v", errkind.Text(detail), err)
	}
}
