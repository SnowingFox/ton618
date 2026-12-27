package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Flows: a captain's drawn plan for one owner request (`ton flows`). Steps link to issues and
// crew threads; their status is derived at read time. Access follows the flow's captain
// (flow_access.go): reads require canAccessThread on the captain; human writes/deletes require
// canWriteThread on the captain; agents may edit only flows of their own captain (and only the
// captain or its integration threads may create flows); running outcome plan flows cannot be
// directly edited or self-approved by agents.

func (s *Server) handleListFlows(w http.ResponseWriter, r *http.Request) {
	wsID := s.callerWorkspaceID(r)
	p := auth.FromContext(r.Context())
	q := r.URL.Query()
	filter := db.FlowFilter{
		WorkspaceID: wsID,
		CaptainID:   strings.TrimSpace(q.Get("captainId")),
		State:       strings.TrimSpace(q.Get("state")),
	}
	if filter.State == "" {
		filter.State = "all"
	}
	if c := filter.CaptainID; c != "" {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, c)
		if err != nil || !th.IsCaptain || !s.canAccessThread(p, th) {
			writeJSON(w, http.StatusOK, []protocol.Flow{})
			return
		}
		filter.CaptainID = th.ID
	}
	if t := strings.TrimSpace(q.Get("threadId")); t != "" {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, t)
		if err != nil || !s.canAccessThread(p, th) {
			writeJSON(w, http.StatusOK, []protocol.Flow{})
			return
		}
		filter.ThreadID = th.ID
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			filter.Limit = n
		}
	}
	s.flowListVisibilityFilter(r, &filter)
	flows, err := s.db.ListFlows(r.Context(), filter)
	if err != nil {
		writeFlowError(w, err, "list flows failed")
		return
	}
	writeJSON(w, http.StatusOK, s.filterAccessibleFlows(r.Context(), p, flows))
}

func (s *Server) handleGetFlow(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return
	}
	events, err := s.db.ListFlowEvents(r.Context(), f.ID)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	s.redactInaccessibleFlow(r.Context(), auth.FromContext(r.Context()), &f)
	writeJSON(w, http.StatusOK, protocol.FlowDetail{Flow: f, Events: events})
}

func (s *Server) handleListFlowEvents(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return
	}
	events, err := s.db.ListFlowEvents(r.Context(), f.ID)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleCreateFlow(w http.ResponseWriter, r *http.Request) {
	var in protocol.CreateFlowRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)
	p := auth.FromContext(r.Context())
	acting, isAgent := s.actingThread(r)

	if p.Kind == auth.PrincipalTurn && !isAgent {
		writeError(w, http.StatusForbidden, "forbidden", "turn token without a thread")
		return
	}
	if isAgent && !acting.IsCaptain && acting.IntegrationBotID == "" {
		writeError(w, http.StatusForbidden, "forbidden", "only a captain (or its owner) may create a flow; crew propose changes on an existing flow")
		return
	}

	captainID := strings.TrimSpace(in.CaptainID)
	if captainID == "" && isAgent {
		captainID = captainOf(acting)
	}
	if captainID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "captainId is required (or run inside a captain thread)")
		return
	}
	captain, err := s.db.GetThreadByIDOrCode(ctx, wsID, captainID)
	if err != nil || !captain.IsCaptain || !s.canAccessThread(p, captain) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}
	if isAgent {
		if captainOf(acting) != captain.ID {
			writeError(w, http.StatusForbidden, "forbidden", "agents may only draw flows for their own captain")
			return
		}
	} else if !s.canWriteThread(r.Context(), p, captain) {
		s.auditDenied(r, p, "read-only captain flow create "+captain.ID)
		writeReadOnly(w)
		return
	}

	nf := db.NewFlow{
		WorkspaceID: captain.WorkspaceID,
		CaptainID:   captain.ID,
		Title:       in.Title,
		Summary:     in.Summary,
		RequestText: strings.TrimSpace(in.Request),
	}
	if nf.WorkspaceID == "" {
		nf.WorkspaceID = wsID
	}
	// Where the request was said: an explicit accessible thread, else the acting captain /
	// integration thread, else the captain's main chat.
	reqThread := captain
	if ref := strings.TrimSpace(in.RequestThread); ref != "" {
		th, err := s.db.GetThreadByIDOrCode(ctx, wsID, ref)
		if err != nil || !s.canAccessThread(p, th) {
			writeError(w, http.StatusNotFound, "not_found", "request thread not found")
			return
		}
		reqThread = th
	} else if isAgent && (acting.IsCaptain || acting.IntegrationBotID != "") {
		reqThread = acting
	}
	nf.RequestThreadID = reqThread.ID
	if id, idx, msg, at, err := s.db.LatestOwnerTurn(ctx, reqThread.ID, reqThread.IntegrationBotID != ""); err == nil {
		nf.RequestTurnID, nf.RequestTurnIndex, nf.RequestAt = id, idx, &at
		if nf.RequestText == "" {
			nf.RequestText = requestQuote(msg)
		}
	}

	steps, err := s.resolveFlowSteps(r, wsID, in.Steps, true, captain)
	if err != nil {
		writeFlowError(w, err, "create flow failed")
		return
	}
	nf.Steps = steps
	created, err := s.db.CreateFlow(ctx, nf)
	if err != nil {
		writeFlowError(w, err, "create flow failed")
		return
	}
	s.broadcastFlowEvent("flow.created", created.WorkspaceID, created.CaptainID, created.ID, &created)
	s.redactInaccessibleFlow(r.Context(), p, &created)
	writeJSON(w, http.StatusCreated, created)
}

// requestQuote trims a turn's text into a flow's request quote: connector headers and context
// blocks drop, whitespace collapses, long messages are cut at 600 runes.
func requestQuote(msg string) string {
	lines := strings.Split(strings.TrimSpace(msg), "\n")
	var kept []string
	skipping := false
	fenceClose := ""
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		switch {
		case !skipping && strings.HasPrefix(t, "[via ") && strings.HasSuffix(t, "]"):
			continue
		case !skipping && strings.HasPrefix(t, "[recent group messages"):
			skipping = true
			fenceClose = ""
			continue
		case skipping && fenceClose == "" && len(t) >= 3 && strings.Trim(t, "<") == "":
			fenceClose = strings.Repeat(">", len(t))
			continue
		case skipping && fenceClose != "" && t == fenceClose:
			skipping = false
			fenceClose = ""
			continue
		case skipping && fenceClose == "" && (strings.HasPrefix(t, "[/") || t == "[end of context]"):
			skipping = false
			continue
		case skipping:
			continue
		}
		kept = append(kept, ln)
	}
	out := strings.Join(strings.Fields(strings.Join(kept, " ")), " ")
	if r := []rune(out); len(r) > 600 {
		out = strings.TrimSpace(string(r[:600])) + "…"
	}
	return out
}

func (s *Server) respondFlow(w http.ResponseWriter, r *http.Request, flowID string, status int) {
	ctx := r.Context()
	f, err := s.db.GetFlow(ctx, s.callerWorkspaceID(r), flowID)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	s.broadcastFlowEvent("flow.updated", f.WorkspaceID, f.CaptainID, f.ID, &f)
	s.redactInaccessibleFlow(ctx, auth.FromContext(ctx), &f)
	writeJSON(w, status, f)
}

func (s *Server) handleUpdateFlow(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateFlowRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.db.UpdateFlow(s.issueActorContext(r), f.ID, in.Title, in.Summary, in.State); err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	s.respondFlow(w, r, f.ID, http.StatusOK)
}

func (s *Server) handleApplyFlowSpec(w http.ResponseWriter, r *http.Request) {
	f, captain, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.ApplyFlowSpecRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	steps, err := s.resolveFlowSteps(r, f.WorkspaceID, in.Steps, false, captain)
	if err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	if err := s.db.ApplyFlowSpec(ctx, f.ID, in.Title, in.Summary, steps, in.Prune); err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	s.respondFlow(w, r, f.ID, http.StatusOK)
}

func (s *Server) handleAddFlowStep(w http.ResponseWriter, r *http.Request) {
	f, captain, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.AddFlowStepRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	steps, err := s.resolveFlowSteps(r, f.WorkspaceID, []protocol.FlowStepSpec{in.FlowStepSpec}, true, captain)
	if err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	if err := s.db.AddFlowStep(ctx, f.ID, steps[0], in.Before); err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	s.respondFlow(w, r, f.ID, http.StatusCreated)
}

func (s *Server) handleUpdateFlowStep(w http.ResponseWriter, r *http.Request) {
	f, captain, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateFlowStepRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Crew may only note progress on their own step; everything else goes through a proposal.
	if role, th := s.flowRoleOf(r, f, captain); role != flowRoleCaptain {
		key := db.NormalizeFlowStepKey(chi.URLParam(r, "key"))
		ownStep := false
		for _, st := range f.Steps {
			if st.Key == key && st.Thread != nil && st.Thread.ID == th.ID {
				ownStep = true
			}
		}
		noteOnly := in.Note != nil && in.Title == nil && in.Status == nil && in.Issue == nil && in.Thread == nil && in.After == nil && len(in.Before) == 0
		if role != flowRoleCrew || !ownStep || !noteOnly {
			msg := "only " + f.Code + "'s captain or an editor may change the plan"
			if role == flowRoleCrew {
				msg += "; crew may `--note` their own step, and propose everything else: `ton flows propose " + f.Code + " '<what and why>'`"
			}
			writeError(w, http.StatusForbidden, "forbidden", msg)
			return
		}
	}
	if s.denyLockedOutcomePlanForAgent(w, r, f.ID) {
		return
	}
	ctx := s.issueActorContext(r)
	patch := db.StepPatch{Title: in.Title, Status: in.Status, Note: in.Note}
	if in.Issue != nil {
		id, err := s.resolveFlowIssue(r, f.WorkspaceID, *in.Issue)
		if err != nil {
			writeFlowError(w, err, "issue not found")
			return
		}
		if id == "-" {
			id = ""
		}
		patch.IssueID = &id
	}
	if in.Thread != nil {
		id, err := s.resolveFlowThread(r, f.WorkspaceID, *in.Thread, captain)
		if err != nil {
			writeFlowError(w, err, "thread not found")
			return
		}
		if id == "-" {
			id = ""
		}
		patch.ThreadID = &id
	}
	key := chi.URLParam(r, "key")
	if err := s.db.UpdateFlowStep(ctx, f.ID, key, patch, in.After, in.Before); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "step "+key+" not found in "+f.Code)
			return
		}
		writeFlowError(w, err, "flow not found")
		return
	}
	s.respondFlow(w, r, f.ID, http.StatusOK)
}

func (s *Server) handleRemoveFlowStep(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	key := chi.URLParam(r, "key")
	if err := s.db.RemoveFlowStep(s.issueActorContext(r), f.ID, key); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "step "+key+" not found in "+f.Code)
			return
		}
		writeFlowError(w, err, "flow not found")
		return
	}
	s.respondFlow(w, r, f.ID, http.StatusOK)
}

func (s *Server) handleDeleteFlow(w http.ResponseWriter, r *http.Request) {
	f, captain, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return
	}
	if s.isFlowAgent(r) {
		writeError(w, http.StatusForbidden, "forbidden", "agents may close or cancel a flow (`ton flows close`), not delete it")
		return
	}
	p := auth.FromContext(r.Context())
	if !s.canWriteThread(r.Context(), p, captain) {
		s.auditDenied(r, p, "read-only flow delete "+f.ID)
		writeReadOnly(w)
		return
	}
	if s.denyLockedOutcomePlanForAgent(w, r, f.ID) {
		return
	}
	if err := s.db.DeleteFlow(r.Context(), f.ID); err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	s.broadcastFlowEvent("flow.deleted", f.WorkspaceID, f.CaptainID, f.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// linkCrewToFlowStep links a freshly created crew thread (and its issue) to a flow step, adding
// the step when the key is new (except on running outcome plan flows, where agents may only link
// crew to existing approved steps). Best effort: thread creation never fails because of the flow.
func (s *Server) linkCrewToFlowStep(r *http.Request, wsID, flowRef, stepKey string, crew protocol.Thread, issue *protocol.Issue) {
	if crew.IsCaptain || strings.TrimSpace(crew.CaptainID) == "" {
		return
	}
	ctx := s.issueActorContext(r)
	p := auth.FromContext(r.Context())
	f, err := s.db.GetFlow(ctx, wsID, flowRef)
	if err != nil || f.CaptainID != crew.CaptainID {
		return
	}
	captain, err := s.db.GetThread(ctx, f.CaptainID)
	if err != nil || !captain.IsCaptain || !s.canAccessThread(p, captain) || !s.mayEditFlow(r, f, captain) {
		return
	}
	key := db.NormalizeFlowStepKey(stepKey)
	if key == "" {
		key = db.NormalizeFlowStepKey(crew.Title)
	}
	if key == "" {
		return
	}
	threadID := crew.ID
	patch := db.StepPatch{ThreadID: &threadID}
	if issue != nil && s.canAccessIssue(ctx, p, *issue) {
		issueID := issue.ID
		patch.IssueID = &issueID
	}
	exists := false
	for _, st := range f.Steps {
		if st.Key == key {
			exists = true
			break
		}
	}
	if exists {
		err = s.db.UpdateFlowStep(ctx, f.ID, key, patch, nil, nil)
	} else {
		if s.planChangeWaits(r) {
			if _, locked, lErr := s.runningOutcomePlanFlow(ctx, f.ID); lErr != nil || locked {
				return
			}
		}
		title := strings.TrimSpace(crew.Title)
		if title == "" && issue != nil {
			title = issue.Title
		}
		if title == "" {
			title = key
		}
		in := db.FlowStepInput{Key: key, Title: title, ThreadID: crew.ID}
		if issue != nil && s.canAccessIssue(ctx, p, *issue) {
			in.IssueID = issue.ID
		}
		err = s.db.AddFlowStep(ctx, f.ID, in, nil)
	}
	if err != nil {
		return
	}
	if fresh, err := s.db.GetFlow(ctx, wsID, f.ID); err == nil {
		s.broadcastFlowEvent("flow.updated", fresh.WorkspaceID, fresh.CaptainID, fresh.ID, &fresh)
	}
}

func (s *Server) handleCreateFlowProposal(w http.ResponseWriter, r *http.Request) {
	f, captain, ok := s.loadFlowWithCaptain(w, r)
	if !ok {
		return
	}
	if role, _ := s.flowRoleOf(r, f, captain); role == flowRoleNone {
		writeError(w, http.StatusForbidden, "forbidden", "only "+f.Code+"'s captain, its crew or an editor may propose changes")
		return
	}
	var in protocol.CreateFlowProposalRequest
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	p, err := s.db.CreateFlowProposal(s.issueActorContext(r), f.ID, in)
	if err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	s.broadcastFlowChanged(r, f.ID)
	s.wakeCaptainForProposal(r, f, captain, p)
	writeJSON(w, http.StatusCreated, p)
}

// wakeCaptainForProposal tells the captain a crew thread proposed a change, the way a crew
// message would (steers a live turn, else starts one). The owner's own proposals need no wake:
// the owner can accept them directly.
func (s *Server) wakeCaptainForProposal(r *http.Request, f protocol.Flow, captain protocol.Thread, p protocol.FlowProposal) {
	if s.coordinator == nil {
		return
	}
	role, sender := s.flowRoleOf(r, f, captain)
	if role != flowRoleCrew || sender.ID == "" {
		return
	}
	msg := threadMessageHeader(sender) + "\n" +
		"[flow proposal] " + f.Code + " " + f.Title + ": " + p.Summary
	if p.Detail != "" {
		msg += "\n" + p.Detail
	}
	msg += "\nDecide with `ton flows accept " + f.Code + " " + p.ID[:8] + "` or `ton flows decline " + f.Code + " " + p.ID[:8] + "` (`ton flows show " + f.Code + "` first)."
	_, callerUserID := s.machineWorkspace(r)
	cause := s.cause(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.coordinator.Wake(ctx, f.CaptainID, turn.StartTurnInput{
			Message:  msg,
			UserID:   callerUserID,
			AutoWake: true,
			Source: &protocol.MessageSource{
				Kind: protocol.MessageSourceThread, ThreadID: sender.ID,
				ThreadCode: strings.TrimSpace(sender.Code), Title: strings.TrimSpace(sender.Title),
			},
		}.CausedAs(cause), callerUserID)
	}()
}

// handleDecideFlowProposal is POST /api/flows/{id}/proposals/{pid}/accept|decline (captain or owner;
// owner/editor only for running outcome plan flows).
func (s *Server) handleDecideFlowProposal(accept bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, _, ok := s.loadEditableFlow(w, r)
		if !ok {
			return
		}
		pid := strings.TrimSpace(chi.URLParam(r, "pid"))
		for _, cand := range f.Proposals {
			if strings.HasPrefix(cand.ID, pid) && len(pid) >= 6 {
				pid = cand.ID
				break
			}
		}
		p, err := s.db.DecideFlowProposal(s.issueActorContext(r), f.ID, pid, accept)
		if err != nil {
			writeFlowError(w, err, "proposal not found")
			return
		}
		s.broadcastFlowChanged(r, f.ID)
		writeJSON(w, http.StatusOK, p)
	}
}

func (s *Server) broadcastFlowChanged(r *http.Request, flowID string) {
	if f, err := s.db.GetFlow(r.Context(), s.callerWorkspaceID(r), flowID); err == nil {
		s.broadcastFlowEvent("flow.updated", f.WorkspaceID, f.CaptainID, f.ID, &f)
	}
}

// listActiveFlowsForBot feeds the captain preamble's "## Active flows" section (TON-218).
func (s *Server) listActiveFlowsForBot(ctx context.Context, workspaceID, captainID string) ([]protocol.Flow, int, error) {
	if s.db == nil || strings.TrimSpace(captainID) == "" {
		return nil, 0, nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	const activeFlowsLimit = 10
	flows, err := s.db.ListFlows(ctx, db.FlowFilter{
		WorkspaceID: workspaceID,
		CaptainID:   captainID,
		State:       string(protocol.FlowStateActive),
		Limit:       activeFlowsLimit,
	})
	if err != nil {
		return nil, 0, err
	}
	total := len(flows)
	if len(flows) == activeFlowsLimit {
		if n, err := s.db.CountFlows(ctx, workspaceID, captainID, string(protocol.FlowStateActive)); err == nil && n > total {
			total = n
		}
	}
	return flows, total, nil
}
