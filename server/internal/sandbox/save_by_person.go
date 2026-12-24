package sandbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// pausedToSave is the reason of the pause after SaveNow. It never stops a turn (pauseSandbox).
const pausedToSave = "save"

// SaveNow saves the work of everybody in a sandbox for the person who asks, and pauses it, so that the proof stays true
// (TON-430). It wakes a paused one. It counts as a use: what an earlier save could not take is tried again. It never stops a
// turn (db.ErrConflict). A *KeptError says what can't be saved.
func (s *Service) SaveNow(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	switch {
	case err != nil:
		return r, err
	case r.UseCount == 0, r.State == protocol.CloudSandboxPaused && r.SaveOutcome == db.CloudSaveSaved:
		return r, nil
	case s.Busy(id) || r.BusyHolder != "":
		return r, fmt.Errorf("%w: a turn runs in the sandbox", db.ErrConflict)
	}
	// It goes on when they close the page, or when a proxy gives up on the request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endBudget)
	defer cancel()
	if r.State != protocol.CloudSandboxRunning {
		if r, err = s.Resume(ctx, id, actor); err != nil {
			return r, err
		}
	}
	if r, err = s.db.UseCloudSandboxAlone(ctx, id); err != nil { // also when a turn began after the look above
		return r, err
	}
	use := r.UseCount
	out, why := s.saveWork(ctx, r, anyVersion)
	if errors.Is(why, db.ErrConflict) || errors.Is(why, db.ErrCloudStateConflict) {
		return out, why
	}
	if why != nil {
		return s.keepUnsaved(ctx, use, out, why, actor, pausedToSave)
	}
	saved := func(cur db.CloudSandboxRow) bool {
		return cur.State == protocol.CloudSandboxRunning && cur.SaveOutcome == db.CloudSaveSaved
	}
	return s.whileSame(ctx, use, out, saved, func(version int64) (db.CloudSandboxRow, error) {
		return s.keepUsed(ctx, out, version, actor, pausedToSave, nil)
	})
}
