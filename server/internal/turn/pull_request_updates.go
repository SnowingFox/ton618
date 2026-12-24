package turn

import (
	"context"
	"errors"
	"os"
	"strings"
)

// PullRequestUpdatesOn: the server tells threads about their pull requests (TON-472). The operator's switch is
// TON618_PR_UPDATES=off.
func PullRequestUpdatesOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TON618_PR_UPDATES"))) {
	case "off", "0", "false", "no":
		return false
	}
	return true
}

// TellRunningTurn gives input to the running turn. False: there is none, or it takes no messages now. It never
// starts a turn and leaves nothing in the queue, which would become one.
func (c *Coordinator) TellRunningTurn(ctx context.Context, threadID string, input StartTurnInput) (bool, error) {
	_, err := c.steerActiveOnly(ctx, threadID, input)
	if threadBusy(err) || errors.Is(err, ErrNoActiveTurn) {
		return false, nil
	}
	return err == nil, err
}

const pullRequestUpdatesNote = " Your pull request: ton618 watches the open one of this thread, when it can read the repository, and writes `[pull request]` here when a check fails, it conflicts with its base, or a person reviews or comments. " +
	"So don't ask `gh pr checks` in a loop, and don't pass such results on to your captain or other threads. Look once when you need to know that all checks are green."
