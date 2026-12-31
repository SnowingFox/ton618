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
	// saveReserve is how long a save keeps others out. It is longer than a save can take (saveBudget).
	saveReserve = db.CloudSaveTime
	// maxLastSaves is how many last saves the work of one use gets. Each can wake the sandbox, and nobody asked for that.
	// Then it stays paused, and an operator has to look.
	maxLastSaves = 10
)

// errSaving: another server saves this work now. Whoever saves also pauses or ends the sandbox.
var errSaving = fmt.Errorf("%w: its work is being saved right now", db.ErrConflict)

func (s *Service) canSave(r db.CloudSandboxRow) bool {
	return s.workSaver() != nil && r.Kind == string(protocol.CloudSandboxKindThread) && r.ThreadID != "" && !r.Spare && r.State == protocol.CloudSandboxRunning
}

// saveOutcome says whether a failure is the last word: the same save gives the same answer again, until a person does
// something. A service that is down or a lost connection is not, and a full disk only when it was full on fullDays days.
func saveOutcome(why error, fullDays int) db.CloudSaveOutcome {
	if errors.Is(why, ErrNotCopied) {
		return db.CloudSaveNoResult
	}
	if errors.Is(why, ErrWaitsForPerson) {
		return db.CloudSaveWaits
	}
	for _, final := range []error{ErrInTheWork, ErrNoAccess, ErrProtectedBranch, ErrNothingToPushTo} {
		if errors.Is(why, final) {
			return db.CloudSaveRefused
		}
	}
	if errors.Is(why, ErrDiskFull) && fullDays >= fullDiskDays {
		return db.CloudSaveRefused
	}
	return db.CloudSaveNoResult
}

// judgeSave is the one place that says what a save has shown. Saved needs a proof (TON-362): that nothing failed is
// none. why is the reason a person hears when the work may be only in the sandbox. fullDays: see saveOutcome.
func judgeSave(saved SavedWork, err error, fullDays int) (res db.CloudSaveResult, why error) {
	var shared sharedFailure
	switch {
	case errors.As(err, &shared):
		if res.Outcome = shared.outcome(fullDays); res.Outcome == db.CloudSaveUnproven {
			err = unproven{err}
		}
		res.Why, res.State = notSavedText(err), saveState(err)
		return res, err
	case err != nil:
		return db.CloudSaveResult{Outcome: saveOutcome(err, fullDays), Why: notSavedText(err), State: saveState(err)}, err
	case !saved.Complete:
		why = unproven{errors.New(firstNonEmpty(saved.Doubt, "nothing shows that this was everything"))}
		return db.CloudSaveResult{Outcome: db.CloudSaveUnproven, Why: notSavedText(why)}, why
	case len(saved.NotSaved) > 0:
		why = errors.New(FileNames(saved.NotSaved))
		return db.CloudSaveResult{Outcome: db.CloudSaveRefused, LeftOut: true, Why: notSavedText(why), State: db.CloudSaveState{Pushed: db.CloudPushedAll, Files: saved.NotSaved}, Pulls: saved.Pulls}, why
	}
	return db.CloudSaveResult{Outcome: db.CloudSaveSaved, Complete: true, Pulls: saved.Pulls}, nil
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
	saved, until, serr := s.saveDisk(ctx, out)
	ctx = context.WithoutCancel(ctx) // the outcome counts also when the time is over
	s.recordSavedWork(ctx, out, saved, serr)
	fullDays := 0
	if errors.Is(serr, ErrDiskFull) {
		if fullDays, err = s.db.CloudFailedSaveDays(ctx, r.ID, serr.Error()); err != nil {
			s.logSandbox(out, "count the days with a full disk: %v", err) // it stays a failure that is tried again
		}
	}
	res, why := judgeSave(saved, serr, fullDays)
	res.Use, res.Until, res.Last = r.UseCount, until, last
	if last {
		if res.Again = s.lastSaveWait(lastSaves(out)); res.Outcome == db.CloudSaveNoResult {
			res.Wait = res.Again
		}
	}
	fin, err := s.db.FinishCloudSave(ctx, r.ID, res)
	if err != nil {
		return out, errors.Join(why, err), true
	}
	if res.Complete && fin.UseCount == r.UseCount && fin.SaveOutcome == db.CloudSaveSaved { // the result counts
		if err := s.db.CloudMembersSaved(ctx, r.ID, r.UseCount); err != nil {
			s.logSandbox(fin, "%v", err) // the next save looks at them again
		}
	}
	s.emit(fin)
	if why == nil && fin.UseCount == r.UseCount && fin.SaveOutcome != res.Outcome {
		why = unproven{errors.New("the work changed while it was being saved")}
	}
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
	cctx, cancel := context.WithTimeout(ctx, s.saveTime(ctx, r))
	defer cancel()
	use := r.UseCount
	var why error
	for try := 1; ; try++ {
		out, err, began := s.saveOnce(cctx, r, version, false)
		if !began {
			switch {
			case err != nil:
				return r, err
			case out.UseCount != use || out.State != protocol.CloudSandboxRunning || (version != anyVersion && out.StateVersion != version):
				return out, db.ErrCloudStateConflict
			case out.SaveRuns:
				return out, errSaving
			case why == nil && out.SaveOutcome == db.CloudSaveWaits:
				why = waitsForPerson{out.Error, out.SaveState}
			case why == nil && out.SaveFailedAt != nil:
				why = errors.New(savedText(out)) // no try is left: the row says why
			case why == nil:
				why = unproven{errors.New("no save of it has worked yet")}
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
		if why == nil || r.SaveOutcome != db.CloudSaveNoResult || try >= db.CloudSaveTries {
			return r, why
		}
		select {
		case <-cctx.Done():
			return r, why
		case <-time.After(s.cfg.SaveRetryGap):
		}
	}
}

// lastSaveWindow is how long before its date a sandbox gets the last save.
func (s *Service) lastSaveWindow() time.Duration { return min(time.Hour, s.cfg.PausedRetention/8) }

// lastSaveWait is how long after the n-th last save the next one may begin: 15 minutes, 1 hour, 4 hours, then once a day.
func (s *Service) lastSaveWait(n int) time.Duration {
	gap := s.lastSaveWindow() / 4
	switch n {
	case 0, 1:
		return gap
	case 2:
		return 4 * gap
	case 3:
		return 16 * gap
	}
	return 96 * gap
}

// lastSaves is how many last saves the work of r's last use had.
func lastSaves(r db.CloudSandboxRow) int { return max(0, r.SaveTries-db.CloudSaveTries) }

// lastSaveDue reports whether it is time for the last save: this work was never saved, or was refused so long ago that
// the reason may be gone, its date is near or has passed, and no turn uses the sandbox. For a running one the caller
// knows that it is idle, or that somebody waits for the end of its date.
func (s *Service) lastSaveDue(r db.CloudSandboxRow) bool {
	if r.UseCount == 0 || r.Spare || (r.SaveOutcome != db.CloudSaveNoResult && !r.RefusalOld) || lastSaves(r) >= maxLastSaves || r.SaveWaits || r.KeepUntil == nil || r.KeepUntil.Sub(s.now()) > s.lastSaveWindow() ||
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
	before := r
	later := func(why error) db.CloudSandboxRow {
		s.logSandbox(r, "its last save can't run now, it is kept: %v", why)
		cur, err := s.db.GetCloudSandbox(ctx, r.ID)
		woke, n := err != nil || cur.OpSeq != before.OpSeq, lastSaves(before) // or it may have been woken
		if woke {
			n++
		}
		if err := s.db.DelayCloudSave(ctx, r.ID, r.UseCount, s.lastSaveWait(n), woke); err != nil {
			s.logSandbox(r, "%v", err)
		}
		return r
	}
	if r.State == protocol.CloudSandboxPaused {
		// After another failure there can be something that a save can still do, as copying files to Drive.
		if r.StateReason != protocol.CloudStateNotPushed {
			if why := s.waits(ctx, r); errors.Is(why, ErrWaitsForPerson) {
				return s.noteWaits(ctx, r, why)
			}
		}
		st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID}, r)
		if err != nil {
			return later(err)
		}
		r = st.Row
	}
	cctx, cancel := context.WithTimeout(ctx, s.saveTime(ctx, r))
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
	if out.PauseError != "" && s.endPastDate(ctx, out) { // it can't be paused, so it ends right after its save or never
		if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
			out = cur
		}
		return out
	}
	if kept, err := s.keepUsed(ctx, out, out.StateVersion, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle, nil); err == nil {
		if began && s.endPastDate(ctx, kept) { // in the same step, or not at all: later the remote may have lost it
			if cur, err := s.db.GetCloudSandbox(ctx, r.ID); err == nil {
				kept = cur
			}
		}
		return kept
	}
	return out
}

// tryLockThreads is lockSandboxThreads for the reconciler: it does not wait for a turn that is starting.
func (s *Service) tryLockThreads(ctx context.Context, r db.CloudSandboxRow) (func(), error) {
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	return s.lockSandboxThreads(cctx, r)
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
