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

// targetUsableBy reports whether p may see and use tgt: a device target only by its owner
// (unless shared), and (TON-114) any other target only when p may use the node it runs on, so
// a target row pointing at another tenant's node or a colleague's personal device is dead.
func (s *Server) targetUsableBy(ctx context.Context, p auth.Principal, tgt protocol.ExecutionTarget) bool {
	if s.db == nil || tgt.MachineID != "" || tgt.Kind == protocol.TargetKindCloud {
		return true // cloud machines and the workspace cloud target belong to the workspace
	}
	if !strings.HasPrefix(tgt.ID, "tgt-") || tgt.ID != db.DeviceTargetID(tgt.NodeID) {
		return s.nodeUsableBy(ctx, p, tgt.NodeID)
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

// nodeUsableBy reports whether p may run things on node nodeID (TON-114).
//   - jwt mode: canAccessNode on its row (its workspace; a personal device only its owner's).
//     An unknown node is refused: every real node is persisted when it registers.
//   - local mode: the one human owns every workspace and the embedded node, so only someone
//     else's personal device is refused; unknown (unpersisted) nodes pass, as before.
func (s *Server) nodeUsableBy(ctx context.Context, p auth.Principal, nodeID string) bool {
	nodeID = strings.TrimSpace(nodeID)
	if s.db == nil || nodeID == "" {
		return true
	}
	n, err := s.db.GetNode(ctx, nodeID)
	if err != nil {
		return s.cfg.AuthMode != "jwt"
	}
	if strings.TrimSpace(n.RevokedAt) != "" {
		return false
	}
	if s.cfg.AuthMode == "jwt" {
		return s.canAccessNode(p, n)
	}
	if (n.Kind == "device" || n.Kind == "ssh") && n.Access != deviceAccessShared && n.OwnerUserID != "" {
		uid := p.UserID
		if uid == "" {
			uid = s.userID
		}
		return uid == n.OwnerUserID
	}
	return true
}

// targetOwnedBy reports whether tgt is p's own: the target of a device p added (personal or
// shared) or of a cloud machine p owns. Everything else is a shared workspace target, whose
// execution settings only admins change (TON-126).
func (s *Server) targetOwnedBy(ctx context.Context, p auth.Principal, tgt protocol.ExecutionTarget) bool {
	if s.db == nil {
		return true
	}
	uid := p.UserID
	if uid == "" && p.Kind == auth.PrincipalLocalOwner {
		uid = s.userID
	}
	if uid == "" {
		return false
	}
	if tgt.MachineID != "" {
		m, err := s.db.GetMachineByTarget(ctx, tgt.ID)
		return err == nil && m.OwnerUserID == uid
	}
	if tgt.ID == db.DeviceTargetID(tgt.NodeID) || (tgt.Kind == protocol.TargetKindSSH && tgt.NodeID == db.SSHNodeID(tgt.ID)) {
		n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
		return err == nil && n.OwnerUserID == uid
	}
	return false
}

// isPersonalDeviceTarget reports whether tgt belongs to one person's personal device (or personal
// SSH host), as opposed to a shared workspace target usable by teammates.
func (s *Server) isPersonalDeviceTarget(ctx context.Context, tgt protocol.ExecutionTarget) bool {
	if s.db == nil || tgt.MachineID != "" || tgt.Kind == protocol.TargetKindCloud {
		return false
	}
	if tgt.ID == db.DeviceTargetID(tgt.NodeID) || (tgt.Kind == protocol.TargetKindSSH && tgt.NodeID == db.SSHNodeID(tgt.ID)) {
		n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
		return err == nil && personalDevice(n)
	}
	return false
}

// callerMayChangeTarget writes 403 unless the caller may change tgt's execution settings or
// remove it: their own device or machine target, or any target for owners and admins.
func (s *Server) callerMayChangeTarget(w http.ResponseWriter, r *http.Request, tgt protocol.ExecutionTarget) bool {
	if s.targetOwnedBy(r.Context(), auth.FromContext(r.Context()), tgt) {
		return true
	}
	return s.requireWorkspaceConfigAdmin(w, r)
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

// personalDevice reports whether n is someone's personal device: usable, visible and
// manageable only by the person who added it, workspace admins included (TON-89, TON-105).
func personalDevice(n db.PairedDeviceRow) bool {
	return n.Kind != "pool" && n.Access != deviceAccessShared && n.OwnerUserID != ""
}

// canSeeDevice: the workspace's devices are visible to every member; a personal device only
// to its owner (sessions and API keys alike; an admin sees only their own).
func canSeeDevice(p auth.Principal, n db.PairedDeviceRow) bool {
	if personalDevice(n) {
		return p.UserID != "" && n.OwnerUserID == p.UserID
	}
	return true
}

// canManageDevice: a personal device is renamed, shared or revoked by its owner only; the
// workspace's devices by admins (and whoever added them).
func canManageDevice(p auth.Principal, n db.PairedDeviceRow) bool {
	if personalDevice(n) {
		return p.UserID != "" && n.OwnerUserID == p.UserID
	}
	return isWorkspaceAdmin(p) || (n.OwnerUserID != "" && n.OwnerUserID == p.UserID)
}
