package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A cloud thread of a project with code starts with that code, or it waits for a person (TON-372). They can put the reason
// right and try again, or say that it may start without. That is the thread's own choice and stays with it, in its sync row,
// until somebody gets the code (get_code.go).

// cloudModeEmpty: a person let the thread start without the project's code. Older servers read it as no mode.
const cloudModeEmpty = "empty"

// codeMissingError stops a cloud start because something that belongs there didn't arrive.
type codeMissingError struct {
	line, fix string
	without   string // what a person may leave out to start anyway (protocol.CheckoutWithout…)
	back      bool   // it runs without the code already: leaving it out is only the way back
}

func (e *codeMissingError) Error() string { return e.line }

// startsWithoutCode reports whether a person chose that. An error is not a no: the turn or the save has to stop.
func (c *Coordinator) startsWithoutCode(ctx context.Context, threadID string) (bool, error) {
	row, err := c.codeChoice(ctx, threadID)
	return row.Mode == cloudModeEmpty, err
}

// withoutCodeStays is why a thread that a person started without its project's code can't work on a device: there it would open
// the project's folder.
const withoutCodeStays = "This thread was started without the code of its project, so it stays in the cloud until it has the code. Start a new thread to work in the project's folder"

// StaysWithoutCode returns that reason for such a thread, and for a side chat of one, "" for every other. When nobody can say it,
// the error stops the caller.
func (c *Coordinator) StaysWithoutCode(ctx context.Context, thread protocol.Thread) (string, error) {
	empty, err := c.startsWithoutCode(ctx, firstNonEmptyStr(strings.TrimSpace(thread.ParentThreadID), thread.ID))
	if err != nil || !empty {
		return "", err
	}
	return withoutCodeStays, nil
}

type liveSandboxStore interface {
	GetLiveThreadSandbox(ctx context.Context, threadID string) (db.CloudSandboxRow, error)
}

// hasLiveSandbox reports whether the thread may have a sandbox with work in it. Not known counts as yes: nobody is offered to
// start without code where there may be some.
func (c *Coordinator) hasLiveSandbox(ctx context.Context, threadID string) bool {
	live, ok := c.store.(liveSandboxStore)
	if !ok {
		return false
	}
	_, err := live.GetLiveThreadSandbox(ctx, threadID)
	return !errors.Is(err, db.ErrNotFound)
}

// failMissing is fail with what the person may leave out.
func (r *checkoutReporter) failMissing(e *codeMissingError) {
	if r == nil {
		return
	}
	without, only := e.without, ""
	if without == protocol.CheckoutWithoutCode && !e.back {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var err error
		if only, err = r.c.whoLeavesOutCode(ctx, r.thread); err != nil {
			without = "" // nobody can say whose choice it is
		}
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix, st.FixUserID, st.FixButton, st.Without, st.WithoutUserID = e.line, e.fix, r.fixUserID, r.button, without, only
		r.finishStepsLocked(st, protocol.CheckoutStepError, now)
	})
}

// lastTurnOf is the newest of a thread's turns, nil when there is none.
func lastTurnOf(turns []protocol.TurnRecord) (last *protocol.TurnRecord) {
	for i := range turns {
		if last == nil || turns[i].TurnIndex >= last.TurnIndex {
			last = &turns[i]
		}
	}
	return last
}

func retryNotYours(thread protocol.Thread, last *protocol.TurnRecord, userID string) bool {
	return protocol.IsWorkstream(thread) && last != nil && last.UserID != "" && last.UserID != strings.TrimSpace(userID)
}

// MayRetry is ErrRetryNotYours when RetryCheckout would refuse userID.
func (c *Coordinator) MayRetry(ctx context.Context, threadID, userID string) error {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return err
	}
	turns, err := c.store.ListTurns(ctx, threadID)
	if err == nil && retryNotYours(thread, lastTurnOf(turns), userID) {
		return ErrRetryNotYours
	}
	return err
}

// StartWithout keeps userID's choice to start the thread without what is missing. It has to be what the stopped start
// offered: an old window must not take the code from a thread that has it by now. ErrNotTheirChoice: see whoLeavesOutCode.
func (c *Coordinator) StartWithout(ctx context.Context, threadID, what, userID string) error {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return err
	}
	st := thread.CheckoutStatus
	ss, ok := c.store.(CloudSyncStore)
	if !ok || st == nil || st.Phase != protocol.CheckoutPhaseError || what == "" || st.Without != what {
		return ErrNothingToRetry
	}
	row, err := cloudThreadSync(ctx, ss, threadID)
	if err != nil {
		return err
	}
	if what == protocol.CheckoutWithoutCode && row.Mode != cloudModeEmpty {
		if only, err := c.whoLeavesOutCode(ctx, thread); err != nil {
			return err
		} else if only != "" && only != strings.TrimSpace(userID) {
			return ErrNotTheirChoice
		}
	}
	switch {
	case isCloudThreadTarget(thread):
	case what == protocol.CheckoutWithoutLocalWork && row.PendingReturnTargetID != "":
		row.PendingReturnTargetID = "" // back on a device: it stays in the store, to download
	default:
		return ErrNothingToRetry
	}
	row.ThreadID, row.WorkspaceID, row.ProjectID = thread.ID, thread.WorkspaceID, thread.ProjectID
	row.HandoffPending = false
	if what == protocol.CheckoutWithoutCode {
		row.Mode, row.CodeWanted = cloudModeEmpty, false
	} else if row.PendingReturnTargetID == "" && isCloudThreadTarget(thread) {
		row.GitImported = false // from here on it is a thread like any other, on a branch of its own
	}
	_, err = ss.UpsertCloudThreadSync(ctx, row)
	return err
}

// withoutCodeByChoice is what the Setup block and the agent read in such a thread.
func withoutCodeByChoice(proj *protocol.Project) cloudNoCode {
	name := firstNonEmptyStr(strings.TrimSpace(proj.Name), "the project")
	return cloudNoCode{skip: "started without the code of " + name,
		brief: "The user started this thread without the code of " + name + ", so /workspace starts empty. Don't guess what the project is. Files made here are not pushed anywhere: tell the user when there is something to keep. They can still get the code with \"Get the code\" in this thread."}
}

// failMissingCode ends a turn that stopped before its sandbox. Any other error has only its text.
func (c *Coordinator) failMissingCode(l turnLaunch, rep *checkoutReporter, err error) {
	var missing *codeMissingError
	if errors.As(err, &missing) {
		rep.failMissing(missing)
	} else {
		rep.fail(err.Error(), protocol.CheckoutFixRetry)
	}
	rep.saveOnTurn(l.turnRecord.ID)
	c.failLaunch(l, ErrorCodeCheckoutFailed, err)
}

// localWorkMissing stops the start of a thread whose person asked for their local work. The handoff stays asked for, so Retry
// packs again. The code itself is there, so the thread can also start with what the remote has.
func localWorkMissing(rep *checkoutReporter, line string) error {
	rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepError, line, "", "")
	return &codeMissingError{line: line, fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutLocalWork}
}

// deviceNeedsUpdate says, before a device is asked for local work, that its ton618 can't hand any over ("" = it can).
func deviceNeedsUpdate(device node.CloudSyncRuntime) string {
	rt, ok := device.(node.NodeRuntime)
	if !ok {
		return ""
	}
	if how := node.CloudSyncUpdate(rt.Info()); how != "" {
		return "ton618 there needs an update. " + how
	}
	return ""
}
