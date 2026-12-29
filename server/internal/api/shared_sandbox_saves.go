package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// publishClaim covers the last checks, the push and the look at the result.
const publishClaim = 3 * time.Minute

// sharedSaves is turn.SharedSaves: where the work of a thread on a shared disk may go (TON-430). What a command in the
// sandbox may ask for is decided apart from it (resolveSandboxCredentialScope).
type sharedSaves struct{ s *Server }

// workBinding is where the work of a thread belongs now. It is empty while the thread has no repository or branch.
func (s *Server) workBinding(ctx context.Context, th protocol.Thread) (db.CloudWorkBinding, protocol.Project, error) {
	if strings.TrimSpace(th.ProjectID) == "" {
		return db.CloudWorkBinding{}, protocol.Project{}, nil
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	if err != nil {
		return db.CloudWorkBinding{}, protocol.Project{}, err
	}
	return db.CloudWorkBinding{ProjectID: proj.ID, Repo: protocol.NormalizeRepoRemote(proj.RepoURL), Branch: strings.TrimSpace(th.Branch), GitPerson: s.threadGitOwner(ctx, th)}, proj, nil
}

func (x sharedSaves) BindWork(ctx context.Context, sandboxID string, th protocol.Thread) error {
	shared, err := x.s.diskIsShared(ctx, sandboxID)
	if err != nil || !shared {
		return err
	}
	b, _, err := x.s.workBinding(ctx, th)
	if err != nil || !b.Known() {
		return err
	}
	if _, err = x.s.db.BindCloudWork(ctx, sandboxID, th.ID, b); errors.Is(err, db.ErrNotFound) {
		return nil // it doesn't work there
	}
	return err
}

func (x sharedSaves) MoveWork(ctx context.Context, sandboxID string, th protocol.Thread, from string) error {
	if b, _, err := x.s.workBinding(ctx, th); err != nil {
		return err
	} else if err := x.s.db.MoveCloudWork(ctx, sandboxID, th.ID, b, from); err != nil {
		return err
	}
	return x.BindWork(ctx, sandboxID, th) // it had no branch before
}

// bindEverybody notes it for all who work in a sandbox that has just become a shared one.
func (s *Server) bindEverybody(ctx context.Context, sandboxID string) error {
	members, err := s.db.CloudSandboxMembers(ctx, sandboxID)
	if err != nil {
		return err
	}
	for _, m := range members {
		if m.LeftAt != nil {
			continue
		}
		th, err := s.db.GetThread(ctx, m.ThreadID)
		if err != nil {
			return err
		}
		if err := (sharedSaves{s}).BindWork(ctx, sandboxID, th); err != nil {
			return err
		}
	}
	return nil
}

func unprovenWork(why string) error { return &turn.UnprovenWorkError{Why: why} }

func notNow(why string) error { return fmt.Errorf("%w: %s", sandbox.ErrNotPushed, why) }

func (x sharedSaves) OpenSave(ctx context.Context, sandboxID string, th protocol.Thread, after turn.SharedSave) (turn.SharedSave, error) {
	bound, proj, a, err := x.check(ctx, sandboxID, th.ID, after.Host.Secret, after.AccountID)
	if err != nil {
		return turn.SharedSave{}, err
	}
	root, client, err := x.s.gitHostRegistry().GitAt(a.Ref, 2*time.Minute)
	if err != nil {
		return turn.SharedSave{}, notNow("this server may not talk to " + a.Ref.Host)
	}
	return turn.SharedSave{
		Host:      cloudsync.Host{Root: root, Username: a.Username, Secret: a.Token, Client: client},
		AccountID: a.AccountID, Branch: bound.Branch, Default: firstNonEmpty(strings.TrimSpace(proj.DefaultBranch), "main"),
		MayWrite: func(ctx context.Context) (func(), error) {
			return x.mayWrite(ctx, sandboxID, th.ID, bound, a.AccountID)
		},
	}, nil
}

// mayWrite first keeps read-only side threads out, and then asks everything again: what holds at this moment decides.
func (x sharedSaves) mayWrite(ctx context.Context, sandboxID, threadID string, bound db.CloudWorkBinding, accountID int64) (done func(), err error) {
	s := x.s
	claim, err := s.db.ClaimCloudPublish(ctx, sandboxID, publishClaim)
	if errors.Is(err, db.ErrConflict) {
		return nil, notNow("a side chat reads in this sandbox, or another save runs. It is tried again")
	}
	if err != nil {
		return nil, err
	}
	giveBack := func() { // not through done: a return with an error clears that first
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := s.db.EndCloudPublish(bg, sandboxID, claim); err != nil {
			log.Printf("cloud: sandbox=%s: end a publication: %s (it ends by itself)", sandboxID, errkind.Of(err))
		}
	}
	defer func() {
		if err != nil {
			giveBack()
		}
	}()
	now, _, a, err := x.check(ctx, sandboxID, threadID, "", accountID)
	if err != nil {
		return nil, err
	}
	if now != bound {
		return nil, unprovenWork("where this work belongs changed during the save")
	}
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	if s.hasActiveSideThreadTurn(ctx, row.WorkspaceID, row) {
		return nil, notNow("a side chat reads in this sandbox. It is tried again")
	}
	s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: row.WorkspaceID, ActorKind: "server", ActorID: "cloud-save", Action: "cloud.publish",
		Resource: "githost:" + bound.Repo, Outcome: "allowed", Detail: map[string]any{"sandboxId": sandboxID, "threadId": threadID, "person": a.PersonID}})
	return giveBack, nil
}

// check says where the work of a thread may go now: only where it belonged from the start, while that is still the thread's
// project, repository and branch, while the person of the disk may still reach the work, and with the access that the person
// of its Git account has now.
func (x sharedSaves) check(ctx context.Context, sandboxID, threadID, refused string, accountID int64) (bound db.CloudWorkBinding, proj protocol.Project, a gitAccess, err error) {
	s := x.s
	fail := func(err error) (db.CloudWorkBinding, protocol.Project, gitAccess, error) {
		return db.CloudWorkBinding{}, protocol.Project{}, gitAccess{}, err
	}
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	if err != nil {
		return fail(err)
	}
	if row.State != protocol.CloudSandboxRunning || row.Kind != string(protocol.CloudSandboxKindThread) {
		return fail(notNow("the sandbox is " + string(row.State)))
	}
	bound, member, err := s.db.CloudWorkBindingOf(ctx, sandboxID, threadID)
	if err != nil {
		return fail(err)
	}
	if !member {
		return fail(unprovenWork("the thread of this work is no longer known in this sandbox"))
	}
	if !bound.Known() {
		return fail(unprovenWork("nobody noted to which branch this work belongs"))
	}
	th, err := s.db.GetThread(ctx, threadID)
	if errors.Is(err, db.ErrNotFound) {
		return fail(unprovenWork("the thread of this work was deleted"))
	}
	if err != nil {
		return fail(err)
	}
	now, proj, err := s.workBinding(ctx, th)
	if errors.Is(err, db.ErrNotFound) {
		return fail(unprovenWork("the project of this work was deleted"))
	}
	if err != nil {
		return fail(err)
	}
	now.GitPerson = bound.GitPerson // the work stays that person's, whoever the thread works for now
	if now != bound || th.WorkspaceID != row.WorkspaceID || proj.WorkspaceID != row.WorkspaceID {
		return fail(unprovenWork("the thread has another project, repository or branch now than when this work was made"))
	}
	if bound.Branch == firstNonEmpty(strings.TrimSpace(proj.DefaultBranch), "main") {
		return fail(sandbox.ErrProtectedBranch)
	}
	mayReach, err := s.personMayReachWork(ctx, row, th, proj)
	if err != nil {
		return fail(err)
	}
	if !mayReach {
		return fail(unprovenWork("the person of this sandbox can no longer open this thread or its project"))
	}
	ref, err := githost.ParseURL(proj.RepoURL)
	if err != nil {
		return fail(sandbox.ErrNothingToPushTo)
	}
	can := s.gitHostRegistry().Can(ref)
	if !can.ServerPush {
		return fail(sandbox.WaitsForPerson(needsPersonsTurn, sandbox.PushedUnknown, nil))
	}
	if s.grants != nil && can.AppGrants {
		if err := s.grants.Check(ctx, grants.Request{WorkspaceID: row.WorkspaceID, Connector: grants.ConnectorGitHub, Resource: "repo:" + ref.RepoPath,
			Action: grants.ActionWrite, Purpose: grants.PurposeGitCredential,
			Principals: []grants.PrincipalRef{{Type: grants.PrincipalThread, ID: th.ID}, {Type: grants.PrincipalWorkspace, ID: row.WorkspaceID}}}); errors.Is(err, grants.ErrDenied) {
			return fail(sandbox.NoAccess(notNow("this workspace doesn't let the thread push to " + ref.RepoPath)))
		} else if err != nil {
			return fail(err)
		}
	}
	a, err = s.gitAccessFor(ctx, gitAccessRequest{WorkspaceID: row.WorkspaceID, PersonID: bound.GitPerson, RepoURL: proj.RepoURL, Write: true, Shared: true, Refused: refused, AccountID: accountID})
	if err != nil {
		return fail(notNow(gitHostProblem(ref.Host, err)))
	}
	if a.State != gitAccessOK {
		why, _ := s.gitAccessHelp(ctx, a)
		return fail(sandbox.NoAccess(notNow(why)))
	}
	return bound, proj, a, nil
}

// personMayReachWork: whether the person of a disk can still open the thread whose work is on it, and its project.
func (s *Server) personMayReachWork(ctx context.Context, row db.CloudSandboxRow, th protocol.Thread, proj protocol.Project) (bool, error) {
	person := row.OwnerUserID
	if person == "" || proj.OnlyUserID != "" && proj.OnlyUserID != person || th.CreatedByUserID != person && !isThreadEditor(th, person) {
		return false, nil
	}
	if s.cfg.AuthMode != "jwt" {
		return true, nil
	}
	return s.db.IsWorkspaceMember(ctx, row.WorkspaceID, person)
}
