package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A Cloud turn whose Git host gives no answer about access waits and asks again (TON-417). Nothing has been
// started for it yet: no sandbox, no agent. It never goes on without an answer.
var (
	gitWaitPauses  = []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second} // the last one repeats
	gitWaitLimited = time.Minute                                                                            // after a request limit
	gitWaitMax     = 5 * time.Minute                                                                        // the last question is asked then
	gitWaitQuick   = 2 * time.Second                                                                        // a first answer usually comes sooner
	gitWaitLook    = time.Second                                                                            // how often it looks whether this server still starts work
)

// checkoutStepGitHost is the setup line's step while a turn waits.
const checkoutStepGitHost = "git_host_wait"

// hostAway is the Git host's problem when err says that it gave no answer.
func hostAway(err error) *GitHostProblem {
	var denied *gitAccessError
	if errors.As(err, &denied) && denied.problem != nil && denied.problem.Away {
		return denied.problem
	}
	return nil
}

// waitForGitHost asks again, for the same person, after a first question that got no answer (err). It
// returns nil when the turn may go on, a gitAccessError when it may not, and ctx's error when it was stopped.
func (c *Coordinator) waitForGitHost(ctx context.Context, l turnLaunch, thread protocol.Thread, proj protocol.Project, err error) error {
	rep := c.newCheckoutReporter(thread, proj, l.tgtCfg)
	end := time.Now().Add(gitWaitMax)
	pause := func(try int, p *GitHostProblem) <-chan time.Time {
		line := "Waiting for " + firstNonEmptyStr(p.Host, "the Git host") + " to answer"
		rep.cloudStep(checkoutStepGitHost, line, protocol.CheckoutStepRunning, "", "", line)
		d := gitWaitPauses[min(try, len(gitWaitPauses)-1)]
		if p.Limited {
			d = gitWaitLimited
		}
		return time.After(min(d, time.Until(end)))
	}
	look := time.NewTicker(gitWaitLook)
	defer look.Stop()
	answer := make(chan error, 1)
	next := pause(0, hostAway(err))
	for try := 1; ; {
		select {
		case <-ctx.Done():
			rep.cancelled()
			return ctx.Err()
		case <-look.C:
			if c.startsNoTurns(ctx) {
				rep.cancelled()
				return l.m.endWithServer()
			}
		case <-next:
			go func() {
				a, err := c.requireGitAccess(ctx, thread.WorkspaceID, l.tgtCfg, proj, GitAccess{})
				if err == nil && a.Left != "" {
					err = &gitAccessError{message: a.Left, fix: protocol.CheckoutFixRetry}
				}
				answer <- err
			}()
		case err := <-answer:
			p := hostAway(err)
			switch {
			case ctx.Err() != nil: // above
			case p != nil && time.Now().Before(end):
				next = pause(try, p)
				try++
			case err != nil:
				return err // the failure takes the place of the line
			default:
				rep.cancelled()
				err := c.checkWaitingSender(ctx, l)
				if err == nil && c.startsNoTurns(ctx) { // last, right before a sandbox is asked for
					err = l.m.endWithServer()
				}
				return err
			}
		}
	}
}

// startsNoTurns: this server hands over to the next one, whose sandboxes would connect there, or an operator
// holds new turns.
func (c *Coordinator) startsNoTurns(ctx context.Context) bool {
	if c.crewWakeForwardSet() {
		return true
	}
	hs, ok := c.holdStore()
	if !ok {
		return false
	}
	h, err := hs.GetTurnHold(ctx)
	return err == nil && h.Active
}

// endWithServer ends a turn whose agent has not begun as a stop of the server does: its message stays, with
// Retry.
func (m *managedTurn) endWithServer() error {
	m.shutdown.Store(true)
	m.cancelCtx()
	return context.Canceled
}

// checkWaitingSender: a turn that waited is like a message that waited in the queue. Its sender may have lost
// access meanwhile, which a public repository doesn't show.
func (c *Coordinator) checkWaitingSender(ctx context.Context, l turnLaunch) error {
	thread, err := c.store.GetThread(ctx, l.thread.ID)
	if err == nil {
		err = c.checkQueuedSender(ctx, thread, l.input)
	}
	if sender := strings.TrimSpace(l.input.UserID); err == nil && protocol.IsWorkstream(thread) && sender != "" && !protocol.IsWorkstreamMember(thread, sender) {
		err = ErrSenderLostAccess
	}
	switch {
	case err == nil || ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrSenderLostAccess):
		return &gitAccessError{fix: protocol.CheckoutFixRetry, message: "Whoever sent this can no longer write in this thread"}
	}
	return &gitAccessError{fix: protocol.CheckoutFixRetry, message: "Couldn't check whether its sender can still write in this thread. Try again"}
}

// waitsForGitHost: what is sent to the thread now is stored and becomes the next turn, so that a restart
// during the wait doesn't lose it. That begins with a first question that takes long.
func (c *Coordinator) waitsForGitHost(threadID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m := c.active[threadID]
	if m == nil || !c.canQueue() {
		return false
	}
	since := m.gitWait.Load()
	return since != 0 && time.Since(time.Unix(0, since)) >= gitWaitQuick
}
