package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A save of a sandbox's work is reserved in the database before it runs (TON-362), so all servers and all
// reasons to end a sandbox share the tries: db.CloudSaveTries for the work of one use, then one last save
// shortly before its date. That one may begin again until it has a result.
const (
	// saveBudget is for all tries of one end, so whoever waits for it waits no longer than for one save.
	saveBudget = 90 * time.Second
	// saveReserve is how long a save keeps others out. It is longer than a save can take.
	saveReserve = 2 * saveBudget
)

// errSaving: another server saves this work now. Whoever saves also pauses or ends the sandbox.
var errSaving = fmt.Errorf("%w: its work is being saved right now", db.ErrConflict)

func (s *Service) canSave(r db.CloudSandboxRow) bool {
	return s.workSaver() != nil && r.Kind == string(protocol.CloudSandboxKindThread) && r.ThreadID != "" && !r.Spare && r.State == protocol.CloudSandboxRunning
}

// saveOutcome says whether a failure is the last word. Only a reason that lies in the work itself is: the same
// save gives the same answer again. A service that is down, a lost connection or a full disk is not.
func saveOutcome(why error) db.CloudSaveOutcome {
	if errors.Is(why, ErrNotCopied) {
		return db.CloudSaveNoResult
	}
	for _, final := range []error{ErrInTheWork, ErrProtectedBranch, ErrNothingToPushTo} {
		if errors.Is(why, final) {
			if errors.Is(why, ErrNotInDrive) {
				return db.CloudSaveUnproven
			}
			return db.CloudSaveRefused
		}
	}
	return db.CloudSaveNoResult
}

// judgeSave is the one place that says what a save has shown. Saved needs a proof (TON-362): that nothing failed is
// none. why is the reason a person hears when the work may be only in the sandbox.
func judgeSave(saved SavedWork, err error) (res db.CloudSaveResult, why error) {
	switch {
	case err != nil:
		return db.CloudSaveResult{Outcome: saveOutcome(err), Why: notSavedText(err)}, err
	case !saved.Complete:
		why = unproven{errors.New(firstNonEmpty(saved.Doubt, "nothing shows that this was everything"))}
		return db.CloudSaveResult{Outcome: db.CloudSaveUnproven, Why: notSavedText(why)}, why
	case len(saved.NotSaved) > 0:
		why = errors.New(FileNames(saved.NotSaved))
		return db.CloudSaveResult{Outcome: db.CloudSaveRefused, LeftOut: true, Why: notSavedText(why)}, why
	}
	return db.CloudSaveResult{Outcome: db.CloudSaveSaved, Complete: true}, nil
}

// saveOnce reserves and makes one save of the work of r's last use. began is false when none may begin now.
func (s *Service) saveOnce(ctx context.Context, r db.CloudSandboxRow, version int64, last bool) (out db.CloudSandboxRow, why error, began bool) {
	if e := s.entry(r.ServiceID); e == nil || e.driver == nil || !s.reachable(e, s.now()) {
		return r, errors.New(s.serviceProblem(e)), false
	}
	out, ok, err := s.db.BeginCloudSave(ctx, r.ID, version, r.UseCount, last, saveReserve)
	if err != nil || !ok {
		return out, err, false
	}
	s.emit(out)
	saved, serr := s.workSaver().SaveWork(ctx, &Started{Row: out, Conn: s.conn(out), NodeID: NodeIDFor(out.ID)}, out.ThreadID)
	ctx = context.WithoutCancel(ctx) // the outcome counts also when the time is over
	s.recordSavedWork(ctx, out, saved, serr)
	res, why := judgeSave(saved, serr)
	res.Use = r.UseCount
	if last && res.Outcome == db.CloudSaveNoResult {
		res.Wait = s.lastSaveGap()
	}
	fin, err := s.db.FinishCloudSave(ctx, r.ID, res)
	if err != nil {
		return out, errors.Join(why, err), true
	}
	s.emit(fin)
	return fin, why, true
}

// saveWork saves the work of a running sandbox before its end, with the tries that are left. It returns the row to
// act on, and why the work is not saved. db.ErrCloudStateConflict: the sandbox changed since version.
func (s *Service) saveWork(ctx context.Context, r db.CloudSandboxRow, version int64) (db.CloudSandboxRow, error) {
	if !s.canSave(r) {
		if r.UseCount > 0 && !r.Spare {
			return r, unproven{errors.New("this server can't save it")}
		}
		return r, nil
	}
	cctx, cancel := context.WithTimeout(ctx, saveBudget)
	defer cancel()
	use := r.UseCount
	var why error
	for {
		out, err, began := s.saveOnce(cctx, r, version, false)
		if !began {
			switch {
			case err != nil:
				return r, err
			case out.UseCount != use || out.State != protocol.CloudSandboxRunning || (version != anyVersion && out.StateVersion != version):
				return out, db.ErrCloudStateConflict
			case out.SaveWaits:
				return out, errSaving
			case why == nil && out.SaveFailedAt != nil:
				why = errors.New(savedText(out)) // no try is left: the row says why
			}
			return out, why
		}
		if out.UseCount != use || out.State != protocol.CloudSandboxRunning {
			return out, db.ErrCloudStateConflict // somebody used it during the save, or it ended
		}
		r, why = out, err
		if version != anyVersion {
			version = r.StateVersion
		}
		if why == nil || r.SaveOutcome != db.CloudSaveNoResult {
			return r, why
		}
		select {
		case <-cctx.Done():
			return r, why
		case <-time.After(s.cfg.SaveRetryGap):
		}
	}
}

// lastSaveWindow is how long before its date a sandbox gets the last save, lastSaveGap how long until that one
// may begin again.
func (s *Service) lastSaveWindow() time.Duration { return min(time.Hour, s.cfg.PausedRetention/8) }
func (s *Service) lastSaveGap() time.Duration    { return s.lastSaveWindow() / 4 }

// lastSaveDue reports whether it is time for the last save: this work was never saved, nothing in it stands
// against that, its date is near or has passed, and no turn uses the sandbox. For a running one the caller knows that
// it is idle, or that somebody waits for the end of its date.
func (s *Service) lastSaveDue(r db.CloudSandboxRow) bool {
	if r.UseCount == 0 || r.Spare || r.SaveOutcome != db.CloudSaveNoResult || r.SaveWaits || r.KeepUntil == nil || r.KeepUntil.Sub(s.now()) > s.lastSaveWindow() ||
		r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || s.workSaver() == nil {
		return false
	}
	if r.State == protocol.CloudSandboxRunning {
		return r.BusyHolder == "" && !s.Busy(r.ID)
	}
	return r.State == protocol.CloudSandboxPaused
}

// lastSave makes the last save and pauses the sandbox. A paused one is woken for it, under the same rules as any
// wake: the hold, the running limit and the room at the provider. When it can't run or gets no result, the
// sandbox stays, also after its date, and the save begins again later.
func (s *Service) lastSave(ctx context.Context, r db.CloudSandboxRow) db.CloudSandboxRow {
	later := func(why error) db.CloudSandboxRow {
		s.logSandbox(r, "its last save can't run now, it is kept: %v", why)
		if err := s.db.DelayCloudSave(ctx, r.ID, r.UseCount, s.lastSaveGap()); err != nil {
			s.logSandbox(r, "%v", err)
		}
		return r
	}
	if r.State == protocol.CloudSandboxPaused {
		st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID}, r)
		if err != nil {
			return later(err)
		}
		r = st.Row
	}
	cctx, cancel := context.WithTimeout(ctx, saveBudget)
	defer cancel()
	out, why, began := s.saveOnce(cctx, r, anyVersion, true)
	if !began && why != nil {
		later(why)
		out = r
	}
	if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err != nil || cur.UseCount != r.UseCount || cur.BusyHolder != "" {
		return out // somebody uses it
	} else {
		out = cur
	}
	if kept, err := s.keepUsed(ctx, out, out.StateVersion, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle, nil); err == nil {
		return kept
	}
	return out
}

// tryLockThread is lockThread for the reconciler: it does not wait for a turn that is starting.
func (s *Service) tryLockThread(ctx context.Context, threadID string) (func(), error) {
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	return s.lockThread(cctx, threadID)
}

// PersonWarned records that a sandbox's person was warned about the unsaved work they saw. It is false when that no
// longer holds.
func (s *Service) PersonWarned(ctx context.Context, seen db.CloudDiskUse) (bool, error) {
	ok, err := s.db.CloudPersonWarned(ctx, seen)
	if err != nil || !ok {
		return false, err
	}
	if r, err := s.db.GetCloudSandbox(ctx, seen.ID); err == nil {
		s.emit(r)
	}
	return true, nil
}
