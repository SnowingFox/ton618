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
// references (including proposed outcomes), --flow plan references, and issues linked to the
// outcome's plan flow, using live spend checks (TON-288). Any non-ErrNotFound DB lookup error is
// returned so callers fail closed (503) rather than bypassing the budget gate.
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
		} else {
			msg, gErr := s.outcomeGateMessage(ctx, st)
			if gErr != nil || msg != "" {
				return msg, gErr
			}
		}
	}
	if flowRef == "" && issueID == "" {
		return "", nil
	}
	st, err := s.db.GetOpenOutcomeForCaptainSpendCheck(ctx, captainID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			return "", err
		}
	} else if st.FlowID != "" {
		belongs := false
		if flowRef != "" {
			f, fErr := s.db.GetFlow(ctx, st.Outcome.WorkspaceID, flowRef)
			if fErr != nil {
				if !errors.Is(fErr, db.ErrNotFound) {
					return "", fErr
				}
			} else if f.ID == st.FlowID {
				belongs = true
			}
		}
		if !belongs && issueID != "" {
			ok, iErr := s.db.FlowHasIssue(ctx, st.FlowID, issueID)
			if iErr != nil {
				return "", iErr
			}
			if ok {
				belongs = true
			}
		}
		if belongs {
			return s.outcomeGateMessage(ctx, st)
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
				pst, oErr := s.db.GetNonClosedOutcomeForCaptainByFlow(ctx, captainID, f.ID)
				if oErr != nil {
					if !errors.Is(oErr, db.ErrNotFound) {
						return "", oErr
					}
				} else {
					msg, gErr := s.outcomeGateMessage(ctx, pst)
					if gErr != nil || msg != "" {
						return msg, gErr
					}
				}
			}
		}
	}
	if issueID != "" {
		pst, iErr := s.db.GetNonClosedOutcomeForCaptainByIssue(ctx, captainID, issueID)
		if iErr != nil {
			if !errors.Is(iErr, db.ErrNotFound) {
				return "", iErr
			}
		} else {
			return s.outcomeGateMessage(ctx, pst)
		}
	}
	return "", nil
}

// isAgentRequest reports whether r originates from an agent (any turn token, or a local CLI call
// carrying ActingThreadHeader) rather than a human user.
func (s *Server) isAgentRequest(r *http.Request) bool {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		return true
	}
	return p.Kind == auth.PrincipalLocalOwner && strings.TrimSpace(r.Header.Get(ActingThreadHeader)) != ""
}

// outcomeThreadGate checks whether sending to an existing non-captain thread linked to an outcome
// is blocked by that outcome's status or live budget (TON-288). Returns ("", err) on DB errors so
// callers fail closed instead of bypassing the gate.
func (s *Server) outcomeThreadGate(ctx context.Context, th protocol.Thread) (string, error) {
	if s.db == nil || th.ID == "" || th.IsCaptain {
		return "", nil
	}
	oid, err := s.db.OutcomeForThread(ctx, th.ID)
	if err != nil {
		return "", err
	}
	if oid == "" {
		return "", nil
	}
	st, err := s.db.GetOutcomeForSpendCheck(ctx, oid)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	return s.outcomeGateMessage(ctx, st)
}

// enforceOutcomeGate writes the fail-closed HTTP response for an outcome gate evaluation:
// 503 Service Unavailable on lookup/spend DB errors, 409 Conflict when the budget gate refuses.
func (s *Server) enforceOutcomeGate(w http.ResponseWriter, msg string, err error) bool {
	if err != nil {
		log.Printf("outcomes: budget gate check failed: %v", err)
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

// linkCrewToOutcome records a crew thread that works for its captain's open outcome (TON-185):
// one started on the outcome's plan flow (it also links through the flow step), or one named
// explicitly with --outcome. Any other crew of the captain is not the outcome's and never counts
// toward its budget (TON-169 linked every crew, so unrelated work ate the budget).
func (s *Server) linkCrewToOutcome(ctx context.Context, created protocol.Thread, flowRef, outcomeRef string) {
	if s.db == nil || created.CaptainID == "" || created.IsCaptain {
		return
	}
	flowRef, outcomeRef = strings.TrimSpace(flowRef), strings.TrimSpace(outcomeRef)
	if flowRef == "" && outcomeRef == "" {
		return
	}
	st, err := s.db.GetOpenOutcomeForCaptain(ctx, created.CaptainID)
	if err != nil || !protocol.MayStartCrewWork(st.Outcome.Status) {
		return
	}
	belongs := false
	if outcomeRef != "" {
		o := st.Outcome
		belongs = strings.EqualFold(outcomeRef, o.Code) || outcomeRef == o.ID ||
			(isDigits(outcomeRef) && strings.EqualFold("OC-"+outcomeRef, o.Code))
	}
	if !belongs && flowRef != "" && st.FlowID != "" {
		if f, err := s.db.GetFlow(ctx, st.Outcome.WorkspaceID, flowRef); err == nil && f.ID == st.FlowID {
			belongs = true
		}
	}
	if !belongs {
		return
	}
	if err := s.db.LinkOutcome(ctx, st.Outcome.ID, created.ID, "", "started", false); err != nil {
		log.Printf("outcomes: link crew %s to %s: %v", created.ID, st.Outcome.Code, err)
		return
	}
	_ = s.db.AddOutcomeEvent(ctx, st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{
		Kind: "crew_started", Summary: firstNonEmpty(created.Title, created.Code),
		Data: map[string]any{"threadId": created.ID, "threadCode": created.Code},
	})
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

// wakeCaptainForOutcome tells the captain about an owner decision (Track goal, budget, stop…).
func (s *Server) wakeCaptainForOutcome(r *http.Request, o protocol.Outcome, msg string) {
	if s.coordinator == nil || strings.TrimSpace(msg) == "" {
		return
	}
	_, callerUserID := s.machineWorkspace(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.coordinator.SendOrSteer(ctx, o.CaptainID, turn.StartTurnInput{
			Message:  "[outcome] " + msg,
			UserID:   callerUserID,
			AutoWake: true,
			Source:   &protocol.MessageSource{Kind: protocol.MessageSourceOutcome, OutcomeID: o.ID, Metric: o.Metric, Title: o.Code},
		})
	}()
}

// syncOutcomeCheck keeps the scheduled check in step with the outcome's cadence and status.
func (s *Server) syncOutcomeCheck(ctx context.Context, r *http.Request, o protocol.Outcome) {
	if s.outcomeScheduler == nil || o.Cadence == "" || protocol.IsClosedOutcome(o.Status) || o.Status == protocol.OutcomeProposed {
		return
	}
	cron := protocol.CadenceCron(o.Cadence)
	if cron == "" {
		return
	}
	runAs := ""
	if r != nil {
		runAs = s.callerUserID(r)
	}
	id, err := s.outcomeScheduler.EnsureOutcomeCheck(ctx, OutcomeCheckSpec{
		WorkspaceID: o.WorkspaceID, CaptainID: o.CaptainID, OutcomeID: o.ID, Metric: o.Metric, Cron: cron, TZ: "UTC",
		Prompt:      OutcomeCheckPrompt(o),
		RunAsUserID: runAs,
	})
	if err != nil {
		log.Printf("outcomes: schedule check for %s: %v", o.Code, err)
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
		log.Printf("outcomes: remove check for %s: %v", o.Code, err)
	}
}

// listOutcomesForBot feeds the captain preamble: its open (or proposed) outcome with numbers.
func (s *Server) listOutcomesForBot(ctx context.Context, captainID string) ([]protocol.Outcome, error) {
	if s.db == nil {
		return nil, nil
	}
	th, err := s.db.GetThread(ctx, captainID)
	if err != nil {
		return nil, err
	}
	list, err := s.db.ListOutcomes(ctx, db.OutcomeFilter{WorkspaceID: th.WorkspaceID, CaptainID: captainID, Status: "any", Limit: 5})
	if err != nil {
		return nil, err
	}
	out := []protocol.Outcome{}
	for _, st := range list {
		o := st.Outcome
		if !protocol.IsOpenOutcome(o.Status) && o.Status != protocol.OutcomeProposed {
			continue
		}
		// The same per-cycle numbers the cards show (a recurring budget's "left" is this cycle's).
		if b, _, err := s.outcomeBudgetNow(ctx, st, time.Now()); err == nil {
			o.Budget = b
		}
		out = append(out, o)
	}
	return out, nil
}
