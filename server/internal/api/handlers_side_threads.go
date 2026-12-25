package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Side threads (TON-163). A side thread is a real thread opened beside another one (its parent)
// to ask a question or explore without derailing it:
//   - it runs on the parent's machine, target and working directory (worktree included), with
//     the parent's harness (locked); model and effort are its own;
//   - its first turn starts with the parent's conversation (TON-141 carry-over);
//   - every turn is read-only: the harness runs in its read-only mode whatever the client sends
//     (turn.Coordinator forces it), so it never changes the parent's checkout;
//   - it is shared like its parent (viewers of the parent read it, writers of the parent send);
//   - its turns act as their sender (TON-107), with the sender's own model route.
// Side threads appear only in the parent's side panel; thread lists leave them out.

// maxSideThreadsPerParent bounds side threads of one parent (a client loop can't fill the table).
const maxSideThreadsPerParent = 200

// handleListSideThreads: GET /api/threads/{id}/side-threads — the parent's side threads, newest
// activity first, for whoever may see the parent.
func (s *Server) handleListSideThreads(w http.ResponseWriter, r *http.Request) {
	parentID := strings.TrimSpace(chi.URLParam(r, "id"))
	parent, ok := s.loadAccessibleThread(w, r, parentID)
	if !ok {
		return
	}
	list, err := s.db.ListThreads(r.Context(), db.ThreadFilter{
		WorkspaceID:     parent.WorkspaceID,
		AllVisibility:   true, // access follows the parent, checked above
		ParentThreadID:  parent.ID,
		IncludeArchived: true,
		Limit:           maxSideThreadsPerParent,
	})
	if err != nil {
		handleDBError(w, err, "list side threads failed")
		return
	}
	if s.coordinator != nil {
		for i := range list {
			if s.coordinator.IsTurnActive(list[i].ID) && list[i].Status == protocol.ThreadStatusIdle {
				list[i].Status = protocol.ThreadStatusRunning
			}
		}
	}
	writeJSON(w, http.StatusOK, s.threadsForViewer(r, list))
}

// handleCreateSideThread: POST /api/threads/{id}/side-threads — open a side thread of thread
// {id}, optionally with its first message (and attachments). Only writers of the parent may.
func (s *Server) handleCreateSideThread(w http.ResponseWriter, r *http.Request) {
	parentID := strings.TrimSpace(chi.URLParam(r, "id"))
	parent, ok := s.loadWritableRunnableThread(w, r, parentID)
	if !ok {
		return
	}
	var in struct {
		Message     string                    `json:"message"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
		ModelKey    string                    `json:"modelKey"`
		RouteID     string                    `json:"routeId"`
		Effort      protocol.EffortLevel      `json:"effort"`
		// Harness may be sent by older clients; it must be the parent's (locked).
		Harness protocol.HarnessID `json:"harness"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	created, status, code, msg := s.createSideThread(r.Context(), r, parent, sideThreadInput{
		ModelKey: in.ModelKey, RouteID: in.RouteID, Effort: in.Effort, Harness: in.Harness,
	})
	if status != 0 {
		writeError(w, status, code, msg)
		return
	}
	if strings.TrimSpace(in.Message) != "" || len(in.Attachments) > 0 {
		atts, st, c, m := s.resolveUploadedAttachments(r.Context(), r, created.ID, in.Attachments)
		if st != 0 {
			writeError(w, st, c, m)
			return
		}
		if err := harness.ValidateAttachments(atts); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
			return
		}
		_, callerUserID := s.machineWorkspace(r)
		if _, err := s.coordinator.StartOrHold(r.Context(), created.ID, turn.StartTurnInput{
			Message:     in.Message,
			Attachments: atts,
			UserID:      callerUserID,
			CausedBy:    s.causedBy(r),
		}); err != nil {
			switch {
			case errors.Is(err, turn.ErrSenderNotDeviceOwner):
				writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			case errors.Is(err, turn.ErrParentThreadUnavailable):
				writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
			default:
				writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
			}
			return
		}
		if refreshed, err := s.db.GetThread(r.Context(), created.ID); err == nil {
			created = refreshed
		}
	}
	writeJSON(w, http.StatusCreated, created)
}

type sideThreadInput struct {
	ModelKey string
	RouteID  string
	Effort   protocol.EffortLevel
	Harness  protocol.HarnessID
}

// createSideThread stores a new side thread of parent for the caller. The harness, machine,
// target, project, working directory, branch, worktree and sharing come from the parent; the
// model (with its route) and effort default to the parent's and may be the caller's own pick.
func (s *Server) createSideThread(ctx context.Context, r *http.Request, parent protocol.Thread, in sideThreadInput) (protocol.Thread, int, string, string) {
	if strings.TrimSpace(parent.ParentThreadID) != "" {
		return protocol.Thread{}, http.StatusBadRequest, "side_thread_nested", "open side threads from the main thread"
	}
	if in.Harness != "" && in.Harness != parent.Harness {
		return protocol.Thread{}, http.StatusBadRequest, "side_thread_harness_locked", "a side thread uses its parent thread's agent"
	}
	if s.coordinator == nil {
		return protocol.Thread{}, http.StatusServiceUnavailable, "unavailable", "turns are not available on this server"
	}
	wsID, callerUserID := s.machineWorkspace(r)
	if wsID != parent.WorkspaceID && s.cfg.AuthMode == "jwt" {
		return protocol.Thread{}, http.StatusNotFound, "not_found", "thread not found"
	}
	modelKey, routeID := strings.TrimSpace(in.ModelKey), strings.TrimSpace(in.RouteID)
	if modelKey == "" {
		modelKey, routeID = parent.ModelKey, parent.RouteID
	} else if routeID == "" && modelKey == parent.ModelKey {
		routeID = parent.RouteID
	}
	effort := in.Effort
	if effort == "" {
		effort = parent.Effort
	}
	// A picked route must be the caller's own or shared (TON-107), and the model must run on
	// it with the parent's harness (TON-144).
	if st, code, msg := s.foreignPersonalRouteError(ctx, r, wsID, routeID); st != 0 {
		return protocol.Thread{}, st, code, msg
	}
	if st, code, msg := s.incompatibleModelError(r, parent.Harness, routeID, modelKey); st != 0 {
		return protocol.Thread{}, st, code, msg
	}
	if n, err := s.db.CountSideThreads(ctx, parent.ID); err == nil && n >= maxSideThreadsPerParent {
		return protocol.Thread{}, http.StatusConflict, "side_thread_limit", "this thread has too many side threads; delete some first"
	}

	// Shared like the parent: same visibility; the parent's creator and editors may write it
	// (access checks follow the parent; these columns keep realtime audiences right).
	editors := append([]string{parent.CreatedByUserID}, parent.EditorUserIDs...)
	created, err := s.db.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     parent.WorkspaceID,
		ProjectID:       parent.ProjectID,
		TargetID:        parent.TargetID,
		CreatedByUserID: callerUserID,
		Visibility:      parent.Visibility,
		EditorUserIDs:   editors,
		Cwd:             parent.Cwd,
		Branch:          parent.Branch,
		WorktreePath:    parent.WorktreePath,
		Title:           "New Thread",
		TitleSource:     "default",
		Harness:         parent.Harness,
		ModelKey:        modelKey,
		RouteID:         routeID,
		Effort:          effort,
		PermissionMode:  "bypassPermissions",
		Status:          protocol.ThreadStatusIdle,
		ParentThreadID:  parent.ID,
	})
	if err != nil {
		return protocol.Thread{}, http.StatusInternalServerError, "create_failed", "create side thread failed"
	}
	if mid, err := s.db.GetThreadMachineID(ctx, parent.ID); err == nil && mid != "" {
		_ = s.db.SetThreadMachineID(ctx, created.ID, mid)
	}
	if s.realtimeHub != nil {
		cp := created
		ev := protocol.WorkspaceEvent{
			WorkspaceID: created.WorkspaceID,
			Type:        "thread.created",
			ThreadID:    created.ID,
			Thread:      &cp,
		}
		if ev.ScopeToThread(created) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	return created, 0, "", ""
}
