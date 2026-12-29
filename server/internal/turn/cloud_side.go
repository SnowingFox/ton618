package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// cloudSandboxOwner resolves which thread owns the cloud sandbox for thread (TON-217):
// for an ordinary thread it is thread itself (isSide=false); for a side thread it is the verified
// parent/root thread in the same workspace (isSide=true). Missing, deleted, cross-workspace, or
// nested parents fail closed so a side thread can never silently create a side-owned sandbox.
func (c *Coordinator) cloudSandboxOwner(ctx context.Context, thread protocol.Thread) (protocol.Thread, bool, error) {
	pid := strings.TrimSpace(thread.ParentThreadID)
	if pid == "" {
		return thread, false, nil
	}
	if pid == thread.ID {
		return protocol.Thread{}, true, fmt.Errorf("%w: side thread references itself", ErrParentThreadUnavailable)
	}
	parent, err := c.store.GetThread(ctx, pid)
	if err != nil {
		return protocol.Thread{}, true, fmt.Errorf("%w: %v", ErrParentThreadUnavailable, err)
	}
	if parent.WorkspaceID != thread.WorkspaceID {
		return protocol.Thread{}, true, fmt.Errorf("%w: parent thread belongs to another workspace", ErrParentThreadUnavailable)
	}
	if strings.TrimSpace(parent.ParentThreadID) != "" {
		return protocol.Thread{}, true, fmt.Errorf("%w: nested side threads are not supported", ErrParentThreadUnavailable)
	}
	return parent, true, nil
}

func shortThreadID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func cloudDirExists(ctx context.Context, tgt target.ExecutionTarget, dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" || tgt == nil {
		return false
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "[ -d " + target.ShellQuote(dir) + " ]",
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	return err == nil && res != nil && res.ExitCode == 0
}

func cloudGitCheckoutExists(ctx context.Context, tgt target.ExecutionTarget, dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" || tgt == nil {
		return false
	}
	q := target.ShellQuote(dir)
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "[ -d " + q + " ] && [ -e " + q + "/.git ]",
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	return err == nil && res != nil && res.ExitCode == 0
}

// cloudSideCanAttach reports whether an already-running parent sandbox has its workspace ready
// for direct side-thread attachment without running git injection. When the project has a git
// remote, the parent must already have a live worktree or checkout directory in the sandbox;
// otherwise the side turn falls back to injection so it never runs in an empty /workspace.
func cloudGitBranchMatches(ctx context.Context, tgt target.ExecutionTarget, dir, wantBranch string) bool {
	dir = strings.TrimSpace(dir)
	wantBranch = strings.TrimSpace(wantBranch)
	if dir == "" || wantBranch == "" || tgt == nil {
		return false
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "git",
		Args:    []string{"rev-parse", "--abbrev-ref", "HEAD"},
		Cwd:     dir,
		Timeout: 10 * time.Second,
	})
	return err == nil && res != nil && res.ExitCode == 0 && strings.TrimSpace(res.Stdout) == wantBranch
}

func (c *Coordinator) cloudSideCanAttach(ctx context.Context, cl *cloudLaunch, owner protocol.Thread) bool {
	if cl == nil || !cl.reused {
		return false
	}
	if _, _, isFolder, onDisk, err := c.cloudOwnerFolderMode(ctx, cl, owner); isFolder || err != nil {
		return onDisk // on an error injection asks again, and stops the turn when it can't tell either
	}
	if cl.project == nil || strings.TrimSpace(cl.project.RepoURL) == "" {
		return true
	}
	if wp := strings.TrimSpace(owner.WorktreePath); wp != "" {
		// When the parent uses a linked worktree, require that worktree's git checkout to exist
		// rather than falling back to owner.Cwd (which sits on the default branch).
		return cloudGitCheckoutExists(ctx, cl.exec, wp)
	}
	cw := strings.TrimSpace(owner.Cwd)
	if cw == "" || !cloudGitCheckoutExists(ctx, cl.exec, cw) {
		return false
	}
	if worksInCheckout(ctx, cl.exec, cw, owner.ID) {
		return true
	}
	if br := strings.TrimSpace(owner.Branch); br != "" {
		// Main checkout (WorktreePath == "") is valid to attach when its HEAD already sits on owner.Branch.
		return cloudGitBranchMatches(ctx, cl.exec, cw, br)
	}
	return true
}

// attachCloudSide attaches a side thread directly to its parent's already-running cloud sandbox
// (TON-217): resolves the parent's live cwd without re-running git fetch/checkout/env/setup/startup
// and without mutating the parent's Cwd, WorktreePath, git identity, or session. If the parent is
// shared (or the acting user differs from its creator), any stale personal skills on disk are
// reconciled out so a newly shared sandbox cannot leak the creator's personal skills (TON-289).
func (c *Coordinator) attachCloudSide(ctx context.Context, cl *cloudLaunch, thread, owner protocol.Thread, actingUser string, res *turnResources) error {
	folderDir, folderBrief, isFolder, onDisk, err := c.cloudOwnerFolderMode(ctx, cl, owner)
	if err != nil {
		return err
	}
	if isFolder && onDisk {
		cl.codeNote = ""
		cl.folderMode = true
		cl.folderBrief = folderBrief
		cl.repoPath = folderDir
	} else {
		if note := c.cloudNoCodeReason(ctx, cl.project, &owner); note.skip != "" {
			cl.codeNote = firstNonEmptyStr(folderBrief, note.brief)
		}
		hasRepo := cl.project != nil && strings.TrimSpace(cl.project.RepoURL) != ""
		checkDir := cloudDirExists
		if hasRepo {
			checkDir = cloudGitCheckoutExists
		}
		if wp := strings.TrimSpace(owner.WorktreePath); wp != "" && checkDir(ctx, cl.exec, wp) {
			cl.worktree = wp
			if cw := strings.TrimSpace(owner.Cwd); cw != "" && checkDir(ctx, cl.exec, cw) {
				cl.repoPath = cw
			}
		} else if cw := strings.TrimSpace(owner.Cwd); cw != "" && checkDir(ctx, cl.exec, cw) {
			cl.root = cw
		} else {
			cl.root = sandboxWorkspaceRoot(ctx, cl.exec)
		}
	}
	cl.rep.cloudStep(protocol.CheckoutStepHarnessConfig, "Configure harness", protocol.CheckoutStepRunning, "", "", "Configuring the harness")
	t0 := time.Now()
	detail := "read-only"
	if svc, _ := c.cloudService(); svc != nil {
		hres, herr := svc.EnsureHarness(ctx, cl.started, string(thread.Harness))
		res.addSpan("cloud.harness_install", t0, herr, map[string]any{"harness": string(thread.Harness), "installed": hres.Installed})
		if herr != nil {
			line := harnessMissingLine(thread.Harness)
			cl.rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepError, harnessMissingDetail(herr), "", "")
			return &cloudHarnessError{line: line, err: herr}
		}
		if hres.Installed {
			detail = hres.Binary + " installed · " + detail
		} else if hres.Binary != "" {
			detail = hres.Binary + " · " + detail
		}
	}
	if c.personalSkillsUserForThread(ctx, owner, actingUser) == "" {
		if serr := c.syncSkillsToMachine(ctx, cl.exec, owner, actingUser); serr != nil {
			cl.rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepError, "couldn't sync skills", "", "")
			return serr
		}
	}
	cl.rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepCompleted, detail, "", "")
	return nil
}

// cloudNodeAllowed enforces sandbox node tenancy: a "sandbox-<id>" node runs only turns of the
// main thread its live sandbox serves and that main thread's read-only side threads in the same
// workspace (TON-217). Unrelated threads are rejected.
func (c *Coordinator) cloudNodeAllowed(ctx context.Context, thread protocol.Thread, nodeID string) error {
	sbID := sandbox.SandboxIDFromNode(nodeID)
	if sbID == "" {
		return nil
	}
	svc, _ := c.cloudService()
	if svc == nil {
		return fmt.Errorf("%w: cloud is off", ErrNodeNotAllowed)
	}
	row, err := svc.SandboxRow(ctx, sbID)
	if err != nil {
		return fmt.Errorf("%w: unknown sandbox %s", ErrNodeNotAllowed, sbID)
	}
	if row.WorkspaceID != thread.WorkspaceID {
		return fmt.Errorf("%w: sandbox %s belongs to another workspace", ErrNodeNotAllowed, sbID)
	}
	if row.Kind != string(protocol.CloudSandboxKindThread) {
		return fmt.Errorf("%w: sandbox %s does not serve thread turns", ErrNodeNotAllowed, sbID)
	}
	owner, _, oerr := c.cloudSandboxOwner(ctx, thread)
	if oerr != nil {
		return fmt.Errorf("%w: %v", ErrNodeNotAllowed, oerr)
	}
	if works, err := svc.WorksIn(ctx, sbID, owner.ID); err != nil || !works {
		return fmt.Errorf("%w: sandbox %s serves another thread", ErrNodeNotAllowed, sbID)
	}
	return nil
}
