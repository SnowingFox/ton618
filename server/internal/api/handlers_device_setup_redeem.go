package api

import (
	"context"
	"encoding/json"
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

func (s *Server) writeSetupKeyStatus(ctx context.Context, st setupKeyStatus, ttl time.Duration) error {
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

func (s *Server) readSetupKeyStatus(ctx context.Context, id string) (setupKeyStatus, bool, error) {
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

// recordSetupKeyResolution records that grant resolved to nodeID (either newly paired or
// already registered) so the Add a device dialog can read the outcome via GET /setup-keys/{id}.
func (s *Server) recordSetupKeyResolution(ctx context.Context, grant setupKeyGrant, status, nodeID string) {
	if strings.TrimSpace(grant.ID) == "" {
		return
	}
	ttl := time.Until(grant.ExpiresAt)
	if ttl < setupKeyResolvedTTL {
		ttl = setupKeyResolvedTTL
	}
	_ = s.writeSetupKeyStatus(ctx, setupKeyStatus{
		ID:          grant.ID,
		WorkspaceID: grant.WorkspaceID,
		UserID:      grant.UserID,
		Status:      status,
		NodeID:      nodeID,
		ExpiresAt:   grant.ExpiresAt,
	}, ttl)
}

func deviceMatchesSetupKeyOwner(dev db.PairedDeviceRow, grant setupKeyGrant, authMode, localOwnerUserID string) bool {
	if dev.OwnerUserID != "" {
		return dev.OwnerUserID == grant.UserID
	}
	// Legacy local-mode device rows without an owner belong only to the local owner.
	return authMode != "jwt" && localOwnerUserID != "" && grant.UserID == localOwnerUserID
}

// redeemSetupKeyForDevice atomically validates key against dev's workspace and owner, then
// consumes the key (single use). On workspace/user mismatch the key is NOT consumed so the
// daemon can immediately fall back to pairing fresh into the setup key's workspace/account.
func (s *Server) redeemSetupKeyForDevice(ctx context.Context, key string, dev db.PairedDeviceRow) (setupKeyGrant, error) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, setupKeyPrefix) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	kvKey := setupKeyKV + sha256Hex(key)
	var grant setupKeyGrant
	err := s.withSetupKeyLock(ctx, kvKey, func() error {
		values := s.kvValues()
		if values == nil {
			return errSetupKeyInvalid
		}
		raw, ok, err := values.GetValue(ctx, kvKey)
		if err != nil || !ok {
			return errSetupKeyInvalid
		}
		if err := json.Unmarshal(raw, &grant); err != nil || grant.UserID == "" || grant.WorkspaceID == "" {
			_ = values.DeleteValue(ctx, kvKey)
			return errSetupKeyInvalid
		}
		if !time.Now().Before(grant.ExpiresAt) {
			_ = values.DeleteValue(ctx, kvKey)
			return errSetupKeyInvalid
		}
		// Re-check minter's workspace membership (TON-105), same as handlePairStart.
		if _, memErr := s.db.GetWorkspaceMemberRole(ctx, grant.WorkspaceID, grant.UserID); memErr != nil {
			if !errors.Is(memErr, db.ErrNotFound) {
				return memErr
			}
			if !(s.cfg.AuthMode != "jwt" && grant.UserID == s.userID) {
				_ = values.DeleteValue(ctx, kvKey)
				return errSetupKeyInvalid
			}
		}
		if dev.WorkspaceID != grant.WorkspaceID ||
			!deviceMatchesSetupKeyOwner(dev, grant, s.cfg.AuthMode, s.userID) ||
			(dev.Access == db.DeviceSelected && !s.db.DeviceAllows(ctx, dev.NodeID, dev.WorkspaceID, grant.UserID)) {
			return errSetupKeyMismatch
		}
		if err := values.DeleteValue(ctx, kvKey); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return setupKeyGrant{}, err
	}
	s.recordSetupKeyResolution(ctx, grant, setupKeyStatusAlreadyPaired, dev.NodeID)
	return grant, nil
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
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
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
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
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
		default:
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		}
		return
	}

	if s.telemetry != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: dev.WorkspaceID, ActorKind: string(p.Kind), ActorID: dev.NodeID,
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

	view := s.pairedDeviceJSON(dev)
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"setupKeyId":    grant.ID,
		"nodeId":        dev.NodeID,
		"name":          dev.Name,
		"alreadyPaired": true,
		"device":        view,
	})
}

// GET /api/devices/setup-keys/{id} → {id, status, nodeId?, alreadyPaired?, device?, expiresAt}
// Lets the Add a device dialog check whether a setup key it minted was redeemed against an
// already-registered device (or paired a new device), scoped strictly to the minter's user
// and workspace (TON-334).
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
	st, found, err := s.readSetupKeyStatus(ctx, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	if !found || st.WorkspaceID != wsID || st.UserID != userID {
		writeError(w, http.StatusNotFound, "not_found", "setup key not found")
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	switch st.Status {
	case setupKeyStatusPending:
		status := setupKeyStatusPending
		if !time.Now().Before(st.ExpiresAt) {
			status = setupKeyStatusExpired
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":        st.ID,
			"status":    status,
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
			"device":        s.pairedDeviceJSON(dev),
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
