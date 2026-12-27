package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// resolveProjectWorkspace is resolveLaunchWorkspace for a thread that works in its project's
// folder: it clones the repository or makes the worktree when needed and sets ws.effectiveCwd.
// It returns false after ending the turn when there is no folder the agent may start in (TON-367).
func (c *Coordinator) resolveProjectWorkspace(ctx context.Context, l turnLaunch, thread *protocol.Thread, res *turnResources, ws *launchWorkspace) bool {
	tgtCfg, execTarget, input := l.tgtCfg, l.execTarget, l.input
	ownFolder := c.runsInOwnFolder(ctx, *thread)
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		if ownFolder {
			return true
		}
		rep := c.newCheckoutReporter(*thread, protocol.Project{ID: thread.ProjectID}, tgtCfg)
		c.refuseProjectFolder(ctx, l, rep, err)
		return false
	}
	ws.systemInstructions = proj.Instructions
	if why, err := c.StaysWithoutCode(ctx, *thread); err != nil || why != "" {
		if err == nil {
			err = &ProjectFolderError{Message: why}
		}
		c.refuseProjectFolder(ctx, l, c.newCheckoutReporter(*thread, proj, tgtCfg), err)
		return false
	}
	if why := c.PlaceProblem(ctx, *thread, proj, tgtCfg); why != "" && ownFolder {
		c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(why))
		return false
	}
	if ownFolder {
		// A captain's side thread or integration thread stays in the captain's folder and only
		// reads the project's instructions and folder list.
		c.maybeApplyPendingCloudChanges(ctx, *thread, TurnActingUser(*thread, input.UserID), tgtCfg, ws.effectiveCwd)
		ws.folders = c.projectFolders(ctx, execTarget, tgtCfg, proj, ws.effectiveCwd)
		return true
	}
	rep := c.newCheckoutReporter(*thread, proj, tgtCfg)
	// A cloud project (TON-74: no target) is always checked out on the thread's target; a folder
	// project without a target or a repository keeps the old "same" meaning.
	place, perr := c.placeProject(WithSender(ctx, input.UserID), *thread, tgtCfg, execTarget, proj, ws.effectiveCwd)
	if perr != nil {
		c.refuseProjectFolder(ctx, l, rep, perr)
		return false
	}
	sameTarget := place.sameTarget
	ws.effectiveCwd = place.cwd
	if place.moved {
		c.keepProjectFolder(ctx, thread, place.cwd)
	}
	// repoCwd is the project's main checkout on this target: its own cwd on its own target, the
	// recorded folder of a folder project, else a clone of its repository.
	repoCwd := ""
	if sameTarget {
		repoCwd = place.own
	} else if strings.TrimSpace(proj.RepoURL) == "" {
		repoCwd = place.recorded
	}
	// Ensure the checkout when the turn would run in it or branch off it (a cwd already
	// pointing at it is verified too: a recreated machine has a fresh volume).
	needRepo := ws.effectiveCwd == "" || (thread.Branch != "" && thread.WorktreePath == "") ||
		(tgtCfg.MachineID != "" && ws.effectiveCwd == ProjectCheckoutPath(proj, true))
	// The thread shows cloning / preparing while this runs, then ready or one-line error.
	if !sameTarget && needRepo && strings.TrimSpace(proj.RepoURL) != "" {
		coStart := time.Now()
		coPath, coErr := c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress)
		res.addSpan("project.checkout", coStart, coErr, map[string]any{"projectId": proj.ID, "path": coPath})
		if coErr != nil {
			if ctx.Err() != nil {
				rep.cancelled()
				c.failLaunch(l, "", nil)
				return false
			}
			line, fix := c.describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, coErr, tgtCfg.MachineID != "")
			rep.buttonOf(coErr)
			rep.fail(line, fix)
			c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(line))
			return false
		}
		repoCwd = coPath
	}
	if ws.effectiveCwd == "" {
		ws.effectiveCwd = repoCwd
	}
	if repoCwd != "" {
		if err := c.returnPendingGitWork(ctx, thread, TurnActingUser(*thread, input.UserID), tgtCfg, repoCwd); err != nil {
			c.failMissingCode(l, rep, err)
			return false
		}
		ws.effectiveCwd = firstNonEmptyStr(strings.TrimSpace(thread.WorktreePath), ws.effectiveCwd)
	}
	// A branch pinned on the thread without a worktree yet: check it out. A failure ends the
	// turn with the reason; it never runs on another branch (TON-346).
	if thread.Branch != "" && thread.WorktreePath == "" && repoCwd != "" {
		wt, wtErr := c.pinThreadWorktree(ctx, thread, execTarget, tgtCfg, proj, repoCwd, rep)
		if isProjectFolderError(wtErr) {
			c.refuseProjectFolder(ctx, l, rep, wtErr)
			return false
		}
		if wtErr != nil {
			if ctx.Err() != nil {
				rep.cancelled()
				c.failLaunch(l, "", nil)
				return false
			}
			log.Printf("thread %s: worktree: %s", thread.ID, errkind.Of(wtErr))
			line := failThreadWorktree(rep, thread.Branch, wtErr)
			c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(line))
			return false
		}
		if wt != "" {
			ws.effectiveCwd = wt
		}
	}
	if err := checkProjectFolder(ctx, execTarget, tgtCfg, proj, ws.effectiveCwd); err != nil {
		c.refuseProjectFolder(ctx, l, rep, err)
		return false
	}
	if ctx.Err() != nil {
		rep.cancelled()
	} else {
		rep.ready(ws.effectiveCwd)
	}
	c.maybeApplyPendingCloudChanges(ctx, *thread, TurnActingUser(*thread, input.UserID), tgtCfg, ws.effectiveCwd)
	ws.folders = c.projectFolders(ctx, execTarget, tgtCfg, proj, ws.effectiveCwd)
	return true
}
