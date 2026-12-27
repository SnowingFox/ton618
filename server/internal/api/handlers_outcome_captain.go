package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// OutcomeScheduler runs an outcome's scheduled checks (TON-168's automations.Service). Nil until
// that lands: cadence is stored and the captain checks when it is woken.
type OutcomeScheduler interface {
	EnsureOutcomeCheck(ctx context.Context, in OutcomeCheckSpec) (automationID string, err error)
	RemoveOutcomeCheck(ctx context.Context, automationID string) error
	SetEnabled(ctx context.Context, automationID string, on bool) error
}

// OutcomeCheckSpec is one outcome's scheduled check (a captain-targeted automation).
type OutcomeCheckSpec struct {
	WorkspaceID string
	CaptainID   string
	OutcomeID   string
	Metric      string
	Cron        string
	TZ          string
	Prompt      string
	RunAsUserID string
	// See automations.OutcomeCheck.
	TimesOnly, Missing bool
	Reword             func(metric, text string) (newMetric, newText string, ok bool)
}

// SetOutcomeScheduler wires the scheduled-check runner.
func (s *Server) SetOutcomeScheduler(sch OutcomeScheduler) { s.outcomeScheduler = sch }

/* -------------------------------------------------------------------------- */
/* Crew gate, auto-link, wakes, checks                                         */
/* -------------------------------------------------------------------------- */

const (
	errCodeOutcomeBudgetNeeded      = "outcome_budget_needed"
	errCodeOutcomeBudgetCheckFailed = "outcome_budget_check_failed"
)

// outcomeGateMessage evaluates whether crew work for st is blocked — checking both lifecycle
// status and LIVE spend via outcomeBudgetNow so overspending outcomes stop immediately without
// waiting for the 60s watcher tick (TON-288). Returns ("", err) on spend-lookup failures so
// callers fail closed instead of treating DB errors as $0 spend.
func (s *Server) outcomeGateMessage(ctx context.Context, st db.OutcomeState) (string, error) {
	switch st.Outcome.Status {
	case protocol.OutcomeProposed, protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval:
		return st.Outcome.Code + " has no approved budget yet: research, measure and propose only; wait for the owner to approve the goal and budget", nil
	case protocol.OutcomePausedBudget:
		return st.Outcome.Code + " is paused (budget used up): ask for more with `ton outcomes budget " + st.Outcome.Code + " request <usd>` and wait for the owner", nil
	case protocol.OutcomePaused:
		return st.Outcome.Code + " is paused by the owner: no crew work for it until they resume it", nil
	}
	if protocol.MayStartCrewWork(st.Outcome.Status) {
		b, _, err := s.outcomeBudgetNow(ctx, st, time.Now())
		if err != nil {
			return "", err
		}
		if !b.Approved {
			return st.Outcome.Code + " has no approved budget yet: research, measure and propose only; wait for the owner to approve the goal and budget", nil
		}
		if outcomeShouldPause(st.Outcome.Status, b) {
			return st.Outcome.Code + " is paused (budget used up): ask for more with `ton outcomes budget " + st.Outcome.Code + " request <usd>` and wait for the owner", nil
		}
	}
	return "", nil
}

// outcomeCrewGate refuses crew work for an outcome that may not spend: checks explicit --outcome
// references (including proposed outcomes), --flow plan references, and issues linked to any
// non-closed outcome's plan flow, using live spend checks (TON-288). Any non-ErrNotFound DB lookup
// error is returned so callers fail closed (503) rather than bypassing the budget gate.
func (s *Server) outcomeCrewGate(ctx context.Context, captainID, flowRef, outcomeRef, issueID string) (string, error) {
	if s.db == nil || captainID == "" {
		return "", nil
	}
	flowRef = strings.TrimSpace(flowRef)
	outcomeRef = strings.TrimSpace(outcomeRef)
	issueID = strings.TrimSpace(issueID)
	if flowRef == "" && outcomeRef == "" && issueID == "" {
		return "", nil
	}
	checked := map[string]bool{}
	checkList := func(list []db.OutcomeState) (string, error) {
		for _, st := range list {
			if checked[st.Outcome.ID] {
				continue
			}
			checked[st.Outcome.ID] = true
			msg, err := s.outcomeGateMessage(ctx, st)
			if err != nil || msg != "" {
				return msg, err
			}
		}
		return "", nil
	}
	if outcomeRef != "" {
		ref := outcomeRef
		if isDigits(ref) {
			ref = "OC-" + ref
		}
		st, err := s.db.GetNonClosedOutcomeForCaptainByRef(ctx, captainID, ref)
		if err != nil {
			if !errors.Is(err, db.ErrNotFound) {
				return "", err
			}
		} else if msg, gErr := checkList([]db.OutcomeState{st}); gErr != nil || msg != "" {
			return msg, gErr
		}
	}
	if flowRef != "" {
		capTh, tErr := s.db.GetThread(ctx, captainID)
		if tErr != nil {
			if !errors.Is(tErr, db.ErrNotFound) {
				return "", tErr
			}
		} else {
			f, fErr := s.db.GetFlow(ctx, capTh.WorkspaceID, flowRef)
			if fErr != nil {
				if !errors.Is(fErr, db.ErrNotFound) {
					return "", fErr
				}
			} else {
				list, oErr := s.db.ListNonClosedOutcomesForCaptainByFlow(ctx, captainID, f.ID)
				if oErr != nil {
					return "", oErr
				}
				if msg, gErr := checkList(list); gErr != nil || msg != "" {
					return msg, gErr
				}
			}
		}
	}
	if issueID != "" {
		list, iErr := s.db.ListNonClosedOutcomesForCaptainByIssue(ctx, captainID, issueID)
		if iErr != nil {
			return "", iErr
		}
		if msg, gErr := checkList(list); gErr != nil || msg != "" {
			return msg, gErr
		}
	}
	return "", nil
}

// isAgentRequest reports whether r comes from an agent: any turn token, or whoever calls with a person's sign-in or the local
// secret and names its thread. What only a person decides asks requirePerson.
func (s *Server) isAgentRequest(r *http.Request) bool {
	return auth.FromContext(r.Context()).Kind == auth.PrincipalTurn || namesItsThread(r)
}

// outcomeThreadGate checks whether sending to an existing non-captain thread linked to one or more
// non-closed outcomes is blocked by any of those outcomes' status or live budget (TON-288).
// Returns ("", err) on DB errors so callers fail closed instead of bypassing the gate.
func (s *Server) outcomeThreadGate(ctx context.Context, th protocol.Thread) (string, error) {
	if s.db == nil || th.ID == "" || th.IsCaptain {
		return "", nil
	}
	oids, err := s.db.OutcomesForThread(ctx, th.ID)
	if err != nil {
		return "", err
	}
	if len(oids) == 0 {
		return "", nil
	}
	list, err := s.db.GetOutcomesForSpendCheck(ctx, oids)
	if err != nil {
		return "", err
	}
	for _, st := range list {
		msg, err := s.outcomeGateMessage(ctx, st)
		if err != nil || msg != "" {
			return msg, err
		}
	}
	return "", nil
}

// enforceOutcomeGate writes the fail-closed HTTP response for an outcome gate evaluation:
// 503 Service Unavailable on lookup/spend DB errors, 409 Conflict when the budget gate refuses.
func (s *Server) enforceOutcomeGate(w http.ResponseWriter, msg string, err error) bool {
	if err != nil {
		log.Printf("outcomes: budget gate check failed: %s", errkind.Of(err))
		writeError(w, http.StatusServiceUnavailable, errCodeOutcomeBudgetCheckFailed,
			"could not verify outcome budget right now; retry shortly")
		return false
	}
	if msg != "" {
		writeError(w, http.StatusConflict, errCodeOutcomeBudgetNeeded, msg)
		return false
	}
	return true
}

// enforceOutcomeThreadGate refuses agent-initiated turns, messages, or steers to a non-captain
// thread linked to an outcome whose budget is unapproved, paused, live-exhausted, or unverifiable.
func (s *Server) enforceOutcomeThreadGate(w http.ResponseWriter, r *http.Request, th protocol.Thread) bool {
	if th.IsCaptain || !s.isAgentRequest(r) {
		return true
	}
	msg, err := s.outcomeThreadGate(r.Context(), th)
	return s.enforceOutcomeGate(w, msg, err)
}

// linkCrewToOutcome records a crew thread that works for one of its captain's open outcomes
// (TON-185, TON-336): one started on an outcome's plan flow (it also links through the flow step),
// or one named explicitly with --outcome. Any other crew of the captain is not linked and never
// counts toward any outcome's budget.
func (s *Server) linkCrewToOutcome(ctx context.Context, created protocol.Thread, flowRef, outcomeRef string) {
	if s.db == nil || created.CaptainID == "" || created.IsCaptain {
		return
	}
	flowRef, outcomeRef = strings.TrimSpace(flowRef), strings.TrimSpace(outcomeRef)
	if flowRef == "" && outcomeRef == "" {
		return
	}
	list, err := s.db.ListOpenOutcomesForCaptainSpendCheck(ctx, created.CaptainID)
	if err != nil || len(list) == 0 {
		return
	}
	resolvedFlowID := ""
	if flowRef != "" {
		if f, err := s.db.GetFlow(ctx, list[0].Outcome.WorkspaceID, flowRef); err == nil {
			resolvedFlowID = f.ID
		}
	}
	for _, st := range list {
		if !protocol.MayStartCrewWork(st.Outcome.Status) {
			continue
		}
		belongs := false
		if outcomeRef != "" {
			o := st.Outcome
			belongs = strings.EqualFold(outcomeRef, o.Code) || outcomeRef == o.ID ||
				(isDigits(outcomeRef) && strings.EqualFold("OC-"+outcomeRef, o.Code))
		}
		if !belongs && resolvedFlowID != "" && st.FlowID == resolvedFlowID {
			belongs = true
		}
		if !belongs {
			continue
		}
		if err := s.db.LinkOutcome(ctx, st.Outcome.ID, created.ID, "", "started", false); err != nil {
			log.Printf("outcomes: link crew %s to %s: %s", created.ID, st.Outcome.Code, errkind.Of(err))
			continue
		}
		_ = s.db.AddOutcomeEvent(ctx, st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{
			Kind: "crew_started", Summary: firstNonEmpty(created.Title, created.Code),
			Data: map[string]any{"threadId": created.ID, "threadCode": created.Code},
		})
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// wakeCaptainForOutcome tells the captain about an owner decision (Track goal, budget, stop…). A person who decides
// acts for themselves. What an agent sets off follows the rule for wakes (TON-499).
func (s *Server) wakeCaptainForOutcome(r *http.Request, o protocol.Outcome, msg string) {
	if s.coordinator == nil || strings.TrimSpace(msg) == "" {
		return
	}
	_, callerUserID := s.machineWorkspace(r)
	input := turn.StartTurnInput{
		Message:  "[outcome] " + msg,
		UserID:   callerUserID,
		AutoWake: true,
		Source:   &protocol.MessageSource{Kind: protocol.MessageSourceOutcome, OutcomeID: o.ID, Metric: o.Metric, Title: o.Code},
	}.CausedAs(s.cause(r))
	byAgent := s.isAgentRequest(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if byAgent {
			_, _ = s.coordinator.Wake(ctx, o.CaptainID, input, callerUserID)
			return
		}
		_, _ = s.coordinator.SendOrSteer(ctx, o.CaptainID, input)
	}()
}

// syncOutcomeCheck keeps the scheduled check in step with the outcome's cadence and status. edit is what somebody has changed in the
// outcome, nil when the request was something else, such as an approval.
func (s *Server) syncOutcomeCheck(ctx context.Context, r *http.Request, o protocol.Outcome, edit *protocol.UpdateOutcomeRequest) {
	if s.outcomeScheduler == nil || o.Cadence == "" || protocol.IsClosedOutcome(o.Status) || o.Status == protocol.OutcomeProposed {
		return
	}
	cron := protocol.CadenceCron(o.Cadence)
	if cron == "" {
		return
	}
	// The check is an automation that is on. Outside of the app the first one waits for the budget, which is approved there, one that
	// somebody has deleted doesn't come back, and what it says changes only by what the person it runs as has sent.
	outside := r != nil && !decidesInApp(r)
	newText := edit != nil && (edit.Metric != nil || edit.Proof != nil)
	var reword func(metric, text string) (string, string, bool)
	if outside && newText {
		reword = rewordCheck(o.Code, edit.Metric, edit.Proof)
	}
	runAs := ""
	if r != nil {
		runAs = s.callerUserID(r)
	}
	id, err := s.outcomeScheduler.EnsureOutcomeCheck(ctx, OutcomeCheckSpec{
		WorkspaceID: o.WorkspaceID, CaptainID: o.CaptainID, OutcomeID: o.ID, Metric: o.Metric, Cron: cron, TZ: "UTC",
		Prompt:      OutcomeCheckPrompt(o),
		RunAsUserID: runAs,
		TimesOnly:   !newText && (edit != nil || outside), Reword: reword, Missing: !outside || (o.Budget.Approved && o.CheckAutomationID == ""),
	})
	if err != nil {
		log.Printf("outcomes: schedule check for %s: %s", o.Code, errkind.Of(err))
		return
	}
	if id != "" && id != o.CheckAutomationID {
		_ = s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{CheckID: &id})
	}
}

// OutcomeCheckPrompt is what the scheduled check tells the captain. Neutral on purpose (TON-179):
// how fast to move is the captain's call (its preamble says what is wrong); the check asks for the
// reading and leaves the next step to its judgment. TON-192 / TON-226: measured using the fixed
// proof method (or same window and statistic as earlier readings), noting window and sample size.
func OutcomeCheckPrompt(o protocol.Outcome) string {
	if proof := strings.TrimSpace(o.Proof); proof != "" {
		return "Outcome check for " + o.Code + " (" + o.Metric + "): measure using the agreed method (" + proof + ") " +
			"and note the window and sample size: `ton outcomes measure " + o.Code +
			" <value> --note '<how; window; sample size>'`. Then decide what, if anything, to do next."
	}
	return "Outcome check for " + o.Code + " (" + o.Metric + "): measure it the same way as the previous readings " +
		"(same window and statistic) and note the window and sample size: `ton outcomes measure " + o.Code +
		" <value> --note '<how; window; sample size>'`. Then decide what, if anything, to do next."
}

func (s *Server) removeOutcomeCheck(ctx context.Context, o protocol.Outcome) {
	if s.outcomeScheduler == nil || o.CheckAutomationID == "" {
		return
	}
	if err := s.outcomeScheduler.RemoveOutcomeCheck(ctx, o.CheckAutomationID); err != nil {
		log.Printf("outcomes: remove check for %s: %s", o.Code, errkind.Of(err))
	}
}

// listOutcomesForBot feeds the captain preamble: every open (or proposed) outcome with live
// numbers, prioritized with pending owner decisions and budget pauses first (TON-336).
func (s *Server) listOutcomesForBot(ctx context.Context, captainID string) ([]protocol.Outcome, error) {
	if s.db == nil {
		return nil, nil
	}
	th, err := s.db.GetThread(ctx, captainID)
	if err != nil {
		return nil, err
	}
	list, err := s.db.ListOutcomes(ctx, db.OutcomeFilter{
		WorkspaceID: th.WorkspaceID,
		CaptainID:   captainID,
		Status:      "active",
	})
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Outcome, 0, len(list))
	for _, st := range list {
		o := st.Outcome
		// The same per-cycle numbers the cards show (a recurring budget's "left" is this cycle's).
		if b, _, err := s.outcomeBudgetNow(ctx, st, time.Now()); err == nil {
			o.Budget = b
		}
		out = append(out, o)
	}
	return out, nil
}
