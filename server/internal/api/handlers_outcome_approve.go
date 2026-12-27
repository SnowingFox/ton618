package api

import (
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// handleApproveOutcome is POST /api/outcomes/{id}/approve (TON-226): the owner approves the goal
// and its budget in one decision (picking one of the 3 AI-proposed tiers or a custom limit, and
// optionally adjusting the machine). Works for newly proposed outcomes as well as legacy unapproved
// outcomes whose pending track/budget request was migrated to `approve`.
func (s *Server) handleApproveOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok || !s.requirePerson(w, r, approveBudget(st.Outcome)) {
		return
	}
	var in protocol.ApproveOutcomeRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	o := st.Outcome
	canApprove := o.Status == protocol.OutcomeProposed ||
		((o.Status == protocol.OutcomeScoping || o.Status == protocol.OutcomeAwaitingApproval) && !o.Budget.Approved)
	if !canApprove {
		writeError(w, http.StatusConflict, "not_proposed", o.Code+" is already "+string(o.Status))
		return
	}
	note := strings.Join(strings.Fields(in.Note), " ")
	if len(note) > 280 {
		writeError(w, http.StatusBadRequest, "validation_error", "keep the note to one line (280 characters)")
		return
	}

	// Resolve the pending initial request to decide (pinned to in.RequestID when provided).
	var ap *protocol.OutcomeApprovalRequest
	var br *protocol.OutcomeBudgetRequest
	targetReqID := ""
	if reqID := strings.TrimSpace(in.RequestID); reqID != "" {
		switch {
		case o.PendingApproval != nil && o.PendingApproval.ID == reqID:
			ap = o.PendingApproval
			targetReqID = reqID
		case o.Budget.PendingRequest != nil && o.Budget.PendingRequest.ID == reqID:
			br = o.Budget.PendingRequest
			targetReqID = reqID
		default:
			if rq, err := s.db.GetOutcomeRequest(r.Context(), reqID); err == nil &&
				rq.OutcomeID == o.ID && rq.State == "pending" && rq.Kind == "track" {
				targetReqID = rq.ID
			} else {
				writeError(w, http.StatusConflict, "request_stale", "this approval request was already decided or replaced")
				return
			}
		}
	} else {
		switch {
		case o.PendingApproval != nil:
			ap = o.PendingApproval
			targetReqID = ap.ID
		case o.Budget.PendingRequest != nil:
			br = o.Budget.PendingRequest
			targetReqID = br.ID
		default:
			if reqs, err := s.db.ListOutcomeRequests(r.Context(), o.ID); err == nil {
				for _, rq := range reqs {
					if rq.State == "pending" && rq.Kind == "track" {
						targetReqID = rq.ID
						break
					}
				}
			}
			if targetReqID == "" {
				writeError(w, http.StatusConflict, "no_request", "there is no pending approval request to approve")
				return
			}
		}
	}

	inPeriod := ""
	if strings.TrimSpace(in.RecurringPeriod) != "" {
		inPeriod = protocol.NormalizeBudgetPeriod(in.RecurringPeriod)
		if inPeriod == "invalid" {
			writeError(w, http.StatusBadRequest, "validation_error", "recurring period is weekly or monthly")
			return
		}
	}

	// Pick the approved budget strictly against the current pending request so a stale approval
	// can never silently accept a newly replaced request's different tier or recurring schedule.
	var oneTime, rec float64
	var period string
	var chosenTierIdx *int
	switch {
	case ap != nil && len(ap.Tiers) > 0:
		if in.TierIndex != nil {
			idx := *in.TierIndex
			if idx < 0 || idx >= len(ap.Tiers) {
				writeError(w, http.StatusBadRequest, "validation_error", "tierIndex out of range")
				return
			}
			t := ap.Tiers[idx]
			if in.OneTimeUSD != nil && *in.OneTimeUSD != t.OneTimeUSD {
				writeError(w, http.StatusConflict, "request_stale", "that budget tier changed; reload and try again")
				return
			}
			if in.RecurringUSD != nil && *in.RecurringUSD != t.RecurringUSD {
				writeError(w, http.StatusConflict, "request_stale", "that budget tier's recurring amount changed; reload and try again")
				return
			}
			if inPeriod != "" && t.RecurringPeriod != "" && inPeriod != t.RecurringPeriod {
				writeError(w, http.StatusConflict, "request_stale", "that budget tier's recurring schedule changed; reload and try again")
				return
			}
			if in.OneTimeUSD != nil && t.RecurringUSD > 0 && in.RecurringUSD == nil {
				writeError(w, http.StatusConflict, "request_stale", "that budget tier includes a recurring charge; reload and confirm")
				return
			}
			oneTime, rec, period = t.OneTimeUSD, t.RecurringUSD, t.RecurringPeriod
			chosenTierIdx = &idx
		} else if in.OneTimeUSD != nil || in.RecurringUSD != nil {
			if in.OneTimeUSD != nil {
				oneTime = *in.OneTimeUSD
			}
			if in.RecurringUSD != nil {
				rec = *in.RecurringUSD
			}
			if rec > 0 {
				period = firstNonEmpty(inPeriod, ap.RecurringPeriod, "monthly")
			}
		} else {
			t, idx := protocol.SuggestedOutcomeTier(ap.Tiers)
			oneTime, rec, period = t.OneTimeUSD, t.RecurringUSD, t.RecurringPeriod
			chosenTierIdx = &idx
		}
	case br != nil:
		if in.TierIndex != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "this request has no budget tiers")
			return
		}
		if in.OneTimeUSD != nil || in.RecurringUSD != nil {
			if in.OneTimeUSD != nil && in.RecurringUSD == nil && br.RecurringUSD > 0 {
				writeError(w, http.StatusConflict, "request_stale", "the pending budget request includes a recurring charge; reload and confirm")
				return
			}
			if in.OneTimeUSD != nil {
				oneTime = *in.OneTimeUSD
			}
			if in.RecurringUSD != nil {
				rec = *in.RecurringUSD
			}
			if rec > 0 {
				period = firstNonEmpty(inPeriod, br.RecurringPeriod, "monthly")
			}
		} else {
			oneTime, rec, period = br.OneTimeUSD, br.RecurringUSD, br.RecurringPeriod
		}
	default:
		if in.OneTimeUSD != nil {
			oneTime = *in.OneTimeUSD
		}
		if in.RecurringUSD != nil {
			rec = *in.RecurringUSD
		}
		if rec > 0 {
			period = firstNonEmpty(inPeriod, "monthly")
		}
	}
	if rec > 0 && period == "" {
		period = "monthly"
	}
	if math.IsNaN(oneTime) || math.IsInf(oneTime, 0) || math.IsNaN(rec) || math.IsInf(rec, 0) ||
		oneTime < 0 || rec < 0 || oneTime > protocol.MaxOutcomeBudgetUSD || rec > protocol.MaxOutcomeBudgetUSD || (oneTime == 0 && rec == 0) {
		writeError(w, http.StatusBadRequest, "validation_error", "approve a budget greater than $0 and at most $1,000,000")
		return
	}

	proposedMachine := o.Machine
	if proposedMachine == "" && ap != nil {
		proposedMachine = ap.Machine
	}
	machine := firstNonEmpty(in.Machine, proposedMachine)
	machineLabel := strings.TrimSpace(in.MachineLabel)
	if strings.TrimSpace(in.Machine) != "" && machineLabel == "" {
		machineLabel = protocol.FormatOutcomeMachineLabel(machine)
	}
	if machineLabel == "" {
		var apLabel string
		if ap != nil {
			apLabel = ap.MachineLabel
		}
		machineLabel = firstNonEmpty(o.MachineLabel, apLabel, protocol.FormatOutcomeMachineLabel(machine))
	}
	var apModels string
	if ap != nil {
		apModels = ap.Models
	}
	models := firstNonEmpty(in.Models, o.Models, apModels)

	newOneTime := o.Budget.OneTimeUSD + oneTime
	approvedData := map[string]any{
		"oneTimeUsd":      oneTime,
		"recurringUsd":    rec,
		"recurringPeriod": period,
	}
	if machine != "" {
		approvedData["machine"] = machine
		approvedData["machineLabel"] = machineLabel
	}
	u := db.OutcomeUpdate{
		Approved:        o.ApprovedAt == "",
		BudgetOneTime:   &newOneTime,
		BudgetRecurring: &rec,
		BudgetPeriod:    &period,
		BudgetApproved:  true,
		ClearWarned:     true,
		Events: []db.OutcomeEventInput{
			{Kind: "approved", Summary: note, Data: approvedData},
			{Kind: "budget_approved", Summary: note, Data: approvedData},
		},
	}
	if machine != "" {
		u.Machine = &machine
		u.MachineLabel = &machineLabel
	}
	if models != "" {
		u.Models = &models
	}
	decision := map[string]any{
		"oneTimeUsd":      oneTime,
		"recurringUsd":    rec,
		"recurringPeriod": period,
	}
	if chosenTierIdx != nil {
		decision["tierIndex"] = *chosenTierIdx
	}
	if machine != "" {
		decision["machine"] = machine
		decision["machineLabel"] = machineLabel
	}
	if models != "" {
		decision["models"] = models
	}
	if note != "" {
		decision["note"] = note
	}

	ctx := s.issueActorContext(r)
	res, err := s.db.DecideOutcomeTransition(ctx, db.DecideOutcomeTransitionInput{
		OutcomeID:               o.ID,
		AllowedStatuses:         []protocol.OutcomeStatus{protocol.OutcomeProposed, protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval},
		RequireUnapprovedBudget: true,
		RequestID:               targetReqID,
		RequestKinds:            []string{"approve", "track", "budget"},
		CancelKinds:             []string{"approve", "track", "budget"},
		RequirePendingRequest:   true,
		Accept:                  true,
		Decision:                decision,
		Update:                  u,
		EvalBaselineAndTarget:   true,
	})
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}

	if res.Status == protocol.OutcomeMetMonitoring {
		if after, err := s.db.GetOutcome(r.Context(), o.WorkspaceID, o.ID); err == nil {
			s.offerOutcomeCompletion(r.Context(), r, after.Outcome)
		}
	}

	wake := ""
	if res.Status == protocol.OutcomeRunning {
		wake = approveGoalWake(o.Code, o.Metric, oneTime, rec, period, machineLabel, proposedMachine, machine, o.Proof, note)
	} else if res.Status == protocol.OutcomeMetMonitoring && protocol.IsOngoingOutcome(o.Kind) {
		wake = "The owner approved " + o.Code + " (" + o.Metric + "), which already meets its target. Keep monitoring it on schedule and act only if it drifts."
	}
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.syncOutcomeCheck(r.Context(), r, out, nil)
		if wake != "" {
			s.wakeCaptainForOutcome(r, out, wake)
		}
	})
}

func approveGoalWake(code, metric string, oneTime, rec float64, period, machineLabel, proposedMachine, chosenMachine, proof, note string) string {
	budget := fmt.Sprintf("$%.0f", oneTime)
	if rec > 0 {
		unit := "mo"
		if period == "weekly" {
			unit = "wk"
		}
		if oneTime > 0 {
			budget += fmt.Sprintf(" + $%.0f/%s", rec, unit)
		} else {
			budget = fmt.Sprintf("$%.0f/%s", rec, unit)
		}
	}
	var sb strings.Builder
	sb.WriteString("The owner approved " + code + " (" + metric + ") with a " + budget + " budget.")
	if machineLabel != "" {
		sb.WriteString(" Machines: " + machineLabel)
		if proposedMachine != "" && chosenMachine != "" && !strings.EqualFold(proposedMachine, chosenMachine) {
			sb.WriteString(" (changed by the owner)")
		}
		sb.WriteString(".")
	}
	if strings.TrimSpace(proof) != "" {
		sb.WriteString(" Agreed measuring method: " + strings.TrimSpace(proof) + ".")
	}
	if note != "" {
		sb.WriteString(" Their note: \"" + note + "\".")
	}
	sb.WriteString(" Start working toward the target now: set the task plan (`ton outcomes set-tasks`) if not set yet and start crew (`ton threads create --crew --flow <FL> --step <key>`).")
	return sb.String()
}
