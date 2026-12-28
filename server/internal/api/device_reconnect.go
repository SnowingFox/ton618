package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// A computer that pairs again keeps its device id, and with it its projects, folders and threads
// (TON-367). Its proof is the node token of its earlier pairing with this server, sent in the
// body of pair/start. The token only decides which id the computer gets: a setup key or a typed
// code is still required, by the same person, into the same workspace. Host name, hardware ids
// and display names are never proof. Without proof the computer is a new device and nothing moves.

// maxPreviousTokens bounds how many earlier tokens one pair/start may present.
const maxPreviousTokens = 4

// errReconnectChanged: the device changed between picking it and approving the pairing.
var errReconnectChanged = errors.New("this computer's device entry changed while it was pairing")

// reconnectProof returns the node_tokens ids of the live device tokens among tokens, in order.
// Unknown, revoked and expired ones are left out without a word: the answer to pair/start never
// says whether a token is valid.
func (s *Server) reconnectProof(ctx context.Context, tokens []string) ([]string, error) {
	var ids []string
	now := time.Now().UTC()
	for i, tok := range tokens {
		if i == maxPreviousTokens {
			break
		}
		tok = strings.TrimSpace(tok)
		if !strings.HasPrefix(tok, auth.NodeTokenPrefix) || len(tok) > 256 {
			continue
		}
		row, err := s.db.GetNodeTokenBySecretHash(ctx, auth.HashSecret(tok))
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if row.Kind == "device" && row.RevokedAt == nil && (row.ExpiresAt == nil || now.Before(*row.ExpiresAt)) {
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

// reconnectDevice returns the device pairing p proved it was, when it belongs to userID in
// workspaceID.
func (s *Server) reconnectDevice(ctx context.Context, p db.DevicePairing, workspaceID, userID string) (db.PairedDeviceRow, bool, error) {
	if len(p.ProofTokenIDs) == 0 || p.Kind != "device" || workspaceID == "" || userID == "" {
		return db.PairedDeviceRow{}, false, nil
	}
	devices, err := s.db.ListReconnectCandidates(ctx, p, time.Now().UTC())
	if err != nil {
		return db.PairedDeviceRow{}, false, err
	}
	for _, d := range devices {
		if d.WorkspaceID == workspaceID && d.OwnerUserID == userID {
			return d, true, nil
		}
	}
	return db.PairedDeviceRow{}, false, nil
}

// earlierDevice is the caller's own device a waiting pairing proved it was. Approving it hands
// that device, with its projects and threads, to the computer that is pairing, so the approver
// sees it first and confirms it by id.
type earlierDevice struct {
	NodeID   string `json:"nodeId"`
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
}

// earlierDeviceUnconfirmed refuses an approval that didn't name the earlier device. Nothing has
// been approved yet.
type earlierDeviceUnconfirmed struct {
	Device   earlierDevice
	Hostname string // of the computer that is pairing now
}

func (e *earlierDeviceUnconfirmed) Error() string {
	msg := fmt.Sprintf("This is %s, paired before. It keeps its projects, folders and threads.", e.Device.Name)
	if !strings.EqualFold(e.Hostname, e.Device.Hostname) {
		msg += fmt.Sprintf(" It was %s then and is %s now. If that is another computer, don't approve it: the device would move there and the earlier computer would be disconnected.", e.Device.Hostname, e.Hostname)
	}
	return msg + " Confirm it on the Devices page or with a current ton CLI."
}

func writeEarlierDeviceUnconfirmed(w http.ResponseWriter, e *earlierDeviceUnconfirmed) {
	writeJSON(w, http.StatusConflict, map[string]any{
		"code": "confirm_earlier_device", "error": e.Error(), "message": e.Error(),
		"earlierDevice": e.Device, "hostname": e.Hostname,
	})
}

// approveReconnect approves pending pairing p as the existing device dev of caller. The new token
// replaces the earlier one once the computer uses it (db.TouchNodeToken).
func (s *Server) approveReconnect(ctx context.Context, caller auth.Principal, p db.DevicePairing, dev db.PairedDeviceRow, requestedName, access string, ids []string, setupKeyID string) (approvedPairing, error) {
	now := time.Now().UTC()
	if p.Status != db.PairingPending || !now.Before(p.ExpiresAt) {
		return approvedPairing{}, db.ErrPairingNotPending
	}
	next := dev
	next.Hostname, next.OS, next.Arch = p.Hostname, p.OS, p.Arch
	// The daemon and `ton devices approve` always send a name, the computer's own by default: only
	// a different one was typed by a person, and the device keeps its name otherwise.
	if name := clip(requestedName, 255); name != "" && name != p.RequestedName && name != p.Hostname {
		next.Name = name
	}
	// Sharing follows the Devices page: whoever may change it there changes it here, and a
	// workspace device paired again by a member stays as the admins set it.
	if canManageDevice(caller, dev) {
		next.Access, next.MemberUserIDs = access, ids
	}
	var audience []string
	if s.realtimeHub != nil {
		audience, _ = s.db.DeviceAudience(ctx, dev.NodeID, dev.WorkspaceID)
	}
	token, err := s.auth.IssueNodeToken(ctx, dev.WorkspaceID, dev.NodeID, p.Kind, "", 0, 0)
	if err != nil {
		return approvedPairing{}, fmt.Errorf("issue node token: %w", err)
	}
	decided, device, err := s.db.ReconnectDevicePairing(ctx, p.ID, now, next, setupKeyID)
	if err != nil {
		// Only the token minted here: the computer still holds its earlier one.
		_ = s.db.RevokeNodeTokenBySecretHash(context.WithoutCancel(ctx), auth.HashSecret(token), now)
		if errors.Is(err, db.ErrReconnectRefused) {
			err = errReconnectChanged
		}
		return approvedPairing{}, err
	}
	s.pairing.putToken(p.ID, device.NodeID, token, p.ExpiresAt)
	s.ensureDeviceTarget(ctx, device)
	if device.SharingVersion != dev.SharingVersion {
		s.deviceAccessChanged(device, audience)
	}
	if s.telemetry != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: now, WorkspaceID: device.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
			Action: "node.pair", Resource: "node:" + device.NodeID, Outcome: "allowed",
			Detail: map[string]any{"kind": decided.Kind, "access": device.Access, "hostname": decided.Hostname, "pairingId": decided.ID, "reconnected": true},
		})
	}
	s.broadcastPairing(decided)
	return approvedPairing{Pairing: decided, Device: s.pairedDeviceWithOwner(ctx, device)}, nil
}

// Why a computer that was here before got a new device id.
const (
	addedAgainOldDaemon = "old_daemon" // its daemon is too old to send any proof
	addedAgainNoProof   = "no_proof"   // it had none: the earlier pairing expired or was replaced
)

// deviceAddedAgain points from a device to the entry the same computer seems to have had before,
// so the owner can connect its projects or remove it. It is a hint for people, matched by host
// name: nothing is ever moved because of it.
type deviceAddedAgain struct {
	NodeID string `json:"nodeId"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
	// UpdateTo is the daemon version to update to, while the device still runs an older one. It
	// is advice only: what a daemon can do is what it announces, never its version.
	UpdateTo string `json:"updateTo,omitempty"`
}

// deviceProofSince is the first release whose daemon can prove an earlier pairing.
const deviceProofSince = "v0.2.8"

// addedAgain returns that hint for device n, only to its owner. rows are the workspace's devices.
func (s *Server) addedAgain(caller auth.Principal, n db.PairedDeviceRow, rows []db.PairedDeviceRow) *deviceAddedAgain {
	if n.PairedWithProof == nil || n.Kind != "device" || n.RevokedAt != nil || n.Hostname == "" || caller.UserID == "" || n.OwnerUserID != caller.UserID {
		return nil
	}
	var before *db.PairedDeviceRow
	for i, r := range rows {
		if r.NodeID == n.NodeID || r.Kind != "device" || r.RevokedAt != nil || r.OwnerUserID != n.OwnerUserID ||
			!strings.EqualFold(r.Hostname, n.Hostname) || r.OS != n.OS || r.Arch != n.Arch || !r.CreatedAt.Before(n.CreatedAt) {
			continue
		}
		if s.nodeHub != nil {
			if _, online := s.nodeHub.GetNode(r.NodeID); online {
				continue // another computer with the same name
			}
		}
		if before == nil || r.LastSeenAt.After(before.LastSeenAt) {
			before = &rows[i]
		}
	}
	if before == nil {
		return nil
	}
	again := &deviceAddedAgain{NodeID: before.NodeID, Name: before.Name, Reason: addedAgainNoProof}
	if !*n.PairedWithProof {
		again.Reason = addedAgainOldDaemon
		if !selfupdate.Same(n.Version, deviceProofSince) && !selfupdate.IsNewer(n.Version, deviceProofSince) {
			again.UpdateTo = deviceProofSince
		}
	}
	return again
}

// deviceWithHistory is deviceForCaller plus the addedAgain hint, for one device.
func (s *Server) deviceWithHistory(ctx context.Context, caller auth.Principal, n db.PairedDeviceRow) pairedDevice {
	out := s.deviceForCaller(caller, n)
	s.attachDeviceOwner(ctx, n.WorkspaceID, &out)
	if n.PairedWithProof != nil {
		if rows, err := s.db.ListPairedDevices(ctx, n.WorkspaceID, false); err == nil {
			out.AddedAgain = s.addedAgain(caller, n, rows)
		}
	}
	return out
}
