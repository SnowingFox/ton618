package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrNotPushed: ton618 refused to push the thread's branch, because its commits contain a secret file
// or because what a push would publish can't be checked. Trying again gives the same answer, so the
// sandbox has the only copy of the work: whatever would end it pauses it instead, for the paused
// retention. A person can still end the paused sandbox, or delete the thread.
var ErrNotPushed = errors.New("not pushed")

// notPushed reports a live sandbox kept, or to be kept, for that reason.
func notPushed(r db.CloudSandboxRow) bool {
	switch r.State {
	case protocol.CloudSandboxRunning, protocol.CloudSandboxPausing, protocol.CloudSandboxPaused, protocol.CloudSandboxResuming:
		return r.StateReason == protocol.CloudStateNotPushed
	}
	return false
}

// stillNotPushed is the refusal of an earlier push that nothing has settled since (nil = none).
func stillNotPushed(r db.CloudSandboxRow) error {
	if !notPushed(r) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrNotPushed, strings.TrimPrefix(r.Error, "Not pushed: "))
}

// notPushedPatch marks a sandbox with why its branch was not pushed (nil = pushed).
func notPushedPatch(why error) db.CloudSandboxPatch {
	if why == nil {
		return db.CloudSandboxPatch{StateReason: strp(""), Error: strp("")}
	}
	text := "Not pushed" + strings.TrimPrefix(why.Error(), ErrNotPushed.Error())
	return db.CloudSandboxPatch{StateReason: strp(protocol.CloudStateNotPushed), Error: &text}
}

// clearNotPushed drops the mark after a save that worked, only while the sandbox is as it was read.
func (s *Service) clearNotPushed(ctx context.Context, r db.CloudSandboxRow) db.CloudSandboxRow {
	if !notPushed(r) {
		return r
	}
	out, err := s.transition(ctx, r, "", notPushedPatch(nil), nil)
	if err != nil {
		return r
	}
	return out
}

// NotePush records the outcome of ton618's push at the end of a turn: a refusal names files and stays
// on the sandbox until a push works.
func (s *Service) NotePush(ctx context.Context, id, branch string, files []string, err error) {
	r, gerr := s.db.GetCloudSandbox(ctx, id)
	if gerr != nil || r.State.Terminal() {
		return
	}
	switch {
	case errors.Is(err, ErrNotPushed):
		s.recordSavedWork(ctx, r, SavedWork{Branch: branch, NotSaved: files}, err)
	case err != nil || !notPushed(r):
		return
	}
	if _, terr := s.forceTransition(ctx, id, "", notPushedPatch(err), nil); terr != nil {
		s.logSandbox(r, "record the push: %v", terr)
	}
}

// keepNotPushed is what happens to a sandbox instead of the kill for reason: it is paused, at version.
// While the provider can't pause it, it keeps running and the next pass tries again, until the
// paused retention after its longest run is over: then it is ended. Every step acts on the row as
// the one before left it, so a turn or a person who uses the sandbox meanwhile stops all of this.
// The error says what happened, for the person who asked to end it.
func (s *Service) keepNotPushed(ctx context.Context, r db.CloudSandboxRow, version int64, actor Actor, reason string, why error) (db.CloudSandboxRow, error) {
	e := s.entry(r.ServiceID)
	perr := error(ErrUnsupported)
	if e != nil && e.driver != nil && e.driver.Capabilities().Pause {
		var out db.CloudSandboxRow
		if out, perr = s.pauseSandbox(ctx, r.ID, version, actor, reason, why); perr == nil {
			s.logSandbox(out, "%v: paused instead of ended (%s)", why, reason)
			return out, fmt.Errorf("%w. The sandbox is paused and keeps the work until %s. End it again to delete it",
				why, out.ExpiresAt.UTC().Format("Jan 2, 15:04 UTC"))
		}
		if errors.Is(perr, db.ErrCloudStateConflict) || errors.Is(perr, db.ErrConflict) || out.ID == "" {
			return r, perr // used, paused or ended meanwhile
		}
		r = out // the refused pause wrote the row
	} else if version == anyVersion {
		cur, err := s.db.GetCloudSandbox(ctx, r.ID)
		if err != nil {
			return r, err
		}
		r = cur
	}
	if r.State != protocol.CloudSandboxRunning {
		return r, fmt.Errorf("%w. The sandbox is %s", why, r.State)
	}
	if limit := s.cfg.MaxRun + s.cfg.PausedRetention; actor.Kind == protocol.CloudActorPolicy && s.cfg.MaxRun > 0 &&
		r.LastRunningAt != nil && s.now().Sub(*r.LastRunningAt) >= limit {
		s.logSandbox(r, "%v, and it couldn't be paused for %s (%v): ending it", why, s.cfg.PausedRetention, perr)
		out, err := s.killAt(ctx, r.ID, r.StateVersion, actor, protocol.CloudEndRetention)
		if err != nil {
			s.logSandbox(r, "end after the paused retention: %v", err)
		}
		return out, err
	}
	s.logSandbox(r, "%v, and it can't be paused (%v): kept running", why, perr)
	patch := notPushedPatch(why)
	patch.ExpiresAt = timepp(timep(s.now().Add(s.cfg.IdleAfter)))
	out, err := s.transition(ctx, r, "", patch, nil)
	if err != nil {
		return r, err
	}
	if e != nil && e.driver != nil {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := e.driver.SetTimeout(cctx, CallMeta{RequestID: r.RequestID}, r.ProviderRef, s.cfg.IdleAfter+s.idleGrace()); err != nil {
			s.logSandbox(r, "keep it running: %v", err)
		}
	}
	return out, fmt.Errorf("%w. The sandbox keeps running, because it can't be paused now: %w", why, perr)
}

// saveThenKill ends a running sandbox by policy, at the version it was read, after saving its work.
func (s *Service) saveThenKill(ctx context.Context, r db.CloudSandboxRow, reason string) {
	policy := Actor{Kind: protocol.CloudActorPolicy}
	r, why := s.saveWorkBeforeKill(ctx, r)
	if why != nil {
		_, _ = s.keepNotPushed(ctx, r, r.StateVersion, policy, reason, why)
		return
	}
	// Kill re-checks s.Busy(r.ID) under lockSandboxOp for CloudEndIdle so a turn starting during the
	// save cannot be killed mid-turn.
	_, _ = s.killAt(ctx, r.ID, r.StateVersion, policy, reason)
}
