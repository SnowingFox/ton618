package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// MachineWorkspaceRoot is the persistent volume inside a cloud machine (deploy/machines/Dockerfile).
const MachineWorkspaceRoot = protocol.MachineWorkspaceRoot

// checkoutRoot is the preferred checkout root probed on targets (tests point it elsewhere).
var checkoutRoot = MachineWorkspaceRoot

const (
	checkoutProbeTimeout = 8 * time.Second
	checkoutFetchTimeout = 20 * time.Second
	checkoutCloneTimeout = 120 * time.Second
	// checkoutRetryAfter spaces out retries of a failing checkout so a repo that can't be cloned
	// (no access, bad URL) doesn't cost every turn a clone attempt.
	checkoutRetryAfter = 5 * time.Minute
)

// ProjectCheckoutPath is where a project's repository lives on a target: project.Cwd on the
// project's own target, /workspace/<name> on a cloud machine (name = the project name made
// filesystem-safe, else the repository name).
func ProjectCheckoutPath(project protocol.Project, onMachine bool) string {
	if !onMachine {
		return strings.TrimSpace(project.Cwd)
	}
	return MachineWorkspaceRoot + "/" + projectCheckoutName(project)
}

// projectOnTarget reports whether project.Cwd is a path on targetID: the project's own target,
// or a legacy project without a target. A cloud project (no target, no path) never is.
func projectOnTarget(project protocol.Project, targetID string) bool {
	if strings.TrimSpace(project.TargetID) == "" {
		return strings.TrimSpace(project.Cwd) != ""
	}
	return project.TargetID == targetID
}

func projectCheckoutName(project protocol.Project) string {
	return protocol.MachineCheckoutName(project)
}

type checkoutEntry struct {
	path string
	err  error
	at   time.Time
}

// projectCheckouts caches, per (target connection, project, repository), where the project is
// checked out on a foreign target. Successes last for the server's lifetime; failures are
// retried after checkoutRetryAfter.
type projectCheckouts struct {
	mu      sync.Mutex
	entries map[string]checkoutEntry
	locks   keyedLocks
}

func (p *projectCheckouts) get(key string) (checkoutEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.entries[key]
	return e, ok
}

func (p *projectCheckouts) put(key string, e checkoutEntry) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[string]checkoutEntry)
	}
	p.entries[key] = e
}

// cachedPath returns a checkout already ensured on this target connection ("" if none).
func (p *projectCheckouts) cachedPath(key string) string {
	if e, ok := p.get(key); ok && e.err == nil {
		return e.path
	}
	return ""
}

func checkoutKey(targetID, epoch string, project protocol.Project) string {
	return strings.Join([]string{targetID, epoch, project.ID, strings.TrimSpace(project.RepoURL), projectCheckoutName(project)}, "\x00")
}

// ensureProjectCheckoutOnTarget makes sure the project's repository is checked out on a target
// other than the project's own and returns its path there: /workspace/<name> when /workspace is
// a writable directory (always on cloud machines), else $HOME/<name>. A missing checkout is
// cloned on the project's default branch; an existing one is verified to be a clone of RepoURL
// and fetched (best effort). Errors leave the caller on its old cwd fallback.
func (c *Coordinator) ensureProjectCheckoutOnTarget(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project) (string, error) {
	repoURL := strings.TrimSpace(project.RepoURL)
	if execTarget == nil || repoURL == "" {
		return "", errors.New("project has no repository to check out")
	}
	key := checkoutKey(tgtCfg.ID, c.nodeEpoch(tgtCfg.NodeID), project)
	if e, ok := c.checkouts.get(key); ok && (e.err == nil || time.Since(e.at) < checkoutRetryAfter) {
		return e.path, e.err
	}
	unlock := c.checkouts.locks.lock(tgtCfg.ID + "\x00" + projectCheckoutName(project))
	defer unlock()
	if e, ok := c.checkouts.get(key); ok && (e.err == nil || time.Since(e.at) < checkoutRetryAfter) {
		return e.path, e.err
	}

	path, err := ensureProjectCheckout(ctx, execTarget, project)
	if ctx.Err() == nil || err == nil { // a cancelled turn says nothing about the target
		c.checkouts.put(key, checkoutEntry{path: path, err: err, at: time.Now()})
	}
	who := firstNonEmptyStr(tgtCfg.MachineID, tgtCfg.ID)
	if err != nil {
		log.Printf("target %s: project %s checkout failed: %v", who, project.Name, err)
	} else {
		log.Printf("target %s: project %s checked out at %s", who, project.Name, path)
	}
	return path, err
}

// cachedProjectCheckout is the checkout path for out-of-band requests that must not clone
// (/btw, titles, rewind): the path a turn already ensured, else on a machine the fixed
// /workspace/<name>; "" otherwise.
func (c *Coordinator) cachedProjectCheckout(tgtCfg protocol.ExecutionTarget, project protocol.Project) string {
	if strings.TrimSpace(project.RepoURL) == "" {
		return ""
	}
	if p := c.checkouts.cachedPath(checkoutKey(tgtCfg.ID, c.nodeEpoch(tgtCfg.NodeID), project)); p != "" {
		return p
	}
	if tgtCfg.MachineID != "" {
		return ProjectCheckoutPath(project, true)
	}
	return ""
}

// ensureProjectCheckout probes <root>/<name> on tgt (root = /workspace when writable, else
// $HOME), then fetches an existing clone of project.RepoURL or clones a missing one.
func ensureProjectCheckout(ctx context.Context, tgt target.ExecutionTarget, project protocol.Project) (string, error) {
	path, err := ensureProjectCheckoutNamed(ctx, tgt, project, projectCheckoutName(project))
	var occ *checkoutOccupiedError
	if errors.As(err, &occ) {
		// Another project with the same (sanitized) name owns <root>/<name> on this target:
		// use a per-project directory instead of failing every turn of this project.
		return ensureProjectCheckoutNamed(ctx, tgt, project, projectCheckoutAltName(project))
	}
	return path, err
}

// checkoutOccupiedError: <root>/<name> exists but is not a clone of the project's repo.
type checkoutOccupiedError struct{ msg string }

func (e *checkoutOccupiedError) Error() string { return e.msg }

// projectCheckoutAltName is the collision-free checkout directory: <name>-<project id prefix>.
func projectCheckoutAltName(project protocol.Project) string {
	id := strings.ReplaceAll(strings.TrimSpace(project.ID), "-", "")
	if len(id) > 8 {
		id = id[:8]
	}
	if id == "" {
		return projectCheckoutName(project) + "-2"
	}
	return projectCheckoutName(project) + "-" + strings.ToLower(id)
}

func ensureProjectCheckoutNamed(ctx context.Context, tgt target.ExecutionTarget, project protocol.Project, name string) (string, error) {
	repoURL := strings.TrimSpace(project.RepoURL)
	pref := target.ShellQuote(checkoutRoot)
	script := `root="$HOME"
if [ -d ` + pref + ` ] && [ -w ` + pref + ` ]; then root=` + pref + `; fi
dest="$root/"` + target.ShellQuote(name) + `
printf 'dest=%s\n' "$dest"
if [ -e "$dest/.git" ]; then
  printf 'state=present\n'
  printf 'origin=%s\n' "$(git -C "$dest" config --get remote.origin.url 2>/dev/null)"
  printf 'path=%s\n' "$(cd "$dest" && pwd -P)"
elif [ -e "$dest" ]; then
  printf 'state=occupied\n'
else
  printf 'state=missing\n'
fi
`
	pctx, cancel := context.WithTimeout(ctx, checkoutProbeTimeout)
	res, err := tgt.ExecOnce(pctx, target.ExecRequest{Command: script, Shell: true, Timeout: checkoutProbeTimeout})
	cancel()
	if err != nil {
		return "", fmt.Errorf("probe checkout: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return "", fmt.Errorf("probe checkout: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	dest := kv["dest"]
	switch kv["state"] {
	case "present":
		if !sameRepoURL(kv["origin"], repoURL) {
			return "", &checkoutOccupiedError{fmt.Sprintf("%s is a checkout of %q, not %q", dest, kv["origin"], repoURL)}
		}
		path := firstNonEmptyStr(kv["path"], dest)
		fetchCheckout(ctx, tgt, path)
		return path, nil
	case "missing":
		if dest == "" {
			return "", errors.New("probe checkout: no destination")
		}
		return cloneCheckout(ctx, tgt, repoURL, dest, strings.TrimSpace(project.DefaultBranch))
	case "occupied":
		return "", &checkoutOccupiedError{fmt.Sprintf("%s exists and is not a git repository", dest)}
	default:
		return "", fmt.Errorf("probe checkout: unexpected output %q", firstLine(res.Stdout))
	}
}

// fetchCheckout refreshes origin's refs so new worktrees start from the remote tip. Best effort.
func fetchCheckout(ctx context.Context, tgt target.ExecutionTarget, path string) {
	fctx, cancel := context.WithTimeout(ctx, checkoutFetchTimeout)
	defer cancel()
	res, err := tgt.ExecOnce(fctx, target.ExecRequest{
		Command: "git",
		Args:    []string{"fetch", "--quiet", "--prune", "origin"},
		Cwd:     path,
		Env:     map[string]string{"GIT_TERMINAL_PROMPT": "0"},
		Timeout: checkoutFetchTimeout,
	})
	if err != nil || res == nil || res.ExitCode != 0 {
		msg := ""
		if err != nil {
			msg = err.Error()
		} else {
			msg = execFailure(res)
		}
		log.Printf("git fetch in %s failed (using the checkout as is): %s", path, msg)
	}
}

func cloneCheckout(ctx context.Context, tgt target.ExecutionTarget, repoURL, dest, branch string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, checkoutCloneTimeout)
	defer cancel()
	path, err := target.CloneRepoViaExec(cctx, tgt.ExecOnce, repoURL, dest, branch)
	if err != nil && branch != "" && cctx.Err() == nil && strings.Contains(err.Error(), "not found in upstream") {
		// The project's default branch is gone upstream: take the remote's default instead.
		path, err = target.CloneRepoViaExec(cctx, tgt.ExecOnce, repoURL, dest, "")
	}
	if err != nil {
		return "", fmt.Errorf("clone %s into %s: %w", repoURL, dest, err)
	}
	return path, nil
}

// sameRepoURL reports whether two git remote URLs name the same repository, ignoring scheme,
// credentials, a trailing ".git"/"/", host case, and scp-like vs URL syntax.
func sameRepoURL(a, b string) bool {
	na, nb := normalizeRepoURL(a), normalizeRepoURL(b)
	return na != "" && na == nb
}

func normalizeRepoURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		// scp-like: [user@]host:path (a local path has no colon before the first slash).
		if i := strings.Index(s, ":"); i > 0 && !strings.Contains(s[:i], "/") {
			host := s[:i]
			if at := strings.LastIndex(host, "@"); at >= 0 {
				host = host[at+1:]
			}
			s = strings.ToLower(host) + "/" + strings.TrimPrefix(s[i+1:], "/")
		}
	} else if u, err := url.Parse(s); err == nil {
		host := strings.ToLower(u.Hostname())
		if u.Scheme == "file" {
			host = ""
		}
		s = host + "/" + strings.TrimPrefix(u.Path, "/")
	}
	s = strings.TrimRight(s, "/")
	s = strings.TrimSuffix(s, ".git")
	return strings.TrimRight(s, "/")
}

// nodeEpoch identifies the current connection of a target's node, so state cached about a
// machine (installed CLI, checkouts) is re-checked after it reconnects or is recreated.
func (c *Coordinator) nodeEpoch(nodeID string) string {
	rt, ok := c.resolveNode(nodeID)
	if !ok || rt == nil {
		return ""
	}
	info := rt.Info()
	return info.ID + "@" + info.CreatedAt
}
