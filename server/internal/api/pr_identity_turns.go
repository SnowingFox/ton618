package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// pushIdentityFor is the coordinator's PushIdentitySource (TON-348): whether a turn pushes
// through the workspace GitHub App, its bot identity, the co-author and whether a host gh
// fallback is allowed. Non-GitHub projects and device-git workspaces get the zero value
// (unchanged behaviour: the runtime's own credentials; GitLab/self-hosted keep TON-230).
func (s *Server) pushIdentityFor(ctx context.Context, in turn.PushIdentityInput) turn.PushIdentity {
	repo := s.threadProjectRepo(ctx, in.Thread)
	if repo == "" {
		return turn.PushIdentity{}
	}
	id := s.resolveRepoIdentity(ctx, in.Thread.WorkspaceID, repo)
	out := turn.PushIdentity{Repo: repo, UseApp: id.UseApp, Required: id.Setting == PRIdentityApp}
	if !id.UseApp {
		return out
	}
	out.HostFallback = !in.Unattended && s.ownersPersonalRuntime(ctx, in.Target, in.Thread, in.ActingUserID)
	if b := s.botIdentityFor(ctx, id); b != nil {
		out.BotName, out.BotEmail = b.Name, b.Email
	}
	if !in.Unattended {
		out.CoAuthor = s.linkedGitHubCoAuthor(ctx, in.Thread.WorkspaceID, in.ActingUserID)
	}
	return out
}

// ownersPersonalRuntime reports whether the turn runs on the thread owner's own computer and
// was sent by that owner: the embedded local node in local mode, or the owner's private paired
// device / personal SSH host. Cloud sandboxes, cloud machines, shared devices and pool hosts,
// and another member's turn never qualify (they must not borrow a host gh login).
func (s *Server) ownersPersonalRuntime(ctx context.Context, tgt protocol.ExecutionTarget, th protocol.Thread, actingUserID string) bool {
	owner := strings.TrimSpace(th.CreatedByUserID)
	acting := strings.TrimSpace(actingUserID)
	if acting == "" {
		acting = owner
	}
	if acting != owner || tgt.Kind == protocol.TargetKindCloud || tgt.MachineID != "" || s.db == nil {
		return false
	}
	if s.cfg.AuthMode != "jwt" && tgt.Kind == protocol.TargetKindLocal {
		// Local mode: one person owns the server and its embedded node.
		n, err := s.db.GetNode(ctx, tgt.NodeID)
		return err == nil && n.Embedded && (owner == "" || owner == s.userID)
	}
	if tgt.ID == db.DeviceTargetID(tgt.NodeID) || (tgt.Kind == protocol.TargetKindSSH && tgt.NodeID == db.SSHNodeID(tgt.ID)) {
		n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
		return err == nil && personalDevice(n) && owner != "" && n.OwnerUserID == owner
	}
	return false
}

// linkedGitHubCoAuthor is "login <id+login@users.noreply.github.com>" for a member who linked
// their GitHub account, "" otherwise. Never the sign-in email: only GitHub's noreply address,
// so a co-author trailer neither leaks nor misattributes a private address.
func (s *Server) linkedGitHubCoAuthor(ctx context.Context, workspaceID, userID string) string {
	if s.github == nil || strings.TrimSpace(userID) == "" {
		return ""
	}
	conn, err := s.github.UserConnectionStatus(ctx, workspaceID, userID)
	if err != nil || conn == nil || conn.GitHubID <= 0 || strings.TrimSpace(conn.Login) == "" {
		return ""
	}
	return conn.Login + " <" + grants.GitHubNoReplyEmail(conn.GitHubID, conn.Login) + ">"
}

// prWriteToken picks the token a pull request write uses (TON-348):
//   - an agent (turn token, or the local CLI acting for a thread) in a workspace that pushes as
//     the App: the write installation token for the one repository, so the PR is the bot's;
//   - setting "app" but no installation covers the repository: errNoAppRepo (no user token, no
//     host fallback);
//   - people, and "device" workspaces: writeTokenFor as before (the caller's own GitHub sign-in,
//     else the installation).
func (s *Server) prWriteToken(r *http.Request, workspaceID, userID, ownerRepo string) (string, string, error) {
	ctx := r.Context()
	if _, agent := s.actingThread(r); agent {
		id := s.resolveRepoIdentity(ctx, workspaceID, ownerRepo)
		switch {
		case id.AppMissing:
			return "", "", errNoAppRepo
		case id.UseApp:
			t, inst, err := s.github.RepoToken(ctx, workspaceID, ownerRepo, true)
			if err != nil {
				return "", "", appErr(err)
			}
			return t.Value, "app:" + strconv.FormatInt(inst, 10), nil
		}
	}
	return s.writeTokenFor(ctx, workspaceID, userID, ownerRepo)
}

// writePRIdentityError is writeAppError plus, for github_app_missing, whether the CLI may fall
// back to the host's gh login (never when the workspace requires the App).
func (s *Server) writePRIdentityError(w http.ResponseWriter, r *http.Request, workspaceID, ownerRepo string, err error) {
	if !errors.Is(err, errNoAppRepo) {
		s.writeAppError(w, err)
		return
	}
	host := s.workspacePRIdentity(r.Context(), workspaceID) != PRIdentityApp
	msg := "The ton618 GitHub App doesn't cover this repository. Add " + ownerRepo + " to the installation in Settings → Integrations → GitHub."
	writeJSON(w, http.StatusConflict, map[string]any{"code": "github_app_missing", "error": msg, "message": msg, "hostFallback": host})
}
