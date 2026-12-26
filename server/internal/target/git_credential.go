package target

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// GitCredential authenticates one clone or fetch. The token travels on stdin and only a one-shot
// credential helper reads it: it never reaches argv, a URL, a git config file or the computer's
// own helpers.
type GitCredential struct {
	Username string // default "x-access-token"
	Token    string // "" = none
	// Isolated: the computer isn't the person's own, so its saved logins, ssh keys and URL
	// rewrites must not answer for them, even when there is no token (a public repository).
	Isolated bool
	// Through is the https address that git talks to instead of the repository's ("" = none), for this command only: origin
	// and every setting on the computer keep the repository's own. The token is for this address alone.
	Through string
	// ServerURL is this server's own address as sandboxes are told to reach it, "" elsewhere. It may be plain http within a
	// private network, so Through may be http there, and only there.
	ServerURL string
	// NoLFS leaves the pointers of large files in the checkout. A clone keeps that for its later worktrees.
	NoLFS bool
}

// gitFlags returns the shell lines that read the token, and the git -c flags for repoURL.
func (g GitCredential) gitFlags(repoURL string) (read, flags string, err error) {
	if g.NoLFS {
		read = "export GIT_LFS_SKIP_SMUDGE=1\n"
	}
	helperKey := "credential.helper="
	if g.Through != "" {
		if err := validateThrough(g.Through, g.ServerURL, repoURL); err != nil {
			return "", "", err
		}
		flags = " -c credential.helper= -c " + ShellQuote("url."+g.Through+".insteadOf="+repoURL)
		helperKey = ShellQuote("credential." + g.Through + ".helper=")
	} else if g.Isolated && strings.HasPrefix(repoURL, "https://") {
		// The longest insteadOf match wins: the address stays itself whatever the computer rewrites.
		flags = " -c credential.helper= -c " + ShellQuote("url."+repoURL+".insteadOf="+repoURL)
	}
	if strings.TrimSpace(g.Token) == "" {
		return read, flags, nil
	}
	if strings.ContainsAny(g.Token, "\r\n") {
		return "", "", errors.New("invalid git token")
	}
	user := strings.TrimSpace(g.Username)
	if user == "" {
		user = "x-access-token"
	}
	if err := ValidateGitUsername(user); err != nil {
		return "", "", err
	}
	helper := fmt.Sprintf(`!f() { test "$1" = get || exit 0; printf 'username=%%s\n' %s; printf 'password=%%s\n' "$TON618_CLONE_TOKEN"; }; f`, ShellQuote(user))
	return read + "IFS= read -r TON618_CLONE_TOKEN || exit 3\nexport TON618_CLONE_TOKEN\n",
		flags + " -c credential.helper= -c " + helperKey + ShellQuote(helper), nil
}

// FetchMissingFiles gets the contents of the files of ref that a clone on demand left out. fetched is false when there was
// nothing to get, as in every other checkout.
func FetchMissingFiles(ctx context.Context, t ExecutionTarget, dir, repoURL, ref string, cred GitCredential, timeout time.Duration) (fetched bool, err error) {
	if err := validateRef(ref); err != nil || strings.TrimSpace(ref) == "" {
		return false, invalidf("a branch or commit is required")
	}
	read, flags, err := cred.gitFlags(repoURL)
	if err != nil {
		return false, err
	}
	// The second git is the one that git itself runs for such files, here with the person's access.
	res, err := t.ExecOnce(ctx, ExecRequest{Shell: true, Cwd: dir, Stdin: cred.stdin(), Timeout: timeout, Command: read + `[ -n "$(git config --get remote.origin.partialclonefilter)" ] || { echo nothing; exit 0; }
missing=$(git rev-list --objects --missing=print -1 ` + ShellQuote(ref) + ` -- | sed -n 's/^?//p') || exit $?
[ -n "$missing" ] || { echo nothing; exit 0; }
printf '%s\n' "$missing" | GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=` + GitAllowProtocol + ` git` + flags + ` -c fetch.negotiationAlgorithm=noop fetch --quiet --no-tags --no-write-fetch-head --recurse-submodules=no --filter=blob:none --stdin ` + ShellQuote(repoURL)})
	if err != nil {
		return false, err
	}
	if res == nil || res.ExitCode != 0 {
		stderr, code := "", 1
		if res != nil {
			stderr, code = res.Stderr, res.ExitCode
		}
		return false, errors.New(SafeGitRemoteError(stderr, cred.Token, code))
	}
	return strings.TrimSpace(res.Stdout) != "nothing", nil
}

// validateThrough: a token goes to this address, so it has to be https or this server itself, and "=" would end the name of
// a git setting.
func validateThrough(through, serverURL, repoURL string) error {
	checked := through
	if plain, ok := strings.CutPrefix(through, "http://"); ok && sameServer(through, serverURL) {
		checked = "https://" + plain // everything else about the address counts all the same
	}
	if err := ValidateRepoURL(checked); err != nil {
		return err
	}
	if !strings.HasPrefix(checked, "https://") || !strings.HasPrefix(repoURL, "https://") || strings.Contains(through, "=") {
		return invalidf("another address to fetch from needs https on both sides")
	}
	return nil
}

// sameServer: scheme, host and port are exactly those of serverURL.
func sameServer(address, serverURL string) bool {
	a, aerr := url.Parse(address)
	b, berr := url.Parse(strings.TrimSpace(serverURL))
	return aerr == nil && berr == nil && b.Host != "" && a.User == nil && a.Scheme == b.Scheme && a.Host == b.Host
}

func (g GitCredential) stdin() []byte {
	if strings.TrimSpace(g.Token) == "" {
		return nil
	}
	return []byte(strings.TrimSpace(g.Token) + "\n")
}

// FetchWithCredential runs `git fetch --prune` in the checkout at dir from repoURL's address
// ("" = whatever origin says), updating origin's branches.
func FetchWithCredential(ctx context.Context, t ExecutionTarget, dir, repoURL string, cred GitCredential, timeout time.Duration) (*ExecResult, error) {
	if repoURL == "" && cred.Token == "" && !cred.Isolated && cred.Through == "" {
		// The person's own computer, with their own git login.
		return t.ExecOnce(ctx, ExecRequest{Command: "git", Args: []string{"fetch", "--quiet", "--prune", "origin"}, Cwd: dir,
			Env: map[string]string{"GIT_TERMINAL_PROMPT": "0"}, Timeout: timeout})
	}
	read, flags, err := cred.gitFlags(repoURL)
	if err != nil {
		return nil, err
	}
	from := "origin"
	if repoURL != "" {
		from = ShellQuote(repoURL) + " '+refs/heads/*:refs/remotes/origin/*'"
	}
	return t.ExecOnce(ctx, ExecRequest{
		Command: read + "GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=" + GitAllowProtocol + " git" + flags + " fetch --quiet --prune " + from,
		Shell:   true, Cwd: dir, Stdin: cred.stdin(), Timeout: timeout,
	})
}
