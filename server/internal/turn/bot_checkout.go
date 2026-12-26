package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// projectCheckoutInfo is what a captain turn knows about its project's checkout on the target it
// runs on (TON-140). A captain runs in its bot home (SOUL.md, MEMORY.md, NOTES.md live there),
// never in the repository, so the checkout sits beside it and the captain is told where.
type projectCheckoutInfo struct {
	// known: the turn looked at the captain's project (it has one).
	known bool
	// instructions are the project's own instructions (added to the system prompt).
	instructions string
	// path is the checkout on this target, only once it exists (verified or just cloned).
	path string
	// err is the one-line reason the checkout couldn't be prepared ("" when it was, or when
	// the project has nothing to check out here).
	err string
}

// botProjectPersona returns the captain whose project a turn should check out: the thread itself
// when it is a captain, the captain an integration thread speaks for. ok=false for every other
// thread and for captains without a project.
func (c *Coordinator) botProjectPersona(ctx context.Context, thread protocol.Thread) (protocol.Thread, bool) {
	if thread.IsCaptain {
		return thread, strings.TrimSpace(thread.ProjectID) != ""
	}
	if persona, ok := c.integrationPersona(ctx, thread); ok {
		return persona, strings.TrimSpace(persona.ProjectID) != ""
	}
	return protocol.Thread{}, false
}

// ensureBotProjectCheckout checks a captain's project out on the target its turn runs on, the
// way a normal thread's project is (TON-77 workbench on a device, /workspace/<name> on a cloud
// machine, the project's own folder on its own target), with the same cloning / preparing /
// ready status line on the turn's thread (TON-88). The captain keeps running in its home.
//
// A failed checkout never fails the turn: the captain still runs in its home, the status line
// says why in one quiet line with its fix (Connect GitHub, repository access, retry), and the
// captain is told the project is not checked out. stop=true only when the turn was cancelled
// meanwhile (failLaunch already ran).
func (c *Coordinator) ensureBotProjectCheckout(ctx context.Context, l turnLaunch, persona protocol.Thread, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, res *turnResources) (projectCheckoutInfo, bool) {
	info := projectCheckoutInfo{}
	proj, err := c.store.GetProject(ctx, persona.ProjectID)
	if err != nil || (proj.WorkspaceID != "" && persona.WorkspaceID != "" && proj.WorkspaceID != persona.WorkspaceID) {
		return info, false
	}
	if why := c.PlaceProblem(ctx, l.thread, proj, tgtCfg); why != "" {
		c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(why))
		return info, true
	}
	info.known = true
	info.instructions = proj.Instructions
	thread := l.thread
	if why, err := c.StaysWithoutCode(ctx, thread); err != nil || why != "" { // a workstream: it goes on, without the checkout
		if info.err = "The user started this without the project's code"; err != nil {
			info.err = err.Error()
		}
		return info, false
	}
	if projectOnTarget(proj, thread.TargetID) {
		// A folder project on its own target: that folder is the checkout.
		info.path = strings.TrimSpace(proj.Cwd)
		return info, false
	}
	if strings.TrimSpace(proj.RepoURL) == "" || execTarget == nil {
		return info, false
	}
	rep := c.newCheckoutReporter(thread, proj, tgtCfg)
	rep.fixUserID = gitperson.From(ctx)
	coStart := time.Now()
	// Back off a recent failure: the captain runs without its checkout anyway, so a repository
	// it can't clone shouldn't cost every message a clone attempt (Retry clears it).
	path, coErr := c.ensureProjectCheckoutBackoff(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress, true)
	res.addSpan("project.checkout", coStart, coErr, map[string]any{"projectId": proj.ID, "path": path, "captain": persona.ID})
	if coErr != nil {
		if ctx.Err() != nil {
			rep.cancelled()
			c.failLaunch(l, "", nil)
			return info, true
		}
		line, fix := c.describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, coErr, tgtCfg.MachineID != "")
		rep.buttonOf(coErr)
		rep.failContinued(line, fix)
		info.err = line
		return info, false
	}
	info.path = path
	if ctx.Err() == nil {
		rep.ready(path)
	}
	return info, false
}

// applyTo puts what the turn found into the captain's "Your setup": a checkout path only when
// it exists (R6: never promise a path that isn't there), else why not.
func (i projectCheckoutInfo) applyTo(s *BotSetup) {
	if !i.known {
		return
	}
	s.CheckoutPath = i.path
	s.CheckoutError = i.err
	if i.path != "" {
		s.CheckoutError = ""
	}
}

// cliNeedsTurnToken reports whether the `ton` CLI of a turn on tgtCfg needs a turn token to
// reach this server at all (TON-140). The local owner secret only exists on a single-user
// (local auth mode) server's own computer, so:
//   - a multi-tenant (jwt) server has no local owner: every turn needs a token;
//   - a turn on a paired daemon (a device or pool host, not the embedded local node) runs on a
//     computer whose CLI may be signed in to some other server, or to none.
//
// Turns on the server's own computer in local mode keep the local secret (the CLI reads it),
// which the turn-token allowlist would only narrow.
func (c *Coordinator) cliNeedsTurnToken(tgtCfg protocol.ExecutionTarget) bool {
	if c.strictNodeTenancyEnabled() {
		return true
	}
	nodeID := strings.TrimSpace(tgtCfg.NodeID)
	if nodeID == "" {
		return false
	}
	if rt, ok := c.resolveNode(nodeID); ok && rt != nil && rt.Info().Embedded {
		return false
	}
	if il, ok := c.nodes.(nodeIdentityLookup); ok {
		if id, found := il.Identity(nodeID); found {
			switch strings.TrimSpace(id.Kind) {
			case "device", "pool":
				return true
			}
		}
	}
	return false
}
