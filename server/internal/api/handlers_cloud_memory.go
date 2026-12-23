package api

import (
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/auth"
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
	threads := s.threadsForReader(r)
	if threads == nil {
		out.Sandboxes = []protocol.CloudMemoryUse{}
		writeJSON(w, http.StatusOK, out)
		return
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ThreadID
	}
	named, err := threads(r.Context(), ids)
	if err != nil {
		handleDBError(w, err, "threads not found")
		return
	}
	for i := range out.Sandboxes {
		u := &out.Sandboxes[i]
		if _, ok := named[u.ThreadID]; !ok {
			u.ThreadID, u.ThreadCode, u.ThreadTitle, u.WorkspaceID = "", "", "", ""
		}
	}
	writeJSON(w, http.StatusOK, out)
}
