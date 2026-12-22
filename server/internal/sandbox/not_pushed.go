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
// or because what a push would publish can't be checked. Trying again gives the same answer. The
// sandbox has the only copy of the work. A person can still end it, or delete the thread.
var ErrNotPushed = errors.New("not pushed")

// notPushed reports a live sandbox kept, or to be kept, for that reason.
func notPushed(r db.CloudSandboxRow) bool {
	switch r.State {
	case protocol.CloudSandboxRunning, protocol.CloudSandboxPausing, protocol.CloudSandboxPaused, protocol.CloudSandboxResuming:
		return r.StateReason == protocol.CloudStateNotPushed
	}
	return false
}

// notPushedPatch marks a sandbox with why its branch was not pushed (nil = pushed).
func notPushedPatch(why error) db.CloudSandboxPatch {
	if why == nil {
		return db.CloudSandboxPatch{StateReason: strp(""), Error: strp(""), KeepUntil: nilTime()} // counted again from the next pause
	}
	return db.CloudSandboxPatch{StateReason: strp(protocol.CloudStateNotPushed), Error: strp(notSavedText(why))}
}

func notSavedText(why error) string {
	if rest, ok := strings.CutPrefix(why.Error(), ErrNotPushed.Error()); ok {
		return "Not pushed" + rest
	}
	return "Not saved: " + why.Error()
}

// KeptError tells the person who asked to end a sandbox why it is kept: its work is not saved.
type KeptError struct {
	Why error
	How string // what happened to the sandbox instead
}

func (e *KeptError) Error() string { return notSavedText(e.Why) + ". " + e.How }
func (e *KeptError) Unwrap() error { return e.Why }

// HasUnsavedWork reports whether an earlier save or push of the sandbox failed and nothing has settled it.
func (s *Service) HasUnsavedWork(ctx context.Context, id string) bool {
	r, err := s.db.GetCloudSandbox(ctx, id)
	return err == nil && notPushed(r)
}

// NotePush records the outcome of ton618's push, or copy to the server, at the end of a turn. A refusal names
// files and sets the sandbox's date. Both stay until a push is complete.
func (s *Service) NotePush(ctx context.Context, id, branch string, files []string, complete bool, err error) {
	r, gerr := s.db.GetCloudSandbox(ctx, id)
	if gerr != nil || r.State.Terminal() {
		return
	}
	var patch db.CloudSandboxPatch
	switch {
	case errors.Is(err, ErrNotPushed):
		s.recordSavedWork(ctx, r, SavedWork{Branch: branch, NotSaved: files}, err)
		patch = notPushedPatch(err)
		if !notPushed(r) || r.KeepUntil == nil {
			patch.KeepUntil = timepp(timep(s.now().Add(s.cfg.PausedRetention)))
		}
	case err != nil:
		return
	default:
		if complete && notPushed(r) {
			patch = notPushedPatch(nil)
		}
		patch.SavedAt = timep(s.now())
	}
	if _, terr := s.forceTransition(ctx, id, "", patch, nil); terr != nil {
		s.logSandbox(r, "record the push: %v", terr)
	}
}

// keepUsed is what happens to a used sandbox instead of an end for reason: it is paused, at version. why:
// its save did not work (nil = it did, or there was none). While the provider can't pause it, it keeps
// running and the next pass tries again, until its date. Every step acts on the row as the one before
// left it, so a turn or a person who uses the sandbox meanwhile stops all of this. The error says what
// happened, for the person who asked to end it.
func (s *Service) keepUsed(ctx context.Context, r db.CloudSandboxRow, version int64, actor Actor, reason string, why error) (db.CloudSandboxRow, error) {
	e := s.entry(r.ServiceID)
	perr := error(ErrUnsupported)
	if e != nil && e.driver != nil && e.driver.Capabilities().Pause {
		var out db.CloudSandboxRow
		if out, perr = s.pauseSandbox(ctx, r.ID, version, actor, reason, true, why); perr == nil {
			s.logSandbox(out, "used: paused instead of ended (%s, save: %v)", reason, why)
			if why == nil {
				return out, nil
			}
			return out, &KeptError{Why: why, How: "The sandbox is paused and keeps the work until " +
				out.ExpiresAt.UTC().Format("Jan 2, 15:04 UTC") + ". End it again to delete it"}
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
		return r, fmt.Errorf("%w: the sandbox is %s", db.ErrConflict, r.State)
	}
	if actor.Kind == protocol.CloudActorPolicy && s.permitFor(r, actor, reason) == db.CloudPermitDate {
		s.logSandbox(r, "it couldn't be paused until its date (%v): ending it", perr)
		return s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitDate, actor, protocol.CloudEndRetention)
	}
	s.logSandbox(r, "used, and it can't be paused (%v): kept running (save: %v)", perr, why)
	patch := db.CloudSandboxPatch{ExpiresAt: timepp(timep(s.now().Add(s.cfg.IdleAfter))), PauseError: strp(perr.Error())}
	if why != nil {
		patch.StateReason, patch.Error = notPushedPatch(why).StateReason, notPushedPatch(why).Error
	}
	if r.KeepUntil == nil {
		patch.KeepUntil = timepp(timep(s.now().Add(s.cfg.PausedRetention)))
	}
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
	if why == nil {
		return out, fmt.Errorf("the sandbox keeps running, because it can't be paused now: %w", perr)
	}
	return out, &KeptError{Why: why, How: "The sandbox keeps running, because it can't be paused now: " + perr.Error()}
}

// saveThenEnd ends a running sandbox by policy, at the version it was read, after saving its work.
func (s *Service) saveThenEnd(ctx context.Context, r db.CloudSandboxRow, reason string) {
	policy := Actor{Kind: protocol.CloudActorPolicy}
	if r.UseCount == 0 {
		_, _ = s.killAt(ctx, r.ID, r.StateVersion, policy, reason)
		return
	}
	r, why := s.saveWorkBeforeKill(ctx, r, r.StateVersion)
	if errors.Is(why, db.ErrCloudStateConflict) {
		return // somebody uses it
	}
	_, _ = s.keepUsed(ctx, r, r.StateVersion, policy, reason, why)
}

// pauseByPolicy pauses an idle sandbox, or one at its longest run, at the version it was read. A used one that
// can't be paused is kept running until its date.
func (s *Service) pauseByPolicy(ctx context.Context, r db.CloudSandboxRow, reason string) {
	policy := Actor{Kind: protocol.CloudActorPolicy}
	if r.UseCount == 0 {
		_, _ = s.pauseAt(ctx, r.ID, r.StateVersion, policy, reason)
		return
	}
	_, _ = s.keepUsed(ctx, r, r.StateVersion, policy, reason, nil)
}
