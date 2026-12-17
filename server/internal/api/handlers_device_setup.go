package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// Setup keys (TON-89) let the Add a device dialog hand out one command that connects a computer
// without an approval round trip:
//
//	galaxia-daemon pair --server <url> --key galaxia_dk_…
//
// The dialog mints a key for the signed-in user with the scope they chose (Personal/Shared).
// pair/start with that key creates the pairing in the key's workspace and approves it at once
// as that user, so the daemon gets its node token on its first poll. Keys are single use and
// short-lived; only their sha256 is stored (in kv, so every server instance sees them).

const (
	setupKeyPrefix = "galaxia_dk_"
	// legacySetupKeyPrefix is the pre-rename (TON-187) prefix: a key minted just before the
	// upgrade is still consumed (it is short-lived and single use).
	legacySetupKeyPrefix = "ton_dk_"
	setupKeyTTL          = 15 * time.Minute
	setupKeyKV           = "device-setup-key:"
)

var errSetupKeyInvalid = errors.New("setup key is invalid, expired or already used")

// setupKeyGrant is what a setup key stands for.
type setupKeyGrant struct {
	WorkspaceID string    `json:"workspaceId"`
	UserID      string    `json:"userId"`
	Access      string    `json:"access"`
	Admin       bool      `json:"admin"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// mintSetupKey stores a fresh single-use key for grant and returns its plaintext.
func (s *Server) mintSetupKey(ctx context.Context, grant setupKeyGrant) (string, error) {
	secret, err := randomToken(24)
	if err != nil {
		return "", err
	}
	key := setupKeyPrefix + secret
	raw, err := json.Marshal(grant)
	if err != nil {
		return "", err
	}
	if err := s.kvValues().SetValue(ctx, setupKeyKV+sha256Hex(key), raw, time.Until(grant.ExpiresAt)); err != nil {
		return "", err
	}
	return key, nil
}

// consumeSetupKey returns the grant of key and deletes it (single use). With a shared kv
// (Redis) a lock makes the read-and-delete atomic across server instances.
func (s *Server) consumeSetupKey(ctx context.Context, key string) (setupKeyGrant, error) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, setupKeyPrefix) && !strings.HasPrefix(key, legacySetupKeyPrefix) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	kvKey := setupKeyKV + sha256Hex(key)
	if s.kv != nil {
		tok, err := s.kv.TryLock(ctx, kvKey+":lock", 10*time.Second)
		if err != nil {
			return setupKeyGrant{}, errSetupKeyInvalid
		}
		defer func() { _ = s.kv.Unlock(context.WithoutCancel(ctx), kvKey+":lock", tok) }()
	} else {
		s.setupKeyMu.Lock()
		defer s.setupKeyMu.Unlock()
	}
	values := s.kvValues()
	raw, ok, err := values.GetValue(ctx, kvKey)
	if err != nil || !ok {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	if err := values.DeleteValue(ctx, kvKey); err != nil {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	var grant setupKeyGrant
	if err := json.Unmarshal(raw, &grant); err != nil || grant.UserID == "" || grant.WorkspaceID == "" {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	if !time.Now().Before(grant.ExpiresAt) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	return grant, nil
}

// serverURL is the URL devices reach this server at: the configured public URL, else the
// request's own origin.
func (s *Server) serverURL(r *http.Request) string {
	if pub := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/"); pub != "" {
		return pub
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// POST /api/devices/setup-keys {access?} → {key, expiresAt, serverUrl, access}
func (s *Server) handleCreateSetupKey(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Access string `json:"access"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	access, valid := normalizeAccess(in.Access)
	if !valid {
		writeError(w, http.StatusBadRequest, "validation_error", "access must be personal or shared")
		return
	}
	admin := isWorkspaceAdmin(caller)
	if access == deviceAccessShared && !admin {
		writeError(w, http.StatusForbidden, "forbidden", "only admins can share devices")
		return
	}
	wsID := s.callerWorkspaceID(r)
	if wsID == "" {
		wsID = caller.WorkspaceID
	}
	if wsID == "" {
		wsID = s.workspaceID
	}
	userID := caller.UserID
	if userID == "" && caller.Kind == auth.PrincipalLocalOwner {
		userID = s.userID
	}
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to add a device")
		return
	}
	grant := setupKeyGrant{
		WorkspaceID: wsID,
		UserID:      userID,
		Access:      access,
		Admin:       admin,
		ExpiresAt:   time.Now().UTC().Add(setupKeyTTL),
	}
	key, err := s.mintSetupKey(r.Context(), grant)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":       key,
		"access":    access,
		"expiresAt": grant.ExpiresAt.Format(time.RFC3339),
		"serverUrl": s.serverURL(r),
	})
}
