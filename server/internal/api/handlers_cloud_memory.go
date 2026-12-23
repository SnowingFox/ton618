package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GET /api/cloud/memory: what the caller's own sandboxes use (TON-426). The provider account's numbers go only to the
// server's operator.
func (s *Server) handleCloudMemory(w http.ResponseWriter, r *http.Request) {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "agents can't read this")
		return
	}
	cloud := s.cloudFor(r.Context())
	if cloud == nil {
		writeJSON(w, http.StatusOK, protocol.CloudMemory{Sandboxes: []protocol.CloudMemoryUse{}})
		return
	}
	out, rows, err := cloud.MemoryView(r.Context(), s.callerUserID(r), s.isBillingOperator(r))
	if err != nil {
		handleDBError(w, err, "sandboxes not found")
		return
	}
	for i, row := range rows {
		if !s.mayNameThread(r, p, row) {
			u := &out.Sandboxes[i]
			u.ThreadID, u.ThreadCode, u.ThreadTitle, u.WorkspaceID = "", "", "", ""
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// mayNameThread reports whether the caller could open the sandbox's thread, also in another one of their workspaces. An
// API key stays in its own.
func (s *Server) mayNameThread(r *http.Request, p auth.Principal, row db.CloudSandboxRow) bool {
	th, err := s.db.GetThread(r.Context(), row.ThreadID)
	if err != nil {
		return false
	}
	if !s.inCallerWorkspace(p, th.WorkspaceID) {
		if isPinnedWorkspacePrincipal(p) {
			return false
		}
		if ok, err := s.db.IsWorkspaceMember(r.Context(), th.WorkspaceID, s.callerUserID(r)); err != nil || !ok {
			return false
		}
		p.WorkspaceID = th.WorkspaceID
	}
	return s.canAccessThread(p, th)
}
