package turn

import (
	"context"
	"log"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DriveSyncer syncs a captain's Drive with `/workspace/.drive` inside a cloud sandbox (TON-222).
// Implemented by *drive.Service.
type DriveSyncer interface {
	SyncSandboxPull(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID string) (int, error)
	SyncSandboxPush(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (int, error)
	SyncSandboxBidirectional(ctx context.Context, execTarget target.ExecutionTarget, driveDir, workspaceID, captainID, threadID, authorName string) (int, int, error)
	ClearDisallowedSandboxDrive(ctx context.Context, execTarget target.ExecutionTarget, driveDir string, threadHasDisallowedCaptain bool) (bool, error)
}

// SetDriveSyncer wires Captain Drive bidirectional sandbox sync (nil disables Drive sync).
func (c *Coordinator) SetDriveSyncer(d DriveSyncer) {
	c.cfgMu.Lock()
	c.driveSync = d
	c.cfgMu.Unlock()
}

func (c *Coordinator) driveSyncer() DriveSyncer {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.driveSync
}

// driveCaptainIDForThread returns the captain whose Drive this thread belongs to, or "" for standalone threads.
func driveCaptainIDForThread(t protocol.Thread) string {
	switch {
	case t.IsCaptain:
		return t.ID
	case strings.TrimSpace(t.IntegrationBotID) != "":
		return strings.TrimSpace(t.IntegrationBotID)
	case strings.TrimSpace(t.CaptainID) != "":
		return strings.TrimSpace(t.CaptainID)
	default:
		return ""
	}
}

func driveAuthorLabel(t protocol.Thread) string {
	if code := strings.TrimSpace(t.Code); code != "" {
		return code
	}
	if title := strings.TrimSpace(t.Title); title != "" {
		return title
	}
	return t.ID
}

func sandboxDriveDir(cl *cloudLaunch) string {
	base := protocol.MachineWorkspaceRoot
	if cl != nil && strings.TrimSpace(cl.root) != "" {
		base = strings.TrimSpace(cl.root)
	}
	return path.Join(base, drive.SandboxDriveDirName)
}

// driveCaptainForSync resolves the captain whose Drive may safely sync into thread's cloud sandbox.
// Returns ("", false) when the thread has no captain or when syncing a private captain's Drive into
// a more widely shared crew or side thread would expose the captain's Drive to unauthorized readers.
func (c *Coordinator) driveCaptainForSync(ctx context.Context, thread protocol.Thread) (string, bool) {
	effective := thread
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		if c.store == nil {
			return "", false
		}
		parent, err := c.store.GetThread(ctx, parentID)
		if err != nil || parent.WorkspaceID != thread.WorkspaceID {
			return "", false
		}
		effective = parent
	}
	captainID := driveCaptainIDForThread(effective)
	if captainID == "" {
		return "", false
	}
	if effective.IsCaptain && captainID == effective.ID {
		return captainID, true
	}
	if c.store == nil {
		return "", false
	}
	captain, err := c.store.GetThread(ctx, captainID)
	if err != nil || !captain.IsCaptain || captain.WorkspaceID != effective.WorkspaceID {
		return "", false
	}
	if !drive.CanShareCaptainDrive(effective, captain) {
		log.Printf("cloud: thread %s: skipping Drive sync for private captain %s (thread is shared more widely than captain)", thread.ID, captainID)
		return "", false
	}
	return captainID, true
}

func (c *Coordinator) hasDisallowedCaptainBinding(ctx context.Context, thread protocol.Thread) bool {
	effective := thread
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		if c.store == nil {
			return false
		}
		parent, err := c.store.GetThread(ctx, parentID)
		if err != nil || parent.WorkspaceID != thread.WorkspaceID {
			return false
		}
		effective = parent
	}
	return driveCaptainIDForThread(effective) != ""
}

// pullCloudDrive populates `/workspace/.drive` from Captain Drive before a cloud turn runs, and
// clears any previously synced mirror bound to a captain that CanShareCaptainDrive no longer
// allows (TON-274). Best effort: failures are logged and never block the turn.
func (c *Coordinator) pullCloudDrive(ctx context.Context, cl *cloudLaunch, thread protocol.Thread) error {
	syncer := c.driveSyncer()
	if syncer == nil || cl == nil || cl.exec == nil {
		return nil
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		syncCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		dir := sandboxDriveDir(cl)
		if cleared, err := syncer.ClearDisallowedSandboxDrive(syncCtx, cl.exec, dir, c.hasDisallowedCaptainBinding(syncCtx, thread)); err != nil {
			log.Printf("cloud: thread %s: clear disallowed captain drive in %s: %v", thread.ID, dir, err)
			return err
		} else if cleared {
			log.Printf("cloud: thread %s: cleared disallowed captain drive mirror in %s", thread.ID, dir)
		}
		return nil
	}
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dir := sandboxDriveDir(cl)
	if _, err := syncer.SyncSandboxPull(syncCtx, cl.exec, dir, thread.WorkspaceID, captainID); err != nil {
		log.Printf("cloud: thread %s: pull captain drive %s into %s: %v", thread.ID, captainID, dir, err)
		return err
	}
	return nil
}

// syncCloudDriveTurnEnd runs two-way sync between `/workspace/.drive` and Captain Drive at turn end.
func (c *Coordinator) syncCloudDriveTurnEnd(cl *cloudLaunch, thread protocol.Thread) {
	syncer := c.driveSyncer()
	if syncer == nil || cl == nil || cl.exec == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// Reload latest thread metadata so mid-turn reassignment or visibility changes are respected.
	if c.store != nil {
		if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
			thread = latest
		}
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		dir := sandboxDriveDir(cl)
		if cleared, err := syncer.ClearDisallowedSandboxDrive(ctx, cl.exec, dir, c.hasDisallowedCaptainBinding(ctx, thread)); err != nil {
			log.Printf("cloud: thread %s: turn-end clear disallowed drive in %s: %v", thread.ID, dir, err)
		} else if cleared {
			log.Printf("cloud: thread %s: turn-end cleared disallowed captain drive mirror in %s", thread.ID, dir)
		}
		return
	}
	dir := sandboxDriveDir(cl)
	if pushed, pulled, err := syncer.SyncSandboxBidirectional(ctx, cl.exec, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread)); err != nil {
		log.Printf("cloud: thread %s: turn-end drive sync %s: %v", thread.ID, captainID, err)
	} else if pushed > 0 || pulled > 0 {
		log.Printf("cloud: thread %s: turn-end drive sync %s (pushed=%d pulled=%d)", thread.ID, captainID, pushed, pulled)
	}
}

// saveCloudDriveBeforeKill pushes any unsaved files in `/workspace/.drive` to Captain Drive before
// its sandbox ends, even when the thread has no git checkout. It reports whether the Drive has them;
// when it doesn't (no captain, or the push failed) they are saved with the workspace.
func (c *Coordinator) saveCloudDriveBeforeKill(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread) bool {
	syncer := c.driveSyncer()
	if syncer == nil || tgt == nil {
		return false
	}
	captainID, ok := c.driveCaptainForSync(ctx, thread)
	if !ok {
		return false
	}
	root := sandboxWorkspaceRoot(ctx, tgt)
	if root == "" {
		root = protocol.MachineWorkspaceRoot
	}
	dir := path.Join(root, drive.SandboxDriveDirName)
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if pushed, err := syncer.SyncSandboxPush(syncCtx, tgt, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread)); err != nil {
		log.Printf("cloud: thread %s: pre-reclaim drive sync %s: %v", thread.ID, captainID, err)
		return false
	} else if pushed > 0 {
		log.Printf("cloud: thread %s: saved %d Drive artifact(s) to captain %s before sandbox kill", thread.ID, pushed, captainID)
	}
	return true
}
