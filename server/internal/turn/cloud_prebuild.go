package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// --- end of turn: nothing may live only in a sandbox ---

// pushCloudBranch pushes the thread's branch at the end of a cloud turn (never the default
// branch). Best effort: a failure is logged and recorded as an event, never fails the turn.
func (c *Coordinator) pushCloudBranch(cl *cloudLaunch, thread protocol.Thread, cwd string) {
	if cl == nil || cl.exec == nil || strings.TrimSpace(cwd) == "" || cl.repoPath == "" {
		return // no checkout in the sandbox (a folder project, TON-209): nothing to push
	}
	if strings.TrimSpace(thread.ParentThreadID) != "" || cl.isSide {
		return // side threads are strictly read-only (TON-163 / TON-217): never push or capture
	}
	if cl.folderMode || cl.gitImported {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		_, _, err := c.CaptureCloudChanges(ctx, cl.started.NodeID, thread, cwd)
		if err != nil {
			log.Printf("cloud: thread %s: capture changes at end of turn: %s (request_id=%s)", thread.ID, errkind.Of(err), cl.started.Row.RequestID)
		}
		if svc, _ := c.cloudService(); svc != nil {
			svc.NotePush(ctx, cl.started.Row.ID, cl.started.Row.UseCount, "", nil, false, err)
		}
		return
	}
	branch := strings.TrimSpace(thread.Branch)
	def := firstNonEmptyStr(cl.repo.DefaultBranch, "main")
	if branch == "" || branch == def {
		return
	}
	// The thread's next turn waits for this (the sandbox is still held): keep it short.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := pushOnceMore(ctx, branchPush(cl.exec, cwd, thread.ID, branch, def).Push)
	if errors.Is(err, cloudsync.ErrWrongBranch) {
		err = fmt.Errorf("the checkout is not on %s", branch)
	}
	err = fullDisk(c.pushProblem(ctx, thread, res, err))
	if svc, _ := c.cloudService(); svc != nil {
		// Only a proof settles an earlier failure, so look only when there is one.
		complete := false
		if err == nil && svc.HasUnsavedWork(ctx, cl.started.Row.ID) {
			proof, perr := c.pushProof(ctx, cl.exec, cwd, thread, branch, def)
			complete = perr == nil && proof.Complete() && driveCopyOf(ctx, cl.exec, turnEndDriveDir(ctx, cl), nil) == (driveCopy{})
		}
		svc.NotePush(ctx, cl.started.Row.ID, cl.started.Row.UseCount, branch, res.Refused, complete, err)
	}
	if err != nil {
		log.Printf("cloud: thread %s: push at the end of the turn: %s (request_id=%s)", thread.ID, errkind.Of(err), cl.started.Row.RequestID)
	}
}

// pushProof looks for work that is only in the sandbox after a push that worked (cloudsync.BranchPush.Complete).
func (c *Coordinator) pushProof(ctx context.Context, tgt target.ExecutionTarget, cwd string, thread protocol.Thread, branch, def string) (cloudsync.Proof, error) {
	return c.proofOf(ctx, tgt, thread, branchPush(tgt, cwd, thread.ID, branch, def))
}

func (c *Coordinator) proofOf(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread, push cloudsync.BranchPush) (cloudsync.Proof, error) {
	root := sandboxWorkspaceRoot(ctx, tgt)
	if members, own := sandbox.OwnWorkOnly(ctx); own {
		others, err := c.otherCheckouts(ctx, thread, members)
		if err != nil {
			return cloudsync.Proof{}, err
		}
		return push.CompleteOwn(ctx, root, others)
	}
	return push.Complete(ctx, root)
}

// otherCheckouts is where the other threads of a shared sandbox work. One that left keeps its folder, also when it runs
// somewhere else now, and so does a deleted one: its commits must not count as unsaved work of thread. Without a folder and a branch of its own nothing is known to be its: then it counts as thread's.
func (c *Coordinator) otherCheckouts(ctx context.Context, thread protocol.Thread, members []db.CloudMember) ([]cloudsync.Checkout, error) {
	var out []cloudsync.Checkout
	for _, m := range members {
		if m.ThreadID == thread.ID {
			continue
		}
		if m.DeletedAt != nil {
			out = append(out, cloudsync.Checkout{Dir: strings.TrimSpace(m.Folder), Branch: strings.TrimSpace(m.Branch)})
			continue
		}
		th, err := c.store.GetThread(ctx, m.ThreadID)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, cloudsync.Checkout{Dir: firstNonEmptyStr(strings.TrimSpace(m.Folder), strings.TrimSpace(th.WorktreePath)), Branch: strings.TrimSpace(th.Branch)})
	}
	return out, nil
}

// branchPush is ton618's own push of a thread's branch from its sandbox checkout.
func branchPush(tgt target.ExecutionTarget, cwd, threadID, branch, def string) cloudsync.BranchPush {
	return cloudsync.BranchPush{Branch: branch, Default: def, Run: func(ctx context.Context, script string, stdin []byte) (cloudsync.ShellOutput, error) {
		res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Cwd: cwd, Stdin: stdin,
			Env: map[string]string{"GIT_TERMINAL_PROMPT": "0", "TON618_THREAD_ID": threadID}, Timeout: 80 * time.Second})
		if err != nil {
			return cloudsync.ShellOutput{}, err
		}
		return cloudsync.ShellOutput{Stdout: res.Stdout, Stderr: res.Stderr, ExitCode: res.ExitCode}, nil
	}}
}

// cloudWorkSaver commits uncommitted work as WIP on the thread's own branch and pushes it before
// a policy kill (sandbox.WorkSaver). It never touches the default branch or another branch.
type cloudWorkSaver struct{ c *Coordinator }

func (w cloudWorkSaver) SaveWork(ctx context.Context, st *sandbox.Started, threadID string) (sandbox.SavedWork, error) {
	c := w.c
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return sandbox.SavedWork{}, err
	}
	rt, ok := c.resolveNode(st.NodeID)
	if !ok {
		return sandbox.SavedWork{Branch: strings.TrimSpace(thread.Branch)}, fmt.Errorf("the sandbox's agent is not connected")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{ID: db.CloudTargetID(thread.WorkspaceID), NodeID: st.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return sandbox.SavedWork{Branch: strings.TrimSpace(thread.Branch)}, err
	}
	if strings.TrimSpace(thread.ParentThreadID) != "" {
		// Side threads push nothing (TON-217). What is only here is named all the same.
		return driveCopyBy(ctx, tgt, func(string) error { return nil }).also(sandbox.SavedWork{}, sandbox.ErrProtectedBranch)
	}
	// Always flush /workspace/.drive -> Captain Drive first so artifacts survive reclaim even
	// when the sandbox uses local folder sync, has no git repo, or sits on the default branch (TON-222).
	// What it didn't copy counts like any other work that is only here (TON-362).
	copied := c.saveCloudDriveBeforeKill(ctx, tgt, thread)
	saved, err := w.saveCheckout(ctx, st, thread, tgt)
	return copied.also(saved, fullDisk(err))
}

// saveCheckout is SaveWork for everything but the files for Drive.
func (w cloudWorkSaver) saveCheckout(ctx context.Context, st *sandbox.Started, thread protocol.Thread, tgt target.ExecutionTarget) (sandbox.SavedWork, error) {
	c := w.c
	cwd := strings.TrimSpace(sandbox.CheckoutHint(ctx))
	if cwd == "" {
		cwd = strings.TrimSpace(thread.WorktreePath)
	}
	if cwd == "" {
		cwd = strings.TrimSpace(thread.Cwd)
	}
	if cwd != "" {
		if handled, notCopied, cerr := c.CaptureCloudChanges(ctx, st.NodeID, thread, cwd); handled {
			doubt := "it was copied to the server, and nothing checks such a copy yet"
			if notCopied != "" {
				doubt += ". Not copied: " + notCopied
			}
			return sandbox.SavedWork{Doubt: doubt}, cerr
		}
	}
	if empty, err := c.startsWithoutCode(ctx, thread.ID); err != nil {
		return sandbox.SavedWork{}, err
	} else if empty {
		return sandbox.SavedWork{}, errNoRepository
	}
	branch := strings.TrimSpace(thread.Branch)
	def, noRepository := "main", thread.ProjectID == "" && branch == ""
	if thread.ProjectID != "" {
		p, err := c.store.GetProject(ctx, thread.ProjectID)
		if err != nil && !errors.Is(err, db.ErrNotFound) { // a guess could push to the default branch
			return sandbox.SavedWork{Branch: branch}, fmt.Errorf("can't look up the project's default branch: %w", err)
		}
		def, noRepository = firstNonEmptyStr(p.DefaultBranch, def), err == nil && strings.TrimSpace(p.RepoURL) == ""
	}
	if noRepository {
		return sandbox.SavedWork{}, errNoRepository
	}
	if branch == "" || branch == def {
		return sandbox.SavedWork{Branch: branch}, sandbox.ErrProtectedBranch
	}
	if cwd == "" {
		return sandbox.SavedWork{Branch: branch}, sandbox.ErrNothingToPushTo
	}
	if sandbox.OnSharedDisk(ctx) {
		return w.saveSharedCheckout(ctx, st, thread, tgt, cwd)
	}
	push := branchPush(tgt, cwd, thread.ID, branch, def)
	push.AuthorName, push.AuthorEmail = c.savedWorkAuthor(ctx, thread)
	res, err := pushOnceMore(ctx, func(ctx context.Context) (cloudsync.PushResult, error) {
		return push.SaveAndPush(ctx, "WIP: saved before the cloud sandbox ended\n\n"+CommitCoAuthorTrailer)
	})
	if errors.Is(err, cloudsync.ErrWrongBranch) {
		err = sandbox.ErrProtectedBranch
	}
	saved := sandbox.SavedWork{Branch: branch, Commit: res.Commit, NotSaved: append(res.LeftOut, res.Refused...)}
	if err = c.pushProblem(ctx, thread, res, err); err != nil {
		return saved, err
	}
	proof, err := c.pushProof(ctx, tgt, cwd, thread, branch, def)
	if err != nil {
		return saved, fmt.Errorf("can't check that everything is saved: %w", err)
	}
	saved.NotSaved = slices.Compact(slices.Sorted(slices.Values(append(saved.NotSaved, proof.Left...))))
	if saved.Complete, saved.Doubt = proof.Doubt == "", proof.Doubt; proof.Pull > 0 {
		saved.Pulls = []int{proof.Pull}
	}
	return saved, nil
}

// --- prebuilds (sandbox.SetupRunner) ---

type cloudSetupRunner struct{ c *Coordinator }

// RunSetup clones the project's repository at the branch in a prebuild sandbox and runs the
// environment's initialize script there.
func (r cloudSetupRunner) RunSetup(ctx context.Context, st *sandbox.Started, job sandbox.SetupJob, logf func(string)) (sandbox.SetupResult, error) {
	c := r.c
	proj, err := c.store.GetProject(ctx, job.ProjectID)
	if err != nil {
		return sandbox.SetupResult{}, fmt.Errorf("project: %w", err)
	}
	// Another project can still own this row after the requesting project changed repos.
	if job.Repo != "" && protocol.NormalizeRepoRemote(proj.RepoURL) != job.Repo {
		return sandbox.SetupResult{}, errors.New("the project's repository changed")
	}
	rt, ok := c.resolveNode(st.NodeID)
	if !ok {
		return sandbox.SetupResult{}, errors.New("the prebuild sandbox's agent is not connected")
	}
	tgtCfg := protocol.ExecutionTarget{ID: db.CloudTargetID(job.WorkspaceID), WorkspaceID: job.WorkspaceID, NodeID: st.NodeID, Kind: protocol.TargetKindCloud}
	execCfg := tgtCfg
	execCfg.Kind = protocol.TargetKindLocal
	tgt, err := rt.Target(execCfg)
	if err != nil {
		return sandbox.SetupResult{}, err
	}
	logf("cloning " + protocol.RepoDisplayName(proj))
	// The build log says when the clone or fetch needed its retry.
	co, err := c.ensureProjectCheckoutResult(ctx, tgt, tgtCfg, proj, job.WorkspaceID, func(_, step string, _ *int) {
		if strings.Contains(step, "retrying") {
			logf(step)
		}
	}, true)
	path := co.path
	if err != nil {
		// The same one-line reason a thread's clone gives ("repository not found", "no access").
		line, _ := describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, err, true)
		logf(err.Error())
		job.Report(protocol.SnapshotStepClone, protocol.CheckoutStepError, withRetryNote(line, co.retried))
		return sandbox.SetupResult{}, fmt.Errorf("clone: %s", line)
	}
	branch := job.Branch
	if job.Branch != "" {
		res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: []string{"checkout", "-q", "-B", job.Branch, "origin/" + job.Branch}, Cwd: path, Timeout: time.Minute})
		if err != nil || res.ExitCode != 0 {
			logf("branch " + job.Branch + " is not on origin; using the default branch")
			branch = "default branch"
		}
	}
	head, _ := tgt.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: []string{"rev-parse", "HEAD"}, Cwd: path, Timeout: 20 * time.Second})
	out := sandbox.SetupResult{}
	if head != nil {
		out.SourceCommit = strings.TrimSpace(head.Stdout)
	}
	cloneDetail := branch
	if cm := shortCommit(out.SourceCommit); cm != "" {
		cloneDetail = strings.TrimSpace(branch + " @ " + cm)
	}
	job.Report(protocol.SnapshotStepClone, protocol.CheckoutStepCompleted, withRetryNote(cloneDetail, co.retried))
	if repoEnv := c.projectEnvRepo(ctx, &proj, proj.RepoURL); repoEnv != nil && strings.TrimSpace(repoEnv.Scripts.Initialize) != "" {
		logf("running setup")
		job.Report(protocol.SnapshotStepInit, protocol.CheckoutStepRunning, scriptHead(repoEnv.Scripts.Initialize))
		res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: repoEnv.Scripts.Initialize, Shell: true, Cwd: path, Timeout: 30 * time.Minute})
		if res != nil {
			for _, line := range strings.Split(strings.TrimSpace(res.Stdout+"\n"+res.Stderr), "\n") {
				if strings.TrimSpace(line) != "" {
					logf(line)
				}
			}
		}
		if err != nil {
			return sandbox.SetupResult{}, err
		}
		if res.ExitCode != 0 {
			return sandbox.SetupResult{}, fmt.Errorf("setup exited %d", res.ExitCode)
		}
		job.Report(protocol.SnapshotStepInit, protocol.CheckoutStepCompleted, "")
	} else {
		job.Report(protocol.SnapshotStepInit, protocol.CheckoutStepSkipped, "skipped: no initialize script")
	}
	if _, fn := c.cloudService(); fn != nil {
		if info := fn(ctx, proj); info.InputsHash != nil {
			out.InputsHash = info.InputsHash(ctx, job.Branch)
		}
	}
	return out, nil
}

// CloudScrubScript removes injected secrets, sign-ins and session state from a prebuild sandbox
// and fails (exit 1) when any credential file is still there. Prebuilds never carry a
// subscription sign-in (no turn runs there), but the check covers every place a harness keeps
// one (TON-209): the Codex sign-ins ton618 places, Claude's and Codex's own credential files,
// opencode's auth store.
const CloudScrubScript = `set -u
creds="$HOME/.ton618/env $HOME/.ton618/env.tmp $HOME/.git-credentials $HOME/.claude/.credentials.json $HOME/.codex/auth.json $HOME/.local/share/opencode/auth.json $HOME/.config/opencode/auth.json"
for f in $creds; do rm -f "$f" 2>/dev/null; done
rm -rf "$HOME/.ton618/codex-subscriptions" "$HOME/.ton618/sessions" "$HOME/.claude/projects" "$HOME/.codex/sessions" /workspace/.ton618/claude/projects 2>/dev/null
find /workspace -maxdepth 3 -name .git -type d 2>/dev/null | while read -r g; do git --git-dir="$g" config --unset-all http.extraheader 2>/dev/null || true; done
left=""
for f in $creds; do [ -e "$f" ] && left="$left $f"; done
[ -e "$HOME/.ton618/codex-subscriptions" ] && left="$left $HOME/.ton618/codex-subscriptions"
if [ -n "$left" ]; then echo "still present:$left" >&2; exit 1; fi
echo scrubbed`

// ProjectSize is the project's own cloud size ("" = none): prebuilds run at the size its
// sandboxes start with (sandbox.BuildSizer).
func (r cloudSetupRunner) ProjectSize(ctx context.Context, projectID string) string {
	proj, err := r.c.store.GetProject(ctx, projectID)
	if err != nil {
		return ""
	}
	return r.c.projectCloudSize(ctx, proj)
}

// Scrub removes injected secrets and session state from a prebuild sandbox and verifies they
// are gone; the snapshot is never taken when it fails.
func (r cloudSetupRunner) Scrub(ctx context.Context, st *sandbox.Started, logf func(string)) error {
	rt, ok := r.c.resolveNode(st.NodeID)
	if !ok {
		return errors.New("the prebuild sandbox's agent is not connected")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{NodeID: st.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return err
	}
	script := CloudScrubScript
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: time.Minute})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return errors.New(execFailure(res))
	}
	logf("secrets scrubbed and verified")
	return nil
}
