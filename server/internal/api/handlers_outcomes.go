package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Outcomes (TON-169): a captain's measurable goal. Who may do what:
//   - read: whoever can see the captain thread (TON-116 view rule);
//   - propose, measure, plan, request budget, propose completion: the captain itself (its turn
//     token or its local `ton` CLI), and people who may write the captain;
//   - Track goal / Dismiss, approve or decline budgets, complete, stop, delete: people only, and
//     only the captain's editors (creator + editors) and workspace admins. Agents never decide.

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

// actionCardEmitter is the coordinator's EmitActionCard (a decision card in the captain's turn).
type actionCardEmitter interface {
	EmitActionCard(ctx context.Context, threadID string, input map[string]any) bool
}

type outcomeRole int

const (
	outcomeRoleNone    outcomeRole = iota // may read
	outcomeRoleCaptain                    // the captain agent: propose, measure, plan, request
	outcomeRoleManager                    // a person who may decide (captain editor / admin)
)

// outcomeCaptain loads the captain of an outcome, 404 when the caller cannot see it.
func (s *Server) outcomeCaptain(w http.ResponseWriter, r *http.Request, captainID string) (protocol.Thread, bool) {
	th, err := s.db.GetThread(r.Context(), captainID)
	if err != nil || !th.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "outcome not found")
		return protocol.Thread{}, false
	}
	if !s.canAccessThread(auth.FromContext(r.Context()), th) {
		writeError(w, http.StatusNotFound, "not_found", "outcome not found")
		return protocol.Thread{}, false
	}
	return th, true
}

// outcomeRoleOf: agents acting for the captain (itself, its integration threads) are the
// captain; crew of that captain and other agents only read. People who may write the captain
// thread, and workspace admins, manage.
func (s *Server) outcomeRoleOf(r *http.Request, captain protocol.Thread) outcomeRole {
	if acting, ok := s.actingThread(r); ok {
		if captainOf(acting) == captain.ID && (acting.IsCaptain || acting.IntegrationBotID != "") {
			return outcomeRoleCaptain
		}
		return outcomeRoleNone
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		return outcomeRoleNone
	}
	if isWorkspaceAdmin(p) && s.canAccessThread(p, captain) {
		return outcomeRoleManager
	}
	if s.canWriteThread(r.Context(), p, captain) {
		return outcomeRoleManager
	}
	return outcomeRoleNone
}

func writeOutcomeError(w http.ResponseWriter, err error, notFound string) {
	switch {
	case db.IsOutcomeValidationError(err):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, db.ErrOutcomeOpen):
		writeError(w, http.StatusConflict, "outcome_open", "this captain already has an open outcome; complete or stop it first")
	case db.IsFlowValidationError(err):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	default:
		handleDBError(w, err, notFound)
	}
}

// loadOutcome loads the outcome in the URL and its captain; 404 when the caller can't see it.
func (s *Server) loadOutcome(w http.ResponseWriter, r *http.Request) (db.OutcomeState, protocol.Thread, bool) {
	ref := strings.TrimSpace(chi.URLParam(r, "id"))
	st, err := s.db.GetOutcome(r.Context(), s.callerWorkspaceID(r), ref)
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return db.OutcomeState{}, protocol.Thread{}, false
	}
	captain, ok := s.outcomeCaptain(w, r, st.Outcome.CaptainID)
	if !ok {
		return db.OutcomeState{}, protocol.Thread{}, false
	}
	return st, captain, true
}

func (s *Server) requireOutcomeRole(w http.ResponseWriter, r *http.Request, captain protocol.Thread, min outcomeRole) (outcomeRole, bool) {
	role := s.outcomeRoleOf(r, captain)
	if role == min || (min == outcomeRoleCaptain && role == outcomeRoleManager) {
		return role, true
	}
	msg := "only the captain's owner, its editors or a workspace admin may decide on outcomes"
	if min == outcomeRoleCaptain {
		msg = "only the captain (or its owner) may change this outcome"
	}
	if role == outcomeRoleCaptain && min == outcomeRoleManager {
		msg = "agents can't decide on outcomes; the owner confirms on the card"
	}
	s.auditDenied(r, auth.FromContext(r.Context()), "outcome "+msg)
	writeError(w, http.StatusForbidden, "forbidden", msg)
	return role, false
}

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
func (s *Server) outcomeSpend(ctx context.Context, o protocol.Outcome, from time.Time) (float64, map[string]float64, []timedCost) {
	ids := s.db.OutcomeSpendThreads(ctx, o)
	byThread := map[string]float64{}
	if len(ids) == 0 || from.IsZero() {
		return 0, byThread, nil
	}
	rows, err := s.db.OutcomeUsageSince(ctx, ids, from)
	if err != nil {
		log.Printf("outcomes: spend of %s: %v", o.Code, err)
		return 0, byThread, nil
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
	return total, byThread, costs
}

// outcomeBudgetNow prices the outcome and returns its budget numbers (per recurring cycle) and
// per-thread spend. Every caller (API, watcher, captain preamble) goes through here.
func (s *Server) outcomeBudgetNow(ctx context.Context, st db.OutcomeState, now time.Time) (protocol.OutcomeBudget, map[string]float64) {
	o := st.Outcome
	in := outcomeBudgetInput{
		OneTimeUSD: o.Budget.OneTimeUSD, RecurringUSD: o.Budget.RecurringUSD, Period: o.Budget.RecurringPeriod,
		Approved: o.Budget.Approved, Now: now,
	}
	var byThread map[string]float64
	if st.SpendSince != nil {
		var costs []timedCost
		in.SpentLifetime, byThread, costs = s.outcomeSpend(ctx, o, *st.SpendSince)
		if st.BudgetApprovedAt != nil && o.Budget.RecurringUSD > 0 {
			in.Anchor = *st.BudgetApprovedAt
			in.SpentByCycle = bucketSpendByCycle(outcomeCycleBounds(o.Budget.RecurringPeriod, in.Anchor, now), costs)
		}
	}
	b := computeOutcomeBudget(in)
	b.PendingRequest = o.Budget.PendingRequest
	return b, byThread
}

// finishOutcome fills the budget (spend) and the caller's permission on a loaded outcome.
func (s *Server) finishOutcome(r *http.Request, st db.OutcomeState, captain *protocol.Thread) protocol.Outcome {
	o := st.Outcome
	var byThread map[string]float64
	o.Budget, byThread = s.outcomeBudgetNow(r.Context(), st, time.Now())
	for i := range o.Links {
		if c, ok := byThread[o.Links[i].ID]; ok {
			o.Links[i].CostUSD = round2(c)
		}
	}
	if captain != nil {
		o.CanManage = s.outcomeRoleOf(r, *captain) == outcomeRoleManager
		if o.Captain != nil {
			o.Captain.Status = string(captain.Status)
			if s.coordinator != nil && s.coordinator.IsTurnActive(captain.ID) {
				o.Captain.Status = string(protocol.ThreadStatusRunning)
			}
		}
	}
	return o
}

/* -------------------------------------------------------------------------- */
/* Read                                                                        */
/* -------------------------------------------------------------------------- */

func (s *Server) handleListOutcomes(w http.ResponseWriter, r *http.Request) {
	wsID := s.callerWorkspaceID(r)
	q := r.URL.Query()
	f := db.OutcomeFilter{WorkspaceID: wsID, Status: strings.TrimSpace(q.Get("status"))}
	if c := strings.TrimSpace(q.Get("captainId")); c != "" {
		if c == "me" {
			if acting, ok := s.actingThread(r); ok {
				c = captainOf(acting)
			}
		}
		th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, c)
		if err != nil {
			writeJSON(w, http.StatusOK, []protocol.Outcome{})
			return
		}
		f.CaptainID = th.ID
	}
	switch strings.TrimSpace(q.Get("startedBy")) {
	case "mine":
		f.CreatedByID = s.callerUserID(r)
	case "others":
		f.NotCreatedByID = s.callerUserID(r)
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			f.Limit = n
		}
	}
	list, err := s.db.ListOutcomes(r.Context(), f)
	if err != nil {
		writeOutcomeError(w, err, "list outcomes failed")
		return
	}
	p := auth.FromContext(r.Context())
	captains := map[string]*protocol.Thread{}
	out := make([]protocol.Outcome, 0, len(list))
	for _, st := range list {
		c, seen := captains[st.Outcome.CaptainID]
		if !seen {
			if th, err := s.db.GetThread(r.Context(), st.Outcome.CaptainID); err == nil && s.canAccessThread(p, th) {
				c = &th
			}
			captains[st.Outcome.CaptainID] = c
		}
		if c == nil {
			continue // a private captain the caller can't see
		}
		out = append(out, s.finishOutcome(r, st, c))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	readings, err := s.db.ListOutcomeReadings(r.Context(), st.Outcome.ID)
	if err != nil {
		handleDBError(w, err, "outcome not found")
		return
	}
	events, err := s.db.ListOutcomeEvents(r.Context(), st.Outcome.ID)
	if err != nil {
		handleDBError(w, err, "outcome not found")
		return
	}
	writeJSON(w, http.StatusOK, protocol.OutcomeDetail{
		Outcome: s.finishOutcome(r, st, &captain), Readings: readings, Events: events,
	})
}

// outcomeRequestView is a request as a card renders it.
type outcomeRequestView struct {
	ID            string         `json:"id"`
	OutcomeID     string         `json:"outcomeId"`
	Kind          string         `json:"kind"`
	State         string         `json:"state"`
	Payload       map[string]any `json:"payload"`
	Decision      map[string]any `json:"decision,omitempty"`
	ThreadID      string         `json:"threadId,omitempty"`
	FromName      string         `json:"fromName,omitempty"`
	DecidedByName string         `json:"decidedByName,omitempty"`
	CreatedAt     string         `json:"createdAt"`
	DecidedAt     string         `json:"decidedAt,omitempty"`
}

func requestView(rq db.OutcomeRequest) outcomeRequestView {
	v := outcomeRequestView{
		ID: rq.ID, OutcomeID: rq.OutcomeID, Kind: rq.Kind, State: rq.State, Payload: rq.Payload,
		Decision: rq.Decision, ThreadID: rq.ThreadID, FromName: rq.FromName, DecidedByName: rq.DecidedByName,
		CreatedAt: formatOutcomeTS(rq.CreatedAt),
	}
	if rq.DecidedAt != nil {
		v.DecidedAt = formatOutcomeTS(*rq.DecidedAt)
	}
	return v
}

// handleGetOutcomeRequest is GET /api/outcomes/{id}/requests/{rid}: one card's state.
func (s *Server) handleGetOutcomeRequest(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	rq, err := s.db.GetOutcomeRequest(r.Context(), strings.TrimSpace(chi.URLParam(r, "rid")))
	if err != nil || rq.OutcomeID != st.Outcome.ID {
		writeError(w, http.StatusNotFound, "not_found", "request not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"request": requestView(rq),
		"outcome": s.finishOutcome(r, st, &captain),
	})
}

/* -------------------------------------------------------------------------- */
/* Create (propose / track)                                                    */
/* -------------------------------------------------------------------------- */

func (s *Server) handleCreateOutcome(w http.ResponseWriter, r *http.Request) {
	var in protocol.CreateOutcomeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)
	acting, isAgent := s.actingThread(r)
	captainRef := strings.TrimSpace(in.CaptainID)
	if captainRef == "" && isAgent {
		captainRef = captainOf(acting)
	}
	if captainRef == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "captainId is required (or run inside a captain thread)")
		return
	}
	captainTh, err := s.db.GetThreadByIDOrCode(ctx, wsID, captainRef)
	if err != nil || !captainTh.IsCaptain {
		writeError(w, http.StatusBadRequest, "validation_error", "captain "+captainRef+" not found")
		return
	}
	captain, ok := s.outcomeCaptain(w, r, captainTh.ID)
	if !ok {
		return
	}
	role, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain)
	if !ok {
		return
	}
	status := protocol.OutcomeStatus(strings.TrimSpace(in.Status))
	if status == "" {
		status = protocol.OutcomeProposed
	}
	if status == protocol.OutcomeScoping && role != outcomeRoleManager {
		// Agents propose; only the owner tracks.
		status = protocol.OutcomeProposed
	}
	def, err := requireDefinitionInput(in.Definition, role != outcomeRoleManager)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	var baselineWindow *db.ReadingWindow
	if in.BaselineWindow != nil {
		if baselineWindow, err = readingWindow(*in.BaselineWindow, time.Now().UTC()); err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "baseline window: "+err.Error())
			return
		}
	}
	threadID, turnID := "", ""
	if isAgent {
		threadID = acting.ID
		if s.coordinator != nil {
			turnID = s.coordinator.ActiveTurnID(acting.ID)
		}
	}
	if threadID == "" {
		threadID = captain.ID
	}
	// The captain answering a person's "new outcome" command links the outcome to it (TON-176).
	var kickoff *db.OutcomeKickoff
	if isAgent && acting.ID == captain.ID && status == protocol.OutcomeProposed {
		if k, err := s.db.LatestOutcomeKickoff(ctx, captain.ID); err == nil {
			kickoff = k
		}
	}
	st, err := s.db.CreateOutcome(ctx, db.NewOutcome{
		WorkspaceID: captain.WorkspaceID, CaptainID: captain.ID, Title: in.Title, Goal: in.Goal,
		Metric: in.Metric, Unit: in.Unit, Direction: in.Direction, Kind: in.Kind, Baseline: in.Baseline, Target: in.Target,
		Cadence: in.Cadence, Status: status,
		SuggestOneTime: in.BudgetOneTimeUSD, SuggestRecurring: in.BudgetRecurringUSD, SuggestPeriod: in.BudgetRecurringPeriod,
		ThreadID: threadID, TurnID: turnID, Kickoff: kickoff, Definition: def, BaselineWindow: baselineWindow,
	})
	if err != nil {
		writeOutcomeError(w, err, "create outcome failed")
		return
	}
	if status == protocol.OutcomeProposed {
		if reqs, err := s.db.ListOutcomeRequests(ctx, st.Outcome.ID); err == nil {
			for _, rq := range reqs {
				if rq.Kind == "track" && rq.State == "pending" {
					s.emitOutcomeCard(ctx, threadID, st.Outcome, rq)
				}
			}
		}
	} else {
		s.syncOutcomeCheck(ctx, r, st.Outcome)
	}
	out := s.finishOutcome(r, st, &captain)
	s.broadcastOutcome("outcome.created", out)
	writeJSON(w, http.StatusCreated, out)
}

// emitOutcomeCard puts the request's card in the captain's live turn (when there is one).
func (s *Server) emitOutcomeCard(ctx context.Context, threadID string, o protocol.Outcome, rq db.OutcomeRequest) {
	em, ok := any(s.coordinator).(actionCardEmitter)
	if !ok || s.coordinator == nil || threadID == "" {
		return
	}
	em.EmitActionCard(ctx, threadID, map[string]any{
		"domain": "outcome", "entityId": o.ID, "requestId": rq.ID, "kind": rq.Kind, "code": o.Code,
	})
}

/* -------------------------------------------------------------------------- */
/* Update                                                                      */
/* -------------------------------------------------------------------------- */

func (s *Server) handleUpdateOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.UpdateOutcomeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if protocol.IsClosedOutcome(st.Outcome.Status) {
		writeError(w, http.StatusConflict, "outcome_closed", st.Outcome.Code+" is closed; its history is read-only")
		return
	}
	// A new measurement definition (TON-192): a proposal not yet tracked is rewritten in place (the
	// owner approves it with Track goal); once tracked, the captain's change is a card the owner
	// approves, and a person's own change applies as a new version right away.
	var newDef *protocol.OutcomeDefinition
	if in.Definition != nil {
		d, err := protocol.NormalizeOutcomeDefinition(in.Definition)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
		if st.Outcome.Definition != nil && !st.Outcome.Definition.Derived && protocol.SameOutcomeDefinition(*d, *st.Outcome.Definition) {
			writeError(w, http.StatusBadRequest, "validation_error", st.Outcome.Code+" is already measured that way (v"+
				strconv.Itoa(st.Outcome.DefinitionVersion)+")")
			return
		}
		newDef = d
	}
	u := db.OutcomeUpdate{Title: in.Title, Goal: in.Goal, Metric: in.Metric, Unit: in.Unit, Direction: in.Direction,
		Kind: in.Kind, Baseline: in.Baseline, Target: in.Target, Cadence: in.Cadence}
	definitionCard := false
	bumped := false
	if newDef != nil {
		switch {
		case st.Outcome.Status == protocol.OutcomeProposed:
			u.Definition = newDef
			u.Events = append(u.Events, db.OutcomeEventInput{Kind: "definition_set", Data: map[string]any{"definition": newDef.Summary()}})
		case s.outcomeRoleOf(r, captain) == outcomeRoleManager && protocol.ConfirmsDerived(st.Outcome.Definition, *newDef):
			u.Definition = newDef
			u.Events = append(u.Events, db.OutcomeEventInput{Kind: "definition_confirmed", Summary: strings.TrimSpace(in.DefinitionReason),
				Data: map[string]any{"version": st.Outcome.DefinitionVersion, "definition": newDef.Summary()}})
		case s.outcomeRoleOf(r, captain) == outcomeRoleManager:
			u.Definition, u.BumpDefinition, bumped = newDef, true, true
			u.Events = append(u.Events, db.OutcomeEventInput{Kind: "definition_changed", Summary: strings.TrimSpace(in.DefinitionReason),
				Data: map[string]any{"version": st.Outcome.DefinitionVersion + 1, "definition": newDef.Summary()}})
		default:
			definitionCard = true
		}
	}
	data := map[string]any{}
	if in.Target != nil {
		data["target"] = *in.Target
	}
	if in.Baseline != nil {
		data["baseline"] = *in.Baseline
	}
	if len(data) > 0 {
		u.Events = append(u.Events, db.OutcomeEventInput{Kind: "goal_set", Data: data})
	}
	if in.Cadence != nil {
		u.Events = append(u.Events, db.OutcomeEventInput{Kind: "cadence", Summary: protocol.NormalizeOutcomeCadence(*in.Cadence)})
	}
	kindChanged := in.Kind != nil && protocol.NormalizeOutcomeKind(*in.Kind) != st.Outcome.Kind
	if kindChanged {
		u.Events = append(u.Events, db.OutcomeEventInput{Kind: "goal_kind", Summary: protocol.NormalizeOutcomeKind(*in.Kind)})
	}
	if err := s.db.UpdateOutcome(s.issueActorContext(r), st.Outcome.ID, u); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	if definitionCard {
		if _, err := s.proposeDefinitionChange(s.issueActorContext(r), r, st, captain, *newDef, in.DefinitionReason); err != nil {
			writeOutcomeError(w, err, "outcome not found")
			return
		}
	} else if newDef != nil {
		// Set directly: the proposal's Track goal card shows what the owner approves, and a pending
		// definition card no longer applies.
		s.syncDefinitionRequests(s.issueActorContext(r), st.Outcome, *newDef)
	}
	if kindChanged || in.Target != nil || in.Direction != nil {
		// A one-time goal already at its (new) target gets its completion card now.
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyTargetTransition(s.issueActorContext(r), r, after.Outcome)
		}
	}
	s.respondOutcome(w, r, st.Outcome.ID, &captain, func(o protocol.Outcome) {
		if in.Cadence != nil || newDef != nil {
			s.syncOutcomeCheck(r.Context(), r, o)
		}
		if bumped {
			s.wakeCaptainForOutcome(r, o, "The owner changed how "+o.Code+" is measured (v"+strconv.Itoa(o.DefinitionVersion)+"): "+
				definitionLine(o.Definition)+". Measure a new baseline under it (`"+protocol.MeasureFlagsHint(o.Code, o.Definition)+
				"`), then set it with `ton outcomes update "+o.Code+" --baseline N`.")
		}
	})
}

// respondOutcome reloads, broadcasts and writes the outcome (after is called with it first).
func (s *Server) respondOutcome(w http.ResponseWriter, r *http.Request, id string, captain *protocol.Thread, after func(protocol.Outcome)) {
	st, err := s.db.GetOutcome(r.Context(), s.callerWorkspaceID(r), id)
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	out := s.finishOutcome(r, st, captain)
	if after != nil {
		after(out)
	}
	s.broadcastOutcome("outcome.updated", out)
	writeJSON(w, http.StatusOK, out)
}

// outcomeEvent builds the realtime event of an outcome scoped to whoever can see its captain
// (TON-116): a private captain's outcome reaches only its creator and editors. ok=false (send
// nothing) when the captain can't be loaded or its audience is empty; never fall back to the
// whole workspace.
func (s *Server) outcomeEvent(ctx context.Context, evType string, o protocol.Outcome) (protocol.WorkspaceEvent, bool) {
	ev := protocol.WorkspaceEvent{WorkspaceID: o.WorkspaceID, Type: evType, OutcomeID: o.ID}
	if evType != "outcome.deleted" {
		cp := o
		cp.CanManage = false // per-caller; clients refetch for it
		ev.Outcome = &cp
	}
	if s.db == nil {
		return ev, false
	}
	th, err := s.db.GetThread(ctx, o.CaptainID)
	if err != nil {
		return ev, false
	}
	if !ev.ScopeToThread(th) {
		return ev, false
	}
	return ev, true
}

func (s *Server) broadcastOutcome(evType string, o protocol.Outcome) {
	if s.realtimeHub == nil {
		return
	}
	if ev, ok := s.outcomeEvent(context.Background(), evType, o); ok {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

func (s *Server) broadcastOutcomeByID(ctx context.Context, r *http.Request, id string) {
	if s.db == nil {
		return
	}
	st, err := s.db.GetOutcome(ctx, s.callerWorkspaceID(r), id)
	if err != nil {
		return
	}
	s.broadcastOutcome("outcome.updated", s.finishOutcome(r, st, nil))
}

/* -------------------------------------------------------------------------- */
/* Lifecycle: track, dismiss, pause, resume, stop, complete                    */
/* -------------------------------------------------------------------------- */

func (s *Server) handleOutcomeAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, captain, ok := s.loadOutcome(w, r)
		if !ok {
			return
		}
		var in struct {
			Reason string `json:"reason"`
		}
		_ = decodeJSON(r, &in)
		o := st.Outcome
		ctx := s.issueActorContext(r)
		min := outcomeRoleManager
		if _, ok := s.requireOutcomeRole(w, r, captain, min); !ok {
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
			baseline := db.NewOutcomeReading{Note: "baseline", Source: "baseline", At: time.Now().UTC(), Baseline: true}
			if reqs, err := s.db.ListOutcomeRequests(ctx, o.ID); err == nil {
				for _, rq := range reqs {
					if rq.Kind == "track" && rq.State == "pending" {
						baseline.WindowStart, baseline.WindowEnd, baseline.SampleSize = baselineWindowFromPayload(rq.Payload["baselineWindow"])
					}
				}
			}
			if err := s.decidePending(ctx, o.ID, "track", true, nil, u); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			// The baseline starts the history when the captain hasn't recorded any readings yet
			// (a reading it already took is the history; re-adding the baseline would become the
			// newest value).
			if o.Baseline != nil && len(o.Readings) == 0 {
				baseline.Value = *o.Baseline
				_, _ = s.db.RecordOutcomeReading(ctx, o.ID, baseline)
			}
			wake = "The owner clicked Track goal on " + o.Code + " (" + o.Metric + "), measured as: " + definitionLine(o.Definition) +
				". Every reading needs its window and sample (`" + protocol.MeasureFlagsHint(o.Code, o.Definition) + "`). Measure and plan now: set the target, the task plan " +
				"(`ton outcomes set-tasks`) and send the goal and budget for approval (`ton outcomes budget " + o.Code + " request <usd>`). " +
				"No crew work until the budget is approved."
		case "dismiss":
			if o.Status != protocol.OutcomeProposed {
				writeError(w, http.StatusConflict, "not_proposed", o.Code+" is already "+string(o.Status))
				return
			}
			next := protocol.OutcomeDismissed
			u := db.OutcomeUpdate{Status: &next, Events: []db.OutcomeEventInput{{Kind: "dismissed", Summary: in.Reason}}}
			if err := s.decidePending(ctx, o.ID, "track", false, nil, u); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			_ = s.db.CancelPendingOutcomeRequests(ctx, o.ID, "dismissed")
			wake = "The owner dismissed the proposed outcome " + o.Code + " (" + o.Metric + "). Don't propose it again unless asked."
		case "pause":
			if !protocol.MayStartCrewWork(o.Status) {
				writeError(w, http.StatusConflict, "not_running", o.Code+" is not running")
				return
			}
			// A manual pause has its own status: the budget watcher only resumes budget pauses.
			next := protocol.OutcomePaused
			if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{Status: &next, Events: []db.OutcomeEventInput{{Kind: "paused", Summary: firstNonEmpty(in.Reason, "Paused by the owner")}}}); err != nil {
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
			if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{Status: &next, Events: []db.OutcomeEventInput{{Kind: "stopped", Summary: in.Reason}}}); err != nil {
				writeOutcomeError(w, err, "outcome not found")
				return
			}
			_ = s.db.CancelPendingOutcomeRequests(ctx, o.ID, "stopped")
			s.removeOutcomeCheck(ctx, o)
			wake = "The owner stopped " + o.Code + " (" + o.Metric + "). Stop its crew work; the history stays."
		default:
			writeError(w, http.StatusNotFound, "not_found", "unknown action")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			if action == "track" || action == "resume" {
				s.syncOutcomeCheck(r.Context(), r, out)
			}
			if action == "resume" && out.Status == protocol.OutcomeMetMonitoring {
				s.offerOutcomeCompletion(r.Context(), r, out) // a one-time goal resumed at its target
			}
			if action == "pause" && out.CheckAutomationID != "" && s.outcomeScheduler != nil {
				_ = s.outcomeScheduler.SetEnabled(r.Context(), out.CheckAutomationID, true) // checks continue while paused
			}
			s.wakeCaptainForOutcome(r, out, wake)
		})
	}
}

// decidePending decides the pending request of kind (if any) and applies u; without one it just
// applies u.
func (s *Server) decidePending(ctx context.Context, outcomeID, kind string, accept bool, decision map[string]any, u db.OutcomeUpdate) error {
	reqs, err := s.db.ListOutcomeRequests(ctx, outcomeID)
	if err != nil {
		return err
	}
	for _, rq := range reqs {
		if rq.Kind == kind && rq.State == "pending" {
			_, err := s.db.DecideOutcomeRequest(ctx, rq.ID, accept, decision, u)
			return err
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
	if err := decodeJSON(r, &in); err != nil {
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
		rq, err := s.db.CreateOutcomeRequest(ctx, o.ID, "complete", payload, threadID, turnID, ev)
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
	u := db.OutcomeUpdate{Status: &next, Report: report, Events: []db.OutcomeEventInput{{Kind: "completed", Summary: summary}}}
	if err := s.decidePending(ctx, o.ID, "complete", true, nil, u); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	_ = s.db.CancelPendingOutcomeRequests(ctx, o.ID, "completed")
	s.removeOutcomeCheck(ctx, o)
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.wakeCaptainForOutcome(r, out, "The owner completed "+o.Code+" ("+o.Metric+"). Wrap up its crew work.")
	})
}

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

// outcomeCardPlacement is where a card raised by this request shows: the acting captain thread
// and its live turn, else the captain's main chat.
func (s *Server) outcomeCardPlacement(r *http.Request, captain protocol.Thread) (string, string) {
	threadID := captain.ID
	if acting, ok := s.actingThread(r); ok && (acting.IsCaptain || acting.IntegrationBotID != "") {
		threadID = acting.ID
	}
	turnID := ""
	if s.coordinator != nil {
		turnID = s.coordinator.ActiveTurnID(threadID)
	}
	return threadID, turnID
}

/* -------------------------------------------------------------------------- */
/* Budget                                                                      */
/* -------------------------------------------------------------------------- */

func (s *Server) handleRequestOutcomeBudget(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.RequestOutcomeBudgetRequest
	if err := decodeJSON(r, &in); err != nil {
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
	if in.OneTimeUSD < 0 || in.RecurringUSD < 0 || in.OneTimeUSD > 1_000_000 || in.RecurringUSD > 1_000_000 ||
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
	rq, err := s.db.CreateOutcomeRequest(ctx, o.ID, "budget", payload, threadID, turnID, &db.OutcomeEventInput{
		Kind: "budget_requested", Summary: strings.TrimSpace(in.Reason),
		Data: map[string]any{"oneTimeUsd": in.OneTimeUSD, "recurringUsd": in.RecurringUSD, "recurringPeriod": period},
	})
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	if o.Status == protocol.OutcomeScoping {
		next := protocol.OutcomeAwaitingApproval
		_ = s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{Status: &next})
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
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	req := o.Budget.PendingRequest
	if req == nil {
		writeError(w, http.StatusConflict, "no_request", "there is no budget request to decide")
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
		if _, err := s.db.DecideOutcomeRequest(ctx, req.ID, false, decision, u); err != nil {
			writeOutcomeError(w, err, "request not found")
			return
		}
		s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
			s.wakeCaptainForOutcome(r, out, budgetDecisionWake(o.Code, false, *req, 0, 0, note))
		})
		return
	}
	oneTime, rec := req.OneTimeUSD, req.RecurringUSD
	if in.OneTimeUSD != nil {
		oneTime = *in.OneTimeUSD
	}
	if in.RecurringUSD != nil {
		rec = *in.RecurringUSD
	}
	if oneTime < 0 || rec < 0 || oneTime > 1_000_000 || rec > 1_000_000 {
		writeError(w, http.StatusBadRequest, "validation_error", "amounts are between $0 and $1,000,000")
		return
	}
	// More budget adds to the one-time amount; the recurring amount is replaced.
	newOneTime := o.Budget.OneTimeUSD + oneTime
	period := req.RecurringPeriod
	if rec == 0 {
		rec = o.Budget.RecurringUSD
		period = o.Budget.RecurringPeriod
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
	switch o.Status {
	case protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval, protocol.OutcomePausedBudget:
		// A manual pause stays paused: more budget does not overrule the owner's pause.
		next := protocol.OutcomeRunning
		if protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current) {
			next = protocol.OutcomeMetMonitoring
		}
		u.Status = &next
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
	if _, err := s.db.DecideOutcomeRequest(ctx, req.ID, true, decision, u); err != nil {
		writeOutcomeError(w, err, "request not found")
		return
	}
	s.respondOutcome(w, r, o.ID, &captain, func(out protocol.Outcome) {
		s.syncOutcomeCheck(r.Context(), r, out)
		if out.Status == protocol.OutcomeMetMonitoring {
			s.offerOutcomeCompletion(r.Context(), r, out) // approved (or topped up) already at a one-time target
		}
		s.wakeCaptainForOutcome(r, out, budgetDecisionWake(o.Code, true, *req, oneTime, rec, note))
	})
}

/* -------------------------------------------------------------------------- */
/* Readings, tasks, links                                                      */
/* -------------------------------------------------------------------------- */

func (s *Server) handleRecordOutcomeReading(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.RecordOutcomeReadingRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if in.Value == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "value is required")
		return
	}
	if o.Status == protocol.OutcomeDismissed || o.Status == protocol.OutcomeStopped || o.Status == protocol.OutcomeCompleted {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is closed; its history is read-only")
		return
	}
	at := time.Now().UTC()
	if t, err := parseReadingTime(in.MeasuredAt, "measuredAt"); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	} else if t != nil {
		if t.After(time.Now().Add(time.Hour)) {
			writeError(w, http.StatusBadRequest, "validation_error", "measuredAt is in the future")
			return
		}
		at = *t
	}
	win, err := readingWindow(in.ReadingWindowInput, at)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if in.DefinitionVersion < 0 || in.DefinitionVersion > o.DefinitionVersion {
		writeError(w, http.StatusBadRequest, "validation_error", "definition version "+strconv.Itoa(in.DefinitionVersion)+
			" doesn't exist (the current one is v"+strconv.Itoa(o.DefinitionVersion)+")")
		return
	}
	nr := db.NewOutcomeReading{Value: *in.Value, Note: in.Note, Source: in.Source, At: at, Version: in.DefinitionVersion}
	if win != nil {
		nr.WindowStart, nr.WindowEnd, nr.SampleSize = win.Start, win.End, win.SampleSize
	}
	ctx := s.issueActorContext(r)
	rd, err := s.db.RecordOutcomeReading(ctx, o.ID, nr)
	if err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	// A proposal's first reading is its baseline, and so is the first one under a new definition
	// (its baseline was cleared when the change was approved). An off-definition reading never is.
	if o.Baseline == nil && rd.Counts(o.DefinitionVersion) &&
		(o.Status == protocol.OutcomeProposed || o.Status == protocol.OutcomeScoping || o.DefinitionVersion > 1) {
		v := *in.Value
		_ = s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{Baseline: &v, Events: []db.OutcomeEventInput{{
			Kind: "goal_set", Data: map[string]any{"baseline": v, "version": o.DefinitionVersion},
		}}})
	}
	// Target met → met_monitoring (a one-time goal also gets its completion card); met → missed
	// again → running. Decided from the NEWEST reading after this insert: a backfilled reading
	// (--at in the past) doesn't flip it.
	if after, err := s.db.GetOutcome(ctx, o.WorkspaceID, o.ID); err == nil {
		s.applyTargetTransition(ctx, r, after.Outcome)
	}
	s.broadcastOutcomeByID(ctx, r, o.ID)
	writeJSON(w, http.StatusCreated, rd)
}

// applyTargetTransition moves a running outcome to met_monitoring when its newest reading meets
// the target, and back to running when it no longer does (compare-and-set, so concurrent
// readings don't both write the event). A one-time goal at its target also gets its completion
// card (TON-179); an ongoing goal just keeps being checked. r places the card (nil: the captain's
// main chat).
func (s *Server) applyTargetTransition(ctx context.Context, r *http.Request, o protocol.Outcome) {
	if o.Target == nil || o.Current == nil {
		return
	}
	met := protocol.OutcomeTargetMet(o.Direction, o.Target, o.Current)
	switch {
	case o.Status == protocol.OutcomeRunning && met:
		ok, _, _ := s.db.TransitionOutcome(ctx, o.ID, []protocol.OutcomeStatus{protocol.OutcomeRunning}, protocol.OutcomeMetMonitoring, false,
			[]db.OutcomeEventInput{{Kind: "met", Data: map[string]any{"kind": o.Kind}}}, nil, "")
		if ok {
			o.Status = protocol.OutcomeMetMonitoring
			s.offerOutcomeCompletion(ctx, r, o)
		}
	case o.Status == protocol.OutcomeMetMonitoring && met:
		// Already there (the kind or target just changed): the card, if it is still owed.
		s.offerOutcomeCompletion(ctx, r, o)
	case o.Status == protocol.OutcomeMetMonitoring && !met:
		_, _, _ = s.db.TransitionOutcome(ctx, o.ID, []protocol.OutcomeStatus{protocol.OutcomeMetMonitoring}, protocol.OutcomeRunning, false,
			[]db.OutcomeEventInput{{Kind: "missed", Summary: "Off target again"}}, nil, "")
	}
}

// offerOutcomeCompletion posts the completion card of a one-time outcome at its target (a pending
// "complete" request without a report yet) and wakes the captain to write the acceptance report.
// The owner still confirms Complete. Nothing happens for an ongoing goal, while a completion card
// is pending, or after a person chose "Keep monitoring" (the outcome then stays met and checked).
func (s *Server) offerOutcomeCompletion(ctx context.Context, r *http.Request, o protocol.Outcome) {
	if s.db == nil || protocol.IsOngoingOutcome(o.Kind) || o.Target == nil || o.Current == nil {
		return
	}
	threadID, turnID := o.CaptainID, ""
	if r != nil {
		if captain, err := s.db.GetThread(ctx, o.CaptainID); err == nil {
			threadID, turnID = s.outcomeCardPlacement(r, captain)
		}
	} else if s.coordinator != nil {
		turnID = s.coordinator.ActiveTurnID(threadID)
	}
	reached, target := formatOutcomeNumber(*o.Current, o.Unit), formatOutcomeNumber(*o.Target, o.Unit)
	actx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorSystem, Name: "ton618"})
	rq, created, err := s.db.PostOutcomeCompletionCard(actx, o.ID, map[string]any{
		"summary": "", "auto": true, "value": *o.Current, "target": *o.Target,
	}, threadID, turnID)
	if err != nil {
		log.Printf("outcomes: completion card for %s: %v", o.Code, err)
		return
	}
	if !created {
		return
	}
	_ = s.db.AddOutcomeEvent(actx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "complete_offered",
		Summary: reached + " (target " + target + ")", Data: map[string]any{"value": *o.Current, "target": *o.Target}})
	s.emitOutcomeCard(ctx, threadID, o, rq)
	msg := o.Code + " (" + o.Metric + ") is at its target: " + reached + " (target " + target + "). It is a one-time goal, so a " +
		"completion card is waiting in your chat: write the acceptance report into it with `ton outcomes complete " + o.Code +
		" --report '...' [--evidence <url|path>]`. The owner confirms."
	if r != nil {
		s.wakeCaptainForOutcome(r, o, msg)
	} else {
		s.wakeCaptainOnBudget(o, msg)
	}
}

// pendingAutoCompletion is the completion card the server posted at the target that the captain
// hasn't written its report into yet (nil when there is none).
func (s *Server) pendingAutoCompletion(ctx context.Context, outcomeID string) *db.OutcomeRequest {
	reqs, err := s.db.ListOutcomeRequests(ctx, outcomeID)
	if err != nil {
		return nil
	}
	for i := range reqs {
		rq := reqs[i]
		if rq.Kind != "complete" || rq.State != "pending" {
			continue
		}
		auto, _ := rq.Payload["auto"].(bool)
		summary, _ := rq.Payload["summary"].(string)
		if auto && strings.TrimSpace(summary) == "" {
			return &rq
		}
	}
	return nil
}

// formatOutcomeNumber renders a metric value with its unit ("4.6 min", "96%", "12").
func formatOutcomeNumber(v float64, unit string) string {
	n := strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
	switch u := strings.TrimSpace(unit); u {
	case "":
		return n
	case "%":
		return n + "%"
	default:
		return n + " " + u
	}
}

func (s *Server) handleEditOutcomeReading(del bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, captain, ok := s.loadOutcome(w, r)
		if !ok {
			return
		}
		if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
			return
		}
		rid := strings.TrimSpace(chi.URLParam(r, "rid"))
		var in protocol.EditOutcomeReadingRequest
		if !del {
			if err := decodeJSON(r, &in); err != nil {
				writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
				return
			}
		}
		at, err := parseReadingTime(in.MeasuredAt, "measuredAt")
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
		edit := db.OutcomeReadingEdit{Value: in.Value, Note: in.Note, At: at, WindowDays: in.WindowDays}
		if in.WindowDays < 0 || in.WindowDays > 3650 {
			writeError(w, http.StatusBadRequest, "validation_error", "windowDays is between 1 and 3650")
			return
		}
		if in.WindowStart != "" || in.WindowEnd != "" || in.SampleSize != nil {
			if in.WindowDays > 0 && in.WindowStart != "" {
				writeError(w, http.StatusBadRequest, "validation_error", "give the window as --days or as --window-start/--window-end, not both")
				return
			}
			ws, err := parseReadingTime(in.WindowStart, "windowStart")
			if err != nil {
				writeError(w, http.StatusBadRequest, "validation_error", err.Error())
				return
			}
			we, err := parseReadingTime(in.WindowEnd, "windowEnd")
			if err != nil {
				writeError(w, http.StatusBadRequest, "validation_error", err.Error())
				return
			}
			if (ws == nil) != (we == nil) {
				writeError(w, http.StatusBadRequest, "validation_error", "give both --window-start and --window-end")
				return
			}
			if ws != nil && !we.After(*ws) {
				writeError(w, http.StatusBadRequest, "validation_error", "the window ends before it starts")
				return
			}
			edit.Window = &db.ReadingWindow{Start: ws, End: we, SampleSize: in.SampleSize}
		}
		rd, err := s.db.EditOutcomeReading(r.Context(), st.Outcome.ID, rid, edit, del)
		if err != nil {
			writeOutcomeError(w, err, "reading not found")
			return
		}
		kind := "reading_edited"
		if del {
			kind = "reading_deleted"
		}
		var data map[string]any
		if !del {
			data = map[string]any{"readingId": rd.ID, "value": rd.Value, "conformance": rd.Conformance}
			if rd.OffReason != "" {
				data["offReason"] = rd.OffReason
			}
		}
		_ = s.db.AddOutcomeEvent(s.issueActorContext(r), st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{Kind: kind, Data: data})
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyTargetTransition(s.issueActorContext(r), r, after.Outcome)
		}
		s.respondOutcome(w, r, st.Outcome.ID, &captain, nil)
	}
}

// handleSetOutcomeTasks replaces the task plan. The plan is a flow of the captain: the first
// call creates it (title = the outcome), later calls reshape it. Once running, a plan change from
// the captain goes through a flow proposal the owner accepts (the old plan keeps running).
// normalizeOutcomeTasks validates every task BEFORE anything is written (a bad cost must not leave
// a half-written plan) and stores keys the way flow steps do (NormalizeFlowStepKey, falling back to
// the title), so a task's effect and cost always find their step. Duplicate keys are refused.
func normalizeOutcomeTasks(tasks []protocol.OutcomeTask) ([]db.FlowStepInput, []protocol.FlowStepSpec, error) {
	steps := make([]db.FlowStepInput, 0, len(tasks))
	specs := make([]protocol.FlowStepSpec, 0, len(tasks))
	seen := map[string]bool{}
	for i := range tasks {
		t := &tasks[i]
		t.Title = strings.TrimSpace(t.Title)
		if t.Title == "" {
			return nil, nil, errors.New("every task needs a title")
		}
		key := db.NormalizeFlowStepKey(t.Key)
		if key == "" {
			key = db.NormalizeFlowStepKey(t.Title)
		}
		if key == "" {
			key = fmt.Sprintf("task-%d", i+1)
		}
		if seen[key] {
			return nil, nil, fmt.Errorf("two tasks share the key %q", key)
		}
		seen[key] = true
		t.Key = key
		if math.IsNaN(t.CostUSD) || math.IsInf(t.CostUSD, 0) || t.CostUSD < 0 || t.CostUSD > 1_000_000 {
			return nil, nil, fmt.Errorf("task %q: cost is between $0 and $1,000,000", t.Title)
		}
		if len(t.Effect) > 200 {
			return nil, nil, fmt.Errorf("task %q: keep the effect short", t.Title)
		}
		steps = append(steps, db.FlowStepInput{Key: key, Title: t.Title})
		specs = append(specs, protocol.FlowStepSpec{Key: key, Title: t.Title})
	}
	// Dependencies (TON-182): `after` names other tasks of this plan by key (or title). Unknown
	// keys and self-references are refused; the flow layer rejects cycles. Every step states its
	// edges (HasAfter), so re-planning can also remove one.
	for i := range tasks {
		var after []string
		for _, raw := range tasks[i].After {
			k := db.NormalizeFlowStepKey(raw)
			if k == "" {
				continue
			}
			if !seen[k] {
				return nil, nil, fmt.Errorf("task %q: --after %q is not a task of this plan", tasks[i].Title, raw)
			}
			if k == tasks[i].Key {
				return nil, nil, fmt.Errorf("task %q can't depend on itself", tasks[i].Title)
			}
			after = append(after, k)
		}
		tasks[i].After = after
		steps[i].After, steps[i].HasAfter = after, true
		specs[i].After = after
	}
	return steps, specs, nil
}

func (s *Server) handleSetOutcomeTasks(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	role, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain)
	if !ok {
		return
	}
	var in protocol.SetOutcomeTasksRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	o := st.Outcome
	if protocol.IsClosedOutcome(o.Status) {
		writeError(w, http.StatusConflict, "outcome_closed", o.Code+" is closed")
		return
	}
	if len(in.Tasks) == 0 || len(in.Tasks) > 30 {
		writeError(w, http.StatusBadRequest, "validation_error", "a plan has 1 to 30 tasks")
		return
	}
	ctx := s.issueActorContext(r)
	steps, specs, err := normalizeOutcomeTasks(in.Tasks)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	running := protocol.MayStartCrewWork(o.Status) || protocol.IsPausedOutcome(o.Status)
	switch {
	case st.FlowID == "":
		f, err := s.db.CreateFlow(ctx, db.NewFlow{
			WorkspaceID: o.WorkspaceID, CaptainID: o.CaptainID, Title: o.Title,
			Summary: "Plan for " + o.Code + ": " + o.Metric, RequestText: o.Goal, Steps: steps,
		})
		if err != nil {
			writeOutcomeError(w, err, "create plan failed")
			return
		}
		fid := f.ID
		if err := s.db.UpdateOutcome(ctx, o.ID, db.OutcomeUpdate{FlowID: &fid, Events: []db.OutcomeEventInput{{Kind: "tasks_set", Summary: f.Code}}}); err != nil {
			writeOutcomeError(w, err, "outcome not found")
			return
		}
		s.broadcastFlowChanged(r, f.ID)
	case running && role != outcomeRoleManager:
		summary := firstNonEmpty(in.Summary, "Plan change for "+o.Code)
		spec := protocol.ApplyFlowSpecRequest{Steps: specs, Prune: true}
		if _, err := s.db.CreateFlowProposal(ctx, st.FlowID, protocol.CreateFlowProposalRequest{
			Kind: "other", Summary: summary, Spec: &spec,
		}); err != nil {
			writeOutcomeError(w, err, "plan change failed")
			return
		}
		_ = s.db.AddOutcomeEvent(ctx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "plan_change", Summary: summary})
		s.broadcastFlowChanged(r, st.FlowID)
	default:
		if err := s.db.ApplyFlowSpec(ctx, st.FlowID, nil, nil, steps, true); err != nil {
			writeOutcomeError(w, err, "update plan failed")
			return
		}
		_ = s.db.AddOutcomeEvent(ctx, o.ID, o.WorkspaceID, db.OutcomeEventInput{Kind: "tasks_set"})
		s.broadcastFlowChanged(r, st.FlowID)
	}
	if err := s.db.SetOutcomeTaskMeta(ctx, o.ID, in.Tasks, !running || role == outcomeRoleManager); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	s.respondOutcome(w, r, o.ID, &captain, nil)
}

func (s *Server) handleLinkOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleCaptain); !ok {
		return
	}
	var in protocol.LinkOutcomeRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	wsID := s.callerWorkspaceID(r)
	threadID, issueID := "", ""
	summary := ""
	if ref := strings.TrimSpace(in.Thread); ref != "" {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, ref)
		if err != nil || !s.canAccessThread(auth.FromContext(r.Context()), th) {
			writeError(w, http.StatusBadRequest, "validation_error", "thread "+ref+" not found")
			return
		}
		threadID = th.ID
		summary = firstNonEmpty(th.Code, th.ID)
	}
	if ref := strings.TrimSpace(in.Issue); ref != "" {
		iss, err := s.db.GetIssue(r.Context(), wsID, ref)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "issue "+ref+" not found")
			return
		}
		issueID = iss.ID
		summary = iss.Code
	}
	if err := s.db.LinkOutcome(r.Context(), st.Outcome.ID, threadID, issueID, "linked", in.Unlink); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	kind := "linked"
	if in.Unlink {
		kind = "unlinked"
	}
	_ = s.db.AddOutcomeEvent(s.issueActorContext(r), st.Outcome.ID, st.Outcome.WorkspaceID, db.OutcomeEventInput{
		Kind: kind, Summary: summary, Data: map[string]any{"threadId": threadID, "issueId": issueID},
	})
	if in.Unlink {
		// Spend may have dropped below the total: withdraw a stale automatic top-up request and
		// resume a budget pause (TON-185).
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyOutcomeBudget(r.Context(), after)
		}
	}
	s.respondOutcome(w, r, st.Outcome.ID, &captain, nil)
}

func (s *Server) handleDeleteOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok {
		return
	}
	s.removeOutcomeCheck(r.Context(), st.Outcome)
	if err := s.db.DeleteOutcome(r.Context(), st.Outcome.ID); err != nil {
		writeOutcomeError(w, err, "outcome not found")
		return
	}
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{WorkspaceID: st.Outcome.WorkspaceID, Type: "outcome.deleted", OutcomeID: st.Outcome.ID}
		if ev.ScopeToThread(captain) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

/* -------------------------------------------------------------------------- */
/* Crew gate, auto-link, wakes, checks                                          */
/* -------------------------------------------------------------------------- */

// outcomeCrewGate refuses crew work for an outcome that may not spend: a captain whose open
// outcome is proposed, scoping, awaiting approval or paused on budget may still start threads
// for other things, but not ones linked to the outcome's plan. Returns "" when allowed.
func (s *Server) outcomeCrewGate(ctx context.Context, captainID, flowRef string) string {
	if s.db == nil || captainID == "" {
		return ""
	}
	st, err := s.db.GetOpenOutcomeForCaptain(ctx, captainID)
	if err != nil {
		return ""
	}
	if strings.TrimSpace(flowRef) == "" || st.FlowID == "" {
		return ""
	}
	if f, err := s.db.GetFlow(ctx, st.Outcome.WorkspaceID, flowRef); err != nil || f.ID != st.FlowID {
		return ""
	}
	switch st.Outcome.Status {
	case protocol.OutcomeScoping, protocol.OutcomeAwaitingApproval:
		return st.Outcome.Code + " has no approved budget yet: measure and plan only, then `ton outcomes budget " + st.Outcome.Code + " request <usd>` and wait for the owner"
	case protocol.OutcomePausedBudget:
		return st.Outcome.Code + " is paused (budget used up): ask for more with `ton outcomes budget " + st.Outcome.Code + " request <usd>` and wait for the owner"
	case protocol.OutcomePaused:
		return st.Outcome.Code + " is paused by the owner: no crew work for it until they resume it"
	}
	return ""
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
// reading and leaves the next step to its judgment. Migration 053 rewrote older prompts to this.
//
// TON-192: it also says to measure exactly as the outcome's definition says, with the window and
// sample, and to say so rather than record a number when that isn't possible. Migration 055
// rewrote the TON-179 prompts to this.
func OutcomeCheckPrompt(o protocol.Outcome) string {
	return "Outcome check for " + o.Code + " (" + o.Metric + "): measure exactly as the outcome's definition says " +
		"(window, statistic, population; `ton outcomes show " + o.Code + "`) and record it with its window and sample size: " +
		"`ton outcomes measure " + o.Code + " <value> --window-start <t> --window-end <t> --n <n> --note '<how>'`. " +
		"If you can't measure it that way, say so instead of recording a number. Then decide what, if anything, to do next."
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
		o.Budget, _ = s.outcomeBudgetNow(ctx, st, time.Now())
		out = append(out, o)
	}
	return out, nil
}
