package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// endBudget is how long an End may take that wakes the sandbox and saves its work first.
const endBudget = 10 * time.Minute

// Kill ends a sandbox for the person who asked, or for this server. seen is what the person decided about. The work is
// saved first, and a paused sandbox is woken for that (TON-451). When it can't be saved, they hear why and it is paused;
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
	case !seen.Disk.Covers(r.Disk()), !s.savesFirst(r) && !seen.NoSave: // the save they counted on can't run any more
		return r, &DisksInUseError{Disks: []db.CloudDiskUse{r.Disk()}}
	case s.savesFirst(r):
		// They have decided. It goes on when they close the page, or when a proxy gives up on the request.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), endBudget)
		defer cancel()
		out, done, err := s.saveBeforeEnd(ctx, r, actor, reason)
		if done || err != nil {
			return out, err
		}
		return s.endSaved(ctx, r.UseCount, out, seen, actor, reason)
	}
	return s.endAt(ctx, id, anyVersion, db.CloudPermitPerson, seen.Disk, actor, reason)
}

// endSaved ends r while the save of its work still counts. The save says nothing about what changes after it.
func (s *Service) endSaved(ctx context.Context, use int64, r db.CloudSandboxRow, seen Seen, actor Actor, reason string) (db.CloudSandboxRow, error) {
	was := r.State
	saved := func(cur db.CloudSandboxRow) bool { return cur.State == was && cur.SaveOutcome == db.CloudSaveSaved }
	out, err := s.whileSame(ctx, use, r, saved, func(version int64) (db.CloudSandboxRow, error) {
		return s.endAt(ctx, r.ID, version, db.CloudPermitPerson, seen.Disk, actor, reason)
	})
	if errors.Is(err, db.ErrCloudStateConflict) && was == protocol.CloudSandboxRunning && out.State == was && out.SaveOutcome != db.CloudSaveSaved {
		return s.keepUnsaved(ctx, use, out, unproven{errors.New("the work changed after it was saved")}, actor, reason)
	}
	return out, err
}

// keepUnsaved pauses r instead of its end and says why, unless somebody has started to use it.
func (s *Service) keepUnsaved(ctx context.Context, use int64, r db.CloudSandboxRow, why error, actor Actor, reason string) (db.CloudSandboxRow, error) {
	if r.UseCount == use {
		r = s.toldWhy(ctx, r, why)
	}
	runs := func(cur db.CloudSandboxRow) bool { return cur.State == protocol.CloudSandboxRunning }
	return s.whileSame(ctx, use, r, runs, func(version int64) (db.CloudSandboxRow, error) {
		return s.keepUsed(ctx, r, version, actor, reason, why)
	})
}

// whileSame does do at the version of r, as long as nobody has used the sandbox since use and same holds. A heartbeat or
// the meter changes the version too, so after a conflict it looks again. Every turn that takes the sandbox counts a use.
func (s *Service) whileSame(ctx context.Context, use int64, r db.CloudSandboxRow, same func(db.CloudSandboxRow) bool, do func(version int64) (db.CloudSandboxRow, error)) (db.CloudSandboxRow, error) {
	for try := 1; ; try++ {
		if r.UseCount != use || !same(r) {
			return r, db.ErrCloudStateConflict
		}
		out, err := do(r.StateVersion)
		if !errors.Is(err, db.ErrCloudStateConflict) || try == 5 {
			return out, err
		}
		cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
		if gerr != nil {
			return out, gerr
		}
		r = cur
	}
}

// saveBeforeEnd saves the work of r for the person who ends it. Without an error everything was saved when out was read,
// or done says that the sandbox is gone already.
func (s *Service) saveBeforeEnd(ctx context.Context, r db.CloudSandboxRow, actor Actor, reason string) (out db.CloudSandboxRow, done bool, err error) {
	use, ctx := r.UseCount, withSaveBy(ctx, actor)
	if r.State != protocol.CloudSandboxRunning {
		// Also when an earlier save found everything saved: the remote can have lost the branch since then (TON-467).
		_, err := s.Resume(ctx, r.ID, actor)
		cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
		switch {
		case gerr != nil:
			return r, false, gerr
		case cur.State.Terminal():
			return cur, true, nil // the provider doesn't have it any more
		case cur.UseCount != use, err == nil && cur.State != protocol.CloudSandboxRunning:
			return cur, false, db.ErrCloudStateConflict // a turn was faster, or it was paused again
		case err == nil:
			r = cur
		case errors.Is(err, db.ErrCloudStateConflict), errors.Is(err, db.ErrConflict) && !underway(cur), errors.Is(err, ErrStartsHeld),
			underway(cur) && cur.OpOpen, cur.State == protocol.CloudSandboxRunning:
			return cur, false, err // it works again in a moment
		default:
			why := fmt.Errorf("the sandbox can't be woken to save its work: %w", err)
			if cur = s.toldWhy(ctx, cur, why); cur.UseCount != use {
				return cur, false, db.ErrCloudStateConflict
			}
			how := "It stays paused and keeps the work"
			if cur.State != protocol.CloudSandboxPaused { // nobody knows yet whether it woke up
				how = "The sandbox keeps the work"
			}
			return cur, false, &KeptError{Why: why, How: how + " at least until " + shownDate(cur).UTC().Format("Jan 2, 15:04 UTC") + ". End it again to delete it"}
		}
	}
	out, why := s.saveWork(ctx, r, anyVersion)
	switch {
	case errors.Is(why, db.ErrConflict), errors.Is(why, db.ErrCloudStateConflict):
		return out, false, why
	case why != nil:
		out, err = s.keepUnsaved(ctx, use, out, why, actor, reason)
	}
	return out, false, err
}

// toldWhy records why the End of r could not save its work, when no save did that. Ending it again deletes it then:
// without this a sandbox that can't be woken, or that an open preview changes all the time, could never be ended.
func (s *Service) toldWhy(ctx context.Context, r db.CloudSandboxRow, why error) db.CloudSandboxRow {
	if !s.savesFirst(r) {
		return r
	}
	out, err := s.db.FinishCloudSave(ctx, r.ID, db.CloudSaveResult{Use: r.UseCount, Outcome: db.CloudSaveNoResult, Why: notSavedText(why), State: saveState(why), Tried: true})
	if err != nil {
		s.logSandbox(r, "record why its End could not save: %v", err)
		return r
	}
	s.emit(out)
	return out
}

// savesFirst reports whether the work of a sandbox is saved before a person ends it. Not when a full save of it
// has shown that something stays behind: then they know that, and ending it is their choice. A failed push at the end of
// a turn is no such save.
func (s *Service) savesFirst(r db.CloudSandboxRow) bool {
	if r.Spare || r.SaveOutcome == db.CloudSaveRefused || r.SaveOutcome == db.CloudSaveWaits || r.SaveOutcome == db.CloudSaveUnproven ||
		(r.SaveFailure > 0 && r.SaveTries > 0 && r.StateReason != protocol.CloudStateLeftOut && r.StateReason != protocol.CloudStateWaits) {
		return false
	}
	switch r.State {
	case protocol.CloudSandboxRunning:
		return r.UseCount == 0 || r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID != "" // nobody can save for a thread that isn't there
	case protocol.CloudSandboxPaused, protocol.CloudSandboxPausing, protocol.CloudSandboxResuming:
		return r.UseCount > 0 && r.Kind == string(protocol.CloudSandboxKindThread) && r.ThreadID != "" && s.workSaver() != nil
	}
	return false
}
