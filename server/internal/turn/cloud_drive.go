package turn

import (
	"context"
	"errors"
	"log"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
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

// turnEndDriveDir is the folder that a save looks in too. A Git checkout doesn't note its workspace root.
func turnEndDriveDir(ctx context.Context, cl *cloudLaunch) string {
	if strings.TrimSpace(cl.root) == "" {
		if root := sandboxWorkspaceRoot(ctx, cl.exec); root != "" {
			return path.Join(root, drive.SandboxDriveDirName)
		}
	}
	return sandboxDriveDir(cl)
}

// driveCaptainForSync resolves the captain whose Drive may safely sync into thread's cloud sandbox.
// Returns ("", false) when the thread has no captain or when syncing a private captain's Drive into
// a more widely shared crew or side thread would expose the captain's Drive to unauthorized readers.
func (c *Coordinator) driveCaptainForSync(ctx context.Context, thread protocol.Thread) (string, bool) {
	id, err := c.driveCaptain(ctx, thread)
	return id, err == nil && id != ""
}

// driveCaptain is driveCaptainForSync for a caller that has to know the difference between no captain ("") and a
// lookup that failed.
func (c *Coordinator) driveCaptain(ctx context.Context, thread protocol.Thread) (string, error) {
	lookup := func(id string) (protocol.Thread, error) { // the zero thread: there is none
		if c.store == nil {
			return protocol.Thread{}, nil
		}
		t, err := c.store.GetThread(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return protocol.Thread{}, nil
		}
		return t, err
	}
	effective := thread
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		parent, err := lookup(parentID)
		if err != nil || parent.ID == "" || parent.WorkspaceID != thread.WorkspaceID {
			return "", err
		}
		effective = parent
	}
	captainID := driveCaptainIDForThread(effective)
	if captainID == "" || effective.IsCaptain && captainID == effective.ID {
		return captainID, nil
	}
	captain, err := lookup(captainID)
	if err != nil || !captain.IsCaptain || captain.WorkspaceID != effective.WorkspaceID {
		return "", err
	}
	if !drive.CanShareCaptainDrive(effective, captain) {
		log.Printf("cloud: thread %s: skipping Drive sync for private captain %s (thread is shared more widely than captain)", thread.ID, captainID)
		return "", nil
	}
	return captainID, nil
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
			log.Printf("cloud: thread %s: clear disallowed captain drive: %s", thread.ID, errkind.Of(err))
			return err
		} else if cleared {
			log.Printf("cloud: thread %s: cleared disallowed captain drive mirror", thread.ID)
		}
		return nil
	}
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dir := sandboxDriveDir(cl)
	if _, err := syncer.SyncSandboxPull(syncCtx, cl.exec, dir, thread.WorkspaceID, captainID); err != nil {
		log.Printf("cloud: thread %s: pull captain drive %s: %s", thread.ID, captainID, errkind.Of(err))
		return err
	}
	return nil
}

// syncCloudDriveTurnEnd runs two-way sync between `/workspace/.drive` and Captain Drive at turn end. What it doesn't
// copy, the save before an end finds (driveCopyOf).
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
		dir := turnEndDriveDir(ctx, cl)
		if cleared, err := syncer.ClearDisallowedSandboxDrive(ctx, cl.exec, dir, c.hasDisallowedCaptainBinding(ctx, thread)); err != nil {
			log.Printf("cloud: thread %s: turn-end clear disallowed drive: %s", thread.ID, errkind.Of(err))
		} else if cleared {
			log.Printf("cloud: thread %s: turn-end cleared disallowed captain drive mirror", thread.ID)
		}
		return
	}
	dir := turnEndDriveDir(ctx, cl)
	if pushed, pulled, err := syncer.SyncSandboxBidirectional(ctx, cl.exec, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread)); err != nil {
		log.Printf("cloud: thread %s: turn-end drive sync %s: %s", thread.ID, captainID, errkind.Of(err))
	} else if pushed > 0 || pulled > 0 {
		log.Printf("cloud: thread %s: turn-end drive sync %s (pushed=%d pulled=%d)", thread.ID, captainID, pushed, pulled)
	}
}

// saveCloudDriveBeforeKill pushes any unsaved files in `/workspace/.drive` to Captain Drive before
// a policy kill/reclaim, even when the thread has no git checkout, and says what is still only there.
func (c *Coordinator) saveCloudDriveBeforeKill(ctx context.Context, tgt target.ExecutionTarget, thread protocol.Thread) driveCopy {
	return driveCopyBy(ctx, tgt, func(dir string) error { return c.pushCloudDrive(ctx, tgt, dir, thread) })
}

// driveCopyBy finds the sandbox's Drive folder, lets push copy it, and says what is still only there.
func driveCopyBy(ctx context.Context, tgt target.ExecutionTarget, push func(dir string) error) driveCopy {
	root := sandboxWorkspaceRoot(ctx, tgt)
	if root == "" {
		return driveCopy{failed: sandbox.NotCopied(errors.New("the sandbox's workspace is unknown"))}
	}
	dir := path.Join(root, drive.SandboxDriveDirName)
	return driveCopyOf(ctx, tgt, dir, push(dir))
}

// pushCloudDrive copies the Drive folder dir to the captain's Drive, when the thread has one that may get its files.
func (c *Coordinator) pushCloudDrive(ctx context.Context, tgt target.ExecutionTarget, dir string, thread protocol.Thread) error {
	syncer := c.driveSyncer()
	if syncer == nil {
		return nil
	}
	captainID, err := c.driveCaptain(ctx, thread)
	if err != nil {
		log.Printf("cloud: thread %s: pre-reclaim drive sync: find the captain: %s", thread.ID, errkind.Of(err))
		return err
	}
	if captainID == "" {
		return nil
	}
	syncCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	pushed, err := syncer.SyncSandboxPush(syncCtx, tgt, dir, thread.WorkspaceID, captainID, thread.ID, driveAuthorLabel(thread))
	if err != nil {
		log.Printf("cloud: thread %s: pre-reclaim drive sync %s: %s", thread.ID, captainID, errkind.Of(err))
	} else if pushed > 0 {
		log.Printf("cloud: thread %s: saved %d Drive artifact(s) to captain %s before sandbox kill", thread.ID, pushed, captainID)
	}
	return err
}
