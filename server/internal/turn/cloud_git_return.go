package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Git work that a person brought into the cloud goes back to their device with the thread (TON-372): into the folder it left when
// everything about it is certain, else into a new worktree, and then their folder stays exactly as it is.

// keepLeft remembers what left the device, on which branch, and which one it gets in the cloud. The bundle of the thread's newest work takes the place of
// HandoffBlobKey later.
func keepLeft(row *db.CloudThreadSyncRow, pull *cloudsync.PullResult, branch, inCloud string) {
	row.BaseBlobKey, row.BaseSHA256, row.BaseSummary, row.BaseUploadedAt = pull.BlobKey, pull.ArchiveSHA256, pull.Summary, row.HandoffAt
	row.BaseSummary.Branch, row.BaseSummary.CloudBranch = branch, inCloud
	row.BaseSourceTargetID, row.BaseSourceDeviceName, row.BaseSourcePath = row.HandoffSourceTargetID, row.HandoffSourceDeviceName, row.HandoffSourcePath
}

// branchOnDevice is the branch that is checked out in the folder local work comes from, "" when nobody can say it.
func (c *Coordinator) branchOnDevice(ctx context.Context, device node.CloudSyncRuntime, tgt protocol.ExecutionTarget, row db.CloudThreadSyncRow) string {
	rt, ok := device.(node.NodeRuntime)
	if !ok {
		return ""
	}
	live, err := rt.Target(tgt)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	head, err := target.Git(live).GitHead(ctx, row.HandoffSourcePath)
	if err != nil {
		return ""
	}
	return head.Branch
}

// whyNotBackInto says why the work can't go into the folder it left ("" = it can, as far as anybody can say without changing
// it). Anything that isn't known is a reason.
func (c *Coordinator) whyNotBackInto(ctx context.Context, device node.CloudSyncRuntime, row db.CloudThreadSyncRow, thread protocol.Thread) string {
	left, now := row.BaseSummary, row.HandoffSummary
	switch {
	case row.BaseBlobKey == "" || left.ManifestHash == "" || left.Branch == "" || row.BaseSourcePath != row.HandoffSourcePath || row.BaseSourceTargetID != row.HandoffSourceTargetID:
		return "it isn't known what left it"
	case len(left.Skipped)+left.Secrets+len(now.Skipped)+now.Secrets+now.LeftOutCount > 0:
		return "some files weren't copied"
	case now.Elsewhere:
		return "the work in the cloud went on on another branch"
	case !c.savedLast(ctx, thread.ID, row.HandoffAt):
		return "the sandbox may have newer work than the last save"
	case !c.nobodyWorksIn(ctx, thread, row.BaseSourceTargetID, row.BaseSourcePath):
		return "another thread works in it"
	case left.NotNewest != "":
		return "the last try to put it there wasn't finished"
	case !canGiveBack(device):
		return "ton618 there needs an update for that"
	}
	// The device packs its folder again by the same rules. Any other answer, also none, is a changed folder.
	is, err := cloudsync.LookAtGit(ctx, device.CloudSync, cloudsync.Request{Dir: row.BaseSourcePath, Branch: left.Branch, Base: left.Base, Limits: cloudsync.Policy()})
	if err != nil || is.ManifestHash != left.ManifestHash {
		return "it has changed since"
	}
	return ""
}

func canGiveBack(device node.CloudSyncRuntime) bool {
	rt, ok := device.(node.NodeRuntime)
	return ok && deviceNeedsUpdate(device) == "" && node.HasCapability(rt.Info(), node.CapabilityGitReturn)
}

// errReturnUnsure: nobody can say whether the work is in the folder it left.
var errReturnUnsure = errors.New("the return into the original folder has no certain end")

// noteNotNewest marks what is stored of the thread's work as older than the work in the sandbox. The next copy that is stored
// has no mark.
func noteNotNewest(ctx context.Context, ss CloudSyncStore, row db.CloudThreadSyncRow, why string) error {
	switch {
	case row.Mode == "folder" && row.ChangesetBlobKey != "":
		row.ChangesetSummary.NotNewest = why
	case row.Mode != "folder" && row.HandoffBlobKey != "":
		row.HandoffSummary.NotNewest = why
	default:
		return nil
	}
	return storeSync(ctx, ss, row)
}

// notNewest is why what is stored isn't the thread's newest work ("" = it is).
func notNewest(row db.CloudThreadSyncRow) string {
	if row.Mode == "folder" {
		return row.ChangesetSummary.NotNewest
	}
	return row.HandoffSummary.NotNewest
}

// CloudWorkStays is for a thread that moved to a device although its sandbox's work couldn't be saved: nothing is brought
// there, also not later, because what is stored is older. The thread says so, and the sandbox is kept with the work.
func (c *Coordinator) CloudWorkStays(ctx context.Context, thread protocol.Thread) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // the time for the save may be over
	defer cancel()
	why := "it couldn't be copied"
	ss, _, _, ok := c.cloudSyncReady()
	if !ok {
		return nil
	}
	row, err := cloudThreadSync(ctx, ss, thread.ID)
	if err == nil && row.Mode != "folder" && !row.GitImported {
		return nil // it has no such work
	}
	if err == nil && notNewest(row) == "" {
		err = noteNotNewest(ctx, ss, row, why)
	}
	c.sayNotBack(ctx, thread, thread.TargetID, firstNonEmptyStr(notNewest(row), why))
	return err
}

// sayNotBack shows on the thread why its cloud work doesn't come to the device.
func (c *Coordinator) sayNotBack(ctx context.Context, thread protocol.Thread, targetID, why string) {
	tgt, _ := c.store.GetTarget(ctx, targetID)
	if why == cloudsync.AllUndone {
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepSkipped, "No cloud work to bring back", "Everything was undone in the sandbox")
		return
	}
	open := withoutNames(why)
	detail := "The newest work in the sandbox couldn't be saved: " + open
	if open != why && c.noteInHistory(ctx, thread.ID, protocol.CloudEventWIPFailed, map[string]any{"branch": thread.Branch, "error": why}) {
		detail += inHistory
	}
	if c.hasLiveSandbox(ctx, thread.ID) {
		detail += ". The sandbox is kept with it"
	}
	c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepError, "Cloud work not brought back", detail)
}

// ranSince is how long r ran after its work was stored at saved, when that is more than a save and the pause behind it take, or
// a wake came later. Programs go on without a turn, so there may be newer work in it.
func ranSince(r db.CloudSandboxRow, saved time.Time) time.Duration {
	until := time.Now()
	if r.PausedAt != nil {
		until = *r.PausedAt
	}
	ran := max(until.Sub(saved), time.Second)
	if r.LastRunningAt != nil && r.LastRunningAt.After(saved) || ran > db.CloudSaveTime {
		return ran
	}
	return 0
}

// newerWork is how long the sandbox ran after the last save (0 = not longer than for the save). known is false when nobody can
// say it.
func (c *Coordinator) newerWork(ctx context.Context, threadID string, saved *time.Time) (ran time.Duration, known bool) {
	live, ok := c.store.(liveSandboxStore)
	if !ok || saved == nil {
		return 0, false
	}
	r, err := live.GetLiveThreadSandbox(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return 0, true // it has ended: only what was saved is left
	}
	if err != nil {
		return 0, false
	}
	return ranSince(r, *saved), true
}

// savedLast reports that nothing can be newer than what was stored at saved. Not known is a no.
func (c *Coordinator) savedLast(ctx context.Context, threadID string, saved *time.Time) bool {
	ran, known := c.newerWork(ctx, threadID, saved)
	return known && ran == 0
}

// nobodyWorksIn reports that no other thread's agent runs in the folder. Not known is a no.
func (c *Coordinator) nobodyWorksIn(ctx context.Context, thread protocol.Thread, targetID, dir string) bool {
	in, ok := c.store.(interface {
		ListThreadIDsInDir(ctx context.Context, workspaceID, targetID, dir string) ([]string, error)
	})
	if !ok {
		return false
	}
	ids, err := in.ListThreadIDsInDir(ctx, thread.WorkspaceID, targetID, dir)
	if err != nil {
		return false
	}
	for _, id := range ids {
		if id == thread.ID {
			continue
		}
		if other, err := c.store.GetThread(ctx, id); err != nil || other.Status == protocol.ThreadStatusRunning || c.ActiveTurnID(id) != "" {
			return false
		}
	}
	return true
}

// storeSync stores row also when the time for a save has run out.
func storeSync(ctx context.Context, ss CloudSyncStore, row db.CloudThreadSyncRow) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := ss.UpsertCloudThreadSync(ctx, row)
	return err
}

// gitWorkToReturn reports whether the thread has Git work in the cloud's store that belongs on its device.
func gitWorkToReturn(row db.CloudThreadSyncRow) bool {
	return row.Mode == "git_overlay" && row.GitImported && row.HandoffBlobKey != ""
}

// returnGitWork brings the thread's work to repo, the project's checkout on the device, and points the thread at where it is
// now. A device that is offline or has no checkout yet gets it at the thread's next turn there. The thread is as it is stored.
func (c *Coordinator) returnGitWork(ctx context.Context, ss CloudSyncStore, blobs blobstore.Store, row db.CloudThreadSyncRow, thread protocol.Thread, actorUserID, targetID, repo string) (*protocol.CloudApplyResult, bool, error) {
	later := func(detail string, err error) (*protocol.CloudApplyResult, bool, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second) // the time for it may be what ran out
		defer cancel()
		row.PendingReturnTargetID = targetID
		if _, serr := ss.UpsertCloudThreadSync(ctx, row); serr != nil {
			err = errors.Join(err, serr)
		}
		tgt, _ := c.store.GetTarget(ctx, targetID)
		status := protocol.CheckoutStepSkipped
		if err != nil {
			status = protocol.CheckoutStepError
		}
		c.publishApplyCheckoutStatus(thread, tgt, status, "Cloud work not back yet", detail)
		return nil, false, err
	}
	if why := notNewest(row); why != "" { // an older state would look like the work
		c.sayNotBack(ctx, thread, targetID, why)
		return nil, false, nil
	}
	device, tgt, online := c.resolveDeviceSyncNode(ctx, thread, actorUserID, targetID)
	name := firstNonEmptyStr(strings.TrimSpace(tgt.Name), "the device")
	if !online {
		return later("waiting for "+name, nil)
	}
	if targetID == row.HandoffSourceTargetID && row.HandoffSourcePath != "" {
		repo = row.HandoffSourcePath
	}
	if strings.TrimSpace(repo) == "" {
		return later("it comes with the next message, once the project is on "+name, nil)
	}
	rt, ok := device.(node.NodeRuntime)
	if !ok {
		return later("waiting for "+name, nil)
	}
	live, err := rt.Target(tgt)
	if err != nil {
		return later("waiting for "+name, err)
	}
	unlock := c.checkouts.locks.lock("return\x00" + targetID + "\x00" + repo) // one return at a time looks at a folder and writes into it
	defer unlock()
	at, stayed, kept, back := target.GitWorkReturned{}, "", "", false
	if targetID == row.HandoffSourceTargetID && row.HandoffSourcePath != "" {
		if stayed = c.whyNotBackInto(ctx, device, row, thread); stayed == "" {
			end := cloudsync.GiveBack(ctx, device.CloudSync, blobs, row.HandoffBlobKey, row.BaseBlobKey,
				cloudsync.Request{Dir: repo, Branch: row.BaseSummary.Branch, Deleted: row.HandoffSummary.Deleted, Limits: cloudsync.Policy()})
			if end.Unsure != "" { // both bundles stay, and the next try doesn't touch the folder
				row.BaseSummary.NotNewest = end.Unsure
				return later("it isn't certain that it is in "+repo+" on "+name+": "+end.Unsure+". The next try brings it in a new worktree", errReturnUnsure)
			}
			stayed, kept, back = end.Stayed, end.Kept, end.Stayed == ""
		}
	}
	if back {
		at.Branch = row.BaseSummary.Branch
		// It is there, whatever time the caller has left: the thread has to say so.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		ctx = c
	} else {
		saved, err := blobs.Get(ctx, row.HandoffBlobKey)
		if err != nil {
			return later("the saved work couldn't be read. Download it from the Cloud menu", fmt.Errorf("read the saved work: %w", err))
		}
		defer saved.Close()
		if at, err = target.ReturnGitWork(ctx, live, target.GitWorkReturn{Repo: repo, Work: saved, Branch: firstNonEmptyStr(row.HandoffSummary.Branch, thread.Branch)}); err != nil {
			return later("couldn't write the work on "+name+". Download it from the Cloud menu", err)
		}
	}

	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil {
		return later("the work is on "+name+", but the thread couldn't be moved to it", err)
	}
	latest.Branch, latest.WorktreePath = at.Branch, at.Worktree
	if targetID == row.HandoffSourceTargetID || thread.Cwd == "" {
		latest.Cwd = repo
	}
	if _, err := c.store.UpdateThread(ctx, latest); err != nil {
		return later("the work is on "+name+", but the thread couldn't be moved to it", err)
	}
	now := time.Now().UTC()
	res := protocol.CloudApplyResult{Files: row.HandoffSummary.Files, TargetID: targetID, TargetName: name, AppliedAt: now.Format(time.RFC3339)}
	row.ChangesetAppliedAt, row.ChangesetApplyResult, row.PendingReturnTargetID = &now, &res, ""
	row.GitImported = false                        // it lives on the device now: the next sandbox gets what the person brings then
	row.HandoffBlobKey, row.HandoffSHA256 = "", "" // and never this state again, also when the device is offline then
	if row.BaseSummary.NotNewest == "" {           // else what left stays on the server until its date: a return into the folder wasn't finished
		row.BaseBlobKey, row.BaseSHA256, row.BaseSummary = "", "", cloudsync.Summary{}
	}
	if _, err := ss.UpsertCloudThreadSync(ctx, row); err != nil {
		return nil, false, err
	}
	detail := "in " + repo + " on " + name + ", branch " + at.Branch
	if at.Worktree != "" {
		detail = "in a new worktree on " + name + ", branch " + at.Branch
	}
	if saved := row.HandoffAt; saved != nil {
		detail += ", as saved " + formatAge(time.Since(*saved)) + " ago"
	}
	if stayed != "" {
		detail += ". The folder it left stays as it is: " + stayed
	}
	if kept != "" {
		what := "The files it replaced or deleted there"
		if stayed != "" {
			what = "New files that were in it for a moment"
		}
		detail += ". " + what + " are in " + kept + ". They stay until you delete that folder"
	}
	if ran, _ := c.newerWork(ctx, thread.ID, row.HandoffAt); ran > 0 {
		detail += ". The sandbox ran on for " + formatAge(ran) + " after that, and it is kept with anything newer"
	}
	detail += c.stillInSandbox(ctx, thread.ID, at.Branch, row.HandoffSummary)
	c.publishApplyCheckoutStatus(latest, tgt, protocol.CheckoutStepCompleted, "Cloud work is back", detail)
	c.broadcastThreadSnapshot(ctx, thread.ID)
	return &res, true, nil
}

// returnPendingGitWork does it for a turn, before a worktree is made for the thread's branch: that one would lack the work.
// It returns the reason when the work can't come back, and then the turn must not start without it.
func (c *Coordinator) returnPendingGitWork(ctx context.Context, thread *protocol.Thread, actorUserID string, tgtCfg protocol.ExecutionTarget, repo string) error {
	ss, blobs, _, ok := c.cloudSyncReady()
	if !ok {
		return nil
	}
	row, err := cloudThreadSync(ctx, ss, thread.ID)
	if err != nil {
		return err
	}
	if row.PendingReturnTargetID != tgtCfg.ID || !gitWorkToReturn(row) {
		return nil
	}
	line := "Couldn't bring the cloud work back to " + firstNonEmptyStr(strings.TrimSpace(tgtCfg.Name), "the device")
	if why := notNewest(row); why == cloudsync.AllUndone {
		row.PendingReturnTargetID = "" // there is nothing to wait for
		return storeSync(ctx, ss, row)
	} else if why != "" {
		return &codeMissingError{line: line + ": the newest work in the sandbox couldn't be saved. " + withoutNames(why), fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutLocalWork}
	}
	if _, done, err := c.returnGitWork(ctx, ss, blobs, row, *thread, actorUserID, tgtCfg.ID, repo); err != nil || !done {
		log.Printf("cloud sync: thread %s: bring its work back to %s: %s", thread.ID, tgtCfg.ID, errkind.Of(err))
		return &codeMissingError{line: safeSyncStepError(line, err), fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutLocalWork}
	}
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
		*thread = latest
	}
	return nil
}

// returnBotWork is returnPendingGitWork for a workstream: it works in the worktree then, like a thread. It returns false after
// ending a turn that must not start without the work.
func (c *Coordinator) returnBotWork(ctx context.Context, l turnLaunch, thread *protocol.Thread, ws *launchWorkspace) bool {
	if ws.botCheckout.path == "" {
		return true
	}
	if err := c.returnPendingGitWork(ctx, thread, TurnActingUser(*thread, l.input.UserID), l.tgtCfg, ws.botCheckout.path); err != nil {
		c.failMissingCode(l, c.newCheckoutReporter(*thread, protocol.Project{ID: thread.ProjectID}, l.tgtCfg), err)
		return false
	}
	// Changes of a copied folder wait for the device too. They go to the project, never to the workstream's own folder.
	c.maybeApplyPendingCloudChanges(ctx, *thread, TurnActingUser(*thread, l.input.UserID), l.tgtCfg, ws.botCheckout.path)
	ws.effectiveCwd = firstNonEmptyStr(namedFolder(*thread), ws.effectiveCwd)
	return true
}
