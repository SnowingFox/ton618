package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// endSandboxOnRequest ends a sandbox for the person who asked. When its work can't be saved, the sandbox is
// paused instead, and the error (sandbox.KeptError) tells them why and until when.
func (s *Server) endSandboxOnRequest(ctx context.Context, id string, actor sandbox.Actor) (db.CloudSandboxRow, error) {
	out, err := s.cloud.Kill(ctx, id, actor, protocol.CloudEndRequest)
	var kept *sandbox.KeptError
	if err == nil {
		s.flushSandboxShellSessions(id, "sandbox_ended")
	} else if errors.As(err, &kept) && out.State == protocol.CloudSandboxPaused {
		s.flushSandboxShellSessions(id, "paused")
	}
	return out, err
}

// refuseSandboxLoss stops the deletion of a thread or a captain whose sandbox was used, until the person says
// that the sandbox may go too (?deleteSandbox=true): it can have the only copy of their work (TON-362).
func (s *Server) refuseSandboxLoss(w http.ResponseWriter, r *http.Request, th protocol.Thread) bool {
	if s.cloud == nil || th.ParentThreadID != "" || r.URL.Query().Get("deleteSandbox") == "true" {
		return false
	}
	row, err := s.db.GetLiveThreadSandbox(r.Context(), th.ID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && row.UseCount == 0) {
		return false
	}
	if err != nil {
		handleDBError(w, err, "could not read the thread's sandbox")
		return true
	}
	writeError(w, http.StatusConflict, "sandbox_has_work", "Its cloud sandbox would be deleted too, with all work that isn't pushed. Nothing was deleted")
	return true
}
