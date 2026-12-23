package sandbox

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Kept is what an operator should look at (protocol.CloudKept).
type Kept struct {
	CantPause, CantSave, Leftovers []db.CloudSandboxRow
	Waiting                        int
}

// KeptOverview lists what an operator should look at: sandboxes that can't be paused, those whose last save can't run,
// and disks that no thread uses any more (sweepOrphans).
func (s *Service) KeptOverview(ctx context.Context) (out Kept, err error) {
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		return out, err
	}
	now := s.now()
	for _, r := range rows {
		switch {
		case r.Spare && (r.ProviderRef == "" || r.UseCount == 0 || r.State == protocol.CloudSandboxKilling): // it ends or is settled by itself
		case r.Spare:
			out.Leftovers = append(out.Leftovers, r)
		case r.State == protocol.CloudSandboxRunning && r.PauseError != "":
			out.CantPause = append(out.CantPause, r)
		case r.UseCount == 0 || r.KeepUntil == nil || now.Before(*r.KeepUntil):
		case r.SaveOutcome == db.CloudSaveNoResult || r.RefusalOld && lastSaves(r) >= maxLastSaves:
			out.CantSave = append(out.CantSave, r)
		case r.SaveOutcome != db.CloudSaveSaved:
			out.Waiting++
		}
	}
	return out, nil
}

// NeedsOperator is how many sandboxes an operator should look at. Those that wait for their person are not among them. It is in the server's health answer, so a monitor
// can raise an alert.
func (s *Service) NeedsOperator(ctx context.Context) int {
	kept, err := s.KeptOverview(ctx)
	if err != nil {
		return 0
	}
	return len(kept.CantPause) + len(kept.CantSave) + len(kept.Leftovers)
}

// KeepProjectSandboxes saves and pauses the sandboxes of a deleted project. Their threads stay, and so does the
// work. One with a running turn is paused when it is idle.
func (s *Service) KeepProjectSandboxes(ctx context.Context, projectID string) {
	rows, err := s.db.ListLiveCloudSandboxes(ctx)
	if err != nil {
		s.logf("cloud: sandboxes of the deleted project %s: %v", projectID, err)
		return
	}
	for _, r := range rows {
		if projectID == "" || r.ProjectID != projectID || r.ThreadID == "" || r.State != protocol.CloudSandboxRunning || r.BusyHolder != "" || s.Busy(r.ID) {
			continue
		}
		unlock, err := s.tryLockThread(ctx, r.ThreadID)
		if err != nil {
			continue // a turn is starting: it is paused when it is idle
		}
		s.rest(ctx, r, protocol.CloudEndIdle)
		unlock()
	}
}
