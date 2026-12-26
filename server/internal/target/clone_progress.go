package target

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CloneProgress is one progress report of a running `git clone --progress`.
type CloneProgress struct {
	// Step is git's own phase ("Receiving objects", "Resolving deltas", ...).
	Step string
	// Percent is the overall clone progress (0-100) derived from the step, nil while git
	// reports no percentage yet (the remote is still counting or compressing).
	Percent *int
}

// ErrCloneTimeout is a clone that ran past its own CloneRequest.Timeout (not a network
// timeout reported by git). Retrying it would just wait that long again.
var ErrCloneTimeout = errors.New("git clone timed out")

// CloneRequest describes one clone onto a target.
type CloneRequest struct {
	RepoURL string
	// Dest is a path on the target; a leading "~/" is expanded there, never on the server.
	Dest   string
	Branch string
	// Username is the HTTPS credential username sent by the one-shot helper when Token is set.
	// Defaults to "x-access-token" (GitHub); GitLab and GitLab-compatible hosts use "oauth2"
	// (or a configured git username).
	Username string
	// Token, when set, authenticates this one clone (the person's own GitHub or git host token). It reaches git on stdin through a one-shot credential helper,
	// like CloneRepoWithToken.
	Token string
	// Isolated: see GitCredential.Isolated.
	Isolated bool
	// Through, ServerURL and NoLFS: see GitCredential.
	Through, ServerURL string
	NoLFS              bool
	// OnDemand leaves out the contents of files until git needs them, which takes the network and the access again.
	OnDemand bool
	Timeout  time.Duration
}

var gitProgressRe = regexp.MustCompile(`^(?:remote:\s*)?([A-Za-z][A-Za-z ]*?):\s+(\d{1,3})%`)

// ParseGitProgress reads one line of `git clone --progress` stderr. ok is false for lines that
// carry no progress (warnings, "Cloning into ...").
func ParseGitProgress(line string) (CloneProgress, bool) {
	line = strings.TrimSpace(line)
	m := gitProgressRe.FindStringSubmatch(line)
	if m == nil {
		return CloneProgress{}, false
	}
	step := strings.TrimSpace(m[1])
	pct, err := strconv.Atoi(m[2])
	if err != nil || pct < 0 || pct > 100 {
		return CloneProgress{}, false
	}
	var overall int
	switch strings.ToLower(step) {
	case "receiving objects":
		overall = pct * 80 / 100
	case "resolving deltas":
		overall = 80 + pct*15/100
	case "updating files", "checking out files":
		overall = 95 + pct*5/100
	default:
		// Remote-side counting/compressing/enumerating: no download yet.
		return CloneProgress{Step: step}, true
	}
	return CloneProgress{Step: step, Percent: &overall}, true
}

// splitCRLF is a bufio.SplitFunc that ends tokens at '\r' or '\n' (git redraws progress with \r).
func splitCRLF(data []byte, atEOF bool) (int, []byte, error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// cloneScript builds the clone script shared by the streaming and buffered paths. With a token
// the first stdin line is read into a variable only the one-shot credential helper sees.
func cloneScript(req CloneRequest, progress bool) (string, error) {
	if strings.TrimSpace(req.Dest) == "" {
		return "", errors.New("clone destination is required")
	}
	repoURL, branch, dest, err := validateCloneArgs(req.RepoURL, req.Branch, req.Dest)
	if err != nil {
		return "", err
	}
	flags := ""
	if progress {
		flags += " --progress"
	}
	if branch != "" {
		flags += " --branch " + ShellQuote(branch)
	}
	if req.OnDemand {
		flags += " --filter=blob:none"
	}
	if req.NoLFS {
		flags += ` "$@"`
	}
	read, auth, err := GitCredential{Username: req.Username, Token: req.Token, Isolated: req.Isolated, Through: req.Through, ServerURL: req.ServerURL, NoLFS: req.NoLFS}.gitFlags(repoURL)
	if err != nil {
		return "", err
	}
	if req.NoLFS { // the new checkout keeps it, for its worktrees
		read += `set --
if command -v git-lfs >/dev/null 2>&1; then set -- --config 'filter.lfs.smudge=git-lfs smudge --skip -- %f' --config 'filter.lfs.process=git-lfs filter-process --skip'; fi
`
	}
	return fmt.Sprintf(`%sdest=%s
while [ "$dest" != "/" ] && [ "${dest%%/}" != "$dest" ]; do dest="${dest%%/}"; done
if [ -e "$dest/.git" ]; then
  cd -- "$dest" && pwd -P
  exit 0
fi
if [ -e "$dest" ]; then
  echo "destination exists and is not a git repository: $dest" >&2
  exit 2
fi
parent=$(dirname -- "$dest")
mkdir -p -- "$parent" || exit 1
tmp=$(mktemp -d "${parent%%/}/.ton618-clone-XXXXXX") || exit 1
lock=""
cleanup() {
  [ -n "$lock" ] && rmdir -- "$lock" 2>/dev/null || true
  chmod -R u+w -- "$tmp" 2>/dev/null || true
  rm -rf -- "$tmp" 2>/dev/null || true
}
trap cleanup EXIT
trap 'cleanup; exit 130' INT
trap 'cleanup; exit 143' TERM
trap 'cleanup; exit 129' HUP
GIT_TERMINAL_PROMPT=0 GIT_ALLOW_PROTOCOL=%s GIT_SSH_COMMAND="${GIT_SSH_COMMAND:-ssh -o BatchMode=yes}" git%s clone%s -- %s "$tmp/repo" >/dev/null || exit $?
lk="${dest}.ton618-lock"
i=0
while :; do
  if mkdir -- "$lk" 2>/dev/null; then
    lock="$lk"
    break
  fi
  if [ -e "$dest/.git" ]; then
    cd -- "$dest" && pwd -P
    exit 0
  fi
  if [ ! -e "$lk" ]; then
    # mkdir failed for a reason other than EEXIST (e.g. ENOSPC/EACCES): surface real stderr.
    mkdir -- "$lk" || exit $?
    lock="$lk"
    break
  fi
  if find "$lk" -maxdepth 0 -mmin +1 2>/dev/null | grep -q .; then
    rmdir -- "$lk" 2>/dev/null || true
    continue
  fi
  i=$((i + 1))
  if [ "$i" -ge 50 ]; then
    echo "could not acquire publish lock for $dest" >&2
    exit 2
  fi
  sleep 0.1 2>/dev/null || sleep 1
done
if [ -e "$dest/.git" ]; then
  cd -- "$dest" && pwd -P
  exit 0
fi
if [ -e "$dest" ]; then
  echo "destination exists and is not a git repository: $dest" >&2
  exit 2
fi
mv -- "$tmp/repo" "$dest" || exit $?
rmdir -- "$lock" 2>/dev/null || true
lock=""
cd -- "$dest" && pwd -P
`, read, shellExprForPath(dest), GitAllowProtocol, auth, flags, ShellQuote(repoURL)), nil
}

// CloneRepoWithProgress clones req.RepoURL into req.Dest on t, streaming `git clone --progress`
// to onProgress. A target that can't stream runs the same clone buffered (no progress). An
// existing clone at Dest is reused. Returns the resolved path on the target.
func CloneRepoWithProgress(ctx context.Context, t ExecutionTarget, req CloneRequest, onProgress func(CloneProgress)) (string, error) {
	if t == nil {
		return "", errors.New("execution target is required")
	}
	token := strings.TrimSpace(req.Token)
	if strings.ContainsAny(token, "\n\r") {
		return "", errors.New("invalid clone token")
	}
	req.Token = token
	if req.Timeout <= 0 {
		req.Timeout = 30 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	script, err := cloneScript(req, true)
	if err != nil {
		return "", err
	}
	var stdin []byte
	if token != "" {
		stdin = []byte(token + "\n")
	}
	started := time.Now()
	hitCloneBudget := func(err error) bool {
		if ctx.Err() != nil {
			return false
		}
		if cctx.Err() != nil {
			return true
		}
		if errors.Is(err, context.DeadlineExceeded) {
			grace := min(time.Second, req.Timeout/10)
			return time.Since(started) >= req.Timeout-grace
		}
		return false
	}

	proc, err := t.ExecStream(cctx, ExecRequest{Command: script, Shell: true, Timeout: req.Timeout})
	if err != nil || proc == nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if cctx.Err() != nil {
			return "", fmt.Errorf("%w after %s", ErrCloneTimeout, req.Timeout)
		}
		// No streaming on this target: one buffered exec, no progress.
		res, err := t.ExecOnce(cctx, ExecRequest{Command: script, Shell: true, Stdin: stdin, Timeout: req.Timeout})
		if err == nil && res != nil && res.ExitCode == 0 {
			return cloneResult(res, nil, token, req.Dest)
		}
		if hitCloneBudget(err) {
			return "", fmt.Errorf("%w after %s", ErrCloneTimeout, req.Timeout)
		}
		return cloneResult(res, err, token, req.Dest)
	}
	if proc.Stdin != nil {
		if len(stdin) > 0 {
			_, _ = proc.Stdin.Write(stdin)
		}
		_ = proc.Stdin.Close()
	}

	var wg sync.WaitGroup
	var stdout bytes.Buffer
	var tail []string
	wg.Add(2)
	go func() {
		defer wg.Done()
		if proc.Stdout != nil {
			_, _ = io.Copy(&stdout, proc.Stdout)
		}
	}()
	go func() {
		defer wg.Done()
		if proc.Stderr == nil {
			return
		}
		sc := bufio.NewScanner(proc.Stderr)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		sc.Split(splitCRLF)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if p, ok := ParseGitProgress(line); ok {
				if onProgress != nil && (token == "" || isSafeGitProgressStep(p.Step)) {
					onProgress(p)
				}
				continue
			}
			tail = append(tail, line)
			if len(tail) > 20 {
				tail = tail[len(tail)-20:]
			}
		}
	}()
	wg.Wait()
	waitErr := proc.Wait()
	if waitErr == nil {
		return cloneResult(&ExecResult{Stdout: stdout.String()}, nil, token, req.Dest)
	}
	if hitCloneBudget(waitErr) {
		return "", fmt.Errorf("%w after %s", ErrCloneTimeout, req.Timeout)
	}
	msg := strings.TrimSpace(strings.Join(tail, "\n"))
	if token != "" {
		return "", errors.New(SafeGitRemoteError(msg+"\n"+waitErr.Error(), token, 1))
	}
	if msg == "" {
		msg = waitErr.Error()
	}
	return "", errors.New(msg)
}

func cloneResult(res *ExecResult, err error, token string, dest string) (string, error) {
	if err != nil {
		if token != "" {
			return "", fmt.Errorf("git clone: %s", scrubCloneSecret(err.Error(), token))
		}
		return "", fmt.Errorf("git clone: %w", err)
	}
	if res == nil {
		return "", errors.New("git clone returned empty result")
	}
	if res.ExitCode != 0 {
		if token != "" {
			return "", errors.New(SafeGitRemoteError(res.Stderr, token, res.ExitCode))
		}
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
	return dest, nil
}
