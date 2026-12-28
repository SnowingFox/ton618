package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

type approvedPairing struct {
	Pairing db.DevicePairing `json:"pairing"`
	Device  pairedDevice     `json:"device"`
}

// approvePairing approves pending pairing p into targetWS as caller. A computer that proved it is
// one of caller's devices there keeps that device id (TON-367), once the approver confirmed that
// device (confirmed is its id); any other computer gets a new one.
//
// approvePairingForNode is the new-device half: it mints the node token
// (held in memory until the daemon's next poll), registers the device node and, for a device
// (not a pool host), its execution target. Callers check permissions and the access first.
func (s *Server) approvePairing(ctx context.Context, caller auth.Principal, p db.DevicePairing, targetWS, requestedName, access string, ids []string, confirmed string) (approvedPairing, error) {
	// The device can change between the pick and the approval's own check: pick once more.
	for range 2 {
		dev, same, err := s.reconnectDevice(ctx, p, targetWS, caller.UserID)
		if err != nil {
			return approvedPairing{}, err
		}
		if !same && confirmed != "" {
			return approvedPairing{}, errReconnectChanged // the device they confirmed is gone
		}
		if !same {
			break
		}
		if dev.NodeID != confirmed {
			return approvedPairing{}, &earlierDeviceUnconfirmed{Device: earlierDevice{NodeID: dev.NodeID, Name: dev.Name, Hostname: dev.Hostname}, Hostname: p.Hostname}
		}
		res, err := s.approveReconnect(ctx, caller, p, dev, requestedName, access, ids, "")
		if !errors.Is(err, errReconnectChanged) {
			return res, err
		}
	}
	nodeID, err := newDeviceNodeID(p.Kind)
	if err != nil {
		return approvedPairing{}, err
	}
	return s.approvePairingForNode(ctx, caller, p, targetWS, requestedName, access, ids, nodeID, "")
}

func (s *Server) approvePairingForNode(ctx context.Context, caller auth.Principal, p db.DevicePairing, targetWS, requestedName, access string, ids []string, nodeID, setupKeyID string) (approvedPairing, error) {
	now := time.Now().UTC()
	if p.Status != db.PairingPending || !now.Before(p.ExpiresAt) {
		return approvedPairing{}, db.ErrPairingNotPending
	}
	token, err := s.auth.IssueNodeToken(ctx, targetWS, nodeID, p.Kind, "", 0, 0)
	if err != nil {
		return approvedPairing{}, fmt.Errorf("issue node token: %w", err)
	}
	name := clip(requestedName, 255)
	if name == "" {
		name = p.RequestedName
	}
	if name == "" {
		name = p.Hostname
	}
	if name == "" {
		name = nodeID
	}
	decided, device, err := s.db.ApproveDevicePairingWithSetupKey(ctx, p.ID, now, db.PairedDeviceRow{
		NodeID:        nodeID,
		WorkspaceID:   targetWS,
		Name:          name,
		Hostname:      p.Hostname,
		OS:            p.OS,
		Arch:          p.Arch,
		Kind:          p.Kind,
		Access:        access,
		MemberUserIDs: ids,
		OwnerUserID:   caller.UserID,

		PairedWithProof: p.DeviceProof,
	}, setupKeyID)
	if err != nil {
		_ = s.auth.RevokeNodeTokens(context.WithoutCancel(ctx), nodeID)
		return approvedPairing{}, err
	}
	s.pairing.putToken(p.ID, nodeID, token, p.ExpiresAt)
	s.ensureDeviceTarget(ctx, device)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: now, WorkspaceID: targetWS, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "node.pair", Resource: "node:" + nodeID, Outcome: "allowed",
		Detail: map[string]any{"kind": decided.Kind, "access": access, "hostname": decided.Hostname, "pairingId": decided.ID},
	})
	s.broadcastPairing(decided)
	return approvedPairing{Pairing: decided, Device: s.pairedDeviceWithOwner(ctx, device)}, nil
}

// ensureDeviceTarget gives a device node its execution target (best effort: the device is
// paired either way, and the next approve/enroll/rename retries).
func (s *Server) ensureDeviceTarget(ctx context.Context, device db.PairedDeviceRow) {
	if device.Kind != "device" || s.db == nil {
		return
	}
	tgt, err := s.db.EnsureDeviceTarget(ctx, device)
	if err != nil {
		return
	}
	s.broadcastDeviceTarget(tgt, device)
}

// broadcastDeviceTarget tells clients a device target changed. A personal device's target
// goes only to its owner.
func (s *Server) broadcastDeviceTarget(tgt protocol.ExecutionTarget, device db.PairedDeviceRow) {
	if s.realtimeHub == nil {
		return
	}
	cp := tgt
	ev := protocol.WorkspaceEvent{
		WorkspaceID: tgt.WorkspaceID,
		Type:        "target.status",
		TargetID:    tgt.ID,
		Status:      string(tgt.Status),
		Target:      &cp,
	}
	if personalDevice(device) {
		ev.OnlyUserID = device.OwnerUserID
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}
