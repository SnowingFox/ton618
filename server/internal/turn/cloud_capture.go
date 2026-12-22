package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// captureCloudChanges saves a sandbox's folder change set, or the overlay of a thread that carried
// local git work, on the server. handled is false for threads that keep their work in a pushed
// branch or have no project files. An error means some of the project's files are only in the
// sandbox.
func (c *Coordinator) captureCloudChanges(ctx context.Context, sandboxNodeID string, thread protocol.Thread, workdir string) (sum cloudsync.Summary, handled bool, err error) {
	ss, _, uploader, ok := c.cloudSyncReady()
	if !ok {
		return sum, false, nil
	}
	row, err := ss.GetCloudThreadSync(ctx, thread.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && row.Mode != "folder" && !row.GitImported) {
		return sum, false, nil
	}
	if err != nil {
		return sum, true, err
	}
	sbSync, err := c.resolveSandboxSyncNode(ctx, thread, sandboxNodeID)
	if err != nil {
		return sum, true, err
	}
	now := time.Now().UTC()
	exp := now.Add(db.DefaultCloudSyncRetention)

	if row.Mode == "folder" {
		pull, perr := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
			WorkspaceID: thread.WorkspaceID,
			ProjectID:   thread.ProjectID,
			ThreadID:    thread.ID,
			UserID:      thread.CreatedByUserID,
			FolderKey:   "changes",
			NodeReq: cloudsync.Request{
				Kind:   cloudsync.Changes,
				Dir:    workdir,
				Limits: cloudsync.Policy(),
			},
		})
		if perr != nil {
			return sum, true, perr
		}
		if pull.OverCap {
			return sum, true, errors.New(pull.Summary.Over)
		}
		if pull.Summary.Files == 0 {
			// Sandbox matches baseline; clear any previous change set.
			row.ChangesetBlobKey = ""
			row.ChangesetSHA256 = ""
			row.ChangesetBytes = 0
			row.ChangesetSummary = cloudsync.Summary{}
			row.ChangesetAt = nil
			row.ExpiresAt = &exp
			if _, err = ss.UpsertCloudThreadSync(ctx, row); err != nil {
				return sum, true, err
			}
			return pull.Summary, true, skippedError(pull.Summary.Skipped)
		}
		row.ChangesetBlobKey = pull.BlobKey
		row.ChangesetSHA256 = pull.ArchiveSHA256
		row.ChangesetBytes = pull.ArchiveBytes
		row.ChangesetSummary = pull.Summary
		row.ChangesetAt = &now
		row.ChangesetAppliedAt = nil
		row.ExpiresAt = &exp
		if _, err = ss.UpsertCloudThreadSync(ctx, row); err != nil {
			return sum, true, err
		}
		return pull.Summary, true, skippedError(pull.Summary.Skipped)
	}

	// Git-imported thread: capture updated bundle (for rebuilding fresh sandboxes) AND a
	// self-contained unified patch (for offline Download changes, without needing base on server).
	baseSHA := firstNonEmptyStr(row.HandoffSummary.Base, row.ChangesetSummary.Base)
	pullBundle, perr := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: thread.WorkspaceID,
		ProjectID:   thread.ProjectID,
		ThreadID:    thread.ID,
		UserID:      thread.CreatedByUserID,
		FolderKey:   "git-bundle",
		NodeReq: cloudsync.Request{
			Kind:   cloudsync.Git,
			Dir:    workdir,
			Branch: strings.TrimSpace(thread.Branch),
			Base:   baseSHA,
			Limits: cloudsync.Policy(),
		},
	})
	if perr != nil {
		return sum, true, perr
	}
	if pullBundle.Empty {
		return sum, true, nil
	}
	row.HandoffBlobKey = pullBundle.BlobKey
	row.HandoffSHA256 = pullBundle.ArchiveSHA256
	row.HandoffSummary = pullBundle.Summary
	row.HandoffAt = &now

	pullPatch, patchErr := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: thread.WorkspaceID,
		ProjectID:   thread.ProjectID,
		ThreadID:    thread.ID,
		UserID:      thread.CreatedByUserID,
		FolderKey:   "git-patch",
		NodeReq: cloudsync.Request{
			Kind:   cloudsync.GitPatch,
			Dir:    workdir,
			Branch: strings.TrimSpace(thread.Branch),
			Base:   baseSHA,
			Limits: cloudsync.Policy(),
		},
	})
	if patchErr == nil && !pullPatch.Empty {
		row.ChangesetBlobKey = pullPatch.BlobKey
		row.ChangesetSHA256 = pullPatch.ArchiveSHA256
		row.ChangesetBytes = pullPatch.ArchiveBytes
		row.ChangesetSummary = pullPatch.Summary
		row.ChangesetAt = &now
	}
	row.ExpiresAt = &exp
	if _, err = ss.UpsertCloudThreadSync(ctx, row); err != nil {
		return sum, true, err
	}
	return pullBundle.Summary, true, skippedError(pullBundle.Summary.Skipped)
}
