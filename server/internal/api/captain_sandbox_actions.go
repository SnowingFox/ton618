package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A captain operates the sandboxes of its crew: it looks at them, wakes, pauses and restarts them (TON-430). It never deletes
// one, and never stops a turn: only its person does that.

// captainOfSandbox returns the captain that asks, when every thread that works in the sandbox is its crew. A crew that shares
// a disk always has one captain, but a thread can get another one until its next turn.
func (s *Server) captainOfSandbox(ctx context.Context, p auth.Principal, r db.CloudSandboxRow) (captain protocol.Thread, ok bool, err error) {
	if p.ThreadID == "" || r.WorkspaceID != p.WorkspaceID || r.Kind != string(protocol.CloudSandboxKindThread) || r.ThreadID == "" || r.State.Terminal() {
		return protocol.Thread{}, false, nil
	}
	captain, err = s.db.GetThread(ctx, p.ThreadID)
	if errors.Is(err, db.ErrNotFound) {
		return protocol.Thread{}, false, nil
	}
	if err != nil || !captain.IsCaptain || captain.WorkspaceID != r.WorkspaceID {
		return protocol.Thread{}, false, err
	}
	members, err := s.db.CloudSandboxMembers(ctx, r.ID)
	if err != nil {
		return protocol.Thread{}, false, err
	}
	ids := []string{r.ThreadID}
	for _, m := range members {
		if m.LeftAt == nil && m.ThreadID != r.ThreadID {
			ids = append(ids, m.ThreadID)
		}
	}
	threads, err := s.db.ListThreadsByIDs(ctx, ids)
	if err != nil || len(threads) != len(ids) {
		return protocol.Thread{}, false, err
	}
	sc := s.turnScope(ctx, auth.Principal{Kind: auth.PrincipalTurn, ThreadID: p.ThreadID, WorkspaceID: p.WorkspaceID})
	for _, th := range threads {
		if th.CaptainID != captain.ID || strings.TrimSpace(th.ParentThreadID) != "" || !sc.controls(th.ID) {
			return protocol.Thread{}, false, nil
		}
	}
	return captain, true, nil
}

// handleCaptainSandboxAction is handleCloudSandboxAction for a captain's own turn.
func (s *Server) handleCaptainSandboxAction(w http.ResponseWriter, r *http.Request, action string) {
	ctx, p := r.Context(), auth.FromContext(r.Context())
	if s.cloudFor(ctx) == nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	row, err := s.db.GetCloudSandbox(ctx, strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "sandbox not found")
		return
	}
	captain, ok, err := s.captainOfSandbox(ctx, p, row)
	if err != nil {
		handleDBError(w, err, "sandbox not found")
		return
	}
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "only a captain can do this, and only with the sandboxes of its own crew")
		return
	}
	if !s.crewWorksForThePerson(r) {
		writeError(w, http.StatusForbidden, "forbidden", "a message from outside can't change a sandbox")
		return
	}
	actor := sandbox.Actor{Kind: protocol.CloudActorTurn, ID: captain.ID, Person: firstNonEmpty(s.callerUserID(r), captain.CreatedByUserID)}
	var out db.CloudSandboxRow
	switch action {
	case "pause":
		out, err = s.cloud.Pause(ctx, row.ID, actor, "captain")
	case "resume":
		out, err = s.cloud.Resume(ctx, row.ID, actor)
	case "restart":
		out, err = s.cloud.Restart(ctx, row.ID, actor)
	default:
		writeError(w, http.StatusForbidden, "forbidden", "agents can only pause, wake and restart cloud sandboxes")
		return
	}
	if err != nil {
		if errors.Is(err, db.ErrConflict) {
			writeError(w, http.StatusConflict, "sandbox_busy", "a turn runs in this sandbox, or it is changing its state right now. Wait for that, or cancel the turn first")
			return
		}
		writeCloudActionError(w, err, false)
		return
	}
	if action != "resume" {
		s.flushSandboxShellSessions(row.ID, "paused")
	}
	c := s.cloudCallerOf(r)
	view, err := s.withSharedThreads(ctx, c, out, s.sandboxView(ctx, c.p, out, true, false))
	if err != nil {
		handleDBError(w, err, "sandbox not found")
		return
	}
	writeJSON(w, http.StatusOK, view)
}
