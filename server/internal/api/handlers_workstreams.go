package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Workstreams (TON-228): team captains. A workstream is a captain thread with CaptainKind
// "workstream" on the workspace cloud target. Its members are its creator and editors (TON-116
// sharing), it is private to them when the workspace allows private threads, and every member's
// message makes it answer (queued while another member's turn runs).

// maxWorkstreamGoal caps the goal text (it is also the first message).
const maxWorkstreamGoal = 8000

// cloudOnlyThread reports whether th must stay on Cloud machines: a workstream, or crew of one.
func (s *Server) cloudOnlyThread(ctx context.Context, th protocol.Thread) bool {
	if protocol.IsWorkstream(th) {
		return true
	}
	if cid := strings.TrimSpace(th.CaptainID); cid != "" && s.db != nil {
		if bot, err := s.db.GetThread(ctx, cid); err == nil && protocol.IsWorkstream(bot) {
			return true
		}
	}
	return false
}

// loadWorkstream loads workstream {id} the caller may see (404 otherwise, also for captains
// that aren't workstreams).
func (s *Server) loadWorkstream(w http.ResponseWriter, r *http.Request) (protocol.Thread, bool) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return protocol.Thread{}, false
	}
	if !protocol.IsWorkstream(th) {
		writeError(w, http.StatusNotFound, "not_found", "workstream not found")
		return protocol.Thread{}, false
	}
	return th, true
}

// workstreamMembers resolves th's members to names and avatars, the owner first. Members who
// are no longer in the workspace are left out.
func (s *Server) workstreamMembers(ctx context.Context, th protocol.Thread) []protocol.WorkstreamMember {
	ids := protocol.WorkstreamMemberIDs(th)
	out := make([]protocol.WorkstreamMember, 0, len(ids))
	if s.db == nil {
		return out
	}
	rows, err := s.db.ListWorkspaceMembers(ctx, th.WorkspaceID)
	if err != nil {
		return out
	}
	byID := make(map[string]db.WorkspaceMemberRow, len(rows))
	for _, m := range rows {
		byID[m.UserID] = m
	}
	last, _ := s.db.LastMessageTimes(ctx, th.ID)
	for _, id := range ids {
		m, ok := byID[id]
		if !ok {
			// Single-user local mode has no workspace member rows: show the creator anyway.
			if id != th.CreatedByUserID {
				continue
			}
			out = append(out, protocol.WorkstreamMember{UserID: id, Name: "You", Owner: true, LastMessageAt: last[id]})
			continue
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = strings.TrimSpace(m.Email)
		}
		out = append(out, protocol.WorkstreamMember{
			UserID:        id,
			Name:          name,
			Email:         m.Email,
			AvatarURL:     m.AvatarURL,
			Owner:         id == th.CreatedByUserID,
			LastMessageAt: last[id],
		})
	}
	return out
}

func (s *Server) workstreamCard(ctx context.Context, th protocol.Thread, viewer string) protocol.WorkstreamCard {
	return protocol.WorkstreamCard{
		CaptainCard: s.buildCaptainCard(ctx, th, viewer),
		Members:     s.workstreamMembers(ctx, th),
	}
}

func workstreamGoal(th protocol.Thread) string {
	if th.BotConfig != nil && th.BotConfig.Workstream != nil {
		return th.BotConfig.Workstream.Goal
	}
	return ""
}

// handleListWorkstreams: GET /api/workstreams, the workstreams the caller can see.
func (s *Server) handleListWorkstreams(w http.ResponseWriter, r *http.Request) {
	summary, err := s.BuildFleetSummaryForViewer(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "list workstreams failed")
		return
	}
	out := make([]protocol.WorkstreamCard, 0)
	for _, c := range summary.Captains {
		if !protocol.IsWorkstream(c.Thread) || c.Archived {
			continue
		}
		out = append(out, protocol.WorkstreamCard{CaptainCard: c, Members: s.workstreamMembers(r.Context(), c.Thread)})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGetWorkstream: GET /api/workstreams/{id}.
func (s *Server) handleGetWorkstream(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.workstreamDetail(r, th))
}

func (s *Server) workstreamDetail(r *http.Request, th protocol.Thread) protocol.WorkstreamDetail {
	ctx := r.Context()
	d := protocol.WorkstreamDetail{
		WorkstreamCard:   s.workstreamCard(ctx, th, s.callerUserID(r)),
		Goal:             workstreamGoal(th),
		CanManageMembers: s.canManageThreadSharing(auth.FromContext(ctx), th),
		CloudAvailable:   s.cloudEnabled(),
	}
	if s.workstreamChat != nil {
		d.Chat = s.workstreamChat(ctx, th)
	}
	return d
}

// WorkstreamChatFunc reports a workstream's bound chat group (TON-229 seam). Nil = no chat
// connectors on this server (the Overview hides its Chat card).
type WorkstreamChatFunc func(ctx context.Context, th protocol.Thread) *protocol.WorkstreamChatBinding

// SetWorkstreamChat installs the chat-binding reporter (TON-229).
func (s *Server) SetWorkstreamChat(fn WorkstreamChatFunc) { s.workstreamChat = fn }

type createWorkstreamInput struct {
	Name          string                  `json:"name"`
	Avatar        *protocol.CaptainAvatar `json:"avatar"`
	Goal          string                  `json:"goal"`
	Template      string                  `json:"template"`
	MemberUserIDs []string                `json:"memberUserIds"`
	ProjectID     string                  `json:"projectId"`
	Harness       protocol.HarnessID      `json:"harness"`
	ModelKey      string                  `json:"modelKey"`
	RouteID       string                  `json:"routeId"`
	Effort        protocol.EffortLevel    `json:"effort"`
	// AgentModel is the crew's model; nil = the same as the orchestrator.
	AgentModel *struct {
		Harness  protocol.HarnessID   `json:"harness"`
		ModelKey string               `json:"modelKey"`
		RouteID  string               `json:"routeId"`
		Effort   protocol.EffortLevel `json:"effort"`
	} `json:"agentModel"`
}

// handleCreateWorkstream: POST /api/workstreams. Creates the team captain on the workspace
// cloud target with its members, then sends the goal as the creator's first message.
func (s *Server) handleCreateWorkstream(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p.Kind == auth.PrincipalTurn {
		// People create workstreams; an agent can't put others in a room with it.
		writeError(w, http.StatusForbidden, "forbidden", "workstreams are created by people")
		return
	}
	var in createWorkstreamInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	goal := strings.TrimSpace(in.Goal)
	switch {
	case name == "":
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	case len([]rune(name)) > 80:
		writeError(w, http.StatusBadRequest, "validation_error", "name is at most 80 characters")
		return
	case goal == "":
		writeError(w, http.StatusBadRequest, "validation_error", "goal is required: say what this workstream should get done")
		return
	case len(goal) > maxWorkstreamGoal:
		writeError(w, http.StatusBadRequest, "validation_error", "goal is too long")
		return
	}
	template := strings.TrimSpace(in.Template)
	if template == "" {
		template = "custom"
	}
	if template != "custom" {
		writeError(w, http.StatusBadRequest, "validation_error", "only the custom template is available")
		return
	}
	// Workstreams run only on Cloud machines: without Cloud there is nowhere to run.
	if !s.cloudEnabled() {
		writeError(w, http.StatusConflict, protocol.CloudErrUnavailable, "Cloud is off on this server. Workstreams run only on Cloud machines.")
		return
	}
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	// Members are workspace members; the creator is implied.
	probe := protocol.Thread{WorkspaceID: wsID, CreatedByUserID: uid}
	members, status, code, msg := s.validateThreadEditors(ctx, probe, in.MemberUserIDs)
	if status != 0 {
		writeError(w, status, code, msg)
		return
	}

	harnessID := in.Harness
	modelKey, routeID := strings.TrimSpace(in.ModelKey), strings.TrimSpace(in.RouteID)
	if strings.TrimSpace(in.ProjectID) != "" {
		if proj, err := s.db.GetProject(ctx, in.ProjectID); err == nil {
			if harnessID == "" {
				harnessID = proj.DefaultHarness
			}
			if modelKey == "" {
				modelKey, routeID = proj.DefaultModelKey, proj.DefaultRouteID
			}
		}
	}
	if harnessID == "" {
		harnessID = protocol.HarnessID(s.cfg.DefaultHarness)
		if harnessID == "" {
			harnessID = protocol.HarnessClaudeCode
		}
	}
	effort := in.Effort
	if effort == "" {
		effort = protocol.EffortHigh
	}
	if !s.refuseOfficialOff(w, routeID, modelKey) {
		return
	}
	modelKey, routeID = s.dropOfficialDefault(modelKey, routeID)
	if !s.refuseForeignPersonalRoute(w, r, wsID, routeID) || !s.refuseIncompatibleModel(w, r, harnessID, routeID, modelKey) {
		return
	}
	cfg := &protocol.BotConfig{
		ChatLayout: protocol.ChatLayoutChat,
		Workstream: &protocol.WorkstreamConfig{Goal: goal, Template: template},
	}
	if am := in.AgentModel; am != nil {
		cfg.CrewHarness = am.Harness
		cfg.CrewModelKey = strings.TrimSpace(am.ModelKey)
		cfg.CrewRouteID = strings.TrimSpace(am.RouteID)
		cfg.CrewEffort = am.Effort
		if cfg.CrewHarness == "" {
			cfg.CrewHarness = harnessID
		}
		if !s.refuseForeignPersonalRoute(w, r, wsID, cfg.CrewRouteID) || !s.refuseIncompatibleModel(w, r, cfg.CrewHarness, cfg.CrewRouteID, cfg.CrewModelKey) {
			return
		}
	}

	targetID, ok := s.cloudTargetFor(ctx, w, r, wsID)
	if !ok {
		return
	}
	visibility := "workspace"
	if ws, err := s.db.GetWorkspace(ctx, wsID); err == nil && ws.AllowPrivateThreads {
		visibility = "private"
	}
	botID := uuid.NewString()
	desc := collapseGoal(goal)
	// The home lives in the sandbox; the first turn creates it there (seeded from the snapshot
	// afterwards). The captain's cwd is left to the cloud turn (its sandbox workspace).
	branch := ""
	if strings.TrimSpace(in.ProjectID) != "" {
		branch = s.cloudThreadBranch(ctx, strings.TrimSpace(in.ProjectID), "", name)
	}
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		ID:                 botID,
		WorkspaceID:        wsID,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		TargetID:           targetID,
		CreatedByUserID:    uid,
		Visibility:         visibility,
		EditorUserIDs:      members,
		Branch:             branch,
		Title:              name,
		TitleSource:        "user",
		Harness:            harnessID,
		ModelKey:           modelKey,
		RouteID:            routeID,
		Effort:             effort,
		PermissionMode:     harness.NormalizePermissionMode(""),
		Status:             protocol.ThreadStatusIdle,
		IsCaptain:          true,
		CaptainKind:        protocol.CaptainKindWorkstream,
		CaptainDescription: desc,
		CaptainAvatar:      in.Avatar,
		BotConfig:          cfg,
	})
	if err != nil {
		handleDBError(w, err, "create workstream failed")
		return
	}
	if s.realtimeHub != nil {
		cp := created
		ev := protocol.WorkspaceEvent{WorkspaceID: wsID, Type: "thread.created", ThreadID: created.ID, Thread: &cp}
		if ev.ScopeToThread(created) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	// The goal is the creator's first message. If it can't start now (a route the cloud can't
	// use, a quota), the workstream still exists and the error comes back, so the person sees why
	// and can fix it and resend from the chat (the goal is in the Overview).
	if s.coordinator != nil {
		if _, err := s.coordinator.StartTurn(ctx, created.ID, turn.StartTurnInput{Message: goal, UserID: uid}); err != nil {
			log.Printf("workstream %s: first turn not started: %v", created.ID, err)
			writeJSON(w, http.StatusCreated, struct {
				protocol.WorkstreamDetail
				StartError string `json:"startError"`
			}{s.workstreamDetail(r, created), err.Error()})
			return
		}
		if fresh, err := s.db.GetThread(ctx, created.ID); err == nil {
			created = fresh
		}
	}
	writeJSON(w, http.StatusCreated, s.workstreamDetail(r, created))
}

// collapseGoal is the captain description shown in lists: the goal's first line, capped.
func collapseGoal(goal string) string {
	line := strings.TrimSpace(strings.SplitN(goal, "\n", 2)[0])
	if r := []rune(line); len(r) > 200 {
		line = string(r[:200]) + "…"
	}
	return line
}

// handleSetWorkstreamMembers: PUT /api/workstreams/{id}/members {userIds}. The creator and
// workspace owners/admins manage members. Removed members lose access at once: their queued
// messages are dropped and their sockets re-checked.
func (s *Server) handleSetWorkstreamMembers(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.canManageThreadSharing(auth.FromContext(ctx), th) {
		writeError(w, http.StatusForbidden, "owner_only", "Only the workstream's owner (or a workspace admin) can change its members.")
		return
	}
	var in struct {
		UserIDs []string `json:"userIds"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	editors, status, code, msg := s.validateThreadEditors(ctx, th, in.UserIDs)
	if status != 0 {
		writeError(w, status, code, msg)
		return
	}
	updated, err := s.applyWorkstreamMembers(ctx, th, editors)
	if err != nil {
		handleDBError(w, err, "update members failed")
		return
	}
	writeJSON(w, http.StatusOK, s.workstreamDetail(r, updated))
}

// handleLeaveWorkstream: DELETE /api/workstreams/{id}/members/me. A member leaves; the owner
// can't (they archive or hand it over instead).
func (s *Server) handleLeaveWorkstream(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	uid := s.callerUserID(r)
	if uid == "" || uid == th.CreatedByUserID {
		writeError(w, http.StatusBadRequest, "validation_error", "the owner can't leave their workstream; archive it instead")
		return
	}
	if !isThreadEditor(th, uid) {
		writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamNotMember, "you are not a member of this workstream")
		return
	}
	next := make([]string, 0, len(th.EditorUserIDs))
	for _, id := range th.EditorUserIDs {
		if id != uid {
			next = append(next, id)
		}
	}
	if _, err := s.applyWorkstreamMembers(ctx, th, next); err != nil {
		handleDBError(w, err, "leave failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// applyWorkstreamMembers stores the new editor list of a workstream and its crew, drops removed
// members' queued messages and cuts their live access (events, sockets, turn input).
func (s *Server) applyWorkstreamMembers(ctx context.Context, th protocol.Thread, editors []string) (protocol.Thread, error) {
	before := th
	updated, err := s.db.SetThreadEditors(ctx, th.ID, editors)
	if err != nil {
		return protocol.Thread{}, err
	}
	removed := removedMembers(before, updated)
	// Crew of the workstream share its sharing (they were created with its editors).
	if crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: th.WorkspaceID, CaptainID: th.ID, AllVisibility: true, Limit: 500}); err == nil {
		for _, c := range crew {
			next := crewEditorsAfter(c, updated, removed)
			if sameStrings(next, c.EditorUserIDs) {
				continue
			}
			if cu, err := s.db.SetThreadEditors(ctx, c.ID, next); err == nil {
				s.notifyLostThreadAccess(c, cu)
				s.broadcastThreadUpdated(cu)
			}
		}
	}
	if err := s.db.SyncSideThreadSharing(ctx, updated); err != nil {
		log.Printf("workstream %s: sync side thread sharing: %v", updated.ID, err)
	}
	queueChanged := false
	for _, uid := range removed {
		if ids, err := s.db.DeleteUserQueuedMessages(ctx, th.WorkspaceID, th.ID, uid); err == nil && len(ids) > 0 {
			queueChanged = true
		}
		// Crew a removed member started stay the team's work: they move to the owner, so the
		// removed person loses access to them too.
		if moved, err := s.db.ReassignCrewCreator(ctx, th.ID, uid, updated.CreatedByUserID); err == nil {
			for _, c := range moved {
				s.broadcastThreadUpdated(c)
				if s.realtimeHub != nil {
					go s.realtimeHub.ReauthorizeThread(c.ID)
				}
			}
		} else {
			log.Printf("workstream %s: hand over crew of %s: %v", th.ID, uid, err)
		}
	}
	s.broadcastThreadUpdated(updated)
	s.notifyLostThreadAccess(before, updated)
	if queueChanged && s.coordinator != nil {
		s.coordinator.NotifyQueueChanged(ctx, th.ID)
	}
	return updated, nil
}

// removedMembers are the members of before that after no longer has.
func removedMembers(before, after protocol.Thread) []string {
	keep := map[string]bool{}
	for _, id := range protocol.WorkstreamMemberIDs(after) {
		keep[id] = true
	}
	var out []string
	for _, id := range protocol.WorkstreamMemberIDs(before) {
		if !keep[id] {
			out = append(out, id)
		}
	}
	return out
}

// crewEditorsAfter is a crew thread's editor list after its workstream's members changed: the
// workstream's members (minus the crew's own creator), without anyone removed.
func crewEditorsAfter(crew, ws protocol.Thread, removed []string) []string {
	gone := map[string]bool{}
	for _, id := range removed {
		gone[id] = true
	}
	out := make([]string, 0, len(ws.EditorUserIDs)+1)
	seen := map[string]bool{strings.TrimSpace(crew.CreatedByUserID): true}
	for _, id := range protocol.WorkstreamMemberIDs(ws) {
		if id == "" || seen[id] || gone[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// handleUpdateWorkstreamGoal: PATCH /api/workstreams/{id} {goal}. Members change the goal; the
// captain hears about it on its next turn through its description and setup.
func (s *Server) handleUpdateWorkstream(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadWorkstream(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.canWriteThread(ctx, writerPrincipal(r), th) {
		writeReadOnly(w)
		return
	}
	if auth.FromContext(ctx).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "the goal is the members' call; ask them to change it")
		return
	}
	var in struct {
		Goal *string `json:"goal"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Goal == nil {
		writeJSON(w, http.StatusOK, s.workstreamDetail(r, th))
		return
	}
	goal := strings.TrimSpace(*in.Goal)
	if goal == "" || len(goal) > maxWorkstreamGoal {
		writeError(w, http.StatusBadRequest, "validation_error", "goal is required (at most 8000 characters)")
		return
	}
	// A narrow update: a live turn's session id and status are never written back (TON-228).
	updated, err := s.db.SetWorkstreamGoal(ctx, th.ID, goal, collapseGoal(goal))
	if err != nil {
		handleDBError(w, err, "update workstream failed")
		return
	}
	s.broadcastThreadUpdated(updated)
	writeJSON(w, http.StatusOK, s.workstreamDetail(r, updated))
}

// handleWithdrawQueued: DELETE /api/threads/{id}/queue/{queuedId}. The sender withdraws their
// queued message; the workstream's owner and workspace admins may remove anyone's.
func (s *Server) handleWithdrawQueued(w http.ResponseWriter, r *http.Request) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	if s.coordinator == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "turns are not available")
		return
	}
	ctx := r.Context()
	sender := s.callerUserID(r)
	if s.canManageThreadSharing(auth.FromContext(ctx), th) {
		sender = "" // moderation: any message
	} else if !s.canWriteThread(ctx, writerPrincipal(r), th) {
		writeReadOnly(w)
		return
	}
	removed, err := s.coordinator.WithdrawQueued(ctx, th.ID, strings.TrimSpace(chi.URLParam(r, "queuedId")), sender)
	if err != nil {
		if errors.Is(err, turn.ErrQueueUnavailable) {
			writeError(w, http.StatusNotFound, "not_found", "nothing is queued here")
			return
		}
		writeError(w, http.StatusInternalServerError, "withdraw_failed", err.Error())
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, "not_found", "that message was already sent or withdrawn")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// dropMemberWorkstreamState runs when someone leaves the workspace (TON-105 path): their queued
// workstream messages are dropped, and the queues they were in are re-broadcast.
func (s *Server) dropMemberWorkstreamState(ctx context.Context, workspaceID, userID string) {
	if s.db == nil {
		return
	}
	ids, err := s.db.DeleteUserQueuedMessages(ctx, workspaceID, "", userID)
	if err != nil || s.coordinator == nil {
		return
	}
	for _, id := range ids {
		s.coordinator.NotifyQueueChanged(ctx, id)
	}
}

// removeFromWorkstreams takes userID out of every workstream of workspaceID they were invited
// to (they left the workspace). Workstreams they own stay theirs; admins archive them.
func (s *Server) removeFromWorkstreams(ctx context.Context, workspaceID, userID string) {
	if s.db == nil {
		return
	}
	ids, err := s.db.ListWorkstreamIDsForMember(ctx, workspaceID, userID)
	if err != nil {
		return
	}
	for _, id := range ids {
		th, err := s.db.GetThread(ctx, id)
		if err != nil || !isThreadEditor(th, userID) {
			continue
		}
		next := make([]string, 0, len(th.EditorUserIDs))
		for _, e := range th.EditorUserIDs {
			if e != userID {
				next = append(next, e)
			}
		}
		if _, err := s.applyWorkstreamMembers(ctx, th, next); err != nil {
			log.Printf("workstream %s: remove departed member: %v", id, err)
		}
	}
}

// workstreamPeople is the coordinator's view of a workstream's members (names for the preamble
// and the "[from <name>]" line).
func (s *Server) workstreamPeople(ctx context.Context, th protocol.Thread) []turn.WorkstreamPerson {
	members := s.workstreamMembers(ctx, th)
	out := make([]turn.WorkstreamPerson, 0, len(members))
	for _, m := range members {
		out = append(out, turn.WorkstreamPerson{UserID: m.UserID, Name: m.Name, Owner: m.Owner})
	}
	return out
}
