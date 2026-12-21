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
	return s.nodeUsableBy(ctx, p, tgt.NodeID)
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
		return s.cfg.AuthMode != "jwt" && errors.Is(err, db.ErrNotFound)
	}
	if s.cfg.AuthMode != "jwt" && n.Embedded && n.Kind != "device" && n.Kind != "ssh" {
		return n.RevokedAt == ""
	}
	return s.canAccessNode(ctx, p, n)
}

// targetOwnedBy reports whether tgt is p's own: the target of a personal device
// or a cloud machine p owns. Everything else is a shared workspace target, whose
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
		return err == nil && personalDevice(n) && n.OwnerUserID == uid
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
		return errors.Is(err, db.ErrNotFound)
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
		return errors.Is(err, db.ErrNotFound)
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
	return n.Kind != "pool" && n.Access == deviceAccessPrivate && n.OwnerUserID != ""
}

// canSeeDeviceChecked returns whether p may view n, propagating storage errors distinctly
// from a confirmed denial so callers never fold transient DB failures into permanent denials (M6).
func (s *Server) canSeeDeviceChecked(ctx context.Context, p auth.Principal, n db.PairedDeviceRow) (bool, error) {
	uid := s.principalUserID(p)
	if personalDevice(n) && n.OwnerUserID != uid {
		return false, nil
	}
	if n.Access == db.DeviceSelected || (s.cfg.AuthMode == "jwt" && n.RevokedAt == nil) {
		if s.db == nil {
			return false, errors.New("database unavailable")
		}
		return s.db.DeviceAllowsChecked(ctx, n.NodeID, n.WorkspaceID, uid)
	}
	return true, nil
}

// The local owner may predate membership rows. Selected lists always use
// current membership, including for admins and the original device creator.
func (s *Server) canSeeDevice(ctx context.Context, p auth.Principal, n db.PairedDeviceRow) bool {
	allowed, err := s.canSeeDeviceChecked(ctx, p, n)
	return err == nil && allowed
}

func canManageDevice(p auth.Principal, n db.PairedDeviceRow) bool {
	if personalDevice(n) {
		return p.UserID != "" && n.OwnerUserID == p.UserID
	}
	return isWorkspaceAdmin(p)
}

func (s *Server) workspaceDeviceTarget(ctx context.Context, tgt protocol.ExecutionTarget) bool {
	if s.db == nil || tgt.NodeID == "" {
		return false
	}
	n, err := s.db.GetPairedDevice(ctx, tgt.NodeID)
	return err == nil && !personalDevice(n)
}
