package turn

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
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
)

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
	if m := workflowRefusalRe.FindStringSubmatch(text); m != nil {
		return sandbox.RefusedForTheWork(fmt.Errorf("%w: GitHub refused it because it changes %s. ton618 doesn't ask for permission to change workflow files, so push that file yourself", sandbox.ErrNotPushed, m[1]))
	}
	if m := noCredentialRe.FindStringSubmatch(text); m != nil {
		return fmt.Errorf("%w: %s", sandbox.ErrNotPushed, strings.TrimSpace(m[1]))
	}
	if signInRefusedRe.MatchString(text) {
		return fmt.Errorf("%w: the Git host refused the sign-in twice. The person this thread works for has to reconnect their account: Settings → Account → Integrations", sandbox.ErrNotPushed)
	}
	if noWriteRe.MatchString(text) {
		return fmt.Errorf("%w: the Git account this thread works with can't push to this repository. It needs write access there, and on GitHub the ton618 GitHub App has to be installed for it: Settings → Account → Integrations", sandbox.ErrNotPushed)
	}
	return err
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
