package api

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

/* -------------------------------------------------------------------------- */
/* Spend and live numbers                                                      */
/* -------------------------------------------------------------------------- */

func outcomeUsagePrice(modelKey string, c protocol.UsageCounters) (float64, bool) {
	p := provider.PricingForModelKey(modelKey)
	if p == nil {
		return 0, false
	}
	return harness.PriceUsage(c, p)
}

// outcomeSpend prices the outcome's threads since `from` (subscription and Codex rows without a
// recorded cost are priced at list price): the total, per-thread totals and the timed costs.
// Returns an error if usage cannot be queried so budget gates and the watcher fail closed.
func (s *Server) outcomeSpend(ctx context.Context, o protocol.Outcome, from time.Time) (float64, map[string]float64, []timedCost, error) {
	ids := s.db.OutcomeSpendThreads(ctx, o)
	byThread := map[string]float64{}
	if from.IsZero() {
		return 0, byThread, nil, nil
	}
	rows, err := s.db.OutcomeUsageSince(ctx, o.ID, ids, from)
	if err != nil {
		log.Printf("outcomes: spend of %s: %s", o.Code, errkind.Of(err))
		return 0, byThread, nil, err
	}
	total := 0.0
	costs := make([]timedCost, 0, len(rows))
	for _, r := range rows {
		cost := r.CostUSD
		if cost == 0 && r.ModelKey != "" {
			if priced, ok := outcomeUsagePrice(r.ModelKey, r.Counters); ok {
				cost = priced
			}
		}
		byThread[r.ThreadID] += cost
		total += cost
		costs = append(costs, timedCost{At: r.At, USD: cost})
	}
	return total, byThread, costs, nil
}

// buildOutcomeBudgetHistory converts persisted budget_approved events into effective-from rate
// changes for computeOutcomeBudget. Aligns legacy sub-5s clock skew between Go budget_approved_at
// and Postgres event created_at on the first approval.
func buildOutcomeBudgetHistory(st db.OutcomeState) []outcomeBudgetRateChange {
	if len(st.BudgetHistory) == 0 {
		return nil
	}
	out := make([]outcomeBudgetRateChange, len(st.BudgetHistory))
	for i, ch := range st.BudgetHistory {
		out[i] = outcomeBudgetRateChange{
			EffectiveAt:     ch.EffectiveAt,
			RecurringUSD:    ch.RecurringUSD,
			RecurringPeriod: ch.RecurringPeriod,
		}
	}
	if st.BudgetApprovedAt != nil {
		diff := out[0].EffectiveAt.Sub(*st.BudgetApprovedAt)
		if diff < 0 {
			diff = -diff
		}
		if diff <= 5*time.Second {
			out[0].EffectiveAt = *st.BudgetApprovedAt
		}
	}
	return out
}

// outcomeBudgetNow prices the outcome and returns its budget numbers (per recurring cycle) and
// per-thread spend. Every caller (API, watcher, captain preamble) goes through here. Returns an
// error if spend could not be queried so callers never treat DB errors as $0 spend.
func (s *Server) outcomeBudgetNow(ctx context.Context, st db.OutcomeState, now time.Time) (protocol.OutcomeBudget, map[string]float64, error) {
	o := st.Outcome
	in := outcomeBudgetInput{
		OneTimeUSD: o.Budget.OneTimeUSD, RecurringUSD: o.Budget.RecurringUSD, Period: o.Budget.RecurringPeriod,
		Approved: o.Budget.Approved, Now: now,
	}
	var byThread map[string]float64
	if st.SpendSince != nil {
		var costs []timedCost
		var err error
		in.SpentLifetime, byThread, costs, err = s.outcomeSpend(ctx, o, *st.SpendSince)
		if err != nil {
			return protocol.OutcomeBudget{}, nil, err
		}
		in.TimedCosts = costs
		if st.BudgetApprovedAt != nil && o.Budget.RecurringUSD > 0 {
			in.Anchor = *st.BudgetApprovedAt
			in.History = buildOutcomeBudgetHistory(st)
			if len(in.History) == 0 {
				in.SpentByCycle = bucketSpendByCycle(outcomeCycleBounds(o.Budget.RecurringPeriod, in.Anchor, now), costs)
			}
		}
	}
	b := computeOutcomeBudget(in)
	b.PendingRequest = o.Budget.PendingRequest
	return b, byThread, nil
}

/* -------------------------------------------------------------------------- */
/* Budget                                                                      */
/* -------------------------------------------------------------------------- */

// budgetDecisionWake is what the captain is told about a budget decision (TON-181): the amounts
// when they differ from its ask, and the owner's note, quoted.
func budgetDecisionWake(code string, approve bool, ask protocol.OutcomeBudgetRequest, oneTime, rec float64, note string) string {
	quoted := ""
	if note != "" {
		quoted = " Their note: \"" + note + "\"."
	}
	if !approve {
		return "The owner declined the budget request on " + code + "." + quoted + " Don't start crew work for it; re-plan or ask for less."
	}
	var diff []string
	if oneTime != ask.OneTimeUSD {
		diff = append(diff, fmt.Sprintf("$%.0f of the $%.0f asked", oneTime, ask.OneTimeUSD))
	}
	if ask.RecurringUSD > 0 && rec != ask.RecurringUSD {
		diff = append(diff, fmt.Sprintf("recurring $%.0f of the $%.0f asked", rec, ask.RecurringUSD))
	}
	msg := "The owner approved the budget for " + code
	if len(diff) > 0 {
		msg += " (" + strings.Join(diff, ", ") + ")"
	}
	return msg + "." + quoted + " You may start crew work for it now (`ton threads create --flow <FL> --step <key>` links each crew to the plan)."
}

func (s *Server) handleRequestOutcomeBudget(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.RequestOutcomeBudgetRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if protocol.IsClosedOutcome(o.Status) || o.Status == protocol.OutcomeProposed {
		writeError(w, http.StatusConflict, "outcome_closed", "track "+o.Code+" before asking for a budget")
		return
	}
	period := protocol.NormalizeBudgetPeriod(in.RecurringPeriod)
	if period == "invalid" {
		writeError(w, http.StatusBadRequest, "validation_error", "recurring period is weekly or monthly")
		return
	}
	if math.IsNaN(in.OneTimeUSD) || math.IsInf(in.OneTimeUSD, 0) || math.IsNaN(in.RecurringUSD) || math.IsInf(in.RecurringUSD, 0) ||
		in.OneTimeUSD < 0 || in.RecurringUSD < 0 || in.OneTimeUSD > protocol.MaxOutcomeBudgetUSD || in.RecurringUSD > protocol.MaxOutcomeBudgetUSD ||
		(in.OneTimeUSD == 0 && in.RecurringUSD == 0) {
		writeError(w, http.StatusBadRequest, "validation_error", "ask for a one-time and/or recurring amount between $0 and $1,000,000")
		return
	}
	if in.RecurringUSD > 0 && period == "" {
		period = "monthly"
	}
	ctx := s.issueActorContext(r)
	threadID, turnID := s.outcomeCardPlacement(r, captain)
	payload := map[string]any{"oneTimeUsd": in.OneTimeUSD, "recurringUsd": in.RecurringUSD, "recurringPeriod": period,
		"reason": strings.TrimSpace(in.Reason)}
	if o.Target != nil {
		payload["target"] = *o.Target
	}
	rq, err := s.db.CreateOutcomeRequestWithOptions(ctx, o.ID, "budget", payload, threadID, turnID, &db.OutcomeEventInput{
		Kind: "budget_requested", Summary: strings.TrimSpace(in.Reason),
		Data: map[string]any{"oneTimeUsd": in.OneTimeUSD, "recurringUsd": in.RecurringUSD, "recurringPeriod": period},
	}, db.CreateOutcomeRequestOptions{
		AllowedStatuses: protocol.OpenOutcomeStatuses,
		TransitionFrom:  protocol.OutcomeScoping,
		TransitionTo:    protocol.OutcomeAwaitingApproval,
	})
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	s.emitOutcomeCard(ctx, threadID, o, rq)
	s.respondOutcome(w, r, o.ID, &captain, nil)
}

func (s *Server) handleDecideOutcomeBudget(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok {
		return
	}
	var in protocol.DecideOutcomeBudgetRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Approve && !s.requirePerson(w, r, approveBudget(st.Outcome)) {
		return
	}
	o := st.Outcome
	req := o.Budget.PendingRequest
	if req == nil {
		writeError(w, http.StatusConflict, "no_request", "there is no budget request to decide")
		return
	}
	if reqID := strings.TrimSpace(in.RequestID); reqID != "" && req.ID != reqID {
		writeError(w, http.StatusConflict, "request_stale", "this budget request was already decided or replaced")
		return
	}
	ctx := s.issueActorContext(r)
	note := strings.Join(strings.Fields(in.Note), " ")
	if len(note) > 280 {
		writeError(w, http.StatusBadRequest, "validation_error", "keep the note to one line (280 characters)")
		return
	}
	if !in.Approve {
		u := db.OutcomeUpdate{Events: []db.OutcomeEventInput{{Kind: "budget_rejected", Summary: note}}}
		if o.Status == protocol.OutcomeAwaitingApproval && !o.Budget.Approved {
			// A first budget declined: back to scoping (the captain may re-plan and ask again).
			next := protocol.OutcomeScoping
			u.Status = &next
		}
		var decision map[string]any
		if note != "" {
			decision = map[string]any{"note": note}
		}
		if _, _, err := s.db.DecideOutcomeRequest(ctx, o.ID, req.ID, "budget", false, decision, u, false); err != nil {
			writeOutcomeError(w, err, "request not found")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			s.wakeCaptainForOutcome(r, out, budgetDecisionWake(o.Code, false, *req, 0, 0, note))
		})
		return
	}
	// Never let a stale override silently accept a newly replaced request's recurring schedule.
	if in.OneTimeUSD != nil && in.RecurringUSD == nil && req.RecurringUSD > 0 {
		writeError(w, http.StatusConflict, "request_stale", "the pending budget request includes a recurring amount; reload and confirm")
		return
	}
	if in.RecurringUSD != nil && *in.RecurringUSD > 0 && req.RecurringUSD == 0 && req.RecurringPeriod == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "this budget request has no recurring schedule")
		return
	}
	oneTime, rec := req.OneTimeUSD, req.RecurringUSD
	if in.OneTimeUSD != nil {
		oneTime = *in.OneTimeUSD
	}
	if in.RecurringUSD != nil {
		rec = *in.RecurringUSD
	}
	if math.IsNaN(oneTime) || math.IsInf(oneTime, 0) || math.IsNaN(rec) || math.IsInf(rec, 0) ||
		oneTime < 0 || rec < 0 || oneTime > protocol.MaxOutcomeBudgetUSD || rec > protocol.MaxOutcomeBudgetUSD || (oneTime == 0 && rec == 0) {
		writeError(w, http.StatusBadRequest, "validation_error", "amounts are between $0 and $1,000,000")
		return
	}
	// More budget adds to the one-time amount; the recurring amount is replaced effective-from now.
	newOneTime := o.Budget.OneTimeUSD + oneTime
	period := req.RecurringPeriod
	if rec == 0 {
		rec = o.Budget.RecurringUSD
		period = o.Budget.RecurringPeriod
	} else if period == "" {
		period = firstNonEmpty(o.Budget.RecurringPeriod, "monthly")
	}
	approvedData := map[string]any{"oneTimeUsd": oneTime, "recurringUsd": rec, "recurringPeriod": period}
	if oneTime != req.OneTimeUSD || (req.RecurringUSD > 0 && rec != req.RecurringUSD) {
		approvedData["askedOneTimeUsd"] = req.OneTimeUSD
		approvedData["askedRecurringUsd"] = req.RecurringUSD
	}
	u := db.OutcomeUpdate{
		BudgetOneTime: &newOneTime, BudgetRecurring: &rec, BudgetPeriod: &period, BudgetApproved: true, ClearWarned: true,
		Events: []db.OutcomeEventInput{{Kind: "budget_approved", Summary: note, Data: approvedData}},
	}
	evalTarget := false
	switch o.Status {
	case protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval, protocol.OutcomePausedBudget:
		// A manual pause stays paused: more budget does not overrule the owner's pause.
		next := protocol.OutcomeRunning
		if protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current) {
			next = protocol.OutcomeMetMonitoring
		}
		u.Status = &next
		evalTarget = true
		if o.Status == protocol.OutcomeAwaitingApproval || o.Status == protocol.OutcomeScoping {
			u.Events = append(u.Events, db.OutcomeEventInput{Kind: "approved"})
		} else {
			u.Events = append(u.Events, db.OutcomeEventInput{Kind: "resumed", Summary: "Budget added"})
		}
	}
	decision := map[string]any{"oneTimeUsd": oneTime, "recurringUsd": rec, "recurringPeriod": period}
	if note != "" {
		decision["note"] = note
	}
	_, finalStatus, err := s.db.DecideOutcomeRequest(ctx, o.ID, req.ID, "budget", true, decision, u, evalTarget)
	if err != nil {
		writeOutcomeError(w, err, "request not found")
		return
	}
	if finalStatus == protocol.OutcomeMetMonitoring {
		if after, err := s.db.GetOutcome(r.Context(), o.WorkspaceID, o.ID); err == nil {
			s.offerOutcomeCompletion(r.Context(), r, after.Outcome) // approved (or topped up) already at a one-time target
		}
	}
	wake := ""
	if finalStatus != protocol.OutcomeMetMonitoring || protocol.IsOngoingOutcome(o.Kind) {
		wake = budgetDecisionWake(o.Code, true, *req, oneTime, rec, note)
	}
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.syncOutcomeCheck(r.Context(), r, out, nil)
		if wake != "" {
			s.wakeCaptainForOutcome(r, out, wake)
		}
	})
}
