package api

import "net/http"

// turnTokenMayReadSharedContext handles GET/HEAD allowlist checks for Captain Drive, Captain
// Memory, and Sandbox Preview routes (the handlers enforce workspace, thread, and visibility boundaries).
func turnTokenMayReadSharedContext(seg []string) bool {
	if seg[0] == "drive" && len(seg) >= 3 && seg[1] != "" {
		return true
	}
	if seg[0] == "captains" && (len(seg) == 3 || len(seg) == 4) && seg[1] != "" && seg[2] == "memory" {
		return true
	}
	if seg[0] == "previews" && (len(seg) == 1 || (len(seg) == 2 && seg[1] != "") || (len(seg) == 3 && seg[1] != "" && seg[2] == "status")) {
		return true
	}
	return false
}

// turnTokenMayWriteSharedContext handles write allowlist checks for Captain Drive, Captain
// Memory, and Sandbox Preview routes:
//   - Drive/Memory: captain, integration threads, and crew with DriveAccess may write to their own
//     captain; PATCH/DELETE on memory entries additionally enforce per-entry ownership in the handler.
//   - Sandbox Previews (TON-253): POST /api/previews (agent-only expose, pinned to turn thread) and
//     DELETE /api/previews/{id} (handler restricts to own/controlled thread). POST /api/previews/{id}/wake
//     is NEVER permitted for turn tokens (owner-only).
func turnTokenMayWriteSharedContext(method string, seg []string, sc TurnScope) bool {
	if seg[0] == "drive" && len(seg) >= 3 && seg[1] != "" && sc.driveAccess(seg[1]) {
		return method == http.MethodPost || method == http.MethodPut || method == http.MethodDelete
	}
	if (seg[0] == "captains" || seg[0] == "bots") && (len(seg) == 3 || len(seg) == 4) && seg[1] != "" && seg[2] == "memory" && sc.driveAccess(seg[1]) {
		return method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete
	}
	if seg[0] == "previews" && len(seg) == 1 && method == http.MethodPost {
		return true
	}
	if seg[0] == "previews" && len(seg) == 2 && seg[1] != "" && method == http.MethodDelete {
		return true
	}
	return false
}
