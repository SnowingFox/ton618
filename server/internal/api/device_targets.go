package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Device targets (TON-89): a paired or enrolled device has its own execution target
// `tgt-<node id>`. A personal device belongs to the person who added it, so its target is
// listed, used and probed only by them (admins included only when the device is shared).

// targetUsableBy reports whether p may see and use tgt. Only device targets are restricted.
func (s *Server) targetUsableBy(ctx context.Context, p auth.Principal, tgt protocol.ExecutionTarget) bool {
	if s.db == nil || tgt.MachineID != "" || !strings.HasPrefix(tgt.ID, "tgt-") || tgt.ID != db.DeviceTargetID(tgt.NodeID) {
		return true
	}
	n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
	if err != nil {
		return true // not a paired device (e.g. a seeded workspace target)
	}
	if n.RevokedAt != nil {
		return false
	}
	if n.Access == deviceAccessShared || n.OwnerUserID == "" {
		return true
	}
	uid := p.UserID
	if uid == "" && p.Kind == auth.PrincipalLocalOwner {
		uid = s.userID
	}
	return uid != "" && uid == n.OwnerUserID
}

// callerMayUseTarget is targetUsableBy for the request's principal; unknown ids pass (the
// handler reports them).
func (s *Server) callerMayUseTarget(r *http.Request, targetID string) bool {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" || s.db == nil {
		return true
	}
	tgt, err := s.db.GetTarget(r.Context(), targetID)
	if err != nil {
		return true
	}
	return s.targetUsableBy(r.Context(), auth.FromContext(r.Context()), tgt)
}

// callerMayAccessTarget is canAccessTarget for the request's principal: the target must be in
// the caller's workspace and, when it is a personal device, theirs. Unknown ids pass (the
// handler reports them as 404).
func (s *Server) callerMayAccessTarget(r *http.Request, targetID string) bool {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" || s.db == nil {
		return true
	}
	tgt, err := s.db.GetTarget(r.Context(), targetID)
	if err != nil {
		return true
	}
	return s.canAccessTarget(r.Context(), auth.FromContext(r.Context()), tgt)
}

// requireUsableTarget guards /api/targets/{id}/*: another workspace's target and someone
// else's personal device are 404 (TON-104: the per-handler workspace checks were incomplete).
func (s *Server) requireUsableTarget(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.callerMayAccessTarget(r, chi.URLParam(r, "id")) {
			writeError(w, http.StatusNotFound, "not_found", "target not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// visibleTargets drops device targets the caller may not use and reports each device
// target's live state from its node (it has no probe of its own until someone probes it).
func (s *Server) visibleTargets(ctx context.Context, p auth.Principal, items []protocol.ExecutionTarget) []protocol.ExecutionTarget {
	out := make([]protocol.ExecutionTarget, 0, len(items))
	for _, t := range items {
		if !s.targetUsableBy(ctx, p, t) {
			continue
		}
		if t.MachineID == "" && t.ID == db.DeviceTargetID(t.NodeID) && s.nodeHub != nil {
			if _, online := s.nodeHub.GetNode(t.NodeID); online {
				if t.Status == protocol.TargetStatusUnknown || t.Status == protocol.TargetStatusOffline {
					t.Status = protocol.TargetStatusOnline
					t.Error = ""
				}
			} else {
				t.Status = protocol.TargetStatusOffline
			}
		}
		out = append(out, t)
	}
	return out
}
