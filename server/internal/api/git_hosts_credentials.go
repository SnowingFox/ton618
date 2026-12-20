package api

import (
	"context"
	"fmt"
	"strings"
	"time"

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
// keeping GitHub first-class) or the user's sealed token (for GitLab / self-hosted HTTPS hosts).
// ok=false when no server-managed credential applies (caller falls back to plain target.CloneRepo).
func (s *Server) cloneWithHostToken(ctx context.Context, execTarget target.ExecutionTarget, workspaceID, userID, repoURL, dest, branch string) (string, bool, error) {
	if path, ok, err := s.cloneWithAppToken(ctx, execTarget, workspaceID, repoURL, dest, branch); ok {
		return path, true, err
	}
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: userID,
		ActingUserID:         userID,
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
// for github.com; project creator's sealed token for GitLab / self-hosted GitLab-compatible hosts).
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
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID),
	}
	if authCtx.ProjectCreatorUserID == "" && s.cfg.AuthMode != "jwt" {
		authCtx.ProjectCreatorUserID = s.userID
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

// brokerNonGitHubCredential serves git-over-HTTPS credentials for GitLab.com and self-hosted
// GitLab-compatible hosts to cloud sandboxes/machines via `ton618-daemon credential`.
//
// Security boundary:
//   - Only a live thread running on the requesting sandbox/machine may mint a credential.
//   - The requested (host, repo path) MUST exactly match that thread's project RepoURL so an
//     agent cannot pivot a user's token to arbitrary repositories on the same host.
//   - Resolves the project creator's (or thread creator's) sealed token, verifies workspace
//     membership, and audits every mint decision without the secret.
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
	workspaceID := id.WorkspaceID
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	threadID := s.credentialThread(ctx, id, workspaceID, req.ThreadID)
	// Cloud sandboxes map 1:1 to a single thread: server-initiated fetches (e.g. fetchCheckout on
	// sandbox resume) invoke git without TON618_THREAD_ID in the environment, so fall back to the
	// live sandbox row's bound thread when id.Kind == "sandbox" and req.ThreadID is empty.
	if threadID == "" && s.db != nil && id.Kind == "sandbox" && strings.TrimSpace(id.MachineID) != "" && strings.TrimSpace(req.ThreadID) == "" {
		if sb, serr := s.db.GetCloudSandbox(ctx, id.MachineID); serr == nil &&
			sb.WorkspaceID == workspaceID && !sb.State.Terminal() && strings.TrimSpace(sb.ThreadID) != "" {
			threadID = sb.ThreadID
		}
	}
	if threadID == "" || s.db == nil {
		return node.CredentialResultPayload{}, fmt.Errorf("no active thread authorized to request credentials for %s", reqHost)
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil || strings.TrimSpace(th.ProjectID) == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("thread has no project repository for %s", reqHost)
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if err != nil || proj.WorkspaceID != workspaceID || strings.TrimSpace(proj.RepoURL) == "" {
		return node.CredentialResultPayload{}, fmt.Errorf("project has no repository URL for %s", reqHost)
	}
	projRef, err := githost.ParseURL(proj.RepoURL)
	if err != nil {
		return node.CredentialResultPayload{}, fmt.Errorf("project repository URL is not valid")
	}
	if !strings.EqualFold(reqHost, projRef.Host) || !strings.EqualFold(reqPath, projRef.RepoPath) {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: "githost:" + reqHost + "/" + reqPath, Outcome: "denied",
			Detail: map[string]any{"reason": "repo_mismatch", "threadId": threadID, "projectRepo": projRef.NormalizedRemote()},
		})
		return node.CredentialResultPayload{}, fmt.Errorf("credential request for %s/%s does not match this thread's project repository", reqHost, reqPath)
	}

	write := strings.TrimSpace(req.Action) != "read"
	authCtx := githost.AuthContext{
		WorkspaceID:          workspaceID,
		ProjectCreatorUserID: s.verifiedWorkspaceUser(ctx, workspaceID, proj.CreatedByUserID),
		ActingUserID:         s.verifiedWorkspaceUser(ctx, workspaceID, th.CreatedByUserID),
		Write:                write,
	}
	if authCtx.ProjectCreatorUserID == "" && authCtx.ActingUserID == "" && s.cfg.AuthMode != "jwt" {
		authCtx.ProjectCreatorUserID = s.userID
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
			Detail: map[string]any{"threadId": threadID, "action": req.Action, "error": err.Error()},
		})
		return node.CredentialResultPayload{}, err
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
		Action: "credential.mint", Resource: string(ref.HostKind) + ":" + ref.NormalizedRemote(), Outcome: "allowed",
		Detail: map[string]any{"threadId": threadID, "action": req.Action, "source": cred.Source},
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
