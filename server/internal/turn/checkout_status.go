package turn

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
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
	base    protocol.ThreadCheckoutStatus
	started time.Time

	mu          sync.Mutex
	cur         *protocol.ThreadCheckoutStatus
	persistedAt time.Time
	persistedPh string
}

func (c *Coordinator) newCheckoutReporter(thread protocol.Thread, project protocol.Project, tgtCfg protocol.ExecutionTarget) *checkoutReporter {
	return &checkoutReporter{
		c:      c,
		thread: thread,
		base: protocol.ThreadCheckoutStatus{
			Repo:       protocol.RepoDisplayName(project),
			TargetID:   tgtCfg.ID,
			TargetName: strings.TrimSpace(tgtCfg.Name),
		},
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
	r.publish(func(st *protocol.ThreadCheckoutStatus) {
		st.Phase, st.Step = phase, step
		if pct != nil {
			v := *pct
			st.Percent = &v
		} else if phase != protocol.CheckoutPhaseCloning || step == "" {
			st.Percent = nil
		}
	})
}

func (r *checkoutReporter) ready(path string) {
	if r == nil || !r.reported() {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus) {
		st.Phase, st.Step, st.Percent, st.Path = protocol.CheckoutPhaseReady, "", nil, path
	})
}

// cancelled hides a phase this reporter left behind when its turn was cancelled mid-checkout.
func (r *checkoutReporter) cancelled() {
	if r == nil || !r.reported() {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseReady, "", nil
	})
}

func (r *checkoutReporter) fail(message, fix string) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus) {
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix = message, fix
	})
}

func (r *checkoutReporter) publish(mut func(*protocol.ThreadCheckoutStatus)) {
	now := time.Now().UTC()
	r.mu.Lock()
	if r.cur == nil {
		r.started = now
		cp := r.base
		cp.StartedAt = now.Format(time.RFC3339Nano)
		r.cur = &cp
	}
	mut(r.cur)
	r.cur.UpdatedAt = now.Format(time.RFC3339Nano)
	r.cur.ElapsedMS = now.Sub(r.started).Milliseconds()
	snap := *r.cur
	if snap.Percent != nil {
		v := *snap.Percent
		snap.Percent = &v
	}
	persist := snap.Phase != r.persistedPh || now.Sub(r.persistedAt) >= checkoutStatusPersistEvery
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
	if r.c.broadcaster != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: r.thread.WorkspaceID,
			Type:        "thread.checkout",
			ThreadID:    r.thread.ID,
			Checkout:    &snap,
		}
		if r.thread.Visibility == "private" {
			ev.OnlyUserID = r.thread.CreatedByUserID
			if ev.OnlyUserID == "" {
				return
			}
		}
		r.c.broadcaster.BroadcastWorkspaceEvent(ev)
	}
}

// --- one-line errors with one fix ---

var (
	reAuthFailed   = regexp.MustCompile(`(?i)authentication failed|could not read (username|password)|permission denied|invalid username or password|access denied|returned error: 40[13]|terminal prompts disabled|publickey`)
	reNotFound     = regexp.MustCompile(`(?i)repository not found|not found|does not appear to be a git repository|returned error: 404`)
	reNetwork      = regexp.MustCompile(`(?i)could not resolve host|connection (timed out|refused|reset)|network is unreachable|unable to access|failed to connect|early eof|the remote end hung up`)
	reTimedOut     = regexp.MustCompile(`(?i)timed out|deadline exceeded`)
	reDiskFull     = regexp.MustCompile(`(?i)no space left on device|disk quota exceeded`)
	reOffline      = regexp.MustCompile(`(?i)node .* (is )?(offline|not connected)|daemon disconnected|device is offline`)
	reNoGit        = regexp.MustCompile(`(?i)git: (command )?not found|git: not found`)
	reGitHubRemote = regexp.MustCompile(`(?i)(^|[/@.])github\.com[:/]`)
)

// describeCheckoutError turns a checkout failure into one short line ("Couldn't clone acme/web:
// permission denied") and one fix action. auth says what the GitHub App can do for the
// repository; onMachine is true on a cloud machine (where "use a cloud machine" is no fix).
func describeCheckoutError(repo, repoURL string, err error, auth CloneAuth, onMachine bool) (string, string) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	verb := "clone"
	var occ *checkoutOccupiedError
	isGitHub := reGitHubRemote.MatchString(repoURL)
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
	case reAuthFailed.MatchString(msg), isGitHub && reNotFound.MatchString(msg):
		if reAuthFailed.MatchString(msg) {
			reason = "permission denied"
		} else {
			reason = "repository not found"
		}
		switch {
		case isGitHub && auth.State == "not_connected":
			fix = protocol.CheckoutFixConnectGitHub
		case isGitHub && auth.State == "no_access":
			fix = protocol.CheckoutFixRepoAccess
		case isGitHub && auth.State == "" && auth.Token == "":
			fix = protocol.CheckoutFixConnectGitHub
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
	lines := strings.Split(strings.TrimSpace(msg), "\n")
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
			l = l[:87] + "…"
		}
		if l != "" {
			return strings.ToLower(l[:1]) + l[1:]
		}
	}
	return "something went wrong"
}

// --- messages sent while the checkout is being prepared ---

// pendingSend is a message that arrived while its turn was still preparing the checkout. It is
// folded into the turn's prompt once the repository is ready (and shown as a steer).
type pendingSend struct {
	steerID     string
	text        string
	attachments []protocol.TurnAttachment
	source      *protocol.MessageSource
}

// openPending starts accepting messages for the turn while its checkout is prepared.
func (m *managedTurn) openPending() {
	m.pendMu.Lock()
	m.pendOpen = true
	m.pendMu.Unlock()
}

// queuePending queues a message on a turn that is preparing its checkout. ok is false when the
// turn isn't preparing (the caller steers or waits as usual).
func (m *managedTurn) queuePending(text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource) (string, bool) {
	if m == nil {
		return "", false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	if !m.pendOpen {
		return "", false
	}
	id := uuid.NewString()
	m.pending = append(m.pending, pendingSend{steerID: id, text: text, attachments: attachments, source: source})
	return id, true
}

// cancelPending withdraws a queued message (edit / remove in the composer queue).
func (m *managedTurn) cancelPending(steerID string) bool {
	if m == nil {
		return false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	for i, p := range m.pending {
		if p.steerID == steerID {
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			return true
		}
	}
	return false
}

// preparing reports whether the turn is still queueing messages for after its checkout.
func (m *managedTurn) preparing() bool {
	if m == nil {
		return false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	return m.pendOpen
}

// drainPending stops queueing and returns what was queued, in order.
func (m *managedTurn) drainPending() []pendingSend {
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	m.pendOpen = false
	out := m.pending
	m.pending = nil
	return out
}

// foldPending appends queued messages to the turn's prompt and attachments, and emits one
// turn_steered per message so the transcript shows them in order and the composer queue
// acknowledges them by steer id.
func foldPending(ctx context.Context, norm *Normalizer, turnID string, input *StartTurnInput, pending []pendingSend) {
	for _, p := range pending {
		text := strings.TrimSpace(p.text)
		if text != "" {
			if strings.TrimSpace(input.Message) == "" {
				input.Message = text
			} else {
				input.Message = strings.TrimRight(input.Message, "\n") + "\n\n" + text
			}
		}
		if len(p.attachments) > 0 {
			input.Attachments = append(append([]protocol.TurnAttachment(nil), input.Attachments...), p.attachments...)
		}
		if norm != nil {
			_, _ = norm.Emit(ctx, protocol.StreamEvent{
				Type:        "turn_steered",
				TurnID:      turnID,
				SteerID:     p.steerID,
				Text:        text,
				SteerText:   text,
				Attachments: p.attachments,
				Source:      p.source,
				TS:          time.Now().UTC().Format(time.RFC3339Nano),
			})
		}
	}
}

// queueWhilePreparing queues a message on the thread's turn while that turn is still preparing
// (machine wake, clone, worktree). ok is false when there is no such turn.
func (c *Coordinator) queueWhilePreparing(threadID, text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource) (protocol.SteerReceipt, bool) {
	if strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return protocol.SteerReceipt{}, false
	}
	c.mu.RLock()
	m := c.active[threadID]
	var turnID string
	if m != nil {
		turnID = m.turnID
	}
	c.mu.RUnlock()
	if m == nil || turnID == "" {
		return protocol.SteerReceipt{}, false
	}
	id, ok := m.queuePending(strings.TrimSpace(text), attachments, source)
	if !ok {
		return protocol.SteerReceipt{}, false
	}
	return protocol.SteerReceipt{SteerID: id, TurnID: turnID, Status: "queued"}, true
}

// ErrNothingToRetry: the thread's last turn didn't fail on its checkout.
var ErrNothingToRetry = errors.New("the thread has no failed checkout to retry")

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
	var last *protocol.TurnRecord
	for i := range turns {
		if last == nil || turns[i].TurnIndex >= last.TurnIndex {
			last = &turns[i]
		}
	}
	c.forgetThreadCheckoutFailure(ctx, thread)
	if last == nil || last.Status != protocol.TurnStatusFailed || last.ErrorCode != ErrorCodeCheckoutFailed {
		// Nothing to re-run: prepare the checkout again so the next message finds it ready.
		if thread.CheckoutStatus != nil && thread.CheckoutStatus.Phase == protocol.CheckoutPhaseError {
			go c.PrepareThreadCheckout(context.WithoutCancel(ctx), threadID)
			return protocol.TurnRecord{}, nil
		}
		return protocol.TurnRecord{}, ErrNothingToRetry
	}
	input.Attachments = last.Attachments
	input.AttachmentsProvided = true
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
	if err != nil || strings.TrimSpace(proj.RepoURL) == "" || projectOnTarget(proj, thread.TargetID) {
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
	rt, ok := c.resolveNode(tgtCfg.NodeID)
	if !ok {
		return
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return
	}
	rep := c.newCheckoutReporter(thread, proj, tgtCfg)
	path, err := c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		auth := c.cloneAuth(ctx, thread.WorkspaceID, proj.RepoURL)
		line, fix := describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, err, auth, false)
		rep.fail(line, fix)
		return
	}
	ready := path
	if thread.Branch != "" && thread.WorktreePath == "" {
		rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
		unlock := c.checkouts.locks.lock("wt\x00" + thread.ID)
		wt, wtErr := execTarget.EnsureWorktree(ctx, path, thread.Branch)
		unlock()
		if wtErr != nil {
			log.Printf("thread %s: worktree for %s in %s: %v", thread.ID, thread.Branch, path, wtErr)
		}
		if wtErr == nil && wt != "" {
			ready = wt
			if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && latest.WorktreePath == "" {
				latest.WorktreePath = wt
				if _, err := c.store.UpdateThread(ctx, latest); err == nil {
					c.broadcastThreadSnapshot(ctx, thread.ID)
				}
			}
		}
	}
	rep.ready(ready)
}
