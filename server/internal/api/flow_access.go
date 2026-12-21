package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type flowForbiddenError struct{ msg string }

func (e *flowForbiddenError) Error() string { return e.msg }

func writeFlowError(w http.ResponseWriter, err error, notFound string) {
	var fb *flowForbiddenError
	if errors.As(err, &fb) {
		writeError(w, http.StatusForbidden, "forbidden", fb.msg)
		return
	}
	if db.IsFlowValidationError(err) {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	handleDBError(w, err, notFound)
}

// flowEvent builds a realtime WorkspaceEvent for a flow scoped to whoever can see its captain
// (TON-255): a private captain's flows reach only its creator and editors. Returns (_, false) when
// the captain cannot be loaded or its audience is empty; never falls back to workspace-wide delivery.
func (s *Server) flowEvent(ctx context.Context, evType, workspaceID, captainID, flowID string, flow *protocol.Flow) (protocol.WorkspaceEvent, bool) {
	ev := protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        evType,
		FlowID:      flowID,
	}
	if captainID == "" && flow != nil {
		captainID = flow.CaptainID
	}
	if s.db == nil || strings.TrimSpace(captainID) == "" {
		return ev, false
	}
	captain, err := s.db.GetThread(ctx, captainID)
	if err != nil {
		return ev, false
	}
	if !ev.ScopeToThread(captain) {
		return ev, false
	}
	if evType != "flow.deleted" && flow != nil {
		// A linked issue can have a smaller audience than its Flow. Send an
		// invalidation and let each viewer fetch their own step metadata.
		for _, step := range flow.Steps {
			if step.Issue != nil {
				return ev, true
			}
		}
		cp := *flow
		if ev.OnlyUserIDs == nil {
			// Workspace-wide event: strip any references to private threads so their titles/status
			// never broadcast to members who cannot view them.
			cp = s.redactPrivateFlowRefsForBroadcast(ctx, cp)
		}
		ev.Flow = &cp
	}
	return ev, true
}

func (s *Server) broadcastFlowEvent(evType, workspaceID, captainID, flowID string, flow *protocol.Flow) {
	if s.realtimeHub == nil {
		return
	}
	if ev, ok := s.flowEvent(context.Background(), evType, workspaceID, captainID, flowID, flow); ok {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// broadcastSettledFlow pushes a flow ton618 settled after an issue change (TON-350).
func (s *Server) broadcastSettledFlow(flowID string, _ db.FlowSettleResult) {
	if s.realtimeHub == nil || s.db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if f, err := s.db.GetFlowByID(ctx, flowID); err == nil {
		s.broadcastFlowEvent("flow.updated", f.WorkspaceID, f.CaptainID, f.ID, &f)
	}
}

// actingThread is the agent thread behind the request (turn token's thread, or the CLI's
// acting-thread header for local-owner agents); "" for people.
func (s *Server) actingThread(r *http.Request) (protocol.Thread, bool) {
	p := auth.FromContext(r.Context())
	id := ""
	switch {
	case p.Kind == auth.PrincipalTurn && p.ThreadID != "":
		id = p.ThreadID
	case p.Kind == auth.PrincipalLocalOwner:
		id = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if id == "" || s.db == nil {
		return protocol.Thread{}, false
	}
	th, err := s.db.GetThread(r.Context(), id)
	if err != nil {
		return protocol.Thread{}, false
	}
	if p.Kind == auth.PrincipalTurn && !s.inCallerWorkspace(p, th.WorkspaceID) {
		return protocol.Thread{}, false
	}
	return th, true
}

// isFlowAgent reports whether r comes from an agent (turn token, local acting-thread CLI, or
// signed-in CLI acting as an agent thread). Agents cannot delete flows or directly edit/approve
// running outcome plan flows.
func (s *Server) isFlowAgent(r *http.Request) bool {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		return true
	}
	if _, isAgent := s.actingThread(r); isAgent {
		return true
	}
	return s.issueActor(r).Kind != protocol.IssueActorUser
}

// captainOf returns the captain an agent thread works for (itself when it is one).
func captainOf(th protocol.Thread) string {
	switch {
	case th.IsCaptain:
		return th.ID
	case th.IntegrationBotID != "":
		return th.IntegrationBotID
	default:
		return th.CaptainID
	}
}

// flowRole is how the caller relates to a flow: people who may write the flow's captain
// (canWriteThread) and the captain itself (and its integration threads) shape the plan; crew of
// that captain may only propose changes and note progress on their own step; everyone else only
// reads (or gets 404 when the captain is private).
type flowRole int

const (
	flowRoleNone flowRole = iota
	flowRoleCrew
	flowRoleCaptain
)

func (s *Server) flowRoleOf(r *http.Request, flow protocol.Flow, captain protocol.Thread) (flowRole, protocol.Thread) {
	if th, ok := s.actingThread(r); ok {
		switch {
		case th.ID == flow.CaptainID || (th.IntegrationBotID != "" && th.IntegrationBotID == flow.CaptainID):
			return flowRoleCaptain, th
		case th.CaptainID == flow.CaptainID:
			return flowRoleCrew, th
		default:
			return flowRoleNone, th
		}
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		return flowRoleNone, protocol.Thread{}
	}
	if s.canWriteThread(r.Context(), p, captain) {
		return flowRoleCaptain, protocol.Thread{}
	}
	return flowRoleNone, protocol.Thread{}
}

func (s *Server) mayEditFlow(r *http.Request, flow protocol.Flow, captain protocol.Thread) bool {
	role, _ := s.flowRoleOf(r, flow, captain)
	return role == flowRoleCaptain
}

// runningOutcomePlanFlow reports whether flowID is the task plan of a running, paused, or closed
// outcome whose plan changes require owner approval rather than direct agent edits or self-approval.
func (s *Server) runningOutcomePlanFlow(ctx context.Context, flowID string) (string, bool, error) {
	if s.db == nil || strings.TrimSpace(flowID) == "" {
		return "", false, nil
	}
	code, status, found, err := s.db.GetOutcomeForFlow(ctx, flowID)
	if err != nil || !found {
		return "", false, err
	}
	locked := protocol.MayStartCrewWork(status) || protocol.IsPausedOutcome(status) || protocol.IsClosedOutcome(status)
	return code, locked, nil
}

// denyLockedOutcomePlanForAgent rejects agent attempts to directly mutate or self-approve proposals
// on a running/paused/closed outcome's plan flow (TON-255). Returns true when the response was
// already written and the caller must abort.
func (s *Server) denyLockedOutcomePlanForAgent(w http.ResponseWriter, r *http.Request, flowID string) bool {
	if !s.isFlowAgent(r) {
		return false
	}
	code, locked, err := s.runningOutcomePlanFlow(r.Context(), flowID)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return true
	}
	if !locked {
		return false
	}
	s.auditDenied(r, auth.FromContext(r.Context()), "agent attempted to mutate running outcome plan flow "+flowID)
	writeError(w, http.StatusForbidden, "forbidden", "plan changes on outcome "+code+" require owner approval; agents cannot directly edit or self-approve its plan flow")
	return true
}

func (s *Server) loadFlowWithCaptain(w http.ResponseWriter, r *http.Request) (protocol.Flow, protocol.Thread, bool) {
	ref := strings.TrimSpace(chi.URLParam(r, "id"))
	f, err := s.db.GetFlow(r.Context(), s.callerWorkspaceID(r), ref)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return protocol.Flow{}, protocol.Thread{}, false
	}
	captain, err := s.db.GetThread(r.Context(), f.CaptainID)
	if err != nil || !captain.IsCaptain || !s.canAccessThread(auth.FromContext(r.Context()), captain) {
		writeError(w, http.StatusNotFound, "not_found", "flow not found")
		return protocol.Flow{}, protocol.Thread{}, false
	}
	return f, captain, true
}

func (s *Server) loadEditableFlow(w http.ResponseWriter, r *http.Request) (protocol.Flow, protocol.Thread, bool) {
	f, captain, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return f, captain, false
	}
	if !s.mayEditFlow(r, f, captain) {
		msg := "only " + f.Code + "'s captain or an editor may change the plan"
		if role, _ := s.flowRoleOf(r, f, captain); role == flowRoleCrew {
			msg += "; crew propose instead: `ton flows propose " + f.Code + " '<what and why>'`"
		}
		s.auditDenied(r, auth.FromContext(r.Context()), "unauthorized flow edit "+f.ID)
		writeError(w, http.StatusForbidden, "forbidden", msg)
		return protocol.Flow{}, protocol.Thread{}, false
	}
	if s.denyLockedOutcomePlanForAgent(w, r, f.ID) {
		return protocol.Flow{}, protocol.Thread{}, false
	}
	return f, captain, true
}

// resolveFlowSteps turns step specs into stored inputs: issue/thread refs (id or code) become
// ids; "-" (clear) passes through. Every referenced issue and thread is access-checked.
func (s *Server) resolveFlowSteps(r *http.Request, wsID string, specs []protocol.FlowStepSpec, hasAfter bool, captain protocol.Thread) ([]db.FlowStepInput, error) {
	out := make([]db.FlowStepInput, 0, len(specs))
	for _, sp := range specs {
		in := db.FlowStepInput{
			Key:      sp.Key,
			Title:    sp.Title,
			After:    sp.After,
			HasAfter: hasAfter || sp.After != nil,
			Status:   sp.Status,
			Note:     sp.Note,
			HasNote:  sp.Note != "",
		}
		if in.Key == "" {
			in.Key = db.NormalizeFlowStepKey(sp.Title)
		}
		var err error
		if in.IssueID, err = s.resolveFlowIssue(r, wsID, sp.Issue); err != nil {
			return nil, err
		}
		if in.ThreadID, err = s.resolveFlowThread(r, wsID, sp.Thread, captain); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, nil
}

func (s *Server) resolveFlowIssue(r *http.Request, wsID, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "-" {
		return ref, nil
	}
	ctx := r.Context()
	iss, err := s.db.GetIssue(ctx, wsID, ref)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", &db.FlowValidationError{Msg: "issue " + ref + " not found"}
		}
		return "", err
	}
	if !s.canAccessIssue(ctx, auth.FromContext(ctx), iss) {
		return "", &db.FlowValidationError{Msg: "issue " + ref + " not found"}
	}
	return iss.ID, nil
}

func (s *Server) resolveFlowThread(r *http.Request, wsID, ref string, captain protocol.Thread) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "-" {
		return ref, nil
	}
	ctx := r.Context()
	p := auth.FromContext(ctx)
	th, err := s.db.GetThreadByIDOrCode(ctx, wsID, ref)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", &db.FlowValidationError{Msg: "thread " + ref + " not found"}
		}
		return "", err
	}
	if !s.canAccessThread(p, th) {
		return "", &db.FlowValidationError{Msg: "thread " + ref + " not found"}
	}
	if th.ID != captain.ID && th.CaptainID != captain.ID && !s.canWriteThread(ctx, writerPrincipal(r), th) {
		return "", &flowForbiddenError{msg: readOnlyMessage}
	}
	return th.ID, nil
}

func (s *Server) flowListVisibilityFilter(r *http.Request, f *db.FlowFilter) {
	p := auth.FromContext(r.Context())
	f.EnforceVisibility = true
	f.ViewerUserID = s.principalUserID(p)
	if p.Kind == auth.PrincipalTurn {
		f.ViewerThreadID = strings.TrimSpace(p.ThreadID)
	}
}

func (s *Server) filterAccessibleFlows(ctx context.Context, p auth.Principal, flows []protocol.Flow) []protocol.Flow {
	if len(flows) == 0 || s.db == nil {
		if flows == nil {
			return []protocol.Flow{}
		}
		return flows
	}
	capIDs := make([]string, 0, len(flows))
	seen := make(map[string]bool, len(flows))
	for _, f := range flows {
		if cid := strings.TrimSpace(f.CaptainID); cid != "" && !seen[cid] {
			seen[cid] = true
			capIDs = append(capIDs, cid)
		}
	}
	loaded, err := s.db.ListThreadsByIDs(ctx, capIDs)
	if err != nil {
		return []protocol.Flow{}
	}
	byID := make(map[string]protocol.Thread, len(loaded))
	for _, th := range loaded {
		byID[th.ID] = th
	}
	out := make([]protocol.Flow, 0, len(flows))
	for _, f := range flows {
		capTh, ok := byID[f.CaptainID]
		if !ok || !capTh.IsCaptain || !s.canAccessThread(p, capTh) {
			continue
		}
		out = append(out, f)
	}
	s.redactInaccessibleFlowRefs(ctx, p, out)
	return out
}

func (s *Server) redactInaccessibleFlow(ctx context.Context, p auth.Principal, f *protocol.Flow) {
	if f == nil {
		return
	}
	batch := []protocol.Flow{*f}
	s.redactInaccessibleFlowRefs(ctx, p, batch)
	*f = batch[0]
}

// redactInaccessibleFlowRefs strips step thread, assignee, and request-thread metadata for any
// thread the caller cannot access (defense in depth against legacy links or visibility changes).
func (s *Server) redactInaccessibleFlowRefs(ctx context.Context, p auth.Principal, flows []protocol.Flow) {
	if len(flows) == 0 || s.db == nil {
		return
	}
	ids := collectFlowThreadIDs(flows)
	if len(ids) == 0 {
		return
	}
	loaded, err := s.db.ListThreadsByIDs(ctx, ids)
	byID := make(map[string]protocol.Thread, len(loaded))
	if err == nil {
		for _, th := range loaded {
			byID[th.ID] = th
		}
	}
	allow := func(id string) bool {
		if id == "" {
			return true
		}
		th, ok := byID[id]
		return ok && s.canAccessThread(p, th)
	}
	for i := range flows {
		applyFlowThreadRedaction(&flows[i], allow)
	}
}

func (s *Server) redactPrivateFlowRefsForBroadcast(ctx context.Context, f protocol.Flow) protocol.Flow {
	if s.db == nil {
		return f
	}
	ids := collectFlowThreadIDs([]protocol.Flow{f})
	if len(ids) == 0 {
		return f
	}
	loaded, err := s.db.ListThreadsByIDs(ctx, ids)
	byID := make(map[string]protocol.Thread, len(loaded))
	if err == nil {
		for _, th := range loaded {
			byID[th.ID] = th
		}
	}
	steps := make([]protocol.FlowStep, len(f.Steps))
	copy(steps, f.Steps)
	for i := range steps {
		if steps[i].Issue != nil {
			iss := *steps[i].Issue
			steps[i].Issue = &iss
		}
	}
	f.Steps = steps
	allow := func(id string) bool {
		if id == "" {
			return true
		}
		th, ok := byID[id]
		return ok && th.Visibility != "private"
	}
	applyFlowThreadRedaction(&f, allow)
	return f
}

func collectFlowThreadIDs(flows []protocol.Flow) []string {
	seen := make(map[string]bool)
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, f := range flows {
		add(f.Request.ThreadID)
		for _, st := range f.Steps {
			if st.Thread != nil {
				add(st.Thread.ID)
			}
			if st.Issue != nil && st.Issue.Assignee != nil {
				add(st.Issue.Assignee.ID)
			}
		}
	}
	return ids
}

func applyFlowThreadRedaction(f *protocol.Flow, allow func(id string) bool) {
	if f.Request.ThreadID != "" && !allow(f.Request.ThreadID) {
		f.Request = protocol.FlowRequest{}
	}
	for j := range f.Steps {
		if f.Steps[j].Thread != nil && !allow(f.Steps[j].Thread.ID) {
			f.Steps[j].Thread = nil
		}
		if f.Steps[j].Issue != nil && f.Steps[j].Issue.Assignee != nil && !allow(f.Steps[j].Issue.Assignee.ID) {
			f.Steps[j].Issue.Assignee = nil
		}
	}
}
