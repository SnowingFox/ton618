package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Continue in cloud (TON-203, docs/cloud/CONTRACT.md). A thread whose target is the workspace's
// cloud target (kind "cloud") runs in a cloud sandbox: the turn gate below resumes the thread's
// live sandbox or starts one (from the repo's snapshot when there is one), waits for the agent
// inside (node "sandbox-<id>"), runs the ordered injection steps, and holds the sandbox for the
// turn. The sandbox is stateless: everything it needs is injected on every start, and nothing
// should live only there (the branch is pushed at the end of each turn; a WIP commit is pushed before
// a policy end, and a used sandbox is paused and kept until its date, TON-362).

// CloudRepoInfoFunc describes a project's primary repository for snapshot decisions (the API
// layer knows environments and lockfiles).
type CloudRepoInfoFunc func(ctx context.Context, proj protocol.Project) sandbox.RepoInfo

// CloudSandboxStore is the slice of *db.DB the cloud gate uses besides Store.
type CloudSandboxStore interface {
	SetTurnSandboxRequestID(ctx context.Context, turnID, requestID string) error
}

// CloudPushNote is the agent wording for cloud threads.
const CloudPushNote = "## Cloud sandbox\nThis thread runs in a temporary cloud sandbox. When it goes idle it is paused, which stops every process, and the next message wakes it. After some days without a message it is deleted, and the next one starts fresh from the repository. Commit and push your work to this thread's branch before you finish a turn; anything not pushed can be lost. For renders, screenshots, and reports that should survive sandbox reclaim, upload them with `ton drive put` (or save them in `/workspace/.drive`, which syncs automatically with Captain Drive at turn end and before reclaim) and embed their `/api/drive/...` links."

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

// SetCloud wires the cloud sandbox service (nil = Cloud off) and the project repo describer.
func (c *Coordinator) SetCloud(svc *sandbox.Service, repoInfo CloudRepoInfoFunc) {
	c.cfgMu.Lock()
	c.cloud = svc
	c.cloudRepoInfo = repoInfo
	c.cfgMu.Unlock()
	if svc != nil {
		svc.SetWorkSaver(cloudWorkSaver{c: c})
		svc.SetTurnEnder(cloudTurnEnder{c: c})
		svc.SetSetupRunner(cloudSetupRunner{c: c})
	}
}

// SetSetupSync wires what brings a project's environment up to its .ton618/setup.json before a cloud turn reads it (TON-610).
func (c *Coordinator) SetSetupSync(sync func(ctx context.Context, proj protocol.Project)) {
	c.cfgMu.Lock()
	c.setupSync = sync
	c.cfgMu.Unlock()
}

func (c *Coordinator) syncSetup(ctx context.Context, proj protocol.Project) {
	c.cfgMu.RLock()
	sync := c.setupSync
	c.cfgMu.RUnlock()
	if sync != nil {
		sync(ctx, proj)
	}
}

func (c *Coordinator) cloudService() (*sandbox.Service, CloudRepoInfoFunc) {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.cloud, c.cloudRepoInfo
}

// cloudOff reports whether Cloud is off here, or for one of these people. "" is a thread or turn from before people were
// recorded; the other one decides then.
func cloudOff(svc *sandbox.Service, people ...string) bool {
	if svc == nil || !svc.Enabled() {
		return true
	}
	known := false
	for _, id := range people {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if known = true; !svc.Allows(id) {
			return true
		}
	}
	return !known && !svc.Allows("")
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
	vars    map[string]string // the project's variables
	repo    sandbox.RepoInfo
	// After injection: the project checkout (/workspace/<name>), the thread's worktree, and
	// why there is no code when there is none (TON-209; the agent brief says it).
	repoPath string
	worktree string
	codeNote string
	codeCame bool // see cloudInjector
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
		return strings.TrimPrefix(msg, sandbox.ErrOutOfCredits.Error()+": ")
	case protocol.CloudErrKeptLimitReached:
		return strings.TrimPrefix(msg, sandbox.ErrKeptLimit.Error()+": ")
	case protocol.CloudErrLimitReached, protocol.CloudErrWorkElsewhere, protocol.CloudErrPlanSize:
		return msg
	case protocol.CloudErrFull:
		return "Cloud has no room for this sandbox right now. Try again later"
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
	if cloudOff(svc, owner.CreatedByUserID, TurnActingUser(thread, l.input.UserID)) {
		c.failLaunch(l, protocol.CloudErrUnavailable, errors.New("Cloud is not enabled on this server"))
		return nil, false
	}
	var proj *protocol.Project
	var vars map[string]string
	if owner.ProjectID != "" {
		var verr error
		if proj, vars, verr = c.loadProjectVariables(ctx, owner.ProjectID); ctx.Err() != nil {
			c.failLaunch(l, "", nil)
			return nil, false
		} else if verr != nil {
			c.failLaunch(l, "start_turn_failed", verr) // before a sandbox starts
			return nil, false
		}
	}
	if proj != nil {
		if why := c.PlaceProblem(ctx, owner, *proj, tgtCfg); why != "" { // before anything is uploaded
			c.refusePlace(l, why)
			return nil, false
		}
	}
	if proj != nil {
		c.syncSetup(ctx, *proj)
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
	folder := c.cloudThreadWorksOnFolder(ctx, owner.ID)
	var rep *checkoutReporter
	if proj != nil {
		rep = c.newCheckoutReporter(thread, *proj, tgtCfg)
		rep.fixUserID = gitperson.From(ctx)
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
	req := sandbox.StartRequest{
		WorkspaceID: owner.WorkspaceID, OwnerUserID: firstNonEmptyStr(owner.CreatedByUserID, l.turnRecord.UserID),
		ThreadID: owner.ID, ProjectID: owner.ProjectID, TurnID: turnID, Kind: protocol.CloudSandboxKindThread, Size: size,
		Repo: repo.Repo, Branch: strings.TrimSpace(owner.Branch), DefaultBranch: repo.DefaultBranch, NoSnapshot: !repo.Enabled,
		WaitThread: thread.ID, Progress: emit, Waits: true, OnlyKept: proj != nil && c.OnlyKeptSandbox(ctx, owner.ID, *proj),
	}
	ensure := func() (err error) {
		st, err = svc.Ensure(ctx, req)
		return err
	}
	for attempt := 0; attempt < 3; attempt++ {
		err = ensure()
		if full := sandbox.FullPlace(err); full != nil && ctx.Err() == nil {
			err = c.waitForPlace(ctx, l, rep, svc, req, full, ensure)
		}
		if err != nil {
			break
		}
		if isSide {
			release, err = svc.HoldSideChecked(context.Background(), st, l.turnRecord.ID, l.turnRecord.ID)
		} else {
			release, err = svc.HoldChecked(context.Background(), st, l.turnRecord.ID, l.turnRecord.ID)
		}
		if err == nil {
			// Its thread may have a place in the line from before a restart, and got its sandbox at once. From here on an agent may
			// work, so the next restart must not start this turn again.
			if err = svc.LeavePlace(context.WithoutCancel(ctx), thread.ID, ""); err != nil {
				release(context.WithoutCancel(ctx))
				break
			}
			l.m.storesMessages.Store(false) // before this it may have to wait (again)
			break
		}
		if errors.Is(err, db.ErrCloudPublishing) && ctx.Err() == nil && time.Since(t0) < publishWait {
			attempt-- // the server saves the work there. It takes seconds
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		if !errors.Is(err, db.ErrConflict) || ctx.Err() != nil {
			break
		}
		// The sandbox paused or ended between Ensure and HoldChecked; ensure again.
	}
	res.addSpan("cloud.ensure", t0, err, map[string]any{"threadId": thread.ID, "ownerThreadId": owner.ID})
	if err != nil {
		if ctx.Err() != nil {
			rep.cancelled()
			c.failLaunch(l, "", nil)
			return nil, false
		}
		if errors.Is(err, sandbox.ErrNoneKept) {
			rep.cancelled() // the thread is where it was before this turn
			c.refusePlace(l, proj.PlaceProblem(tgtCfg))
			return nil, false
		}
		var denied *gitAccessError
		if errors.As(err, &denied) { // whoever sent it lost access during the wait
			rep.fail(denied.message, denied.fix)
			c.failLaunch(l, ErrorCodeCheckoutFailed, denied)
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
		rep.fail(line, "")
		rep.saveOnTurn(l.turnRecord.ID)
		c.failLaunch(l, cloudGateCode(err), errors.New(line))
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
		for _, s := range svc.ServiceSummaries(owner.WorkspaceID) {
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
			if st.ImageLeftOut {
				detail += " · default image: " + firstNonEmptyStr(st.ImageError, "no free service can start the project's own")
			}
			// From a snapshot, the snapshot step right after names it; this row says where it runs.
			rep.cloudStep(protocol.CheckoutStepSandboxStart, "Start sandbox", protocol.CheckoutStepCompleted, detail, "", "")
		}
		if st.Reused {
			// A later turn on the running sandbox: say so instead of a start that didn't happen,
			// and advertise the upcoming workspace check so the header never stalls blank.
			rep.cloudStep(protocol.CheckoutStepSandboxReuse, "Use running sandbox", protocol.CheckoutStepCompleted, shortSandboxID(st.Row.ID), "", "Checking workspace")
		}
		c.reportSnapshotStep(rep, st, repo, folder, svc)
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
		line := "The cloud sandbox's agent is not connected"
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
	cl := &cloudLaunch{started: st, release: release, tgtCfg: cfg, exec: built, rep: rep, project: proj, vars: vars, repo: repo, reused: st.Reused,
		isSide: isSide, owner: owner, branch: strings.TrimSpace(owner.Branch)}
	if proj != nil && repo.Repo != "" && repo.Enabled && !st.Reused && !folder {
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

// reportSnapshotStep is the snapshot line after the start (TON-209): "Restore snapshot <name>
// · a1b2c3d · 1.2 GB · 2d old", "No snapshot yet · building one in the background", "Snapshot
// unavailable (404) · set up from scratch", or why snapshots don't apply.
func (c *Coordinator) reportSnapshotStep(rep *checkoutReporter, st *sandbox.Started, repo sandbox.RepoInfo, folder bool, svc *sandbox.Service) {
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
	case folder:
		rep.cloudStep(id, "Snapshot", protocol.CheckoutStepSkipped, "skipped: this thread works on a copied folder", "", "")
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

// runningSandboxNode is the node of the thread's running sandbox ("" when none is running, or only because of a copy).
func (c *Coordinator) runningSandboxNode(ctx context.Context, threadID string) string {
	svc, _ := c.cloudService()
	if svc == nil {
		return ""
	}
	row, err := svc.LiveThreadSandbox(ctx, threadID)
	if err != nil || row.ShownState() != protocol.CloudSandboxRunning {
		return ""
	}
	return sandbox.NodeIDFor(row.ID)
}

// isCloudThreadTarget reports whether a thread points at its workspace's cloud target.
func isCloudThreadTarget(th protocol.Thread) bool { return db.IsCloudTargetID(th.TargetID) }
