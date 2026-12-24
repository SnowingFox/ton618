package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// sandboxCredentialScope is the server-verified identity and project boundary for a cloud sandbox
// node (id.Kind == "sandbox") requesting a git credential or git commit identity (TON-257).
type sandboxCredentialScope struct {
	sandbox      db.CloudSandboxRow
	ownerThread  protocol.Thread
	project      protocol.Project
	hasProject   bool
	sideThread   bool // true if req.ThreadID names a side thread OR a side-thread turn holds the sandbox
	actingUserID string
}

func (s *Server) auditSandboxCredentialDenied(workspaceID string, id node.NodeIdentity, reason string, extra map[string]any) {
	if s.telemetry == nil {
		return
	}
	detail := map[string]any{"kind": id.Kind, "sandboxId": id.MachineID, "reason": reason}
	for k, v := range extra {
		detail[k] = v
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time:        time.Now().UTC(),
		WorkspaceID: workspaceID,
		ActorKind:   "node",
		ActorID:     id.NodeID,
		Action:      "node.credential",
		Resource:    "sandbox:" + id.MachineID,
		Outcome:     "denied",
		Detail:      detail,
	})
}

// resolveSandboxCredentialScope enforces fail-closed cloud sandbox credential boundaries (TON-257):
//   - loads the sandbox row from DB up front (never falls back to workspace-only principals);
//   - rejects prebuilds, non-thread sandboxes, empty ThreadID, and non-running (killed/failed/
//     killing/paused/pausing/creating) sandboxes;
//   - binds the owning main thread from DB and rejects unrelated claimed reqThreadIDs;
//   - marks the scope read-only whenever reqThreadID names a side thread OR any side-thread turn
//     currently holds the sandbox, refusing write credentials even if TON618_THREAD_ID was unset or
//     forged to the parent thread's ID;
//   - resolves the owning thread's project repository when requireProject is true.
func (s *Server) resolveSandboxCredentialScope(ctx context.Context, id node.NodeIdentity, workspaceID, reqThreadID, action string, requireProject bool) (sandboxCredentialScope, error) {
	var out sandboxCredentialScope
	sandboxID := strings.TrimSpace(id.MachineID)
	if s.db == nil || sandboxID == "" {
		s.auditSandboxCredentialDenied(workspaceID, id, "missing_sandbox_id", nil)
		return out, errors.New("sandbox is not authorized for credentials")
	}
	sb, err := s.db.GetCloudSandbox(ctx, sandboxID)
	if err != nil {
		s.auditSandboxCredentialDenied(workspaceID, id, "sandbox_not_found", nil)
		return out, errors.New("sandbox not found")
	}
	if sb.WorkspaceID != workspaceID {
		s.auditSandboxCredentialDenied(workspaceID, id, "workspace_mismatch", nil)
		return out, errors.New("sandbox does not belong to this workspace")
	}
	if sb.Kind != string(protocol.CloudSandboxKindThread) {
		s.auditSandboxCredentialDenied(workspaceID, id, "non_thread_sandbox", map[string]any{"sandboxKind": sb.Kind})
		return out, errors.New("prebuild and non-thread sandboxes cannot mint credentials")
	}
	if sb.State != protocol.CloudSandboxRunning {
		s.auditSandboxCredentialDenied(workspaceID, id, "sandbox_not_running", map[string]any{"state": string(sb.State)})
		return out, fmt.Errorf("sandbox is %s and cannot mint credentials", sb.State)
	}
	ownerThreadID := strings.TrimSpace(sb.ThreadID)
	if ownerThreadID == "" {
		s.auditSandboxCredentialDenied(workspaceID, id, "no_bound_thread", nil)
		return out, errors.New("sandbox is not bound to a thread")
	}
	ownerThread, err := s.db.GetThread(ctx, ownerThreadID)
	if err != nil || ownerThread.WorkspaceID != workspaceID || strings.TrimSpace(ownerThread.ParentThreadID) != "" {
		s.auditSandboxCredentialDenied(workspaceID, id, "invalid_owner_thread", map[string]any{"boundThreadId": ownerThreadID})
		return out, errors.New("sandbox thread is not authorized for credentials")
	}

	sideThread := false
	claimed := strings.TrimSpace(reqThreadID)
	mismatch := func(why string) (sandboxCredentialScope, error) {
		s.auditSandboxCredentialDenied(workspaceID, id, "thread_mismatch", map[string]any{
			"claimedThreadId": claimed,
			"boundThreadId":   ownerThread.ID,
		})
		return out, errors.New(why)
	}
	shared, err := s.diskIsShared(ctx, sb.ID)
	if err != nil {
		return out, errors.New("the sandbox's threads can't be read")
	}
	if shared && claimed == "" {
		return mismatch("a shared sandbox has to say which thread asks")
	}
	actingUID := ownerThread.CreatedByUserID
	if claimed != "" && claimed != ownerThread.ID {
		reqTh, terr := s.db.GetThread(ctx, claimed)
		if terr != nil || reqTh.WorkspaceID != workspaceID {
			return mismatch("thread does not belong to this sandbox")
		}
		worker := reqTh
		if strings.TrimSpace(reqTh.ParentThreadID) != "" {
			parent, ok := s.sideThreadParent(ctx, reqTh)
			if !ok {
				return mismatch("side thread does not belong to this sandbox")
			}
			worker, sideThread = parent, true
		}
		if works, werr := s.db.ThreadWorksInSandbox(ctx, sb.ID, worker.ID); werr != nil || !works {
			return mismatch("thread does not belong to this sandbox")
		}
		ownerThread, actingUID = worker, reqTh.CreatedByUserID
	}
	if shared { // its disk may have been closed for this thread since its turn began
		if fits, ferr := s.db.CloudDiskFits(ctx, sb.ID, ownerThread.ID); ferr != nil || !fits {
			return mismatch("this thread may no longer work in this sandbox")
		}
	}

	// Refuse write credentials whenever any read-only side thread currently holds this sandbox, on any server,
	// even if the caller unset TON618_THREAD_ID or forged the parent's TON618_THREAD_ID (TON-257).
	if (s.cloud != nil && s.cloud.SideThreadHolds(ctx, sb.ID)) || s.hasActiveSideThreadTurn(ctx, workspaceID, sb) {
		sideThread = true
	}
	if action != "" && sideThread && action != string(grants.ActionRead) {
		s.auditSandboxCredentialDenied(workspaceID, id, "side_thread_write_denied", map[string]any{
			"boundThreadId":   ownerThread.ID,
			"claimedThreadId": claimed,
		})
		return out, errors.New("side threads are read-only and cannot receive write credentials")
	}

	out = sandboxCredentialScope{
		sandbox:      sb,
		ownerThread:  ownerThread,
		sideThread:   sideThread,
		actingUserID: actingUID,
	}
	if requireProject {
		projectID := strings.TrimSpace(ownerThread.ProjectID)
		if projectID == "" {
			s.auditSandboxCredentialDenied(workspaceID, id, "no_project_repo", map[string]any{"boundThreadId": ownerThread.ID})
			return out, errors.New("thread has no project repository")
		}
		proj, perr := s.db.GetProject(ctx, projectID)
		if perr != nil || proj.WorkspaceID != workspaceID || strings.TrimSpace(proj.RepoURL) == "" {
			s.auditSandboxCredentialDenied(workspaceID, id, "no_project_repo", map[string]any{
				"boundThreadId": ownerThread.ID,
				"projectId":     projectID,
			})
			return out, errors.New("project has no repository URL")
		}
		out.project = proj
		out.hasProject = true
	}
	return out, nil
}

// hasActiveSideThreadTurn checks in-memory active coordinator turns for any side thread whose
// parent works in sb (defense in depth alongside sandbox.Service.HasSideThreadHolder).
func (s *Server) hasActiveSideThreadTurn(ctx context.Context, workspaceID string, sb db.CloudSandboxRow) bool {
	if s.coordinator == nil || s.db == nil || sb.ThreadID == "" {
		return false
	}
	active := s.coordinator.ActiveTurns()
	for tid := range active {
		if tid == sb.ThreadID {
			continue
		}
		th, err := s.db.GetThread(ctx, tid)
		if err != nil || th.WorkspaceID != workspaceID || strings.TrimSpace(th.ParentThreadID) == "" {
			continue
		}
		if works, err := s.db.ThreadWorksInSandbox(ctx, sb.ID, th.ParentThreadID); err != nil || works {
			return true
		}
	}
	return false
}

// cleanGitHubCredentialRepo validates a git credential path for github.com, rejecting path
// traversal segments ("." / "..") and returning its canonical "repo:owner/name" resource.
func cleanGitHubCredentialRepo(reqPath string) (string, error) {
	if strings.ContainsAny(reqPath, "\r\n\x00") {
		return "", errors.New("invalid repository path")
	}
	trimmed := strings.Trim(strings.TrimSpace(reqPath), "/")
	if trimmed == "" {
		return "", errors.New("empty repository path")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", errors.New("invalid repository path")
		}
	}
	repo := node.RepoFromCredentialPath(trimmed)
	if repo == "" {
		return "", errors.New("missing repository path")
	}
	return grants.ParseGitHubResource("repo:" + repo)
}

// projectGitHubResource canonicalizes a project's RepoURL as a GitHub "repo:owner/name" resource.
// Non-GitHub URLs (e.g. GitLab or self-hosted hosts) are rejected.
func projectGitHubResource(repoURL string) (string, error) {
	raw := strings.TrimSpace(repoURL)
	if raw == "" {
		return "", errors.New("project has no repository URL")
	}
	if res, err := grants.ParseGitHubResource(raw); err == nil {
		return res, nil
	}
	ref, err := githost.ParseURL(raw)
	if err != nil || ref.HostKind != githost.HostGitHub {
		return "", errors.New("project repository is not a GitHub repository")
	}
	return grants.ParseGitHubResource("repo:" + ref.RepoPath)
}
