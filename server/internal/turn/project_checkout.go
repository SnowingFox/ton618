package turn

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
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
	checkoutCloneTimeout = 30 * time.Minute
	// checkoutRetryAfter spaces out retries of a failing checkout so a repo that can't be cloned
	// (no access, bad URL) doesn't cost every turn a clone attempt.
	checkoutRetryAfter = 5 * time.Minute
)

// checkoutRetryBackoff is the pause before the one retry of a sandbox clone or fetch that hit a
// transient network error (TON-212); tests shorten it.
var checkoutRetryBackoff = 2 * time.Second

// reTransientGit matches git and transport errors worth one more try: a relay or proxy that
// dropped the connection, timed out, or answered 5xx. Auth, client 4xx, host-key and
// missing-repository errors never retry (transientGitError checks them first).
var (
	reTransientGit = regexp.MustCompile(`(?i)remote end hung up|early eof|unexpected eof|unexpected disconnect|connection reset|reset by peer|broken pipe|timed out|deadline exceeded|transfer closed|recv failure|empty reply from server|http/2 stream .* not closed cleanly|gnutls recv error|openssl ssl_read|(?:returned error:|http(?:/[0-9.]+)?)\s+5\d\d\b`)
	reClientHTTP   = regexp.MustCompile(`(?i)(?:returned error:|http(?:/[0-9.]+)?)\s+4\d\d\b`)
	reRepoNotFound = regexp.MustCompile(`(?i)repository not found|repository\s+'[^']+'\s+not found|does not appear to be a git repository|remote branch\s+\S+\s+not found in upstream|returned error:\s*404\b`)
	reHostKey      = regexp.MustCompile(`(?i)host key verification failed`)
)

// fetchExecError preserves full stderr for transient/auth classification while keeping logs
// bounded to summary.
type fetchExecError struct {
	full    string
	summary string
}

func (e *fetchExecError) Error() string { return e.summary }

// transientGitError reports whether a clone or fetch failure is worth one retry. Never an
// authentication, host-key, client 4xx, disk-full or missing-repository error, and never a
// clone that ran out its own time budget (that would just wait as long again).
func transientGitError(err error) bool {
	if err == nil || errors.Is(err, target.ErrCloneTimeout) || errors.Is(err, context.Canceled) {
		return false
	}
	msg := err.Error()
	var fe *fetchExecError
	if errors.As(err, &fe) && fe.full != "" {
		msg = fe.full
	}
	if reAuthFailed.MatchString(msg) || reHostKey.MatchString(msg) || reClientHTTP.MatchString(msg) || reRepoNotFound.MatchString(msg) || reDiskFull.MatchString(msg) {
		return false
	}
	return reTransientGit.MatchString(msg)
}

// sleepCtx waits d, false when ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// withRetryNote adds the muted "retried once" note to a step detail (TON-212).
func withRetryNote(detail string, retried bool) string {
	if !retried {
		return detail
	}
	if strings.TrimSpace(detail) == "" {
		return "retried once"
	}
	return detail + " · retried once"
}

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
// or a legacy folder project without a target. A project in the cloud never is: it is cloned wherever it is needed, and the
// path it can still have from an earlier computer says nothing about another one (TON-509).
func projectOnTarget(project protocol.Project, targetID string) bool {
	if strings.TrimSpace(project.TargetID) == "" {
		return strings.TrimSpace(project.Cwd) != "" && strings.TrimSpace(project.RepoURL) == ""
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
	// person: whose access a failed attempt used. It says nothing about anyone else.
	person string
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

// CheckoutStore is implemented by *db.DB: where a project is checked out on a foreign device
// target (so an old-location checkout is kept and reused) and the thread's last checkout phase.
type CheckoutStore interface {
	GetProjectCheckoutPath(ctx context.Context, projectID, targetID string) (string, bool, error)
	PutProjectCheckoutPath(ctx context.Context, projectID, targetID, path string, legacy bool) error
	DeleteProjectCheckout(ctx context.Context, projectID, targetID string) error
	SetThreadCheckoutStatus(ctx context.Context, threadID string, st *protocol.ThreadCheckoutStatus) error
}

// checkoutProgress receives checkout steps: phase is cloning or preparing; pct is git's own
// progress when it reports one.
type checkoutProgress func(phase, step string, pct *int)

func (p checkoutProgress) report(phase, step string, pct *int) {
	if p != nil {
		p(phase, step, pct)
	}
}

// checkoutOptions carry what ensureProjectCheckout needs beyond the project.
type checkoutOptions struct {
	// device: a user's own device (paired desktop, SSH devbox, embedded local node). New clones
	// go to ~/.ton618/workbench/<owner>/<repo>; otherwise (cloud machines) to <root>/<name>.
	device bool
	// recorded is a path recorded for this project on this target earlier ("" if none).
	recorded string
	// access is the person's credential for this clone or fetch.
	access GitAccess
	// renew asks for access again when the Git host refused its token (nil = never).
	renew    renewGitAccess
	progress checkoutProgress
	// retry: a clone or fetch that fails on a transient network error is tried once more after
	// checkoutRetryBackoff (sandboxes: injection and prebuild, TON-212).
	retry bool
}

// checkoutResult is where a checkout ended up.
type checkoutResult struct {
	path string
	// legacy: an existing checkout at the pre-workbench location, kept in place.
	legacy bool
	cloned bool
	// retried: the clone or fetch needed its one retry (set on failure too).
	retried bool
}

// ensureProjectCheckoutOnTarget makes sure the project's repository is checked out on a target
// other than the project's own and returns its path there. On a cloud machine that is
// /workspace/<name>; on a device a recorded checkout, else ~/.ton618/workbench/<owner>/<repo>
// (an existing clone at the old $HOME/<name> location is kept and recorded, never moved).
// A missing checkout is cloned on the project's default branch (with git's progress); an
// existing one is verified to be a clone of RepoURL and fetched (best effort).
func (c *Coordinator) ensureProjectCheckoutOnTarget(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project) (string, error) {
	return c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, project, "", nil)
}

func (c *Coordinator) ensureProjectCheckoutWithProgress(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project, workspaceID string, progress checkoutProgress) (string, error) {
	// A caller that shows progress (a thread's turn) shows a failure with its fix, so it retries
	// every time (the user may have just fixed access); quiet callers back off.
	return c.ensureProjectCheckoutBackoff(ctx, execTarget, tgtCfg, project, workspaceID, progress, progress == nil)
}

// ensureProjectCheckoutBackoff is ensureProjectCheckoutWithProgress with the retry rule spelled
// out: backoff reuses a failure younger than checkoutRetryAfter instead of cloning again. A
// captain's turn runs without its checkout when it fails (TON-140), so it backs off even though
// it shows progress; Retry (forgetCheckoutFailure) clears the failure.
func (c *Coordinator) ensureProjectCheckoutBackoff(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project, workspaceID string, progress checkoutProgress, backoff bool) (string, error) {
	res, err := c.ensureProjectCheckoutResult(ctx, execTarget, tgtCfg, project, workspaceID, progress, backoff)
	return res.path, err
}

// ensureProjectCheckoutResult is ensureProjectCheckoutBackoff with the whole result: a sandbox's
// injection and prebuild show when the clone or fetch needed its retry (TON-212). A cached
// result never reports a retry.
func (c *Coordinator) ensureProjectCheckoutResult(ctx context.Context, execTarget target.ExecutionTarget, tgtCfg protocol.ExecutionTarget, project protocol.Project, workspaceID string, progress checkoutProgress, backoff bool) (checkoutResult, error) {
	repoURL := strings.TrimSpace(project.RepoURL)
	if execTarget == nil || repoURL == "" {
		return checkoutResult{}, errors.New("project has no repository to check out")
	}
	// Before a checkout is reused as well: another member may have made it (TON-371).
	access, err := c.requireGitAccess(ctx, workspaceID, tgtCfg, project, GitAccess{})
	if err != nil {
		return checkoutResult{}, err
	}
	person := gitperson.From(ctx)
	key := checkoutKey(tgtCfg.ID, c.nodeEpoch(tgtCfg.NodeID), project)
	useCached := func(e checkoutEntry) bool {
		return e.err == nil || (backoff && e.person == person && time.Since(e.at) < checkoutRetryAfter)
	}
	if e, ok := c.checkouts.get(key); ok && useCached(e) {
		return checkoutResult{path: e.path}, e.err
	}
	unlock := c.checkouts.locks.lock(tgtCfg.ID + "\x00" + project.ID)
	defer unlock()
	if e, ok := c.checkouts.get(key); ok && useCached(e) {
		return checkoutResult{path: e.path}, e.err
	}

	renew := func(ctx context.Context, after GitAccess) (GitAccess, error) {
		return c.requireGitAccess(ctx, workspaceID, tgtCfg, project, after)
	}
	if access.OwnComputer {
		// Their connected account helps a computer without a git login; without it theirs applies.
		renew = func(ctx context.Context, after GitAccess) (GitAccess, error) {
			return c.gitAccess(ctx, workspaceID, tgtCfg, project, true, after)
		}
		if a, err := renew(ctx, GitAccess{}); err == nil {
			access = a
		}
	}
	device := !remoteTarget(tgtCfg)
	store, _ := c.store.(CheckoutStore)
	opts := checkoutOptions{device: device, access: access, renew: renew, progress: progress, retry: isCloudTarget(tgtCfg)}
	if device && store != nil {
		if p, _, err := store.GetProjectCheckoutPath(ctx, project.ID, tgtCfg.ID); err == nil {
			opts.recorded = p
		}
	}

	res, err := ensureProjectCheckout(ctx, execTarget, project, opts)
	if ctx.Err() == nil || err == nil { // a cancelled turn says nothing about the target
		c.checkouts.put(key, checkoutEntry{path: res.path, err: err, at: time.Now(), person: person})
	}
	who := firstNonEmptyStr(tgtCfg.MachineID, tgtCfg.ID)
	if err != nil {
		log.Printf("target %s: project %s checkout failed: %s", who, project.ID, errkind.Of(err))
		return checkoutResult{retried: res.retried}, err
	}
	if device && store != nil && (res.path != opts.recorded || res.legacy) {
		if perr := store.PutProjectCheckoutPath(context.WithoutCancel(ctx), project.ID, tgtCfg.ID, res.path, res.legacy); perr != nil {
			log.Printf("target %s: record checkout of project %s: %s", who, project.ID, errkind.Of(perr))
		}
	}
	switch {
	case res.legacy:
		log.Printf("target %s: project %s uses its existing checkout (kept in place)", who, project.ID)
	case res.cloned:
		log.Printf("target %s: project %s cloned", who, project.ID)
	default:
		log.Printf("target %s: project %s checked out", who, project.ID)
	}
	return res, nil
}

// forgetCheckoutFailure drops a cached checkout failure so the next attempt runs now (Retry).
func (c *Coordinator) forgetCheckoutFailure(tgtCfg protocol.ExecutionTarget, project protocol.Project) {
	key := checkoutKey(tgtCfg.ID, c.nodeEpoch(tgtCfg.NodeID), project)
	c.checkouts.mu.Lock()
	if e, ok := c.checkouts.entries[key]; ok && e.err != nil {
		delete(c.checkouts.entries, key)
	}
	c.checkouts.mu.Unlock()
}

// recordedProjectCheckout is the path recorded for project on a device target (TON-161:
// a project kept on several machines), "" when none is recorded or this is a cloud machine.
func (c *Coordinator) recordedProjectCheckout(ctx context.Context, tgtCfg protocol.ExecutionTarget, project protocol.Project) string {
	if remoteTarget(tgtCfg) {
		return ""
	}
	store, ok := c.store.(CheckoutStore)
	if !ok {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if p, _, err := store.GetProjectCheckoutPath(cctx, project.ID, tgtCfg.ID); err == nil {
		return strings.TrimSpace(p)
	}
	return ""
}

// cachedProjectCheckout is the checkout path for out-of-band requests that must not clone
// (/btw, titles, rewind): the path a turn already ensured, else the recorded device checkout,
// else on a machine the fixed /workspace/<name>; "" otherwise.
func (c *Coordinator) cachedProjectCheckout(tgtCfg protocol.ExecutionTarget, project protocol.Project) string {
	if strings.TrimSpace(project.RepoURL) == "" {
		return ""
	}
	if p := c.checkouts.cachedPath(checkoutKey(tgtCfg.ID, c.nodeEpoch(tgtCfg.NodeID), project)); p != "" {
		return p
	}
	if remoteTarget(tgtCfg) {
		return ProjectCheckoutPath(project, true)
	}
	if store, ok := c.store.(CheckoutStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if p, _, err := store.GetProjectCheckoutPath(ctx, project.ID, tgtCfg.ID); err == nil {
			return p
		}
	}
	return ""
}

// ensureProjectCheckout finds or makes the project's checkout on tgt.
//
// Cloud machine: <root>/<name> (root = /workspace when writable, else $HOME), or
// <name>-<id prefix> when another repository owns <name>.
//
// Device: the recorded path when it still holds the repository; else
// ~/.ton618/workbench/<owner>/<repo> when it holds it; else an existing clone at the old
// location (<root>/<name> or its -<id> variant), kept in place; else a fresh clone into the
// workbench (its -<id> variant when the workbench path is taken by something else).
func ensureProjectCheckout(ctx context.Context, tgt target.ExecutionTarget, project protocol.Project, opts checkoutOptions) (checkoutResult, error) {
	repoURL := strings.TrimSpace(project.RepoURL)
	name, alt := projectCheckoutName(project), projectCheckoutAltName(project)
	var cands []checkoutCandidate
	if opts.device {
		if p := strings.TrimSpace(opts.recorded); p != "" {
			cands = append(cands, checkoutCandidate{expr: target.ShellQuote(p), kind: candRecorded})
		}
		wb := protocol.WorkbenchCheckoutRel(project)
		cands = append(cands,
			checkoutCandidate{expr: `"$HOME/"` + target.ShellQuote(".ton618/workbench/"+wb), kind: candWorkbench, contained: true},
			checkoutCandidate{expr: `"$HOME/"` + target.ShellQuote(".ton618/workbench/"+wb+"-"+checkoutIDSuffix(project)), kind: candWorkbenchAlt, contained: true},
			checkoutCandidate{expr: `"$root/"` + target.ShellQuote(name), kind: candLegacy},
			checkoutCandidate{expr: `"$root/"` + target.ShellQuote(alt), kind: candLegacy},
		)
	} else {
		cands = append(cands,
			checkoutCandidate{expr: `"$root/"` + target.ShellQuote(name), kind: candWorkbench},
			checkoutCandidate{expr: `"$root/"` + target.ShellQuote(alt), kind: candWorkbenchAlt},
		)
	}
	probes, err := probeCheckouts(ctx, tgt, cands)
	if err != nil {
		return checkoutResult{}, err
	}
	// An existing clone of this repository wins, in candidate order.
	for _, pr := range probes {
		if pr.state == "present" && sameRepoURL(pr.origin, repoURL) {
			opts.progress.report(protocol.CheckoutPhasePreparing, "Fetching", nil)
			path := firstNonEmptyStr(pr.path, pr.dest)
			retried, denied := fetchCheckout(ctx, tgt, project.ID, path, repoURL, opts)
			if denied != nil {
				return checkoutResult{retried: retried}, denied
			}
			return checkoutResult{path: path, legacy: pr.kind == candLegacy, retried: retried}, nil
		}
	}
	// Otherwise clone into the first free new-location candidate.
	var dest string
	var reasons []string
	for _, pr := range probes {
		if pr.kind != candWorkbench && pr.kind != candWorkbenchAlt {
			continue
		}
		switch pr.state {
		case "missing":
			dest = pr.dest
		case "present":
			reasons = append(reasons, fmt.Sprintf("%s is a checkout of %q, not %q", pr.dest, pr.origin, repoURL))
		case "occupied":
			reasons = append(reasons, fmt.Sprintf("%s exists and is not a git repository", pr.dest))
		case "escaped":
			reasons = append(reasons, fmt.Sprintf("%s is a symbolic link or resolves outside ~/.ton618/workbench", pr.dest))
		}
		if dest != "" {
			break
		}
	}
	if dest == "" {
		if len(reasons) == 0 {
			return checkoutResult{}, errors.New("probe checkout: no destination")
		}
		return checkoutResult{}, &checkoutOccupiedError{strings.Join(reasons, "; ")}
	}
	opts.progress.report(protocol.CheckoutPhaseCloning, "", nil)
	path, retried := "", false
	err = WithGitToken(ctx, repoURL, opts.access, opts.renew, func(a GitAccess) error {
		again := false
		var err error
		path, again, err = cloneCheckout(ctx, tgt, project.ID, firstNonEmptyStr(strings.TrimSpace(a.CloneURL), repoURL), dest, strings.TrimSpace(project.DefaultBranch), a.gitCredential(), a.OnDemand && !opts.device, opts.progress, opts.retry)
		retried = retried || again
		return err
	})
	if err != nil {
		return checkoutResult{retried: retried}, err
	}
	return checkoutResult{path: path, cloned: true, retried: retried}, nil
}

type candidateKind int

const (
	candRecorded candidateKind = iota
	candWorkbench
	candWorkbenchAlt
	candLegacy
)

type checkoutCandidate struct {
	expr string // shell expression for the path ("$HOME/..." / "$root/..." / a quoted path)
	kind candidateKind
	// contained: the path must resolve inside ~/.ton618/workbench (no symlinked destination or
	// parent pointing elsewhere, e.g. at another member's checkout on a shared device).
	contained bool
}

type checkoutProbe struct {
	kind                      candidateKind
	dest, state, origin, path string
}

// probeCheckouts inspects every candidate path on tgt in one exec. $root is /workspace when
// writable (cloud machines), else $HOME.
func probeCheckouts(ctx context.Context, tgt target.ExecutionTarget, cands []checkoutCandidate) ([]checkoutProbe, error) {
	pref := target.ShellQuote(checkoutRoot)
	var b strings.Builder
	b.WriteString(`root="$HOME"
if [ -d ` + pref + ` ] && [ -w ` + pref + ` ]; then root=` + pref + `; fi
# The workbench is <physical ~/.ton618>/workbench; a symlinked workbench dir is never followed.
wb=""
if wbase=$(cd -- "$HOME/.ton618" 2>/dev/null && pwd -P) && [ ! -L "$HOME/.ton618/workbench" ]; then wb="$wbase/workbench"; fi
inside_wb() {
  r=$(cd -- "$1" 2>/dev/null && pwd -P) || return 1
  case "$r/" in "$wb"/*) return 0 ;; esac
  return 1
}
probe() {
  printf '%s.dest=%s\n' "$1" "$2"
  if [ "$3" = 1 ]; then
    d=$(dirname -- "$2")
    if [ -L "$2" ] || { [ -e "$d" ] && { [ -z "$wb" ] || ! inside_wb "$d"; }; }; then
      printf '%s.state=escaped\n' "$1"
      return
    fi
  fi
  if [ -e "$2/.git" ]; then
    printf '%s.state=present\n' "$1"
    printf '%s.origin=%s\n' "$1" "$(git -C "$2" config --get remote.origin.url 2>/dev/null)"
    printf '%s.path=%s\n' "$1" "$(cd "$2" && pwd -P)"
  elif [ -e "$2" ]; then
    printf '%s.state=occupied\n' "$1"
  else
    printf '%s.state=missing\n' "$1"
  fi
}
`)
	for i, c := range cands {
		contained := 0
		if c.contained {
			contained = 1
		}
		fmt.Fprintf(&b, "probe %d %s %d\n", i, c.expr, contained)
	}
	pctx, cancel := context.WithTimeout(ctx, checkoutProbeTimeout)
	res, err := tgt.ExecOnce(pctx, target.ExecRequest{Command: b.String(), Shell: true, Timeout: checkoutProbeTimeout})
	cancel()
	if err != nil {
		return nil, fmt.Errorf("probe checkout: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("probe checkout: %s", execFailure(res))
	}
	kv := parseKeyValues(res.Stdout)
	out := make([]checkoutProbe, 0, len(cands))
	for i, c := range cands {
		p := fmt.Sprintf("%d.", i)
		pr := checkoutProbe{kind: c.kind, dest: kv[p+"dest"], state: kv[p+"state"], origin: kv[p+"origin"], path: kv[p+"path"]}
		if pr.state == "" {
			return nil, fmt.Errorf("probe checkout: unexpected output %q", firstLine(res.Stdout))
		}
		out = append(out, pr)
	}
	return out, nil
}

// checkoutOccupiedError: every candidate directory is taken by something else.
type checkoutOccupiedError struct{ msg string }

func (e *checkoutOccupiedError) Error() string { return e.msg }

func checkoutIDSuffix(project protocol.Project) string {
	id := strings.ReplaceAll(strings.TrimSpace(project.ID), "-", "")
	if len(id) > 8 {
		id = id[:8]
	}
	if id == "" {
		return "2"
	}
	return strings.ToLower(id)
}

// projectCheckoutAltName is the collision-free checkout directory: <name>-<project id prefix>.
func projectCheckoutAltName(project protocol.Project) string {
	return projectCheckoutName(project) + "-" + checkoutIDSuffix(project)
}

// fetchCheckout refreshes origin's refs so new worktrees start from the remote tip. Best effort:
// a failure leaves the checkout as is. With retry, a transient network failure is tried once
// more after checkoutRetryBackoff (TON-212). Reports whether it retried. denied: the Git host
// refused the person twice, so they may not work in a checkout that somebody else may have made.
func fetchCheckout(ctx context.Context, tgt target.ExecutionTarget, projectID, path, repoURL string, opts checkoutOptions) (retried bool, denied error) {
	access, retry, progress := opts.access, opts.retry, opts.progress
	for {
		err := WithGitToken(ctx, repoURL, access, opts.renew, func(a GitAccess) error {
			access = a
			return fetchOnce(ctx, tgt, path, repoURL, a)
		})
		if err == nil {
			return retried, nil
		}
		if refused := (*gitAccessError)(nil); errors.As(err, &refused) {
			return retried, refused
		}
		if !retry || retried || ctx.Err() != nil || !transientGitError(err) {
			log.Printf("project %s: git fetch failed (using the checkout as is): %s", projectID, errkind.Of(err))
			return retried, nil
		}
		log.Printf("project %s: git fetch failed, retrying once: %s", projectID, errkind.Of(err))
		progress.report(protocol.CheckoutPhasePreparing, "Fetch failed on a network error; retrying", nil)
		if !sleepCtx(ctx, checkoutRetryBackoff) {
			return retried, nil
		}
		retried = true
	}
}

func fetchOnce(ctx context.Context, tgt target.ExecutionTarget, path, repoURL string, access GitAccess) error {
	fctx, cancel := context.WithTimeout(ctx, checkoutFetchTimeout)
	defer cancel()
	cred, from := access.gitCredential(), strings.TrimSpace(access.CloneURL)
	if from == "" && cred.Through != "" { // another address stands for a named one
		from = strings.TrimSpace(repoURL)
	}
	res, err := target.FetchWithCredential(fctx, tgt, path, from, cred, checkoutFetchTimeout)
	switch {
	case err == nil && res != nil && res.ExitCode == 0:
		return nil
	case fctx.Err() != nil && ctx.Err() == nil:
		return fmt.Errorf("git fetch timed out after %s", checkoutFetchTimeout)
	case err != nil:
		return err
	default:
		full := ""
		exitCode := 1
		if res != nil {
			full = strings.TrimSpace(res.Stderr)
			if res.ExitCode > 0 {
				exitCode = res.ExitCode
			}
		}
		return &fetchExecError{full: full, summary: target.SafeGitRemoteError(full, access.Token, exitCode)}
	}
}

// cloneCheckout clones repoURL into dest. With retry, a transient network failure is tried once
// more after checkoutRetryBackoff (TON-212); retried says it was, on failure too.
func cloneCheckout(ctx context.Context, tgt target.ExecutionTarget, projectID, repoURL, dest, branch string, cred target.GitCredential, onDemand bool, progress checkoutProgress, retry bool) (path string, retried bool, err error) {
	var last time.Time
	onProgress := func(p target.CloneProgress) {
		// git redraws many times a second: forward at most ~4 updates/s, always the 100%.
		if p.Percent != nil && *p.Percent < 100 && time.Since(last) < 250*time.Millisecond {
			return
		}
		last = time.Now()
		progress.report(protocol.CheckoutPhaseCloning, p.Step, p.Percent)
	}
	clone := func(req target.CloneRequest) (string, error) {
		path, err := target.CloneRepoWithProgress(ctx, tgt, req, onProgress)
		if err != nil && retry && !retried && ctx.Err() == nil && transientGitError(err) {
			log.Printf("project %s: git clone failed, retrying once: %s", projectID, errkind.Of(err))
			progress.report(protocol.CheckoutPhaseCloning, "Clone failed on a network error; retrying", nil)
			if sleepCtx(ctx, checkoutRetryBackoff) {
				retried = true
				path, err = target.CloneRepoWithProgress(ctx, tgt, req, onProgress)
			}
		}
		return path, err
	}
	req := target.CloneRequest{RepoURL: repoURL, Dest: dest, Branch: branch, Username: cred.Username, Token: cred.Token, Isolated: cred.Isolated,
		Through: cred.Through, ServerURL: cred.ServerURL, NoLFS: cred.NoLFS, OnDemand: onDemand, Timeout: checkoutCloneTimeout}
	path, err = clone(req)
	if err != nil && branch != "" && ctx.Err() == nil && strings.Contains(err.Error(), "not found in upstream") {
		// The project's default branch is gone upstream: take the remote's default instead.
		req.Branch = ""
		path, err = clone(req)
	}
	if err != nil {
		return "", retried, fmt.Errorf("clone %s into %s: %w", repoURL, dest, err)
	}
	return path, retried, nil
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
