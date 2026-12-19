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

// Flows: a captain's drawn plan for one owner request (`galaxia flows`). Steps link to issues and
// crew threads; their status is derived at read time. Workspace-scoped like issues; agents
// may edit only flows of their own captain (the captain itself, its crew, its integration
// threads); only people may delete.

func (s *Server) broadcastFlowEvent(evType, workspaceID, flowID string, flow *protocol.Flow) {
	if s.realtimeHub == nil {
		return
	}
	var cp *protocol.Flow
	if flow != nil {
		v := *flow
		cp = &v
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        evType,
		FlowID:      flowID,
		Flow:        cp,
	})
}

func writeFlowError(w http.ResponseWriter, err error, notFound string) {
	if db.IsFlowValidationError(err) {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	handleDBError(w, err, notFound)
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
	return th, true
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

// flowRole is how the caller relates to a flow: the owner (a person) and the captain (and its
// integration threads, which act as the captain) shape the plan; crew of that captain may only
// propose changes and note progress on their own step; anyone else may only read.
type flowRole int

const (
	flowRoleNone flowRole = iota
	flowRoleCrew
	flowRoleCaptain
)

func (s *Server) flowRoleOf(r *http.Request, flow protocol.Flow) (flowRole, protocol.Thread) {
	th, ok := s.actingThread(r)
	if !ok {
		if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
			return flowRoleNone, protocol.Thread{}
		}
		return flowRoleCaptain, protocol.Thread{} // the owner
	}
	switch {
	case th.ID == flow.CaptainID || (th.IntegrationBotID != "" && th.IntegrationBotID == flow.CaptainID):
		return flowRoleCaptain, th
	case th.CaptainID == flow.CaptainID:
		return flowRoleCrew, th
	default:
		return flowRoleNone, th
	}
}

func (s *Server) mayEditFlow(r *http.Request, flow protocol.Flow) bool {
	role, _ := s.flowRoleOf(r, flow)
	return role == flowRoleCaptain
}

func (s *Server) loadFlow(w http.ResponseWriter, r *http.Request) (protocol.Flow, bool) {
	ref := strings.TrimSpace(chi.URLParam(r, "id"))
	f, err := s.db.GetFlow(r.Context(), s.callerWorkspaceID(r), ref)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return protocol.Flow{}, false
	}
	return f, true
}

func (s *Server) loadEditableFlow(w http.ResponseWriter, r *http.Request) (protocol.Flow, bool) {
	f, ok := s.loadFlow(w, r)
	if !ok {
		return f, false
	}
	if !s.mayEditFlow(r, f) {
		msg := "only " + f.Code + "'s captain or the owner may change the plan"
		if role, _ := s.flowRoleOf(r, f); role == flowRoleCrew {
			msg += "; crew propose instead: `galaxia flows propose " + f.Code + " '<what and why>'`"
		}
		writeError(w, http.StatusForbidden, "forbidden", msg)
		return protocol.Flow{}, false
	}
	return f, true
}

// resolveFlowSteps turns step specs into stored inputs: issue/thread refs (id or code) become
// ids; "-" (clear) passes through.
func (s *Server) resolveFlowSteps(ctx context.Context, wsID string, specs []protocol.FlowStepSpec, hasAfter bool) ([]db.FlowStepInput, error) {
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
		if in.IssueID, err = s.resolveFlowIssue(ctx, wsID, sp.Issue); err != nil {
			return nil, err
		}
		if in.ThreadID, err = s.resolveFlowThread(ctx, wsID, sp.Thread); err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, nil
}

func (s *Server) resolveFlowIssue(ctx context.Context, wsID, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "-" {
		return ref, nil
	}
	iss, err := s.db.GetIssue(ctx, wsID, ref)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", &db.FlowValidationError{Msg: "issue " + ref + " not found"}
		}
		return "", err
	}
	return iss.ID, nil
}

func (s *Server) resolveFlowThread(ctx context.Context, wsID, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || ref == "-" {
		return ref, nil
	}
	th, err := s.db.GetThreadByIDOrCode(ctx, wsID, ref)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return "", &db.FlowValidationError{Msg: "thread " + ref + " not found"}
		}
		return "", err
	}
	return th.ID, nil
}

func (s *Server) handleListFlows(w http.ResponseWriter, r *http.Request) {
	wsID := s.callerWorkspaceID(r)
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
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, c); err == nil {
			filter.CaptainID = th.ID
		}
	}
	if t := strings.TrimSpace(q.Get("threadId")); t != "" {
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, t); err == nil {
			filter.ThreadID = th.ID
		} else {
			filter.ThreadID = t
		}
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			filter.Limit = n
		}
	}
	flows, err := s.db.ListFlows(r.Context(), filter)
	if err != nil {
		writeFlowError(w, err, "list flows failed")
		return
	}
	writeJSON(w, http.StatusOK, flows)
}

func (s *Server) handleGetFlow(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFlow(w, r)
	if !ok {
		return
	}
	events, err := s.db.ListFlowEvents(r.Context(), f.ID)
	if err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	writeJSON(w, http.StatusOK, protocol.FlowDetail{Flow: f, Events: events})
}

func (s *Server) handleListFlowEvents(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFlow(w, r)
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
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)
	acting, isAgent := s.actingThread(r)

	captainID := strings.TrimSpace(in.CaptainID)
	if captainID == "" && isAgent {
		captainID = captainOf(acting)
	}
	if captainID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "captainId is required (or run inside a captain or crew thread)")
		return
	}
	captain, err := s.db.GetThreadByIDOrCode(ctx, wsID, captainID)
	if err != nil || !captain.IsCaptain {
		writeError(w, http.StatusBadRequest, "validation_error", "captain "+captainID+" not found")
		return
	}
	if isAgent && captainOf(acting) != captain.ID {
		writeError(w, http.StatusForbidden, "forbidden", "agents may only draw flows for their own captain")
		return
	}
	if auth.FromContext(ctx).Kind == auth.PrincipalTurn && !isAgent {
		writeError(w, http.StatusForbidden, "forbidden", "turn token without a thread")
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
	// Where the request was said: an explicit thread, else the acting captain / integration
	// thread (crew quote their captain's chat), else the captain's main chat.
	reqThread := captain
	if ref := strings.TrimSpace(in.RequestThread); ref != "" {
		if th, err := s.db.GetThreadByIDOrCode(ctx, wsID, ref); err == nil {
			reqThread = th
		}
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

	steps, err := s.resolveFlowSteps(ctx, wsID, in.Steps, true)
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
	s.broadcastFlowEvent("flow.created", created.WorkspaceID, created.ID, &created)
	writeJSON(w, http.StatusCreated, created)
}

// requestQuote trims a turn's text into a flow's request quote: connector headers and context
// blocks drop, whitespace collapses, long messages are cut at 600 runes.
func requestQuote(msg string) string {
	lines := strings.Split(strings.TrimSpace(msg), "\n")
	var kept []string
	skipping := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(t, "[via ") && strings.HasSuffix(t, "]"):
			continue
		case strings.HasPrefix(t, "[recent group messages"):
			skipping = true
			continue
		case skipping && strings.HasPrefix(t, "[/"):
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
	s.broadcastFlowEvent("flow.updated", f.WorkspaceID, f.ID, &f)
	writeJSON(w, status, f)
}

func (s *Server) handleUpdateFlow(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateFlowRequest
	if err := decodeJSON(r, &in); err != nil {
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
	f, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.ApplyFlowSpecRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	steps, err := s.resolveFlowSteps(ctx, f.WorkspaceID, in.Steps, false)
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
	f, ok := s.loadEditableFlow(w, r)
	if !ok {
		return
	}
	var in protocol.AddFlowStepRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := s.issueActorContext(r)
	steps, err := s.resolveFlowSteps(ctx, f.WorkspaceID, []protocol.FlowStepSpec{in.FlowStepSpec}, true)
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
	f, ok := s.loadFlow(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateFlowStepRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Crew may only note progress on their own step; everything else goes through a proposal.
	if role, th := s.flowRoleOf(r, f); role != flowRoleCaptain {
		key := db.NormalizeFlowStepKey(chi.URLParam(r, "key"))
		ownStep := false
		for _, st := range f.Steps {
			if st.Key == key && st.Thread != nil && st.Thread.ID == th.ID {
				ownStep = true
			}
		}
		noteOnly := in.Note != nil && in.Title == nil && in.Status == nil && in.Issue == nil && in.Thread == nil && in.After == nil && len(in.Before) == 0
		if role != flowRoleCrew || !ownStep || !noteOnly {
			msg := "only " + f.Code + "'s captain or the owner may change the plan"
			if role == flowRoleCrew {
				msg += "; crew may `--note` their own step, and propose everything else: `galaxia flows propose " + f.Code + " '<what and why>'`"
			}
			writeError(w, http.StatusForbidden, "forbidden", msg)
			return
		}
	}
	ctx := s.issueActorContext(r)
	patch := db.StepPatch{Title: in.Title, Status: in.Status, Note: in.Note}
	if in.Issue != nil {
		id, err := s.resolveFlowIssue(ctx, f.WorkspaceID, *in.Issue)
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
		id, err := s.resolveFlowThread(ctx, f.WorkspaceID, *in.Thread)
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
	f, ok := s.loadEditableFlow(w, r)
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
	f, ok := s.loadFlow(w, r)
	if !ok {
		return
	}
	if _, isAgent := s.actingThread(r); isAgent || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "agents may close or cancel a flow (`galaxia flows close`), not delete it")
		return
	}
	if err := s.db.DeleteFlow(r.Context(), f.ID); err != nil {
		handleDBError(w, err, "flow not found")
		return
	}
	s.broadcastFlowEvent("flow.deleted", f.WorkspaceID, f.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

// linkCrewToFlowStep links a freshly created crew thread (and its issue) to a flow step, adding
// the step when the key is new. Best effort: thread creation never fails because of the flow.
func (s *Server) linkCrewToFlowStep(r *http.Request, wsID, flowRef, stepKey string, crew protocol.Thread, issue *protocol.Issue) {
	ctx := s.issueActorContext(r)
	f, err := s.db.GetFlow(ctx, wsID, flowRef)
	if err != nil || (crew.CaptainID != "" && f.CaptainID != crew.CaptainID) {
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
	if issue != nil {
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
		title := strings.TrimSpace(crew.Title)
		if title == "" && issue != nil {
			title = issue.Title
		}
		if title == "" {
			title = key
		}
		in := db.FlowStepInput{Key: key, Title: title, ThreadID: crew.ID}
		if issue != nil {
			in.IssueID = issue.ID
		}
		err = s.db.AddFlowStep(ctx, f.ID, in, nil)
	}
	if err != nil {
		return
	}
	if fresh, err := s.db.GetFlow(ctx, wsID, f.ID); err == nil {
		s.broadcastFlowEvent("flow.updated", fresh.WorkspaceID, fresh.ID, &fresh)
	}
}

func (s *Server) handleCreateFlowProposal(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFlow(w, r)
	if !ok {
		return
	}
	if role, _ := s.flowRoleOf(r, f); role == flowRoleNone {
		writeError(w, http.StatusForbidden, "forbidden", "only "+f.Code+"'s captain, its crew or the owner may propose changes")
		return
	}
	var in protocol.CreateFlowProposalRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	p, err := s.db.CreateFlowProposal(s.issueActorContext(r), f.ID, in)
	if err != nil {
		writeFlowError(w, err, "flow not found")
		return
	}
	s.broadcastFlowChanged(r, f.ID)
	s.wakeCaptainForProposal(r, f, p)
	writeJSON(w, http.StatusCreated, p)
}

// wakeCaptainForProposal tells the captain a crew thread proposed a change, the way a crew
// message would (steers a live turn, else starts one). The owner's own proposals need no wake:
// the owner can accept them directly.
func (s *Server) wakeCaptainForProposal(r *http.Request, f protocol.Flow, p protocol.FlowProposal) {
	if s.coordinator == nil {
		return
	}
	role, sender := s.flowRoleOf(r, f)
	if role != flowRoleCrew || sender.ID == "" {
		return
	}
	msg := threadMessageHeader(sender) + "\n" +
		"[flow proposal] " + f.Code + " " + f.Title + ": " + p.Summary
	if p.Detail != "" {
		msg += "\n" + p.Detail
	}
	msg += "\nDecide with `galaxia flows accept " + f.Code + " " + p.ID[:8] + "` or `galaxia flows decline " + f.Code + " " + p.ID[:8] + "` (`galaxia flows show " + f.Code + "` first)."
	_, callerUserID := s.machineWorkspace(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.coordinator.SendOrSteer(ctx, f.CaptainID, turn.StartTurnInput{
			Message:  msg,
			UserID:   callerUserID,
			AutoWake: true,
			Source: &protocol.MessageSource{
				Kind: protocol.MessageSourceThread, ThreadID: sender.ID,
				ThreadCode: strings.TrimSpace(sender.Code), Title: strings.TrimSpace(sender.Title),
			},
		})
	}()
}

// handleDecideFlowProposal is POST /api/flows/{id}/proposals/{pid}/accept|decline (captain or owner).
func (s *Server) handleDecideFlowProposal(accept bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, ok := s.loadEditableFlow(w, r)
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
		s.broadcastFlowEvent("flow.updated", f.WorkspaceID, f.ID, &f)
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
