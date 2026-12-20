package target

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// CloneRepoWithToken clones repoURL like CloneRepo, authenticating with a short-lived GitHub token
// (username "x-access-token") for this one clone.
func CloneRepoWithToken(ctx context.Context, execTarget ExecutionTarget, repoURL, destDir, branch, token string) (string, error) {
	return CloneRepoWithCredential(ctx, execTarget, repoURL, destDir, branch, "x-access-token", token)
}

// CloneRepoWithCredential clones repoURL like CloneRepo, authenticating with username + token
// for this one clone (e.g. "x-access-token" for GitHub, "oauth2" for GitLab). The token travels
// on stdin (never argv, the environment of `docker exec`, the remote URL or a git config file):
// the script reads it into a shell variable that only a one-shot credential helper reads, and
// the helper chain is reset (`-c credential.helper=`) so the target's own helpers (osxkeychain,
// store) neither see nor persist it. origin stays the plain URL; later fetches use whatever
// credentials the target has.
func CloneRepoWithCredential(ctx context.Context, execTarget ExecutionTarget, repoURL, destDir, branch, username, token string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, "\n\r") {
		return "", errors.New("invalid clone token")
	}
	user := strings.TrimSpace(username)
	if user == "" {
		user = "x-access-token"
	}
	if err := ValidateGitUsername(user); err != nil {
		return "", err
	}
	return cloneRepoScript(ctx, execTarget.ExecOnce, repoURL, destDir, branch, user, []byte(token+"\n"))
}

func cloneRepoScript(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	repoURL, destDir, branch, username string,
	tokenStdin []byte,
) (string, error) {
	repoURL, branch, destDir, err := validateCloneArgs(repoURL, branch, destDir)
	if err != nil {
		return "", err
	}
	branchFlag := ""
	if branch != "" {
		branchFlag = " --branch " + ShellQuote(branch)
	}
	user := strings.TrimSpace(username)
	if user == "" {
		user = "x-access-token"
	}
	if err := ValidateGitUsername(user); err != nil {
		return "", err
	}
	// The helper answers only `get`; the token never leaves this shell process tree.
	helper := fmt.Sprintf(`!f() { test "$1" = get || exit 0; printf 'username=%%s\n' %s; printf 'password=%%s\n' "$TON618_CLONE_TOKEN"; }; f`, ShellQuote(user))
	script := fmt.Sprintf(`IFS= read -r TON618_CLONE_TOKEN || exit 3
export TON618_CLONE_TOKEN
dest=%s
if [ -e "$dest/.git" ]; then
  cd -- "$dest" && pwd -P
  exit 0
fi
if [ -e "$dest" ]; then
  echo "destination exists and is not a git repository: $dest" >&2
  exit 2
fi
mkdir -p -- "$(dirname -- "$dest")"
GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=%s git -c credential.helper= -c credential.helper=%s clone%s -- %s "$dest" >/dev/null && cd -- "$dest" && pwd -P
`, shellExprForPath(destDir), GitAllowProtocol, ShellQuote(helper), branchFlag, ShellQuote(repoURL))

	res, err := execFn(ctx, ExecRequest{Command: script, Shell: true, Stdin: tokenStdin, Timeout: 120 * time.Second})
	if err != nil {
		return "", fmt.Errorf("git clone: %w", err)
	}
	if res == nil {
		return "", errors.New("git clone returned empty result")
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("git clone failed with exit code %d", res.ExitCode)
		}
		return "", errors.New(msg)
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if resolved := strings.TrimSpace(lines[len(lines)-1]); resolved != "" {
		return resolved, nil
	}
	return destDir, nil
}
