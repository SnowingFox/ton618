package api

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// commitAuthor is who commits on a computer that isn't the person's own are authored by.
type commitAuthor struct {
	Name, Email, Login string
	ID                 int64
}

// commitIdentity is personID's identity on the server's code provider. Empty when they aren't connected.
func (s *Server) commitIdentity(ctx context.Context, workspaceID, personID string) commitAuthor {
	who, err := s.gitHostRegistry().ProviderAccount(ctx, githost.AuthContext{WorkspaceID: workspaceID, ActingUserID: personID})
	if err != nil {
		return commitAuthor{}
	}
	return commitAuthor{Name: who.Name, Email: who.Email, Login: who.Login, ID: who.ID}
}

// repoCommitIdentity is who commits to one repository: the person's account on its host, else on the code provider. Someone
// without either is named by their ton618 name, never with their sign-in email, so that a shared computer's own
// identity isn't used for them.
func (s *Server) repoCommitIdentity(ctx context.Context, workspaceID, personID string, ref githost.RepoRef) commitAuthor {
	if personID == "" {
		return commitAuthor{}
	}
	if who, err := s.gitHostRegistry().Account(ctx, githost.AuthContext{WorkspaceID: workspaceID, ActingUserID: personID}, ref); err == nil && who.Name != "" && who.Email != "" {
		return commitAuthor{Name: who.Name, Email: who.Email, Login: who.Login, ID: who.ID}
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
// computer: the code provider without a host. login is "" for a GitLab token whose account isn't known.
func (s *Server) gitAccountFor(ctx context.Context, workspaceID, personID string, ref githost.RepoRef) (login string, connected bool) {
	if personID == "" {
		return "", false
	}
	who, err := s.gitHostRegistry().Account(ctx, githost.AuthContext{WorkspaceID: workspaceID, ActingUserID: personID}, ref)
	if err != nil || !who.Connected {
		return "", false
	}
	return who.Login, true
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
			out.RepoURL, out.SSHURLs, out.About = ref.HTTPSURL, sshSpellings(ref), s.gitHostRegistry().About(ref)
		}
	}
	who := s.repoCommitIdentity(ctx, in.Thread.WorkspaceID, person, ref)
	out.AuthorName, out.AuthorEmail = who.Name, who.Email
	if ref.Host != "" {
		var login string
		if login, out.Connected = s.gitAccountFor(ctx, in.Thread.WorkspaceID, person, ref); login != "" {
			out.Account = "@" + login + " on " + ref.Host
		}
		if in.Turn.ReadOnly || in.Turn.ID == "" {
			return out // nothing that could push, or that no turn would end
		}
		git, err := s.gitHostRegistry().TurnGit(ctx, githost.TurnRequest{Ref: ref, ThreadID: in.Thread.ID, Cloud: out.Computer == turn.GitCloudComputer,
			AuthContext: githost.AuthContext{WorkspaceID: in.Thread.WorkspaceID, ActingUserID: person, Confirmed: person != "" && person == in.Turn.CausedBy, TurnID: in.Turn.ID, Write: true, ForSandbox: true}})
		if out.Git = git; err != nil {
			out.NoSignIn = "Git can't sign in: " + gitHostProblem(ref.Host, err)
		}
	}
	return out
}
