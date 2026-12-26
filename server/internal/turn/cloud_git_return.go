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

// Git work that a person brought into the cloud goes back to their device with the thread, in a new worktree (TON-372). Their own
// folder there stays exactly as it is.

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
	detail := "The newest work in the sandbox couldn't be saved: " + why
	if c.hasLiveSandbox(ctx, thread.ID) {
		detail += ". The sandbox is kept with it"
	}
	c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepError, "Cloud work not brought back", detail)
}

// ranAfter is how long the thread's sandbox ran after its work was stored at saved, when that is more than a save and the
// pause behind it take. Programs go on without a turn, so there may be newer work in it.
func (c *Coordinator) ranAfter(ctx context.Context, threadID string, saved *time.Time) time.Duration {
	live, ok := c.store.(liveSandboxStore)
	if !ok || saved == nil {
		return 0
	}
	r, err := live.GetLiveThreadSandbox(ctx, threadID)
	if err != nil {
		return 0
	}
	until := time.Now()
	if r.PausedAt != nil {
		until = *r.PausedAt
	}
	if ran := until.Sub(*saved); ran > db.CloudSaveTime {
		return ran
	}
	return 0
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
	saved, err := blobs.Get(ctx, row.HandoffBlobKey)
	if err != nil {
		return later("the saved work couldn't be read. Download it from the Cloud menu", fmt.Errorf("read the saved work: %w", err))
	}
	defer saved.Close()
	at, err := target.ReturnGitWork(ctx, live, target.GitWorkReturn{Repo: repo, Work: saved, Branch: thread.Branch})
	if err != nil {
		return later("couldn't write the work on "+name+". Download it from the Cloud menu", err)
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
	if _, err := ss.UpsertCloudThreadSync(ctx, row); err != nil {
		return nil, false, err
	}
	detail := "in a new worktree on " + name + ", branch " + at.Branch
	if saved := row.HandoffAt; saved != nil {
		detail += ", as saved " + formatAge(time.Since(*saved)) + " ago"
	}
	if ran := c.ranAfter(ctx, thread.ID, row.HandoffAt); ran > 0 {
		detail += ". The sandbox ran on for " + formatAge(ran) + " after that, and it is kept with anything newer"
	}
	if left := notCopiedText(row.HandoffSummary); left != "" {
		detail += ". Still only in the sandbox: " + left
	}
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
		return &codeMissingError{line: line + ": the newest work in the sandbox couldn't be saved. " + why, fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutLocalWork}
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
	ws.effectiveCwd = firstNonEmptyStr(strings.TrimSpace(thread.WorktreePath), ws.effectiveCwd)
	return true
}
