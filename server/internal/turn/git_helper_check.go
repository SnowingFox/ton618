package turn

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// On a computer that isn't the person's own, git signs in through `ton git-credential`
// (GitCredentialHelperCommand). A `ton` from before TON-371 doesn't know that command, and the
// agent would find out only at its first push. So the command is asked before the agent starts,
// by what it can do and not by its version.

type gitHelperAnswer string

const (
	gitHelperReady   gitHelperAnswer = "ready"
	gitHelperMissing gitHelperAnswer = "missing" // no `ton` on the agent's PATH, or it can't run
	gitHelperTooOld  gitHelperAnswer = "too old"
	// gitHelperUnknown: the computer didn't answer. The turn goes on: whether it can run there at
	// all is not this check's to say, and a push still fails visibly.
	gitHelperUnknown gitHelperAnswer = "unknown"
)

const (
	gitHelperReadyTTL     = 10 * time.Minute
	gitHelperCheckTimeout = 6 * time.Second
)

// gitHelperCheck remembers which computers' `ton` can. Only a yes is kept: after a no, the next
// message or Retry asks again.
type gitHelperCheck struct {
	mu    sync.Mutex
	ready map[string]time.Time
}

// ask runs `ton git-credential probe` with the PATH the agent gets (path "" = the computer's own).
func (g *gitHelperCheck) ask(ctx context.Context, targetID string, t target.ExecutionTarget, path string) gitHelperAnswer {
	key := targetID + "\x00" + path
	g.mu.Lock()
	at, ok := g.ready[key]
	g.mu.Unlock()
	if ok && time.Since(at) < gitHelperReadyTTL {
		return gitHelperReady
	}
	req := target.ExecRequest{Command: "ton git-credential probe >/dev/null 2>&1", Shell: true, Timeout: gitHelperCheckTimeout}
	if path != "" {
		req.Env = map[string]string{"PATH": path}
	}
	actx, cancel := context.WithTimeout(ctx, gitHelperCheckTimeout)
	defer cancel()
	res, err := t.ExecOnce(actx, req)
	switch {
	case err != nil || res == nil || res.ExitCode < 0:
		return gitHelperUnknown
	case res.ExitCode == 126 || res.ExitCode == 127:
		return gitHelperMissing
	case res.ExitCode != 0:
		return gitHelperTooOld
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ready == nil {
		g.ready = map[string]time.Time{}
	}
	for k, at := range g.ready {
		if time.Since(at) >= gitHelperReadyTTL {
			delete(g.ready, k)
		}
	}
	g.ready[key] = time.Now()
	return gitHelperReady
}

// forget drops what a computer's `ton` answered: the `ton` there changed.
func (g *gitHelperCheck) forget(targetID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k := range g.ready {
		if strings.HasPrefix(k, targetID+"\x00") {
			delete(g.ready, k)
		}
	}
}

// checkGitHelper stops a turn whose git couldn't sign in as its person on this computer. A
// captain's conversation goes on, and its agent is told (id.NoSignIn). path is the agent's PATH.
func (c *Coordinator) checkGitHelper(ctx context.Context, l turnLaunch, thread protocol.Thread, id PushIdentity, path string, res *turnResources) (PushIdentity, bool) {
	if id.Computer != GitSharedComputer || id.RepoURL == "" || !id.Connected {
		return id, true
	}
	start := time.Now()
	answer := c.gitHelper.ask(ctx, l.gitTarget.ID, l.execTarget, path)
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil) // cancelled meanwhile
		return id, false
	}
	res.addSpan("git.helper", start, nil, map[string]any{"targetId": l.gitTarget.ID, "answer": string(answer)})
	if answer == gitHelperReady || answer == gitHelperUnknown {
		return id, true
	}
	reason := "it has no working ton command"
	if answer == gitHelperTooOld {
		reason = "its ton command is too old"
	}
	computer := firstNonEmptyStr(l.gitTarget.Name, "this computer")
	id.NoSignIn = "Git on " + computer + " can't sign in"
	if id.Account != "" {
		id.NoSignIn += " as " + id.Account
	}
	id.NoSignIn += ": " + reason
	if c.goesOnWithoutGit(ctx, l, thread) {
		return id, true
	}
	denied := &gitAccessError{fix: protocol.CheckoutFixRetry, message: id.NoSignIn + ". Try again, or use another computer"}
	if proj, err := c.store.GetProject(ctx, thread.ProjectID); err == nil {
		c.newCheckoutReporter(thread, proj, l.gitTarget).fail(denied.message, denied.fix)
	}
	c.failLaunch(l, ErrorCodeCheckoutFailed, denied)
	return id, false
}
