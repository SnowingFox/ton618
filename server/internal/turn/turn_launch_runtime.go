package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// launchWorkspace captures the working directory, project instructions, extra project folders,
// and optional captain project checkout resolved before a turn starts its harness.
type launchWorkspace struct {
	effectiveCwd       string
	systemInstructions string
	folders            projectFolderSet
	botCheckout        projectCheckoutInfo
}

// prepareCloudLaunch resolves sandbox ownership to the main/root thread, serializes cold-start /
// attach setup per owner thread, resumes or starts the sandbox, injects or attaches, syncs the
// `ton` CLI and Captain Drive, and updates l.tgtCfg / l.execTarget / *thread in place.
func (c *Coordinator) prepareCloudLaunch(
	ctx context.Context,
	l *turnLaunch,
	thread *protocol.Thread,
	res *turnResources,
	tokens TurnTokenIssuer,
) (*cloudLaunch, machineCLIPath, bool) {
	tgtCfg := l.tgtCfg
	input := l.input

	// The route first (TON-209): a turn that can't run in a sandbox fails before one starts
	// (and is billed). A sandbox runs only on a gateway route of the turn's user.
	{
		ri := c.resolveRouteForActor(ctx, *thread, input.UserID)
		if rerr := cloudRouteError(thread.Harness, thread.RouteID, ri, tokens != nil); rerr != nil {
			res.addSpan("route.cloud", time.Now(), rerr, map[string]any{"routeId": thread.RouteID, "kind": string(ri.RouteKind)})
			c.failLaunch(*l, rerr.Code, rerr)
			return nil, machineCLIPath{}, false
		}
	}
	owner, isSide, oerr := c.cloudSandboxOwner(ctx, *thread)
	if oerr != nil {
		c.failLaunch(*l, protocol.CloudErrUnavailable, oerr)
		return nil, machineCLIPath{}, false
	}
	unlockCloudSetup, lerr := c.lockCloudSetup(ctx, owner.ID)
	if lerr != nil {
		c.failLaunch(*l, "", nil)
		return nil, machineCLIPath{}, false
	}
	// Release the per-owner setup lock on every exit path (including before the harness starts,
	// so main and side turns execute concurrently in the shared sandbox).
	defer unlockCloudSetup()

	// Reload owner under the setup lock so a side turn sees Cwd/WorktreePath/TargetID
	// persisted by a concurrent main cold start (or detects that the parent left Cloud).
	if isSide {
		owner, _, oerr = c.cloudSandboxOwner(ctx, *thread)
		if oerr != nil {
			c.failLaunch(*l, protocol.CloudErrUnavailable, oerr)
			return nil, machineCLIPath{}, false
		}
		if !isCloudThreadTarget(owner) {
			c.failLaunch(*l, protocol.CloudErrUnavailable, errors.New("the parent thread no longer runs in the cloud"))
			return nil, machineCLIPath{}, false
		}
	} else if latest, err := c.store.GetThread(ctx, owner.ID); err == nil {
		owner = latest
		*thread = latest
	}
	cl, ok := c.openCloud(ctx, *l, *thread, owner, isSide, tgtCfg, res)
	if !ok {
		return nil, machineCLIPath{}, false
	}
	res.addCleanup(func(ctx context.Context) { cl.release(ctx) })
	tgtCfg = cl.tgtCfg
	l.execTarget = cl.exec
	l.tgtCfg = cl.tgtCfg
	c.mu.Lock()
	l.m.runNode = cl.tgtCfg.NodeID
	c.mu.Unlock()
	if isSide && c.cloudSideCanAttach(ctx, cl, owner) {
		// Main sandbox is already running with its workspace ready: attach directly in the
		// parent's live cwd without re-running git fetch/checkout/env/setup/startup or mutating
		// the parent thread.
		attachStart := time.Now()
		aerr := c.attachCloudSide(ctx, cl, *thread, owner, TurnActingUser(*thread, input.UserID), res)
		res.addSpan("cloud.attach", attachStart, aerr, map[string]any{"sandboxId": cl.started.Row.ID, "requestId": cl.started.Row.RequestID})
		if aerr != nil {
			if ctx.Err() != nil {
				cl.rep.cancelled()
				c.failLaunch(*l, "", nil)
				return nil, machineCLIPath{}, false
			}
			line := sanitizeSetupDetail(cleanCloudInjectError(aerr))
			code := ErrorCodeCheckoutFailed
			var he *cloudHarnessError
			if errors.As(aerr, &he) {
				line, code = sanitizeSetupDetail(he.line), protocol.CloudErrHarnessMissing
			}
			cl.rep.fail(line, "")
			cl.rep.saveOnTurn(l.turnRecord.ID)
			c.failLaunch(*l, code, errors.New(line))
			return nil, machineCLIPath{}, false
		}
		// Sync only the side thread's own sandbox paths so aux lookups match; never touch owner.
		sideRoot := firstNonEmptyStr(strings.TrimSpace(cl.repoPath), strings.TrimSpace(cl.root), protocol.MachineWorkspaceRoot)
		sideWT := strings.TrimSpace(cl.worktree)
		if strings.TrimSpace(thread.Cwd) != sideRoot || strings.TrimSpace(thread.WorktreePath) != sideWT {
			if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
				latest.Cwd = sideRoot
				latest.WorktreePath = sideWT
				if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
					*thread = updated
				}
			}
		}
	} else {
		fallbackInject := false
		if isSide && cl.reused {
			fallbackInject = true
			// Falling back from attach to injection because the repo checkout wasn't on disk yet:
			// clear SharedAttached and update the reuse step detail so it doesn't claim "attached".
			cl.rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
				if st.Sandbox != nil {
					st.Sandbox.SharedAttached = false
				}
				for i := range st.Steps {
					if st.Steps[i].ID == protocol.CheckoutStepSandboxReuse {
						st.Steps[i].Detail = shortSandboxID(cl.started.Row.ID)
					}
				}
			})
		}
		ownerPtr := &owner
		if !isSide {
			ownerPtr = thread
		}
		inj := &cloudInjector{c: c, cl: cl, thread: thread, owner: ownerPtr, isSide: isSide, freshCheckout: fallbackInject, l: *l, res: res}
		injStart := time.Now()
		ierr := c.cloudServiceMust().Inject(ctx, inj, &sandbox.InjectContext{Started: cl.started, ThreadID: owner.ID, TurnID: l.turnRecord.ID, Snapshot: cl.started.Snapshot})
		res.addSpan("cloud.inject", injStart, ierr, map[string]any{"sandboxId": cl.started.Row.ID, "requestId": cl.started.Row.RequestID})
		if ierr != nil {
			if ctx.Err() != nil {
				cl.rep.cancelled()
				c.failLaunch(*l, "", nil)
				return nil, machineCLIPath{}, false
			}
			line := sanitizeSetupDetail(cleanCloudInjectError(ierr))
			code := ErrorCodeCheckoutFailed
			var he *cloudHarnessError
			if errors.As(ierr, &he) {
				line, code = sanitizeSetupDetail(he.line), protocol.CloudErrHarnessMissing
			}
			cl.rep.fail(line, "")
			cl.rep.saveOnTurn(l.turnRecord.ID)
			c.failLaunch(*l, code, errors.New(line))
			return nil, machineCLIPath{}, false
		}
		cl.repoPath, cl.worktree, cl.root = inj.repoPath, inj.worktree, inj.root
		cl.codeNote = inj.codeNote
		cl.folderMode, cl.gitImported, cl.gitBaseSHA, cl.folderBrief = inj.folderMode, inj.gitImported, inj.gitBaseSHA, inj.folderBrief
		// Persist the sandbox paths on the sandbox owner so nothing (git status, files, the
		// next turn) reads a device path for a cloud thread: Cwd is the checkout root (or
		// the empty workspace), the worktree stays in WorktreePath only (a linked worktree
		// keeps Cwd at the repo root).
		root := firstNonEmptyStr(strings.TrimSpace(cl.repoPath), strings.TrimSpace(cl.root), protocol.MachineWorkspaceRoot)
		if strings.TrimSpace(ownerPtr.Cwd) != root || (inj.worktree == "" && strings.TrimSpace(ownerPtr.WorktreePath) != "") {
			if latest, err := c.store.GetThread(ctx, ownerPtr.ID); err == nil {
				latest.Cwd = root
				if inj.worktree == "" {
					latest.WorktreePath = ""
				}
				if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
					*ownerPtr = updated
				}
			}
		}
		if isSide {
			if strings.TrimSpace(thread.Cwd) != root || strings.TrimSpace(thread.WorktreePath) != strings.TrimSpace(inj.worktree) {
				if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
					latest.Cwd = root
					latest.WorktreePath = strings.TrimSpace(inj.worktree)
					if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
						*thread = updated
					}
				}
			}
		}
	}
	// The server's `ton` CLI before the setup settles (TON-347): its step, when there is news,
	// belongs to this turn's Setup block. A failed sync never fails the turn.
	cliStart := time.Now()
	cliRep := c.syncCLI(ctx, cl.exec, tgtCfg, c.nodeEpoch(tgtCfg.NodeID))
	res.addSpan("cloud.cli_sync", cliStart, cliRep.err, map[string]any{"sandboxId": cl.started.Row.ID, "noBundle": cliRep.noBundle, "uploaded": cliRep.uploaded})
	reportCLISyncStep(cl.rep, cliRep, cl.reused)
	cl.rep.ready(cl.cwd())
	cl.rep.saveOnTurn(l.turnRecord.ID)
	cliPath := cliRep.path
	if !isSide || !cl.reused {
		driveStart := time.Now()
		driveErr := c.pullCloudDrive(ctx, cl, *thread)
		res.addSpan("cloud.drive_pull", driveStart, driveErr, map[string]any{"sandboxId": cl.started.Row.ID})
	}
	return cl, cliPath, true
}

// prepareMachineLaunch wakes a managed cloud machine, acquires its turn lease, rebuilds the
// execution target on the woken node, refreshes git identity, and syncs skills + `ton` CLI.
func (c *Coordinator) prepareMachineLaunch(
	ctx context.Context,
	l *turnLaunch,
	thread protocol.Thread,
	res *turnResources,
) (machineCLIPath, bool) {
	tgtCfg := l.tgtCfg
	gateStart := time.Now()
	lease, gateErr := c.gate().EnsureReady(ctx, tgtCfg.ID, thread.ID, l.turnRecord.ID, func(stage, message string) {
		_, _ = l.norm.Emit(context.Background(), protocol.StreamEvent{
			Type: "machine_status", TurnID: l.turnRecord.ID, Status: stage, Message: message,
		})
	})
	res.addSpan("machine.ensure_ready", gateStart, gateErr, map[string]any{"machineId": tgtCfg.MachineID})
	if gateErr != nil && !errors.Is(gateErr, machines.ErrNotMachine) {
		if ctx.Err() != nil {
			c.failLaunch(*l, "", nil)
			return machineCLIPath{}, false
		}
		code := "machine_unavailable"
		switch {
		case errors.Is(gateErr, machines.ErrOutOfCredits):
			code = "out_of_credits"
		case errors.Is(gateErr, machines.ErrCapacity):
			code = "machine_capacity"
		}
		c.failLaunch(*l, code, gateErr)
		return machineCLIPath{}, false
	}
	res.lease = lease
	// Reload: waking may have moved the target to a new node/generation.
	if fresh, err := c.store.GetTarget(ctx, tgtCfg.ID); err == nil {
		tgtCfg = fresh
	}
	rt, nerr := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
	if errors.Is(nerr, ErrNodeNotAllowed) {
		c.failLaunch(*l, "node_not_allowed", nerr)
		return machineCLIPath{}, false
	}
	if nerr != nil {
		c.failLaunch(*l, "machine_unavailable", fmt.Errorf("machine node %s is not connected", tgtCfg.NodeID))
		return machineCLIPath{}, false
	}
	built, err := rt.Target(tgtCfg)
	if err != nil {
		buildErr := fmt.Errorf("build execution target %s: %w", tgtCfg.ID, err)
		c.failLaunch(*l, classifyLaunchFailure(true, ErrorCodeMachineError, buildErr), buildErr)
		return machineCLIPath{}, false
	}
	l.execTarget = built
	l.tgtCfg = tgtCfg
	// W14: attribute this turn's commits to the thread creator's GitHub account.
	idStart := time.Now()
	_, idErr := refreshMachineGitIdentity(ctx, built, thread)
	res.addSpan("machine.git_identity", idStart, idErr, map[string]any{"machineId": tgtCfg.MachineID})
	// Sync shared workspace skills (and creator personal skills only on private single-owner threads)
	// to the cloud machine so Claude Code, Codex and OpenCode automatically discover them.
	if serr := c.syncSkillsToMachine(ctx, built, thread, TurnActingUser(thread, l.input.UserID)); serr != nil {
		c.failLaunch(*l, classifyLaunchFailure(true, ErrorCodeMachineError, serr), serr)
		return machineCLIPath{}, false
	}
	// Keep the machine's `ton` CLI identical to the server's bundle (the image bakes an old one).
	cliStart := time.Now()
	cliPath, cliErr := c.syncCLIToMachine(ctx, built, tgtCfg, c.nodeEpoch(tgtCfg.NodeID))
	res.addSpan("machine.cli_sync", cliStart, cliErr, map[string]any{"machineId": tgtCfg.MachineID})
	return cliPath, true
}

// resolveLaunchWorkspace determines the turn's effective working directory, ensures any missing
// project checkout or worktree, applies pending cloud changes, and loads project folders.
func (c *Coordinator) resolveLaunchWorkspace(
	ctx context.Context,
	l turnLaunch,
	thread *protocol.Thread,
	cloud *cloudLaunch,
	res *turnResources,
) (launchWorkspace, bool) {
	tgtCfg, execTarget, input := l.tgtCfg, l.execTarget, l.input
	var ws launchWorkspace

	*thread = c.dropMainCheckoutWorktree(ctx, *thread, execTarget)
	ws.effectiveCwd = strings.TrimSpace(thread.WorktreePath)
	if ws.effectiveCwd == "" {
		ws.effectiveCwd = strings.TrimSpace(thread.Cwd)
	}
	// A captain (and an integration thread speaking for one) runs in its bot home, not in its
	// project: the project is checked out beside it and the captain is told where (TON-140).
	if persona, ok := c.botProjectPersona(ctx, *thread); ok {
		var stop bool
		ws.botCheckout, stop = c.ensureBotProjectCheckout(ctx, l, persona, execTarget, tgtCfg, res)
		if stop {
			return launchWorkspace{}, false
		}
		ws.systemInstructions = ws.botCheckout.instructions
		if ws.effectiveCwd == "" {
			ws.effectiveCwd = strings.TrimSpace(thread.BotHome)
		}
	} else if cloud != nil {
		// Cloud: the injection steps checked the project out (and switched to the branch). A
		// cloud turn never runs in a device path (TON-209: a folder-only project's thread keeps
		// its Mac cwd, which doesn't exist in the sandbox): the sandbox checkout, else the
		// project checkout, else /workspace.
		if cloud.project != nil {
			ws.systemInstructions = cloud.project.Instructions
		}
		ws.effectiveCwd = cloud.cwd()
	} else if thread.ProjectID != "" {
		if proj, err := c.store.GetProject(ctx, thread.ProjectID); err == nil {
			ws.systemInstructions = proj.Instructions
			// A cloud project (TON-74: no target, no device path) is always checked out on the
			// thread's target; a project with a path and no target keeps the old "same" meaning.
			sameTarget := projectOnTarget(proj, thread.TargetID)
			// repoCwd is the project's main checkout on this target: its own cwd on its own
			// target; elsewhere a clone of its repository (ProjectCheckoutPath), when it has one.
			repoCwd := ""
			// TON-161: where this project is recorded on this target (a second machine of the
			// same person), "" when nothing is recorded or the target is the project's own.
			recorded := ""
			if !sameTarget {
				recorded = c.recordedProjectCheckout(ctx, tgtCfg, proj)
			}
			if sameTarget {
				repoCwd = strings.TrimSpace(proj.Cwd)
			} else if ws.effectiveCwd == strings.TrimSpace(proj.Cwd) && ws.effectiveCwd != recorded {
				// A project path from another target doesn't exist here.
				ws.effectiveCwd = ""
			}
			if !sameTarget && ws.effectiveCwd == "" && strings.TrimSpace(proj.RepoURL) == "" && recorded != "" {
				// A folder project has nothing to clone: run in its folder on this machine.
				ws.effectiveCwd = recorded
			}
			// Ensure the checkout when the turn would run in it or branch off it (a cwd already
			// pointing at it is verified too: a recreated machine has a fresh volume).
			needRepo := ws.effectiveCwd == "" || (thread.Branch != "" && thread.WorktreePath == "") ||
				(tgtCfg.MachineID != "" && ws.effectiveCwd == ProjectCheckoutPath(proj, true))
			// The thread shows cloning / preparing while this runs, then ready or one-line error.
			rep := c.newCheckoutReporter(*thread, proj, tgtCfg)
			if !sameTarget && needRepo && strings.TrimSpace(proj.RepoURL) != "" {
				coStart := time.Now()
				coPath, coErr := c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress)
				res.addSpan("project.checkout", coStart, coErr, map[string]any{"projectId": proj.ID, "path": coPath})
				if coErr != nil {
					if ctx.Err() != nil {
						rep.cancelled()
						c.failLaunch(l, "", nil)
						return launchWorkspace{}, false
					}
					auth := c.cloneAuth(ctx, thread.WorkspaceID, proj.RepoURL)
					line, fix := describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, coErr, auth, tgtCfg.MachineID != "")
					rep.fail(line, fix)
					c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(line))
					return launchWorkspace{}, false
				}
				repoCwd = coPath
			}
			if ws.effectiveCwd == "" {
				ws.effectiveCwd = repoCwd
			}
			// If a branch is pinned on the thread without a worktree yet, ensure it cleanly.
			if thread.Branch != "" && thread.WorktreePath == "" && repoCwd != "" {
				// PrepareThreadCheckout may be creating the same worktree: take its lock, then
				// reuse what it recorded.
				unlockWT := c.checkouts.locks.lock("wt\x00" + thread.ID)
				if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && strings.TrimSpace(latest.WorktreePath) != "" {
					thread.WorktreePath = latest.WorktreePath
				}
				if thread.WorktreePath != "" {
					ws.effectiveCwd = thread.WorktreePath
				} else {
					rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
				}
				if thread.WorktreePath != "" {
					// already prepared
				} else if wt, wtErr := execTarget.EnsureWorktree(ctx, repoCwd, thread.Branch); wtErr != nil {
					log.Printf("thread %s: worktree for %s in %s: %v", thread.ID, thread.Branch, repoCwd, wtErr)
				} else if wt != "" {
					thread.WorktreePath = wt
					ws.effectiveCwd = wt
					if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && latest.WorktreePath == "" {
						latest.WorktreePath = wt
						if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
							*thread = updated
						}
						c.broadcastThreadSnapshot(ctx, thread.ID)
					}
				}
				unlockWT()
			}
			if ctx.Err() == nil {
				rep.ready(ws.effectiveCwd)
			}
			c.maybeApplyPendingCloudChanges(ctx, *thread, TurnActingUser(*thread, input.UserID), tgtCfg, ws.effectiveCwd)
			ws.folders = c.projectFolders(ctx, execTarget, tgtCfg, proj, ws.effectiveCwd)
		}
	}
	if ws.effectiveCwd == "" {
		ws.effectiveCwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return launchWorkspace{}, false
	}
	return ws, true
}
