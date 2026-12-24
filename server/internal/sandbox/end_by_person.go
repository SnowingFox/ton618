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
	person, version := actor.Kind == protocol.CloudActorUser, int64(anyVersion)
	switch {
	case r.UseCount == 0:
		return s.endAt(ctx, id, anyVersion, db.CloudPermitUnused, db.CloudDiskUse{}, actor, reason)
	case !person:
		return s.keepUsed(ctx, r, anyVersion, actor, reason, nil)
	case !seen.Disk.Covers(r.Disk()), !s.savesFirst(r) && !seen.NoSave && r.SaveOutcome != db.CloudSaveSaved: // the save they counted on can't run any more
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
		if out.State == protocol.CloudSandboxPaused {
			version = out.StateVersion // its save counts only while it sleeps
		}
	}
	return s.endAt(ctx, id, version, db.CloudPermitPerson, seen.Disk, actor, reason)
}

// saveBeforeEnd saves the work of r for the person who ends it. Without an error everything is saved, or done says that
// the sandbox is gone already.
func (s *Service) saveBeforeEnd(ctx context.Context, r db.CloudSandboxRow, actor Actor, reason string) (out db.CloudSandboxRow, done bool, err error) {
	if r.State != protocol.CloudSandboxRunning {
		if r.State == protocol.CloudSandboxPaused && r.SaveOutcome == db.CloudSaveSaved {
			return r, false, nil // it slept since that save, or the result would be gone (cloudLookAgain)
		}
		woke, err := s.Resume(ctx, r.ID, actor)
		cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
		switch {
		case gerr != nil:
			return r, false, gerr
		case cur.State.Terminal():
			return cur, true, nil // the provider doesn't have it any more
		case err == nil:
			r = woke
		case errors.Is(err, db.ErrCloudStateConflict), errors.Is(err, db.ErrConflict) && !underway(cur), errors.Is(err, ErrStartsHeld), underway(cur) && cur.OpOpen:
			return cur, false, err // it works again in a moment
		default:
			why := fmt.Errorf("the sandbox can't be woken to save its work: %w", err)
			cur = s.toldWhy(ctx, cur, why)
			how := "It stays paused and keeps the work"
			if cur.State != protocol.CloudSandboxPaused { // nobody knows yet whether it woke up
				how = "The sandbox keeps the work"
			}
			return cur, false, &KeptError{Why: why, How: how + " at least until " + shownDate(cur).UTC().Format("Jan 2, 15:04 UTC") + ". End it again to delete it"}
		}
	}
	out, why := s.saveWork(ctx, r, anyVersion)
	if errors.Is(why, db.ErrConflict) || errors.Is(why, db.ErrCloudStateConflict) {
		return out, false, why
	}
	if why != nil {
		out, err = s.keepUsed(ctx, s.toldWhy(ctx, out, why), anyVersion, actor, reason, why)
		return out, false, err
	}
	return out, false, nil
}

// toldWhy records why the End of r could not save its work, when no save did that. Ending it again deletes it then:
// without this a sandbox that can't be woken, or that an open preview changes all the time, could never be ended.
func (s *Service) toldWhy(ctx context.Context, r db.CloudSandboxRow, why error) db.CloudSandboxRow {
	if !s.savesFirst(r) {
		return r
	}
	out, err := s.db.FinishCloudSave(ctx, r.ID, db.CloudSaveResult{Use: r.UseCount, Outcome: db.CloudSaveNoResult, Why: notSavedText(why), Tried: true})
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
	if r.Spare || r.SaveOutcome == db.CloudSaveRefused || r.SaveOutcome == db.CloudSaveUnproven ||
		(r.SaveFailure > 0 && r.SaveTries > 0 && r.StateReason != protocol.CloudStateLeftOut) {
		return false
	}
	switch r.State {
	case protocol.CloudSandboxRunning:
		return true
	case protocol.CloudSandboxPaused, protocol.CloudSandboxPausing, protocol.CloudSandboxResuming:
		return r.UseCount > 0 && r.Kind == string(protocol.CloudSandboxKindThread) && r.ThreadID != "" && s.workSaver() != nil
	}
	return false
}
