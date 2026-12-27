package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PlaceProblem is Project.PlaceProblem for a thread that exists. One of a local folder (TON-534) may work somewhere else since
// before that was the rule, or since its project had an address. It goes on there until it ends: in the cloud, or on the
// computer where its last session was. Nothing of the folder is taken along any more.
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

// worksThere: only what is known counts.
func (c *Coordinator) worksThere(ctx context.Context, threadID string, tgt protocol.ExecutionTarget) bool {
	if isCloudTarget(tgt) {
		ss, ok := c.store.(CloudSyncStore)
		if !ok {
			return false
		}
		row, err := cloudThreadSync(ctx, ss, threadID)
		if err != nil || row.HandoffPending { // it would take the folder along now
			return false
		}
		// Its files are on the server already, or a person let it start without them.
		if row.Mode == "folder" && row.BaseBlobKey != "" || row.Mode == cloudModeEmpty {
			return true
		}
		live, ok := c.store.(liveSandboxStore)
		if !ok {
			return false
		}
		_, err = live.GetLiveThreadSandbox(ctx, threadID)
		return err == nil
	}
	origins, ok := c.store.(SessionOriginStore)
	if !ok {
		return false
	}
	last, err := origins.GetThreadSessionOrigin(ctx, threadID)
	return err == nil && last != nil && last.TargetID == tgt.ID
}
