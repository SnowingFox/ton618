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

// inUseError is what the person reads when somebody works in the sandbox: why it isn't saved now, and what to do.
type inUseError struct{ err error }

func (e inUseError) Error() string {
	return "A turn has started in this sandbox, so it isn't paused and doesn't count as saved. Save it again after that turn"
}
func (e inUseError) Unwrap() error { return e.err }

func inUse(err error) error {
	if errors.Is(err, db.ErrConflict) || errors.Is(err, db.ErrCloudStateConflict) {
		return inUseError{err}
	}
	return err
}

// SaveNow saves the work of everybody in a sandbox for the person who asks, and pauses it, so that the proof stays true
// (TON-430). It wakes a paused one. It counts as a use: what an earlier save found, good or bad, is
// looked at again. It never stops a
// turn (db.ErrConflict). A *KeptError says what can't be saved.
func (s *Service) SaveNow(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.saveNow(ctx, id, actor)
	if cur, gerr := s.db.GetCloudSandbox(ctx, id); err != nil && gerr == nil && (cur.BusyHolder != "" || s.Busy(id)) {
		return r, inUse(err)
	}
	return r, err
}

func (s *Service) saveNow(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	switch {
	case err != nil:
		return r, err
	case r.UseCount == 0:
		return r, nil
	case s.Busy(id) || r.BusyHolder != "":
		return r, fmt.Errorf("%w: a turn runs in the sandbox", db.ErrConflict)
	}
	ctx = withSaveBy(ctx, actor)
	if why := s.waits(ctx, r); errors.Is(why, ErrWaitsForPerson) { // it needs somebody else, so what is noted stays
		return r, &KeptError{Why: why, How: "Nothing was changed"}
	}
	// It goes on when they close the page, or when a proxy gives up on the request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endBudget)
	defer cancel()
	if r.State != protocol.CloudSandboxRunning {
		if r, err = s.Resume(ctx, id, actor); err != nil {
			return r, err
		}
	}
	if r, err = s.takeOver(ctx, r, false); err != nil {
		return r, err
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
