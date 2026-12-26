package turn

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
)

// PullRequestUpdatesOn: the server tells threads about their pull requests on GitHub (TON-472). The operator's switch is
// TON618_PR_UPDATES=off.
func PullRequestUpdatesOn() bool {
	if (config.Config{}).CodeProvider() != githost.ProviderGitHub {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TON618_PR_UPDATES"))) {
	case "off", "0", "false", "no":
		return false
	}
	return true
}

// ErrNotNow: the thread takes nothing from the server at the moment, and got nothing.
var ErrNotNow = errors.New("the thread takes no message from the server now")

// CanTell reports whether TellRunningTurn or StartIdle can work now: turns aren't held, no message waits in the
// thread's queue, and the running turn, if there is one, takes messages. Nobody is confirmed to have caused such news, so
// a route that needs a person takes none (RouteNeedsPerson).
func (c *Coordinator) CanTell(ctx context.Context, threadID string) (bool, error) {
	if held, err := c.mustWait(ctx, threadID); err != nil || held {
		return false, err
	}
	if qs, ok := c.queueStore(); ok {
		if waiting, err := waitingMessages(ctx, qs, threadID); err != nil || len(waiting) > 0 {
			return false, err
		}
	}
	if c.needsPersonSet() {
		if thread, err := c.store.GetThread(ctx, threadID); err != nil || c.routeNeedsPerson(ctx, thread, StartTurnInput{}) {
			return false, err
		}
	}
	return !c.IsTurnActive(threadID) || c.canSteer(ctx, threadID), nil
}

// TellRunningTurn gives input to the running turn. It starts none and leaves nothing in the queue. ErrNotNow:
// the turn certainly did not get it. After any other error it may have.
func (c *Coordinator) TellRunningTurn(ctx context.Context, threadID string, input StartTurnInput) error {
	_, err := c.steerActiveOnly(ctx, threadID, input)
	if threadBusy(err) || errors.Is(err, ErrNoActiveTurn) || errors.Is(err, ErrTurnOwnerOnly) {
		return ErrNotNow
	}
	return err
}

// StartIdle starts a turn on an idle thread. Unlike SendOrSteer it never leaves input in the queue, where what
// was true when it was written could stop being so. ErrNotNow: the thread isn't idle, or turns are held.
func (c *Coordinator) StartIdle(ctx context.Context, threadID string, input StartTurnInput) error {
	unlock, err := lockThreadQueue(ctx, threadID)
	if err != nil {
		return err
	}
	defer unlock()
	if ok, err := c.CanTell(ctx, threadID); err != nil {
		return err
	} else if !ok || c.IsTurnActive(threadID) {
		return ErrNotNow
	}
	_, err = c.StartTurn(ctx, threadID, input)
	if errors.Is(err, ErrTurnAlreadyActive) || errors.Is(err, db.ErrTurnsHeld) || errors.Is(err, ErrNeedsPerson) {
		return ErrNotNow
	}
	return err
}

const pullRequestUpdatesNote = " Your pull request: ton618 watches the open one of this thread, when it can read the repository, and writes `[pull request]` here when a check fails, it conflicts with its base, or a person reviews or comments. On a draft only a review or comment wakes you, the rest waits for your next turn. " +
	"So don't ask `gh pr checks` in a loop, and don't pass such results on to your captain or other threads. Look once when you need to know that all checks are green."
