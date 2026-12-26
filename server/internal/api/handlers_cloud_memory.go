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
	threads := s.threadsForReader(r)
	if threads == nil {
		out.Sandboxes = []protocol.CloudMemoryUse{}
		writeJSON(w, http.StatusOK, out)
		return
	}
	members, err := s.db.MembersOfCloudSandboxes(r.Context(), rowIDs(rows))
	if err != nil {
		handleDBError(w, err, "threads not found")
		return
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ThreadID)
		for _, m := range members[row.ID] {
			ids = append(ids, m.ThreadID)
		}
	}
	named, err := threads(r.Context(), ids) // also those in this person's other workspaces
	if err != nil {
		handleDBError(w, err, "threads not found")
		return
	}
	shared, err := s.sharedThreads(r.Context(), rows, func(th protocol.Thread) bool { _, ok := named[th.ID]; return ok })
	if err != nil {
		handleDBError(w, err, "threads not found")
		return
	}
	for i := range out.Sandboxes {
		u := &out.Sandboxes[i]
		u.CloudSharedThreads = shared[u.ID]
		if u.NoThread {
			continue // its person has to know where it is
		}
		th, ok := named[u.ThreadID]
		if u.ProjectID = th.ProjectID; !ok {
			u.ThreadID, u.ThreadCode, u.ThreadTitle, u.WorkspaceID = "", "", "", ""
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func rowIDs(rows []db.CloudSandboxRow) []string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}
