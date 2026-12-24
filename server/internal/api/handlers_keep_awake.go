package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The switch "Keep awake while agents work" (TON-473). The process that runs the agents holds the Mac awake:
// the local server for its own computer, ton618-daemon for a paired one.

// withKeepAwake shows the switch to the owner of a device that can do it, and to nobody else.
func (s *Server) withKeepAwake(p auth.Principal, n protocol.NodeInfo) protocol.NodeInfo {
	n.KeepAwake = nil
	uid := s.principalUserID(p)
	if (n.Kind == "device" || n.Kind == "embedded") && uid != "" && n.OwnerUserID == uid && node.HasCapability(n, node.CapabilityKeepAwake) {
		on := n.KeepAwakeOn
		n.KeepAwake = &on
	}
	return n
}

// PUT /api/nodes/{nodeId}/keep-awake {on}
func (s *Server) handleSetKeepAwake(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := decodeJSON(r, &in); err != nil || in.On == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "on must be true or false")
		return
	}
	ctx := r.Context()
	n, err := s.db.GetNode(ctx, chi.URLParam(r, "nodeId"))
	if err != nil || !s.canAccessNode(ctx, caller, n) || s.withKeepAwake(caller, s.liveNode(n)).KeepAwake == nil {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return
	}
	stored, err := s.db.SetNodeKeepAwake(ctx, n.ID, caller.UserID, *in.On)
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	go s.SendKeepAwake(stored)
	writeJSON(w, http.StatusOK, s.withKeepAwake(caller, s.liveNode(stored)))
}

// SendKeepAwake tells a connected daemon what is stored for it: after a change and whenever it connects. One at
// a time, each with what is stored then, so the daemon ends up with the last change. Nobody waits for it: a
// device that hangs would hold up the others.
func (s *Server) SendKeepAwake(info protocol.NodeInfo) {
	if s == nil || s.db == nil || s.nodeHub == nil || info.Embedded || !node.HasCapability(info, node.CapabilityKeepAwake) {
		return
	}
	s.keepAwakeMu.Lock()
	defer s.keepAwakeMu.Unlock()
	rt, ok := s.nodeHub.GetNode(info.ID)
	daemon, can := rt.(interface{ SetKeepAwake(on bool) error })
	if !ok || !can {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if n, err := s.db.GetNode(ctx, info.ID); err == nil {
		_ = daemon.SetKeepAwake(n.KeepAwakeOn) // a lost connection gets it with the next one
	}
}
