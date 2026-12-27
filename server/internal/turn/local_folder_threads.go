package turn

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PlaceProblem is Project.PlaceProblem for a thread that exists. One of a local folder (TON-534) may work somewhere else since
// before that was the rule, or since its project had an address. It goes on there until it ends: in the cloud, or on the
// computer where its last session was. Nothing of the folder is taken along any more (folderStaysAway).
func (c *Coordinator) PlaceProblem(ctx context.Context, thread protocol.Thread, proj protocol.Project, tgt protocol.ExecutionTarget) string {
	why := proj.PlaceProblem(tgt)
	if why == "" || !proj.LocalFolder {
		return why
	}
	for _, id := range []string{thread.ID, strings.TrimSpace(thread.ParentThreadID)} {
		if id != "" && c.worksThere(ctx, id, tgt) {
			return ""
		}
	}
	return why
}

// startsAgain: the thread can go on in a new sandbox, because its files are on the server already, or a person let it start
// without them. One whose folder still waits for its upload can't: it would take the folder along now.
func (c *Coordinator) startsAgain(ctx context.Context, threadID string) bool {
	ss, ok := c.store.(CloudSyncStore)
	if !ok {
		return false
	}
	row, err := cloudThreadSync(ctx, ss, threadID)
	return err == nil && !row.HandoffPending && (row.Mode == "folder" && row.BaseBlobKey != "" || row.Mode == cloudModeEmpty)
}

// OnlyKeptSandbox: a thread of a local folder goes on in the sandbox that it has and gets no new one (sandbox.StartRequest.OnlyKept).
func (c *Coordinator) OnlyKeptSandbox(ctx context.Context, threadID string, proj protocol.Project) bool {
	return proj.LocalFolder && !c.startsAgain(ctx, threadID)
}

// folderStaysAway: the thread asked for its folder, and the folder may not leave its computer any more (TON-576). What is in the
// kept sandbox stays as it is: nothing is uploaded, and no copy from the server is unpacked there.
func folderStaysAway(proj *protocol.Project, row db.CloudThreadSyncRow) bool {
	return row.HandoffPending && proj != nil && proj.LocalFolder
}

// stayAsItIs lets the turn go on where the thread works in its kept sandbox, which never got the folder.
func (in *cloudInjector) stayAsItIs(ctx context.Context, sandboxRoot string) {
	const why = "the folder stays on its computer"
	owner, rep := in.ownerThread(), in.cl.rep
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepSkipped, "skipped: "+why, "", "")
	rep.setNoCode(why)
	in.root = sandboxRoot
	if cwd := strings.TrimSpace(owner.Cwd); inFolder(cwd, sandboxRoot) && cloudDirExists(ctx, in.cl.exec, cwd) {
		in.root = cwd
	}
	if wt := strings.TrimSpace(owner.WorktreePath); cloudDirExists(ctx, in.cl.exec, wt) {
		in.worktree = wt
	}
	in.codeNote = folderNotHere(*in.cl.project)
}

// folderNotHere is what the agent reads about it.
func folderNotHere(proj protocol.Project) string {
	return "The folder of " + projectName(proj) + " is not in this sandbox and can't be copied here. The files here are from this thread. When you need others from the folder, tell the user."
}

// refusePlace ends a turn that can't run where its thread is. Sending the message again gives the same answer, so an older
// failure on the thread, which offers that, goes away.
func (c *Coordinator) refusePlace(l turnLaunch, why string) {
	(&checkoutReporter{c: c, thread: l.thread}).clearStaleFailure()
	c.failLaunch(l, protocol.ErrCodeProjectPlace, errors.New(why))
}

// worksThere: only what is known counts.
func (c *Coordinator) worksThere(ctx context.Context, threadID string, tgt protocol.ExecutionTarget) bool {
	if isCloudTarget(tgt) {
		if c.startsAgain(ctx, threadID) {
			return true
		}
		live, ok := c.store.(liveSandboxStore)
		if !ok {
			return false
		}
		_, err := live.GetLiveThreadSandbox(ctx, threadID)
		return err == nil
	}
	origins, ok := c.store.(SessionOriginStore)
	if !ok {
		return false
	}
	last, err := origins.GetThreadSessionOrigin(ctx, threadID)
	return err == nil && last != nil && last.TargetID == tgt.ID
}
