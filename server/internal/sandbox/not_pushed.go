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

// ErrInTheWork is also in the error when the refusal lies in the work itself: secret files in the commits, or files
// that the Git host doesn't take from ton618.
var ErrInTheWork = errors.New("because of what is in it")

// ErrNoAccess is also in the error when the person this thread works for can't push to its repository: no account, not
// enough rights, or no such repository. They can repair that, so one more save runs before such a sandbox ends. A Git
// host that doesn't answer, or limits requests, is no such refusal.
var ErrNoAccess = errors.New("no access to the repository")

// ErrDiskFull is also in the error when the sandbox's disk is full. It counts as refused after fullDiskDays.
var ErrDiskFull = errors.New("the disk is full")

// fullDiskDays is on how many different days a save has to find the disk full before that is the last word.
const fullDiskDays = 3

// ErrNothingToPushTo: the thread has no repository in its sandbox, so no save can work.
var ErrNothingToPushTo = errors.New("the thread has no checkout in its sandbox")

// ErrNotCopied is also in the error when files for the captain's Drive are only in the sandbox and another try can copy
// them: there is no result yet, whatever else stands against the save.
var ErrNotCopied = errors.New("not copied to Drive")

const notSavedPrefix, notPushedPrefix = "Not saved: ", "Not pushed"

// unproven is why nobody can tell whether a save got everything.
type unproven struct{ error }

func notSavedText(why error) string {
	var waits waitsForPerson
	if errors.As(why, &waits) && why.Error() == waits.text {
		return waits.text
	}
	if errors.As(why, &unproven{}) {
		return "Maybe not everything is saved: " + why.Error()
	}
	if rest, ok := strings.CutPrefix(why.Error(), ErrNotPushed.Error()); ok {
		return notPushedPrefix + rest
	}
	return notSavedPrefix + why.Error()
}

// saveState is what the page puts into words about work that isn't saved. Without more, all that is known is why.
func saveState(why error) db.CloudSaveState {
	var waits waitsForPerson
	if errors.As(why, &waits) && why.Error() == waits.text {
		return waits.state
	}
	var shared sharedFailure
	if errors.As(why, &shared) {
		if state, ok := shared.allPushed(); ok {
			return state
		}
	}
	reason := strings.TrimPrefix(why.Error(), ErrNotPushed.Error())
	return db.CloudSaveState{Pushed: db.CloudPushedNot, Reason: strings.TrimSpace(strings.TrimPrefix(reason, ":"))}
}

// savedText is the reason a row carries, as an error text that notSavedText turns back into the same.
func savedText(r db.CloudSandboxRow) string {
	if rest, ok := strings.CutPrefix(r.Error, notPushedPrefix); ok {
		return ErrNotPushed.Error() + rest
	}
	return strings.TrimPrefix(r.Error, notSavedPrefix)
}

// KeptError tells the person who asked to end a sandbox why it is kept: its work is not saved.
type KeptError struct {
	Why error
	How string // what happened to the sandbox instead
}

func (e *KeptError) Error() string { return notSavedText(e.Why) + ". " + e.How }
func (e *KeptError) Unwrap() error { return e.Why }

// HasUnsavedWork reports whether an earlier save or push of the sandbox failed and nothing has settled it. Files that
// ton618 never saves are no such failure.
func (s *Service) HasUnsavedWork(ctx context.Context, id string) bool {
	r, err := s.db.GetCloudSandbox(ctx, id)
	return err == nil && !r.State.Terminal() && r.SaveFailure > 0 && r.StateReason != protocol.CloudStateLeftOut
}

// NotePush records ton618's push, or copy to the server, at the end of the turn that was use. It only warns: a failure
// and its reason stay until they are settled, but whatever the reason, a full save still has to look at everything
// before the sandbox may end (TON-362).
func (s *Service) NotePush(ctx context.Context, id string, use int64, branch string, files []string, complete bool, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // the push may have used up its own time
	defer cancel()
	res := db.CloudSaveResult{Use: use, Outcome: db.CloudSavePushed, Complete: complete}
	if err != nil {
		res = db.CloudSaveResult{Use: use, Outcome: db.CloudSaveNoResult, Why: notSavedText(err), State: saveState(err), Waits: errors.Is(err, ErrWaitsForPerson)}
	}
	r, ferr := s.db.FinishCloudSave(ctx, id, res)
	if ferr != nil {
		s.logf("cloud: sandbox=%s: record the push: %v", id, ferr)
		return
	}
	if errors.Is(err, ErrNotPushed) {
		s.recordSavedWork(ctx, r, SavedWork{Branch: branch, NotSaved: files}, err)
	}
	s.emit(r)
}

// NoteWorkLeft records that a push at the end of the turn that was use worked and still left something in the sandbox. It is for one
// whose last save had found everything pushed: the page asks its person then, and not only when the date is over (TON-640).
func (s *Service) NoteWorkLeft(ctx context.Context, id string, use int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.db.CloudWorkLeft(ctx, id, use, db.CloudPushedNot); err != nil {
		s.logf("cloud: sandbox=%s: %v", id, err)
	} else if r, err := s.db.GetCloudSandbox(ctx, id); err == nil {
		s.emit(r)
	}
}

// keepUsed is what happens to a used sandbox instead of an end for reason: it is paused, at version. why: its save
// did not work (nil = it did, or there was none). When the provider refuses, it runs on and the next pass tries
// again. A turn or a person who uses the sandbox meanwhile stops all of this. The error says what happened, for
// the person who asked to end it.
func (s *Service) keepUsed(ctx context.Context, r db.CloudSandboxRow, version int64, actor Actor, reason string, why error) (db.CloudSandboxRow, error) {
	out, perr := s.pauseSandbox(ctx, r.ID, version, actor, reason, true)
	switch {
	case perr == nil && why == nil:
		s.logSandbox(out, "used: paused instead of ended (%s)", reason)
		return out, nil
	case perr == nil:
		s.logSandbox(out, "used: paused instead of ended (%s, save: %v)", reason, why)
		how := "The sandbox is paused and keeps the work at least until " + shownDate(out).UTC().Format("Jan 2, 15:04 UTC")
		if reason != pausedToSave { // whoever only wanted to save it must not read how to delete it
			how += ". End it again to delete it"
		}
		return out, &KeptError{Why: why, How: how}
	case errors.Is(perr, db.ErrCloudStateConflict) || errors.Is(perr, db.ErrConflict) || out.State != protocol.CloudSandboxRunning:
		return out, perr // used, paused or ended meanwhile, or nobody knows yet
	}
	s.logSandbox(out, "used, and it can't be paused (%v): kept running (save: %v)", perr, why)
	exp, patch := s.now().Add(s.cfg.IdleAfter), db.CloudSandboxPatch{PauseError: strp(perr.Error())}
	if e := s.entry(out.ServiceID); e != nil && e.driver != nil {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := e.driver.SetTimeout(cctx, CallMeta{RequestID: out.RequestID}, out.ProviderRef, s.cfg.IdleAfter+s.idleGrace())
		cancel()
		if err != nil { // the deadline stays (TON-487), and the next pass tries again
			s.logSandbox(out, "keep it running: %v", err)
		} else {
			patch.ExpiresAt = timepp(&exp)
		}
	}
	if next, err := s.transition(ctx, out, "", patch, nil); err != nil {
		return out, err
	} else {
		out = next
	}
	if why == nil {
		return out, fmt.Errorf("the sandbox keeps running, because it can't be paused now: %w", perr)
	}
	return out, &KeptError{Why: why, How: "The sandbox keeps running, because it can't be paused now: " + perr.Error()}
}

// shownDate is the date a person sees: never later than what is really kept.
func shownDate(r db.CloudSandboxRow) time.Time {
	switch {
	case r.KeepUntil == nil && r.ProviderUntil == nil:
		return time.Time{}
	case r.KeepUntil == nil || (r.ProviderUntil != nil && r.ProviderUntil.Before(*r.KeepUntil)):
		return *r.ProviderUntil
	}
	return *r.KeepUntil
}

// rest is what this server does by itself with a running sandbox that nobody uses now: it saves and pauses a used
// one, and ends or pauses one that nobody ever used. It acts at the version that was read.
func (s *Service) rest(ctx context.Context, r db.CloudSandboxRow, reason string) {
	s.restUnless(ctx, r, reason, func() bool { return false })
}

// restUnless is rest that leaves a used sandbox running when inUse says so after the save.
func (s *Service) restUnless(ctx context.Context, r db.CloudSandboxRow, reason string, inUse func() bool) {
	policy := Actor{Kind: protocol.CloudActorPolicy}
	if r.UseCount == 0 {
		if s.cfg.IdleAction == IdlePause && !r.Spare && r.Kind == string(protocol.CloudSandboxKindThread) {
			_, _ = s.pauseSandbox(ctx, r.ID, r.StateVersion, policy, reason, false)
		} else {
			_, _ = s.endAt(ctx, r.ID, r.StateVersion, db.CloudPermitUnused, db.CloudDiskUse{}, policy, reason)
		}
		return
	}
	out, why := s.saveWork(ctx, r, r.StateVersion)
	if errors.Is(why, db.ErrCloudStateConflict) || errors.Is(why, db.ErrConflict) {
		return // somebody uses it, or another server is at it
	}
	if inUse() { // it runs on after the save
		if err := s.db.LookAtCloudWorkAgain(ctx, r.ID); err != nil {
			s.logSandbox(r, "%v", err)
		}
		return
	}
	if why == nil && out.PauseError != "" && s.endPastDate(ctx, out) { // see lastSave
		return
	}
	_, _ = s.keepUsed(ctx, out, out.StateVersion, policy, reason, why)
}
