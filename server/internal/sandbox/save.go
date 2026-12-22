package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Nothing is lost with a sandbox (TON-362). Whatever ends one (idle, longest run, End, archive,
// move to a device, paused retention, the provider's timeout) goes through the same rule: save
// first; "nothing to save" and "saved" let it end; "could not save" keeps its disk (paused, for at
// most PausedRetention) and the thread says so.

const (
	saveTimeout = 3 * time.Minute
	// saveTries is how often an idle sandbox's save is tried, one reconcile pass apart, before it
	// is paused with its files unsaved.
	saveTries = 3
	// pauseTries is how long a refused idle pause is retried before a saved sandbox is ended.
	pauseTries = 5 * time.Minute
	// unsavedRunLimit bounds a sandbox that can neither be saved nor paused.
	unsavedRunLimit = 24 * time.Hour
)

// SaveResult is a save that worked.
type SaveResult struct {
	// State is protocol.CloudSaveSaved, or protocol.CloudSaveNothing when everything in the
	// sandbox was saved already.
	State          string
	Branch, Commit string // a WIP commit pushed to the thread's branch
	Files          int    // files kept on the server
	Bytes          int64
	Secrets        int // credential files that are never uploaded
}

// WorkSaver saves a thread's work before its sandbox ends or pauses. An error means the work could
// not be saved; its text is shown to people. It never commits to the default branch or to another
// branch than the thread's.
type WorkSaver interface {
	SaveWork(ctx context.Context, st *Started, threadID string) (SaveResult, error)
}

// SetWorkSaver wires the saver.
func (s *Service) SetWorkSaver(w WorkSaver) {
	s.mu.Lock()
	s.saver = w
	s.mu.Unlock()
}

func (s *Service) workSaver() WorkSaver {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saver
}

// ErrNotSaved is returned by an end that did not happen because the sandbox's files could not be
// saved.
var ErrNotSaved = errors.New("couldn't save the sandbox's files")

// used reports that somebody may have worked in the sandbox. A server from before TON-362 (it keeps
// its turns while a new one takes over) records neither use nor files: its activity counts instead.
func used(r db.CloudSandboxRow) bool {
	return r.UsedAt != nil || (r.FilesState == "" && r.LastActiveAt != nil && !r.State.Terminal())
}

// unsaved reports that somebody used the sandbox after its last good save.
func unsaved(r db.CloudSandboxRow) bool {
	if r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || !used(r) {
		return false
	}
	switch r.SaveState {
	case protocol.CloudSaveSaved, protocol.CloudSaveNothing, protocol.CloudSaveDiscarded:
		return false
	}
	return true
}

// keepUntil is when a paused sandbox is deleted. Unsaved files are kept for the paused retention
// from the first failed save, however often the sandbox is woken to try again.
func (s *Service) keepUntil(r db.CloudSandboxRow, pausedAt time.Time) time.Time {
	from := pausedAt
	if unsaved(r) && r.SaveFailedAt != nil {
		from = *r.SaveFailedAt
	}
	return from.Add(s.cfg.PausedRetention)
}

// MarkUsed records that somebody worked in the running sandbox (a turn, a shell, a desktop, an edit
// from the web app): what was saved before no longer covers it.
func (s *Service) MarkUsed(ctx context.Context, id string) {
	unlock := s.lockSandboxOp(id)
	defer unlock()
	s.markUsedLocked(ctx, id)
}

func (s *Service) markUsedLocked(ctx context.Context, id string) {
	if r, err := s.db.GetCloudSandbox(ctx, id); err != nil || r.State != protocol.CloudSandboxRunning {
		return // a socket closing after the pause changes nothing on the disk
	}
	now := s.now()
	zero := 0
	if _, err := s.forceTransition(ctx, id, "", db.CloudSandboxPatch{UsedAt: &now, SaveState: strp(""), SaveError: strp(""),
		SaveFailedAt: nilTime(), SaveAttempts: &zero}, nil); err != nil && ctx.Err() == nil {
		s.logf("cloud: sandbox=%s: record use: %v", id, err)
	}
}

// saveWork saves r's files, waking it first when it is paused with unsaved work. It returns the
// row as it is afterwards; an error means they could not be saved (already recorded on the row and
// as an event, unless ctx ended).
func (s *Service) saveWork(ctx context.Context, r db.CloudSandboxRow) (db.CloudSandboxRow, error) {
	saver := s.workSaver()
	if saver == nil || r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || !used(r) {
		return r, nil
	}
	started := s.now()
	if r.State == protocol.CloudSandboxPaused || r.State == protocol.CloudSandboxPausing {
		if !unsaved(r) {
			return r, nil // its disk hasn't changed since the save before the pause
		}
		st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID}, r)
		if err != nil {
			return s.recordSave(ctx, r.ID, started, SaveResult{}, fmt.Errorf("couldn't wake the sandbox: %w", err))
		}
		r = st.Row
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, nil
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil || !s.reachable(e, s.now()) {
		return s.recordSave(ctx, r.ID, started, SaveResult{}, errors.New(s.serviceProblem(e)))
	}
	cctx, cancel := context.WithTimeout(ctx, saveTimeout)
	defer cancel()
	st := &Started{Row: r, Conn: s.conn(r), NodeID: NodeIDFor(r.ID)}
	// The agent inside does the saving: start it again when it dropped.
	if s.serverWS != "" && s.nodes != nil && !s.nodes.Connected(st.NodeID) {
		if err := s.bootstrap(cctx, StartRequest{}, st); err != nil {
			return s.recordSave(ctx, r.ID, started, SaveResult{}, err)
		}
	}
	res, err := saver.SaveWork(cctx, st, r.ThreadID)
	return s.recordSave(ctx, r.ID, started, res, err)
}

// RecordSave records a save the caller ran while holding the sandbox (the end of a turn).
func (s *Service) RecordSave(ctx context.Context, id string, started time.Time, res SaveResult) {
	_, _ = s.recordSave(ctx, id, started, res, nil)
}

// recordSave writes the outcome of a save that began at started and returns the fresh row with
// saveErr. Work done after started is not covered by it.
func (s *Service) recordSave(ctx context.Context, id string, started time.Time, res SaveResult, saveErr error) (db.CloudSandboxRow, error) {
	if saveErr != nil && ctx.Err() != nil {
		// The server is stopping or the caller left: no verdict about the files.
		r, _ := s.db.GetCloudSandbox(context.WithoutCancel(ctx), id)
		return r, saveErr
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	unlock := s.lockSandboxOp(id)
	defer unlock()
	r, err := s.db.GetCloudSandbox(wctx, id)
	if err != nil {
		return r, errors.Join(saveErr, err)
	}
	now := s.now()
	zero := 0
	patch := db.CloudSandboxPatch{}
	ev := db.CloudEventRow{ActorKind: protocol.CloudActorPolicy}
	switch {
	case saveErr != nil:
		n := r.SaveAttempts + 1
		patch.SaveState, patch.SaveError, patch.SaveAttempts = strp(protocol.CloudSaveFailed), strp(saveErr.Error()), &n
		if r.SaveFailedAt == nil {
			patch.SaveFailedAt = timepp(&now)
		}
		ev.Type, ev.Data = protocol.CloudEventWIPFailed, map[string]any{"error": saveErr.Error(), "attempt": n}
		s.logSandbox(r, "save work (attempt %d): %v", n, saveErr)
	default:
		state := res.State
		if r.UsedAt != nil && r.UsedAt.After(started) {
			state = ""
		}
		patch = db.CloudSandboxPatch{SaveState: &state, SaveError: strp(""), SavedAt: &now, SaveFailedAt: nilTime(), SaveAttempts: &zero}
		switch {
		case res.State == protocol.CloudSaveNothing:
			ev.Type, ev.Data = protocol.CloudEventNothingToSave, map[string]any{}
		case res.Commit != "":
			ev.Type, ev.Data = protocol.CloudEventWIPPushed, map[string]any{"branch": res.Branch, "commit": res.Commit}
		default:
			ev.Type, ev.Data = protocol.CloudEventWorkSaved, map[string]any{}
		}
		if res.Files > 0 {
			ev.Data["files"], ev.Data["size_bytes"] = res.Files, res.Bytes
		}
		if res.Secrets > 0 {
			ev.Data["secrets"] = res.Secrets
		}
	}
	out, err := s.forceTransition(wctx, id, "", patch, &ev)
	if err != nil {
		// Not recorded: the row still says unsaved, so nothing deletes it.
		return r, errors.Join(saveErr, err)
	}
	return out, saveErr
}

// keepUnsaved keeps a sandbox whose files could not be saved: paused until keepUntil. A provider
// that can't pause it now keeps it running and the next pass tries again, for at most
// unsavedRunLimit.
func (s *Service) keepUnsaved(ctx context.Context, r db.CloudSandboxRow, actor Actor, reason string) (db.CloudSandboxRow, error) {
	if r.State == protocol.CloudSandboxPaused {
		return r, nil // it could not even be woken: still paused, with its deadline
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, nil
	}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return r, errors.New(s.serviceProblem(e))
	}
	perr := error(ErrUnsupported)
	if e.driver.Capabilities().Pause {
		var out db.CloudSandboxRow
		if out, perr = s.pause(ctx, r.ID, actor, protocol.CloudPauseReasonNotSaved, true); perr == nil {
			s.logSandbox(out, "files not saved: paused until %s", rfcPtr(out.ExpiresAt))
			return out, nil
		}
	}
	limit := min(unsavedRunLimit, s.cfg.PausedRetention)
	if r.SaveFailedAt != nil && s.now().Sub(*r.SaveFailedAt) >= limit {
		s.logSandbox(r, "files not saved and it can't be paused (%v): ending it after %s", perr, limit)
		return s.kill(ctx, r.ID, actor, reason)
	}
	s.logSandbox(r, "files not saved and it can't be paused: %v", perr)
	s.keepAlive(ctx, r, e)
	return r, perr
}

// keepAlive moves the provider's own timeout past the next save attempts.
func (s *Service) keepAlive(ctx context.Context, r db.CloudSandboxRow, e *svcEntry) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := e.driver.SetTimeout(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, s.idleGrace()+saveTimeout); err != nil {
		s.logSandbox(r, "keep alive for its save: %v", err)
	}
}

// reclaim ends a running sandbox by policy (idle, longest run): save, then kill or pause as
// configured. The caller holds the thread lock.
func (s *Service) reclaim(ctx context.Context, r db.CloudSandboxRow, reason string) {
	policy := Actor{Kind: protocol.CloudActorPolicy}
	e := s.entry(r.ServiceID)
	if e == nil || e.driver == nil {
		return
	}
	canPause := e.driver.Capabilities().Pause
	if s.Busy(r.ID) && canPause {
		// Only the longest run ends a sandbox mid-turn. The turn may still be writing, so no
		// save can cover it: keep the disk.
		_, _ = s.pause(ctx, r.ID, policy, reason, true)
		return
	}
	started := s.now()
	r, err := s.saveWork(ctx, r)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if r.SaveAttempts < saveTries && reason == protocol.CloudEndIdle {
			s.keepAlive(ctx, r, e)
			return // the next pass tries again
		}
		_, _ = s.keepUnsaved(ctx, r, policy, reason)
		return
	}
	// Somebody opened a shell or sent a message during the save.
	fresh, gerr := s.db.GetCloudSandbox(ctx, r.ID)
	if gerr != nil || fresh.State != protocol.CloudSandboxRunning || (fresh.UsedAt != nil && fresh.UsedAt.After(started)) ||
		(reason == protocol.CloudEndIdle && s.Busy(r.ID)) {
		return
	}
	if canPause && s.cfg.IdleAction == OnTimeoutPause {
		_, perr := s.pause(ctx, r.ID, policy, reason, reason == protocol.CloudEndMaxRun)
		if perr == nil || r.ExpiresAt == nil || s.now().Sub(*r.ExpiresAt) < pauseTries {
			return
		}
		// The service keeps refusing (it holds as many paused ones as it can). The files are saved,
		// so end it instead of letting it run on.
		s.logSandbox(r, "can't be paused (%v): ending it, its files are saved", perr)
	}
	_, _ = s.kill(ctx, r.ID, policy, reason)
}

// reconcilePaused applies the paused retention. A paused sandbox with unsaved files is woken for a
// save before it goes: once soon when its provider paused it on its own and idle ones are deleted,
// and again shortly before its deadline.
func (s *Service) reconcilePaused(ctx context.Context, r db.CloudSandboxRow, now time.Time) {
	if r.PausedAt == nil {
		return
	}
	policy := Actor{Kind: protocol.CloudActorPolicy}
	until := s.keepUntil(r, *r.PausedAt)
	reclaimIdle := s.cfg.IdleAction == OnTimeoutKill && (r.StateReason == protocol.CloudEndIdle || r.StateReason == protocol.CloudEndMaxRun)
	if !unsaved(r) {
		switch {
		case !now.Before(until):
			_, _ = s.kill(ctx, r.ID, policy, protocol.CloudEndRetention)
		case reclaimIdle:
			_, _ = s.kill(ctx, r.ID, policy, protocol.CloudEndIdle)
		}
		return
	}
	margin := min(time.Hour, s.cfg.PausedRetention/4)
	try := (reclaimIdle && r.SaveState == "") || !now.Before(until.Add(-margin))
	if !try {
		return
	}
	if now.Sub(r.UpdatedAt) >= min(10*time.Minute, margin/4) && s.workSaver() != nil {
		unlock, ok := s.tryLockThread(ctx, r.ThreadID)
		if !ok {
			return // a turn or a shell is waking it
		}
		defer unlock()
		reason := protocol.CloudEndRetention
		if reclaimIdle {
			reason = protocol.CloudEndIdle
		}
		s.endSaved(ctx, r, policy, reason)
		return
	}
	if !now.Before(until) {
		s.logSandbox(r, "paused retention reached with unsaved files (%s)", r.SaveError)
		_, _ = s.kill(ctx, r.ID, policy, protocol.CloudEndRetention)
	}
}

// endSaved saves r's files and ends it; when they can't be saved it keeps the sandbox and returns
// ErrNotSaved. The caller holds the thread lock.
func (s *Service) endSaved(ctx context.Context, r db.CloudSandboxRow, actor Actor, reason string) (db.CloudSandboxRow, error) {
	r, err := s.saveWork(ctx, r)
	if err == nil {
		return s.kill(ctx, r.ID, actor, reason)
	}
	if ctx.Err() != nil {
		return r, err
	}
	kept, kerr := s.keepUnsaved(ctx, r, actor, reason)
	if kept.State.Terminal() {
		return kept, kerr
	}
	msg := fmt.Sprintf("%v. The sandbox still has them", err)
	if kept.State == protocol.CloudSandboxPaused && kept.ExpiresAt != nil {
		msg += " and is kept until " + kept.ExpiresAt.UTC().Format("Jan 2, 15:04 UTC")
	}
	return kept, fmt.Errorf("%w: %s", ErrNotSaved, msg)
}

// SaveThread saves a thread's live sandbox without ending it (before the thread moves to a device
// or its project is deleted). nil = nothing is unsaved.
func (s *Service) SaveThread(ctx context.Context, threadID string) error {
	unlock, err := s.lockThread(ctx, threadID)
	if err != nil {
		return err
	}
	defer unlock()
	live, err := s.db.GetLiveThreadSandbox(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.Busy(live.ID) {
		return fmt.Errorf("%w: a turn is running", db.ErrConflict)
	}
	wasPaused := live.State == protocol.CloudSandboxPaused
	r, err := s.saveWork(ctx, live)
	if wasPaused && r.State == protocol.CloudSandboxRunning {
		_, _ = s.setIdleClock(context.WithoutCancel(ctx), r.ID, false)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotSaved, err)
	}
	return nil
}

// Discard ends a sandbox without saving: a person chose to delete its files.
func (s *Service) Discard(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if !r.State.Terminal() && unsaved(r) {
		if _, err := s.forceTransition(ctx, id, "", db.CloudSandboxPatch{SaveState: strp(protocol.CloudSaveDiscarded)},
			&db.CloudEventRow{Type: protocol.CloudEventWorkDiscarded, ActorKind: actor.Kind, ActorID: actor.ID}); err != nil {
			return r, err
		}
	}
	return s.kill(ctx, id, actor, protocol.CloudEndRequest)
}

func (s *Service) tryLockThread(ctx context.Context, threadID string) (func(), bool) {
	tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	unlock, err := s.lockThread(tctx, threadID)
	return unlock, err == nil
}
