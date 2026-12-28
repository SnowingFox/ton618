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
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// SSH hosts (TON-160). A host is added from Add a device (or `ton devices add-ssh`) with only
// its address, a login and a private key. The server tests the connection with that key,
// shows the host key fingerprint for the person to confirm, pins it, and stores the key sealed
// (write-only). Nothing is read from anyone's ~/.ssh/config or ssh-agent.

// sshTestsPerMinute bounds connection tests per user: each one dials an address they typed.
const sshTestsPerMinute = 20

type sshHostRequest struct {
	Name          string   `json:"name"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	User          string   `json:"user"`
	PrivateKey    string   `json:"privateKey"`
	Passphrase    string   `json:"passphrase"`
	Access        string   `json:"access"`
	MemberUserIDs []string `json:"memberUserIds"`
	DefaultCwd    string   `json:"defaultCwd"`
	// HostKey is the host key the person confirmed (from a test). Without it the request only
	// tests and returns what the host presented.
	HostKey string `json:"hostKey"`
}

type sshTestResponse struct {
	OK                 bool   `json:"ok"`
	HostKey            string `json:"hostKey,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	KeyFingerprint     string `json:"keyFingerprint,omitempty"`
	// Error is a short reason: "Can't reach host", "Key not accepted", "Host key changed",
	// "Key has a passphrase", "Not a private key".
	Error     string `json:"error,omitempty"`
	LatencyMS int64  `json:"latencyMs,omitempty"`
}

func (s *Server) allowSSHTest(userID string) bool {
	p := s.pairing
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.sweepLocked(now)
	key := "ssh-test:" + userID
	if len(p.starts[key]) >= sshTestsPerMinute {
		return false
	}
	p.starts[key] = append(p.starts[key], now)
	return true
}

// readSSHHostRequest validates the typed fields and parses the key (dropping any passphrase).
func (s *Server) readSSHHostRequest(w http.ResponseWriter, r *http.Request, caller auth.Principal) (sshHostRequest, []byte, bool) {
	var in sshHostRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return in, nil, false
	}
	access, valid := normalizeAccess(in.Access)
	if !valid {
		writeError(w, 400, "validation_error", "invalid access")
		return in, nil, false
	}
	if !s.validateDeviceSharing(w, r, s.callerWorkspaceID(r), isWorkspaceAdmin(caller), access, in.MemberUserIDs) {
		return in, nil, false
	}
	in.Access = access
	in.Host = strings.TrimSpace(in.Host)
	in.User = strings.TrimSpace(in.User)
	if in.Port == 0 {
		in.Port = 22
	}
	if err := target.ValidateSSHHostInput(in.Host, in.Port, in.User); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", strings.TrimPrefix(err.Error(), target.ErrInvalidInput.Error()+": "))
		return in, nil, false
	}
	if err := target.ValidateTargetPath(strings.TrimSpace(in.DefaultCwd)); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid folder")
		return in, nil, false
	}
	key, _, err := target.ParseSSHPrivateKey([]byte(in.PrivateKey), []byte(in.Passphrase))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_key", err.Error())
		return in, nil, false
	}
	return in, key, true
}

// testSSH dials the host with key. A failure is a 200 with ok=false and a short reason: the
// form shows it in place.
func (s *Server) testSSH(ctx context.Context, host string, port int, user string, key []byte, pinned string) (target.SSHProbeResult, sshTestResponse) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := target.TestSSHConnection(ctx, host, port, user, key, pinned)
	if err != nil {
		// A changed host key comes back with the new key, for the person to review.
		return res, sshTestResponse{OK: false, Error: target.SSHErrorMessage(err), HostKey: res.HostKey, HostKeyFingerprint: res.HostKeyFingerprint}
	}
	return res, sshTestResponse{
		OK:                 true,
		HostKey:            res.HostKey,
		HostKeyFingerprint: res.HostKeyFingerprint,
		KeyFingerprint:     res.KeyFingerprint,
		LatencyMS:          res.Latency.Milliseconds(),
	}
}

// POST /api/devices/ssh/test {host, port, user, privateKey, passphrase?}
// Connects once and reports the host key; nothing is stored.
func (s *Server) handleTestSSHHost(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	in, key, ok := s.readSSHHostRequest(w, r, caller)
	if !ok {
		return
	}
	if !s.allowSSHTest(s.principalUserID(caller)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many connection tests; wait a minute")
		return
	}
	_, out := s.testSSH(r.Context(), in.Host, in.Port, in.User, key, "")
	writeJSON(w, http.StatusOK, out)
}

// POST /api/devices/ssh {name?, host, port, user, privateKey, passphrase?, access, defaultCwd?, hostKey}
// Adds an SSH host. hostKey must be the key the person confirmed; the connection is tested
// again against it before anything is stored.
func (s *Server) handleCreateSSHHost(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok || s.db == nil {
		return
	}
	in, key, ok := s.readSSHHostRequest(w, r, caller)
	if !ok {
		return
	}
	access := in.Access
	if strings.TrimSpace(in.HostKey) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "test the connection and confirm the host key first")
		return
	}
	if _, err := target.ParseHostKey(in.HostKey); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid host key")
		return
	}
	if !s.allowSSHTest(s.principalUserID(caller)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many connection tests; wait a minute")
		return
	}
	res, test := s.testSSH(r.Context(), in.Host, in.Port, in.User, key, in.HostKey)
	if !test.OK {
		writeJSON(w, http.StatusUnprocessableEntity, test)
		return
	}
	name := clip(in.Name, 255)
	if name == "" {
		name = in.Host
	}
	wsID := s.callerWorkspaceID(r)
	if wsID == "" {
		wsID = s.workspaceID
	}
	tgt, dev, err := s.db.CreateSSHHost(r.Context(), db.SSHHostInput{
		WorkspaceID:    wsID,
		OwnerUserID:    s.principalUserID(caller),
		Access:         access,
		MemberUserIDs:  in.MemberUserIDs,
		Name:           name,
		Host:           in.Host,
		Port:           in.Port,
		User:           in.User,
		DefaultCwd:     strings.TrimSpace(in.DefaultCwd),
		PrivateKey:     key,
		KeyFingerprint: res.KeyFingerprint,
		HostKey:        res.HostKey,
		HostKeyFP:      res.HostKeyFingerprint,
	})
	if errors.Is(err, db.ErrSecretsUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "secrets_unavailable", "this server has no secret key, so it can't store SSH keys")
		return
	}
	if err != nil {
		handleDBError(w, err, "add ssh host failed")
		return
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: wsID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "ssh_host.create", Resource: "node:" + dev.NodeID, Outcome: "allowed",
		Detail: map[string]any{"access": access, "hostKey": res.HostKeyFingerprint},
	})
	s.broadcastSSHHost(tgt, dev)
	go s.probeSSHHostAsync(tgt.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"device": s.pairedDeviceWithOwner(r.Context(), dev), "target": tgt})
}

// PUT /api/devices/{nodeId}/ssh-key {privateKey, passphrase?, hostKey}
// Adds or replaces an SSH host's key. hostKey is what the person confirmed: the host key pinned
// before, or (for a host migrated without one, or one whose key really changed) the one a test
// just showed.
func (s *Server) handleSetSSHHostKey(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok || s.db == nil {
		return
	}
	dev, ok := s.loadManagedDevice(w, r, caller)
	if !ok {
		return
	}
	if dev.Kind != "ssh" {
		writeError(w, http.StatusBadRequest, "validation_error", "not an SSH host")
		return
	}
	if dev.RevokedAt != nil {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return
	}
	tgt, err := s.db.SSHTargetForNode(r.Context(), dev.NodeID)
	if err != nil || tgt.SSH == nil {
		writeError(w, http.StatusNotFound, "not_found", "device not found")
		return
	}
	var in struct {
		PrivateKey string `json:"privateKey"`
		Passphrase string `json:"passphrase"`
		HostKey    string `json:"hostKey"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	key, _, err := target.ParseSSHPrivateKey([]byte(in.PrivateKey), []byte(in.Passphrase))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_key", err.Error())
		return
	}
	host, port, user := strings.TrimSpace(tgt.SSH.Host), tgt.SSH.Port, strings.TrimSpace(tgt.SSH.User)
	if port == 0 {
		port = 22
	}
	if err := target.ValidateSSHHostInput(host, port, user); err != nil {
		// A host imported from an ~/.ssh/config alias may have no real address or login: it has
		// to be added again with them.
		writeError(w, http.StatusBadRequest, "validation_error", "this host has no address or login; remove it and add it again")
		return
	}
	pinned := strings.TrimSpace(in.HostKey)
	if pinned == "" {
		pinned = strings.TrimSpace(tgt.SSH.HostKey)
	}
	if !s.allowSSHTest(s.principalUserID(caller)) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many connection tests; wait a minute")
		return
	}
	res, test := s.testSSH(r.Context(), host, port, user, key, pinned)
	if !test.OK || pinned == "" {
		// No host key confirmed yet: report what the host presented for the person to confirm.
		test.OK = false
		if test.Error == "" {
			test.Error = "Confirm the host key"
		}
		writeJSON(w, http.StatusUnprocessableEntity, test)
		return
	}
	updated, err := s.db.SetSSHHostKey(r.Context(), tgt.ID, key, res.KeyFingerprint, res.HostKey, res.HostKeyFingerprint)
	if errors.Is(err, db.ErrSecretsUnavailable) {
		writeError(w, http.StatusServiceUnavailable, "secrets_unavailable", "this server has no secret key, so it can't store SSH keys")
		return
	}
	if err != nil {
		handleDBError(w, err, "device not found")
		return
	}
	target.CloseSSHConnections()
	if s.warmPool != nil {
		s.warmPool.EvictTarget(tgt.ID)
	}
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: dev.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "ssh_host.set_key", Resource: "node:" + dev.NodeID, Outcome: "allowed",
		Detail: map[string]any{"hostKey": res.HostKeyFingerprint},
	})
	_ = s.db.TouchSSHHost(r.Context(), dev.NodeID, true)
	fresh, _ := s.db.GetSSHHostDevice(r.Context(), dev.NodeID)
	s.broadcastSSHHost(updated, fresh)
	go s.probeSSHHostAsync(tgt.ID)
	writeJSON(w, http.StatusOK, map[string]any{"device": s.pairedDeviceWithOwner(r.Context(), fresh), "target": updated})
}

// deleteSSHHost removes an SSH host for DELETE /api/devices/{nodeId}: unlike a computer, an SSH
// host has no token to revoke, so it is removed outright.
func (s *Server) deleteSSHHost(w http.ResponseWriter, r *http.Request, caller auth.Principal, dev db.PairedDeviceRow) {
	previous, _ := s.db.DeviceAudience(r.Context(), dev.NodeID, dev.WorkspaceID)
	tgt, err := s.db.SSHTargetForNode(r.Context(), dev.NodeID)
	if err == nil {
		if s.coordinator != nil {
			if threadIDs, lerr := s.db.ListThreadIDsByTarget(r.Context(), tgt.ID); lerr == nil {
				for _, tid := range threadIDs {
					if s.coordinator.IsTurnActive(tid) {
						writeError(w, http.StatusConflict, "target_in_use", "stop running turns on this host before removing it")
						return
					}
				}
			}
		}
		if s.warmPool != nil {
			s.warmPool.EvictTarget(tgt.ID)
		}
		if derr := s.db.DeleteSSHHost(r.Context(), tgt.ID); derr != nil {
			switch {
			case errors.Is(derr, db.ErrTargetHasNoFallback):
				writeError(w, http.StatusConflict, "target_in_use", derr.Error())
			default:
				handleDBError(w, derr, "device not found")
			}
			return
		}
	} else if derr := s.db.DeleteNode(r.Context(), dev.NodeID); derr != nil {
		handleDBError(w, derr, "device not found")
		return
	}
	target.CloseSSHConnections()
	s.telemetry.Audit(telemetry.AuditEntry{
		Time: time.Now().UTC(), WorkspaceID: dev.WorkspaceID, ActorKind: string(caller.Kind), ActorID: caller.UserID,
		Action: "ssh_host.delete", Resource: "node:" + dev.NodeID, Outcome: "allowed",
	})
	s.deviceAccessChanged(dev, previous)
	revoked := dev
	now := time.Now().UTC()
	revoked.RevokedAt = &now
	writeJSON(w, http.StatusOK, s.pairedDeviceWithOwner(r.Context(), revoked))
}

func (s *Server) broadcastSSHHost(tgt protocol.ExecutionTarget, dev db.PairedDeviceRow) {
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
	if personalDevice(dev) {
		ev.OnlyUserID = dev.OwnerUserID
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

// probeSSHHostAsync checks a just-added host (harnesses, reachability) in the background.
func (s *Server) probeSSHHostAsync(targetID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, _ = s.probeAndPersistTarget(ctx, targetID)
}

// SSH nodes are virtual. Only the persisted probe and key state tell us
// whether a host is reachable, independent of the connected daemon list.
func (s *Server) sshNodeStatus(ctx context.Context, n protocol.NodeInfo) protocol.NodeInfo {
	view := pairedDevice{LastSeenAt: n.LastSeenAt}
	s.sshHostDeviceFields(ctx, &view, db.PairedDeviceRow{NodeID: n.ID, Kind: n.Kind})
	n.Status = protocol.NodeStatusOffline
	if view.Online {
		n.Status = protocol.NodeStatusOnline
	}
	n.LastSeenAt = view.LastSeenAt
	return n
}

// sshHostDeviceFields adds what an SSH host row shows: its address and whether it has a key.
func (s *Server) sshHostDeviceFields(ctx context.Context, out *pairedDevice, n db.PairedDeviceRow) {
	if n.Kind != "ssh" || s.db == nil {
		return
	}
	tgt, err := s.db.SSHTargetForNode(ctx, n.NodeID)
	if err != nil || tgt.SSH == nil {
		out.SSH = &pairedDeviceSSH{NeedsKey: true}
		out.Online = false
		return
	}
	ssh := &pairedDeviceSSH{
		TargetID:           tgt.ID,
		Host:               tgt.SSH.Host,
		Port:               tgt.SSH.Port,
		User:               tgt.SSH.User,
		HostKeyFingerprint: tgt.SSH.HostKeyFingerprint,
		KeyFingerprint:     tgt.SSH.KeyFingerprint,
		NeedsKey:           !tgt.SSH.HasKey || strings.TrimSpace(tgt.SSH.HostKey) == "",
	}
	if ssh.Host == "" {
		ssh.Host = tgt.SSH.HostAlias
	}
	if ssh.Port == 0 {
		ssh.Port = 22
	}
	out.SSH = ssh
	switch {
	case ssh.NeedsKey:
		out.Online = false
	case tgt.Status == protocol.TargetStatusOnline:
		out.Online = true
	default:
		out.Online = false
		ssh.Error = strings.TrimSpace(tgt.Error)
	}
	if tgt.LastProbedAt != "" && out.Online {
		out.LastSeenAt = tgt.LastProbedAt
	}
}

// requireSSHHostRoutes mounts the SSH host routes.
func (s *Server) mountSSHHostRoutes(api chi.Router) {
	api.Post("/devices/ssh/test", s.handleTestSSHHost)
	api.Post("/devices/ssh", s.handleCreateSSHHost)
	api.Put("/devices/{nodeId}/ssh-key", s.handleSetSSHHostKey)
}
