package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var nonClosedOutcomeStatuses = append([]protocol.OutcomeStatus{protocol.OutcomeProposed}, protocol.OpenOutcomeStatuses...)

func (s *Server) handleOutcomeAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, captain, ok := s.loadOutcome(w, r)
		if !ok {
			return
		}
		var in struct {
			Reason    string `json:"reason"`
			RequestID string `json:"requestId,omitempty"`
		}
		_ = decodeText(r, &in)
		o := st.Outcome
		ctx := s.issueActorContext(r)
		min := outcomeRoleManager
		if _, ok := s.requireOutcomeRole(w, r, captain, min); !ok {
			return
		}
		if action == "resume" && !s.requirePerson(w, r, appAction{"resume an outcome", "Resume it", outcomePage(o)}) {
			return
		}
		var wake string
		switch action {
		case "track":
			if o.Status != protocol.OutcomeProposed {
				writeError(w, http.StatusConflict, "not_proposed", o.Code+" is already "+string(o.Status))
				return
			}
			next := protocol.OutcomeScoping
			u := db.OutcomeUpdate{Status: &next, Approved: true, Events: []db.OutcomeEventInput{{Kind: "tracked"}}}
			if _, err := s.db.DecideOutcomeTransition(ctx, db.DecideOutcomeTransitionInput{
				OutcomeID:             o.ID,
				AllowedStatuses:       []protocol.OutcomeStatus{protocol.OutcomeProposed},
				RequestID:             strings.TrimSpace(in.RequestID),
				RequestKinds:          []string{"track", "approve"},
				CancelKinds:           []string{"track", "approve"},
				RequirePendingRequest: strings.TrimSpace(in.RequestID) != "",
				Accept:                true,
				Update:                u,
			}); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			// The baseline starts the history when the captain hasn't recorded any readings yet
			// (a reading it already took is the history; re-adding the baseline would become the
			// newest value).
			if o.Baseline != nil && len(o.Readings) == 0 {
				_, _ = s.db.RecordOutcomeReading(ctx, o.ID, *o.Baseline, firstNonEmpty(o.Proof, "baseline"), "baseline", time.Now().UTC())
			}
			wake = "The owner clicked Track goal on " + o.Code + " (" + o.Metric + "). Measure and plan now: set the target, the task plan " +
				"(`ton outcomes set-tasks`) and send the goal and budget for approval (`ton outcomes budget " + o.Code + " request <usd>`). " +
				"No crew work until the budget is approved."
		case "dismiss":
			if o.Status == protocol.OutcomeProposed {
				next := protocol.OutcomeDismissed
				u := db.OutcomeUpdate{Status: &next, Events: []db.OutcomeEventInput{{Kind: "dismissed", Summary: in.Reason}}}
				if _, err := s.db.DecideOutcomeTransition(ctx, db.DecideOutcomeTransitionInput{
					OutcomeID:             o.ID,
					AllowedStatuses:       []protocol.OutcomeStatus{protocol.OutcomeProposed},
					RequestID:             strings.TrimSpace(in.RequestID),
					RequestKinds:          []string{"approve", "track"},
					CancelKinds:           []string{"approve", "track", "budget"},
					RequirePendingRequest: strings.TrimSpace(in.RequestID) != "",
					Accept:                false,
					Update:                u,
				}); err != nil {
					writeOutcomeError(w, err, "outcome not found")
					return
				}
				_ = s.db.CancelPendingOutcomeRequests(ctx, o.ID, "dismissed")
				wake = "The owner dismissed the proposed outcome " + o.Code + " (" + o.Metric + "). Don't propose it again unless asked."
			} else if (o.Status == protocol.OutcomeScoping || o.Status == protocol.OutcomeAwaitingApproval) && !o.Budget.Approved && o.PendingApproval != nil {
				// Migrated unapproved outcome with a pending unified approval request: decline back to scoping.
				next := protocol.OutcomeScoping
				u := db.OutcomeUpdate{Status: &next, Events: []db.OutcomeEventInput{{Kind: "budget_rejected", Summary: in.Reason}}}
				if _, err := s.db.DecideOutcomeTransition(ctx, db.DecideOutcomeTransitionInput{
					OutcomeID:               o.ID,
					AllowedStatuses:         []protocol.OutcomeStatus{protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval},
					RequireUnapprovedBudget: true,
					RequestID:               firstNonEmpty(in.RequestID, o.PendingApproval.ID),
					RequestKinds:            []string{"approve", "budget"},
					CancelKinds:             []string{"approve", "budget"},
					RequirePendingRequest:   true,
					Accept:                  false,
					Update:                  u,
				}); err != nil {
					writeOutcomeError(w, err, "outcome not found")
					return
				}
				wake = "The owner declined the approval request on " + o.Code + ". Don't start crew work for it; re-plan or ask for less."
			} else {
				writeError(w, http.StatusConflict, "not_proposed", o.Code+" is already "+string(o.Status))
				return
			}
		case "pause":
			if !protocol.MayStartCrewWork(o.Status) {
				writeError(w, http.StatusConflict, "not_running", o.Code+" is not running")
				return
			}
			// A manual pause has its own status: the budget watcher only resumes budget pauses.
			next := protocol.OutcomePaused
			if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{
				Status:          &next,
				AllowedStatuses: []protocol.OutcomeStatus{protocol.OutcomeRunning, protocol.OutcomeMetMonitoring},
				Events:          []db.OutcomeEventInput{{Kind: "paused", Summary: firstNonEmpty(in.Reason, "Paused by the owner")}},
			}); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			wake = "The owner paused " + o.Code + ". Don't start crew work for it until it is resumed."
		case "resume":
			if !protocol.IsPausedOutcome(o.Status) && o.PendingCompletion == nil {
				writeError(w, http.StatusConflict, "not_paused", o.Code+" is not paused")
				return
			}
			u := db.OutcomeUpdate{Events: []db.OutcomeEventInput{{Kind: "resumed"}}}
			if protocol.IsPausedOutcome(o.Status) {
				next := protocol.OutcomeRunning
				if protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current) {
					next = protocol.OutcomeMetMonitoring
				}
				u.Status = &next
				u.AllowedStatuses = []protocol.OutcomeStatus{protocol.OutcomePaused, protocol.OutcomePausedBudget}
			}
			if o.PendingCompletion != nil && !protocol.IsPausedOutcome(o.Status) {
				// "Keep monitoring" on a completion card (resuming a paused outcome only un-pauses it
				// and leaves its completion card waiting): remembered, so a one-time outcome that meets
				// its target again doesn't get another card (the captain can still propose one).
				if err := s.decidePending(ctx, o.ID, "complete", false, map[string]any{"keep": true}, u); err != nil {
					writeOutcomeError(w, err, "outcome not found")
					return
				}
				wake = "The owner chose to keep monitoring " + o.Code + " instead of completing it."
				break
			}
			if err := s.db.UpdateOutcome(ctx, o.ID, u); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			wake = "The owner resumed " + o.Code + "."
		case "stop":
			if protocol.IsClosedOutcome(o.Status) {
				writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is already "+string(o.Status))
				return
			}
			next := protocol.OutcomeStopped
			if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{
				Status:              &next,
				AllowedStatuses:     nonClosedOutcomeStatuses,
				CancelPendingReason: "stopped",
				Events:              []db.OutcomeEventInput{{Kind: "stopped", Summary: in.Reason}},
			}); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			s.removeOutcomeCheck(ctx, o)
			wake = "The owner stopped " + o.Code + " (" + o.Metric + "). Stop its crew work; the history stays."
		default:
			writeError(w, http.StatusNotFound, "not_found", "unknown action")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			if action == "track" || action == "resume" {
				s.syncOutcomeCheck(r.Context(), r, out, nil)
			}
			if action == "resume" && out.Status == protocol.OutcomeMetMonitoring {
				s.offerOutcomeCompletion(r.Context(), r, out) // a one-time goal resumed at its target
			}
			if action == "pause" && out.CheckAutomationID != "" && s.outcomeScheduler != nil && decidesInApp(r) {
				_ = s.outcomeScheduler.SetEnabled(r.Context(), out.CheckAutomationID, true) // checks continue while paused
			}
			s.wakeCaptainForOutcome(r, out, wake)
		})
	}
}

// decidePending decides the pending request of kind (if any) and applies u; without one it just
// applies u.
func (s *Server) decidePending(ctx context.Context, outcomeID, kind string, accept bool, decision map[string]any, u db.OutcomeUpdate) error {
	return s.decideFirstPending(ctx, outcomeID, []string{kind}, accept, decision, u)
}

// decideFirstPending decides the first pending request matching one of kinds (in priority order)
// and applies u; without one it applies u directly.
func (s *Server) decideFirstPending(ctx context.Context, outcomeID string, kinds []string, accept bool, decision map[string]any, u db.OutcomeUpdate) error {
	reqs, err := s.db.ListOutcomeRequests(ctx, outcomeID)
	if err != nil {
		return err
	}
	for _, kind := range kinds {
		for _, rq := range reqs {
			if rq.Kind == kind && rq.State == "pending" {
				_, _, err := s.db.DecideOutcomeRequest(ctx, outcomeID, rq.ID, rq.Kind, accept, decision, u, false)
				return err
			}
		}
	}
	return s.db.UpdateOutcome(ctx, outcomeID, u)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// handleCompleteOutcome: people complete (closing it with the report); the captain proposes
// completing (a card the owner confirms).
func (s *Server) handleCompleteOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	role, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain)
	if !ok {
		return
	}
	var in protocol.CompleteOutcomeRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if protocol.IsClosedOutcome(o.Status) || o.Status == protocol.OutcomeProposed {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is "+string(o.Status))
		return
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "an acceptance report needs a summary")
		return
	}
	ctx := s.issueActorContext(r)
	evidence := make([]any, 0, len(in.Evidence))
	for _, e := range in.Evidence {
		if e = strings.TrimSpace(e); e != "" {
			evidence = append(evidence, e)
		}
	}
	if role != outcomeRoleManager {
		threadID, turnID := s.outcomeCardPlacement(r, captain)
		payload := map[string]any{"summary": summary, "evidence": evidence}
		ev := &db.OutcomeEventInput{Kind: "complete_requested", Summary: summary}
		// The report fills the completion card the server posted at the target (TON-179) rather
		// than replacing it; that card is emitted again only when it never reached a transcript.
		if auto := s.pendingAutoCompletion(ctx, o.ID); auto != nil {
			payload["auto"] = true
			placeThread, placeTurn := "", ""
			if auto.TurnID == "" {
				placeThread, placeTurn = threadID, turnID
			}
			rq, err := s.db.FillOutcomeRequest(ctx, auto.ID, payload, placeThread, placeTurn, ev)
			if err == nil {
				if auto.TurnID == "" {
					s.emitOutcomeCard(ctx, threadID, o, rq)
				}
				s.respondOutcome(w, r, o.ID, &captain, nil)
				return
			}
			if !errors.Is(err, db.ErrNotFound) {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			// Decided meanwhile: fall through to a fresh card.
		}
		rq, err := s.db.CreateOutcomeRequestWithOptions(ctx, o.ID, "complete", payload, threadID, turnID, ev, db.CreateOutcomeRequestOptions{
			AllowedStatuses: protocol.OpenOutcomeStatuses,
		})
		if err != nil {
			writeOutcomeError(w, err, "outcome not found")
			return
		}
		s.emitOutcomeCard(ctx, threadID, o, rq)
		s.respondOutcome(w, r, o.ID, &captain, nil)
		return
	}
	report := &protocol.OutcomeReport{Summary: summary, At: formatOutcomeTS(time.Now())}
	for _, e := range evidence {
		report.Evidence = append(report.Evidence, e.(string))
	}
	next := protocol.OutcomeCompleted
	u := db.OutcomeUpdate{
		Status:              &next,
		AllowedStatuses:     protocol.OpenOutcomeStatuses,
		CancelPendingReason: "completed",
		Report:              report,
		Events:              []db.OutcomeEventInput{{Kind: "completed", Summary: summary}},
	}
	if err := s.decidePending(ctx, o.ID, "complete", true, nil, u); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	s.removeOutcomeCheck(ctx, o)
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.wakeCaptainForOutcome(r, out, "The owner completed "+o.Code+" ("+o.Metric+"). Wrap up its crew work.")
	})
}
