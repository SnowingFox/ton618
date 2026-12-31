package sandbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Several crew threads can work on the disk of one sandbox (TON-430). It is saved only when the work of everybody who ever
// worked there is, also of those who left.

// unsavedMembers is whose work a save of r has to look at. alone: the sandbox was never shared.
func (s *Service) unsavedMembers(ctx context.Context, r db.CloudSandboxRow) (unsaved []db.CloudMember, alone bool, err error) {
	all, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil {
		return nil, false, err
	}
	return slices.DeleteFunc(all, func(m db.CloudMember) bool { return m.SavedAt != nil }), len(all) == 0, nil
}

// lockSandboxThreads keeps out every turn that starts in r, whichever of its threads it is for: first the thread the sandbox
// was made for, which also covers a start that has no sandbox yet, then the sandbox itself.
func (s *Service) lockSandboxThreads(ctx context.Context, r db.CloudSandboxRow) (func(), error) {
	unlockThread, err := s.lockThread(ctx, r.ThreadID)
	if err != nil {
		return nil, err
	}
	unlockShared, err := s.lockThread(ctx, r.ID)
	if err != nil {
		unlockThread()
		return nil, err
	}
	return func() { unlockShared(); unlockThread() }, nil
}

// WorksIn reports whether a thread works in a sandbox now: it was made for it, or it joined.
func (s *Service) WorksIn(ctx context.Context, sandboxID, threadID string) (bool, error) {
	return s.db.ThreadWorksInSandbox(ctx, sandboxID, threadID)
}

// saveTime is for all tries of one end: as long as one save may take, for each thread.
func (s *Service) saveTime(ctx context.Context, r db.CloudSandboxRow) time.Duration {
	unsaved, _, err := s.unsavedMembers(ctx, r)
	if err != nil {
		return saveBudget
	}
	return saveBudget * time.Duration(max(1, len(unsaved)))
}

// saveDisk saves the work of everybody on the disk of r, whose save is reserved. One thread that fails does not stop the
// others, and nothing is proven while one of them is not. until is the reservation as this save left it: when somebody else
// has moved it since, the work may have changed and the result does not count.
func (s *Service) saveDisk(ctx context.Context, r db.CloudSandboxRow) (out SavedWork, until *time.Time, err error) {
	st := &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}
	unsaved, alone, err := s.unsavedMembers(ctx, r)
	until = r.SaveUntil
	if err != nil {
		return SavedWork{}, until, err
	}
	if alone {
		out, err = s.workSaver().SaveWork(ctx, st, r.ThreadID)
		return out, until, err
	}
	if len(unsaved) == 0 {
		return SavedWork{Doubt: "no thread works there whose save could show it"}, until, nil
	}
	all, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil {
		return SavedWork{}, until, err
	}
	out = SavedWork{Complete: true}
	var failed []error
	for i, m := range unsaved {
		if m.DeletedAt != nil {
			out.Complete, out.Doubt = false, firstNonEmpty(out.Doubt, "the work of a deleted thread may be only here")
			continue
		}
		if i > 0 { // the reservation is for one save
			next, err := s.db.ExtendCloudSave(ctx, r.ID, r.UseCount, until, saveReserve)
			if err != nil || next == nil {
				return SavedWork{}, until, errors.Join(fmt.Errorf("%w: the work may have changed during the save", ErrNotCopied), err)
			}
			until = next
		}
		mctx, cancel := context.WithTimeout(withSharedDisk(ctx), saveBudget)
		if i < len(unsaved)-1 { // the others are not saved yet. The last save proves the whole disk
			mctx = WithOwnWorkOnly(mctx, all)
		}
		saved, err := s.workSaver().SaveWork(WithCheckoutHint(mctx, m.Folder), st, m.ThreadID)
		cancel()
		if saved.Commit != "" {
			out.Branch, out.Commit = saved.Branch, saved.Commit
		}
		out.NotSaved, out.Pulls = append(out.NotSaved, saved.NotSaved...), append(out.Pulls, saved.Pulls...)
		switch {
		case err != nil:
			failed = append(failed, err)
		case !saved.Complete:
			out.Complete, out.Doubt = false, firstNonEmpty(out.Doubt, saved.Doubt, "nothing shows that this was everything")
		}
	}
	return out, until, diskFailure(failed, out)
}

// sharedFailure is what stands against the save of a shared disk: the failure of each thread, and beside them what nobody can
// tell and which files stay behind. It is judged as a whole and only once (outcome), because time can turn one failure into
// the last word, and that says nothing about the work of the others.
type sharedFailure struct {
	failed   []error
	doubt    string   // "" = the work of everybody else is proven saved
	notSaved []string // files that a save left out
}

func diskFailure(failed []error, saved SavedWork) error {
	if len(failed) == 0 {
		return nil // judgeSave looks at saved
	}
	e := sharedFailure{failed: failed, notSaved: saved.NotSaved}
	if !saved.Complete {
		e.doubt = saved.Doubt
	}
	return e
}

func (e sharedFailure) Unwrap() []error { return e.failed }

// Error names everything: it is what the person is warned about before the disk may end.
func (e sharedFailure) Error() string {
	var parts []string
	for _, err := range e.failed {
		parts = append(parts, err.Error())
	}
	if e.doubt != "" {
		parts = append(parts, e.doubt)
	}
	if len(e.notSaved) > 0 {
		parts = append(parts, FileNames(e.notSaved)+" can't be saved")
	}
	return strings.Join(parts, "; ")
}

// allPushed is the state when every thread only waits for its person, and everything of all of them was pushed.
func (e sharedFailure) allPushed() (db.CloudSaveState, bool) {
	out := db.CloudSaveState{Pushed: db.CloudPushedAll, Files: slices.Clone(e.notSaved)}
	for _, err := range e.failed {
		var waits waitsForPerson
		// An error that says more, like a file that couldn't be copied to Drive, is not only that wait.
		if e.doubt != "" || !errors.As(err, &waits) || err.Error() != waits.text || waits.state.Pushed != db.CloudPushedAll {
			return db.CloudSaveState{}, false
		}
		out.Files, out.Reason = append(out.Files, waits.state.Files...), firstNonEmpty(out.Reason, waits.state.Reason)
	}
	slices.Sort(out.Files)
	out.Files = slices.Compact(out.Files)
	return out, true
}

// outcome: while one failure may go away by itself, all is tried again. When nobody can tell about one thread's work, a
// refusal for another is not the last word about the disk.
func (e sharedFailure) outcome(fullDays int) db.CloudSaveOutcome {
	for _, err := range e.failed {
		if saveOutcome(err, fullDays) == db.CloudSaveNoResult {
			return db.CloudSaveNoResult
		}
	}
	if e.doubt != "" {
		return db.CloudSaveUnproven
	}
	if !slices.ContainsFunc(e.failed, func(err error) bool { return !errors.Is(err, ErrWaitsForPerson) }) {
		return db.CloudSaveWaits
	}
	return db.CloudSaveRefused // somebody may have repaired it, so another save looks before the end
}

// stopCommandsScript stops what the threads named in its arguments left running: an agent's commands inherit
// TON618_THREAD_ID. It never touches a process of another thread. "left" says that something would not stop.
const stopCommandsScript = `mine() {
  for e in /proc/[0-9]*/environ; do
    p=${e#/proc/}; p=${p%/environ}
    [ "$p" = "$$" ] && continue
    id=$(tr '\0' '\n' < "$e" 2>/dev/null | sed -n 's/^TON618_THREAD_ID=//p' | head -n 1)
    [ -n "$id" ] || continue
    for t in "$@"; do [ "$id" = "$t" ] && echo "$p"; done
  done
}
for sig in TERM TERM KILL KILL; do
  pids=$(mine "$@")
  [ -n "$pids" ] || { echo stopped; exit 0; }
  kill -$sig $pids 2>/dev/null
  sleep 1
done
[ -z "$(mine "$@")" ] && echo stopped || echo left`

// stopCommands stops the commands that a thread, which leaves the shared sandbox r, and its side threads left there.
func (s *Service) stopCommands(ctx context.Context, r db.CloudSandboxRow, threadID string) error {
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil || r.State != protocol.CloudSandboxRunning || e.driver.Capabilities().Isolation == IsolationNone {
		return nil // nothing runs, or its processes are this computer's own
	}
	ids, err := s.db.ThreadWithSideThreads(ctx, threadID)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := e.driver.Exec(cctx, CallMeta{RequestID: r.RequestID}, s.conn(r),
		ExecSpec{Cmd: append([]string{"/bin/sh", "-c", stopCommandsScript, "stop"}, ids...), User: "root", Cwd: "/", Timeout: 15 * time.Second})
	if err != nil {
		return err
	}
	if strings.TrimSpace(out.Stdout) != "stopped" {
		return errors.New("some of its commands still run")
	}
	return nil
}

// LeaveShared takes a thread out of the sandbox it shares with others, after a save of its own work. left is false when it
// has none, or nobody else works there.
func (s *Service) LeaveShared(ctx context.Context, threadID string) (left bool, err error) {
	r, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.leaveShared(ctx, r, threadID, true)
}

// leaveShared takes a thread out of a sandbox that others work in too, after a save of its own work. The others go on: the
// sandbox is not paused, and its idle clock is not touched. left is false when nobody else works there.
func (s *Service) leaveShared(ctx context.Context, r db.CloudSandboxRow, threadID string, saveFirst bool) (left bool, err error) {
	all, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil || !slices.ContainsFunc(all, func(m db.CloudMember) bool { return m.ThreadID != threadID && m.LeftAt == nil }) {
		return false, err
	}
	if err := s.stopCommands(ctx, r, threadID); err != nil {
		s.logSandbox(r, "stop the commands of a thread that leaves: %v", err) // they end with the sandbox
	}
	done := false
	if saveFirst && s.canSave(r) {
		sctx, cancel := context.WithTimeout(withSharedDisk(ctx), saveBudget)
		saved, serr := s.workSaver().SaveWork(WithOwnWorkOnly(sctx, all), &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}, threadID)
		cancel()
		s.recordSavedWork(ctx, r, saved, serr)
		done = serr == nil && saved.Complete && len(saved.NotSaved) == 0
	}
	left, err = s.db.LeaveCloudSandbox(ctx, r.ID, threadID, CheckoutHint(ctx), done)
	if err == nil && left {
		if cur, gerr := s.db.GetCloudSandbox(ctx, r.ID); gerr == nil {
			s.emit(cur)
		}
	}
	return left, err
}

// ErrWorkElsewhere: a thread may no longer work on a shared disk, and its work there could not be saved. Its turn does not
// start without that work.
var ErrWorkElsewhere = errors.New("this thread needs a sandbox of its own, and its work in the shared one could not be saved")

// moveOut takes the thread of req out of the shared sandbox r before its turn, when somebody who may see one of the threads
// there may not see them all any more. Its work is saved first. moved: the turn starts in a sandbox of its own. The disk
// stays as it is for the others. The last one that leaves ends it, when everything on it is proven saved at that moment:
// nobody can work there again, so it would only keep a place at the provider.
func (s *Service) moveOut(ctx context.Context, req StartRequest, r db.CloudSandboxRow) (moved bool, err error) {
	fits, err := s.db.CloudDiskFits(ctx, r.ID, req.ThreadID)
	if err != nil || fits {
		return false, err
	}
	if req.OnlyKept {
		return false, ErrNoneKept // it would have none, so its work stays where it is
	}
	refuse := func(why error) *GateError {
		return &GateError{Code: protocol.CloudErrWorkElsewhere, SandboxID: r.ID, RequestID: r.RequestID, Err: fmt.Errorf("%w: %s", ErrWorkElsewhere, notSavedText(why)), transient: true}
	}
	var whole *time.Time // of the save that proved the whole disk
	if r.UseCount > 0 {
		if r.State != protocol.CloudSandboxRunning || r.AwakeAfterCopy() { // its work can only be read while it runs
			st, rerr := s.resume(ctx, req, r)
			if rerr != nil {
				return false, rerr
			}
			r = st.Row
		}
		if !s.canSave(r) {
			return false, refuse(errors.New("this server can't save it"))
		}
		if err := s.stopCommands(ctx, r, req.ThreadID); err != nil {
			return false, refuse(fmt.Errorf("its commands can't be stopped: %w", err)) // they could change what is saved
		}
		all, merr := s.db.CloudSandboxMembers(ctx, r.ID)
		if merr != nil {
			return false, merr
		}
		if !slices.ContainsFunc(all, func(m db.CloudMember) bool { return m.ThreadID != req.ThreadID && m.LeftAt == nil }) {
			whole = s.saveWholeDisk(ctx, r)
		}
		if whole == nil {
			sctx, cancel := context.WithTimeout(withSharedDisk(ctx), saveBudget)
			saved, serr := s.workSaver().SaveWork(WithOwnWorkOnly(sctx, all), &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}, req.ThreadID)
			cancel()
			res, why := judgeSave(saved, serr, 0)
			if serr == nil && !saved.Complete {
				serr = why // else the event wouldn't say why, and the turn can't: it could name files
			}
			s.recordSavedWork(ctx, r, saved, serr)
			if !res.Complete {
				ge := refuse(why)
				if ge.Open = ErrWorkElsewhere.Error(); !errors.Is(serr, ErrWaitsForPerson) || errors.Is(serr, ErrNotCopied) { // else it has no event
					ge.Open += ". The sandbox's owner can see why in Cloud history"
				}
				return false, ge
			}
		}
	}
	ends, err := s.db.RetireFromCloudSandbox(ctx, r.ID, req.ThreadID, whole)
	if err != nil {
		return false, err
	}
	cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
	if gerr != nil {
		return true, nil // the reconciler goes on with an end that is permitted
	}
	s.emit(cur)
	if ends {
		s.releaseLease(r.ID)
		s.teardownNode(ctx, r.ID)
		_, _ = s.finishEnd(ctx, cur, Actor{Kind: protocol.CloudActorSystem}, cur.RequestID) // before the new one starts: it needs the place
	}
	return true, nil
}

// saveWholeDisk makes one save of everything on the running shared disk r, for the last thread there. It returns the time of
// that save when it proved everything saved. nil: something is not proven, or a side chat still reads there. Then the disk stays.
func (s *Service) saveWholeDisk(ctx context.Context, r db.CloudSandboxRow) *time.Time {
	r, err := s.db.UseCloudSandboxAlone(ctx, r.ID) // a use of its own: whatever an earlier save found is looked at again
	if err != nil {
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, s.saveTime(ctx, r))
	defer cancel()
	if out, why, began := s.saveOnce(sctx, r, anyVersion, false); began && why == nil && out.UseCount == r.UseCount && out.SaveOutcome == db.CloudSaveSaved {
		return out.SaveUntil
	}
	return nil
}
