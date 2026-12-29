package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Resume resumes a paused sandbox on request (user action; turns resume through Ensure).
func (s *Service) Resume(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	return s.wake(ctx, id, actor, false)
}

// Restart pauses a sandbox and starts it again, without its programs when the service can do that. It refuses like Pause
// while a turn runs there. A paused one is only started.
func (s *Service) Restart(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err == nil {
		err = s.refuse(actor.person(), r.OwnerUserID) // before it pauses: whoever may not wake it would leave it asleep
	}
	if err == nil && (r.ShownState() != protocol.CloudSandboxPaused || r.AwakeAfterCopy()) {
		r, err = s.Pause(ctx, id, actor, "restart")
	}
	if err != nil {
		return r, err
	}
	return s.wake(ctx, id, actor, true)
}

func (s *Service) wake(ctx context.Context, id string, actor Actor, fresh bool) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err == nil {
		err = s.refuse(actor.person(), r.OwnerUserID)
	}
	if err != nil {
		return r, err
	}
	if r.ThreadID != "" && r.Kind == string(protocol.CloudSandboxKindThread) {
		unlock, lerr := s.lockSandboxThreads(ctx, r)
		if lerr != nil {
			return r, lerr
		}
		defer unlock()
		r, err = s.db.GetCloudSandbox(ctx, id)
		if err != nil {
			return r, err
		}
	}
	if r.AwakeAfterCopy() {
		if r, err = s.takeOver(ctx, r, false); err != nil {
			return r, err
		}
		return s.setIdleClock(ctx, r.ID, false)
	}
	if r.State == protocol.CloudSandboxRunning {
		return r, nil
	}
	if r.State != protocol.CloudSandboxPaused && !r.Copying() { // resume ends a copy
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	st, err := s.resume(ctx, StartRequest{WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, ProjectID: r.ProjectID, Fresh: fresh}, r)
	if err != nil {
		return r, err
	}
	// Not held by a turn: start the idle clock with +idleGrace() so WIP save runs before provider kill (TON-272).
	return s.setIdleClock(ctx, st.Row.ID, false)
}

// Extend restarts a running sandbox's idle timer `minutes` from now (user action).
// Serialized under lockSandboxOp and persisted with CAS on running state so concurrent
// pause/kill transitions can never have their ExpiresAt overwritten (TON-272).
func (s *Service) Extend(ctx context.Context, id string, minutes int, actor Actor) (db.CloudSandboxRow, error) {
	if minutes < 1 || minutes > 240 {
		return db.CloudSandboxRow{}, errors.New("minutes must be 1..240")
	}
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

	for attempt := 0; attempt < 3; attempt++ {
		r, err := s.db.GetCloudSandbox(ctx, id)
		if err != nil {
			return r, err
		}
		if r.State != protocol.CloudSandboxRunning {
			return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
		}
		if r, err = s.takeOver(ctx, r, false); err != nil {
			return r, err
		}
		now := s.now()
		d := time.Duration(minutes) * time.Minute
		var maxLeft time.Duration
		longest := s.longestRun(ctx, r).Max
		hasMaxRun := longest > 0 && r.LastRunningAt != nil
		if hasMaxRun {
			maxLeft = longest - now.Sub(*r.LastRunningAt)
			if maxLeft <= 0 {
				return r, fmt.Errorf("%w: sandbox reached its maximum continuous run time", db.ErrConflict)
			}
			if maxLeft < d {
				d = maxLeft
			}
		}
		e := s.entry(r.ServiceID)
		if e == nil || e.driver == nil {
			return r, errors.New(s.serviceProblem(e))
		}
		providerTTL := d + s.idleGrace()
		if hasMaxRun && maxLeft < providerTTL {
			providerTTL = maxLeft
		}
		reqID := NewRequestID()
		res, err := e.driver.SetTimeout(ctx, CallMeta{RequestID: reqID}, r.ProviderRef, providerTTL)
		if err != nil {
			return r, err
		}
		exp := s.now().Add(d)
		if hasMaxRun {
			if maxDeadline := r.LastRunningAt.Add(longest); exp.After(maxDeadline) {
				exp = maxDeadline
			}
		}
		out, terr := s.transition(ctx, r, "", db.CloudSandboxPatch{ExpiresAt: timepp(&exp)}, &db.CloudEventRow{
			Type:              protocol.CloudEventExtended,
			ActorKind:         actor.Kind,
			ActorID:           actor.ID,
			RequestID:         reqID,
			ProviderRequestID: res.ProviderRequestID,
			Data:              map[string]any{"set_timeout": exp.UTC().Format(time.RFC3339), "minutes": minutes},
		})
		if errors.Is(terr, db.ErrCloudStateConflict) {
			continue
		}
		return out, terr
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	return r, db.ErrCloudStateConflict
}

// setIdleClock sets the provider and DB idle deadlines on a running sandbox that is not held
// by a turn lease (e.g. after Resume, WakeForThread, ResumeForInteractive, or TouchInteractive).
// Guarded by lockSandboxOp + CAS transition on running state so it never overwrites ExpiresAt on
// paused/killed rows or clobbers an active turn lease (TON-272).
// When preserveExtended is true, a longer valid deadline (such as a manual Extend) is kept.
func (s *Service) setIdleClock(ctx context.Context, id string, preserveExtended bool) (db.CloudSandboxRow, error) {
	return s.restartIdleClock(ctx, id, preserveExtended, false, time.Time{})
}

// restartIdleClock: latest is the end it sets at most (zero = none). A later one that somebody asked for stays.
func (s *Service) restartIdleClock(ctx context.Context, id string, preserveExtended, inUse bool, latest time.Time) (db.CloudSandboxRow, error) {
	unlockOp := s.lockSandboxOp(id)
	defer unlockOp()

	for attempt := 0; attempt < 3; attempt++ {
		r, err := s.db.GetCloudSandbox(ctx, id)
		if err != nil {
			return r, err
		}
		if r.State != protocol.CloudSandboxRunning {
			return r, nil
		}
		now := s.now()
		var used *time.Time // the date counts from the end of a use
		if inUse && r.UseCount > 0 {
			used = &now
		}
		if r.BusyHolder != "" || s.Busy(r.ID) {
			// Active turn lease owns ExpiresAt and provider TTL; only record activity via CAS.
			out, terr := s.transition(ctx, r, "", db.CloudSandboxPatch{LastActiveAt: &now, LastUsedAt: used}, nil)
			if errors.Is(terr, db.ErrCloudStateConflict) {
				continue
			}
			return out, terr
		}
		d := s.cfg.IdleAfter
		var maxDeadline time.Time
		var maxLeft time.Duration
		hasMaxRun := s.cfg.MaxRun > 0 && r.LastRunningAt != nil
		if hasMaxRun {
			maxDeadline = r.LastRunningAt.Add(s.cfg.MaxRun)
			maxLeft = maxDeadline.Sub(now)
			if maxLeft <= 0 {
				return r, nil
			}
			if maxLeft < d {
				d = maxLeft
			}
		}
		if !latest.IsZero() {
			if d = min(d, latest.Sub(now)); d <= 0 {
				return r, nil
			}
		}
		exp := now.Add(d)
		if preserveExtended && r.ExpiresAt != nil && r.ExpiresAt.After(exp) && (maxDeadline.IsZero() || !r.ExpiresAt.After(maxDeadline)) {
			// Respect a longer user-extended deadline (e.g. +1h); only bump LastActiveAt via CAS.
			out, terr := s.transition(ctx, r, "", db.CloudSandboxPatch{LastActiveAt: &now, LastUsedAt: used}, nil)
			if errors.Is(terr, db.ErrCloudStateConflict) {
				continue
			}
			return out, terr
		}
		providerTTL := d + s.idleGrace()
		if hasMaxRun && maxLeft < providerTTL {
			providerTTL = maxLeft
		}
		patch := db.CloudSandboxPatch{LastActiveAt: &now, LastUsedAt: used}
		if e := s.entry(r.ServiceID); e != nil && e.driver != nil && s.reachable(e, now) {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, serr := e.driver.SetTimeout(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, providerTTL)
			cancel()
			if serr != nil { // the deadline stays (TON-487)
				s.logSandbox(r, "set idle timeout: %v", serr)
			} else {
				patch.ExpiresAt = timepp(&exp)
			}
		}
		out, terr := s.transition(ctx, r, "", patch, nil)
		if errors.Is(terr, db.ErrCloudStateConflict) {
			continue
		}
		return out, terr
	}
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, nil
	}
	return r, db.ErrCloudStateConflict
}

// TouchInteractive refreshes a running sandbox's idle timer while an interactive session
// (Shell or Desktop) is active, bounded by MaxRun.
func (s *Service) TouchInteractive(ctx context.Context, id string) error {
	return s.touchUntil(ctx, id, time.Time{})
}

func (s *Service) touchUntil(ctx context.Context, id string, latest time.Time) error {
	_, err := s.restartIdleClock(ctx, id, true, true, latest)
	return err
}

// ResumeForInteractive wakes a paused (or pausing) sandbox for an interactive session (Shell / Desktop)
// and starts its idle clock. Serializes via lockThread with Ensure/Resume for thread sandboxes (TON-272).
func (s *Service) ResumeForInteractive(ctx context.Context, id string, actor Actor) (db.CloudSandboxRow, error) {
	r, err := s.db.GetCloudSandbox(ctx, id)
	if err == nil {
		err = s.refuse(actor.person(), r.OwnerUserID)
	}
	if err != nil {
		return r, err
	}
	if r.ThreadID != "" && r.Kind == string(protocol.CloudSandboxKindThread) {
		unlock, lerr := s.lockSandboxThreads(ctx, r)
		if lerr != nil {
			return r, lerr
		}
		defer unlock()
		r, err = s.db.GetCloudSandbox(ctx, id)
		if err != nil {
			return r, err
		}
	}
	if r.State == protocol.CloudSandboxRunning {
		if r, err = s.countUse(ctx, r); err != nil {
			return r, err
		}
		return s.setIdleClock(ctx, r.ID, true)
	}
	if r.State != protocol.CloudSandboxPaused && r.State != protocol.CloudSandboxPausing && !r.Copying() {
		return r, fmt.Errorf("%w: sandbox is %s", db.ErrConflict, r.State)
	}
	req := StartRequest{
		WorkspaceID:        r.WorkspaceID,
		OwnerUserID:        actor.ID,
		ThreadID:           r.ThreadID,
		ProjectID:          r.ProjectID,
		SkipAgentBootstrap: s.serverWS == "",
	}
	st, err := s.resume(ctx, req, r)
	if err != nil {
		return r, err
	}
	if r, err = s.countUse(ctx, st.Row); err != nil {
		return r, err
	}
	return s.setIdleClock(ctx, st.Row.ID, !st.Resumed)
}

// WakeForThread ensures a thread has a running cloud sandbox for interactive use (Shell / Desktop):
// waits for any in-flight start/resume, verifies liveness of an existing sandbox (resuming if
// paused, retiring & recreating if externally evicted at the provider), or starts a fresh one,
// and sets its idle clock. A wake is not a use: the app also asks for one when somebody only opens the thread.
// The shell, the desktop or the turn that follows counts itself.
func (s *Service) WakeForThread(ctx context.Context, req StartRequest, actor Actor) (db.CloudSandboxRow, error) {
	if err := s.refuse(actor.ID); err != nil {
		return db.CloudSandboxRow{}, err
	}
	if req.Kind == "" {
		req.Kind = protocol.CloudSandboxKindThread
	}
	if req.OwnerUserID == "" {
		req.OwnerUserID = actor.ID
	}
	if s.serverWS == "" {
		req.SkipAgentBootstrap = true
	}
	if req.ThreadID != "" {
		if live, err := s.db.GetLiveThreadSandbox(ctx, req.ThreadID); err == nil && !live.Copying() {
			switch live.State {
			case protocol.CloudSandboxRequested, protocol.CloudSandboxCreating, protocol.CloudSandboxResuming:
				waited, ok, werr := s.waitForInFlightSandbox(ctx, live.ID)
				if werr != nil {
					return db.CloudSandboxRow{}, werr
				}
				if ok && !waited.AwakeAfterCopy() {
					return s.setIdleClock(ctx, waited.ID, true)
				}
			}
		}
	}
	st, err := s.Ensure(ctx, req)
	if err != nil {
		return db.CloudSandboxRow{}, err
	}
	return s.setIdleClock(ctx, st.Row.ID, st.Reused)
}

// idleGrace is how long the provider's timeout trails ton618's idle deadline: enough for a few
// reconcile passes and the WIP save (commit + push) before a kill.
func (s *Service) idleGrace() time.Duration {
	g := 3*s.cfg.ReconcileEvery + 2*time.Minute
	if g > 10*time.Minute {
		g = 10 * time.Minute
	}
	return g
}
