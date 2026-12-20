package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// verifiedWorkspaceUser returns userID only when userID is non-empty and belongs to workspaceID
// (so a project creator's sealed token can never be borrowed across workspace boundaries after
// they leave the workspace).
func (s *Server) verifiedWorkspaceUser(ctx context.Context, workspaceID, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ""
	}
	if s.cfg.AuthMode != "jwt" || s.db == nil || workspaceID == "" {
		return userID
	}
	if ok, err := s.db.IsWorkspaceMember(ctx, workspaceID, userID); err == nil && ok {
		return userID
	}
	return ""
}

// cloneWithHostToken clones repoURL on a device target using either the GitHub App (for github.com,
// keeping GitHub first-class) or userID's own sealed token (for GitLab / self-hosted HTTPS hosts).
// ok=false when no server-managed credential applies (caller falls back to plain target.CloneRepo).
func (s *Server) cloneWithHostToken(ctx context.Context, execTarget target.ExecutionTarget, workspaceID, userID, repoURL, dest, branch string) (string, bool, error) {
	if path, ok, err := s.cloneWithAppToken(ctx, execTarget, workspaceID, repoURL, dest, branch); ok {
		return path, true, err
	}
	authCtx := githost.AuthContext{
		WorkspaceID:  workspaceID,
		ActingUserID: userID,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, repoURL, authCtx)
	if err != nil || ref.HostKind == githost.HostGitHub {
		return "", false, nil
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil || strings.TrimSpace(cred.Secret) == "" {
		return "", false, nil
	}
	path, err := target.CloneRepoWithCredential(ctx, execTarget, ref.HTTPSURL, dest, branch, cred.Username, cred.Secret)
	return path, true, err
}

// cloneAuthForProject resolves HTTPS git read credentials for any project repository (GitHub App
// for github.com; for GitLab / self-hosted hosts, only a sandbox-allowed token of the project
// creator when the project opted into sharing or in local single-user mode).
func (s *Server) cloneAuthForProject(ctx context.Context, workspaceID string, proj protocol.Project) turn.CloneAuth {
	if a := s.cloneAuthFor(ctx, workspaceID, proj.RepoURL); a.State != "" || a.Token != "" {
		if a.Token != "" {
			if a.Username == "" {
				a.Username = "x-access-token"
			}
			if slug := githubapp.RepoSlugFromURL(proj.RepoURL); slug != "" {
				a.CloneURL = "https://github.com/" + slug + ".git"
			}
		}
		return a
	}
	creatorID := s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID)
	if creatorID == "" && s.cfg.AuthMode != "jwt" {
		creatorID = s.userID
	}
	allowCreator := proj.ShareCreatorGitToken || s.cfg.AuthMode != "jwt"
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: creatorID,
		AllowCreatorFallback: allowCreator,
		// Clone auth may run inside cloud sandboxes; never emit account-wide non-sandbox tokens.
		ForSandbox: true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil || ref.HostKind == githost.HostGitHub {
		return turn.CloneAuth{}
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil || strings.TrimSpace(cred.Secret) == "" {
		return turn.CloneAuth{State: "not_connected"}
	}
	return turn.CloneAuth{State: "ok", Username: cred.Username, Token: cred.Secret, CloneURL: ref.HTTPSURL}
}

// safeGitHostAuditError reduces a credential error to a fixed, non-secret audit code.
func safeGitHostAuditError(err error) string {
	switch {
	case errors.Is(err, githost.ErrSandboxTokenNotAllowed):
		return "sandbox_token_disallowed"
	case errors.Is(err, githost.ErrAuthRequired):
		return "auth_required"
	case errors.Is(err, githost.ErrBlockedHost):
		return "blocked_host"
	case errors.Is(err, githost.ErrHostUnsupported):
		return "host_unsupported"
	case errors.Is(err, db.ErrSecretsUnavailable):
		return "secrets_unavailable"
	default:
		return "credential_error"
	}
}

// brokerNonGitHubCredential serves git-over-HTTPS credentials for GitLab.com and self-hosted
// GitLab-compatible hosts to cloud sandboxes/machines via `ton618-daemon credential`.
//
// Security boundaries:
//   - Only explicitly recognized git actions ("read" | "write") are permitted; empty or unknown
//     actions fail closed so direct non-git invocations of the helper cannot extract tokens.
//   - Side threads are checked BEFORE resolving to their parent and are strictly read-only.
//   - The requested (host, repo path) MUST exactly match the thread's project RepoURL.
//   - Account-wide tokens (allow_sandbox=false) are never exposed to untrusted sandboxes;
//     only single-project tokens or explicitly opted-in tokens (allow_sandbox=true) are minted.
//   - Write operations (git push) require the acting thread creator's own token (never another
//     member's personal token). Read operations fall back to the project creator's token only
//     when the project explicitly opted into ShareCreatorGitToken (or single-user local mode).
func (s *Server) brokerNonGitHubCredential(id node.NodeIdentity, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	if p := strings.TrimSpace(req.Protocol); p != "" && p != "https" {
		return node.CredentialResultPayload{}, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}
	reqHost, err := githost.NormalizeHost(req.Host)
	if err != nil {
		return node.CredentialResultPayload{}, fmt.Errorf("invalid host %q", req.Host)
	}
	reqPath := node.FullRepoPathFromCredentialPath(req.Path)
	if reqPath == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("git credential request for %s has no repository path (set credential.useHttpPath)", reqHost)
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "read" && action != "write" {
		return node.CredentialResultPayload{}, errors.New("unrecognized git operation action; credential requests must come from a read or write git command")
	}

	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var (
		threadID  string
		actingUID string
		proj      protocol.Project
	)
	if id.Kind == "sandbox" {
		scope, serr := s.resolveSandboxCredentialScope(ctx, id, workspaceID, req.ThreadID, action, true)
		if serr != nil {
			return node.CredentialResultPayload{}, serr
		}
		// Non-GitHub write pushes require an explicit thread ID; server-initiated read fetches
		// (e.g. fetchCheckout on resume) may omit TON618_THREAD_ID.
		if strings.TrimSpace(req.ThreadID) == "" && action != "read" {
			s.auditSandboxCredentialDenied(workspaceID, id, "missing_thread_id", map[string]any{
				"host":          reqHost,
				"action":        action,
				"boundThreadId": scope.ownerThread.ID,
			})
			return node.CredentialResultPayload{}, fmt.Errorf("no active thread authorized to request credentials for %s", reqHost)
		}
		threadID = scope.ownerThread.ID
		actingUID = scope.actingUserID
		proj = scope.project
	} else {
		// Check side-thread status BEFORE credentialThread maps a side thread to its parent.
		sideThread := s.isSideThreadRequest(ctx, workspaceID, req.ThreadID)
		if sideThread && action != "read" {
			return node.CredentialResultPayload{}, errors.New("side threads are read-only and cannot receive write credentials")
		}
		threadID = s.credentialThread(ctx, id, workspaceID, req.ThreadID)
		if sideThread && threadID == "" {
			return node.CredentialResultPayload{}, errors.New("side thread does not belong to this node")
		}
		if threadID == "" || s.db == nil {
			return node.CredentialResultPayload{}, fmt.Errorf("no active thread authorized to request credentials for %s", reqHost)
		}
		th, terr := s.db.GetThread(ctx, threadID)
		if terr != nil || strings.TrimSpace(th.ProjectID) == "" {
			return node.CredentialResultPayload{}, fmt.Errorf("thread has no project repository for %s", reqHost)
		}
		// Preserve the side thread's own creator as the acting user when a side thread made the request.
		actingUID = th.CreatedByUserID
		if sideThread && strings.TrimSpace(req.ThreadID) != "" {
			if sideRow, serr := s.db.GetThread(ctx, strings.TrimSpace(req.ThreadID)); serr == nil && sideRow.WorkspaceID == workspaceID {
				actingUID = sideRow.CreatedByUserID
			}
		}
		var perr error
		proj, perr = s.db.GetProject(ctx, th.ProjectID)
		if perr != nil || proj.WorkspaceID != workspaceID || strings.TrimSpace(proj.RepoURL) == "" {
			return node.CredentialResultPayload{}, fmt.Errorf("project has no repository URL for %s", reqHost)
		}
	}
	projRef, err := githost.ParseURL(proj.RepoURL)
	if err != nil {
		return node.CredentialResultPayload{}, errors.New("project repository URL is not valid")
	}
	if !strings.EqualFold(reqHost, projRef.Host) || !strings.EqualFold(reqPath, projRef.RepoPath) {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: "githost:" + reqHost + "/" + reqPath, Outcome: "denied",
			Detail: map[string]any{"reason": "repo_mismatch", "threadId": threadID, "projectRepo": projRef.NormalizedRemote()},
		})
		return node.CredentialResultPayload{}, fmt.Errorf("credential request for %s/%s does not match this thread's project repository", reqHost, reqPath)
	}

	write := action == "write"
	verifiedActing := s.verifiedWorkspaceUser(ctx, workspaceID, actingUID)
	verifiedCreator := s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID)
	if verifiedActing == "" && s.cfg.AuthMode != "jwt" {
		verifiedActing = s.userID
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ActingUserID:         verifiedActing,
		ProjectCreatorUserID: verifiedCreator,
		Write:                write,
		AllowCreatorFallback: !write && (proj.ShareCreatorGitToken || s.cfg.AuthMode != "jwt"),
		ForSandbox:           true,
	}
	ref, prov, err := s.gitHostRegistry().Resolve(ctx, proj.RepoURL, authCtx)
	if err != nil {
		return node.CredentialResultPayload{}, err
	}
	cred, err := prov.GitCredentials(ctx, ref, authCtx)
	if err != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "denied",
			Detail: map[string]any{"threadId": threadID, "action": action, "error": safeGitHostAuditError(err)},
		})
		return node.CredentialResultPayload{}, err
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
		Action: "credential.mint", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "allowed",
		Detail: map[string]any{"threadId": threadID, "action": action, "source": cred.Source},
	})
	out := node.CredentialResultPayload{
		Username: cred.Username,
		Password: cred.Secret,
	}
	if cred.ExpiresAt != nil {
		out.ExpiresAt = cred.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}
