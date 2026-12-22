package sandbox

import (
	"context"
	"errors"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The saves before an end are counted on the row (TON-362), so all servers and all reasons to end a sandbox
// share them: saveTries for the work of one use, then one last try shortly before its date. A new use
// starts a new count, and a save that works sets it to 0.
const (
	saveTries   = 3
	lastSaveTry = saveTries + 1
	// saveBudget is for all tries of one end, so whoever waits for it waits no longer than for one save.
	saveBudget = 90 * time.Second
)

// saveWorkBeforeKill runs the WorkSaver for a running thread sandbox and records the outcome as an event. It
// returns the row to act on, and why the work is not saved. With no try left it saves nothing: the row
// says already why, or the server that tried is gone. When the sandbox changed since version, the error is
// db.ErrCloudStateConflict.
func (s *Service) saveWorkBeforeKill(ctx context.Context, r db.CloudSandboxRow, version int64) (db.CloudSandboxRow, error) {
	if s.workSaver() == nil || r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || r.State != protocol.CloudSandboxRunning {
		return r, nil
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil || !s.reachable(e, s.now()) {
		return r, errors.New(s.serviceProblem(e))
	}
	cctx, cancel := context.WithTimeout(ctx, saveBudget)
	defer cancel()
	if r.SaveTries >= saveTries && !notPushed(r) {
		return r, errors.New("the earlier tries to save it did not finish")
	}
	var why error
	for r.SaveTries < saveTries {
		if why != nil {
			select {
			case <-cctx.Done():
				return r, why
			case <-time.After(s.cfg.SaveRetryGap):
			}
		}
		var err error
		if r, err = s.countSaveTry(ctx, r, version, r.SaveTries+1); err != nil {
			return r, err
		}
		if version != anyVersion {
			version = r.StateVersion
		}
		if r, why = s.saveOnce(cctx, r, version); why == nil || r.SaveTries >= saveTries || cctx.Err() != nil || errors.Is(why, db.ErrCloudStateConflict) {
			return r, why
		}
	}
	return r, nil
}

// countSaveTry stores the number of a try before it begins, so a server that dies in the middle has used it.
func (s *Service) countSaveTry(ctx context.Context, r db.CloudSandboxRow, version int64, try int) (db.CloudSandboxRow, error) {
	out, err := s.transitionAt(ctx, r.ID, version, "", db.CloudSandboxPatch{SaveTries: &try}, nil)
	if err != nil {
		return r, err
	}
	return out, nil
}

// saveOnce is one try. A save that worked sets the count to 0. A refused push, or a thread without a branch of
// its own, gives the same answer every time, so it uses up all tries.
func (s *Service) saveOnce(ctx context.Context, r db.CloudSandboxRow, version int64) (db.CloudSandboxRow, error) {
	st := &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}
	saved, why := s.workSaver().SaveWork(ctx, st, r.ThreadID)
	ctx = context.WithoutCancel(ctx) // the outcome counts also when the time is over
	s.recordSavedWork(ctx, r, saved, why)
	var patch db.CloudSandboxPatch
	switch {
	case errors.Is(why, ErrNotPushed) || errors.Is(why, ErrProtectedBranch):
		patch.SaveTries = intp(lastSaveTry)
	case why != nil:
		return r, why
	default:
		if saved.Complete && notPushed(r) {
			patch = notPushedPatch(nil)
		}
		patch.SaveTries, patch.SavedAt = intp(0), timep(s.now())
	}
	// Only for the work that was saved: after a use that began meanwhile, this outcome says nothing.
	out, err := s.transition(ctx, r, "", patch, nil)
	if err == nil {
		return out, why
	}
	if version == anyVersion && errors.Is(err, db.ErrCloudStateConflict) {
		return r, why
	}
	return r, errors.Join(why, err)
}

// lastSaveWindow is how long before its date a sandbox gets the last try.
func (s *Service) lastSaveWindow() time.Duration { return min(time.Hour, s.cfg.PausedRetention/8) }

// lastSaveDue reports whether it is time for the last try: the saves of this work failed, but not because of
// what is in it, the date is near, and nobody uses the sandbox. When it runs past its date, the last try comes
// before its end.
func (s *Service) lastSaveDue(r db.CloudSandboxRow) bool {
	if r.SaveTries == 0 || r.SaveTries >= lastSaveTry || r.KeepUntil == nil || r.KeepUntil.Sub(s.now()) > s.lastSaveWindow() {
		return false
	}
	if r.State == protocol.CloudSandboxRunning {
		return r.BusyHolder == "" && !s.Busy(r.ID) && r.ExpiresAt != nil && s.now().After(*r.ExpiresAt)
	}
	// Also when the server was down at the date.
	return r.State == protocol.CloudSandboxPaused && s.now().Sub(*r.KeepUntil) < s.lastSaveWindow()
}

// saveBeforeTheDate makes the last try and pauses the sandbox. A paused one is woken for it. When that does not
// work, for example because no sandbox may start now, it is woken again later in the window.
func (s *Service) saveBeforeTheDate(ctx context.Context, r db.CloudSandboxRow) {
	unlock, err := s.tryLockThread(ctx, r.ThreadID)
	if err != nil {
		return // a turn is starting
	}
	defer unlock()
	if r.State == protocol.CloudSandboxPaused {
		if !s.mayWakeToSave(r.ID) {
			return
		}
		st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID}, r)
		if err != nil {
			s.logSandbox(r, "wake it to save its work before its date: %v", err)
			return
		}
		r = st.Row
	}
	if r, err = s.countSaveTry(ctx, r, r.StateVersion, lastSaveTry); err != nil {
		return // somebody uses it
	}
	cctx, cancel := context.WithTimeout(ctx, saveBudget)
	defer cancel()
	r, why := s.saveOnce(cctx, r, r.StateVersion)
	if errors.Is(why, db.ErrCloudStateConflict) {
		return
	}
	_, _ = s.keepUsed(ctx, r, r.StateVersion, Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle, why)
}

// mayWakeToSave limits the wakes for a last try to four in its window.
func (s *Service) mayWakeToSave(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for old, at := range s.wokenToSave {
		if now.Sub(at) > s.lastSaveWindow() {
			delete(s.wokenToSave, old)
		}
	}
	if at, ok := s.wokenToSave[id]; ok && now.Sub(at) < s.lastSaveWindow()/4 {
		return false
	}
	if s.wokenToSave == nil {
		s.wokenToSave = map[string]time.Time{}
	}
	s.wokenToSave[id] = now
	return true
}

// tryLockThread is lockThread for the reconciler: it does not wait for a turn that is starting.
func (s *Service) tryLockThread(ctx context.Context, threadID string) (func(), error) {
	cctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	return s.lockThread(cctx, threadID)
}
