package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// Flow freshness (TON-350, review v4) is kept by one boring reconciler, like the Workstream status
// reconciler (TON-342):
//   - Request paths only mark work dirty in memory (db.SetOnFlowDirty): a flow id after a plan,
//     step or state write, an issue id after its status changed. No database, no lock and no
//     broadcast on the hot path, so a slow flow can never delay or fail a committed write.
//   - ONE goroutine under the server lifetime drains the marks sequentially and sweeps every
//     flowSweepEvery (the boot pass is the first sweep) with the lock-free candidate query.
//   - Per flow: one short transaction (db.SettleFlow, 1s lock_timeout). A busy flow is marked
//     again with backoff. The reconciler broadcasts after commit, on its own context.

const (
	flowSettleTimeout    = 5 * time.Second
	flowRetryAfterBusy   = time.Second
	flowSweepPageSize    = 200
	flowSweepMaxPages    = 50
	flowIssueLookupLimit = 5 * time.Second
)

// flowSweepEvery is how often the reconciler re-checks every flow (tests shorten it).
var flowSweepEvery = 30 * time.Second

type flowReconciler struct {
	mu     sync.Mutex
	flows  map[string]bool // dirty flow ids
	issues map[string]bool // issues whose status changed; resolved to their flows when drained
	order  []string        // FIFO of dirty flow ids
	retry  map[string]time.Time
	streak map[string]int
	wake   chan struct{}
	now    func() time.Time
	// lookup resolves an issue mark to its flows (db.FlowIDsForIssue; tests swap it).
	lookup func(ctx context.Context, issueID string) ([]string, error)
	// issueRetry: an issue whose lookup failed waits until then (its mark stays set).
	issueRetry map[string]time.Time
	// settleHook runs before each flow is settled (tests inject failures).
	settleHook func(flowID string)
	// issueStreak counts consecutive failed (or panicked) lookups per pending issue: its retry
	// delay grows 1s, 2s, 4s… up to the sweep period, like a flow's (streak).
	issueStreak map[string]int
}

// retainedIssueState is the per-issue state the reconciler holds: only pending marks and their
// retry times, never anything for an issue already resolved (tests).
func (r *flowReconciler) retainedIssueState() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.issues) + len(r.issueRetry) + len(r.issueStreak)
}

func newFlowReconciler() *flowReconciler {
	return &flowReconciler{flows: map[string]bool{}, issues: map[string]bool{}, retry: map[string]time.Time{},
		streak: map[string]int{}, issueRetry: map[string]time.Time{}, issueStreak: map[string]int{},
		wake: make(chan struct{}, 1), now: time.Now}
}

func (s *Server) flowRec() *flowReconciler {
	s.flowRecOnce.Do(func() { s.flowRecState = newFlowReconciler() })
	return s.flowRecState
}

// markFlowDirty is db.SetOnFlowDirty's hook: in-memory only, never blocks.
func (s *Server) markFlowDirty(flowID, issueID string) {
	r := s.flowRec()
	r.mu.Lock()
	if id := strings.TrimSpace(flowID); id != "" && !r.flows[id] {
		r.flows[id] = true
		r.order = append(r.order, id)
	}
	if id := strings.TrimSpace(issueID); id != "" {
		r.issues[id] = true
	}
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *flowReconciler) isDirty(flowID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flows[flowID] || len(r.issues) > 0
}

// takeIssues pops the issue marks that are due (cleared before they are resolved, so a new mark
// re-queues); an issue whose lookup failed stays marked until its retry time. Fresh issues come
// first, issues that failed before last, so a bad one never delays healthy work.
func (r *flowReconciler) takeIssues() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var fresh, retried []string
	for id := range r.issues {
		if at, ok := r.issueRetry[id]; ok && now.Before(at) {
			continue
		}
		delete(r.issues, id)
		if r.issueStreak[id] > 0 {
			retried = append(retried, id)
		} else {
			fresh = append(fresh, id)
		}
	}
	return append(fresh, retried...)
}

// requeueIssue keeps an issue mark after a failed (or panicked) lookup, with exponential backoff:
// due again after 1s, 2s, 4s… up to the sweep period.
func (r *flowReconciler) requeueIssue(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issues[id] = true
	r.issueStreak[id]++
	delay := flowRetryAfterBusy << min(r.issueStreak[id]-1, 5)
	r.issueRetry[id] = r.now().Add(min(delay, flowSweepEvery))
}

// keepIssue puts back an issue mark untouched (shutdown): no backoff, no streak.
func (r *flowReconciler) keepIssue(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issues[id] = true
}

// takeBatch pops the dirty flows that are due, clearing each before it is processed; flows in
// backoff stay dirty for a later batch.
func (r *flowReconciler) takeBatch() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var fresh, retried, waiting []string
	for _, id := range r.order {
		if !r.flows[id] {
			continue
		}
		if at, ok := r.retry[id]; ok && now.Before(at) {
			waiting = append(waiting, id)
			continue
		}
		delete(r.flows, id)
		if r.streak[id] > 0 {
			retried = append(retried, id) // flows that failed before go last
		} else {
			fresh = append(fresh, id)
		}
	}
	r.order = append(r.order[:0], waiting...)
	return append(fresh, retried...)
}

// remark marks flows dirty again (cancellation mid-batch keeps them).
func (r *flowReconciler) remark(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if !r.flows[id] {
			r.flows[id] = true
			r.order = append(r.order, id)
		}
	}
}

// nextDue reports whether marked work is due now and, if not, when the earliest retry is.
func (r *flowReconciler) nextDue() (due bool, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	for id := range r.issues {
		t, backoff := r.issueRetry[id]
		if !backoff || !now.Before(t) {
			return true, time.Time{}
		}
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	for _, id := range r.order {
		if !r.flows[id] {
			continue
		}
		t, backoff := r.retry[id]
		if !backoff || !now.Before(t) {
			return true, time.Time{}
		}
		if at.IsZero() || t.Before(at) {
			at = t
		}
	}
	return false, at
}

// RunFlowReconciler is the single reconciler loop (start it under watchCtx, scheduler leader or
// not: settling is idempotent and each flow is settled under its row lock).
func (s *Server) RunFlowReconciler(ctx context.Context) {
	if s.db == nil {
		return
	}
	r := s.flowRec()
	nextSweep := r.now() // the boot pass is the first sweep
	for ctx.Err() == nil {
		if !r.now().Before(nextSweep) {
			runGuarded("flows: settle sweep", func() { s.sweepFlows(ctx) })
			nextSweep = r.now().Add(flowSweepEvery)
		}
		// Items recover their own panics (and back off alone); this guard is the last resort so
		// nothing can kill the loop.
		if runGuarded("flows: reconcile", func() { s.drainFlows(ctx) }) {
			time.Sleep(flowRetryAfterBusy) // do not spin if the drain itself keeps panicking
		}
		due, retryAt := r.nextDue()
		if due {
			continue
		}
		wait := time.Until(nextSweep)
		if !retryAt.IsZero() && time.Until(retryAt) < wait {
			wait = time.Until(retryAt)
		}
		timer := time.NewTimer(max(wait, 0))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-r.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// reconcileFlowsOnce runs one sweep and drains every mark (tests, and a manual catch-up).
func (s *Server) reconcileFlowsOnce(ctx context.Context) {
	s.sweepFlows(ctx)
	for i := 0; i < 10; i++ {
		if due, _ := s.flowRec().nextDue(); !due {
			return
		}
		s.drainFlows(ctx)
	}
}

// drainFlows resolves issue marks to their flows, then settles the due flows one at a time.
func (s *Server) drainFlows(ctx context.Context) {
	r := s.flowRec()
	issues := r.takeIssues()
	for i, issueID := range issues {
		if ctx.Err() != nil {
			for _, rest := range issues[i:] { // shutting down: keep every unprocessed mark
				r.keepIssue(rest)
			}
			return
		}
		ids, err := s.lookupIssueFlows(ctx, issueID)
		if err != nil {
			// Keep this mark with a growing retry delay and go on: a failing or panicking lookup
			// never drops the rest of the batch or holds up flows that are already due.
			r.requeueIssue(issueID)
			if ctx.Err() == nil {
				log.Printf("flows: resolve issue %s: %s", issueID, errkind.Of(err))
			}
			continue
		}
		r.mu.Lock()
		delete(r.issueRetry, issueID)
		delete(r.issueStreak, issueID)
		r.mu.Unlock()
		for _, id := range ids {
			s.markFlowDirty(id, "")
		}
	}
	s.drainFlowBatch(ctx)
}

// lookupIssueFlows resolves one issue mark to its flows. A panic is recovered here, per item, and
// returned as an error, so one bad issue only backs itself off (TON-350 review v8).
func (s *Server) lookupIssueFlows(ctx context.Context, issueID string) (ids []string, err error) {
	r := s.flowRec()
	defer func() {
		if p := recover(); p != nil {
			log.Printf("flows: resolve issue %s: recovered panic: %s\n%s", issueID, errkind.Panic(p), debug.Stack())
			ids, err = nil, fmt.Errorf("panic: %v", p)
		}
	}()
	lctx, cancel := context.WithTimeout(ctx, flowIssueLookupLimit)
	defer cancel()
	lookup := r.lookup
	if lookup == nil {
		lookup = s.db.FlowIDsForIssue
	}
	return lookup(lctx, issueID)
}

// drainFlowBatch settles the due flows one at a time, fresh flows first. Each flow is settled
// behind its own recover: a flow that fails or panics backs off alone (1s, 2s, 4s… up to the sweep
// period) and the rest of the batch goes on.
func (s *Server) drainFlowBatch(ctx context.Context) {
	r := s.flowRec()
	if ctx.Err() != nil {
		return // shutting down: every due flow stays marked for the next generation's sweep
	}
	batch := r.takeBatch()
	for i, id := range batch {
		if ctx.Err() != nil {
			r.remark(batch[i:]) // keep every unprocessed mark
			return
		}
		if s.reconcileFlowGuarded(ctx, id) {
			r.backOff(id)
			continue
		}
		r.mu.Lock()
		delete(r.streak, id)
		delete(r.retry, id)
		r.mu.Unlock()
	}
}

// reconcileFlowGuarded is reconcileFlow with a per-flow recover; a panic counts as a retry.
func (s *Server) reconcileFlowGuarded(ctx context.Context, id string) (retry bool) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("flows: settle %s: recovered panic: %s\n%s", id, errkind.Panic(p), debug.Stack())
			retry = true
		}
	}()
	return s.reconcileFlow(ctx, id)
}

// backOff re-marks a flow with a growing retry delay (busy, failed or panicked).
func (r *flowReconciler) backOff(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.streak[id]++
	delay := flowRetryAfterBusy << min(r.streak[id]-1, 5)
	r.retry[id] = r.now().Add(min(delay, flowSweepEvery))
	if !r.flows[id] {
		r.flows[id] = true
		r.order = append(r.order, id)
	}
}

// reconcileFlow settles one flow and broadcasts it after commit; it reports whether to retry.
func (s *Server) reconcileFlow(ctx context.Context, id string) (retry bool) {
	if hook := s.flowRec().settleHook; hook != nil {
		hook(id)
	}
	sctx, cancel := context.WithTimeout(ctx, flowSettleTimeout)
	defer cancel()
	res, err := s.db.SettleFlow(sctx, id)
	if errors.Is(err, db.ErrNotFound) {
		return false
	}
	if err != nil {
		if !errors.Is(err, db.ErrFlowBusy) && ctx.Err() == nil {
			log.Printf("flows: settle %s: %s", id, errkind.Of(err))
		}
		return true
	}
	if res.Changed() {
		s.broadcastSettledFlow(sctx, id)
	}
	return false
}

// sweepFlows pages through flows SettleFlow would change (protections applied in the query, no
// locks) and marks them; the drain settles them.
func (s *Server) sweepFlows(ctx context.Context) {
	after := ""
	for page := 0; page < flowSweepMaxPages && ctx.Err() == nil; page++ {
		pctx, cancel := context.WithTimeout(ctx, flowSettleTimeout)
		ids, next, err := s.db.ListUnsettledFlowIDs(pctx, after, flowSweepPageSize)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("flows: settle sweep: %s", errkind.Of(err))
			}
			return
		}
		for _, id := range ids {
			s.markFlowDirty(id, "")
		}
		if next == "" {
			return
		}
		after = next
	}
}

// broadcastSettledFlow pushes a flow the reconciler settled, on the reconciler's own context.
func (s *Server) broadcastSettledFlow(ctx context.Context, flowID string) {
	if s.realtimeHub == nil {
		return
	}
	if f, err := s.db.GetFlowByID(ctx, flowID); err == nil {
		if ev, ok := s.flowEvent(ctx, "flow.updated", f.WorkspaceID, f.CaptainID, f.ID, &f); ok {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
}

// runGuarded runs fn and recovers a panic, logging it with its stack; it reports whether fn
// panicked. Every flow worker loop runs each pass behind it, so one bad flow cannot kill the loop
// (or, unrecovered in a goroutine, the server).
func runGuarded(name string, fn func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("%s: recovered panic: %s\n%s", name, errkind.Panic(r), debug.Stack())
			panicked = true
		}
	}()
	fn()
	return false
}
