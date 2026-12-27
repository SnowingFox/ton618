package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Outcomes (TON-169): a captain's measurable goal. Who may do what:
//   - read: whoever can see the captain thread (TON-116 view rule);
//   - propose, measure, plan, request budget, propose completion: the captain itself (its turn
//     token or its local `ton` CLI), and people who may write the captain;
//   - Track goal / Dismiss, approve or decline budgets, complete, stop, delete: people only, and
//     only the captain's editors (creator + editors) and workspace admins. Agents never decide.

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

// finishOutcome fills the budget (spend) and the caller's permission on a loaded outcome.
func (s *Server) finishOutcome(r *http.Request, st db.OutcomeState, captain *protocol.Thread) protocol.Outcome {
	o := st.Outcome
	if b, byThread, err := s.outcomeBudgetNow(r.Context(), st, time.Now()); err == nil {
		o.Budget = b
		for i := range o.Links {
			if c, ok := byThread[o.Links[i].ID]; ok {
				o.Links[i].CostUSD = round2(c)
			}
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
	if kt := strings.TrimSpace(q.Get("kickoffTurnId")); kt != "" {
		f.HasKickoffFilter = true
		f.KickoffTurnID = kt
		f.KickoffSteerID = strings.TrimSpace(q.Get("kickoffSteerId"))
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
	// loadOutcome already hydrated all readings (measured_at ASC, created_at ASC) via GetOutcome;
	// reuse them instead of querying outcome_measurements a second time (TON-282).
	readings := st.Outcome.Readings
	if readings == nil {
		readings = []protocol.OutcomeReading{}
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
	if err := decodeText(r, &in); err != nil {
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
	threadID, turnID := "", ""
	if isAgent {
		threadID = acting.ID
		if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn {
			turnID = strings.TrimSpace(p.TurnID)
		}
		if turnID == "" && s.coordinator != nil {
			turnID = strings.TrimSpace(s.coordinator.ActiveTurnID(acting.ID))
		}
	}
	if threadID == "" {
		threadID = captain.ID
	}
	// Bind kickoff strictly to the calling command's exact (thread, turn, steer), never scanning
	// older turns by recency. Retries of the same command return the live outcome idempotently (TON-336).
	var kickoffSource *db.OutcomeKickoffSource
	if isAgent && acting.ID == captain.ID && status == protocol.OutcomeProposed {
		sourceTurnID := turnID
		if reqTurn := strings.TrimSpace(in.KickoffTurnID); reqTurn != "" {
			if sourceTurnID == "" || sourceTurnID == reqTurn {
				sourceTurnID = reqTurn
			} else {
				sourceTurnID = ""
			}
		}
		if sourceTurnID != "" {
			kickoffSource = &db.OutcomeKickoffSource{
				TurnID:  sourceTurnID,
				SteerID: strings.TrimSpace(in.KickoffSteerID),
			}
		}
	}
	st, created, err := s.db.CreateOutcomeIdempotent(ctx, db.NewOutcome{
		WorkspaceID: captain.WorkspaceID, CaptainID: captain.ID, Title: in.Title, Goal: in.Goal,
		Metric: in.Metric, Unit: in.Unit, Direction: in.Direction, Kind: in.Kind, Baseline: in.Baseline, Target: in.Target,
		Cadence: in.Cadence, Status: status,
		SuggestOneTime: in.BudgetOneTimeUSD, SuggestRecurring: in.BudgetRecurringUSD, SuggestPeriod: in.BudgetRecurringPeriod,
		BudgetTiers: in.BudgetTiers, Machine: in.Machine, MachineLabel: in.MachineLabel, Models: in.Models, Proof: in.Proof, Summary: in.Summary,
		ThreadID: threadID, TurnID: turnID, KickoffSource: kickoffSource, IdempotentKickoff: kickoffSource != nil,
	})
	if err != nil {
		writeOutcomeError(w, err, "create outcome failed")
		return
	}
	out := s.finishOutcome(r, st, &captain)
	if !created {
		writeJSON(w, http.StatusOK, out)
		return
	}
	if status == protocol.OutcomeProposed {
		if reqs, err := s.db.ListOutcomeRequests(ctx, st.Outcome.ID); err == nil {
			for _, rq := range reqs {
				if (rq.Kind == "approve" || rq.Kind == "track") && rq.State == "pending" {
					s.emitOutcomeCard(ctx, threadID, st.Outcome, rq)
				}
			}
		}
	} else {
		s.syncOutcomeCheck(ctx, r, st.Outcome, nil)
	}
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
/* Update and delete                                                           */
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
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if protocol.IsClosedOutcome(st.Outcome.Status) {
		writeError(w, http.StatusConflict, "outcome_closed", st.Outcome.Code+" is closed; its history is read-only")
		return
	}
	proposed := s.takeProposedProof(r, st.Outcome, &in)
	if proposed != nil && len(*proposed) > 1000 { // before anything else of this change is stored
		writeError(w, http.StatusBadRequest, "validation_error", "proof is too long (1000 characters at most)")
		return
	}
	waits := s.planChangeWaits(r)
	if in.Metric != nil && waits && st.Outcome.Budget.Approved { // it is in the text of every check too
		if strings.TrimSpace(*in.Metric) != st.Outcome.Metric {
			writeError(w, http.StatusConflict, "goal_approved", "the metric of "+st.Outcome.Code+" is approved and in the text of every check; propose a new outcome for another one")
			return
		}
		in.Metric = nil
	}
	u := db.OutcomeUpdate{Title: in.Title, Goal: in.Goal, Metric: in.Metric, Unit: in.Unit, Direction: in.Direction,
		Kind: in.Kind, Baseline: in.Baseline, Target: in.Target, Cadence: in.Cadence,
		Proof: in.Proof, Machine: in.Machine, MachineLabel: in.MachineLabel, Models: in.Models,
		AllowedStatuses: nonClosedOutcomeStatuses,
		BeforeApproval:  waits && (in.Proof != nil || in.Metric != nil)}
	if in.Machine != nil && in.MachineLabel == nil {
		ml := protocol.FormatOutcomeMachineLabel(*in.Machine)
		u.MachineLabel = &ml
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
	if proposed != nil {
		if err := s.proposeOutcomeProof(r, st.Outcome, captain, *proposed); err != nil {
			writeOutcomeError(w, err, "outcome not found")
			return
		}
	}
	if kindChanged || in.Target != nil || in.Direction != nil {
		// A one-time goal already at its (new) target gets its completion card now.
		if after, err := s.db.GetOutcome(r.Context(), st.Outcome.WorkspaceID, st.Outcome.ID); err == nil {
			s.applyTargetTransition(s.issueActorContext(r), r, after.Outcome)
		}
	}
	s.respondOutcome(w, r, st.Outcome.ID, &captain, func(o protocol.Outcome) {
		if in.Cadence != nil || in.Proof != nil || in.Metric != nil {
			s.syncOutcomeCheck(r.Context(), r, o, &in)
		}
	})
}

func (s *Server) handleDeleteOutcome(w http.ResponseWriter, r *http.Request) {
	st, captain, ok := s.loadOutcome(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireOutcomeRole(w, r, captain, outcomeRoleManager); !ok ||
		!s.requirePerson(w, r, appAction{"delete an outcome", "Stop it", outcomePage(st.Outcome)}) {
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
		cp.Links = nil       // Linked issues and threads may have a smaller audience.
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
