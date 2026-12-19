package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Continue in cloud (TON-203, docs/cloud/CONTRACT.md). A thread whose target is the workspace's
// cloud target (kind "cloud") runs in a cloud sandbox: the turn gate below resumes the thread's
// live sandbox or starts one (from the repo's snapshot when there is one), waits for the agent
// inside (node "sandbox-<id>"), runs the ordered injection steps, and holds the sandbox for the
// turn. The sandbox is stateless: everything it needs is injected on every start, and nothing
// lives only there (the branch is pushed at the end of each turn; a WIP commit is pushed before
// a policy kill).

// CloudRepoInfoFunc describes a project's primary repository for snapshot decisions (the API
// layer knows environments and lockfiles).
type CloudRepoInfoFunc func(ctx context.Context, proj protocol.Project) sandbox.RepoInfo

// CloudSandboxStore is the slice of *db.DB the cloud gate uses besides Store.
type CloudSandboxStore interface {
	SetTurnSandboxRequestID(ctx context.Context, turnID, requestID string) error
}

// DriveSyncer syncs a captain's Drive with `/workspace/.drive` inside a cloud sandbox (TON-222).
// Implemented by *drive.Service.
type DriveSyncer interface {
	SyncSandboxPull(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID string) (int, error)
	SyncSandboxPush(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (int, error)
	SyncSandboxBidirectional(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (int, int, error)
}

// SetDriveSyncer wires Captain Drive bidirectional sandbox sync (nil disables Drive sync).
func (c *Coordinator) SetDriveSyncer(d DriveSyncer) {
	c.cfgMu.Lock()
	c.driveSync = d
	c.cfgMu.Unlock()
}

func (c *Coordinator) driveSyncer() DriveSyncer {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.driveSync
}

// driveCaptainIDForThread returns the captain whose Drive this thread belongs to, or "" for standalone threads.
func driveCaptainIDForThread(t protocol.Thread) string {
	switch {
	case t.IsCaptain:
		return t.ID
	case strings.TrimSpace(t.IntegrationBotID) != "":
		return strings.TrimSpace(t.IntegrationBotID)
	case strings.TrimSpace(t.CaptainID) != "":
		return strings.TrimSpace(t.CaptainID)
	default:
		return ""
	}
}

func driveAuthorLabel(t protocol.Thread) string {
	if code := strings.TrimSpace(t.Code); code != "" {
		return code
	}
	if title := strings.TrimSpace(t.Title); title != "" {
		return title
	}
	return t.ID
}

func sandboxDriveDir(cl *cloudLaunch) string {
	base := protocol.MachineWorkspaceRoot
	if cl != nil && strings.TrimSpace(cl.root) != "" {
		base = strings.TrimSpace(cl.root)
	}
	return path.Join(base, drive.SandboxDriveDirName)
}

// CloudPushNote is the agent wording for cloud threads (the sandbox is disposable).
const CloudPushNote = "## Cloud sandbox\nThis thread runs in a disposable cloud sandbox: it is deleted when it goes idle, and the next message starts a fresh one from the repository. Commit and push your work to this thread's branch before you finish a turn; anything not pushed can be lost. For renders, screenshots, and reports that should survive sandbox reclaim, upload them with `ton drive put` (or save them in `/workspace/.drive`, which syncs automatically with Captain Drive at turn end and before reclaim) and embed their `/api/drive/...` links."

// CloudSideThreadNote is the agent wording for read-only side threads sharing their parent's cloud sandbox (TON-217).
const CloudSideThreadNote = "## Shared cloud sandbox\nThis side thread shares its parent thread's cloud sandbox in read-only mode. You can inspect the same workspace, files, and /tmp, but must not modify files, commit, or push."

// cloudSetupLock serializes cold-start/attach setup per owner thread ID in Coordinator while
// honouring caller cancellation so main + side starting at the same moment never race on sandbox
// creation or initial checkout.
type cloudSetupLock struct {
	ch   chan struct{}
	refs int
}

func (c *Coordinator) lockCloudSetup(ctx context.Context, ownerThreadID string) (func(), error) {
	if ownerThreadID == "" {
		return func() {}, nil
	}
	c.cloudSetupMu.Lock()
	if c.cloudSetupLocks == nil {
		c.cloudSetupLocks = map[string]*cloudSetupLock{}
	}
	l := c.cloudSetupLocks[ownerThreadID]
	if l == nil {
		l = &cloudSetupLock{ch: make(chan struct{}, 1)}
		c.cloudSetupLocks[ownerThreadID] = l
	}
	l.refs++
	c.cloudSetupMu.Unlock()

	select {
	case l.ch <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() {
				<-l.ch
				c.cloudSetupMu.Lock()
				l.refs--
				if l.refs == 0 && c.cloudSetupLocks[ownerThreadID] == l {
					delete(c.cloudSetupLocks, ownerThreadID)
				}
				c.cloudSetupMu.Unlock()
			})
		}, nil
	case <-ctx.Done():
		c.cloudSetupMu.Lock()
		l.refs--
		if l.refs == 0 && c.cloudSetupLocks[ownerThreadID] == l {
			delete(c.cloudSetupLocks, ownerThreadID)
		}
		c.cloudSetupMu.Unlock()
		return nil, ctx.Err()
	}
}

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

// SetCloud wires the cloud sandbox service (nil = Cloud off) and the project repo describer.
func (c *Coordinator) SetCloud(svc *sandbox.Service, repoInfo CloudRepoInfoFunc) {
	c.cfgMu.Lock()
	c.cloud = svc
	c.cloudRepoInfo = repoInfo
	c.cfgMu.Unlock()
	if svc != nil {
		svc.SetWorkSaver(cloudWorkSaver{c: c})
		svc.SetSetupRunner(cloudSetupRunner{c: c})
	}
}

func (c *Coordinator) cloudService() (*sandbox.Service, CloudRepoInfoFunc) {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.cloud, c.cloudRepoInfo
}

// isCloudTarget reports whether a target is the workspace cloud target.
func isCloudTarget(t protocol.ExecutionTarget) bool { return t.Kind == protocol.TargetKindCloud }

// remoteTarget reports whether turns on t run on a managed remote computer (a cloud machine or
// a cloud sandbox): no provider keys there, the server reached over its public URL, checkouts
// under /workspace.
func remoteTarget(t protocol.ExecutionTarget) bool { return t.MachineID != "" || isCloudTarget(t) }

// cloudLaunch is what the gate returns to launchTurn.
type cloudLaunch struct {
	started *sandbox.Started
	// reused: the sandbox was already running (an earlier turn set it up).
	reused  bool
	isSide  bool            // true when a side thread shares its parent's sandbox (TON-217)
	owner   protocol.Thread // sandbox owner (main/root thread)
	branch  string          // the owner thread's branch
	release func(context.Context)
	tgtCfg  protocol.ExecutionTarget // the cloud target re-pointed at the sandbox's node
	exec    target.ExecutionTarget
	rep     *checkoutReporter
	project *protocol.Project
	repo    sandbox.RepoInfo
	// After injection: the project checkout (/workspace/<name>), the thread's worktree, and
	// why there is no code when there is none (TON-209; the agent brief says it).
	repoPath string
	worktree string
	codeNote string
	// TON-213: non-git folder copy or carried local git overlay.
	folderMode  bool
	gitImported bool
	gitBaseSHA  string
	folderBrief string
	// root is the sandbox's empty workspace when there is no checkout (/workspace; $HOME on a
	// provider without one, like the local fake).
	root string
}

// cwd is where a cloud turn runs: the thread's worktree in the sandbox, else the project
// checkout, else the sandbox's workspace. Never a device path (TON-209).
func (cl *cloudLaunch) cwd() string {
	if cl == nil {
		return protocol.MachineWorkspaceRoot
	}
	return firstNonEmptyStr(strings.TrimSpace(cl.worktree), strings.TrimSpace(cl.repoPath), strings.TrimSpace(cl.root), protocol.MachineWorkspaceRoot)
}

// sandboxWorkspaceRoot is the sandbox's workspace for a turn without a checkout: /workspace
// when it exists and is writable (every real template: the bootstrap creates it), else $HOME,
// like project checkouts (probeCheckouts).
func sandboxWorkspaceRoot(ctx context.Context, tgt target.ExecutionTarget) string {
	q := target.ShellQuote(checkoutRoot)
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: `if [ -d ` + q + ` ] && [ -w ` + q + ` ]; then cd ` + q + ` && pwd -P; else cd "$HOME" && pwd -P; fi`,
		Shell: true, Timeout: 20 * time.Second})
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(res.Stdout)
}

// cloudHarnessError is a harness CLI that isn't in the sandbox and couldn't be installed: the
// turn fails early with line, never with a raw fork/exec error.
type cloudHarnessError struct {
	line string
	err  error
}

func (e *cloudHarnessError) Error() string { return e.line }
func (e *cloudHarnessError) Unwrap() error { return e.err }

// cloudGateCode maps a gate error to the turn's error code.
func cloudGateCode(err error) string {
	var ge *sandbox.GateError
	if errors.As(err, &ge) && ge.Code != "" {
		return ge.Code
	}
	return protocol.CloudErrSandboxStartFailed
}

// cloudGateMessage is the one-line failure a turn shows.
func cloudGateMessage(err error) string {
	var ge *sandbox.GateError
	msg := err.Error()
	if errors.As(err, &ge) {
		msg = ge.Err.Error()
	}
	switch cloudGateCode(err) {
	case protocol.CloudErrOutOfCredits:
		return "Out of credits for cloud sandboxes"
	case protocol.CloudErrLimitReached:
		return "Too many cloud sandboxes are running in this workspace: " + msg
	case protocol.CloudErrUnavailable:
		return "Cloud is unavailable: " + msg
	}
	return "Couldn't start a cloud sandbox: " + msg
}

// openCloud starts or resumes the owner thread's sandbox and holds a refcounted turn lease on it.
// For a side thread (isSide=true), owner is always its verified parent/root thread so the sandbox
// is never keyed to or owned by a side thread (TON-217). On failure it has already ended the turn
// (failLaunch) and returns ok=false.
func (c *Coordinator) openCloud(ctx context.Context, l turnLaunch, thread, owner protocol.Thread, isSide bool, tgtCfg protocol.ExecutionTarget, res *turnResources) (*cloudLaunch, bool) {
	svc, repoInfoFn := c.cloudService()
	if svc == nil || !svc.Enabled() {
		c.failLaunch(l, protocol.CloudErrUnavailable, errors.New("Cloud is not enabled on this server"))
		return nil, false
	}
	var proj *protocol.Project
	if owner.ProjectID != "" {
		if p, err := c.store.GetProject(ctx, owner.ProjectID); err == nil {
			proj = &p
		}
	}
	var repo sandbox.RepoInfo
	if proj != nil && repoInfoFn != nil {
		repo = repoInfoFn(ctx, *proj)
	} else if proj != nil {
		repo = sandbox.RepoInfo{Repo: protocol.NormalizeRepoRemote(proj.RepoURL), DefaultBranch: strings.TrimSpace(proj.DefaultBranch), Enabled: true}
	}
	if repo.DefaultBranch == "" && proj != nil {
		repo.DefaultBranch = strings.TrimSpace(proj.DefaultBranch)
	}
	var rep *checkoutReporter
	if proj != nil {
		rep = c.newCheckoutReporter(thread, *proj, tgtCfg)
	} else {
		rep = c.newCheckoutReporter(thread, protocol.Project{Name: "Cloud"}, tgtCfg)
	}
	turnID := l.turnRecord.ID
	emit := func(stage, msg string, sb *db.CloudSandboxRow) {
		ev := protocol.StreamEvent{Type: "sandbox_status", TurnID: turnID, Status: stage, Message: msg}
		if sb != nil {
			ev.SandboxID, ev.StartedFrom, ev.RequestID = sb.ID, sb.StartedFrom, sb.RequestID
		}
		_, _ = l.norm.Emit(context.Background(), ev)
		switch stage {
		case protocol.SandboxStageRequesting:
			rep.cloudStep(protocol.CheckoutStepSandboxRequest, "Request sandbox", protocol.CheckoutStepRunning, "", "", "Requesting sandbox")
		case protocol.SandboxStageStarting:
			detail := ""
			if sb != nil && sb.StartedFrom == "snapshot" {
				detail = "from snapshot"
			}
			rep.cloudStep(protocol.CheckoutStepSandboxStart, "Start sandbox", protocol.CheckoutStepRunning, detail, "", "Starting sandbox")
		case protocol.SandboxStageResuming:
			rep.cloudStep(protocol.CheckoutStepSandboxResume, "Resume sandbox", protocol.CheckoutStepRunning, "", "", "Resuming sandbox")
		case protocol.SandboxStageConnecting:
			rep.cloudStep(protocol.CheckoutStepAgentBootstrap, "Bootstrap agent", protocol.CheckoutStepRunning, "", "", "Starting the agent")
		}
	}
	// Size: the project's override, else the workspace default, else the deployment's (TON-209).
	size := ""
	if proj != nil {
		size = c.projectCloudSize(ctx, *proj)
	}
	if size == "" {
		size = svc.WorkspaceDefaultSize(ctx, owner.WorkspaceID)
	}
	t0 := time.Now()
	var (
		st      *sandbox.Started
		release func(context.Context)
		err     error
	)
	for attempt := 0; attempt < 2; attempt++ {
		st, err = svc.Ensure(ctx, sandbox.StartRequest{
			WorkspaceID: owner.WorkspaceID, OwnerUserID: firstNonEmptyStr(owner.CreatedByUserID, l.turnRecord.UserID),
			ThreadID: owner.ID, ProjectID: owner.ProjectID, TurnID: turnID, Kind: protocol.CloudSandboxKindThread, Size: size,
			Repo: repo.Repo, Branch: strings.TrimSpace(owner.Branch), DefaultBranch: repo.DefaultBranch, NoSnapshot: !repo.Enabled,
			Progress: emit,
		})
		if err != nil {
			break
		}
		release, err = svc.HoldChecked(context.Background(), st, l.turnRecord.ID, l.turnRecord.ID)
		if err == nil {
			break
		}
		if !errors.Is(err, db.ErrConflict) || ctx.Err() != nil {
			break
		}
		// The sandbox paused or ended between Ensure and HoldChecked; re-ensure once.
	}
	res.addSpan("cloud.ensure", t0, err, map[string]any{"threadId": thread.ID, "ownerThreadId": owner.ID})
	if err != nil {
		if ctx.Err() != nil {
			rep.cancelled()
			c.failLaunch(l, "", nil)
			return nil, false
		}
		var ge *sandbox.GateError
		if errors.As(err, &ge) && ge.RequestID != "" {
			c.recordTurnSandboxRequest(l.turnRecord.ID, ge.RequestID)
			rep.setSandbox(protocol.CheckoutSandboxInfo{SandboxID: ge.SandboxID, RequestID: ge.RequestID})
		}
		_, _ = l.norm.Emit(context.Background(), protocol.StreamEvent{Type: "sandbox_status", TurnID: turnID, Status: protocol.SandboxStageFailed,
			Message: cloudGateMessage(err), RequestID: requestIDOf(ge)})
		line := cloudGateMessage(err)
		if id := requestIDOf(ge); id != "" {
			line += " · Request ID " + id
		}
		rep.fail(line, "")
		rep.saveOnTurn(l.turnRecord.ID)
		c.failLaunch(l, cloudGateCode(err), errors.New(cloudGateMessage(err)))
		return nil, false
	}
	c.recordTurnSandboxRequest(l.turnRecord.ID, st.Row.RequestID)
	ownerLabel := firstNonEmptyStr(strings.TrimSpace(owner.Code), shortThreadID(owner.ID))
	info := protocol.CheckoutSandboxInfo{SandboxID: st.Row.ID, RequestID: st.Row.RequestID, StartedFrom: st.Row.StartedFrom, Resumed: st.Resumed,
		SnapshotUnavailable: st.SnapshotUnavailable, ProviderLabel: sandbox.ProviderLabel(st.Row.Provider), ServiceName: st.Row.ServiceName, Size: st.Row.Size}
	if isSide {
		info.SharedWithCode = ownerLabel
		info.SharedAttached = st.Reused
	}
	if st.Snapshot != nil {
		info.SnapshotBranch, info.SnapshotCommit = st.Snapshot.Branch, st.Snapshot.SourceCommit
	}
	if info.ServiceName == "" {
		for _, s := range svc.ServiceSummaries() {
			if s.ID == st.Row.ServiceID {
				info.ServiceName = s.Name
			}
		}
	}
	if st.Snapshot != nil {
		info.SnapshotName = sandbox.SnapshotName(st.Snapshot.WorkspaceID, st.Snapshot.Repo, st.Snapshot.Branch)
		info.SnapshotBytes = st.Snapshot.SnapshotBytes
		if st.Snapshot.SnapshotAt != nil {
			info.SnapshotAt = st.Snapshot.SnapshotAt.UTC().Format(time.RFC3339)
		}
	}
	if st.Snapshot == nil && repo.Repo != "" && repo.Enabled && svc.SnapshotsSupported() && !st.Resumed && !st.Reused {
		info.SnapshotBuilding = true
	}
	if proj != nil {
		info.ProjectID = proj.ID
	}
	rep.setSandbox(info)
	if isSide && st.Reused {
		// Side thread attaching directly to its parent's running sandbox: show one quiet attach
		// step instead of start/snapshot/bootstrap rows (TON-217). If bootstrap had to reconnect a
		// dropped daemon, settle agent_bootstrap too.
		rep.cloudStep(protocol.CheckoutStepSandboxReuse, "Shared sandbox with "+ownerLabel, protocol.CheckoutStepCompleted, "attached · "+shortSandboxID(st.Row.ID), "", "")
		rep.cloudStepDone(protocol.CheckoutStepAgentBootstrap, protocol.CheckoutStepCompleted, "")
	} else {
		// Settle the sandbox steps.
		switch {
		case st.Resumed:
			rep.cloudStepDone(protocol.CheckoutStepSandboxResume, protocol.CheckoutStepCompleted, "")
		case st.Reused:
			// A later turn on the running sandbox: the reuse row below says so; nothing started.
		default:
			rep.cloudStepDone(protocol.CheckoutStepSandboxRequest, protocol.CheckoutStepCompleted, "")
			detail := sandbox.ProviderLabel(st.Row.Provider)
			if info.ServiceName != "" {
				detail += " · " + info.ServiceName
			}
			if sz, ok := svc.Config().SizeByID(st.Row.Size); ok {
				detail += " · " + sz.Label
			}
			// From a snapshot, the snapshot step right after names it; this row says where it runs.
			rep.cloudStep(protocol.CheckoutStepSandboxStart, "Start sandbox", protocol.CheckoutStepCompleted, detail, "", "")
		}
		if st.Reused {
			// A later turn on the running sandbox: say so instead of a start that didn't happen.
			rep.cloudStep(protocol.CheckoutStepSandboxReuse, "Use running sandbox", protocol.CheckoutStepCompleted, shortSandboxID(st.Row.ID), "", "")
		}
		c.reportSnapshotStep(rep, st, repo, svc)
		switch {
		case st.RestartedAgent && st.Resumed:
			rep.cloudStep(protocol.CheckoutStepAgentRestart, "Restart agent", protocol.CheckoutStepCompleted, "", "", "")
		case !st.Resumed && !st.Reused:
			rep.cloudStep(protocol.CheckoutStepAgentBootstrap, "Bootstrap agent", protocol.CheckoutStepCompleted, "", "", "")
		default:
			rep.cloudStepDone(protocol.CheckoutStepAgentBootstrap, protocol.CheckoutStepCompleted, "")
		}
	}
	_, _ = l.norm.Emit(context.Background(), protocol.StreamEvent{Type: "sandbox_status", TurnID: turnID, Status: protocol.SandboxStageReady,
		SandboxID: st.Row.ID, StartedFrom: st.Row.StartedFrom, RequestID: st.Row.RequestID})

	// The sandbox's node: a local-kind runtime on the agent inside.
	cfg := tgtCfg
	cfg.NodeID = st.NodeID
	rt, nerr := c.resolveThreadNode(ctx, thread, st.NodeID)
	if nerr != nil {
		release(context.Background())
		line := "The cloud sandbox's agent is not connected · Request ID " + st.Row.RequestID
		rep.fail(line, "")
		c.failLaunch(l, protocol.CloudErrSandboxStartFailed, errors.New(line))
		return nil, false
	}
	execCfg := cfg
	execCfg.Kind = protocol.TargetKindLocal // commands run on the agent's own host
	built, err := rt.Target(execCfg)
	if err != nil {
		release(context.Background())
		rep.fail("Couldn't reach the cloud sandbox: "+err.Error(), "")
		c.failLaunch(l, protocol.CloudErrSandboxStartFailed, err)
		return nil, false
	}
	cl := &cloudLaunch{started: st, release: release, tgtCfg: cfg, exec: built, rep: rep, project: proj, repo: repo, reused: st.Reused,
		isSide: isSide, owner: owner, branch: strings.TrimSpace(owner.Branch)}
	if proj != nil && repo.Repo != "" && repo.Enabled && !st.Reused {
		// Prebuild yes, prewarm no: queue the snapshot this start would have liked to use. The
		// thread says which build it started ("Building a snapshot for main · View").
		branch := strings.TrimSpace(owner.Branch)
		go func() {
			planned := svc.PlanSnapshots(context.WithoutCancel(ctx), proj.ID, owner.WorkspaceID, repo, branch)
			if planned.ID != "" && !st.Resumed && !st.Reused {
				rep.noteSnapshotBuild(turnID, planned.ID, planned.Branch)
			}
		}()
	}
	return cl, true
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
	if cl.project == nil || strings.TrimSpace(cl.project.RepoURL) == "" {
		if _, _, isFolder, onDisk := c.cloudOwnerFolderMode(ctx, cl, owner); isFolder {
			return onDisk
		}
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
	if br := strings.TrimSpace(owner.Branch); br != "" {
		// Main checkout (WorktreePath == "") is valid to attach when its HEAD already sits on owner.Branch.
		return cloudGitBranchMatches(ctx, cl.exec, cw, br)
	}
	return true
}

// attachCloudSide attaches a side thread directly to its parent's already-running cloud sandbox
// (TON-217): resolves the parent's live cwd without re-running git fetch/checkout/env/setup/startup
// and without mutating the parent's Cwd, WorktreePath, git identity, skills, or session.
func (c *Coordinator) attachCloudSide(ctx context.Context, cl *cloudLaunch, thread, owner protocol.Thread, res *turnResources) error {
	folderDir, folderBrief, isFolder, onDisk := c.cloudOwnerFolderMode(ctx, cl, owner)
	if isFolder && onDisk {
		cl.codeNote = ""
		cl.folderMode = true
		cl.folderBrief = folderBrief
		cl.repoPath = folderDir
	} else {
		if note := c.cloudNoCodeReason(ctx, cl.project, &owner); note.skip != "" {
			cl.codeNote = note.brief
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
	cl.rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepCompleted, detail, "", "")
	return nil
}

// reportSnapshotStep is the snapshot line after the start (TON-209): "Restore snapshot <name>
// · a1b2c3d · 1.2 GB · 2d old", "No snapshot yet · building one in the background", "Snapshot
// unavailable (404) · set up from scratch", or why snapshots don't apply.
func (c *Coordinator) reportSnapshotStep(rep *checkoutReporter, st *sandbox.Started, repo sandbox.RepoInfo, svc *sandbox.Service) {
	const id = protocol.CheckoutStepSnapshot
	switch {
	case st.Reused || st.Resumed:
		return // the sandbox kept its filesystem: nothing was restored or set up
	case st.Snapshot != nil:
		name := sandbox.SnapshotName(st.Snapshot.WorkspaceID, st.Snapshot.Repo, st.Snapshot.Branch)
		parts := []string{}
		if cm := shortCommit(st.Snapshot.SourceCommit); cm != "" {
			parts = append(parts, cm)
		}
		if st.Snapshot.SnapshotBytes > 0 {
			parts = append(parts, formatBytesShort(st.Snapshot.SnapshotBytes))
		}
		if st.Snapshot.SnapshotAt != nil {
			parts = append(parts, formatAge(time.Since(*st.Snapshot.SnapshotAt))+" old")
		}
		rep.cloudStep(id, "Restore snapshot "+name, protocol.CheckoutStepCompleted, strings.Join(parts, " · "), "", "")
	case st.SnapshotUnavailable:
		rep.cloudStep(id, "Snapshot unavailable (404)", protocol.CheckoutStepSkipped, "skipped: set up from scratch", "", "")
	case repo.Repo == "":
		rep.cloudStep(id, "Snapshot", protocol.CheckoutStepSkipped, "skipped: no git remote to key a snapshot on", "", "")
	case !repo.Enabled:
		rep.cloudStep(id, "Snapshot", protocol.CheckoutStepSkipped, "skipped: cloud snapshots are off for this project", "", "")
	case !svc.SnapshotsSupported():
		rep.cloudStep(id, "Snapshot", protocol.CheckoutStepSkipped, "skipped: this provider has no snapshots", "", "")
	default:
		rep.cloudStep(id, "No snapshot yet", protocol.CheckoutStepSkipped, "skipped: building one in the background", "", "")
	}
}

// shortCommit is the 7-character commit users see ("a1b2c3d").
func shortCommit(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func shortSandboxID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// formatBytesShort is "1.2 GB", "340 MB", "12 KB".
func formatBytesShort(n int64) string {
	const k = 1024.0
	f := float64(n)
	switch {
	case f >= k*k*k:
		return fmt.Sprintf("%.1f GB", f/(k*k*k))
	case f >= k*k:
		return fmt.Sprintf("%.0f MB", f/(k*k))
	case f >= k:
		return fmt.Sprintf("%.0f KB", f/k)
	}
	return fmt.Sprintf("%d B", n)
}

// formatAge is "4m", "6h", "2d".
func formatAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", max(1, int(d/time.Minute)))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func requestIDOf(ge *sandbox.GateError) string {
	if ge == nil {
		return ""
	}
	return ge.RequestID
}

func (c *Coordinator) recordTurnSandboxRequest(turnID, requestID string) {
	if requestID == "" {
		return
	}
	if st, ok := c.store.(CloudSandboxStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = st.SetTurnSandboxRequestID(ctx, turnID, requestID)
		cancel()
	}
}

// CloudEnvironmentStore is an optional Store extension (implemented by *db.DB): the project's
// environment (setup scripts, startup entries, variables, size).
type CloudEnvironmentStore interface {
	GetEnvironmentByProject(ctx context.Context, projectID string) (machines.Environment, error)
}

// projectCloudSize is the project's cloud size ("" = the deployment default).
func (c *Coordinator) projectCloudSize(ctx context.Context, proj protocol.Project) string {
	if spec := c.projectEnvSpec(ctx, &proj); spec != nil {
		return strings.TrimSpace(spec.Size)
	}
	return ""
}

// --- injection (docs/cloud/CONTRACT.md "Injection") ---

// cloudInjector runs the injection steps of one turn start on the sandbox's agent.
type cloudInjector struct {
	c             *Coordinator
	cl            *cloudLaunch
	thread        *protocol.Thread // the turn's own thread (main or side)
	owner         *protocol.Thread // sandbox owner (main/root thread; == thread for main turns)
	isSide        bool
	freshCheckout bool // true when falling back from attach on a running sandbox that had no repo checkout yet
	l             turnLaunch
	res           *turnResources
	repoPath      string // the project checkout (/workspace/<name>)
	worktree      string // the thread's worktree in the sandbox ("" = none)
	// codeNote is why the sandbox has no project code ("" = it has); said once in the Setup
	// block (the skipped Fetch code step) and once in the agent brief.
	codeNote    string
	folderMode  bool
	gitImported bool
	gitBaseSHA  string
	folderBrief string
	root        string // the sandbox's empty workspace when there is no checkout
}

func (in *cloudInjector) ownerThread() *protocol.Thread {
	if in.owner != nil {
		return in.owner
	}
	return in.thread
}

func (in *cloudInjector) Inject(ctx context.Context, step sandbox.InjectStep, ic *sandbox.InjectContext) error {
	c, cl, rep := in.c, in.cl, in.cl.rep
	proj := cl.project
	owner := in.ownerThread()
	// Every step is listed on every start; one that has nothing to do says why (TON-209).
	skip := func(id, label, reason string) error {
		rep.cloudStep(id, label, protocol.CheckoutStepSkipped, "skipped: "+reason, "", "")
		return nil
	}
	switch step {
	case sandbox.StepGitFetch:
		if handled, err := c.cloudSyncFolderStep(ctx, in); handled {
			return err
		}
		if note := c.cloudNoCodeReason(ctx, proj, owner); note.skip != "" {
			in.codeNote = note.brief
			in.root = sandboxWorkspaceRoot(ctx, cl.exec)
			rep.setNoCode(note.skip)
			return skip(protocol.CheckoutStepGitFetch, "Fetch code", note.skip)
		}
		repoName := protocol.RepoDisplayName(*proj)
		rep.cloudStep(protocol.CheckoutStepGitFetch, "Fetch "+repoName, protocol.CheckoutStepRunning, "", "", "Fetching "+repoName)
		progress := func(phase, step string, pct *int) {
			line := step
			if line == "" && phase == protocol.CheckoutPhaseCloning {
				line = "Cloning " + repoName
			}
			if line != "" {
				rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
					st.Step = line
					for i := range st.Steps {
						if st.Steps[i].ID == protocol.CheckoutStepGitFetch && st.Steps[i].Status == protocol.CheckoutStepRunning {
							st.Steps[i].Detail = line
							if pct != nil {
								v := *pct
								st.Steps[i].Percent = &v
							}
						}
					}
				})
			}
		}
		t0 := time.Now()
		co, err := c.ensureProjectCheckoutResult(ctx, cl.exec, cl.tgtCfg, *proj, owner.WorkspaceID, progress, false)
		path := co.path
		in.res.addSpan("cloud.git_fetch", t0, err, map[string]any{"projectId": proj.ID, "path": path, "retried": co.retried})
		if err != nil {
			auth := c.cloneAuth(ctx, owner.WorkspaceID, proj.RepoURL)
			line, _ := describeCheckoutError(repoName, proj.RepoURL, err, auth, true)
			rep.cloudStep(protocol.CheckoutStepGitFetch, "", protocol.CheckoutStepError, withRetryNote(line, co.retried), "", "")
			return errors.New(line)
		}
		in.repoPath = path
		detail := ""
		if head, herr := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: "git", Args: []string{"rev-parse", "--short=7", "HEAD"}, Cwd: path, Timeout: 20 * time.Second}); herr == nil && head.ExitCode == 0 {
			detail = "@ " + strings.TrimSpace(head.Stdout)
		}
		rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
			for i := range st.Steps {
				if st.Steps[i].ID == protocol.CheckoutStepGitFetch {
					st.Steps[i].Detail, st.Steps[i].Percent = "", nil
				}
			}
		})
		rep.cloudStep(protocol.CheckoutStepGitFetch, "", protocol.CheckoutStepCompleted, withRetryNote(detail, co.retried), "", "")
		return nil
	case sandbox.StepGitCheckout:
		branch := strings.TrimSpace(owner.Branch)
		switch {
		case in.folderMode:
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "folder copy uses a sandbox-only git baseline")
		case in.repoPath == "":
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "no code to check out")
		case branch == "":
			return skip(protocol.CheckoutStepGitCheckout, "Checkout branch", "the thread has no branch; using the default branch")
		}
		detail := ""
		if exists, err := target.Git(cl.exec).BranchExists(ctx, in.repoPath, branch); err == nil && !exists {
			if def := firstNonEmptyStr(cl.repo.DefaultBranch, "main"); def != "" {
				detail = "new from " + def
			}
		}
		rep.cloudStep(protocol.CheckoutStepGitCheckout, "Switch to "+branch, protocol.CheckoutStepRunning, detail, "", "Switching to "+branch)
		wt, err := cl.exec.EnsureWorktree(ctx, in.repoPath, branch)
		if err != nil {
			rep.cloudStep(protocol.CheckoutStepGitCheckout, "", protocol.CheckoutStepError, err.Error(), "", "")
			return err
		}
		if wt != "" {
			in.worktree = wt
			if owner.WorktreePath != wt {
				owner.WorktreePath = wt
				if latest, err := c.store.GetThread(ctx, owner.ID); err == nil {
					latest.WorktreePath = wt
					if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
						*owner = updated
					}
				}
			}
		}
		rep.cloudStep(protocol.CheckoutStepGitCheckout, "", protocol.CheckoutStepCompleted, "", "", "")
		return nil
	case sandbox.StepLocalChanges:
		return c.cloudApplyLocalChangesStep(ctx, in)
	case sandbox.StepEnvInject:
		vars := c.cloudEnvVars(ctx, proj)
		if len(vars) == 0 {
			return skip(protocol.CheckoutStepEnvInject, "Write secrets", "no project variables or secrets")
		}
		rep.cloudStep(protocol.CheckoutStepEnvInject, "Write project secrets", protocol.CheckoutStepRunning, "", "", "Writing project secrets")
		if err := writeCloudEnvFile(ctx, cl.exec, vars); err != nil {
			rep.cloudStep(protocol.CheckoutStepEnvInject, "", protocol.CheckoutStepError, "couldn't write the variables", "", "")
			return err
		}
		rep.cloudStep(protocol.CheckoutStepEnvInject, "", protocol.CheckoutStepCompleted, fmt.Sprintf("%d variables", len(vars)), "", "")
		return nil
	case sandbox.StepHarnessConfig:
		rep.cloudStep(protocol.CheckoutStepHarnessConfig, "Configure harness", protocol.CheckoutStepRunning, "", "", "Configuring the harness")
		t0 := time.Now()
		detail := "skills · instructions"
		if in.isSide {
			detail = "read-only"
		}
		if svc, _ := c.cloudService(); svc != nil {
			res, herr := svc.EnsureHarness(ctx, cl.started, string(in.thread.Harness))
			in.res.addSpan("cloud.harness_install", t0, herr, map[string]any{"harness": string(in.thread.Harness), "installed": res.Installed})
			if herr != nil {
				line := harnessMissingLine(in.thread.Harness)
				rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepError, harnessMissingDetail(herr), "", "")
				return &cloudHarnessError{line: line, err: herr}
			}
			if res.Installed {
				detail = res.Binary + " installed · " + detail
			} else if res.Binary != "" {
				detail = res.Binary + " · " + detail
			}
		}
		if !in.isSide {
			_, idErr := refreshMachineGitIdentity(ctx, cl.exec, *owner)
			in.res.addSpan("cloud.git_identity", t0, idErr, nil)
		}
		if !in.isSide || !cl.reused {
			c.syncSkillsToMachine(ctx, cl.exec, *owner)
		}
		rep.cloudStep(protocol.CheckoutStepHarnessConfig, "", protocol.CheckoutStepCompleted, detail, "", "")
		return nil
	case sandbox.StepRefresh:
		// Setup runs once per sandbox: on a fresh one (from the template, or a snapshot whose
		// inputs changed), or when a fallback injection cloned the repo for the first time.
		switch {
		case in.repoPath == "":
			return skip(protocol.CheckoutStepRefresh, "Refresh", "no code")
		case cl.reused && !in.freshCheckout:
			return skip(protocol.CheckoutStepRefresh, "Refresh", "the sandbox is already set up")
		case cl.started.Resumed && !in.freshCheckout:
			return skip(protocol.CheckoutStepRefresh, "Refresh", "resumed sandbox keeps its setup")
		}
		return c.cloudRefresh(ctx, cl, firstNonEmptyStr(in.worktree, in.repoPath), ic.Snapshot)
	case sandbox.StepStartup:
		// Startup entries run when processes don't exist yet: a fresh sandbox, a resume that
		// lost them (filesystem-only), or a fallback injection that just checked out the repo.
		if (cl.reused && !in.freshCheckout) || (cl.started.Resumed && !cl.started.RestartedAgent && !in.freshCheckout) {
			return skip(protocol.CheckoutStepStartup, "Startup", "processes are still running")
		}
		return c.cloudStartup(ctx, cl)
	}
	return nil
}

// cloudNoCode says why a sandbox gets no project code: skip is the Setup block reason, brief the
// one line the agent is told. Both "" when there is code to fetch.
type cloudNoCode struct{ skip, brief string }

// cloudNoCodeReason explains a sandbox without code (TON-209: a folder project with no git
// remote used to skip the step silently, and the agent guessed): no project, an empty project,
// or a project whose code is only on a device.
func (c *Coordinator) cloudNoCodeReason(ctx context.Context, proj *protocol.Project, thread *protocol.Thread) cloudNoCode {
	if proj == nil {
		return cloudNoCode{skip: "the thread has no project",
			brief: "This thread has no project, so /workspace starts empty. Work there, or ask the user which repository to clone."}
	}
	if strings.TrimSpace(proj.RepoURL) != "" {
		return cloudNoCode{}
	}
	name := strings.TrimSpace(proj.Name)
	if name == "" {
		name = "This project"
	}
	device := c.projectDeviceName(ctx, *proj, thread)
	if device == "" {
		return cloudNoCode{skip: name + " has no git remote and no folder",
			brief: name + " is an empty project (no git remote, no folder), so /workspace starts empty. Create files there; tell the user to add a git remote to keep the work."}
	}
	return cloudNoCode{skip: name + " has no git remote (its folder is on " + device + ")",
		brief: name + " has no git remote; its code is only on " + device + " (" + strings.TrimSpace(proj.Cwd) + "), so /workspace has none of it. Don't guess what the project is: tell the user, and suggest Continue on " + device + " or adding a git remote."}
}

// projectDeviceName is the name of the device a folder project lives on ("" = none known).
func (c *Coordinator) projectDeviceName(ctx context.Context, proj protocol.Project, thread *protocol.Thread) string {
	if strings.TrimSpace(proj.Cwd) == "" && len(proj.Folders) == 0 {
		return ""
	}
	if id := strings.TrimSpace(proj.TargetID); id != "" {
		if t, err := c.store.GetTarget(ctx, id); err == nil && strings.TrimSpace(t.Name) != "" {
			return strings.TrimSpace(t.Name)
		}
	}
	if strings.TrimSpace(proj.Cwd) == "" {
		return ""
	}
	return "your device"
}

// harnessMissingLine is the one muted line a turn shows when its harness CLI can't run in the
// sandbox.
func harnessMissingLine(h protocol.HarnessID) string {
	return harnessLabel(h) + " isn't available in this cloud sandbox"
}

// harnessMissingDetail is the step detail (the install's last line, never a raw exec error).
func harnessMissingDetail(err error) string {
	msg := strings.TrimSpace(err.Error())
	if i := strings.LastIndex(msg, ": "); i >= 0 && i+2 < len(msg) {
		msg = msg[i+2:]
	}
	if len(msg) > 160 {
		msg = msg[:160] + "…"
	}
	return "couldn't install: " + msg
}

// cloudEnvVars is the project's environment variables for the sandbox (non-secret env from the
// environment spec; secret values arrive through the same file and are never shown).
func (c *Coordinator) cloudEnvVars(ctx context.Context, proj *protocol.Project) map[string]string {
	if proj == nil {
		return nil
	}
	if es, ok := c.store.(CloudEnvironmentStore); ok {
		if env, err := es.GetEnvironmentByProject(ctx, proj.ID); err == nil && len(env.Spec.EnvVars) > 0 {
			out := make(map[string]string, len(env.Spec.EnvVars))
			for k, v := range env.Spec.EnvVars {
				if validEnvName(k) {
					out[k] = v
				}
			}
			return out
		}
	}
	return nil
}

func validEnvName(k string) bool {
	if k == "" {
		return false
	}
	for i, r := range k {
		if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (i > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}

// CloudEnvFile is where injected project variables live inside a sandbox (outside every repo,
// 0600, sourced by login and interactive shells). Scrubbed before every snapshot.
const CloudEnvFile = "/home/user/.ton618/env"

// writeCloudEnvFile writes vars to CloudEnvFile; the values travel on stdin, never argv.
func writeCloudEnvFile(ctx context.Context, tgt target.ExecutionTarget, vars map[string]string) error {
	var b strings.Builder
	for k, v := range vars {
		b.WriteString("export " + k + "=" + target.ShellQuote(v) + "\n")
	}
	script := `set -eu
f="$HOME/.ton618/env"
mkdir -p "$HOME/.ton618" && chmod 700 "$HOME/.ton618"
umask 077
cat > "$f.tmp" && mv "$f.tmp" "$f" && chmod 600 "$f"
for rc in "$HOME/.bashrc" "$HOME/.profile"; do
  grep -qs 'ton618/env' "$rc" || printf '\n[ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"\n' >> "$rc"
done`
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Stdin: []byte(b.String()), Timeout: 30 * time.Second})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("exit %d", res.ExitCode)
	}
	return nil
}

// cloudRefresh runs the environment's setup in the checkout: initialize on a fresh clone (from
// the template), refresh only when the setup inputs differ from the snapshot's.
func (c *Coordinator) cloudRefresh(ctx context.Context, cl *cloudLaunch, cwd string, snap *db.CloudSnapshotRow) error {
	rep := cl.rep
	skip := func(label, reason string) error {
		rep.cloudStep(protocol.CheckoutStepRefresh, label, protocol.CheckoutStepSkipped, "skipped: "+reason, "", "")
		return nil
	}
	repoEnv := c.projectEnvRepo(ctx, cl.project)
	if repoEnv == nil {
		return skip("Run setup", "no setup script")
	}
	script, label := strings.TrimSpace(repoEnv.Scripts.Initialize), "Run setup"
	if snap != nil {
		label = "Run refresh"
		cur := ""
		if cl.repo.InputsHash != nil {
			// The inputs at the branch being worked on (the thread's, else the default).
			cur = cl.repo.InputsHash(ctx, firstNonEmptyStr(cl.branch, cl.repo.DefaultBranch))
		}
		if cur != "" && cur == snap.InputsHash {
			return skip("Refresh", "inputs unchanged")
		}
		script = firstNonEmptyStr(strings.TrimSpace(repoEnv.Scripts.Refresh), script)
	}
	if script == "" {
		if snap != nil {
			return skip("Refresh", "no refresh script")
		}
		return skip("Run setup", "no setup script")
	}
	rep.cloudStep(protocol.CheckoutStepRefresh, label, protocol.CheckoutStepRunning, "", scriptHead(script), label)
	timeout := 15 * time.Minute
	res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: `[ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"; ` + script, Shell: true, Cwd: cwd, Timeout: timeout})
	switch {
	case err != nil:
		rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepError, err.Error(), "", "")
		return err
	case res.ExitCode != 0:
		detail := fmt.Sprintf("exit %d", res.ExitCode)
		if tail := lastLines(res.Stderr+"\n"+res.Stdout, 2); tail != "" {
			detail += ": " + tail
		}
		rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepError, detail, "", "")
		return errors.New(detail)
	}
	rep.cloudStep(protocol.CheckoutStepRefresh, "", protocol.CheckoutStepCompleted, "", "", "")
	return nil
}

// cloudStartup launches the environment's startup entries in the background.
func (c *Coordinator) cloudStartup(ctx context.Context, cl *cloudLaunch) error {
	spec := c.projectEnvSpec(ctx, cl.project)
	started := 0
	if spec != nil {
		for _, t := range spec.Startup {
			if strings.TrimSpace(t.Name) != "" && strings.TrimSpace(t.Command) != "" {
				started++
			}
		}
	}
	if started == 0 {
		cl.rep.cloudStep(protocol.CheckoutStepStartup, "Startup", protocol.CheckoutStepSkipped, "skipped: no startup entries", "", "")
		return nil
	}
	for _, t := range spec.Startup {
		name := strings.TrimSpace(t.Name)
		if name == "" || strings.TrimSpace(t.Command) == "" {
			continue
		}
		id := protocol.CheckoutStepStartup + ":" + name
		cl.rep.cloudStep(id, "Start "+name, protocol.CheckoutStepRunning, "", t.Command, "Starting "+name)
		launch := fmt.Sprintf(`mkdir -p /workspace/.ton618/logs; cd %s 2>/dev/null || cd /workspace; [ -f "$HOME/.ton618/env" ] && . "$HOME/.ton618/env"; setsid nohup bash -c %s > /workspace/.ton618/logs/%s.log 2>&1 < /dev/null & echo started`,
			target.ShellQuote(firstNonEmptyStr(strings.TrimSpace(t.Cwd), "/workspace")), target.ShellQuote(t.Command), target.ShellQuote(safePathSegment(name)))
		res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: launch, Shell: true, Timeout: 30 * time.Second})
		if err != nil || res.ExitCode != 0 {
			cl.rep.cloudStep(id, "", protocol.CheckoutStepError, "couldn't start", "", "")
			continue
		}
		cl.rep.cloudStep(id, "", protocol.CheckoutStepCompleted, "", "", "")
	}
	return nil
}

func scriptHead(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + " …"
	}
	return s
}

func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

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
		if _, err := c.CaptureCloudChanges(ctx, cl.started.NodeID, thread, cwd); err != nil {
			log.Printf("cloud: thread %s: capture changes at end of turn: %v (request_id=%s)", thread.ID, err, cl.started.Row.RequestID)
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
	script := `set -eu
cur=$(git rev-parse --abbrev-ref HEAD)
[ "$cur" = ` + target.ShellQuote(branch) + ` ] || { echo "on $cur, not pushing" >&2; exit 3; }
if git rev-parse --verify -q "@{u}" >/dev/null && [ -z "$(git log @{u}.. --oneline)" ]; then echo up-to-date; exit 0; fi
[ -n "$(git log --oneline -1 2>/dev/null)" ] || exit 0
git push -q -u origin "HEAD:refs/heads/$cur" && echo pushed`
	res, err := cl.exec.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Cwd: cwd, Env: map[string]string{"GIT_TERMINAL_PROMPT": "0"}, Timeout: 60 * time.Second})
	if err != nil || res.ExitCode != 0 {
		msg := ""
		if err != nil {
			msg = err.Error()
		} else {
			msg = execFailure(res)
		}
		log.Printf("cloud: thread %s: push %s at the end of the turn: %s (request_id=%s)", thread.ID, branch, msg, cl.started.Row.RequestID)
	}
}

// driveCaptainForSync resolves the captain whose Drive may safely sync into thread's cloud sandbox.
// Returns ("", false) when the thread has no captain or when syncing a private captain's Drive into
// a more widely shared crew or side thread would expose the captain's Drive to unauthorized readers.
func (c *Coordinator) driveCaptainForSync(ctx context.Context, thread protocol.Thread) (string, bool) {
	effective := thread
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		if c.store == nil {
			return "", false
		}
		parent, err := c.store.GetThread(ctx, parentID)
		if err != nil || parent.WorkspaceID != thread.WorkspaceID {
			return "", false
		}
		effective = parent
	}
	captainID := driveCaptainIDForThread(effective)
	if captainID == "" {
		return "", false
	}
	if effective.IsCaptain && captainID == effective.ID {
		return captainID, true
	}
	if c.store == nil {
		return "", false
	}
	captain, err := c.store.GetThread(ctx, captainID)
	if err != nil || !captain.IsCaptain || captain.WorkspaceID != effective.WorkspaceID {
		return "", false
	}
	if !drive.CanShareCaptainDrive(effective, captain) {
		log.Printf("cloud: thread %s: skipping Drive sync for private captain %s (thread is shared more widely than captain)", thread.ID, captainID)
		return "", false
	}
	return captainID, true
}

// pullCloudDrive populates `/workspace/.drive` from Captain Drive before a cloud turn runs.
// Best effort: failures are logged and never block the turn.
func (c *Coordinator) pullCloudDrive(ctx context.Context, cl *cloudLaunch, thread protocol.Thread) error {
	syncer := c.driveSyncer()
	if syncer == nil || cl == nil || cl.exec == nil {
		return nil
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		return nil
	}
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dir := sandboxDriveDir(cl)
	if _, err := syncer.SyncSandboxPull(syncCtx, cl.exec, dir, thread.WorkspaceID, captainID); err != nil {
		log.Printf("cloud: thread %s: pull captain drive %s into %s: %v", thread.ID, captainID, dir, err)
		return err
	}
	return nil
}

// syncCloudDriveTurnEnd runs two-way sync between `/workspace/.drive` and Captain Drive at turn end.
func (c *Coordinator) syncCloudDriveTurnEnd(cl *cloudLaunch, thread protocol.Thread) {
	syncer := c.driveSyncer()
	if syncer == nil || cl == nil || cl.exec == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// Reload latest thread metadata so mid-turn reassignment or visibility changes are respected.
	if c.store != nil {
		if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
			thread = latest
		}
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		return
	}
	dir := sandboxDriveDir(cl)
	if pushed, pulled, err := syncer.SyncSandboxBidirectional(ctx, cl.exec, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread)); err != nil {
		log.Printf("cloud: thread %s: turn-end drive sync %s: %v", thread.ID, captainID, err)
	} else if pushed > 0 || pulled > 0 {
		log.Printf("cloud: thread %s: turn-end drive sync %s (pushed=%d pulled=%d)", thread.ID, captainID, pushed, pulled)
	}
}

// saveCloudDriveBeforeKill pushes any unsaved files in `/workspace/.drive` to Captain Drive before
// a policy kill/reclaim, even when the thread has no git checkout.
func (c *Coordinator) saveCloudDriveBeforeKill(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread) {
	syncer := c.driveSyncer()
	if syncer == nil || tgt == nil {
		return
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		return
	}
	root := sandboxWorkspaceRoot(ctx, tgt)
	if root == "" {
		root = protocol.MachineWorkspaceRoot
	}
	dir := path.Join(root, drive.SandboxDriveDirName)
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if pushed, err := syncer.SyncSandboxPush(syncCtx, tgt, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread)); err != nil {
		log.Printf("cloud: thread %s: pre-reclaim drive sync %s: %v", thread.ID, captainID, err)
	} else if pushed > 0 {
		log.Printf("cloud: thread %s: saved %d Drive artifact(s) to captain %s before sandbox kill", thread.ID, pushed, captainID)
	}
}

// cloudWorkSaver commits uncommitted work as WIP on the thread's own branch and pushes it before
// a policy kill (sandbox.WorkSaver). It never touches the default branch or another branch.
type cloudWorkSaver struct{ c *Coordinator }

func (w cloudWorkSaver) SaveWork(ctx context.Context, st *sandbox.Started, threadID string) (string, string, error) {
	c := w.c
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(thread.ParentThreadID) != "" {
		return "", "", sandbox.ErrProtectedBranch
	}
	rt, ok := c.resolveNode(st.NodeID)
	if !ok {
		return strings.TrimSpace(thread.Branch), "", fmt.Errorf("the sandbox's agent is not connected")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{ID: db.CloudTargetID(thread.WorkspaceID), NodeID: st.NodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		return strings.TrimSpace(thread.Branch), "", err
	}
	// Always flush /workspace/.drive -> Captain Drive first so artifacts survive reclaim even
	// when the sandbox uses local folder sync, has no git repo, or sits on the default branch (TON-222).
	c.saveCloudDriveBeforeKill(ctx, tgt, thread)

	cwd := strings.TrimSpace(sandbox.CheckoutHint(ctx))
	if cwd == "" {
		cwd = strings.TrimSpace(thread.WorktreePath)
	}
	if cwd == "" {
		cwd = strings.TrimSpace(thread.Cwd)
	}
	if cwd != "" {
		if handled, cerr := c.CaptureCloudChanges(ctx, st.NodeID, thread, cwd); handled {
			return "", "", cerr
		}
	}
	branch := strings.TrimSpace(thread.Branch)
	def := "main"
	if thread.ProjectID != "" {
		if p, err := c.store.GetProject(ctx, thread.ProjectID); err == nil && strings.TrimSpace(p.DefaultBranch) != "" {
			def = strings.TrimSpace(p.DefaultBranch)
		}
	}
	if branch == "" || branch == def {
		return branch, "", sandbox.ErrProtectedBranch
	}
	if cwd == "" {
		return branch, "", errors.New("the thread has no checkout in its sandbox")
	}
	argv := sandbox.WIPScript(branch, def, "saved before the cloud sandbox ended")
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: argv[0], Args: argv[1:], Cwd: cwd, Env: map[string]string{"GIT_TERMINAL_PROMPT": "0"}, Timeout: 80 * time.Second})
	if err != nil {
		return branch, "", err
	}
	switch {
	case res.ExitCode == 3:
		return branch, "", sandbox.ErrProtectedBranch
	case res.ExitCode != 0:
		return branch, "", errors.New(execFailure(res))
	}
	out := strings.TrimSpace(res.Stdout)
	if commit, ok := strings.CutPrefix(out, "pushed "); ok {
		return branch, strings.TrimSpace(commit), nil
	}
	return branch, "", nil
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
		auth := c.cloneAuth(ctx, job.WorkspaceID, proj.RepoURL)
		line, _ := describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, err, auth, true)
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
	if repoEnv := c.projectEnvRepo(ctx, &proj); repoEnv != nil && strings.TrimSpace(repoEnv.Scripts.Initialize) != "" {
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

// projectEnvSpec is the project's environment spec (nil when it has none).
func (c *Coordinator) projectEnvSpec(ctx context.Context, proj *protocol.Project) *machines.EnvironmentSpec {
	if proj == nil {
		return nil
	}
	es, ok := c.store.(CloudEnvironmentStore)
	if !ok {
		return nil
	}
	env, err := es.GetEnvironmentByProject(ctx, proj.ID)
	if err != nil {
		return nil
	}
	spec := env.Spec
	return &spec
}

// projectEnvRepo is the environment's entry for the project's primary repository.
func (c *Coordinator) projectEnvRepo(ctx context.Context, proj *protocol.Project) *machines.EnvironmentRepo {
	spec := c.projectEnvSpec(ctx, proj)
	if spec == nil || proj == nil {
		return nil
	}
	want := protocol.NormalizeRepoRemote(proj.RepoURL)
	for i := range spec.Repositories {
		if want == "" || protocol.NormalizeRepoRemote(spec.Repositories[i].URL) == want {
			r := spec.Repositories[i]
			return &r
		}
	}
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
	if row.ThreadID != owner.ID {
		return fmt.Errorf("%w: sandbox %s serves another thread", ErrNodeNotAllowed, sbID)
	}
	return nil
}

// cloudServiceMust is the cloud service (only called after openCloud checked it).
func (c *Coordinator) cloudServiceMust() *sandbox.Service {
	svc, _ := c.cloudService()
	return svc
}

// cloudServerBase is the base URL agents in a sandbox reach the server at.
func (c *Coordinator) cloudServerBase() string {
	if svc, _ := c.cloudService(); svc != nil {
		if b := svc.ServerBaseURL(); b != "" {
			return b
		}
	}
	return c.machineServerBase()
}

// runningSandboxNode is the node of the thread's running sandbox ("" when none is running).
func (c *Coordinator) runningSandboxNode(ctx context.Context, threadID string) string {
	svc, _ := c.cloudService()
	if svc == nil {
		return ""
	}
	row, err := svc.LiveThreadSandbox(ctx, threadID)
	if err != nil || row.State != protocol.CloudSandboxRunning {
		return ""
	}
	return sandbox.NodeIDFor(row.ID)
}

// isCloudThreadTarget reports whether a thread points at its workspace's cloud target.
func isCloudThreadTarget(th protocol.Thread) bool { return db.IsCloudTargetID(th.TargetID) }
