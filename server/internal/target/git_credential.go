package target

import (
	"context"
	"errors"
	"fmt"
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
}

// gitFlags returns the shell lines that read the token, and the git -c flags for repoURL.
func (g GitCredential) gitFlags(repoURL string) (read, flags string, err error) {
	if g.Isolated && strings.HasPrefix(repoURL, "https://") {
		// The longest insteadOf match wins: the address stays itself whatever the computer rewrites.
		flags = " -c credential.helper= -c " + ShellQuote("url."+repoURL+".insteadOf="+repoURL)
	}
	if strings.TrimSpace(g.Token) == "" {
		return "", flags, nil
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
	return "IFS= read -r TON618_CLONE_TOKEN || exit 3\nexport TON618_CLONE_TOKEN\n",
		flags + " -c credential.helper= -c credential.helper=" + ShellQuote(helper), nil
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
	if repoURL == "" && cred.Token == "" && !cred.Isolated {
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
