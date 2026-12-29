package turn

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/gitperson"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// ErrorCodeCheckoutFailed ends a turn whose project repository couldn't be checked out on the
// thread's target. The thread's checkoutStatus carries the one-line reason and the fix.
const ErrorCodeCheckoutFailed = "checkout_failed"

// checkoutStatusPersistEvery bounds how often live percent updates are written to the thread
// (phase changes are always written; broadcasts are never throttled here).
const checkoutStatusPersistEvery = 2 * time.Second

// checkoutReporter publishes a thread's checkout phases: stored on the thread (so a reload shows
// the last one) and broadcast as "thread.checkout" workspace events. Nothing is reported until
// the checkout does real work (a clone, a fetch, a worktree), so a ready checkout never flashes.
type checkoutReporter struct {
	c       *Coordinator
	thread  protocol.Thread
	project protocol.Project
	base    protocol.ThreadCheckoutStatus
	started time.Time
	// previewWorktree lists a pending Create worktree step while a fresh clone runs: only when
	// the thread's branch isn't the one the clone checks out (previewsWorktree).
	previewWorktree bool
	// fixUserID: whose Git account a failure is about ("" = not about one).
	fixUserID string
	// button is what the button of a failure shows and opens, nil = what its fix always does.
	button *protocol.FixButton

	mu  sync.Mutex
	cur *protocol.ThreadCheckoutStatus
	// build is the snapshot build this start queued (noteSnapshotBuild), merged into what is
	// published and saved from then on.
	build       *protocol.CheckoutSandboxInfo
	stepStarted map[string]time.Time
	persistedAt time.Time
	persistedPh string
}

func (c *Coordinator) newCheckoutReporter(thread protocol.Thread, project protocol.Project, tgtCfg protocol.ExecutionTarget) *checkoutReporter {
	return &checkoutReporter{
		c:       c,
		thread:  thread,
		project: project,
		base: protocol.ThreadCheckoutStatus{
			Repo:       protocol.RepoDisplayName(project),
			TargetID:   tgtCfg.ID,
			TargetName: strings.TrimSpace(tgtCfg.Name),
		},
		previewWorktree: previewsWorktree(thread, project),
		stepStarted:     make(map[string]time.Time),
	}
}

// reported reports whether any phase was published (so ready/error are worth publishing too).
func (r *checkoutReporter) reported() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cur != nil
}

func (r *checkoutReporter) progress(phase, step string, pct *int) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step = phase, step
		if pct != nil {
			v := *pct
			st.Percent = &v
		} else if phase != protocol.CheckoutPhaseCloning || step == "" {
			st.Percent = nil
		}
		r.updateStepsLocked(st, phase, step, pct, now)
	})
}

func (r *checkoutReporter) ready(path string) {
	if r == nil {
		return
	}
	if !r.reported() {
		// Nothing to do this time (a reused checkout): only a failure left by an earlier
		// attempt goes away, since it no longer holds (TON-346).
		r.clearStaleFailure()
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step, st.Percent, st.Path = protocol.CheckoutPhaseReady, "", nil, path
		r.finishStepsLocked(st, protocol.CheckoutStepCompleted, now)
	})
}

// cancelled clears a phase this reporter left behind when its turn was cancelled mid-checkout,
// so a cancelled setup never lingers as "running" or falsely claims "ready".
func (r *checkoutReporter) cancelled() {
	if r == nil || !r.reported() {
		return
	}
	r.mu.Lock()
	r.cur = nil
	r.stepStarted = make(map[string]time.Time)
	r.persistedPh = ""
	r.persistedAt = time.Time{}
	r.mu.Unlock()

	if store, ok := r.c.store.(CheckoutStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = store.SetThreadCheckoutStatus(ctx, r.thread.ID, nil)
		cancel()
	}
	r.c.showCheckout(r.thread, nil)
}

// showCheckout sends what a thread shows about its checkout to whoever sees the thread. nil: nothing any more.
func (c *Coordinator) showCheckout(thread protocol.Thread, st *protocol.ThreadCheckoutStatus) {
	ev := protocol.WorkspaceEvent{WorkspaceID: thread.WorkspaceID, Type: "thread.checkout", ThreadID: thread.ID, Checkout: st}
	if c.broadcaster != nil && ev.ScopeToThread(thread) {
		c.broadcaster.BroadcastWorkspaceEvent(ev)
	}
}

func (r *checkoutReporter) fail(message, fix string) {
	if r == nil {
		return
	}
	if fix == protocol.CheckoutFixUseCloud && r.project.LocalFolder {
		fix = protocol.CheckoutFixRetry // it runs only there
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix, st.FixUserID, st.FixButton = message, fix, r.fixUserID, r.button
		r.finishStepsLocked(st, protocol.CheckoutStepError, now)
	})
}

// buttonOf takes the button from an error that says who has to connect which account.
func (r *checkoutReporter) buttonOf(err error) {
	var denied *gitAccessError
	if r != nil && errors.As(err, &denied) {
		r.button = denied.button
	}
}

// failContinued is fail for a turn that runs anyway without the checkout (a captain in its home,
// TON-140): the same one-line error and fix, marked so the thread shows it as a note on the turn
// instead of a turn that never started.
func (r *checkoutReporter) failContinued(message, fix string) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix, st.FixUserID, st.FixButton, st.Continued = message, fix, r.fixUserID, r.button, true
		r.finishStepsLocked(st, protocol.CheckoutStepError, now)
	})
}

func (r *checkoutReporter) updateStepsLocked(st *protocol.ThreadCheckoutStatus, phase, step string, pct *int, now time.Time) {
	repo := strings.TrimSpace(st.Repo)
	if repo == "" {
		repo = "repository"
	}
	var stepID, label, detail string
	switch phase {
	case protocol.CheckoutPhaseCloning:
		stepID = "clone"
		label = "Clone " + repo
		detail = strings.TrimSpace(step)
	default:
		low := strings.ToLower(strings.TrimSpace(step))
		switch {
		case low == "fetching" || strings.HasPrefix(low, "fetch"):
			stepID = "fetch"
			label = "Fetch " + repo
			detail = "Updating origin refs"
		case strings.Contains(low, "worktree"):
			stepID = "worktree"
			label = "Create worktree"
			detail = strings.TrimSpace(r.thread.Branch)
		case strings.TrimSpace(step) != "":
			stepID = "prepare"
			label = strings.TrimSpace(step)
		default:
			stepID = "prepare"
			label = "Prepare environment"
		}
	}

	nowStr := now.Format(time.RFC3339Nano)
	for i := range st.Steps {
		if st.Steps[i].Status == protocol.CheckoutStepRunning && st.Steps[i].ID != stepID {
			st.Steps[i].Status = protocol.CheckoutStepCompleted
			st.Steps[i].Percent = nil
			if st.Steps[i].ID == "clone" {
				st.Steps[i].Detail = ""
			}
			st.Steps[i].CompletedAt = nowStr
			if started, ok := r.stepStarted[st.Steps[i].ID]; ok {
				st.Steps[i].DurationMS = now.Sub(started).Milliseconds()
			}
		}
	}

	idx := -1
	for i := range st.Steps {
		if st.Steps[i].ID == stepID {
			idx = i
			break
		}
	}
	if idx < 0 {
		st.Steps = append(st.Steps, protocol.CheckoutStep{
			ID:        stepID,
			Label:     label,
			Status:    protocol.CheckoutStepRunning,
			StartedAt: nowStr,
		})
		idx = len(st.Steps) - 1
		r.stepStarted[stepID] = now
	} else if st.Steps[idx].Status != protocol.CheckoutStepRunning {
		st.Steps[idx].Status = protocol.CheckoutStepRunning
		st.Steps[idx].Label = label
		st.Steps[idx].StartedAt = nowStr
		r.stepStarted[stepID] = now
	}
	if detail != "" {
		st.Steps[idx].Detail = detail
	}
	if pct != nil {
		v := *pct
		st.Steps[idx].Percent = &v
	} else if phase != protocol.CheckoutPhaseCloning || step == "" {
		st.Steps[idx].Percent = nil
	}

	// While a fresh clone runs, preview the worktree step it will need so the timeline doesn't
	// jump. Never during a fetch: the existing checkout may already have the branch (TON-346).
	if r.previewWorktree && phase == protocol.CheckoutPhaseCloning && !hasCheckoutStep(st.Steps, "worktree") {
		st.Steps = append(st.Steps, protocol.CheckoutStep{
			ID:     "worktree",
			Label:  "Create worktree",
			Status: protocol.CheckoutStepPending,
			Detail: strings.TrimSpace(r.thread.Branch),
		})
	}
}

func hasCheckoutStep(steps []protocol.CheckoutStep, id string) bool {
	for _, s := range steps {
		if s.ID == id {
			return true
		}
	}
	return false
}

func (r *checkoutReporter) finishStepsLocked(st *protocol.ThreadCheckoutStatus, terminalStatus string, now time.Time) {
	nowStr := now.Format(time.RFC3339Nano)
	marked := false
	kept := make([]protocol.CheckoutStep, 0, len(st.Steps))
	for _, s := range st.Steps {
		if s.Status == protocol.CheckoutStepPending {
			// Drop unstarted preview steps once setup settles.
			continue
		}
		if s.Status == protocol.CheckoutStepRunning {
			s.Status = terminalStatus
			s.Percent = nil
			if s.ID == "clone" && terminalStatus == protocol.CheckoutStepCompleted {
				s.Detail = ""
			}
			s.CompletedAt = nowStr
			if started, ok := r.stepStarted[s.ID]; ok {
				s.DurationMS = now.Sub(started).Milliseconds()
			}
			marked = true
		}
		kept = append(kept, s)
	}
	if terminalStatus == protocol.CheckoutStepError && !marked {
		repo := strings.TrimSpace(st.Repo)
		if repo == "" {
			repo = "repository"
		}
		kept = append(kept, protocol.CheckoutStep{
			ID:          "clone",
			Label:       "Clone " + repo,
			Status:      protocol.CheckoutStepError,
			CompletedAt: nowStr,
		})
	}
	st.Steps = kept
}

func cloneCheckoutSteps(steps []protocol.CheckoutStep) []protocol.CheckoutStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]protocol.CheckoutStep, len(steps))
	for i, s := range steps {
		if s.Percent != nil {
			v := *s.Percent
			s.Percent = &v
		}
		out[i] = s
	}
	return out
}

func (r *checkoutReporter) publish(mut func(*protocol.ThreadCheckoutStatus, time.Time)) {
	now := time.Now().UTC()
	r.mu.Lock()
	if r.cur == nil {
		r.started = now
		cp := r.base
		cp.StartedAt = now.Format(time.RFC3339Nano)
		r.cur = &cp
	}
	place := r.cur.Place
	mut(r.cur, now)
	placeChanged := placeOver(r.cur, place)
	r.mergeBuildLocked(r.cur)
	r.cur.UpdatedAt = now.Format(time.RFC3339Nano)
	r.cur.ElapsedMS = now.Sub(r.started).Milliseconds()
	snap := cloneCheckoutStatusSnapshot(*r.cur)
	persist := placeChanged || snap.Phase != r.persistedPh || now.Sub(r.persistedAt) >= checkoutStatusPersistEvery
	if persist {
		r.persistedPh, r.persistedAt = snap.Phase, now
	}
	r.mu.Unlock()

	if persist {
		if store, ok := r.c.store.(CheckoutStore); ok {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = store.SetThreadCheckoutStatus(ctx, r.thread.ID, &snap)
			cancel()
		}
	}
	r.c.showCheckout(r.thread, &snap)
}

// --- one-line errors with one fix ---

var (
	reAuthFailed = regexp.MustCompile(`(?i)authentication failed|could not read (username|password)|permission denied|invalid username or password|access denied|returned error: 40[13]|terminal prompts disabled|publickey`)
	reNotFound   = regexp.MustCompile(`(?i)repository not found|not found|does not appear to be a git repository|returned error: 404`)
	reNetwork    = regexp.MustCompile(`(?i)could not resolve host|connection (timed out|refused|reset)|network is unreachable|unable to access|failed to connect|early eof|the remote end hung up`)
	reTimedOut   = regexp.MustCompile(`(?i)timed out|deadline exceeded`)
	reDiskFull   = regexp.MustCompile(`(?i)no space left on device|disk quota exceeded`)
	reOffline    = regexp.MustCompile(`(?i)node .* (is )?(offline|not connected)|daemon disconnected|device is offline`)
	reNoGit      = regexp.MustCompile(`(?i)git: (command )?not found|git: not found`)
)

// describeCheckoutError turns a checkout failure into one short line ("Couldn't clone acme/web:
// permission denied") and one fix action. Missing access has its own message, which
// names who has to act; onMachine is true on a cloud machine (where "use a cloud machine" is no fix).
func (c *Coordinator) describeCheckoutError(repo, repoURL string, err error, onMachine bool) (string, string) {
	var denied *gitAccessError
	if errors.As(err, &denied) {
		return denied.message, denied.fix
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	verb := "clone"
	var occ *checkoutOccupiedError
	about := c.aboutAddress(repoURL)
	connects := about.Fix != "" // a host that people connect in ton618
	reason, fix := "", protocol.CheckoutFixRetry
	switch {
	case errors.As(err, &occ):
		reason = "the folder is already in use"
		verb = "check out"
	case reOffline.MatchString(msg):
		reason = "the device is offline"
		verb = "reach"
		fix = protocol.CheckoutFixUseCloud
	case reNoGit.MatchString(msg):
		reason = "git isn't installed"
		fix = protocol.CheckoutFixUseCloud
	case reDiskFull.MatchString(msg):
		reason = "no space left on the device"
	case reAuthFailed.MatchString(msg), connects && reNotFound.MatchString(msg):
		if reAuthFailed.MatchString(msg) {
			reason = "permission denied"
		} else {
			reason = "repository not found"
		}
		switch {
		case connects: // the person's own computer: its git login doesn't reach the repository
			fix = about.Fix
		case !onMachine:
			fix = protocol.CheckoutFixUseCloud
		}
	case reNotFound.MatchString(msg):
		reason = "repository not found"
	case reNetwork.MatchString(msg):
		reason = "network error"
	case reTimedOut.MatchString(msg):
		reason = "timed out"
	default:
		reason = shortCheckoutReason(msg)
	}
	if repo == "" {
		repo = "the repository"
	}
	return "Couldn't " + verb + " " + repo + ": " + reason, fix
}

// shortCheckoutReason is the last meaningful line of a git error, lowercased and trimmed.
func shortCheckoutReason(msg string) string {
	lines := strings.Split(strings.TrimSpace(hiddentoken.Hide(msg)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		l = strings.TrimPrefix(l, "fatal: ")
		l = strings.TrimPrefix(l, "error: ")
		if l == "" {
			continue
		}
		if i := strings.LastIndex(l, ": "); i > 0 && i < len(l)-2 && strings.HasPrefix(l, "clone ") {
			l = l[i+2:]
		}
		l = strings.TrimRight(l, ". ")
		if len(l) > 90 {
			l = textcut.Start(l, 87) + "…"
		}
		if l != "" {
			return withFirstLetter(l, unicode.ToLower)
		}
	}
	return "something went wrong"
}

// ErrNothingToRetry: the thread's last turn didn't fail on its checkout.
var ErrNothingToRetry = errors.New("the thread has no failed checkout to retry")

// ErrRetryNotYours: somebody else wrote the message.
var ErrRetryNotYours = errors.New("only the person who wrote this message can send it again")

// RetryCheckout re-runs the thread's last turn after its project checkout failed: the cached
// failure is forgotten so the clone runs now, and the failed turn is replaced by a new one with
// the same message.
func (c *Coordinator) RetryCheckout(ctx context.Context, threadID string, input StartTurnInput) (protocol.TurnRecord, error) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	turns, err := c.store.ListTurns(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	last := lastTurnOf(turns)
	c.forgetThreadCheckoutFailure(ctx, thread)
	if last == nil || last.Status != protocol.TurnStatusFailed || last.ErrorCode != ErrorCodeCheckoutFailed {
		// Nothing to re-run: prepare the checkout again so the next message finds it ready.
		if thread.CheckoutStatus != nil && thread.CheckoutStatus.Phase == protocol.CheckoutPhaseError {
			go c.PrepareThreadCheckout(context.WithoutCancel(ctx), threadID)
			return protocol.TurnRecord{}, nil
		}
		return protocol.TurnRecord{}, ErrNothingToRetry
	}
	// In a workstream the message runs on the account of whoever wrote it, so nobody else sends it again (TON-499).
	if retryNotYours(thread, last, input.UserID) {
		return protocol.TurnRecord{}, ErrRetryNotYours
	}
	input.Attachments = last.Attachments
	input.AttachmentsProvided, input.sameAgain = true, true
	if last.Intent == protocol.TurnIntentReadWaiting && input.CausedDirectly { // only a person reads now (TON-541)
		input.Intent = last.Intent
	}
	return c.EditTurn(ctx, threadID, last.ID, last.UserMessage, input)
}

func (c *Coordinator) forgetThreadCheckoutFailure(ctx context.Context, thread protocol.Thread) {
	if thread.ProjectID == "" {
		return
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil {
		return
	}
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return
	}
	c.forgetCheckoutFailure(tgtCfg, proj)
}

// PrepareThreadCheckout gets a new thread's project ready on its device before the first
// message: the clone (or fetch) and the thread's worktree, with the same cloning / preparing /
// ready / error status a turn shows. A message sent meanwhile starts a turn that waits on the
// same checkout. Cloud machines are prepared by their first turn (waking one costs credits).
func (c *Coordinator) PrepareThreadCheckout(ctx context.Context, threadID string) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil || thread.ProjectID == "" {
		return
	}
	proj, err := c.store.GetProject(ctx, thread.ProjectID)
	if err != nil || strings.TrimSpace(proj.RepoURL) == "" {
		return
	}
	if _, here, err := c.ProjectFolderFor(ctx, thread, proj); err != nil || here {
		return
	}
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil || tgtCfg.MachineID != "" {
		return
	}
	needRepo := strings.TrimSpace(thread.Cwd) == "" || (thread.Branch != "" && thread.WorktreePath == "")
	if !needRepo {
		return
	}
	rt, err := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
	if err != nil {
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return
	}
	ctx = gitperson.With(ctx, GitPerson(ctx, c.store, thread, "", nil))
	rep := c.newCheckoutReporter(thread, proj, tgtCfg)
	rep.fixUserID = gitperson.From(ctx)
	path, err := c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		line, fix := c.describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, err, false)
		rep.buttonOf(err)
		rep.fail(line, fix)
		return
	}
	ready := path
	if thread.Branch != "" && thread.WorktreePath == "" {
		wt, wtErr := c.pinThreadWorktree(ctx, &thread, execTarget, tgtCfg, proj, path, rep)
		if wtErr != nil {
			if ctx.Err() != nil || isProjectFolderError(wtErr) {
				rep.refuseFolder(ctx, wtErr)
				return
			}
			log.Printf("thread %s: worktree: %s", thread.ID, errkind.Of(wtErr))
			failThreadWorktree(rep, thread.Branch, wtErr)
			return
		}
		if wt != "" {
			ready = wt
		}
	}
	if err := checkProjectFolder(ctx, execTarget, tgtCfg, proj, ready); err != nil {
		rep.refuseFolder(ctx, err)
		return
	}
	rep.ready(ready)
}

// --- cloud sandbox steps (TON-203) ---

// cloudStep upserts one Setup environment step of a cloud thread (docs/cloud/CONTRACT.md
// "Injection"): the sandbox, agent and injection steps around the checkout. A step that starts
// running completes the one running before it. line is the status line under the message.
func (r *checkoutReporter) cloudStep(id, label, status, detail, command, line string) {
	if r == nil {
		return
	}
	r.publish(r.stepChange(id, label, status, detail, command, line))
}

// stepChange is the change of cloudStep, for who changes something else in the same go.
func (r *checkoutReporter) stepChange(id, label, status, detail, command, line string) func(*protocol.ThreadCheckoutStatus, time.Time) {
	return func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		if st.Phase == "" || st.Phase == protocol.CheckoutPhaseReady || st.Phase == protocol.CheckoutPhaseError {
			st.Phase = protocol.CheckoutPhasePreparing
		}
		if line != "" {
			st.Step = line
		}
		st.Percent = nil
		nowStr := now.Format(time.RFC3339Nano)
		finish := func(s *protocol.CheckoutStep, to string) {
			s.Status = to
			s.Percent = nil
			s.CompletedAt = nowStr
			if started, ok := r.stepStarted[s.ID]; ok {
				s.DurationMS = now.Sub(started).Milliseconds()
			}
		}
		if status == protocol.CheckoutStepRunning {
			for i := range st.Steps {
				if st.Steps[i].Status == protocol.CheckoutStepRunning && st.Steps[i].ID != id {
					finish(&st.Steps[i], protocol.CheckoutStepCompleted)
				}
			}
		}
		idx := -1
		for i := range st.Steps {
			if st.Steps[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			st.Steps = append(st.Steps, protocol.CheckoutStep{ID: id, Label: label})
			idx = len(st.Steps) - 1
		}
		s := &st.Steps[idx]
		if label != "" {
			s.Label = label
		}
		if detail != "" {
			s.Detail = detail
		}
		if command != "" {
			s.Command = command
		}
		switch status {
		case protocol.CheckoutStepRunning:
			if s.Status != protocol.CheckoutStepRunning {
				s.StartedAt = nowStr
				r.stepStarted[id] = now
			}
			// Clear any stale percentage from a prior phase or attempt whenever a step starts/switches (L3).
			s.Percent = nil
			s.Status = status
		case protocol.CheckoutStepSkipped:
			s.Status, s.Percent, s.CompletedAt, s.DurationMS = status, nil, nowStr, 0
		case protocol.CheckoutStepCompleted, protocol.CheckoutStepError:
			if s.Status == protocol.CheckoutStepRunning {
				finish(s, status)
			} else {
				s.Status = status
				s.CompletedAt = nowStr
			}
		default:
			s.Status = status
		}
	}
}

// cloudStepDone marks a cloud step completed (or error) when it exists, keeping its label.
func (r *checkoutReporter) cloudStepDone(id, status, detail string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	found := false
	if r.cur != nil {
		for _, s := range r.cur.Steps {
			if s.ID == id {
				found = true
				break
			}
		}
	}
	r.mu.Unlock()
	if found {
		r.cloudStep(id, "", status, detail, "", "")
	}
}

// setSandbox records which sandbox the steps ran in (the settled line and request id). The
// no-code note survives (it is set by injection, after the start).
func (r *checkoutReporter) setSandbox(info protocol.CheckoutSandboxInfo) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		cp := info
		if st.Sandbox != nil && st.Sandbox.NoCode && !cp.NoCode {
			cp.NoCode, cp.NoCodeReason, cp.GetCode = true, st.Sandbox.NoCodeReason, st.Sandbox.GetCode
		}
		st.Sandbox = &cp
	})
}

// noteSnapshotBuild records the snapshot build this start queued (the quiet "Building a snapshot
// for main in the background · View" line). It runs in the background, so it never republishes:
// while the setup is still running the build is kept for the next publish; once it settled, it is
// written to this turn's saved block only. A cancelled or replaced setup is left alone.
func (r *checkoutReporter) noteSnapshotBuild(turnID, id, branch string) {
	if r == nil || id == "" {
		return
	}
	r.mu.Lock()
	r.build = &protocol.CheckoutSandboxInfo{SnapshotBuildID: id, SnapshotBuildBranch: branch}
	cur := r.cur
	settled := cur != nil && (cur.Phase == protocol.CheckoutPhaseReady || cur.Phase == protocol.CheckoutPhaseError)
	r.mu.Unlock()
	if settled {
		r.saveOnTurn(turnID)
	}
}

func (r *checkoutReporter) mergeBuildLocked(st *protocol.ThreadCheckoutStatus) {
	if r.build == nil || st == nil || st.Sandbox == nil {
		return
	}
	st.Sandbox.SnapshotBuildID, st.Sandbox.SnapshotBuildBranch, st.Sandbox.SnapshotBuilding = r.build.SnapshotBuildID, r.build.SnapshotBuildBranch, true
}

// setNoCode marks the cloud start as having no project code, with the reason (TON-209).
func (r *checkoutReporter) setNoCode(reason string) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		if st.Sandbox == nil {
			st.Sandbox = &protocol.CheckoutSandboxInfo{}
		}
		st.Sandbox.NoCode, st.Sandbox.NoCodeReason = true, reason
	})
}

// TurnSetupStore is an optional Store extension (implemented by *db.DB): the Setup environment
// block kept on the turn that ran it (TON-209).
type TurnSetupStore interface {
	SetTurnSetupStatus(ctx context.Context, turnID string, st *protocol.ThreadCheckoutStatus) error
}

// saveOnTurn keeps the settled block on turnID so the turn shows its own steps after a reload,
// even when a later turn replaced the thread's status.
func (r *checkoutReporter) saveOnTurn(turnID string) {
	if r == nil || turnID == "" {
		return
	}
	r.mu.Lock()
	if r.cur == nil {
		r.mu.Unlock()
		return
	}
	r.mergeBuildLocked(r.cur)
	snap := *r.cur
	snap.Percent = nil
	snap.Steps = cloneCheckoutSteps(r.cur.Steps)
	if r.cur.Sandbox != nil {
		sb := *r.cur.Sandbox
		snap.Sandbox = &sb
	}
	r.mu.Unlock()
	if store, ok := r.c.store.(TurnSetupStore); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = store.SetTurnSetupStatus(ctx, turnID, &snap)
		cancel()
	}
}
