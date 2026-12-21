package api

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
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
}

// retainedIssueState is the per-issue state the reconciler holds: only pending marks and their
// retry times, never anything for an issue already resolved (tests).
func (r *flowReconciler) retainedIssueState() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.issues) + len(r.issueRetry)
}

func newFlowReconciler() *flowReconciler {
	return &flowReconciler{flows: map[string]bool{}, issues: map[string]bool{}, retry: map[string]time.Time{},
		streak: map[string]int{}, issueRetry: map[string]time.Time{},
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
// re-queues); an issue whose lookup failed stays marked until its retry time.
func (r *flowReconciler) takeIssues() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := make([]string, 0, len(r.issues))
	for id := range r.issues {
		if at, ok := r.issueRetry[id]; ok && now.Before(at) {
			continue
		}
		out = append(out, id)
		delete(r.issues, id)
	}
	return out
}

// requeueIssue keeps an issue mark after a failed lookup, due again after flowRetryAfterBusy.
func (r *flowReconciler) requeueIssue(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issues[id] = true
	r.issueRetry[id] = r.now().Add(flowRetryAfterBusy)
}

// takeBatch pops the dirty flows that are due, clearing each before it is processed; flows in
// backoff stay dirty for a later batch.
func (r *flowReconciler) takeBatch() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	var due, waiting []string
	for _, id := range r.order {
		if !r.flows[id] {
			continue
		}
		if at, ok := r.retry[id]; ok && now.Before(at) {
			waiting = append(waiting, id)
			continue
		}
		delete(r.flows, id)
		due = append(due, id)
	}
	r.order = append(r.order[:0], waiting...)
	return due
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
		// One bad flow never kills the loop: a panic is recovered and logged, and the loop goes on.
		if runGuarded("flows: reconcile", func() { s.drainFlows(ctx) }) {
			time.Sleep(flowRetryAfterBusy) // do not spin on a flow that keeps panicking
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
	done := 0 // issues fully handled; on a panic the rest of the batch is put back
	defer func() {
		if p := recover(); p != nil {
			if done < len(issues) {
				r.requeueIssue(issues[done]) // the one that panicked backs off
				for _, rest := range issues[done+1:] {
					r.restoreIssue(rest)
				}
			}
			panic(p) // runGuarded logs it; the loop goes on
		}
	}()
	for i, issueID := range issues {
		if ctx.Err() != nil {
			for _, rest := range issues[i:] { // shutting down: keep every unprocessed mark
				r.requeueIssue(rest)
			}
			return
		}
		lctx, cancel := context.WithTimeout(ctx, flowIssueLookupLimit)
		lookup := r.lookup
		if lookup == nil {
			lookup = s.db.FlowIDsForIssue
		}
		ids, err := lookup(lctx, issueID)
		cancel()
		if err != nil {
			// Keep this mark with a retry delay and go on: one slow lookup never drops the rest
			// of the batch or holds up flows that are already due.
			r.requeueIssue(issueID)
			if ctx.Err() == nil {
				log.Printf("flows: resolve issue %s: %v", issueID, err)
			}
			done++
			continue
		}
		r.mu.Lock()
		delete(r.issueRetry, issueID)
		r.mu.Unlock()
		for _, id := range ids {
			s.markFlowDirty(id, "")
		}
		done++
	}
	s.drainFlowBatch(ctx)
}

// drainFlowBatch settles the due flows one at a time. A panic on one flow backs that flow off and
// re-marks every flow of the batch not yet settled, before the panic reaches runGuarded.
func (s *Server) drainFlowBatch(ctx context.Context) {
	r := s.flowRec()
	if ctx.Err() != nil {
		return // shutting down: every due flow stays marked for the next generation's sweep
	}
	batch := r.takeBatch()
	current := -1
	defer func() {
		if p := recover(); p != nil {
			if current >= 0 {
				r.backOff(batch[current])
				r.remark(batch[current+1:])
			}
			panic(p)
		}
	}()
	for i, id := range batch {
		if ctx.Err() != nil {
			r.remark(batch[i:]) // keep every unprocessed mark
			return
		}
		current = i
		retry := s.reconcileFlow(ctx, id)
		r.mu.Lock()
		if !retry {
			delete(r.streak, id)
			delete(r.retry, id)
			r.mu.Unlock()
		} else {
			r.mu.Unlock()
			r.backOff(id)
		}
	}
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

// restoreIssue puts back an issue mark that was taken but never attempted (no retry delay).
func (r *flowReconciler) restoreIssue(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.issues[id] = true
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
			log.Printf("flows: settle %s: %v", id, err)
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
				log.Printf("flows: settle sweep: %v", err)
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
			log.Printf("%s: recovered panic: %v\n%s", name, r, debug.Stack())
			panicked = true
		}
	}()
	fn()
	return false
}
