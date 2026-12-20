package target

import (
	"context"
	"errors"
	"fmt"
	"net/url"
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
	token := strings.TrimSpace(string(tokenStdin))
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
		return "", fmt.Errorf("git clone: %s", scrubCloneSecret(err.Error(), token))
	}
	if res == nil {
		return "", errors.New("git clone returned empty result")
	}
	if res.ExitCode != 0 {
		return "", errors.New(SafeGitRemoteError(res.Stderr, token, res.ExitCode))
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if resolved := strings.TrimSpace(lines[len(lines)-1]); resolved != "" {
		return resolved, nil
	}
	return destDir, nil
}

// scrubCloneSecret strips raw and URL-encoded forms of token from diagnostic text.
func scrubCloneSecret(msg, token string) string {
	token = strings.TrimSpace(token)
	if token == "" || msg == "" {
		return msg
	}
	out := strings.ReplaceAll(msg, token, "[REDACTED]")
	if qe := url.QueryEscape(token); qe != "" && qe != token {
		out = strings.ReplaceAll(out, qe, "[REDACTED]")
	}
	if pe := url.PathEscape(token); pe != "" && pe != token {
		out = strings.ReplaceAll(out, pe, "[REDACTED]")
	}
	return out
}

// SafeGitRemoteError maps stderr from a credentialed `git clone` or `git fetch` to a fixed local
// failure description. Hostile Git HTTP servers receive the token as auth and can send arbitrary
// `remote:` sideband lines, so raw stderr is NEVER returned to callers, API responses, turn
// status, or logs when credentials may have been sent.
//
// The returned phrases intentionally preserve the transient-retry and user-facing classification
// matchers in turn/project_checkout.go and turn/checkout_status.go.
func SafeGitRemoteError(stderr, token string, exitCode int) string {
	low := strings.ToLower(scrubCloneSecret(stderr, token))
	switch {
	case strings.Contains(low, "not found in upstream"):
		return "remote branch not found in upstream"
	case strings.Contains(low, "destination exists and is not a git repository"):
		return "destination exists and is not a git repository"
	case strings.Contains(low, "git: command not found") || strings.Contains(low, "git: not found"):
		return "git: command not found"
	case strings.Contains(low, "no space left on device") || strings.Contains(low, "disk quota exceeded"):
		return "no space left on device"
	case strings.Contains(low, "authentication failed") ||
		strings.Contains(low, "could not read username") ||
		strings.Contains(low, "could not read password") ||
		strings.Contains(low, "terminal prompts disabled") ||
		strings.Contains(low, "permission denied") ||
		strings.Contains(low, "access denied") ||
		strings.Contains(low, "http basic: access denied") ||
		strings.Contains(low, "returned error: 401") ||
		strings.Contains(low, "returned error: 403"):
		return "authentication failed (permission denied)"
	case strings.Contains(low, "repository not found") ||
		strings.Contains(low, "returned error: 404") ||
		strings.Contains(low, "does not appear to be a git repository"):
		return "repository not found"
	case strings.Contains(low, "timed out") || strings.Contains(low, "deadline exceeded"):
		return "connection timed out"
	case strings.Contains(low, "connection reset") ||
		strings.Contains(low, "reset by peer") ||
		strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "unexpected eof") ||
		strings.Contains(low, "early eof") ||
		strings.Contains(low, "remote end hung up") ||
		strings.Contains(low, "unexpected disconnect") ||
		strings.Contains(low, "transfer closed") ||
		strings.Contains(low, "recv failure") ||
		strings.Contains(low, "empty reply from server") ||
		strings.Contains(low, "returned error: 500") ||
		strings.Contains(low, "returned error: 502") ||
		strings.Contains(low, "returned error: 503") ||
		strings.Contains(low, "returned error: 504"):
		return "connection reset by peer"
	case strings.Contains(low, "could not resolve host") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "network is unreachable") ||
		strings.Contains(low, "failed to connect") ||
		strings.Contains(low, "unable to access") ||
		strings.Contains(low, "ssl") ||
		strings.Contains(low, "tls"):
		return "failed to connect to remote repository"
	case exitCode > 0:
		return fmt.Sprintf("git remote operation failed (exit code %d)", exitCode)
	default:
		return "git remote operation failed"
	}
}

var allowedGitProgressSteps = map[string]bool{
	"counting objects":    true,
	"compressing objects": true,
	"enumerating objects": true,
	"finding sources":     true,
	"receiving objects":   true,
	"resolving deltas":    true,
	"updating files":      true,
	"checking out files":  true,
	"total":               true,
}

func isSafeGitProgressStep(step string) bool {
	return allowedGitProgressSteps[strings.ToLower(strings.TrimSpace(step))]
}
