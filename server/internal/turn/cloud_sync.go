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

// CloudSyncStore is the optional Store extension (implemented by *db.DB) backing TON-213
// resumable chunked uploads, 7-day folder copies, and per-thread handoff/change-set state.
type CloudSyncStore interface {
	cloudsync.UploadStore
	UpsertCloudFolderCopy(ctx context.Context, r db.CloudFolderCopyRow) (db.CloudFolderCopyRow, string, error)
	GetCloudFolderCopy(ctx context.Context, workspaceID, projectID, folderKey, ownerUserID string) (db.CloudFolderCopyRow, error)
	TouchCloudFolderCopy(ctx context.Context, id string, ttl time.Duration) error
	GetCloudThreadSync(ctx context.Context, threadID string) (db.CloudThreadSyncRow, error)
	UpsertCloudThreadSync(ctx context.Context, r db.CloudThreadSyncRow) (db.CloudThreadSyncRow, error)
}

// CloudImportedGitNote replaces CloudPushNote when local work was carried into the sandbox via
// a git bundle overlay: ton618 saves changes back to the server instead of auto-pushing to the
// user's remote without approval.
const CloudImportedGitNote = "## Cloud sandbox (carried local work)\nThis thread runs in a disposable cloud sandbox seeded with local commits and edits from the user's device. Changes are saved back to ton618 at the end of each turn and before the sandbox ends; do not push temporary branches to the remote unless the user asks."

func (c *Coordinator) cloudSyncReady() (CloudSyncStore, blobstore.Store, *cloudsync.Uploader, bool) {
	ss, ok := c.store.(CloudSyncStore)
	blobs := c.blobStore()
	if !ok || blobs == nil {
		return nil, nil, nil, false
	}
	return ss, blobs, &cloudsync.Uploader{Blobs: blobs, Store: ss}, true
}

func (c *Coordinator) resolveDeviceSyncNode(ctx context.Context, thread protocol.Thread, actorUserID, targetID string) (node.CloudSyncRuntime, protocol.ExecutionTarget, bool) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return nil, protocol.ExecutionTarget{}, false
	}
	tgt, err := c.store.GetTarget(ctx, targetID)
	if err != nil {
		return nil, protocol.ExecutionTarget{}, false
	}
	actor := strings.TrimSpace(actorUserID)
	if actor == "" {
		actor = strings.TrimSpace(thread.CreatedByUserID)
	}
	authThread := thread
	authThread.CreatedByUserID = actor
	// Check senderDeviceCheck if wired (TON-120 personal device guard).
	c.cfgMu.RLock()
	check := c.senderDeviceCheck
	c.cfgMu.RUnlock()
	if check != nil {
		probeThread := authThread
		probeThread.TargetID = tgt.ID
		if !check(ctx, probeThread, actor) {
			return nil, tgt, false
		}
	}
	rt, err := c.resolveThreadNode(ctx, authThread, tgt.NodeID)
	if err != nil {
		return nil, tgt, false
	}
	device, ok := node.OnDevice(rt)
	return device, tgt, ok
}

// resolveSandboxSyncNode returns the CloudSyncRuntime of a connected sandbox node.
func (c *Coordinator) resolveSandboxSyncNode(ctx context.Context, thread protocol.Thread, nodeID string) (node.CloudSyncRuntime, error) {
	rt, err := c.resolveThreadNode(ctx, thread, nodeID)
	if err != nil {
		return nil, err
	}
	cs, ok := rt.(node.CloudSyncRuntime)
	if !ok {
		return nil, errors.New("sandbox daemon does not support cloud folder sync (update ton618-daemon)")
	}
	return cs, nil
}

func safeSandboxFolderName(proj protocol.Project, sourcePath string) string {
	raw := db.FolderNameFromPath(sourcePath, proj.Name)
	seg := safePathSegment(raw)
	if seg == "" || seg == "file" {
		seg = safePathSegment(proj.Name)
	}
	if seg == "" || seg == "file" {
		return "folder"
	}
	return seg
}

// cloudOwnerFolderMode checks whether the owner thread is in non-git folder mode and returns the
// expected sandbox folder directory, folder brief, and whether the unpacked folder baseline exists
// on disk in the current sandbox (TON-213 x TON-217).
func (c *Coordinator) cloudOwnerFolderMode(ctx context.Context, cl *cloudLaunch, owner protocol.Thread) (folderDir, brief string, isFolder, onDisk bool, err error) {
	ss, _, _, ok := c.cloudSyncReady()
	if !ok || cl == nil || cl.project == nil {
		return "", "", false, false, nil
	}
	row, err := cloudThreadSync(ctx, ss, owner.ID)
	if err != nil || row.Mode != "folder" {
		return "", "", false, false, err
	}
	sandboxRoot := sandboxWorkspaceRoot(ctx, cl.exec)
	if sandboxRoot == "" {
		sandboxRoot = protocol.MachineWorkspaceRoot
	}
	sourcePath := firstNonEmptyStr(row.HandoffSourcePath, row.BaseSourcePath, cl.project.Cwd)
	folderName := safeSandboxFolderName(*cl.project, firstNonEmptyStr(row.FolderName, sourcePath))
	candidates := []string{}
	if cw := strings.TrimSpace(owner.Cwd); cw != "" && strings.HasPrefix(cw, "/") {
		candidates = append(candidates, cw)
	}
	fallbackDir := strings.TrimRight(sandboxRoot, "/") + "/" + folderName
	if len(candidates) == 0 || candidates[0] != fallbackDir {
		candidates = append(candidates, fallbackDir)
	}
	folderDir = candidates[0]
	for _, dir := range candidates {
		if folderCopyIn(ctx, cl.exec, dir) {
			folderDir = dir
			onDisk = true
			break
		}
	}
	if !onDisk && folderStaysAway(cl.project, row) {
		return "", folderNotHere(*cl.project), false, false, nil // it never came: a sandbox without code
	}
	deviceName := firstNonEmptyStr(row.BaseSourceDeviceName, row.HandoffSourceDeviceName, c.projectDeviceName(ctx, *cl.project, &owner), "your device")
	brief = buildFolderBrief(folderDir, cl.project.Name, deviceName, row.BaseSummary, row.BaseUploadedAt, false)
	return folderDir, brief, true, onDisk, nil
}

// cloudSyncFolderStep handles StepGitFetch for a non-git folder project that has an explicit
// user-initiated handoff or an active folder sync state. Returns handled=false when the thread
// never opted into folder handoff (preserving TON-209 no-code behavior and ensuring zero
// background uploads).
func (c *Coordinator) cloudSyncFolderStep(ctx context.Context, in *cloudInjector) (bool, error) {
	proj := in.cl.project
	if proj == nil {
		return false, nil
	}
	ss, blobs, uploader, ok := c.cloudSyncReady()
	if !ok {
		return false, nil
	}
	owner := in.ownerThread()
	row, err := cloudThreadSync(ctx, ss, owner.ID)
	if err != nil {
		return true, err
	}
	if !cloudWorksOnFolder(row) {
		return false, nil
	}

	rep := in.cl.rep
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepRunning, "Checking workspace", "", "Checking workspace")
	sandboxRoot := sandboxWorkspaceRoot(ctx, in.cl.exec)
	if sandboxRoot == "" {
		sandboxRoot = protocol.MachineWorkspaceRoot
	}
	sourcePath := firstNonEmptyStr(row.HandoffSourcePath, row.BaseSourcePath, proj.Cwd)
	folderName := safeSandboxFolderName(*proj, firstNonEmptyStr(row.FolderName, sourcePath))
	sandboxDir := strings.TrimRight(sandboxRoot, "/") + "/" + folderName
	deviceName := firstNonEmptyStr(row.HandoffSourceDeviceName, row.BaseSourceDeviceName, c.projectDeviceName(ctx, *proj, owner), "your device")
	sourceTargetID := firstNonEmptyStr(row.HandoffSourceTargetID, row.BaseSourceTargetID, proj.TargetID)
	actingUser := TurnActingUser(*owner, in.l.turnRecord.UserID)
	if row.HandoffRequestedBy != "" && actingUser != "" && actingUser != row.HandoffRequestedBy {
		// Another user's turn on a shared thread must never read from the initiator's personal device.
		sourceTargetID = ""
	}
	const folderKey = "primary"
	staysAway := folderStaysAway(proj, row)

	// Reused or resumed sandbox: only skip unpacking when the baseline marker actually exists.
	if (in.cl.reused || in.cl.started.Resumed) && (!row.HandoffPending || in.isSide || staysAway) {
		if folderCopyIn(ctx, in.cl.exec, sandboxDir) {
			rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepSkipped, "skipped: folder already in sandbox", "", "")
			in.repoPath = sandboxDir
			in.folderMode = true
			in.codeNote = ""
			in.folderBrief = buildFolderBrief(sandboxDir, proj.Name, deviceName, row.BaseSummary, row.BaseUploadedAt, false)
			return true, nil
		}
	}
	if staysAway {
		in.stayAsItIs(ctx, sandboxRoot)
		return true, nil
	}

	now := time.Now().UTC()
	var (
		baseKey         string
		changesKey      string
		stepDetail      string
		summary         cloudsync.Summary
		uploadedAt      *time.Time
		usedOfflineCopy bool
		pendingPersist  *db.CloudThreadSyncRow
	)

	if row.HandoffPending && !in.isSide {
		// Verify sender owns the source personal device before reading anything from it.
		devSync, tgt, online := c.resolveDeviceSyncNode(ctx, *owner, actingUser, sourceTargetID)
		if online && tgt.Name != "" {
			deviceName = strings.TrimSpace(tgt.Name)
		}
		if online && strings.TrimSpace(sourcePath) != "" {
			if why := deviceNeedsUpdate(devSync); why != "" {
				why = "The folder on " + deviceName + " can't be copied: " + why
				rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, why, "", "")
				return true, &codeMissingError{line: why, fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutCode}
			}
			rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepRunning, "Packing from "+deviceName, "", "Uploading folder from "+deviceName)
			pull, perr := cloudsync.PullFromNode(ctx, devSync.CloudSync, uploader, cloudsync.PullRequest{
				WorkspaceID: owner.WorkspaceID,
				ProjectID:   proj.ID,
				ThreadID:    owner.ID,
				UserID:      actingUser,
				FolderKey:   folderKey,
				NodeReq: cloudsync.Request{
					Kind:   cloudsync.Folder,
					Dir:    sourcePath,
					Limits: cloudsync.Policy(),
				},
				ReuseExisting: func(mh string) (string, string, bool) {
					cp, cerr := ss.GetCloudFolderCopy(ctx, owner.WorkspaceID, proj.ID, folderKey, actingUser)
					if cerr != nil || cp.ManifestHash != mh || cp.BlobKey == "" {
						return "", "", false
					}
					if ok, err := blobs.Exists(ctx, cp.BlobKey); err == nil && ok {
						_ = ss.TouchCloudFolderCopy(ctx, cp.ID, db.DefaultCloudSyncRetention)
						return cp.BlobKey, cp.ArchiveSHA256, true
					}
					return "", "", false
				},
				OnProgress: cloudStepPercentReporter(rep, protocol.CheckoutStepFolderSync),
			})
			if perr != nil {
				safe := safeSyncStepError("Couldn't upload folder from "+deviceName, perr)
				rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, safe, "", "")
				return true, errors.New(safe)
			}
			if pull.OverCap {
				// Nothing was uploaded. The handoff stays asked for, so Retry packs again (TON-372).
				over := pull.Summary.Over
				rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, over, "", "")
				return true, &codeMissingError{line: over, fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutCode}
			}
			exp := now.Add(db.DefaultCloudSyncRetention)
			savedCopy, _, cerr := ss.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{
				WorkspaceID:      owner.WorkspaceID,
				ProjectID:        proj.ID,
				FolderKey:        folderKey,
				FolderName:       folderName,
				OwnerUserID:      actingUser,
				ThreadID:         owner.ID,
				SourceTargetID:   sourceTargetID,
				SourceDeviceName: deviceName,
				SourcePath:       sourcePath,
				ManifestHash:     pull.Summary.ManifestHash,
				BlobKey:          pull.BlobKey,
				ArchiveSHA256:    pull.ArchiveSHA256,
				ArchiveBytes:     pull.ArchiveBytes,
				Summary:          pull.Summary,
				CreatedAt:        now,
				LastUsedAt:       now,
				ExpiresAt:        exp,
			})
			if cerr != nil {
				log.Printf("cloud sync: upsert folder copy for project %s: %s", proj.ID, errkind.Of(cerr))
			}
			row.Mode = "folder"
			row.ProjectID = proj.ID
			row.HandoffPending = false
			row.FolderCopyID = savedCopy.ID
			row.FolderName = folderName
			row.BaseBlobKey = pull.BlobKey
			row.BaseSHA256 = pull.ArchiveSHA256
			row.BaseSummary = pull.Summary
			row.BaseUploadedAt = &now
			row.BaseSourceTargetID = sourceTargetID
			row.BaseSourceDeviceName = deviceName
			row.BaseSourcePath = sourcePath
			// New baseline supersedes any old change set from a prior handoff.
			row.ChangesetBlobKey = ""
			row.ChangesetSHA256 = ""
			row.ChangesetBytes = 0
			row.ChangesetSummary = cloudsync.Summary{}
			row.ChangesetAt = nil
			row.ChangesetAppliedAt = nil
			row.ExpiresAt = &exp
			rowCopy := row
			pendingPersist = &rowCopy
			baseKey = pull.BlobKey
			summary = pull.Summary
			uploadedAt = &now
			stepDetail = formatFolderStepDetail(pull.Summary, deviceName, pull.Reused)
		} else {
			// Device is offline: fall back to the server's latest copy (< 7 days) if one exists.
			cp, cerr := ss.GetCloudFolderCopy(ctx, owner.WorkspaceID, proj.ID, folderKey, actingUser)
			if cerr == nil && cp.BlobKey != "" {
				if exists, _ := blobs.Exists(ctx, cp.BlobKey); exists {
					_ = ss.TouchCloudFolderCopy(ctx, cp.ID, db.DefaultCloudSyncRetention)
					exp := now.Add(db.DefaultCloudSyncRetention)
					usedOfflineCopy = true
					baseKey = cp.BlobKey
					summary = cp.Summary
					tCopy := cp.CreatedAt
					uploadedAt = &tCopy
					if cp.SourceDeviceName != "" {
						deviceName = cp.SourceDeviceName
					}
					if cp.FolderName != "" {
						folderName = safePathSegment(cp.FolderName)
						sandboxDir = strings.TrimRight(sandboxRoot, "/") + "/" + folderName
					}
					row.Mode = "folder"
					row.ProjectID = proj.ID
					row.HandoffPending = false
					row.FolderCopyID = cp.ID
					row.FolderName = folderName
					row.BaseBlobKey = cp.BlobKey
					row.BaseSHA256 = cp.ArchiveSHA256
					row.BaseSummary = cp.Summary
					row.BaseUploadedAt = uploadedAt
					row.BaseSourceTargetID = firstNonEmptyStr(cp.SourceTargetID, sourceTargetID)
					row.BaseSourceDeviceName = deviceName
					row.BaseSourcePath = firstNonEmptyStr(cp.SourcePath, sourcePath)
					row.ExpiresAt = &exp
					rowCopy := row
					pendingPersist = &rowCopy
					stepDetail = fmt.Sprintf("Folder copy from %s ago (device offline)", formatAge(time.Since(cp.CreatedAt)))
				}
			}
			if baseKey == "" {
				reason := fmt.Sprintf("%s is offline and has no saved folder copy", deviceName)
				rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, reason, "", "")
				return true, &codeMissingError{line: reason, fix: protocol.CheckoutFixRetry, without: protocol.CheckoutWithoutCode}
			}
		}
	} else {
		// Follow-up turn on a fresh sandbox (e.g. after idle kill, including side cold-start):
		// restore owner's base + latest changeset from server blobs without pulling from a device.
		if row.BaseBlobKey != "" {
			if ok, _ := blobs.Exists(ctx, row.BaseBlobKey); ok {
				baseKey = row.BaseBlobKey
				summary = row.BaseSummary
				uploadedAt = row.BaseUploadedAt
			}
		}
		if baseKey == "" {
			copyOwner := firstNonEmptyStr(owner.CreatedByUserID, actingUser)
			if cp, cerr := ss.GetCloudFolderCopy(ctx, owner.WorkspaceID, proj.ID, folderKey, copyOwner); cerr == nil && cp.BlobKey != "" {
				if ok, _ := blobs.Exists(ctx, cp.BlobKey); ok {
					baseKey = cp.BlobKey
					summary = cp.Summary
					tCopy := cp.CreatedAt
					uploadedAt = &tCopy
				}
			}
		}
		if baseKey == "" && c.leaveCloudFolder(ctx, in, ss, row) {
			return false, nil
		}
		if baseKey == "" {
			reason := fmt.Sprintf("saved folder copy expired (reconnect %s to upload again)", deviceName)
			if in.isSide && row.HandoffPending {
				reason = "waiting for main thread to upload folder from " + deviceName
			}
			rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepSkipped, "skipped: "+reason, "", "")
			in.root = sandboxRoot
			in.codeNote = fmt.Sprintf("The saved folder copy for %s is no longer available (%s).", proj.Name, reason)
			rep.setNoCode(reason)
			return true, nil
		}
		if row.ChangesetBlobKey != "" {
			if ok, _ := blobs.Exists(ctx, row.ChangesetBlobKey); ok {
				changesKey = row.ChangesetBlobKey
			}
		}
		// Check if source device is currently offline for accurate copy-age copy (skip device check for side threads).
		online := true
		if !in.isSide {
			_, _, online = c.resolveDeviceSyncNode(ctx, *owner, actingUser, sourceTargetID)
		}
		age := "recently"
		if uploadedAt != nil {
			age = formatAge(time.Since(*uploadedAt)) + " ago"
		}
		if !online {
			usedOfflineCopy = true
			stepDetail = fmt.Sprintf("Folder copy from %s (device offline)", age)
		} else if changesKey != "" {
			stepDetail = fmt.Sprintf("Restored folder + %s changed %s", cloudsync.FormatInt(row.ChangesetSummary.Files), plural(row.ChangesetSummary.Files, "file", "files"))
		} else {
			stepDetail = fmt.Sprintf("Folder copy from %s · from %s", age, deviceName)
		}
		if !in.isSide {
			exp := now.Add(db.DefaultCloudSyncRetention)
			row.ExpiresAt = &exp
			rowCopy := row
			pendingPersist = &rowCopy
		}
	}

	// Unpack base archive (+ optional latest thread change set) into /workspace/<folderName>
	// with a sandbox-only git baseline commit. Only clear HandoffPending after unpack succeeds!
	sbSync, err := c.resolveSandboxSyncNode(ctx, *in.thread, in.cl.started.NodeID)
	if err != nil {
		safe := safeSyncStepError("Couldn't reach sandbox for folder sync", err)
		rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, safe, "", "")
		return true, errors.New(safe)
	}
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepRunning, "Unpacking into "+folderName, "", "Unpacking "+folderName)
	if _, err := cloudsync.PushToNode(ctx, sbSync.CloudSync, blobs, baseKey, changesKey, cloudsync.Request{
		Kind:   cloudsync.Folder,
		Dir:    sandboxDir,
		Limits: cloudsync.Policy(),
	}); err != nil {
		safe := safeSyncStepError("Couldn't unpack folder in sandbox", err)
		rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepError, safe, "", "")
		return true, errors.New(safe)
	}
	if pendingPersist != nil {
		if _, serr := ss.UpsertCloudThreadSync(ctx, *pendingPersist); serr != nil {
			return true, serr
		}
	}

	rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		for i := range st.Steps {
			if st.Steps[i].ID == protocol.CheckoutStepFolderSync {
				st.Steps[i].Percent = nil
			}
		}
	})
	rep.cloudStep(protocol.CheckoutStepFolderSync, "Upload folder", protocol.CheckoutStepCompleted, stepDetail, "", "")
	in.repoPath = sandboxDir
	in.folderMode = true
	in.codeNote = ""
	in.folderBrief = buildFolderBrief(sandboxDir, proj.Name, deviceName, summary, uploadedAt, usedOfflineCopy)
	return true, nil
}

// cloudApplyLocalChangesStep runs at StepLocalChanges (right after StepGitCheckout) for git
// projects moved via Continue in cloud (or restoring saved sandbox work for git-imported threads).
func (c *Coordinator) cloudApplyLocalChangesStep(ctx context.Context, in *cloudInjector) error {
	if in.folderMode || in.repoPath == "" {
		return nil
	}
	ss, blobs, uploader, ok := c.cloudSyncReady()
	if !ok {
		return nil
	}
	owner := in.ownerThread()
	row, err := ss.GetCloudThreadSync(ctx, owner.ID)
	if err != nil {
		return nil
	}
	if row.Mode != "git_overlay" && !row.HandoffPending {
		return nil
	}
	rep := in.cl.rep
	workdir := firstNonEmptyStr(in.worktree, in.repoPath)
	branch := strings.TrimSpace(owner.Branch)
	deviceName := firstNonEmptyStr(row.HandoffSourceDeviceName, "your device")
	staysAway := folderStaysAway(in.cl.project, row)

	// Reused or resumed sandbox: only skip applying when the overlay marker actually exists on disk.
	if (in.cl.reused || in.cl.started.Resumed) && (!row.HandoffPending || in.isSide || staysAway) {
		checkRes, cerr := in.cl.exec.ExecOnce(ctx, target.ExecRequest{
			Command: `d=$(git -C ` + target.ShellQuote(workdir) + ` rev-parse --git-dir 2>/dev/null) && case "$d" in /*) ;; *) d=` + target.ShellQuote(workdir) + `/"$d" ;; esac && test -f "$d/cloud-overlay.json"`,
			Shell:   true,
			Timeout: 15 * time.Second,
		})
		if cerr == nil && checkRes.ExitCode == 0 {
			in.gitImported = row.GitImported
			in.gitBaseSHA = firstNonEmptyStr(row.ChangesetSummary.Base, row.HandoffSummary.Base)
			return nil
		}
	}
	if staysAway { // the checkout stays as it is
		return nil
	}

	now := time.Now().UTC()
	var (
		bundleKey      string
		summary        cloudsync.Summary
		stepDetail     string
		pendingPersist *db.CloudThreadSyncRow
	)

	if row.HandoffPending && !in.isSide {
		actingUser := TurnActingUser(*owner, in.l.turnRecord.UserID)
		sourceTargetID := row.HandoffSourceTargetID
		if row.HandoffRequestedBy != "" && actingUser != "" && actingUser != row.HandoffRequestedBy {
			sourceTargetID = ""
		}
		devSync, tgt, online := c.resolveDeviceSyncNode(ctx, *owner, actingUser, sourceTargetID)
		if online && tgt.Name != "" {
			deviceName = strings.TrimSpace(tgt.Name)
		}
		if online && strings.TrimSpace(row.HandoffSourcePath) != "" {
			if why := deviceNeedsUpdate(devSync); why != "" {
				return localWorkMissing(rep, "The local work on "+deviceName+" can't come along: "+why)
			}
			rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepRunning, "Packing from "+deviceName, "", "Packing local changes from "+deviceName)
			branch := c.branchOnDevice(ctx, devSync, tgt, row)
			pull, perr := cloudsync.PullFromNode(ctx, devSync.CloudSync, uploader, cloudsync.PullRequest{
				WorkspaceID: owner.WorkspaceID,
				ProjectID:   owner.ProjectID,
				ThreadID:    owner.ID,
				UserID:      actingUser,
				FolderKey:   "git",
				NodeReq: cloudsync.Request{
					Kind:    cloudsync.Git,
					Dir:     row.HandoffSourcePath,
					Branch:  firstNonEmptyStr(row.HandoffSourceBranch, branch), // it refuses when another one is checked out
					Default: in.cl.repo.DefaultBranch,
					Limits:  cloudsync.Policy(),
				},
				OnProgress: cloudStepPercentReporter(rep, protocol.CheckoutStepLocalChanges),
			})
			if perr != nil {
				// Keep HandoffPending = true on transient upload errors so retries resume from saved parts!
				if why := cloudsync.Refusal(perr); why != "" {
					return localWorkMissing(rep, "The local work on "+deviceName+" can't come along: "+why)
				}
				return localWorkMissing(rep, safeSyncStepError("Couldn't pack local changes from "+deviceName, perr))
			}
			if pull.Empty {
				row.HandoffPending = false
				_, _ = ss.UpsertCloudThreadSync(ctx, row)
				detail := "skipped: no unpushed commits or local edits"
				if note := formatSkippedNote(pull.Summary); note != "" {
					detail += " · " + note
				}
				rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepSkipped, detail, "", "")
				return nil
			}
			exp := now.Add(db.DefaultCloudSyncRetention)
			bundleKey = pull.BlobKey
			summary = pull.Summary
			row.Mode = "git_overlay"
			row.GitImported = true
			row.HandoffPending = false
			row.HandoffBlobKey = pull.BlobKey
			row.HandoffSHA256 = pull.ArchiveSHA256
			row.HandoffSummary = pull.Summary
			row.HandoffAt = &now
			keepLeft(&row, pull, branch, strings.TrimSpace(owner.Branch))
			row.ExpiresAt = &exp
			rowCopy := row
			pendingPersist = &rowCopy
			stepDetail = formatGitOverlayDetail(pull.Summary, deviceName)
		} else if row.HandoffBlobKey != "" {
			if ok, _ := blobs.Exists(ctx, row.HandoffBlobKey); ok {
				bundleKey = row.HandoffBlobKey
				summary = row.HandoffSummary
				age := "earlier"
				if row.HandoffAt != nil {
					age = formatAge(time.Since(*row.HandoffAt)) + " ago"
				}
				row.HandoffPending = false
				rowCopy := row
				pendingPersist = &rowCopy
				stepDetail = fmt.Sprintf("from %s · %s (device offline)", deviceName, age)
			}
		} else {
			if row.HandoffRequestedBy != "" && actingUser != "" && actingUser != row.HandoffRequestedBy {
				return localWorkMissing(rep, "The local work on "+deviceName+" comes along only with a message of the person who asked for it")
			}
			return localWorkMissing(rep, "The local work on "+deviceName+" didn't come along: the device is offline")
		}
	} else if row.GitImported || (in.isSide && row.HandoffBlobKey != "") {
		// Rebuilding a fresh sandbox for a git-imported thread after an idle kill (including side cold-start).
		// HandoffBlobKey holds the latest git bundle (ChangesetBlobKey holds the downloadable patch).
		bundleKey = row.HandoffBlobKey
		summary = row.HandoffSummary
		if bundleKey != "" {
			if ok, _ := blobs.Exists(ctx, bundleKey); !ok {
				bundleKey = ""
			}
		}
		if bundleKey == "" && row.GitImported && !in.isSide {
			return localWorkMissing(rep, "The saved copy of the thread's local work is no longer there")
		}
		if bundleKey == "" {
			return nil
		}
		stepDetail = formatGitOverlayDetail(summary, "cloud copy")
	}

	if bundleKey == "" {
		return nil
	}

	sbSync, err := c.resolveSandboxSyncNode(ctx, *in.thread, in.cl.started.NodeID)
	if err != nil {
		safe := safeSyncStepError("Couldn't reach sandbox for local changes", err)
		rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepError, safe, "", "")
		return errors.New(safe)
	}
	rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepRunning, "Applying in sandbox", "", "Applying local changes")
	if _, err := cloudsync.PushToNode(ctx, sbSync.CloudSync, blobs, bundleKey, "", cloudsync.Request{
		Kind:   cloudsync.Git,
		Dir:    workdir,
		Branch: branch,
		Limits: cloudsync.Policy(),
	}); err != nil {
		return localWorkMissing(rep, safeSyncStepError("Couldn't apply local changes in sandbox", err))
	}
	if pendingPersist != nil {
		if _, serr := ss.UpsertCloudThreadSync(ctx, *pendingPersist); serr != nil {
			return serr
		}
	}

	rep.cloudStep(protocol.CheckoutStepLocalChanges, "Apply local changes", protocol.CheckoutStepCompleted, stepDetail, "", "")
	in.gitImported = true
	in.gitBaseSHA = summary.Base
	return nil
}

// CaptureCloudChanges saves a running sandbox's folder change set (or git-imported overlay)
// back to the server blob store. Called at end-of-turn, before any kill, and before Continue on device.
// handled: the thread works on such a copy. notCopied names the files that the copy left out ("" = none).
func (c *Coordinator) CaptureCloudChanges(ctx context.Context, sandboxNodeID string, thread protocol.Thread, workdir string) (handled bool, notCopied string, err error) {
	ss, _, uploader, ok := c.cloudSyncReady()
	if !ok || strings.TrimSpace(workdir) == "" {
		return false, "", nil
	}
	row, err := ss.GetCloudThreadSync(ctx, thread.ID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		// Not known is not "no": without this the save would look like one of a thread without a branch.
		return true, "", fmt.Errorf("look up the thread's folder copy: %w", err)
	}
	if err != nil || (row.Mode != "folder" && !row.GitImported) {
		return false, "", nil
	}
	sbSync, err := c.resolveSandboxSyncNode(ctx, thread, sandboxNodeID)
	if err != nil {
		return true, "", errors.Join(err, noteNotNewest(ctx, ss, row, "the sandbox couldn't be reached"))
	}
	now := time.Now().UTC()
	exp := now.Add(db.DefaultCloudSyncRetention)

	// Until the new copy is stored, the one before counts as older: whatever stops this save, nobody takes that one for the
	// thread's work (TON-372).
	if err := noteNotNewest(ctx, ss, row, cloudsync.NotFinished); err != nil {
		return true, "", err
	}
	if row.Mode == "folder" {
		notCopied, err := captureCloudFolder(ctx, ss, uploader, sbSync, row, thread, workdir)
		return true, notCopied, err
	}

	// Git-imported thread: capture updated bundle (for rebuilding fresh sandboxes) AND a
	// self-contained unified patch (for offline Download changes, without needing base on server).
	baseSHA := firstNonEmptyStr(row.HandoffSummary.Base, row.ChangesetSummary.Base)
	at := c.packsFrom(ctx, sandboxNodeID, workdir, thread, row.BaseSummary.CloudBranch)
	pullBundle, perr := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: thread.WorkspaceID,
		ProjectID:   thread.ProjectID,
		ThreadID:    thread.ID,
		UserID:      thread.CreatedByUserID,
		FolderKey:   "git-bundle",
		NodeReq: cloudsync.Request{
			Kind:   cloudsync.Git,
			Dir:    workdir,
			Branch: at.on,
			Base:   baseSHA,
			Limits: cloudsync.Policy(),
		},
	})
	if perr != nil {
		return true, "", errors.Join(perr, noteNotNewest(ctx, ss, row, firstNonEmptyStr(cloudsync.Refusal(perr), "it couldn't be packed")))
	}
	if pullBundle.Empty {
		why, left := cloudsync.AllUndone, notCopiedText(pullBundle.Summary)
		if left != "" {
			if why = onlyNotCopied + ": " + left; len(pullBundle.Summary.Skipped)+len(pullBundle.Summary.LeftOut) == 0 {
				why = onlyNotCopied + " (" + left + ")" // a number, which everybody may read
			}
		}
		return true, left, noteNotNewest(ctx, ss, row, why)
	}
	row.HandoffBlobKey = pullBundle.BlobKey
	row.HandoffSHA256 = pullBundle.ArchiveSHA256
	row.HandoffSummary = pullBundle.Summary
	row.HandoffSummary.Branch, row.HandoffSummary.Elsewhere = at.branch, at.elsewhere()
	row.HandoffAt, row.ExpiresAt = &now, &exp
	// Stored now: the patch below may take the rest of the time. The one of the save before is gone.
	row.ChangesetBlobKey, row.ChangesetSHA256, row.ChangesetBytes, row.ChangesetSummary, row.ChangesetAt = "", "", 0, cloudsync.Summary{}, nil
	if err := storeSync(ctx, ss, row); err != nil {
		return true, "", err
	}

	pullPatch, patchErr := cloudsync.PullFromNode(ctx, sbSync.CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: thread.WorkspaceID,
		ProjectID:   thread.ProjectID,
		ThreadID:    thread.ID,
		UserID:      thread.CreatedByUserID,
		FolderKey:   "git-patch",
		NodeReq: cloudsync.Request{
			Kind:   cloudsync.GitPatch,
			Dir:    workdir,
			Branch: at.on,
			Base:   baseSHA,
			Limits: cloudsync.Policy(),
		},
	})
	if patchErr != nil { // only for a download; the work is stored
		log.Printf("cloud sync: thread %s: make the patch: %s", thread.ID, errkind.Of(patchErr))
	} else if !pullPatch.Empty {
		row.ChangesetBlobKey = pullPatch.BlobKey
		row.ChangesetSHA256 = pullPatch.ArchiveSHA256
		row.ChangesetBytes = pullPatch.ArchiveBytes
		row.ChangesetSummary = pullPatch.Summary
		row.ChangesetAt = &now
		err = storeSync(ctx, ss, row)
	}
	return true, notCopiedText(pullBundle.Summary), err
}

// ApplyCloudChangesToDevice downloads the thread's latest folder change set and applies it
// file-by-file onto targetID at destPath (unchanged files overwritten, conflicts written as
// <name>.cloud). actorUserID is the caller/acting user checked against personal-device ownership.
// If the device is offline, queues PendingReturnTargetID so it applies later.
func (c *Coordinator) ApplyCloudChangesToDevice(ctx context.Context, thread protocol.Thread, actorUserID, targetID, destPath string) (*protocol.CloudApplyResult, bool, error) {
	ss, blobs, _, ok := c.cloudSyncReady()
	if !ok {
		return nil, false, nil
	}
	row, err := ss.GetCloudThreadSync(ctx, thread.ID)
	if err != nil {
		return nil, false, nil
	}
	if gitWorkToReturn(row) {
		return c.returnGitWork(ctx, ss, blobs, row, thread, actorUserID, targetID, destPath)
	}
	if row.Mode != "folder" || row.ChangesetBlobKey == "" || row.BaseBlobKey == "" {
		return nil, false, nil
	}
	if why := notNewest(row); why != "" {
		c.sayNotBack(ctx, thread, targetID, why)
		return nil, false, nil
	}
	if strings.TrimSpace(destPath) == "" && targetID == row.BaseSourceTargetID {
		destPath = row.BaseSourcePath
	}
	tgt, _ := c.store.GetTarget(ctx, targetID)
	deviceName := firstNonEmptyStr(strings.TrimSpace(tgt.Name), row.BaseSourceDeviceName, "device")
	if strings.TrimSpace(destPath) == "" {
		row.PendingReturnTargetID = targetID
		_, _ = ss.UpsertCloudThreadSync(ctx, row)
		msg := fmt.Sprintf("no local folder recorded on %s · download changes from the Cloud menu", deviceName)
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepSkipped, "Cloud changes not applied", msg)
		return nil, false, errors.New("destination folder path on device is unknown")
	}
	devSync, devTgt, online := c.resolveDeviceSyncNode(ctx, thread, actorUserID, targetID)
	if devTgt.ID != "" {
		tgt = devTgt
	}
	if strings.TrimSpace(tgt.Name) != "" {
		deviceName = strings.TrimSpace(tgt.Name)
	}
	if !online {
		row.PendingReturnTargetID = targetID
		_, _ = ss.UpsertCloudThreadSync(ctx, row)
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepSkipped, "Cloud changes pending", fmt.Sprintf("waiting for %s · download changes anytime", deviceName))
		return nil, false, nil
	}
	if why := deviceNeedsUpdate(devSync); why != "" {
		row.PendingReturnTargetID = targetID
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepSkipped, "Cloud changes pending", why+" · download changes anytime")
		return nil, false, storeSync(ctx, ss, row)
	}

	resp, err := cloudsync.PushToNode(ctx, devSync.CloudSync, blobs, row.ChangesetBlobKey, row.BaseBlobKey, cloudsync.Request{
		Kind:   cloudsync.Changes,
		Dir:    destPath,
		Limits: cloudsync.Policy(),
	})
	if err != nil {
		row.PendingReturnTargetID = targetID
		_, _ = ss.UpsertCloudThreadSync(ctx, row)
		c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepError, "Cloud changes not applied", err.Error()+" · download changes anytime")
		return nil, false, err
	}
	now := time.Now().UTC()
	res := protocol.CloudApplyResult{
		Files:      resp.Applied.Files,
		Conflicts:  resp.Applied.Conflicts,
		TargetID:   targetID,
		TargetName: deviceName,
		AppliedAt:  now.Format(time.RFC3339),
	}
	row.ChangesetAppliedAt = &now
	row.ChangesetApplyResult = &res
	row.PendingReturnTargetID = ""
	_, _ = ss.UpsertCloudThreadSync(ctx, row)

	c.publishApplyCheckoutStatus(thread, tgt, protocol.CheckoutStepCompleted, "Cloud changes applied", formatAppliedDetail(res.Files, res.Conflicts))
	return &res, true, nil
}

// maybeApplyPendingCloudChanges applies a queued cloud change set when a thread starts a turn
// back on its device after the device reconnects.
func (c *Coordinator) maybeApplyPendingCloudChanges(ctx context.Context, thread protocol.Thread, actorUserID string, tgtCfg protocol.ExecutionTarget, cwd string) {
	ss, _, _, ok := c.cloudSyncReady()
	if !ok {
		return
	}
	row, err := ss.GetCloudThreadSync(ctx, thread.ID)
	if err != nil || row.PendingReturnTargetID == "" || row.PendingReturnTargetID != tgtCfg.ID || row.ChangesetBlobKey == "" || row.ChangesetAppliedAt != nil {
		return
	}
	if _, _, err := c.ApplyCloudChangesToDevice(ctx, thread, actorUserID, tgtCfg.ID, cwd); err != nil {
		log.Printf("cloud sync: deferred apply for thread %s on %s: %s", thread.ID, tgtCfg.ID, errkind.Of(err))
	}
}

func (c *Coordinator) publishApplyCheckoutStatus(thread protocol.Thread, tgt protocol.ExecutionTarget, stepStatus, label, detail string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	st := &protocol.ThreadCheckoutStatus{
		Phase:      protocol.CheckoutPhaseReady,
		TargetID:   tgt.ID,
		TargetName: strings.TrimSpace(tgt.Name),
		StartedAt:  now,
		UpdatedAt:  now,
		Steps: []protocol.CheckoutStep{{
			ID:          protocol.CheckoutStepApplyBack,
			Label:       label,
			Status:      stepStatus,
			Detail:      detail,
			StartedAt:   now,
			CompletedAt: now,
		}},
	}
	if setter, ok := c.store.(interface {
		SetThreadCheckoutStatus(context.Context, string, *protocol.ThreadCheckoutStatus) error
	}); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = setter.SetThreadCheckoutStatus(ctx, thread.ID, st)
		cancel()
	}
	if c.broadcaster != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: thread.WorkspaceID,
			Type:        "thread.checkout",
			ThreadID:    thread.ID,
			Checkout:    st,
		}
		if ev.ScopeToThread(thread) {
			c.broadcaster.BroadcastWorkspaceEvent(ev)
		}
	}
}

// --- Formatting helpers ---

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func formatSkippedNote(s cloudsync.Summary) string {
	var parts []string
	if s.Secrets > 0 {
		parts = append(parts, fmt.Sprintf("%s %s skipped", cloudsync.FormatInt(s.Secrets), plural(s.Secrets, "secret file", "secret files")))
	}
	if len(s.Skipped) > 0 {
		parts = append(parts, fmt.Sprintf("%s %s skipped", cloudsync.FormatInt(len(s.Skipped)), plural(len(s.Skipped), "large file", "large files")))
	}
	return strings.Join(parts, " · ")
}

func formatFolderStepDetail(s cloudsync.Summary, deviceName string, reused bool) string {
	parts := []string{
		fmt.Sprintf("%s %s", cloudsync.FormatInt(s.Files), plural(s.Files, "file", "files")),
		cloudsync.Size(s.Bytes),
		"from " + deviceName,
	}
	if reused {
		parts = append(parts, "unchanged")
	}
	if note := formatSkippedNote(s); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, " · ")
}

func formatGitOverlayDetail(s cloudsync.Summary, source string) string {
	var parts []string
	if s.Commits > 0 {
		parts = append(parts, fmt.Sprintf("%s %s", cloudsync.FormatInt(s.Commits), plural(s.Commits, "commit", "commits")))
	}
	if s.Files > 0 {
		parts = append(parts, fmt.Sprintf("%s %s from %s", cloudsync.FormatInt(s.Files), plural(s.Files, "file", "files"), source))
	} else if len(parts) > 0 {
		parts[len(parts)-1] += " from " + source
	} else {
		parts = append(parts, "from "+source)
	}
	if note := formatSkippedNote(s); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, " · ")
}

func formatAppliedDetail(files int, conflicts []string) string {
	var parts []string
	if files > 0 || len(conflicts) == 0 {
		if files == 0 {
			parts = append(parts, "no changes to apply")
		} else {
			parts = append(parts, fmt.Sprintf("%s %s", cloudsync.FormatInt(files), plural(files, "file", "files")))
		}
	}
	if len(conflicts) > 0 {
		shown := conflicts
		extra := 0
		if len(shown) > 3 {
			extra = len(shown) - 3
			shown = shown[:3]
		}
		list := strings.Join(shown, ", ")
		if extra > 0 {
			list += fmt.Sprintf(", +%d more", extra)
		}
		parts = append(parts, fmt.Sprintf("%d %s (%s)", len(conflicts), plural(len(conflicts), "conflict", "conflicts"), list))
	}
	return strings.Join(parts, " · ")
}

func buildFolderBrief(sandboxDir, projectName, deviceName string, s cloudsync.Summary, uploadedAt *time.Time, offline bool) string {
	var b strings.Builder
	b.WriteString("## Cloud sandbox (local folder copy)\n")
	b.WriteString(fmt.Sprintf("Your workspace %s contains a copy of %s from %s", sandboxDir, firstNonEmptyStr(projectName, "the folder"), deviceName))
	if uploadedAt != nil {
		if offline {
			b.WriteString(fmt.Sprintf(" (uploaded %s ago; device is currently offline)", formatAge(time.Since(*uploadedAt))))
		} else {
			b.WriteString(fmt.Sprintf(" (uploaded %s ago)", formatAge(time.Since(*uploadedAt))))
		}
	}
	b.WriteString(". The local git repository in this sandbox is a baseline commit used only to track changes and has no remote; do not try to push. Your edits are saved back to ton618 at the end of each turn and before the sandbox ends.")
	if s.Secrets > 0 {
		b.WriteString(fmt.Sprintf(" %d %s stayed on the device.", s.Secrets, plural(s.Secrets, "secret file", "secret files")))
	}
	if len(s.Skipped) > 0 {
		limit := min(len(s.Skipped), 20)
		b.WriteString(fmt.Sprintf(" %d %s over the per-file size cap were not copied: %s.", len(s.Skipped), plural(len(s.Skipped), "file", "files"), strings.Join(s.Skipped[:limit], ", ")))
	}
	return b.String()
}
