package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Device pairing (approval codes) for `ton618-daemon pair`:
//
//  1. The daemon calls POST /devices/pair/start (unauthenticated, rate-limited per IP) and
//     shows the code; it keeps the pollSecret (only its sha256 is stored).
//  2. A signed-in user approves the code (POST /devices/pairings/{code}/approve). TON-121: the
//     code is the proof that the approver is looking at the computer being added. It is shown
//     only by the daemon and never listed to other users, and an approval must name it (a
//     pairing id alone is refused). A keyless pairing belongs to no workspace until then: the
//     user who types its code adds the device to their own workspace as theirs. Single use,
//     5 minutes, wrong guesses rate-limited per user. The server picks node id
//     `device-<32hex>` / `pool-<32hex>`, registers the node row and mints a node token through
//     auth.Authenticator.
//  3. The daemon's next POST /devices/pair/poll claims the pairing (exactly once, CAS in the
//     DB) and receives the token. Later polls see status "claimed" and no token.
//
// The plaintext token lives only in process memory (pairingState) between approval and claim,
// at most until the code's expiry. If the server restarts in between, the claiming poll
// revokes the lost token and mints a fresh one, so nothing secret is ever written to the DB.

const (
	pairingTTL          = 5 * time.Minute
	pairStartPerMinute  = 10                        // keyless pair/start per client IP
	approveFailsPerMin  = 10                        // wrong codes per approving user (and per client IP) before a minute's pause
	maxPendingPairings  = 1000                      // keyless, server-wide; each client IP holds at most 10/min × 5 min
	pairingCodeLetters  = "ABCDEFGHJKMNPQRSTUVWXYZ" // no I, L, O
	pairingCodeDigits   = "23456789"                // no 0, 1
	deviceAccessShared  = "shared"
	deviceAccessPrivate = "personal"
)

// normalizePairKind accepts only devices: pool hosts ran the docker machines, which are retired
// (TON-207). Existing pool nodes keep working as shared devices; no new ones are paired.
func normalizePairKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "device":
		return "device", true
	}
	return "", false
}

func normalizeAccess(access string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "", deviceAccessPrivate:
		return deviceAccessPrivate, true
	case db.DeviceSelected:
		return db.DeviceSelected, true
	case deviceAccessShared, "workspace":
		return deviceAccessShared, true
	}
	return "", false
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// principal returns the caller: the auth middleware's principal when present, else the
// configured authenticator's view of the request (local owner with NoopAuthenticator).
func (s *Server) principal(r *http.Request) (auth.Principal, error) {
	if p := auth.FromContext(r.Context()); p.Kind != auth.PrincipalAnonymous {
		return p, nil
	}
	return s.auth.Resolve(r)
}

// requireUser returns the calling user (local owner or API-key user) or writes 401/403.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, err := s.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to manage devices")
		return auth.Principal{}, false
	}
	switch p.Kind {
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		p.UserID = s.principalUserID(p)
		if p.UserID == "" {
			writeError(w, http.StatusForbidden, "forbidden", "a device requires a user")
			return auth.Principal{}, false
		}
		return p, true
	}
	writeError(w, http.StatusForbidden, "forbidden", "only users can manage devices")
	return auth.Principal{}, false
}

func isWorkspaceAdmin(p auth.Principal) bool {
	return p.Kind == auth.PrincipalLocalOwner || p.Role.AtLeast(auth.RoleAdmin)
}

func (s *Server) broadcastPairing(p db.DevicePairing) {
	if s.realtimeHub == nil {
		return
	}
	// A keyless pairing (and its code) belongs to no tenant on a multi-tenant server: its code
	// is the only proof of presence, so it is never pushed to anyone (TON-121).
	if s.cfg.AuthMode == "jwt" && p.WorkspaceID == s.workspaceID {
		return
	}
	cp := p
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: p.WorkspaceID,
		Type:        "device.pairing",
		Pairing:     &cp,
		Status:      p.Status,
	})
}

func (s *Server) approveURL(r *http.Request, code string) string {
	base := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	// The link opens the approve dialog without the code: the approver types the code the
	// device shows (TON-121), so a shared or leaked link alone approves nothing. In local mode
	// (one human, pairings listed) the code is kept so the link opens that request.
	if s.cfg.AuthMode == "jwt" {
		return base + "/devices?approve=code"
	}
	return base + "/devices?pair=" + url.QueryEscape(code)
}

// POST /api/devices/pair/start (unauthenticated)
func (s *Server) handlePairStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hostname string `json:"hostname"`
		OS       string `json:"os"`
		Arch     string `json:"arch"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
		SetupKey string `json:"setupKey"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Rate limits are per real client (CF-Connecting-IP only when explicitly trusted). A setup key
	// has its own bucket, so anonymous keyless starts never block someone adding a device with a key.
	bucket := s.clientIP(r)
	if strings.TrimSpace(in.SetupKey) != "" {
		bucket = "key:" + bucket
	}
	if !s.pairing.allowStart(bucket) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing requests; try again in a minute")
		return
	}
	kind, ok := normalizePairKind(in.Kind)
	if !ok {
		msg := "kind must be device"
		if strings.EqualFold(strings.TrimSpace(in.Kind), "pool") {
			msg = "pool hosts are retired with the docker machines; pair it as a shared device instead"
		}
		writeError(w, http.StatusBadRequest, "validation_error", msg)
		return
	}
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database unavailable")
		return
	}
	ctx := r.Context()
	now := time.Now().UTC()
	expired, _ := s.db.ExpireDevicePairings(ctx, now)
	for _, p := range expired {
		s.broadcastPairing(p)
	}
	// A setup key (minted in the Add a device dialog) carries who is adding the device, to
	// which workspace and with what scope: the pairing is approved on the spot. A keyless
	// pairing is parked in the server's own workspace (the row needs one) but belongs to no
	// tenant: it is never listed to anyone in jwt mode and is approved only by its code.
	var (
		key       *setupKeyGrant
		keySource setupKeySource
		keyNodeID string
	)
	pairWS := s.workspaceID
	if raw := strings.TrimSpace(in.SetupKey); raw != "" {
		grant, source, err := s.peekSetupKey(ctx, raw)
		if err != nil {
			if errors.Is(err, errSetupKeyInvalid) {
				writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key expired or was already used; copy a fresh command from Add a device")
				return
			}
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify setup key")
			return
		}
		// The grant is re-checked against the minter's live membership before claiming (TON-105, H1):
		// a key minted by someone removed since, or demoted from admin, does not add their device.
		isMember, liveAdmin, err := s.resolveLiveSetupKeyRole(ctx, grant)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify workspace membership")
			return
		}
		if !isMember {
			s.invalidateSetupKeyForRemovedMember(ctx, grant, source, raw)
			writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key's owner is no longer a member of the workspace; copy a fresh command from Add a device")
			return
		}
		grant.Admin = liveAdmin
		if !liveAdmin && grant.Access != deviceAccessPrivate {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can share devices")
			return
		}
		if kind == "pool" && !grant.Admin {
			writeError(w, http.StatusForbidden, "forbidden", "only admins can add hosts for cloud machines")
			return
		}
		if !s.validateDeviceSharing(w, r, grant.WorkspaceID, grant.Admin, grant.Access, grant.MemberUserIDs) {
			return
		}
		nodeID, err := newDeviceNodeID(kind)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to allocate device id")
			return
		}
		claimStatus := db.SetupKeyClaiming
		if source == setupKeySourceKV {
			claimStatus = setupKeyStatusPaired
		}
		claimed, err := s.claimSetupKeyAtomic(ctx, raw, source, claimStatus, nodeID)
		if err != nil {
			if errors.Is(err, errSetupKeyInvalid) {
				writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key expired or was already used; copy a fresh command from Add a device")
				return
			}
			writeError(w, http.StatusServiceUnavailable, "service_unavailable", "temporarily unable to claim setup key")
			return
		}
		claimed.Admin = liveAdmin
		key = &claimed
		keySource = source
		keyNodeID = nodeID
		pairWS = claimed.WorkspaceID
	} else if pending, err := s.db.ListPendingDevicePairings(ctx, s.workspaceID, now); err == nil && len(pending) >= maxPendingPairings {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pending pairings")
		return
	}

	pollSecret, err := randomToken(32)
	if err != nil {
		if key != nil {
			s.markSetupKeyFailed(ctx, *key, keySource, keyNodeID)
		}
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to create pairing")
		return
	}
	var created db.DevicePairing
	for attempt := 0; ; attempt++ {
		code, err := newPairingCode()
		if err != nil {
			if key != nil {
				s.markSetupKeyFailed(ctx, *key, keySource, keyNodeID)
			}
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to create pairing")
			return
		}
		created, err = s.db.CreateDevicePairing(ctx, db.DevicePairing{
			ID:             uuid.NewString(),
			WorkspaceID:    pairWS,
			Code:           code,
			PollSecretHash: sha256Hex(pollSecret),
			Hostname:       clip(in.Hostname, 255),
			OS:             clip(in.OS, 64),
			Arch:           clip(in.Arch, 64),
			RequestedName:  clip(in.Name, 255),
			Kind:           kind,
			ExpiresAt:      now.Add(pairingTTL),
		})
		if errors.Is(err, db.ErrPairingCodeTaken) && attempt < 5 {
			continue
		}
		if err != nil {
			if key != nil {
				s.markSetupKeyFailed(ctx, *key, keySource, keyNodeID)
			}
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to create pairing")
			return
		}
		break
	}
	if key != nil {
		access := key.Access
		if kind == "pool" {
			access = deviceAccessShared // pool hosts run everyone's machines
		}
		caller := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: key.WorkspaceID, UserID: key.UserID}
		setupKeyID := ""
		if keySource == setupKeySourceDB {
			setupKeyID = key.ID
		}
		if _, err := s.approvePairingForNode(ctx, caller, created, key.WorkspaceID, "", access, key.MemberUserIDs, keyNodeID, setupKeyID); err != nil {
			s.markSetupKeyFailed(ctx, *key, keySource, keyNodeID)
			writePairingDecisionError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"pairingId":  created.ID,
			"code":       created.Code,
			"pollSecret": pollSecret,
			"expiresAt":  created.ExpiresAt.UTC().Format(time.RFC3339),
			"approved":   true,
		})
		return
	}
	s.broadcastPairing(created)
	writeJSON(w, http.StatusCreated, map[string]any{
		"pairingId":  created.ID,
		"code":       created.Code,
		"pollSecret": pollSecret,
		"expiresAt":  created.ExpiresAt.UTC().Format(time.RFC3339),
		"approveUrl": s.approveURL(r, created.Code),
	})
}

// POST /api/devices/pair/poll (unauthenticated; proves possession of the poll secret)
func (s *Server) handlePairPoll(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PairingID  string `json:"pairingId"`
		PollSecret string `json:"pollSecret"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ctx := r.Context()
	p, err := s.db.GetDevicePairing(ctx, strings.TrimSpace(in.PairingID))
	if err != nil || subtle.ConstantTimeCompare([]byte(sha256Hex(in.PollSecret)), []byte(p.PollSecretHash)) != 1 {
		// Same answer for unknown ids and wrong secrets.
		writeError(w, http.StatusNotFound, "not_found", "pairing not found")
		return
	}

	now := time.Now().UTC()
	switch p.Status {
	case db.PairingPending:
		if !now.Before(p.ExpiresAt) {
			if expired, _ := s.db.ExpireDevicePairings(ctx, now); len(expired) > 0 {
				for _, e := range expired {
					s.broadcastPairing(e)
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingExpired})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingPending})
	case db.PairingApproved:
		claimed, ok, err := s.db.ClaimDevicePairing(ctx, p.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if !ok {
			// Another poll claimed it first.
			writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingClaimed, "nodeId": p.NodeID})
			return
		}
		token, err := s.claimToken(ctx, claimed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "token_unavailable", err.Error())
			return
		}
		s.broadcastPairing(claimed)
		// The device shows who added it and where, so a person who sees a stranger's name
		// knows at once that someone else typed their code (TON-121).
		approvedBy, workspaceName := "", ""
		if u, err := s.db.GetUser(ctx, claimed.ApprovedBy); err == nil {
			approvedBy = strings.TrimSpace(u.Email)
			if approvedBy == "" {
				approvedBy = strings.TrimSpace(u.Name)
			}
		}
		if ws, err := s.db.GetWorkspace(ctx, claimed.WorkspaceID); err == nil {
			workspaceName = strings.TrimSpace(ws.Name)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": db.PairingApproved, "nodeId": claimed.NodeID, "token": token,
			"approvedBy": approvedBy, "workspaceName": workspaceName,
		})
	case db.PairingClaimed:
		writeJSON(w, http.StatusOK, map[string]any{"status": db.PairingClaimed, "nodeId": p.NodeID})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": p.Status})
	}
}

// claimToken hands out the token minted at approval, or (after a server restart lost it)
// revokes whatever was minted for the node and mints a fresh one.
func (s *Server) claimToken(ctx context.Context, p db.DevicePairing) (string, error) {
	// Never re-mint credentials if enrollment failed, or the device was
	// revoked between approval and the first daemon poll.
	dev, err := s.db.GetPairedDevice(ctx, p.NodeID)
	if err != nil || dev.RevokedAt != nil || dev.WorkspaceID != p.WorkspaceID || dev.OwnerUserID != p.ApprovedBy {
		return "", errors.New("device enrollment unavailable")
	}
	if t, ok := s.pairing.takeToken(p.ID); ok && t.nodeID == p.NodeID {
		return t.token, nil
	}
	if err := s.auth.RevokeNodeTokens(ctx, p.NodeID); err != nil {
		return "", err
	}
	return s.auth.IssueNodeToken(ctx, p.WorkspaceID, p.NodeID, p.Kind, "", 0, 0)
}

// errPairingCodeRequired: an approval named a pairing by id instead of the code shown on the
// device (TON-121: the code is what proves the approver sees the computer being added).
var errPairingCodeRequired = errors.New("approve with the code shown on the device")

// errPairingTooManyGuesses: the caller typed too many wrong codes in the last minute.
var errPairingTooManyGuesses = errors.New("too many wrong codes; wait a minute and check the code on the device")

// findPairingForDecision resolves the pairing an approve/reject names, for caller.
//   - By code (what the daemon prints, case-insensitive, dash optional): a keyless pairing
//     (parked in the server's workspace) or one in the caller's own workspace.
//   - By id: only a pairing already in the caller's own workspace, and in jwt mode never a
//     keyless one (ids appear in links and events; the code alone proves presence).
//
// Anything else is ErrNotFound, and a code miss counts toward the caller's guess limit.
func (s *Server) findPairingForDecision(ctx context.Context, r *http.Request, caller auth.Principal, callerWS, idOrCode string) (db.DevicePairing, error) {
	idOrCode = strings.TrimSpace(idOrCode)
	who := strings.TrimSpace(caller.UserID)
	if who == "" {
		who = "ws:" + callerWS
	}
	// Wrong codes count per user and per real client address, so many throwaway accounts on
	// one machine don't multiply the guesses.
	ip := "ip:" + s.clientIP(r)
	if s.pairing.approveBlocked(who) || s.pairing.approveBlocked(ip) {
		return db.DevicePairing{}, errPairingTooManyGuesses
	}
	keyless := func(p db.DevicePairing) bool { return p.WorkspaceID == s.workspaceID }
	ownWS := func(p db.DevicePairing) bool { return callerWS != "" && p.WorkspaceID == callerWS }
	if _, err := uuid.Parse(idOrCode); err == nil {
		p, err := s.db.GetDevicePairing(ctx, idOrCode)
		if err != nil {
			return db.DevicePairing{}, err
		}
		if ownWS(p) && !(s.cfg.AuthMode == "jwt" && keyless(p)) {
			return p, nil
		}
		if keyless(p) {
			return db.DevicePairing{}, errPairingCodeRequired
		}
		return db.DevicePairing{}, db.ErrNotFound
	}
	p, err := s.db.FindDevicePairingByCode(ctx, idOrCode)
	if err == nil && (keyless(p) || ownWS(p)) {
		return p, nil
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return db.DevicePairing{}, err
	}
	s.pairing.approveFailed(who)
	s.pairing.approveFailed(ip)
	return db.DevicePairing{}, db.ErrNotFound
}

// GET /api/devices/pairings → pending pairings the caller may decide. In jwt mode keyless
// pairings are never listed (TON-121: anyone could otherwise approve a stranger's computer);
// they are approved by typing the code the device shows. In local mode the one human owns
// the server, so its own pending pairings are listed as before.
func (s *Server) handleListPairings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireUser(w, r); !ok {
		return
	}
	now := time.Now().UTC()
	expired, _ := s.db.ExpireDevicePairings(r.Context(), now)
	for _, p := range expired {
		s.broadcastPairing(p)
	}
	ws := s.callerWorkspaceID(r)
	if s.cfg.AuthMode == "jwt" && (ws == "" || ws == s.workspaceID) {
		writeJSON(w, http.StatusOK, []db.DevicePairing{})
		return
	}
	list, err := s.db.ListPendingDevicePairings(r.Context(), ws, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func writePairingDecisionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPairingCodeRequired):
		writeError(w, http.StatusBadRequest, "pairing_code_required", "Type the code shown on the computer you're adding.")
	case errors.Is(err, errPairingTooManyGuesses):
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many wrong codes. Wait a minute, then type the code shown on the device.")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "No device is waiting with that code. Check the code on the device; codes expire after 5 minutes.")
	case errors.Is(err, db.ErrDeviceMembers):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, db.ErrPairingNotPending):
		writeError(w, http.StatusConflict, "pairing_not_pending", "this pairing was already decided or has expired")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

// POST /api/devices/pairings/{id}/approve  {name?, access?}
func (s *Server) handleApprovePairing(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Name          string   `json:"name"`
		Access        string   `json:"access"`
		MemberUserIDs []string `json:"memberUserIds"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	access, valid := normalizeAccess(in.Access)
	if !valid {
		writeError(w, http.StatusBadRequest, "validation_error", "access must be personal, shared or selected")
		return
	}
	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	p, err := s.findPairingForDecision(ctx, r, caller, wsID, chi.URLParam(r, "id"))
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	// Approve into the approving user's own workspace (a keyless pair/start has none).
	targetWS := wsID
	if targetWS == "" {
		if s.cfg.AuthMode == "jwt" {
			writeError(w, http.StatusNotFound, "not_found", "workspace not found")
			return
		}
		targetWS = p.WorkspaceID
	}
	if p.Kind == "pool" && access != deviceAccessShared {
		// Pool hosts run everyone's machines.
		access = deviceAccessShared
	}
	if !s.validateDeviceSharing(w, r, targetWS, isWorkspaceAdmin(caller), access, in.MemberUserIDs) {
		return
	}
	res, err := s.approvePairing(ctx, caller, p, targetWS, in.Name, access, in.MemberUserIDs)
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type approvedPairing struct {
	Pairing db.DevicePairing `json:"pairing"`
	Device  pairedDevice     `json:"device"`
}

// approvePairing approves pending pairing p into targetWS as caller: it mints the node token
// (held in memory until the daemon's next poll), registers the device node and, for a device
// (not a pool host), its execution target. Callers check permissions and the access first.
func (s *Server) approvePairing(ctx context.Context, caller auth.Principal, p db.DevicePairing, targetWS, requestedName, access string, ids []string) (approvedPairing, error) {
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
	return approvedPairing{Pairing: decided, Device: s.pairedDeviceJSON(device)}, nil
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

// POST /api/devices/pairings/{id}/reject
func (s *Server) handleRejectPairing(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	p, err := s.findPairingForDecision(ctx, r, caller, s.callerWorkspaceID(r), chi.URLParam(r, "id"))
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	decided, err := s.db.DecideDevicePairing(ctx, p.ID, db.PairingRejected, "", caller.UserID, "", time.Now().UTC())
	if err != nil {
		writePairingDecisionError(w, err)
		return
	}
	s.broadcastPairing(decided)
	writeJSON(w, http.StatusOK, decided)
}
