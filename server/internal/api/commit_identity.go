package api

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// commitAuthor is who commits on a computer that isn't the person's own are authored by.
type commitAuthor struct {
	Name, Email, Login string
	ID                 int64
}

// commitIdentity is personID's GitHub identity: their login and noreply address, which links
// commits to their profile without showing a private address. Empty when they aren't connected.
func (s *Server) commitIdentity(ctx context.Context, workspaceID, personID string) commitAuthor {
	if s.github == nil || personID == "" {
		return commitAuthor{}
	}
	conn, err := s.github.UserConnectionStatus(ctx, workspaceID, personID)
	if err != nil || conn == nil || conn.GitHubID <= 0 || conn.Login == "" {
		return commitAuthor{}
	}
	return commitAuthor{Name: conn.Login, Email: githubapp.NoReplyEmail(conn.GitHubID, conn.Login), Login: conn.Login, ID: conn.GitHubID}
}

// repoCommitIdentity is commitIdentity for one repository: on GitLab the account of the saved
// token. Someone without either is named by their ton618 name, never with their sign-in email,
// so that a shared computer's own identity isn't used for them.
func (s *Server) repoCommitIdentity(ctx context.Context, workspaceID, personID string, ref githost.RepoRef) commitAuthor {
	if personID == "" {
		return commitAuthor{}
	}
	if ref.Host != "" && ref.HostKind != githost.HostGitHub && s.db != nil {
		if row, err := s.db.GetUserGitHostToken(ctx, personID, ref.Host); err == nil && row.AccountLogin != "" && row.AccountEmail != "" {
			return commitAuthor{Name: row.AccountLogin, Email: row.AccountEmail, Login: row.AccountLogin}
		}
	}
	if who := s.commitIdentity(ctx, workspaceID, personID); who.Email != "" {
		return who
	}
	if name := s.gitPersonName(ctx, personID); name != "" && !strings.ContainsAny(name, "<>\r\n\x00") {
		return commitAuthor{Name: name, Email: "noreply@ton618.dev"}
	}
	return commitAuthor{}
}

// gitAccountFor is the account git signs in with as personID on ref's host away from their own
// computer: GitHub without a host. login is "" for a GitLab token whose account isn't known.
func (s *Server) gitAccountFor(ctx context.Context, workspaceID, personID string, ref githost.RepoRef) (login string, connected bool) {
	if ref.Host == "" || ref.HostKind == githost.HostGitHub {
		login = s.commitIdentity(ctx, workspaceID, personID).Login
		return login, login != ""
	}
	if personID == "" || s.db == nil {
		return "", false
	}
	row, err := s.db.GetUserGitHostToken(ctx, personID, ref.Host)
	if err != nil || !row.AllowSandbox {
		return "", false
	}
	return row.AccountLogin, true
}

// sshSpellings are the ssh forms of a repository's address, so that a checkout whose origin is
// ssh also uses the person's account over https.
func sshSpellings(ref githost.RepoRef) []string {
	host, _, _ := strings.Cut(ref.Host, ":")
	p := ref.RepoPath
	return []string{"git@" + host + ":" + p + ".git", "git@" + host + ":" + p, "ssh://git@" + host + "/" + p + ".git", "ssh://git@" + host + "/" + p}
}

// pushIdentityFor is the coordinator's PushIdentitySource (TON-371).
func (s *Server) pushIdentityFor(ctx context.Context, in turn.PushIdentityInput) turn.PushIdentity {
	person := s.gitPersonIn(ctx, in.Thread.WorkspaceID, in.PersonID)
	if s.personsOwnComputer(ctx, in.Target, person) {
		return turn.PushIdentity{Computer: turn.GitOwnComputer}
	}
	out := turn.PushIdentity{Computer: turn.GitSharedComputer}
	if in.Target.Kind == protocol.TargetKindCloud || in.Target.MachineID != "" {
		out.Computer = turn.GitCloudComputer
	}
	var ref githost.RepoRef
	if proj, err := s.db.GetProject(ctx, in.Thread.ProjectID); in.Thread.ProjectID != "" && err == nil && proj.WorkspaceID == in.Thread.WorkspaceID {
		if parsed, perr := githost.ParseURL(proj.RepoURL); perr == nil {
			ref = parsed
			out.RepoURL, out.SSHURLs = ref.HTTPSURL, sshSpellings(ref)
		}
	}
	who := s.repoCommitIdentity(ctx, in.Thread.WorkspaceID, person, ref)
	out.AuthorName, out.AuthorEmail = who.Name, who.Email
	if ref.Host != "" {
		var login string
		if login, out.Connected = s.gitAccountFor(ctx, in.Thread.WorkspaceID, person, ref); login != "" {
			out.Account = "@" + login + " on " + ref.Host
		}
	}
	return out
}
