package turn

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

var (
	// workflowRefusalRe is GitHub's answer to a push that changes a workflow file with a token that
	// lacks the workflows permission. ton618 never asks for it: a pushed workflow can read the
	// repository's Actions secrets.
	workflowRefusalRe = regexp.MustCompile("(?i)refusing to allow .+ to create or update workflow `?([^`\\s]+)`? without `?workflows?`? (?:permission|scope)")
	// noCredentialRe is the sandbox's credential helper saying why the person has no access.
	noCredentialRe = regexp.MustCompile(`(?m)ton618: no credential for \S+: (.+)$`)
	// noWriteRe is a Git host refusing the person's own token.
	noWriteRe = regexp.MustCompile(`(?i)(permission to \S+ denied to|write access to repository not granted|requested URL returned error: 403)`)
	// noRepositoryRe is a Git host that doesn't know the repository, or doesn't show it to this account.
	noRepositoryRe = regexp.MustCompile(`(?i)(repository not found|repository '\S+' not found|requested URL returned error: 404)`)
	// limitRe is a Git host that wants fewer requests, also with a 403: another try works later.
	limitRe = regexp.MustCompile(`(?i)(rate limit|too many requests|abuse detection|returned error: 429)`)
	// fullDiskRe is any program in the sandbox that couldn't write.
	fullDiskRe = regexp.MustCompile(`(?i)(no space left on device|disk quota exceeded|out of diskspace)`)
)

// onlyHere ends every warning about work that no save can take now. It covers all of it, whatever it is.
const onlyHere = ". Until then, everything that changed is only in this sandbox"

// errNoRepository is what a person reads about the files of a thread that no push can save.
var errNoRepository = sandbox.RefusedForTheWork(errors.New("this thread has no repository, so its files exist only in this sandbox. Download them or connect one"))

// pushRefusal turns a push that ton618 or the Git host refused into a sandbox.ErrNotPushed: trying
// again gives the same answer until a person does something, so the sandbox must keep the work. The
// text says what to do. Other failures (the network, a timeout) stay as they are.
func pushRefusal(res cloudsync.PushResult, err error) error {
	switch {
	case err == nil && len(res.Refused) > 0:
		return sandbox.SecretsInCommits(res.Refused)
	case errors.Is(err, cloudsync.ErrUnchecked):
		return fmt.Errorf("%w: %w", sandbox.ErrNotPushed, err)
	case err == nil:
		return nil
	}
	text := err.Error()
	if limitRe.MatchString(text) {
		return err
	}
	if m := workflowRefusalRe.FindStringSubmatch(text); m != nil {
		return sandbox.RefusedForTheWork(fmt.Errorf("%w: GitHub refused it because it changes %s. ton618 doesn't ask for permission to change workflow files, so push that file yourself", sandbox.ErrNotPushed, m[1]))
	}
	if m := noCredentialRe.FindStringSubmatch(text); m != nil {
		return fmt.Errorf("%w: %s", sandbox.ErrNotPushed, strings.TrimSpace(m[1]))
	}
	if signInRefusedRe.MatchString(text) {
		return noAccess("the Git host refused the sign-in twice. The person this thread works for has to reconnect their account: Settings → Account → Integrations")
	}
	if noWriteRe.MatchString(text) {
		why := "the Git account this thread works with can't push to this repository. It needs write access there"
		if (config.Config{}).CodeProvider() == githost.ProviderGitHub {
			why += ", and on GitHub the ton618 GitHub App has to be installed for it: Settings → Account → Integrations"
		}
		return noAccess(why)
	}
	if noRepositoryRe.MatchString(text) {
		return noAccess("the repository doesn't exist any more, or the Git account this thread works with can't see it")
	}
	return err
}

// noAccess is a push that can't work until a person gives this thread's Git account the access.
func noAccess(why string) error {
	return sandbox.NoAccess(fmt.Errorf("%w: %s%s", sandbox.ErrNotPushed, why, onlyHere))
}

// pushProblem is pushRefusal for a thread. The sandbox's git can't always tell a person without access from a Git host
// that didn't answer the server or limits requests, so the server asks again itself. When it can't tell either, another
// try can work.
func (c *Coordinator) pushProblem(ctx context.Context, thread protocol.Thread, res cloudsync.PushResult, err error) error {
	refusal := pushRefusal(res, err)
	if err == nil || !errors.Is(refusal, sandbox.ErrNoAccess) && !noCredentialRe.MatchString(err.Error()) {
		return refusal
	}
	a, asked, aerr := c.gitWriteAccess(ctx, thread)
	switch host := (*GitHostProblem)(nil); {
	case !asked:
		return refusal
	case errors.As(aerr, &host):
		return fmt.Errorf("%w: %s", sandbox.ErrNotPushed, host.Message)
	case aerr != nil:
		return fmt.Errorf("%w: the access to the repository can't be checked now", sandbox.ErrNotPushed)
	case !a.Usable && a.Message != "":
		return noAccess(a.Message)
	case a.About.Name != "" && a.About.App == "" && !a.About.Tokens && noWriteRe.MatchString(err.Error()): // no App to install there
		return noAccess("the account this thread works with can't push to this repository. It needs write access on " + a.About.Name)
	}
	return refusal
}

// gitWriteAccess asks whether the person that thread's last turn worked for can push to its repository. asked is false
// when nobody can tell (no project, no API server).
func (c *Coordinator) gitWriteAccess(ctx context.Context, thread protocol.Thread) (a GitAccess, asked bool, err error) {
	c.cfgMu.RLock()
	ask := c.gitAccessSource
	c.cfgMu.RUnlock()
	if ask == nil || thread.ProjectID == "" {
		return a, false, nil
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return a, true, err
	}
	last := protocol.TurnRecord{}
	if thread.LastTurnID != "" {
		if last, err = c.store.GetTurn(ctx, thread.LastTurnID); err != nil {
			return a, true, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	a, err = ask(ctx, GitAccessInput{WorkspaceID: thread.WorkspaceID, PersonID: GitPerson(ctx, c.store, thread, last.UserID, last.Source), Project: proj, Write: true,
		Target: protocol.ExecutionTarget{ID: db.CloudTargetID(thread.WorkspaceID), Kind: protocol.TargetKindCloud}})
	return a, true, err
}

// fullDisk says in plain words that a save failed because the sandbox's disk is full.
func fullDisk(err error) error {
	if err == nil || errors.Is(err, sandbox.ErrInTheWork) || !fullDiskRe.MatchString(err.Error()) {
		return err
	}
	return sandbox.DiskFull(errors.New("the disk of this sandbox is full, so nothing can be saved. Free some space in it, or download your files" + onlyHere))
}

// signInRefusedRe is git after the host refused the credential itself.
var signInRefusedRe = regexp.MustCompile(`(?i)authentication failed for|returned error: 401|invalid username or (password|token)`)

// pushOnceMore pushes, and once more when the host refused the sign-in: the sandbox's git asks for a
// credential again, and the server gives it a new token when GitHub ended the last one.
func pushOnceMore(ctx context.Context, push func(context.Context) (cloudsync.PushResult, error)) (cloudsync.PushResult, error) {
	res, err := push(ctx)
	if err != nil && ctx.Err() == nil && signInRefusedRe.MatchString(err.Error()) {
		return push(ctx)
	}
	return res, err
}

// savedWorkAuthor is who ton618's own commit of a cloud thread's unsaved work belongs to: the person
// the thread's last turn worked for, like the agent's commits. Empty = ton618 itself.
func (c *Coordinator) savedWorkAuthor(ctx context.Context, thread protocol.Thread) (name, email string) {
	last := protocol.TurnRecord{}
	if thread.LastTurnID != "" {
		got, err := c.store.GetTurn(ctx, thread.LastTurnID)
		if err != nil || got.ThreadID != thread.ID {
			return "", ""
		}
		last = got
	}
	id := c.pushIdentityFor(ctx, PushIdentityInput{Thread: thread, Target: protocol.ExecutionTarget{Kind: protocol.TargetKindCloud},
		PersonID: GitPerson(ctx, c.store, thread, last.UserID, last.Source)})
	return id.AuthorName, id.AuthorEmail
}
