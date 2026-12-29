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
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// verifiedWorkspaceUser returns userID only when userID is non-empty and belongs to workspaceID
// (so a token is never used in a workspace its owner has left).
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

// personsOwnComputer reports whether tgt is personID's own computer: a device or SSH host they
// added, or, on a server without sign-in, the server's own. Its git login is theirs. Cloud
// sandboxes, pool hosts and other members' devices are not, however they are shared.
func (s *Server) personsOwnComputer(ctx context.Context, tgt protocol.ExecutionTarget, personID string) bool {
	if personID == "" || s.db == nil || tgt.Kind == protocol.TargetKindCloud || tgt.MachineID != "" {
		return false
	}
	if n, err := s.db.GetPairedDevice(ctx, tgt.NodeID); err == nil {
		return n.Kind != "pool" && n.OwnerUserID == personID
	}
	if s.cfg.AuthMode == "jwt" || personID != s.userID {
		return false
	}
	n, err := s.db.GetNode(ctx, tgt.NodeID)
	return err != nil || n.Embedded
}

// mayUseGitLogin reports whether personID may use the Git logins of a computer (its gh): only when
// it is their own. Everybody who may run threads on a shared computer would otherwise read its
// owner's private repositories.
func (s *Server) mayUseGitLogin(ctx context.Context, targetID, personID string) bool {
	if s.db == nil {
		return true // no database, no other people
	}
	tgt, err := s.db.GetTarget(ctx, targetID)
	return err == nil && s.personsOwnComputer(ctx, tgt, personID)
}

// turnGitAccess is the coordinator's GitAccessSource.
func (s *Server) turnGitAccess(ctx context.Context, in turn.GitAccessInput) (turn.GitAccess, error) {
	person := s.gitPersonIn(ctx, in.WorkspaceID, in.PersonID)
	own := s.personsOwnComputer(ctx, in.Target, person)
	if own && !in.Credential {
		return turn.GitAccess{OwnComputer: true, Usable: true}, nil
	}
	if _, err := githost.ParseURL(in.Project.RepoURL); err != nil {
		// A path on that computer, or an address no person's account applies to.
		return turn.GitAccess{OwnComputer: own, Usable: true}, nil
	}
	cloud := in.Target.Kind == protocol.TargetKindCloud || in.Target.MachineID != ""
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: in.WorkspaceID, PersonID: in.PersonID, Cloud: cloud, CausedBy: in.Turn.CausedBy, TurnID: in.Turn.ID, BuildID: in.Turn.BuildID, RepoURL: in.Project.RepoURL, Write: in.Write, Shared: !own,
		Refused: in.After.Token, AccountID: in.After.AccountID})
	if err != nil {
		return turn.GitAccess{OwnComputer: own}, &turn.GitHostProblem{Message: gitHostProblem(a.Ref.Host, err), Err: err,
			Host: a.Ref.Host, Away: gitHostAway(err), Limited: gitHostLimits(err)}
	}
	usable := a.State == gitAccessOK || !in.Write && a.Usable()
	out := turn.GitAccess{OwnComputer: own, Usable: own || usable, Username: a.Username, Token: a.Token, AccountID: a.AccountID,
		Account: a.About.Called(firstNonEmpty(s.gitPersonName(ctx, a.PersonID), "the person this runs for")+"'s", a.Login), About: a.About,
		Through: a.Through, OnDemand: a.OnDemand, NoLFS: a.NoLFS}
	if cloud {
		out.ServerURL = s.cfg.CloudServerURL
	}
	if left := strings.TrimSpace(in.PersonID); left != "" && person == "" {
		gone := a
		gone.State, gone.PersonID = gitAccessPersonLeft, left
		out.Left, _ = s.gitAccessHelp(ctx, gone)
	}
	switch {
	case own && a.Ref.Scheme != "https":
		out.Username, out.Token = "", "" // their ssh key does it
	case own:
	case usable:
		out.CloneURL = a.Ref.HTTPSURL
	default:
		out.Message, out.Fix = s.gitAccessHelp(ctx, a)
		out.Button, out.NeedsCode = a.ButtonFor(out.Fix), a.NeedsCode()
	}
	return out, nil
}

// cloneAsPerson clones repoURL on tgt for a person who asked for it in the browser or the CLI: with
// their account, on their own computer also with its git login.
func (s *Server) cloneAsPerson(ctx context.Context, exec target.ExecutionTarget, tgt protocol.ExecutionTarget, workspaceID, personID, repoURL, dest, branch string) (string, error) {
	access := func(ctx context.Context, after turn.GitAccess) (turn.GitAccess, error) {
		a, err := s.turnGitAccess(ctx, turn.GitAccessInput{WorkspaceID: workspaceID, PersonID: personID, Target: tgt, Project: protocol.Project{RepoURL: repoURL}, Credential: true, After: after})
		switch {
		case a.OwnComputer:
			return a, nil
		case err != nil:
			return a, err
		case !a.Usable:
			return a, errors.New(a.Message)
		}
		return a, nil
	}
	first, err := access(ctx, turn.GitAccess{})
	if err != nil {
		return "", err
	}
	path := ""
	err = turn.WithGitToken(ctx, repoURL, first, access, func(a turn.GitAccess) (err error) {
		path, err = target.CloneRepoWithProgress(ctx, exec, target.CloneRequest{RepoURL: firstNonEmpty(a.CloneURL, repoURL), Dest: dest, Branch: branch,
			Username: a.Username, Token: a.Token, Isolated: !a.OwnComputer, Through: a.ThroughFor(), ServerURL: a.ServerURL, NoLFS: a.NoLFS && !a.OwnComputer, Timeout: 2 * time.Minute}, nil)
		return err
	})
	return path, err
}

// threadGitPerson is whose Git access a thread's work uses now, "" once they left the workspace.
func (s *Server) threadGitPerson(ctx context.Context, th protocol.Thread) string {
	return s.gitPersonIn(ctx, th.WorkspaceID, s.threadGitOwner(ctx, th))
}

// threadGitOwner is the person a thread's work belongs to, also after they left: its live turn's,
// else its last turn's (a cloud thread's branch is pushed right after the turn ended). It only goes
// to gitAccessFor, which decides about them and says so when they left. Anything else that uses a
// person's account needs threadGitPerson.
func (s *Server) threadGitOwner(ctx context.Context, th protocol.Thread) string {
	owner, _ := s.turnGitOwner(ctx, th, s.gitTurnOf(th))
	return owner
}

// gitTurnOf is the turn whose person counts: the live one, else the last one.
func (s *Server) gitTurnOf(th protocol.Thread) string {
	turnID := ""
	if s.coordinator != nil {
		turnID = s.coordinator.ActiveTurnID(th.ID)
	}
	if turnID == "" || turnID == "launching" {
		turnID = th.LastTurnID
	}
	return turnID
}

// turnGitOwner also returns who is confirmed to have caused the turn ("" = not known).
func (s *Server) turnGitOwner(ctx context.Context, th protocol.Thread, turnID string) (owner, cause string) {
	rec := protocol.TurnRecord{}
	if turnID != "" {
		got, err := s.db.GetTurn(ctx, turnID)
		if err != nil || got.ThreadID != th.ID {
			return "", ""
		}
		rec = got
	}
	return turn.GitPerson(ctx, s.db, th, rec.UserID, rec.Source), rec.CausedBy
}

// credentialStays says why a computer that isn't the person's own gets no credential for a host.
func credentialStays(host string) string {
	return "the credential for " + host + " stays on the ton618 server. Git reaches it from a turn that the person started"
}

// safeGitHostAuditError reduces a credential error to a fixed, non-secret audit code.
func safeGitHostAuditError(err error) string {
	switch {
	case errors.Is(err, githost.ErrBlockedHost):
		return "blocked_host"
	case errors.Is(err, db.ErrSecretsUnavailable):
		return "secrets_unavailable"
	default:
		return "credential_error"
	}
}

// brokerCredential answers a git credential request from a cloud sandbox or cloud machine
// (`ton618-daemon credential`), for GitHub and every other host:
//   - only for a thread the server knows runs there, and only for its project's repository;
//   - with the account of the person the thread's turn works for, and nobody else's;
//   - never write access for a side thread.
func (s *Server) brokerCredential(id node.NodeIdentity, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	none := node.CredentialResultPayload{}
	if p := strings.TrimSpace(req.Protocol); p != "" && p != "https" {
		return none, fmt.Errorf("unsupported protocol %q", req.Protocol)
	}
	host, err := githost.NormalizeHost(req.Host)
	if err != nil {
		return none, fmt.Errorf("invalid host %q", req.Host)
	}
	path := node.FullRepoPathFromCredentialPath(req.Path)
	if path == "" {
		return none, fmt.Errorf("git credential request for %s has no repository path (set credential.useHttpPath)", host)
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != string(grants.ActionRead) && action != string(grants.ActionWrite) {
		return none, errors.New("unrecognized git operation action; credential requests must come from a read or write git command")
	}
	workspaceID := firstNonEmpty(id.WorkspaceID, s.workspaceID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	th, proj, err := s.credentialSubject(ctx, id, workspaceID, req.ThreadID, action)
	if err != nil {
		return none, err
	}
	audit := func(outcome string, detail map[string]any) {
		detail["threadId"], detail["action"] = th.ID, action
		s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "node", ActorID: id.NodeID,
			Action: "credential.mint", Resource: "githost:" + host + "/" + path, Outcome: outcome, Detail: detail})
	}
	ref, err := githost.ParseURL(proj.RepoURL)
	if err != nil || !strings.EqualFold(host, ref.Host) || !strings.EqualFold(path, ref.RepoPath) {
		audit("denied", map[string]any{"reason": "repo_mismatch"})
		return none, fmt.Errorf("credential request for %s/%s does not match this thread's project repository", host, path)
	}
	can := s.gitHostRegistry().Can(ref)
	if !can.TokenTravels {
		audit("denied", map[string]any{"reason": "stays_on_server"})
		return none, errors.New(credentialStays(ref.Host))
	}
	if !can.RepoToken && action == string(grants.ActionWrite) && strings.TrimSpace(req.ThreadID) == "" {
		// This host's token isn't limited to the repository: a push has to say which thread it is for.
		audit("denied", map[string]any{"reason": "missing_thread_id"})
		return none, errors.New("no active thread is authorized to push here")
	}
	// Grants can still forbid the workspace, this project or this thread the repository.
	if s.grants != nil && can.AppGrants {
		if err := s.grants.Check(ctx, grants.Request{WorkspaceID: workspaceID, Connector: grants.ConnectorGitHub, Resource: "repo:" + ref.RepoPath,
			Action: grants.Action(action), Purpose: grants.PurposeGitCredential,
			Principals: []grants.PrincipalRef{{Type: grants.PrincipalThread, ID: th.ID}, {Type: grants.PrincipalWorkspace, ID: workspaceID}}}); errors.Is(err, grants.ErrDenied) {
			audit("denied", map[string]any{"reason": "grant"})
			return none, err
		}
	}
	turnID := s.gitTurnOf(th)
	owner, cause := s.turnGitOwner(ctx, th, turnID)
	a, err := s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: workspaceID, PersonID: owner, CausedBy: cause, TurnID: turnID, RepoURL: proj.RepoURL, Write: action == string(grants.ActionWrite), Shared: true})
	if err != nil {
		audit("error", map[string]any{"error": safeGitHostAuditError(err)})
		return none, errors.New(gitHostProblem(host, err))
	}
	if a.State != gitAccessOK {
		audit("denied", map[string]any{"reason": string(a.State), "person": a.PersonID})
		msg, _ := s.gitAccessHelp(ctx, a)
		return none, errors.New(msg)
	}
	audit("allowed", map[string]any{"source": "user:" + a.Login, "person": a.PersonID})
	out := node.CredentialResultPayload{Username: a.Username, Password: a.Token}
	if !a.ExpiresAt.IsZero() {
		out.ExpiresAt = a.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}

// credentialSubject is the thread a cloud computer may ask a credential for, and its project. A side
// thread asks as itself, for reading only.
func (s *Server) credentialSubject(ctx context.Context, id node.NodeIdentity, workspaceID, threadID, action string) (protocol.Thread, protocol.Project, error) {
	threadID = strings.TrimSpace(threadID)
	if id.Kind == "sandbox" {
		scope, err := s.resolveSandboxCredentialScope(ctx, id, workspaceID, threadID, action, true)
		if err != nil {
			return protocol.Thread{}, protocol.Project{}, err
		}
		th := scope.ownerThread
		if threadID != "" && threadID != th.ID {
			if th, err = s.db.GetThread(ctx, threadID); err != nil {
				return protocol.Thread{}, protocol.Project{}, errors.New("thread not found")
			}
		}
		return th, scope.project, nil
	}
	if s.isSideThreadRequest(ctx, workspaceID, threadID) && action != string(grants.ActionRead) {
		return protocol.Thread{}, protocol.Project{}, errors.New("side threads are read-only and cannot receive write credentials")
	}
	tid := s.credentialThread(ctx, id, workspaceID, threadID)
	if tid == "" || s.db == nil {
		return protocol.Thread{}, protocol.Project{}, errors.New("no active thread is authorized to request credentials here")
	}
	th, err := s.db.GetThread(ctx, tid)
	if err != nil {
		return protocol.Thread{}, protocol.Project{}, errors.New("thread not found")
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if err != nil || proj.WorkspaceID != workspaceID || strings.TrimSpace(proj.RepoURL) == "" {
		return protocol.Thread{}, protocol.Project{}, errors.New("thread has no project repository")
	}
	return th, proj, nil
}

// brokerGitIdentity answers node.git_identity: the commit identity of the person a cloud thread
// works for. No identity is an empty answer with a reason: the daemon then leaves git alone.
func (s *Server) brokerGitIdentity(id node.NodeIdentity, req node.GitIdentityRequestPayload) node.GitIdentityPayload {
	workspaceID := firstNonEmpty(id.WorkspaceID, s.workspaceID)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var th protocol.Thread
	if id.Kind == "sandbox" {
		scope, err := s.resolveSandboxCredentialScope(ctx, id, workspaceID, req.ThreadID, "", false)
		if err != nil {
			return node.GitIdentityPayload{Reason: err.Error()}
		}
		th = scope.ownerThread
	} else {
		tid := s.credentialThread(ctx, id, workspaceID, req.ThreadID)
		if tid == "" {
			return node.GitIdentityPayload{Reason: "no thread runs here"}
		}
		var err error
		if th, err = s.db.GetThread(ctx, tid); err != nil {
			return node.GitIdentityPayload{Reason: "thread not found"}
		}
	}
	who := s.commitIdentity(ctx, workspaceID, s.threadGitPerson(ctx, th))
	if who.Email == "" {
		return node.GitIdentityPayload{Reason: "the person this thread works for hasn't connected " + firstNonEmpty(s.codeProviderName(), "a Git account")}
	}
	return node.GitIdentityPayload{Name: who.Name, Email: who.Email, Login: who.Login, ID: who.ID, Source: grants.SourceGitHubUser}
}
