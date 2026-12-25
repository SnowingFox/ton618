package sandbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A paused sandbox is started once more to copy its disk to the server (TON-362). It starts without the programs that ran
// before, only with ton618's agent, and nobody gets in: the row stays "resuming" under one claim until it sleeps again. The
// copy counts only together with that last pause. No copy permits an end. Nobody asked for that run, so no person pays for it
// (lastRun). What copies cost us is in cloud_sandboxes.copy_seconds.

// DiskCopier copies the disk of a sandbox to the server and checks the copy.
type DiskCopier interface {
	// Ready says why no copy can be stored now, "" when one can. The operator reads it in the log, so it is a fixed text.
	Ready(ctx context.Context) (problem string, err error)
	// Stage makes a checked copy through the agent nodeID. It counts only with PauseWithCloudSave.
	Stage(ctx context.Context, r db.CloudSandboxRow, nodeID string) (db.CloudSave, error)
	// Forget deletes the files of copies that a newer one has replaced.
	Forget(ids []string)
}

// ErrCopyPointless marks a failure that stays the same until somebody uses the sandbox again.
var ErrCopyPointless = errors.New("another try gives the same answer")

// errCopyStopped: somebody needs the sandbox or its place, or an operator holds new turns.
var errCopyStopped = errors.New("the copy was stopped")

const (
	copyClaim = db.CloudCopyClaim // is renewed while the copy goes on, so nobody waits longer for a server that died
	copyTime  = 25 * time.Minute  // from the start to the pause
	copyWatch = time.Second       // how often a copy looks whether it is still wanted
)

// SetDiskCopier lets this server copy the disks of paused sandboxes. Before Start.
func (s *Service) SetDiskCopier(c DiskCopier) { s.copier = c }

// SetCopySweep sets what deletes the files of copies that are gone from the database. Before Start.
func (s *Service) SetCopySweep(sweep func(ctx context.Context) (int, error)) { s.sweepCopies = sweep }

// CopiesDeleted deletes the files of copies that went with a thread or a project, right away. What this misses, the hourly pass
// finds.
func (s *Service) CopiesDeleted(ctx context.Context) {
	if s == nil || s.sweepCopies == nil {
		return
	}
	if n, err := s.sweepCopies(ctx); err != nil && ctx.Err() == nil {
		s.logf("cloud: delete copies of disks: %v", err)
	} else if n > 0 {
		s.logf("cloud: %d files of old copies deleted", n)
	}
}

// copyServices are the services whose sandboxes can be started with their files exactly as they were at the pause.
func (s *Service) copyServices() (ids []string) {
	for _, e := range s.entries() {
		if e.driver == nil || !s.reachable(e, s.now()) || !s.hasDisk(e, wakeDiskFloor) {
			continue
		}
		if _, can := e.driver.(FreshStarter); can && e.driver.Capabilities().CleanStart && e.driver.Capabilities().Pause {
			ids = append(ids, e.row.ID)
		}
	}
	return ids
}

// CopyDisks copies every disk that waits for it, one after the other, while nobody waits for a place.
func (s *Service) CopyDisks(ctx context.Context) {
	if s.copier == nil {
		return
	}
	skip := []string{} // no nil: SQL compares nothing with it
	for ctx.Err() == nil {
		s.places.mu.Lock()
		waits := len(s.places.line) > 0
		s.places.mu.Unlock()
		ids := s.copyServices()
		if waits || len(ids) == 0 {
			return
		}
		r, err := s.db.CloudCopyDue(ctx, ids, skip, s.cfg.CopyRest, s.lastSaveWindow()+copyTime)
		if errors.Is(err, db.ErrNotFound) {
			return
		}
		problem := ""
		if err == nil {
			problem, err = s.copier.Ready(ctx)
		}
		if err != nil {
			problem = errkind.Of(err)
		}
		if last := s.copyProblem.Swap(&problem); problem != "" {
			if last == nil || *last != problem { // once, not every minute
				s.logf("cloud: no copies of disks now: %s", problem)
			}
			return
		}
		skip = append(skip, r.ID)
		s.copyDisk(ctx, r)
	}
}

// copyDisk makes one copy of the disk of r, which sleeps. Whatever happens, it sleeps again afterwards.
func (s *Service) copyDisk(ctx context.Context, r db.CloudSandboxRow) {
	e := s.entry(r.ServiceID)
	fresh, can := e.driver.(FreshStarter)
	if !can {
		return
	}
	r, ok := s.admitCopy(ctx, e, r)
	if !ok {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, copyTime)
	defer cancel()
	cctx, stop := context.WithCancelCause(cctx)
	defer stop(nil)
	watched := make(chan struct{})
	go func() { defer close(watched); s.watchCopy(cctx, r, stop) }()

	asked := s.now()
	conn, _, _, err := fresh.StartFresh(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, copyTime+s.idleGrace())
	var saved *db.CloudSave
	started, sleeps := err == nil, err != nil && neverStarted(err)
	if started {
		st := &Started{Row: r, Conn: conn, NodeID: NodeIDFor(r.ID), Resumed: true, forCopy: true}
		if err = s.startAgent(cctx, StartRequest{}, st, true); err == nil {
			var made db.CloudSave
			if made, err = s.copier.Stage(cctx, r, st.NodeID); err == nil {
				saved = &made
			}
		}
	}
	if !started {
		if cctx.Err() == nil { // a start that we cut off ourselves says nothing about the service
			s.recordCallFailure(ctx, e, err)
		}
		s.settleFailedStart(ctx, e, r, err)
	} else if perr := s.restAfterCopy(ctx, e, r, saved); err == nil {
		err = perr
	}
	if !sleeps {
		s.countCopyTime(ctx, r, s.now().Sub(asked))
	}
	if errors.Is(err, ErrUnsupported) && !started {
		err = errors.Join(ErrCopyPointless, err)
	} else if err != nil && errors.Is(context.Cause(cctx), errCopyStopped) {
		err = errCopyStopped
	}
	if err != nil {
		s.copyFailed(ctx, r, err)
	}
	stop(nil)
	<-watched
}

// countCopyTime notes what a copy cost us: the time from its start to the answer to its last pause, as this server saw it. The
// copy of a server that died is not in that number.
func (s *Service) countCopyTime(ctx context.Context, r db.CloudSandboxRow, took time.Duration) {
	seconds := int64((took + time.Second - 1) / time.Second)
	if err := s.db.AddCloudCopyTime(context.WithoutCancel(ctx), r.ID, seconds); err != nil {
		s.logSandbox(r, "%v", err)
	}
	s.logSandbox(r, "it ran for %d seconds for a copy of its disk", seconds)
}

// admitCopy asks for the place and the claim. ok is false when it can't be copied now; then nothing has changed.
func (s *Service) admitCopy(ctx context.Context, e *svcEntry, r db.CloudSandboxRow) (db.CloudSandboxRow, bool) {
	unlock, err := s.tryLockThreads(ctx, r)
	if err != nil {
		return r, false // a turn is starting. Later ones end the copy (waitForOperation)
	}
	defer unlock()
	if s.refuse(r.OwnerUserID) != nil { // no Cloud for this person any more
		return r, false
	}
	limits := s.limitsFor(r.OwnerUserID)
	limits.Waits = true // a refusal is no news for anybody
	out, err := s.db.AdmitCloudCopy(ctx, r, s.serviceAdmission(e), limits)
	if err != nil {
		if !errors.Is(err, db.ErrCloudStateConflict) && !errors.Is(err, db.ErrTurnsHeld) && ctx.Err() == nil {
			s.logSandbox(r, "begin a copy of its disk: %v", err)
		}
		return r, false
	}
	return out.Row, out.RefusedCode == ""
}

// watchCopy keeps the claim of a copy while it is wanted, and stops the copy when it isn't.
func (s *Service) watchCopy(ctx context.Context, r db.CloudSandboxRow, stop context.CancelCauseFunc) {
	t := time.NewTicker(copyWatch)
	defer t.Stop()
	for lost := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		goesOn, err := s.db.KeepCloudCopy(ctx, r.ID, r.OpSeq)
		switch {
		case err != nil:
			if lost++; lost < 30 { // the database can be away for a moment
				continue
			}
			stop(err)
			return
		case !goesOn:
			stop(errCopyStopped)
			return
		}
		lost = 0
	}
}

// restAfterCopy pauses the sandbox again. Only when the provider confirms that at once, the copy saved becomes the one that
// counts, in the same transaction. Without a clear answer it may have run on: then nobody uses that copy, the former one
// stays, and the reconciler settles the sandbox like every open wake. The error says why saved doesn't count.
func (s *Service) restAfterCopy(ctx context.Context, e *svcEntry, r db.CloudSandboxRow, saved *db.CloudSave) error {
	ctx = context.WithoutCancel(ctx)
	system := Actor{Kind: protocol.CloudActorSystem}
	if ours, err := s.db.LastClaimOfCopy(ctx, r.ID, r.OpSeq); err != nil {
		return err // not known is not ours. The reconciler settles it when the claim runs out
	} else if !ours {
		return fmt.Errorf("%w: the sandbox ends, or another server has it", errCopyStopped)
	}
	pctx, cancel := context.WithTimeout(ctx, pauseTimeout)
	pr, res, err := e.driver.Pause(pctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	cancel()
	cur, gerr := s.db.GetCloudSandbox(ctx, r.ID)
	if gerr != nil || cur.OpSeq != r.OpSeq || cur.State != protocol.CloudSandboxResuming {
		return fmt.Errorf("%w: the sandbox ends, or another server has settled it", errCopyStopped)
	}
	if err != nil {
		s.recordCallFailure(ctx, e, err)
		s.logSandbox(r, "pause after a copy of its disk: %v", err)
		if _, err := s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LookAgain: true, Op: &r.OpSeq}, nil); err != nil {
			s.logSandbox(r, "leave that pause open: %v", err)
		}
		return fmt.Errorf("the pause after the copy has no clear answer: %w", err)
	}
	info := Info{PauseMode: pr.Mode}
	var why error
	if saved != nil {
		if _, why = s.writePaused(ctx, r.ID, anyVersion, &r.OpSeq, info, system, pausedAfterCopy, r.RequestID, res.ProviderRequestID, saved); why == nil {
			return nil
		}
	}
	if _, err = s.writePaused(ctx, r.ID, anyVersion, &r.OpSeq, info, system, pausedAfterCopy, r.RequestID, res.ProviderRequestID, nil); err != nil {
		s.logSandbox(r, "it sleeps again after a copy: %v", err) // the reconciler settles it when the claim runs out
	}
	return why
}

// pausedAfterCopy is the reason of a pause that is no news: for everybody else the sandbox slept all the time.
const pausedAfterCopy = "copy"

// neverStarted: after this error of a start the sandbox sleeps on for sure. After a conflict it doesn't.
func neverStarted(why error) bool {
	return !errors.Is(why, ErrConflict) && (errors.Is(why, errNotAsked) || !unclear(why))
}

// settleFailedStart is for a start that gave no clear yes. Mostly the sandbox sleeps on. When the request may have got through,
// the provider settles it: a pause waits there for a start that is still under way.
func (s *Service) settleFailedStart(ctx context.Context, e *svcEntry, r db.CloudSandboxRow, why error) {
	ctx = context.WithoutCancel(ctx)
	if neverStarted(why) {
		s.sleepsOn(ctx, r)
		return
	}
	if ours, err := s.db.LastClaimOfCopy(ctx, r.ID, r.OpSeq); err != nil || !ours {
		return // the reconciler settles it when the claim runs out, or somebody else has it
	}
	pctx, cancel := context.WithTimeout(ctx, pauseTimeout)
	_, _, perr := e.driver.Pause(pctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef)
	cancel()
	info, err := s.providerInfo(ctx, e, r)
	if err != nil || info.State != ProviderPaused && info.State != ProviderStopped {
		s.logSandbox(r, "a start for a copy of its disk is not settled: %v", errors.Join(perr, err))
		if _, err := s.forceTransition(ctx, r.ID, "", db.CloudSandboxPatch{LookAgain: true, Op: &r.OpSeq}, nil); err != nil {
			s.logSandbox(r, "leave that start open: %v", err)
		}
		return
	}
	s.sleepsOn(ctx, r)
}

// errNotAsked marks a failed start whose driver never asked the provider for it.
var errNotAsked = errors.New("the provider was not asked to start it")

// NotAsked is for a FreshStarter that fails before its request to start.
func NotAsked(err error) error { return marked{err, errNotAsked} }

// sleepsOn gives the claim of a copy back that never woke the sandbox.
func (s *Service) sleepsOn(ctx context.Context, r db.CloudSandboxRow) {
	if _, err := s.forceTransition(context.WithoutCancel(ctx), r.ID, protocol.CloudSandboxPaused, db.CloudSandboxPatch{Op: &r.OpSeq}, nil); err != nil {
		s.logSandbox(r, "it still sleeps: %v", err)
	}
}

// copyFailed notes why there is no copy, and when the next one may begin: after 10 minutes, 1 hour and 6 hours.
func (s *Service) copyFailed(ctx context.Context, r db.CloudSandboxRow, why error) {
	ctx = context.WithoutCancel(ctx)
	stopped := errors.Is(why, errCopyStopped) || errors.Is(why, context.Canceled) && !errors.Is(why, context.DeadlineExceeded)
	again := 10 * time.Minute
	switch {
	case errors.Is(why, ErrCopyPointless):
		again = 0
	case stopped:
	case r.CopyFails == 2:
		again = time.Hour
	case r.CopyFails > 2:
		again = 6 * time.Hour
	}
	if err := s.db.CloudCopyFailed(ctx, r.ID, r.UseCount, again, stopped); err != nil {
		s.logSandbox(r, "%v", err)
	}
	s.logSandbox(r, "no copy of its disk: %v", why)
	if !stopped {
		_ = s.db.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: protocol.CloudEventCopyFailed, ActorKind: protocol.CloudActorSystem,
			RequestID: r.RequestID, Data: map[string]any{"error": copyProblem(why)}})
	}
}

// copyProblem is why for the timeline, without the mark for the next try.
func copyProblem(why error) string {
	var both interface{ Unwrap() []error }
	if errors.Is(why, ErrCopyPointless) && errors.As(why, &both) {
		for _, err := range both.Unwrap() {
			if !errors.Is(err, ErrCopyPointless) {
				return err.Error()
			}
		}
	}
	return why.Error()
}

// copiedEvent tells what a copy has, in place of the pause after it.
func copiedEvent(c db.CloudSave, paused *db.CloudEventRow) *db.CloudEventRow {
	ev := *paused
	ev.Type = protocol.CloudEventDiskCopied
	ev.Data = map[string]any{"bytes": c.Bytes, "complete": c.Complete, "threads": len(c.Threads)}
	if n := len(c.Report.NotSaved); n > 0 {
		ev.Data["not_saved"], ev.Data["not_saved_count"] = c.Report.NotSaved[:min(n, maxNotSavedNames)], n
	}
	if n := len(c.Report.Doubts); n > 0 {
		ev.Data["doubts"] = c.Report.Doubts[:min(n, 5)]
	}
	return &ev
}

// --- whoever needs the sandbox, or its place, comes first ---

// stopCopies ends the copy of one sandbox, or all of them ("").
func (s *Service) stopCopies(ctx context.Context, id string) []string {
	ids, err := s.db.StopCloudCopies(ctx, id)
	if err != nil {
		s.logf("cloud: %v", err)
	}
	return ids
}

// afterCopies stops all copies, because one may have the place that is missing, and waits until those sandboxes sleep. false:
// there was none.
func (s *Service) afterCopies(ctx context.Context) bool {
	ids := s.stopCopies(ctx, "")
	if len(ids) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for len(ids) > 0 {
		select {
		case <-ctx.Done():
			return true
		case <-time.After(250 * time.Millisecond):
		}
		ids = slices.DeleteFunc(ids, func(id string) bool {
			r, err := s.db.GetCloudSandbox(ctx, id)
			return err == nil && !underway(r)
		})
	}
	return true
}

// admitWake asks for the place of a wake.
func (s *Service) admitWake(ctx context.Context, req StartRequest, e *svcEntry, r db.CloudSandboxRow) (db.CloudAdmissionOutcome, error) {
	limits := s.limitsFor(r.OwnerUserID)
	ask := func(waits bool) (db.CloudAdmissionOutcome, error) {
		limits.Waits = waits
		return s.db.AdmitResumeCloudSandbox(ctx, r.ID, r.StateVersion, r.WorkspaceID, s.serviceAdmission(e), limits,
			db.CloudEventRow{Type: protocol.CloudEventResuming, ActorKind: protocol.CloudActorTurn, TurnID: req.TurnID})
	}
	out, err := ask(true) // so that nothing is noted before the copies are out of the way
	if err != nil || out.RefusedCode == "" || (!s.afterCopies(ctx) && req.Waits) {
		return out, err
	}
	return ask(req.Waits)
}

// admitCreate asks for the place of a new sandbox.
func (s *Service) admitCreate(ctx context.Context, row db.CloudSandboxRow, limits db.CloudLimits, services []db.CloudServiceAdmission, evRequested, evCreating db.CloudEventRow) (db.CloudAdmissionOutcome, error) {
	waits := limits.Waits
	limits.Waits = true
	out, err := s.db.AdmitCreateCloudSandbox(ctx, row, limits, services, evRequested, evCreating)
	if err != nil || out.Place == nil || out.Row.ID != "" || (!s.afterCopies(ctx) && waits) {
		return out, err
	}
	limits.Waits = waits
	if out, err = s.db.AdmitCreateCloudSandbox(ctx, row, limits, services, evRequested, evCreating); err != nil {
		return out, fmt.Errorf("after the copies: %w", err)
	}
	return out, nil
}
