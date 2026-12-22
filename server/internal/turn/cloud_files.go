package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A sandbox opened for a shell or a desktop gets the thread's files through the injection steps of
// a turn start (TON-362). Both hold the thread's setup lock, and the sandbox's files_state says
// who did it, so a turn and a shell that race restore once.

type cloudFilesRestorer struct{ c *Coordinator }

func (r cloudFilesRestorer) RestoreFiles(ctx context.Context, st *sandbox.Started, actorUserID string) error {
	err := r.c.restoreCloudFiles(ctx, st, actorUserID)
	if err != nil {
		return errors.New(sanitizeSetupDetail(cleanCloudInjectError(err)))
	}
	return nil
}

func (c *Coordinator) restoreCloudFiles(ctx context.Context, st *sandbox.Started, actorUserID string) error {
	svc, repoInfoFn := c.cloudService()
	if svc == nil {
		return errors.New("Cloud is not enabled on this server")
	}
	unlock, err := c.lockCloudSetup(ctx, st.Row.ThreadID)
	if err != nil {
		return err
	}
	defer unlock()
	row, err := svc.SandboxRow(ctx, st.Row.ID)
	if err != nil {
		return err
	}
	if row.State != protocol.CloudSandboxRunning {
		return fmt.Errorf("the sandbox is %s", row.State)
	}
	if row.FilesState == protocol.CloudFilesReady {
		return nil // a turn set it up while this waited
	}
	owner, err := c.store.GetThread(ctx, row.ThreadID)
	if err != nil {
		return err
	}
	started := *st
	started.Row = row
	// Keep the sandbox up while files travel: a big folder takes longer than the idle timeout.
	release, err := svc.HoldChecked(ctx, &started, "restore", "")
	if err != nil {
		return err
	}
	defer release(context.WithoutCancel(ctx))

	tgtCfg, err := c.store.GetTarget(ctx, owner.TargetID)
	if err != nil {
		return err
	}
	if !isCloudTarget(tgtCfg) {
		return errors.New("the thread no longer runs in the cloud")
	}
	rt, err := c.resolveThreadNode(ctx, owner, started.NodeID)
	if err != nil {
		return errors.New("the sandbox's agent is not connected")
	}
	tgtCfg.NodeID = started.NodeID
	execCfg := tgtCfg
	execCfg.Kind = protocol.TargetKindLocal
	exec, err := rt.Target(execCfg)
	if err != nil {
		return err
	}
	cl := &cloudLaunch{started: &started, reused: started.Reused, owner: owner, branch: strings.TrimSpace(owner.Branch), tgtCfg: tgtCfg, exec: exec}
	project := protocol.Project{Name: "Cloud"}
	if owner.ProjectID != "" {
		p, err := c.store.GetProject(ctx, owner.ProjectID)
		if err != nil {
			return fmt.Errorf("couldn't look up the project: %w", err)
		}
		cl.project, project = &p, p
		if repoInfoFn != nil {
			cl.repo = repoInfoFn(ctx, p)
		}
		cl.repo.DefaultBranch = firstNonEmptyStr(cl.repo.DefaultBranch, strings.TrimSpace(p.DefaultBranch))
		if row.FilesState == protocol.CloudFilesFailed {
			c.forgetCheckoutFailure(tgtCfg, p) // somebody pressed Retry
		}
	}
	// The thread's Setup block belongs to its turns; this restore shows on the sandbox instead.
	cl.rep = c.newCheckoutReporter(owner, project, tgtCfg)
	cl.rep.quiet = true
	in := &cloudInjector{c: c, cl: cl, thread: &owner, owner: &owner, res: &turnResources{}, restoreOnly: true, freshCheckout: true,
		l: turnLaunch{turnRecord: protocol.TurnRecord{UserID: actorUserID}, input: StartTurnInput{UserID: actorUserID}}}
	return svc.Inject(ctx, in, &sandbox.InjectContext{Started: &started, ThreadID: owner.ID, Snapshot: started.Snapshot})
}

// cloudFilesReady reports whether the launch's sandbox already has the thread's files. The caller
// holds the setup lock.
func (c *Coordinator) cloudFilesReady(ctx context.Context, cl *cloudLaunch) bool {
	svc, _ := c.cloudService()
	if svc == nil {
		return false
	}
	row, err := svc.SandboxRow(ctx, cl.started.Row.ID)
	return err == nil && row.FilesState == protocol.CloudFilesReady
}

// setFiles records how the sandbox's files stand during injection.
func (in *cloudInjector) setFiles(ctx context.Context, state, detail string) {
	if svc, _ := in.c.cloudService(); svc != nil && in.cl.started != nil {
		checkout := ""
		if state == protocol.CloudFilesReady {
			checkout = firstNonEmptyStr(in.worktree, in.repoPath)
		}
		svc.SetFiles(ctx, in.cl.started.Row.ID, state, checkout, detail)
	}
}

// Inject runs one step and keeps the sandbox's files state in line with it.
func (in *cloudInjector) Inject(ctx context.Context, step sandbox.InjectStep, ic *sandbox.InjectContext) error {
	switch step {
	case sandbox.StepGitFetch:
		in.setFiles(ctx, protocol.CloudFilesRestoring, "")
	case sandbox.StepHarnessConfig:
		// The project, the saved files and the variables are in place: people may open it now.
		root := firstNonEmptyStr(strings.TrimSpace(in.repoPath), strings.TrimSpace(in.root), protocol.MachineWorkspaceRoot)
		in.c.persistCloudPaths(ctx, in.ownerThread(), root, in.worktree)
		in.setFiles(ctx, protocol.CloudFilesReady, strings.Join(in.missing, "; "))
		if in.restoreOnly {
			// The turn configures its own harness; a shell needs the commit identity.
			if _, err := refreshMachineGitIdentity(ctx, in.cl.exec, *in.ownerThread()); err != nil {
				log.Printf("cloud: sandbox %s: git identity: %v", in.cl.started.Row.ID, err)
			}
			return nil
		}
	}
	err := in.runStep(ctx, step, ic)
	if err != nil && ctx.Err() == nil {
		switch step {
		case sandbox.StepGitFetch, sandbox.StepGitCheckout, sandbox.StepLocalChanges, sandbox.StepRestoreFiles:
			in.setFiles(ctx, protocol.CloudFilesFailed, sanitizeSetupDetail(cleanCloudInjectError(err)))
		}
	}
	return err
}

// persistCloudPaths keeps the sandbox's paths on its thread, so nothing (git status, files, the next
// turn) reads a device path for a cloud thread: Cwd is the checkout root (or the empty workspace), a
// linked worktree stays in WorktreePath only.
func (c *Coordinator) persistCloudPaths(ctx context.Context, thread *protocol.Thread, root, worktree string) {
	if c.store == nil || strings.TrimSpace(thread.Cwd) == root && (worktree != "" || strings.TrimSpace(thread.WorktreePath) == "") {
		return
	}
	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil {
		return
	}
	latest.Cwd = root
	if worktree == "" {
		latest.WorktreePath = ""
	}
	if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
		*thread = updated
	}
}
