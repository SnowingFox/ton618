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

// Git work that a person brought into the cloud goes back to their device with the thread (TON-372): into the folder it left
// when nothing changed there since, else into a new worktree.

// keepLeftBundle remembers what left the device. The bundle of the thread's newest work replaces HandoffBlobKey later.
func keepLeftBundle(row *db.CloudThreadSyncRow, pull *cloudsync.PullResult) {
	row.BaseBlobKey, row.BaseSHA256, row.BaseSummary, row.BaseUploadedAt = pull.BlobKey, pull.ArchiveSHA256, pull.Summary, row.HandoffAt
	row.BaseSourceTargetID, row.BaseSourceDeviceName, row.BaseSourcePath = row.HandoffSourceTargetID, row.HandoffSourceDeviceName, row.HandoffSourcePath
}

// noteNotNewest marks the stored bundle as older than the work in the sandbox. The next bundle that is stored has no mark.
func noteNotNewest(ctx context.Context, ss CloudSyncStore, row db.CloudThreadSyncRow, why string) error {
	if row.HandoffBlobKey == "" {
		return nil
	}
	row.HandoffSummary.NotNewest = why
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second) // the time for packing may be what ran out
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
	if why := row.HandoffSummary.NotNewest; why != "" {
		// An older state would look like the work. The sandbox was used, so it is kept with the newest one.
		tgt, _ := c.store.GetTarget(ctx, targetID)
		if why == cloudsync.AllUndone {
			c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepSkipped, "No cloud work to bring back", "Everything was undone in the sandbox")
			return nil, false, nil
		}
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepError, "Cloud work not brought back", "The newest work in the sandbox couldn't be saved: "+why)
		return nil, false, nil
	}
	device, tgt, online := c.resolveDeviceSyncNode(ctx, thread, actorUserID, targetID)
	name := firstNonEmptyStr(strings.TrimSpace(tgt.Name), "the device")
	if !online {
		return later("waiting for "+name, nil)
	}
	if targetID == row.BaseSourceTargetID && row.BaseSourcePath != "" {
		repo = row.BaseSourcePath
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
	after, err := blobs.Get(ctx, row.HandoffBlobKey)
	if err != nil {
		return later("the saved work couldn't be read. Download it from the Cloud menu", fmt.Errorf("read the saved work: %w", err))
	}
	defer after.Close()
	work, unchanged := target.GitWorkReturn{Repo: repo, After: after, Branch: thread.Branch}, false
	if targetID == row.BaseSourceTargetID && row.BaseBlobKey != "" && row.BaseSummary.ManifestHash != "" {
		// The device packs its folder again by the same rules. Any other answer, also none, is a changed folder.
		now, err := cloudsync.LookAtGit(ctx, device.CloudSync, cloudsync.Request{Dir: repo, Base: row.BaseSummary.Base, Limits: cloudsync.Policy()})
		if unchanged = err == nil && now.ManifestHash == row.BaseSummary.ManifestHash; unchanged {
			before, err := blobs.Get(ctx, row.BaseBlobKey)
			if err == nil {
				defer before.Close()
				work.Before = before
			}
		}
	}
	at, err := target.ReturnGitWork(ctx, live, work, unchanged)
	if err != nil {
		return later("couldn't write the work on "+name+". Download it from the Cloud menu", err)
	}

	latest, err := c.store.GetThread(ctx, thread.ID)
	if err != nil {
		return later("the work is on "+name+", but the thread couldn't be moved to it", err)
	}
	latest.Branch, latest.WorktreePath = at.Branch, at.Worktree
	if latest.Cwd = repo; at.Worktree != "" && targetID != row.BaseSourceTargetID && thread.Cwd != "" {
		latest.Cwd = thread.Cwd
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
	detail := "in " + repo + " on " + name
	if at.Worktree != "" {
		detail = "in a new worktree on " + name + ", branch " + at.Branch
		if targetID == row.BaseSourceTargetID {
			detail += ". The folder it left has changed since, so it stays as it is"
		}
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
	if _, done, err := c.returnGitWork(ctx, ss, blobs, row, *thread, actorUserID, tgtCfg.ID, repo); err != nil || !done {
		log.Printf("cloud sync: thread %s: bring its work back to %s: %s", thread.ID, tgtCfg.ID, errkind.Of(err))
		return &codeMissingError{line: safeSyncStepError("Couldn't bring the cloud work back to "+firstNonEmptyStr(strings.TrimSpace(tgtCfg.Name), "the device"), err),
			fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutLocalWork}
	}
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
		*thread = latest
	}
	return nil
}
