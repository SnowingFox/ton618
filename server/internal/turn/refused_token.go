package turn

import (
	"context"
	"errors"
	"regexp"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A Git host may end a token before it expires, also one of somebody who is still connected: GitHub
// allows a person a limited number of them and doesn't document which ones count. So a refused token
// is never the last word: the same person gets a new one, and the command runs once more.

// renewGitAccess asks for access again, after an answer whose token the host didn't accept.
type renewGitAccess func(ctx context.Context, after GitAccess) (GitAccess, error)

// reTokenRefused is what target.SafeGitRemoteError and git say when a host didn't accept a token, or
// hid the repository from it (GitHub answers "not found" then).
var reTokenRefused = regexp.MustCompile(`(?i)authentication failed|could not read (username|password)|invalid username or (password|token)|returned error: 40[134]|repository not found|repository '[^']+' not found`)

func gitTokenRefused(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	var fe *fetchExecError
	if errors.As(err, &fe) && fe.full != "" {
		msg = fe.full
	}
	return reTokenRefused.MatchString(msg)
}

// WithGitToken runs a git command with access. When the host refuses its token, the command runs once
// more with a new one. After that the error says whose account was refused and what to do. On the
// person's own computer git's own error stays: their login may be the one that was refused.
func WithGitToken(ctx context.Context, repoURL string, access GitAccess, renew renewGitAccess, run func(GitAccess) error) error {
	err := run(access)
	if access.Token == "" || renew == nil || ctx.Err() != nil || !gitTokenRefused(err) {
		return err
	}
	fresh, rerr := renew(ctx, access)
	if rerr != nil {
		if ctx.Err() != nil || fresh.OwnComputer {
			return err
		}
		return rerr // says who has to do what
	}
	again := ""
	if fresh.Token != access.Token { // a saved GitLab token can't be replaced by another one
		err, again = run(fresh), ", also with a new token"
	}
	if fresh.OwnComputer || ctx.Err() != nil || !gitTokenRefused(err) {
		return err
	}
	repo, host, page, fix := "this repository", "The Git host", "GitLab", protocol.CheckoutFixConnectGitLab
	if ref, perr := githost.ParseURL(repoURL); perr == nil {
		repo, host = ref.RepoPath, ref.Host
		if ref.HostKind == githost.HostGitHub {
			host, page, fix = "GitHub", "GitHub", protocol.CheckoutFixConnectGitHub
		}
	}
	return &gitAccessError{fix: fix, message: host + " refused " + firstNonEmptyStr(fresh.Account, "the connected account") + " for " + repo +
		again + ". Reconnect it in Settings → Account → Integrations → " + page + ", then retry"}
}
