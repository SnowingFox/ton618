package turn

import (
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Step outcomes the checkout reporter publishes besides progress (TON-346): one step failing
// (the block names it instead of a clone) and a step withdrawn because it did nothing.

// failStep is fail for a failure of one step: steps still running before it complete, the step
// (added when it never started, or a pending preview) becomes the failed row.
func (r *checkoutReporter) failStep(id, label, detail, message, fix string) {
	if r == nil {
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, now time.Time) {
		r.completeRunningLocked(st, id, now)
		idx := -1
		for i := range st.Steps {
			if st.Steps[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			st.Steps = append(st.Steps, protocol.CheckoutStep{ID: id})
			idx = len(st.Steps) - 1
		}
		s := &st.Steps[idx]
		if s.Status != protocol.CheckoutStepRunning {
			s.Status, s.StartedAt = protocol.CheckoutStepRunning, now.Format(time.RFC3339Nano)
			r.stepStarted[id] = now
		}
		if label != "" {
			s.Label = label
		}
		if detail != "" {
			s.Detail = detail
		}
		st.Phase, st.Step, st.Percent = protocol.CheckoutPhaseError, "", nil
		st.Error, st.Fix = message, fix
		r.finishStepsLocked(st, protocol.CheckoutStepError, now)
	})
}

// withdrawStep removes a step that turned out to do nothing. When it was the only one, the
// setup said nothing worth keeping: the status is cleared as if nothing was reported.
func (r *checkoutReporter) withdrawStep(id string) {
	if r == nil || !r.reported() {
		return
	}
	r.mu.Lock()
	only := len(r.cur.Steps) == 1 && r.cur.Steps[0].ID == id
	r.mu.Unlock()
	if only {
		r.cancelled()
		return
	}
	r.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
		kept := make([]protocol.CheckoutStep, 0, len(st.Steps))
		for _, s := range st.Steps {
			if s.ID != id {
				kept = append(kept, s)
			}
		}
		st.Steps = kept
		delete(r.stepStarted, id)
	})
}

// completeRunningLocked completes every running step other than exceptID.
func (r *checkoutReporter) completeRunningLocked(st *protocol.ThreadCheckoutStatus, exceptID string, now time.Time) {
	nowStr := now.Format(time.RFC3339Nano)
	for i := range st.Steps {
		s := &st.Steps[i]
		if s.Status != protocol.CheckoutStepRunning || s.ID == exceptID {
			continue
		}
		s.Status, s.Percent, s.CompletedAt = protocol.CheckoutStepCompleted, nil, nowStr
		if s.ID == "clone" {
			s.Detail = ""
		}
		if started, ok := r.stepStarted[s.ID]; ok {
			s.DurationMS = now.Sub(started).Milliseconds()
		}
	}
}
