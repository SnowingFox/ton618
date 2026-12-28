package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func (s *Server) validateDeviceSharing(w http.ResponseWriter, r *http.Request, ws string, admin bool, access string, ids []string) bool {
	if access != deviceAccessPrivate && !admin {
		writeError(w, 403, "forbidden", "only admins can share devices")
		return false
	}
	if access != db.DeviceSelected && len(ids) > 0 {
		writeError(w, 400, "validation_error", "memberUserIds requires selected access")
		return false
	}
	if len(ids) > 0 {
		if err := s.db.ValidateDeviceMembers(r.Context(), ws, ids); err != nil {
			writeError(w, 400, "validation_error", db.ErrDeviceMembers.Error())
			return false
		}
	}
	return true
}

func (s *Server) deviceForCaller(p auth.Principal, n db.PairedDeviceRow) pairedDevice {
	out := s.pairedDeviceJSON(n)
	if !isWorkspaceAdmin(p) {
		out.MemberUserIDs = nil
	}
	return out
}

func (s *Server) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	n, err := s.db.GetPairedDevice(r.Context(), chi.URLParam(r, "nodeId"))
	if err != nil || n.WorkspaceID != s.callerWorkspaceID(r) || n.RevokedAt != nil || !s.canSeeDevice(r.Context(), caller, n) {
		writeError(w, 404, "not_found", "device not found")
		return
	}
	writeJSON(w, 200, s.deviceWithHistory(r.Context(), caller, n))
}

// pairedDevice is the PairedDevice wire shape (packages/core/protocol/machines.ts).
type pairedDevice struct {
	NodeID         string   `json:"nodeId"`
	Name           string   `json:"name"`
	Hostname       string   `json:"hostname"`
	OS             string   `json:"os"`
	Arch           string   `json:"arch"`
	Kind           string   `json:"kind"`
	Access         string   `json:"access"`
	MemberUserIDs  []string `json:"memberUserIds,omitempty"`
	SharingVersion int64    `json:"sharingVersion"`
	MemberCount    int      `json:"memberCount,omitempty"`
	OwnerUserID    string   `json:"ownerUserId,omitempty"`
	OwnerName      string   `json:"ownerName,omitempty"`
	OwnerAvatarURL string   `json:"ownerAvatarUrl,omitempty"`
	Online         bool     `json:"online"`
	LastSeenAt     string   `json:"lastSeenAt,omitempty"`
	CreatedAt      string   `json:"createdAt"`
	RevokedAt      string   `json:"revokedAt,omitempty"`
	// RunsAs is how the device is kept online (TON-143): what its daemon reports while
	// connected (service | desktop | terminal); while offline, "desktop" for a computer the
	// desktop app added, else empty. "ssh" for an SSH host (TON-160).
	RunsAs string `json:"runsAs,omitempty"`
	// SSH is set for an SSH host (kind "ssh").
	SSH *pairedDeviceSSH `json:"ssh,omitempty"`
	// Version is the daemon version (live while connected, else the last one it connected
	// with); Update is its self-update state and the latest version (TON-198).
	Version string              `json:"version,omitempty"`
	Update  *pairedDeviceUpdate `json:"update,omitempty"`
	// AddedAgain: the computer seems to have had another entry before and couldn't keep it
	// (TON-367). Shown to its owner only.
	AddedAgain *deviceAddedAgain `json:"addedAgain,omitempty"`
	// Drops is how often its connection dropped in the last 24 h and why (TON-374).
	Drops *protocol.ConnectionDrops `json:"drops,omitempty"`
}

// pairedDeviceSSH is what an SSH host's row shows. The private key itself is never returned.
type pairedDeviceSSH struct {
	TargetID           string `json:"targetId,omitempty"`
	Host               string `json:"host"`
	Port               int    `json:"port,omitempty"`
	User               string `json:"user,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	KeyFingerprint     string `json:"keyFingerprint,omitempty"`
	// NeedsKey: no key is stored (a host added from ~/.ssh/config before TON-160).
	NeedsKey bool   `json:"needsKey,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (s *Server) pairedDeviceJSON(n db.PairedDeviceRow) pairedDevice {
	out := pairedDevice{
		NodeID:         n.NodeID,
		Name:           n.Name,
		Hostname:       n.Hostname,
		OS:             n.OS,
		Arch:           n.Arch,
		Kind:           n.Kind,
		Access:         n.Access,
		MemberUserIDs:  n.MemberUserIDs,
		MemberCount:    len(n.MemberUserIDs),
		SharingVersion: n.SharingVersion,
		OwnerUserID:    n.OwnerUserID,
		CreatedAt:      n.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
	if !n.LastSeenAt.IsZero() {
		out.LastSeenAt = n.LastSeenAt.UTC().Format(time.RFC3339Nano)
	}
	if n.Desktop {
		out.RunsAs = "desktop"
	}
	if n.Kind == "ssh" {
		out.RunsAs = "ssh"
		if n.RevokedAt != nil {
			out.RevokedAt = n.RevokedAt.UTC().Format(time.RFC3339Nano)
		}
		s.sshHostDeviceFields(context.Background(), &out, n)
		return out
	}
	var live *protocol.NodeInfo
	if n.RevokedAt != nil {
		out.RevokedAt = n.RevokedAt.UTC().Format(time.RFC3339Nano)
	} else if s.nodeHub != nil {
		if rt, ok := s.nodeHub.GetNode(n.NodeID); ok {
			info := rt.Info()
			live = &info
			out.Online = info.Status == protocol.NodeStatusOnline
			out.LastSeenAt = info.LastSeenAt
			out.Drops = info.Drops
			if info.RunsAs != "" {
				out.RunsAs = info.RunsAs
			}
		}
	}
	if n.RevokedAt == nil {
		s.deviceVersionFields(&out, n, live)
	}
	return out
}

// attachDeviceOwners batch-loads display names and avatar URLs for workspace members owning
// devices in one query (no N+1, no email/PII, scoped strictly to workspaceID).
func (s *Server) attachDeviceOwners(ctx context.Context, workspaceID string, devices []pairedDevice) {
	if s.db == nil || workspaceID == "" || len(devices) == 0 {
		return
	}
	ids := make([]string, 0, len(devices))
	seen := make(map[string]bool, len(devices))
	for _, d := range devices {
		if d.OwnerUserID != "" && !seen[d.OwnerUserID] {
			seen[d.OwnerUserID] = true
			ids = append(ids, d.OwnerUserID)
		}
	}
	if len(ids) == 0 {
		return
	}
	owners, err := s.db.LookupWorkspaceUserDisplays(ctx, workspaceID, ids)
	if err != nil {
		return
	}
	for i := range devices {
		if u, ok := owners[devices[i].OwnerUserID]; ok {
			devices[i].OwnerName = u.Name
			devices[i].OwnerAvatarURL = u.AvatarURL
		}
	}
}

func (s *Server) attachDeviceOwner(ctx context.Context, workspaceID string, device *pairedDevice) {
	if device == nil || device.OwnerUserID == "" {
		return
	}
	batch := []pairedDevice{*device}
	s.attachDeviceOwners(ctx, workspaceID, batch)
	*device = batch[0]
}

func (s *Server) pairedDeviceWithOwner(ctx context.Context, n db.PairedDeviceRow) pairedDevice {
	out := s.pairedDeviceJSON(n)
	s.attachDeviceOwner(ctx, n.WorkspaceID, &out)
	return out
}

// GET /api/devices[?includeRevoked=true]
func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	includeRevoked := r.URL.Query().Get("includeRevoked") == "true"
	wsID := s.callerWorkspaceID(r)
	rows, err := s.db.ListPairedDevices(r.Context(), wsID, includeRevoked)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	out := make([]pairedDevice, 0, len(rows))
	for _, n := range rows {
		if s.canSeeDevice(r.Context(), caller, n) {
			d := s.deviceForCaller(caller, n)
			d.AddedAgain = s.addedAgain(caller, n, rows)
			out = append(out, d)
		}
	}
	s.attachDeviceOwners(r.Context(), wsID, out)
	writeJSON(w, http.StatusOK, out)
}

// POST /api/devices/enroll { name?, hostname, os, arch, fingerprint }
// Authenticated Desktop auto-enrollment: idempotently registers a personal desktop node for the
// signed-in user and mints a fresh ton_nt_ token so Desktop can immediately start its relay daemon.
func (s *Server) handleEnrollDesktopDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok || s.db == nil {
		return
	}
	var in struct {
		Name          string   `json:"name"`
		Hostname      string   `json:"hostname"`
		OS            string   `json:"os"`
		Arch          string   `json:"arch"`
		Fingerprint   string   `json:"fingerprint"`
		Access        string   `json:"access"`
		MemberUserIDs []string `json:"memberUserIds"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	access, valid := normalizeAccess(in.Access)
	if !valid {
		writeError(w, 400, "validation_error", "invalid access")
		return
	}
	if !s.validateDeviceSharing(w, r, s.callerWorkspaceID(r), isWorkspaceAdmin(caller), access, in.MemberUserIDs) {
		return
	}
	fp := clip(in.Fingerprint, 128)
	if fp == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "fingerprint is required")
		return
	}
	hostname := clip(in.Hostname, 255)
	name := clip(in.Name, 255)
	if name == "" {
		name = hostname
	}
	if name == "" {
		name = "Desktop"
	}
	wsID := s.callerWorkspaceID(r)
	candidateID, err := newDeviceNodeID("device")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	ctx := r.Context()
	dev, err := s.db.EnrollDesktopDevice(ctx, wsID, caller.UserID, fp, candidateID, name, hostname, clip(in.OS, 64), clip(in.Arch, 64))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "enroll_failed", err.Error())
		return
	}
	if !s.canSeeDevice(ctx, caller, dev) || !canManageDevice(caller, dev) {
		writeError(w, 404, "not_found", "device not found")
		return
	}
	if dev.NodeID == candidateID && access != deviceAccessPrivate {
		dev, err = s.db.ConfigureDevice(ctx, dev, caller.UserID, "", access, in.MemberUserIDs)
		if err != nil {
			handleDBError(w, err, "device not found")
			return
		}
	}
	s.ensureDeviceTarget(ctx, dev)
	_ = s.auth.RevokeNodeTokens(ctx, dev.NodeID)
	token, err := s.auth.IssueNodeToken(ctx, dev.WorkspaceID, dev.NodeID, "device", "", 0, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_failed", err.Error())
		return
	}
	wsURL := strings.Replace(strings.Replace(s.requestOrigin(r), "https://", "wss://", 1), "http://", "ws://", 1) + "/ws/nodes"
	writeJSON(w, http.StatusOK, map[string]any{
		"nodeId":      dev.NodeID,
		"nodeToken":   token,
		"wsUrl":       wsURL,
		"workspaceId": dev.WorkspaceID,
		"device":      s.pairedDeviceWithOwner(ctx, dev),
	})
}

func (s *Server) loadManagedDevice(w http.ResponseWriter, r *http.Request, caller auth.Principal) (db.PairedDeviceRow, bool) {
	n, err := s.db.GetPairedDevice(r.Context(), strings.TrimSpace(chi.URLParam(r, "nodeId")))
	if err != nil {
		handleDBError(w, err, "device not found")
		return db.PairedDeviceRow{}, false
	}
	if ws := s.callerWorkspaceID(r); ws != "" && n.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return db.PairedDeviceRow{}, false
	}
	if n.RevokedAt != nil || !s.canSeeDevice(r.Context(), caller, n) {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return db.PairedDeviceRow{}, false
	}
	if !canManageDevice(caller, n) {
		writeError(w, http.StatusForbidden, "forbidden", "only the personal device owner or workspace administrators can change it")
		return db.PairedDeviceRow{}, false
	}
	return n, true
}

// PATCH /api/devices/{nodeId}  {name?, access?}
func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Name           *string  `json:"name"`
		Access         *string  `json:"access"`
		SharingVersion int64    `json:"sharingVersion"`
		MemberUserIDs  []string `json:"memberUserIds"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	n, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	name, access := "", ""
	if in.Name != nil {
		if name = clip(*in.Name, 255); name == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "name cannot be empty")
			return
		}
	}
	if r.Method == http.MethodPut {
		selected := db.DeviceSelected
		if in.MemberUserIDs == nil || n.Access == deviceAccessPrivate || in.Name != nil || in.Access != nil {
			writeError(w, 400, "validation_error", "provide memberUserIds for a workspace device")
			return
		}
		in.Access = &selected
	}
	if in.Access == nil && in.MemberUserIDs != nil {
		writeError(w, 400, "validation_error", "specify selected access with memberUserIds")
		return
	}
	if in.Access != nil {
		a, valid := normalizeAccess(*in.Access)
		if !valid || strings.TrimSpace(*in.Access) == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "access must be personal, shared or selected")
			return
		}
		if n.Kind == "pool" && a != deviceAccessShared {
			writeError(w, http.StatusBadRequest, "validation_error", "pool hosts are always shared")
			return
		}
		// Check the draft before validating its members. A workspace departure
		// invalidates the revision and removes that user from the allowed list.
		admin := isWorkspaceAdmin(caller)
		if (admin || a == deviceAccessPrivate) && in.SharingVersion != n.SharingVersion {
			writeError(w, http.StatusConflict, "sharing_conflict", db.ErrDeviceSharingConflict.Error())
			return
		}
		if !s.validateDeviceSharing(w, r, n.WorkspaceID, admin, a, in.MemberUserIDs) {
			return
		}
		if a == deviceAccessPrivate && n.OwnerUserID != caller.UserID {
			writeError(w, 403, "forbidden", "only the original owner can make this device personal")
			return
		}
		access = a
	}
	var previous []string
	if access != "" && s.realtimeHub != nil {
		var err error
		previous, err = s.db.DeviceAudience(r.Context(), n.NodeID, n.WorkspaceID)
		if err != nil {
			handleDBError(w, err, "device not found")
			return
		}
	}
	updated, err := s.db.ConfigureDevice(r.Context(), n, caller.UserID, name, access, in.MemberUserIDs)
	if err != nil {
		if errors.Is(err, db.ErrDeviceSharingConflict) {
			writeError(w, http.StatusConflict, "sharing_conflict", err.Error())
			return
		}
		if errors.Is(err, db.ErrDeviceMembers) {
			writeError(w, 400, "validation_error", err.Error())
			return
		}
		handleDBError(w, err, "device not found")
		return
	}
	if updated.Kind == "device" {
		// The device's target follows its name; access changes who sees it.
		_ = s.db.RenameDeviceTarget(r.Context(), updated.NodeID, name)
		s.ensureDeviceTarget(r.Context(), updated)
	}
	if access != "" {
		s.deviceAccessChanged(n, previous)
	}
	if updated.Kind == "ssh" {
		if tgt, err := s.db.SSHTargetForNode(r.Context(), updated.NodeID); err == nil {
			if name != "" {
				tgt.Name = name
				if renamed, err := s.db.UpdateTarget(r.Context(), tgt); err == nil {
					tgt = renamed
				}
			}
			s.broadcastSSHHost(tgt, updated)
		}
	}
	writeJSON(w, http.StatusOK, s.pairedDeviceWithOwner(r.Context(), updated))
}

// DELETE /api/devices/{nodeId}: revoke its node tokens, mark it revoked and disconnect it.
func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	n, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	if n.Kind == "ssh" {
		s.deleteSSHHost(w, r, caller, n)
		return
	}
	ctx := r.Context()
	if err := s.auth.RevokeNodeTokens(ctx, n.NodeID); err != nil {
		writeError(w, http.StatusInternalServerError, "revoke_failed", err.Error())
		return
	}
	revoked, err := s.db.RevokePairedDevice(ctx, n.NodeID)
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	if s.nodeHub != nil {
		s.nodeHub.Disconnect(n.NodeID)
	}
	// Offline devices won't generate a disconnect event.
	previous, _ := s.db.DeviceAudience(ctx, n.NodeID, n.WorkspaceID)
	s.deviceAccessChanged(n, previous)
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: revoked.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "node.revoke", Resource: "node:" + n.NodeID, Outcome: "allowed",
		Detail: map[string]any{"kind": n.Kind},
	})
	writeJSON(w, http.StatusOK, s.pairedDeviceWithOwner(ctx, revoked))
}

// Recheck active shells and send one neutral devices.changed to everyone who
// could use the device before or after the change: former viewers drop it and
// newly entitled ones (a re-grant) pick it up, with no device ID or status in
// the event for either side.
func (s *Server) deviceAccessChanged(n db.PairedDeviceRow, previous []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if s.realtimeHub != nil {
		// A revoked or deleted device has no current audience; only the previous one hears.
		if current, err := s.db.DeviceAudience(ctx, n.NodeID, n.WorkspaceID); err == nil {
			previous = unionUserIDs(previous, current)
		}
	}
	s.shellSessions.device.revokeWhere(func(ws, nodeID, uid string) bool {
		if ws != n.WorkspaceID || nodeID != n.NodeID {
			return false
		}
		return !s.nodeUsableBy(ctx, auth.Principal{WorkspaceID: ws, UserID: uid}, nodeID)
	})
	go s.recheckCloudWSNode(n.NodeID)
	if s.realtimeHub != nil && len(previous) > 0 {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type: "devices.changed", WorkspaceID: n.WorkspaceID, OnlyUserIDs: previous,
		})
	}
}

// unionUserIDs merges two audiences without duplicates, keeping first-seen order.
func unionUserIDs(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, id := range append(append([]string{}, a...), b...) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
