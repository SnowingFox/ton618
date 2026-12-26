package turn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// captureCloudFolder copies what changed in a sandbox's folder to the server. notCopied: see CaptureCloudChanges.
// The copy is always about the folder as it is now. An older one never stays because something was left out: it goes back
// to the person's device and into the next sandbox, and would undo there what a later turn did.
func captureCloudFolder(ctx context.Context, ss CloudSyncStore, uploader *cloudsync.Uploader, sb node.CloudSyncRuntime, row db.CloudThreadSyncRow, thread protocol.Thread, workdir string) (notCopied string, err error) {
	pull, err := cloudsync.PullFromNode(ctx, sb.CloudSync, uploader, cloudsync.PullRequest{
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
	if err != nil {
		return "", errors.Join(err, noteNotNewest(ctx, ss, row, "it couldn't be packed"))
	}
	if pull.OverCap {
		return "", errors.Join(errors.New(pull.Summary.Over), noteNotNewest(ctx, ss, row, pull.Summary.Over))
	}
	now := time.Now().UTC()
	exp := now.Add(db.DefaultCloudSyncRetention)
	row.ExpiresAt = &exp
	switch {
	case pull.Summary.Files > 0:
		row.ChangesetBlobKey = pull.BlobKey
		row.ChangesetSHA256 = pull.ArchiveSHA256
		row.ChangesetBytes = pull.ArchiveBytes
		row.ChangesetSummary = pull.Summary
		row.ChangesetAt = &now
		row.ChangesetAppliedAt = nil
	default: // nothing that a copy takes has changed
		row.ChangesetBlobKey = ""
		row.ChangesetSHA256 = ""
		row.ChangesetBytes = 0
		row.ChangesetSummary = cloudsync.Summary{}
		row.ChangesetAt = nil
	}
	return notCopiedText(pull.Summary), storeSync(ctx, ss, row)
}

// notCopiedText names what a copy left out, at most three by name ("" = nothing).
func notCopiedText(s cloudsync.Summary) string {
	names := slices.Concat(s.Skipped, s.LeftOut)
	total := len(s.Skipped) + max(s.LeftOutCount, len(s.LeftOut))
	if total == 0 && s.Secrets > 0 { // an older agent only counts them
		return fmt.Sprintf("%d %s", s.Secrets, plural(s.Secrets, "secret file", "secret files"))
	}
	text := sandbox.FileNames(names[:min(len(names), 3)])
	if more := total - 3; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}
