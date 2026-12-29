package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// GitAccessInput asks what one person can do with a project's repository on a target.
type GitAccessInput struct {
	WorkspaceID string
	PersonID    string // GitPerson; "" = nobody
	Target      protocol.ExecutionTarget
	Project     protocol.Project
	// Credential: a clone or fetch follows. On the person's own computer their connected account
	// is only looked up then.
	Credential bool
	// Write asks for the right to push too. A public repository without an account is not usable then.
	Write bool
	// After is an earlier answer for the same work, whose token the Git host didn't accept (zero =
	// none): the same account gets a new one.
	After GitAccess
	Turn  GitTurn
}

// GitHostProblem is a GitAccessSource's error: why the Git host couldn't be asked. It says nothing
// about the person's access.
type GitHostProblem struct {
	Message string // a sentence for the person, with what to do
	Err     error
	Host    string
	// Away: it gave no answer, or one that says "later" (Limited: it was asked too often). Asking again can help.
	Away, Limited bool
}

func (e *GitHostProblem) Error() string { return e.Message }
func (e *GitHostProblem) Unwrap() error { return e.Err }

// GitAccess is the API server's answer (TON-371).
type GitAccess struct {
	// OwnComputer: the target is the person's own computer. Its git config and login apply, so
	// missing access never stops a turn there.
	OwnComputer bool
	// Usable: the repository can be cloned, with Token or because it is public.
	Usable bool
	// Username, Token: the person's own credential for this repository ("" = none).
	Username, Token string
	// Account names whose account that is, for messages ("Ada's GitHub account (@ada)").
	Account string
	// AccountID is its GitHub id (0 = none, or another Git host).
	AccountID int64
	// CloneURL is the https address to use instead of the project's where the computer isn't the
	// person's own, so that an ssh address neither ignores the credential nor uses its key.
	CloneURL string
	// Through is the https address that git really talks to for this clone or fetch, "" = the repository's own. Token is for
	// it alone, and origin keeps the repository's address. It is not used on the person's own computer.
	Through string
	// ServerURL: see target.GitCredential. Only in the cloud.
	ServerURL string
	// OnDemand: a clone in the cloud leaves out the contents of files until git needs them. On a computer it has them all:
	// git would ask for the rest with the logins that are saved there.
	OnDemand bool
	// NoLFS: large files can't be had through that address, so their pointers stay in the checkout.
	NoLFS bool
	// Message, Fix: when not usable, who has to do what, and the button the thread offers. Button: what it shows and
	// opens when the host has a page of its own.
	Message, Fix string
	Button       *protocol.FixButton
	NeedsCode    bool // with this refusal nobody is offered to start without the code
	// About is what people read about the host. Without it (tests) the hosts that every server knows count.
	About githost.Integration
	// Left: the person isn't in the workspace any more, in words. A public repository is usable all the same.
	Left string
}

// GitAccessSource is how the coordinator learns a person's access. An error means the Git host
// couldn't be asked.
type GitAccessSource func(ctx context.Context, in GitAccessInput) (GitAccess, error)

// SetGitAccessSource wires the API server's access check.
func (c *Coordinator) SetGitAccessSource(fn GitAccessSource) {
	c.cfgMu.Lock()
	c.gitAccessSource = fn
	c.cfgMu.Unlock()
}

// AboutAddressSource is how the coordinator learns what people read about the host of an address.
type AboutAddressSource func(repoURL string) githost.Integration

// SetAboutAddress wires the API server's Git hosts.
func (c *Coordinator) SetAboutAddress(fn AboutAddressSource) {
	c.cfgMu.Lock()
	c.aboutAddressSource = fn
	c.cfgMu.Unlock()
}

// aboutAddress is what people read about the host of repoURL. Without a source (tests) the server is one with GitHub.
func (c *Coordinator) aboutAddress(repoURL string) githost.Integration {
	c.cfgMu.RLock()
	fn := c.aboutAddressSource
	c.cfgMu.RUnlock()
	if fn != nil {
		return fn(repoURL)
	}
	about, _ := githost.AboutAddress(repoURL)
	return about
}

// gitAccess asks for the access of ctx's person. Without a source (tests, a server with no API)
// the computer's own git applies.
func (c *Coordinator) gitAccess(ctx context.Context, workspaceID string, tgt protocol.ExecutionTarget, project protocol.Project, credential bool, after GitAccess) (GitAccess, error) {
	c.cfgMu.RLock()
	fn := c.gitAccessSource
	c.cfgMu.RUnlock()
	if fn == nil {
		return GitAccess{OwnComputer: true}, nil
	}
	actx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return fn(actx, GitAccessInput{WorkspaceID: firstNonEmptyStr(workspaceID, project.WorkspaceID), PersonID: gitperson.From(ctx), Target: tgt, Project: project, Credential: credential, After: after, Turn: gitTurnFrom(ctx)})
}

// gitAccessError: the person can't use the project's repository. Its text names who has to act.
type gitAccessError struct {
	message, fix string
	button       *protocol.FixButton
	problem      *GitHostProblem // the host couldn't be asked
	needsCode    bool            // see GitAccess.NeedsCode
}

func (e *gitAccessError) Error() string { return e.message }

// requireGitAccess is gitAccess, or a gitAccessError when the repository can't be used on tgt.
// When the host can't be asked it refuses too: the code may already be on that computer.
func (c *Coordinator) requireGitAccess(ctx context.Context, workspaceID string, tgt protocol.ExecutionTarget, project protocol.Project, after GitAccess) (GitAccess, error) {
	a, err := c.gitAccess(ctx, workspaceID, tgt, project, false, after)
	why := "its Git host didn't answer. Try again"
	var p *GitHostProblem
	if errors.As(err, &p) {
		why = p.Message
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return a, ctx.Err()
	case err != nil:
		return a, &gitAccessError{fix: protocol.CheckoutFixRetry, problem: p,
			message: "Couldn't check access to " + protocol.RepoDisplayName(project) + ": " + why}
	case !a.OwnComputer && !a.Usable:
		return a, &gitAccessError{message: a.Message, fix: a.Fix, button: a.Button, needsCode: a.NeedsCode}
	}
	return a, nil
}

// goesOnWithoutGit: a captain's conversation doesn't need its repository. A workstream and an
// automation's run stop: there the person who has to act is not always the one reading.
func (c *Coordinator) goesOnWithoutGit(ctx context.Context, l turnLaunch, thread protocol.Thread) bool {
	if l.input.Source != nil && l.input.Source.Kind == protocol.MessageSourceAutomation {
		return false
	}
	persona, ok := c.botProjectPersona(ctx, thread)
	return ok && !protocol.IsWorkstream(persona)
}

// checkGitAccess stops a turn before anything starts when its person can't use the project's
// repository (TON-371): no sandbox, no clone, and no reuse of a checkout someone else made. Where
// the conversation goes on without it, ensureBotProjectCheckout says why.
func (c *Coordinator) checkGitAccess(ctx context.Context, l turnLaunch, thread protocol.Thread, res *turnResources) bool {
	if strings.TrimSpace(thread.ProjectID) == "" {
		return true
	}
	if c.goesOnWithoutGit(ctx, l, thread) {
		return true
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil || strings.TrimSpace(proj.RepoURL) == "" {
		return true
	}
	parent, empty := strings.TrimSpace(thread.ParentThreadID), false
	if isCloudTarget(l.tgtCfg) {
		// A side chat works in its parent's sandbox, so the choice is the parent's.
		row, err := c.codeChoice(ctx, firstNonEmptyStr(parent, thread.ID))
		empty = err == nil && row.Mode == cloudModeEmpty
		if empty && (parent != "" || !row.CodeWanted) {
			return true // a person let it start without the repository
		}
	}
	start := time.Now()
	_, err = c.requireGitAccess(ctx, thread.WorkspaceID, l.tgtCfg, proj, GitAccess{})
	if hostAway(err) != nil && isCloudTarget(l.tgtCfg) {
		err = c.waitForGitHost(ctx, l, thread, proj, err)
	}
	res.addSpan("git.access", start, err, map[string]any{"projectId": proj.ID})
	if err == nil {
		return true
	}
	var denied *gitAccessError
	if !errors.As(err, &denied) {
		c.failLaunch(l, "", nil) // stopped meanwhile, by a person or with the server
		return false
	}
	rep := c.newCheckoutReporter(thread, proj, l.tgtCfg)
	rep.fixUserID = gitperson.From(ctx)
	rep.buttonOf(err)
	if isCloudTarget(l.tgtCfg) && parent == "" && (empty || !c.hasLiveSandbox(ctx, thread.ID)) {
		rep.failMissing(&codeMissingError{line: denied.message, fix: denied.fix, without: withoutAfter(err, empty), back: empty})
	} else {
		rep.fail(denied.message, denied.fix)
	}
	c.failLaunch(l, ErrorCodeCheckoutFailed, denied)
	return false
}

// ThroughFor is Through, but never on the person's own computer.
func (a GitAccess) ThroughFor() string {
	if a.OwnComputer {
		return ""
	}
	return strings.TrimSpace(a.Through)
}

// gitCredential is what a clone or fetch authenticates with.
func (a GitAccess) gitCredential() target.GitCredential {
	return target.GitCredential{Username: a.Username, Token: a.Token, Isolated: !a.OwnComputer, Through: a.ThroughFor(), ServerURL: a.ServerURL, NoLFS: a.NoLFS && !a.OwnComputer}
}

// fetchBranchFiles gets the files of a branch that a clone on demand left out, with the access of ctx's person: the server's
// own git commands have none. It reports whether there was something to get, so that the command can run once more.
func (c *Coordinator) fetchBranchFiles(ctx context.Context, tgt target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project, workspaceID, dir, branch string) bool {
	repoURL := strings.TrimSpace(project.RepoURL)
	access, err := c.requireGitAccess(ctx, workspaceID, tgtCfg, project, GitAccess{})
	if err != nil || !access.OnDemand || !strings.HasPrefix(firstNonEmptyStr(access.CloneURL, repoURL), "https://") {
		return false
	}
	fetched := false
	err = WithGitToken(ctx, repoURL, access, func(ctx context.Context, after GitAccess) (GitAccess, error) {
		return c.requireGitAccess(ctx, workspaceID, tgtCfg, project, after)
	}, func(a GitAccess) error {
		var err error
		refs := []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch, "refs/remotes/origin/HEAD"}
		if branch == strings.TrimSpace(project.DefaultBranch) { // the local one can be older, and complete
			refs = refs[1:]
		}
		for _, ref := range refs {
			got, ferr := target.FetchMissingFiles(ctx, tgt, dir, firstNonEmptyStr(strings.TrimSpace(a.CloneURL), repoURL), ref, a.gitCredential(), checkoutFetchTimeout)
			if fetched = fetched || got; ferr == nil {
				return nil
			}
			err = ferr
		}
		return err
	})
	if err != nil {
		log.Printf("project %s: get the files of a branch: %s", project.ID, errkind.Of(err))
	}
	return fetched
}
