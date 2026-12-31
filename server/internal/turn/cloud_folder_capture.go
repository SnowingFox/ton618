package turn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// Everybody who may open a thread reads its status and the errors of its turns, so these only count such files. Their names
// are for the person of the sandbox, in its history (TON-641).

// onlyNotCopied begins the reason why nothing was stored when only such files are left. Their names follow after ": ".
const onlyNotCopied = "only files are left that aren't copied"

// inHistory tells a reader of the thread where the names are.
const inHistory = ". The sandbox's owner can see which in Cloud history"

// withoutNames is a stored reason for all readers of the thread.
func withoutNames(why string) string {
	switch {
	case strings.HasPrefix(why, onlyNotCopied+": "):
		return onlyNotCopied
	case strings.HasPrefix(why, "the submodule "): // cloudsync.Refusal
		return "a submodule has to be committed first"
	}
	return why
}

// stillInSandbox says how many files a copy left out, for the thread.
func (c *Coordinator) stillInSandbox(ctx context.Context, threadID, branch string, s cloudsync.Summary) string {
	names := slices.Concat(s.Skipped, s.LeftOut)
	total, one, many := len(s.Skipped)+max(s.LeftOutCount, len(s.LeftOut)), "file", "files"
	if total == 0 { // an older agent only counts its secret files
		total, one, many = s.Secrets, "secret file", "secret files"
	}
	if total == 0 {
		return ""
	}
	line := fmt.Sprintf(". Still only in the sandbox: %d %s", total, plural(total, one, many))
	if len(names) > 0 && c.noteInHistory(ctx, threadID, protocol.CloudEventWIPPushed, map[string]any{
		"branch": branch, "not_saved": names[:min(len(names), protocol.MaxCloudFileNames)], "not_saved_count": total}) {
		line += inHistory
	}
	return line
}

// noteInHistory adds an event about its work to the thread's sandbox. false: it isn't there.
func (c *Coordinator) noteInHistory(ctx context.Context, threadID, kind string, data map[string]any) bool {
	st, ok := c.store.(interface {
		liveSandboxStore
		AppendCloudSandboxEvent(ctx context.Context, e db.CloudEventRow) error
	})
	if !ok {
		return false
	}
	r, err := st.GetLiveThreadSandbox(ctx, threadID)
	return err == nil && st.AppendCloudSandboxEvent(ctx, db.CloudEventRow{SandboxID: r.ID, Type: kind, ActorKind: protocol.CloudActorSystem, Data: data}) == nil
}
