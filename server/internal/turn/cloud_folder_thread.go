package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A cloud thread works either on a copy of a local folder or on a clone of the project's
// repository. Which one is the thread's own state, not the project's: when a project gets a Git
// address later, threads that already work on a copy keep it and what they changed in it (TON-368).

// cloudWorksOnFolder reports whether the thread's sandbox gets a folder copy instead of a clone. It is what the person asked
// for: when the project loses its address, changes on top of a clone never turn into a copy of the whole folder (TON-372).
func cloudWorksOnFolder(row db.CloudThreadSyncRow) bool { return row.Mode == "folder" }

// folderCopyIn reports whether a folder copy was unpacked at dir in the sandbox: it has the mark of its baseline.
func folderCopyIn(ctx context.Context, sandbox target.ExecutionTarget, dir string) bool {
	res, err := sandbox.ExecOnce(ctx, target.ExecRequest{Command: `test -f ` + target.ShellQuote(dir+"/.git/cloud-base.json"), Shell: true, Timeout: 15 * time.Second})
	return err == nil && res.ExitCode == 0
}

// cloudThreadSync is the thread's sync state, empty when it has none. An error means the database
// couldn't say. Then the turn has to stop: a clone in place of the copy would hide the thread's files.
func cloudThreadSync(ctx context.Context, ss CloudSyncStore, threadID string) (db.CloudThreadSyncRow, error) {
	row, err := ss.GetCloudThreadSync(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return db.CloudThreadSyncRow{}, nil
	}
	if err != nil {
		return db.CloudThreadSyncRow{}, errors.New(safeSyncStepError("Couldn't look up the thread's saved folder", err))
	}
	return row, nil
}

// cloudThreadWorksOnFolder is the same question for a sandbox that is about to start.
func (c *Coordinator) cloudThreadWorksOnFolder(ctx context.Context, threadID string) bool {
	ss, ok := c.store.(CloudSyncStore)
	if !ok {
		return false
	}
	row, err := ss.GetCloudThreadSync(ctx, threadID)
	return err == nil && row.Mode == "folder"
}

// leaveCloudFolder turns a folder thread into one that clones, when it has nothing of the folder
// left (never uploaded, or past the 7 days copies are kept) and the project has an address now.
// Only for a fresh sandbox: one that was paused may still hold the files. It goes by what the
// thread has recorded, never by storage that didn't answer.
func (c *Coordinator) leaveCloudFolder(ctx context.Context, in *cloudInjector, ss CloudSyncStore, row db.CloudThreadSyncRow) bool {
	if in.cl.reused || in.cl.started.Resumed || row.BaseBlobKey != "" || row.HandoffPending || strings.TrimSpace(in.cl.project.RepoURL) == "" {
		return false
	}
	row.Mode = ""
	if _, err := ss.UpsertCloudThreadSync(ctx, row); err != nil {
		log.Printf("cloud sync: thread %s: leave the folder copy: %s", row.ThreadID, errkind.Of(err))
		return false
	}
	return true
}
