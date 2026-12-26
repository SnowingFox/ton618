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
// right and try again, or say that it may start without. That is the thread's own choice and stays with it, in its sync row.

// cloudModeEmpty: a person let the thread start without the project's code. Older servers read it as no mode.
const cloudModeEmpty = "empty"

// codeMissingError stops a cloud start because something that belongs there didn't arrive.
type codeMissingError struct {
	line, fix string
	without   string // what a person may leave out to start anyway (protocol.CheckoutWithout…)
}

func (e *codeMissingError) Error() string { return e.line }

// startsWithoutCode reports whether a person chose that. An error is not a no: the turn or the save has to stop.
func (c *Coordinator) startsWithoutCode(ctx context.Context, threadID string) (bool, error) {
	ss, ok := c.store.(CloudSyncStore)
	if !ok {
		return false, nil
	}
	row, err := cloudThreadSync(ctx, ss, threadID)
	return row.Mode == cloudModeEmpty, err
}

// withoutCodeStays is why a thread that a person started without its project's code can't work on a device: there it would open
// the project's folder. The choice holds as long as the thread does.
const withoutCodeStays = "This thread was started without the code of its project, so it stays in the cloud. Start a new thread to work in the project's folder"

// StaysWithoutCode returns that reason for such a thread, and for a side chat of one, "" for every other. When nobody can say it,
// the error stops the caller.
func (c *Coordinator) StaysWithoutCode(ctx context.Context, thread protocol.Thread) (string, error) {
	empty, err := c.startsWithoutCode(ctx, firstNonEmptyStr(strings.TrimSpace(thread.ParentThreadID), thread.ID))
	if err != nil || !empty {
		return "", err
	}
	return withoutCodeStays, nil
}

// codeOnlyOnDevice stops a start, before there is a sandbox, when the project's code is only on a device and nobody handed it
// over. A thread that has a sandbox goes on: what it works on is there.
func (c *Coordinator) codeOnlyOnDevice(ctx context.Context, l turnLaunch, thread protocol.Thread, proj *protocol.Project) error {
	ss, ok := c.store.(CloudSyncStore)
	if !ok || proj == nil || strings.TrimSpace(proj.RepoURL) != "" || c.goesOnWithoutGit(ctx, l, thread) {
		return nil
	}
	row, err := cloudThreadSync(ctx, ss, thread.ID)
	if err != nil {
		return err
	}
	name := firstNonEmptyStr(strings.TrimSpace(proj.Name), "This project")
	if row.HandoffPending && row.Mode == "git_overlay" {
		// Asked for were the changes on top of a clone. Without an address that would become a copy of the whole folder.
		return &codeMissingError{line: name + " has no Git address any more, so the local work has nothing to go on top of", fix: protocol.CheckoutFixGitAddress, without: protocol.CheckoutWithoutCode}
	}
	device := c.projectDeviceName(ctx, *proj, &thread)
	if device == "" {
		return nil // empty on purpose
	}
	if row.HandoffPending || row.Mode == "folder" || row.Mode == cloudModeEmpty {
		return nil
	}
	if c.hasLiveSandbox(ctx, thread.ID) {
		return nil
	}
	return &codeMissingError{line: name + " has no Git address, and its code is only on " + device, fix: protocol.CheckoutFixGitAddress, without: protocol.CheckoutWithoutCode}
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
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix, st.FixUserID, st.FixButton, st.Without = e.line, e.fix, r.fixUserID, r.button, e.without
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

// MayRetry is ErrRetryNotYours when RetryCheckout would refuse userID. Whoever may not retry may not leave anything out either:
// that choice stays with the thread.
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

// StartWithout keeps a person's choice to start the thread without what is missing. It has to be what the stopped start
// offered: an old window must not take the code from a thread that has it by now.
func (c *Coordinator) StartWithout(ctx context.Context, threadID, what string) error {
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
		row.Mode = cloudModeEmpty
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
		brief: "The user started this thread without the code of " + name + ", so /workspace starts empty. Don't guess what the project is. Files made here are not pushed anywhere: tell the user when there is something to keep."}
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
