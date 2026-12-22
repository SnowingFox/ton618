package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// endSandboxOnRequest ends a sandbox for the person who asked. seen is what they decided about. When its
// work can't be saved, the sandbox is paused instead, and the error (sandbox.KeptError) tells them why and until when.
func (s *Server) endSandboxOnRequest(ctx context.Context, id string, seen protocol.CloudEndSeen, actor sandbox.Actor) (db.CloudSandboxRow, error) {
	out, err := s.cloud.Kill(ctx, id, sandbox.Seen{Disk: db.CloudDiskUse{Ref: seen.Ref, Use: seen.Use}, NoSave: seen.NoSave}, actor, protocol.CloudEndRequest)
	var kept *sandbox.KeptError
	if err == nil {
		s.flushSandboxShellSessions(id, "sandbox_ended")
	} else if errors.As(err, &kept) && out.State == protocol.CloudSandboxPaused {
		s.flushSandboxShellSessions(id, "paused")
	}
	return out, err
}

// writeDisksInUse answers a request that would delete work the person has not decided about: 409 with the exact
// disks and their use counts. The same request with these in it is their decision (TON-362).
func writeDisksInUse(w http.ResponseWriter, message string, disks []db.CloudDiskUse) {
	list := make([]protocol.CloudDiskUse, 0, len(disks))
	for _, d := range disks {
		list = append(list, protocol.CloudDiskUse{Ref: d.Ref, Use: d.Use})
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": "sandbox_has_work", "error": message, "message": message, "details": map[string]any{"disks": list}})
}

// writeCloudActionError answers a pause, wake, extension or end that did not work.
func writeCloudActionError(w http.ResponseWriter, err error) {
	var used *sandbox.DisksInUseError
	if errors.As(err, &used) {
		writeDisksInUse(w, "The sandbox has changed since you looked. Look at it again before you end it", used.Disks)
		return
	}
	status := http.StatusConflict
	var ge *sandbox.GateError
	if errors.As(err, &ge) && (ge.Code == protocol.CloudErrUnavailable || ge.Code == protocol.CloudErrFull) {
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, "cloud_action_failed", err.Error())
}

// confirmedDisks reads ?disks=<ref>:<use>,… of a deletion.
func confirmedDisks(r *http.Request) []db.CloudDiskUse {
	var out []db.CloudDiskUse
	for _, part := range strings.Split(r.URL.Query().Get("disks"), ",") {
		ref, use, ok := strings.Cut(strings.TrimSpace(part), ":")
		if n, err := strconv.ParseInt(use, 10, 64); ok && err == nil {
			out = append(out, db.CloudDiskUse{Ref: ref, Use: n})
		}
	}
	return out
}

// deleteThreadAndSandboxes deletes a thread or a captain with everything that goes with it, and stops what still runs
// there. It has answered the request when it returns false.
func (s *Server) deleteThreadAndSandboxes(w http.ResponseWriter, r *http.Request, th protocol.Thread, missing string) bool {
	confirmed := confirmedDisks(r)
	refused := func(err error) bool {
		var used *db.CloudDisksInUse
		if errors.As(err, &used) {
			writeDisksInUse(w, "Its cloud sandbox would be deleted too, with all work that isn't pushed. Nothing was deleted", used.Disks)
			return true
		}
		if err != nil {
			handleDBError(w, err, missing)
		}
		return err != nil
	}
	if refused(s.db.CheckThreadDeletion(r.Context(), th.ID, confirmed)) {
		return false
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(th.ID) {
		_ = s.coordinator.CancelTurn(r.Context(), th.ID)
	}
	if strings.TrimSpace(th.ParentThreadID) == "" {
		s.cancelSideTurns(r.Context(), th.WorkspaceID, th.ID)
	}
	gone, err := s.db.DeleteThreadTree(r.Context(), th.ID, confirmed)
	if refused(err) {
		return false
	}
	s.cleanupOrphanDriveBlobs(r.Context(), gone.DriveBlobKeys)
	for _, c := range gone.Crew { // a captain's crew would otherwise fall into the owner's thread list
		if s.coordinator != nil && s.coordinator.IsTurnActive(c.ID) {
			_ = s.coordinator.CancelTurn(r.Context(), c.ID)
		}
		s.broadcastThreadUpdated(c)
	}
	if s.cloud != nil && len(gone.Sandboxes) > 0 {
		go s.cloud.EndDeletedThreads(context.WithoutCancel(r.Context()), gone.Sandboxes)
	}
	return true
}
