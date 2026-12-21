package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// setupKeyCallerIdentity returns the workspace and user id for a signed-in user calling
// /api/devices/setup-keys endpoints.
func (s *Server) setupKeyCallerIdentity(r *http.Request, caller auth.Principal) (wsID, userID string) {
	wsID = s.callerWorkspaceID(r)
	if wsID == "" {
		wsID = caller.WorkspaceID
	}
	if wsID == "" {
		wsID = s.workspaceID
	}
	userID = caller.UserID
	if userID == "" && caller.Kind == auth.PrincipalLocalOwner {
		userID = s.userID
	}
	return wsID, userID
}

func (s *Server) writeKVSetupKeyStatus(ctx context.Context, st setupKeyStatus, ttl time.Duration) error {
	values := s.kvValues()
	if values == nil || strings.TrimSpace(st.ID) == "" {
		return nil
	}
	if ttl <= 0 {
		ttl = setupKeyResolvedTTL
	}
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return values.SetValue(ctx, setupKeyStatusKV+st.ID, raw, ttl)
}

func (s *Server) readKVSetupKeyStatus(ctx context.Context, id string) (setupKeyStatus, bool, error) {
	values := s.kvValues()
	if values == nil || strings.TrimSpace(id) == "" {
		return setupKeyStatus{}, false, nil
	}
	raw, ok, err := values.GetValue(ctx, setupKeyStatusKV+id)
	if err != nil || !ok {
		return setupKeyStatus{}, false, err
	}
	var st setupKeyStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return setupKeyStatus{}, false, nil
	}
	return st, true, nil
}

// recordKVSetupKeyResolution writes resolution state for legacy KV setup keys with bounded
// retries and surfaces persistent write failures instead of leaving the dialog stranded (M5).
func (s *Server) recordKVSetupKeyResolution(ctx context.Context, grant setupKeyGrant, status, nodeID string) error {
	if strings.TrimSpace(grant.ID) == "" {
		return nil
	}
	ttl := grant.ExpiresAt.Sub(s.setupKeyNow())
	if ttl < setupKeyResolvedTTL {
		ttl = setupKeyResolvedTTL
	}
	st := setupKeyStatus{
		ID:          grant.ID,
		WorkspaceID: grant.WorkspaceID,
		UserID:      grant.UserID,
		Status:      status,
		NodeID:      nodeID,
		ExpiresAt:   grant.ExpiresAt.UTC(),
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := s.writeKVSetupKeyStatus(ctx, st, ttl); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt+1) * 25 * time.Millisecond):
			}
		}
	}
	return lastErr
}

// markSetupKeyFailed marks a consumed setup key as failed if downstream pairing persistence
// errors out, so the dialog sees a terminal failure instead of staying pending forever (M5).
func (s *Server) markSetupKeyFailed(ctx context.Context, grant setupKeyGrant, source setupKeySource) {
	if strings.TrimSpace(grant.ID) == "" {
		return
	}
	bgCtx := context.WithoutCancel(ctx)
	if source == setupKeySourceDB && s.db != nil {
		_ = s.db.MarkDeviceSetupKeyStatus(bgCtx, grant.ID, db.SetupKeyFailed, "", s.setupKeyNow())
		return
	}
	_ = s.recordKVSetupKeyResolution(bgCtx, grant, setupKeyStatusFailed, "")
}

// invalidateSetupKeyForRemovedMember burns a key whose minter is no longer in the workspace.
func (s *Server) invalidateSetupKeyForRemovedMember(ctx context.Context, grant setupKeyGrant, source setupKeySource, rawKey string) {
	if source == setupKeySourceDB && s.db != nil {
		_ = s.db.MarkDeviceSetupKeyStatus(context.WithoutCancel(ctx), grant.ID, db.SetupKeyFailed, "", s.setupKeyNow())
		return
	}
	_, _, _ = s.takeKVSetupKey(context.WithoutCancel(ctx), setupKeyKV+sha256Hex(strings.TrimSpace(rawKey)))
	_ = s.recordKVSetupKeyResolution(context.WithoutCancel(ctx), grant, setupKeyStatusFailed, "")
}

func deviceMatchesSetupKeyOwner(dev db.PairedDeviceRow, grant setupKeyGrant, authMode, localOwnerUserID string) bool {
	if dev.OwnerUserID != "" {
		return dev.OwnerUserID == grant.UserID
	}
	// Legacy local-mode device rows without an owner belong only to the local owner.
	return authMode != "jwt" && localOwnerUserID != "" && grant.UserID == localOwnerUserID
}

func sameMemberSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	sa := append([]string(nil), a...)
	sb := append([]string(nil), b...)
	sort.Strings(sa)
	sort.Strings(sb)
	return slices.Equal(sa, sb)
}

func deviceMatchesSetupKeyScope(dev db.PairedDeviceRow, grant setupKeyGrant) bool {
	if dev.Access != grant.Access {
		return false
	}
	if grant.Access == db.DeviceSelected {
		return sameMemberSet(dev.MemberUserIDs, grant.MemberUserIDs)
	}
	return true
}

// resolveLiveSetupKeyRole verifies that grant.UserID is still a member of grant.WorkspaceID and
// returns whether they currently hold admin/owner rights (TON-105, TON-331, M2).
func (s *Server) resolveLiveSetupKeyRole(ctx context.Context, grant setupKeyGrant) (isMember bool, isAdmin bool, err error) {
	role, err := s.db.GetWorkspaceMemberRole(ctx, grant.WorkspaceID, grant.UserID)
	if err == nil {
		return true, auth.Role(role).AtLeast(auth.RoleAdmin), nil
	}
	if errors.Is(err, db.ErrNotFound) {
		if s.cfg.AuthMode != "jwt" && grant.UserID == s.userID {
			return true, true, nil
		}
		return false, false, nil
	}
	return false, false, err
}

// redeemSetupKeyForDevice validates key against dev's workspace, owner, live permissions, and
// requested sharing scope (M1, M2), then atomically claims the key and records resolution state
// in one conditional UPDATE ... RETURNING (H1, M5). Mismatches and scope conflicts leave the
// key unconsumed.
func (s *Server) redeemSetupKeyForDevice(ctx context.Context, key string, dev db.PairedDeviceRow) (setupKeyGrant, error) {
	grant, source, err := s.peekSetupKey(ctx, key)
	if err != nil {
		return setupKeyGrant{}, err
	}

	isMember, liveAdmin, err := s.resolveLiveSetupKeyRole(ctx, grant)
	if err != nil {
		return setupKeyGrant{}, err
	}
	if !isMember {
		s.invalidateSetupKeyForRemovedMember(ctx, grant, source, key)
		return setupKeyGrant{}, errSetupKeyInvalid
	}

	// Account / workspace ownership check runs before scope checks so keys from another
	// workspace or user always yield setup_key_mismatch without revealing existing device scope.
	if dev.WorkspaceID != grant.WorkspaceID || !deviceMatchesSetupKeyOwner(dev, grant, s.cfg.AuthMode, s.userID) {
		return setupKeyGrant{}, errSetupKeyMismatch
	}
	if dev.Access == db.DeviceSelected {
		allowed, allowErr := s.db.DeviceAllowsChecked(ctx, dev.NodeID, dev.WorkspaceID, grant.UserID)
		if allowErr != nil {
			return setupKeyGrant{}, allowErr
		}
		if !allowed {
			return setupKeyGrant{}, errSetupKeyMismatch
		}
	}

	// Live sharing-role & selected-member validation (TON-331, M2).
	if grant.Access != deviceAccessPrivate && !liveAdmin {
		return setupKeyGrant{}, errSetupKeyForbidden
	}
	if grant.Access == db.DeviceSelected && len(grant.MemberUserIDs) > 0 {
		if err := s.db.ValidateDeviceMembers(ctx, grant.WorkspaceID, grant.MemberUserIDs); err != nil {
			if errors.Is(err, db.ErrDeviceMembers) {
				return setupKeyGrant{}, errSetupKeyInvalidMembers
			}
			return setupKeyGrant{}, err
		}
	}
	if !deviceMatchesSetupKeyScope(dev, grant) {
		return setupKeyGrant{}, errSetupKeyScopeConflict
	}

	// Atomic final claim: only one racing consumer can win a live, unexpired key, and DB claims
	// persist status='already_paired' + node_id in the same UPDATE ... RETURNING statement.
	claimed, err := s.claimSetupKeyAtomic(ctx, key, source, db.SetupKeyAlreadyPaired, dev.NodeID)
	if err != nil {
		return setupKeyGrant{}, err
	}
	return claimed, nil
}

// POST /api/devices/setup-keys/redeem {setupKey} (Authorization: Bearer <node token>)
// Called by an already-paired ton618-daemon when `pair --server <url> --key <key>` runs against
// the same server (TON-334). Marks the setup key used and links it to the existing device so
// the Add a device dialog resolves instead of waiting until expiry.
func (s *Server) handleRedeemSetupKey(w http.ResponseWriter, r *http.Request) {
	p, err := s.principal(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid node token")
		return
	}
	if p.Kind != auth.PrincipalNode {
		writeError(w, http.StatusForbidden, "forbidden", "node token required")
		return
	}
	if p.NodeKind != "device" || strings.TrimSpace(p.NodeID) == "" {
		writeError(w, http.StatusForbidden, "forbidden", "only device nodes can redeem a setup key")
		return
	}
	if !s.pairing.allowStart("redeem:"+s.clientIP(r)) || !s.pairing.allowStart("redeem-node:"+p.NodeID) {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many pairing requests; try again in a minute")
		return
	}
	var in struct {
		SetupKey string `json:"setupKey"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	if strings.TrimSpace(in.SetupKey) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "setupKey is required")
		return
	}
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database unavailable")
		return
	}
	ctx := r.Context()
	dev, err := s.db.GetPairedDevice(ctx, p.NodeID)
	if errors.Is(err, db.ErrNotFound) || (err == nil && (dev.Kind != "device" || dev.RevokedAt != nil)) {
		writeError(w, http.StatusUnauthorized, "node_revoked", "this computer's pairing was revoked")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to verify device pairing")
		return
	}
	if p.WorkspaceID != "" && dev.WorkspaceID != p.WorkspaceID {
		writeError(w, http.StatusUnauthorized, "node_revoked", "this computer's pairing is no longer valid")
		return
	}

	grant, err := s.redeemSetupKeyForDevice(ctx, in.SetupKey, dev)
	if err != nil {
		switch {
		case errors.Is(err, errSetupKeyInvalid):
			writeError(w, http.StatusUnauthorized, "invalid_setup_key", "this setup key expired or was already used; copy a fresh command from Add a device")
		case errors.Is(err, errSetupKeyMismatch):
			writeError(w, http.StatusForbidden, "setup_key_mismatch", "this setup key belongs to another workspace or user")
		case errors.Is(err, errSetupKeyForbidden):
			writeError(w, http.StatusForbidden, "forbidden", "only admins can share devices")
		case errors.Is(err, errSetupKeyInvalidMembers):
			writeError(w, http.StatusBadRequest, "invalid_device_members", db.ErrDeviceMembers.Error())
		case errors.Is(err, errSetupKeyScopeConflict):
			writeError(w, http.StatusConflict, "setup_key_scope_conflict", "this device is already paired with different sharing settings; update sharing on Devices or re-run with --force")
		default:
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to redeem setup key")
		}
		return
	}

	if s.telemetry != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: s.setupKeyNow(), WorkspaceID: dev.WorkspaceID, ActorKind: string(p.Kind), ActorID: dev.NodeID,
			Action: "node.setup_key_redeem", Resource: "node:" + dev.NodeID, Outcome: "allowed",
			Detail: map[string]any{"setupKeyId": grant.ID, "userId": grant.UserID},
		})
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: grant.WorkspaceID,
			OnlyUserID:  grant.UserID,
			Type:        "device.pairing",
			NodeID:      dev.NodeID,
			Status:      setupKeyStatusAlreadyPaired,
		})
	}

	// Minimal acknowledgement for the daemon (M3): omits full device/sharing projections.
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"setupKeyId":    grant.ID,
		"nodeId":        dev.NodeID,
		"name":          dev.Name,
		"alreadyPaired": true,
	})
}

func (s *Server) lookupSetupKeyStatus(ctx context.Context, id string) (setupKeyStatus, bool, error) {
	if s.db != nil {
		row, err := s.db.GetDeviceSetupKeyByID(ctx, id)
		if err == nil {
			return setupKeyStatus{
				ID:          row.ID,
				WorkspaceID: row.WorkspaceID,
				UserID:      row.UserID,
				Status:      row.Status,
				NodeID:      row.NodeID,
				ExpiresAt:   row.ExpiresAt.UTC(),
			}, true, nil
		}
		if !errors.Is(err, db.ErrNotFound) {
			return setupKeyStatus{}, false, err
		}
	}
	return s.readKVSetupKeyStatus(ctx, id)
}

// GET /api/devices/setup-keys/{id} → {id, status, nodeId?, alreadyPaired?, device?, expiresAt}
// Lets the Add a device dialog check whether a setup key it minted was redeemed against an
// already-registered device (or paired a new device), scoped strictly to the minter's user
// and workspace, using role-based device projection (M3).
func (s *Server) handleGetSetupKeyStatus(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	wsID, userID := s.setupKeyCallerIdentity(r, caller)
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to add a device")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusNotFound, "not_found", "setup key not found")
		return
	}
	ctx := r.Context()
	st, found, err := s.lookupSetupKeyStatus(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to load setup key status")
		return
	}
	if !found || st.WorkspaceID != wsID || st.UserID != userID {
		writeError(w, http.StatusNotFound, "not_found", "setup key not found")
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	switch st.Status {
	case setupKeyStatusPending, setupKeyStatusClaiming:
		status := setupKeyStatusPending
		if !s.setupKeyNow().Before(st.ExpiresAt) {
			status = setupKeyStatusExpired
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        st.ID,
			"status":    status,
			"expiresAt": st.ExpiresAt.Format(time.RFC3339),
		})
	case setupKeyStatusFailed:
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        st.ID,
			"status":    setupKeyStatusFailed,
			"expiresAt": st.ExpiresAt.Format(time.RFC3339),
		})
	case setupKeyStatusAlreadyPaired, setupKeyStatusPaired:
		if s.db == nil || st.NodeID == "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"id":        st.ID,
				"status":    setupKeyStatusExpired,
				"expiresAt": st.ExpiresAt.Format(time.RFC3339),
			})
			return
		}
		dev, err := s.db.GetPairedDevice(ctx, st.NodeID)
		if err != nil || dev.WorkspaceID != st.WorkspaceID || dev.RevokedAt != nil || !s.canSeeDevice(ctx, caller, dev) {
			writeJSON(w, http.StatusOK, map[string]any{
				"id":        st.ID,
				"status":    setupKeyStatusExpired,
				"expiresAt": st.ExpiresAt.Format(time.RFC3339),
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":            st.ID,
			"status":        st.Status,
			"nodeId":        dev.NodeID,
			"alreadyPaired": st.Status == setupKeyStatusAlreadyPaired,
			"device":        s.deviceForCaller(caller, dev),
			"expiresAt":     st.ExpiresAt.Format(time.RFC3339),
		})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        st.ID,
			"status":    setupKeyStatusExpired,
			"expiresAt": st.ExpiresAt.Format(time.RFC3339),
		})
	}
}
