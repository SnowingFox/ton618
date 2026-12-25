package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// Setup keys (TON-89, TON-334) let the Add a device dialog hand out one command that connects a
// computer without an approval round trip:
//
//	ton618-daemon pair --server <url> --key ton_dk_…
//
// The dialog mints a key for the signed-in user with the scope they chose (Personal/Shared/Selected).
// Keys are single use and short-lived; only their sha256 is stored (in device_setup_keys when a DB
// is wired, so claim + resolution state commit in one atomic UPDATE ... RETURNING; legacy KV keys
// remain supported via atomic ValueTaker.TakeValue).

const (
	setupKeyPrefix      = "ton_dk_"
	setupKeyBytes       = 24
	setupKeyTTL         = 15 * time.Minute
	setupKeyKV          = "device-setup-key:"
	setupKeyStatusKV    = "device-setup-key-status:"
	setupKeyResolvedTTL = 5 * time.Minute

	setupKeyStatusPending       = db.SetupKeyPending
	setupKeyStatusClaiming      = db.SetupKeyClaiming
	setupKeyStatusPaired        = db.SetupKeyPaired
	setupKeyStatusAlreadyPaired = db.SetupKeyAlreadyPaired
	setupKeyStatusExpired       = "expired"
	setupKeyStatusFailed        = db.SetupKeyFailed
)

var (
	errSetupKeyInvalid        = errors.New("setup key is invalid, expired or already used")
	errSetupKeyMismatch       = errors.New("setup key belongs to another workspace or user")
	errSetupKeyAccessDenied   = errors.New("you no longer have access to this workspace device")
	errSetupKeyForbidden      = errors.New("only admins can share devices")
	errSetupKeyInvalidMembers = db.ErrDeviceMembers
	errSetupKeyScopeConflict  = errors.New("this device is already paired with different sharing settings")
)

type setupKeySource int

const (
	setupKeySourceDB setupKeySource = iota + 1
	setupKeySourceKV
)

// setupKeyGrant is what a setup key stands for.
type setupKeyGrant struct {
	ID            string    `json:"id,omitempty"`
	WorkspaceID   string    `json:"workspaceId"`
	UserID        string    `json:"userId"`
	Access        string    `json:"access"`
	MemberUserIDs []string  `json:"memberUserIds,omitempty"`
	Selected      bool      `json:"selected,omitempty"`
	Admin         bool      `json:"admin"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

// setupKeyStatus tracks whether a minted setup key is still waiting or resolved to a device
// (newly paired or already registered, TON-334). Keyed by non-secret setupKeyGrant.ID.
type setupKeyStatus struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspaceId"`
	UserID      string    `json:"userId"`
	Status      string    `json:"status"`
	NodeID      string    `json:"nodeId,omitempty"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

func (s *Server) setupKeyNow() time.Time {
	if s != nil && s.setupKeyClock != nil {
		return s.setupKeyClock().UTC()
	}
	return time.Now().UTC()
}

func grantFromSetupKeyRow(r db.DeviceSetupKeyRow) setupKeyGrant {
	return setupKeyGrant{
		ID:            r.ID,
		WorkspaceID:   r.WorkspaceID,
		UserID:        r.UserID,
		Access:        r.Access,
		MemberUserIDs: r.MemberUserIDs,
		Selected:      r.Access == db.DeviceSelected,
		Admin:         r.Admin,
		ExpiresAt:     r.ExpiresAt.UTC(),
	}
}

func init() {
	hiddentoken.Add(hiddentoken.Format{Prefix: setupKeyPrefix, Chars: hiddentoken.URLSafe, Min: base64.RawURLEncoding.EncodedLen(setupKeyBytes)})
}

// mintSetupKey stores a fresh single-use key for grant and returns its plaintext.
func (s *Server) mintSetupKey(ctx context.Context, grant setupKeyGrant) (string, error) {
	secret, err := randomToken(setupKeyBytes)
	if err != nil {
		return "", err
	}
	if grant.ID == "" {
		grant.ID = uuid.NewString()
	}
	key := setupKeyPrefix + secret
	hash := sha256Hex(key)

	if s.db != nil {
		if _, err := s.db.CreateDeviceSetupKey(ctx, db.DeviceSetupKeyRow{
			ID:            grant.ID,
			KeyHash:       hash,
			WorkspaceID:   grant.WorkspaceID,
			UserID:        grant.UserID,
			Access:        grant.Access,
			MemberUserIDs: grant.MemberUserIDs,
			Admin:         grant.Admin,
			Status:        db.SetupKeyPending,
			ExpiresAt:     grant.ExpiresAt.UTC(),
		}); err != nil {
			return "", err
		}
		return key, nil
	}

	return s.mintKVSetupKey(ctx, key, hash, grant)
}

func (s *Server) mintKVSetupKey(ctx context.Context, key, hash string, grant setupKeyGrant) (string, error) {
	// Old binaries do not understand invitation lists. They may consume
	// the same single-use key while draining, so give them a private grant.
	if grant.Access == db.DeviceSelected {
		grant.Access = deviceAccessPrivate
		grant.Selected = true
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return "", err
	}
	ttl := grant.ExpiresAt.Sub(s.setupKeyNow())
	if ttl <= 0 {
		ttl = time.Millisecond
	}
	values := s.kvValues()
	if values == nil {
		return "", errors.New("setup key store unavailable")
	}
	if err := values.SetValue(ctx, setupKeyKV+hash, raw, ttl); err != nil {
		return "", err
	}
	if err := s.writeKVSetupKeyStatus(ctx, setupKeyStatus{
		ID:          grant.ID,
		WorkspaceID: grant.WorkspaceID,
		UserID:      grant.UserID,
		Status:      setupKeyStatusPending,
		ExpiresAt:   grant.ExpiresAt.UTC(),
	}, ttl); err != nil {
		_ = values.DeleteValue(ctx, setupKeyKV+hash)
		return "", err
	}
	return key, nil
}

// takeKVSetupKey atomically removes and returns a legacy KV grant. When a shared KV store is
// wired, it acquires the same `<kvKey>:lock` lease used by the previous server generation so
// overlapping generations during hot reload / rolling deploy cannot both claim the same legacy
// grant (H1). No DB work happens inside this lease.
func (s *Server) takeKVSetupKey(ctx context.Context, kvKey string) ([]byte, bool, error) {
	values := s.kvValues()
	if values == nil {
		return nil, false, nil
	}
	if s.kv != nil {
		tok, err := s.kv.TryLock(ctx, kvKey+":lock", 10*time.Second)
		if err != nil {
			if errors.Is(err, kv.ErrLockHeld) {
				// Another generation or concurrent consumer holds the legacy claim lease.
				return nil, false, nil
			}
			// Transient KV store error (e.g. Redis outage): propagate as retryable 5xx (L4).
			return nil, false, err
		}
		defer func() { _ = s.kv.Unlock(context.WithoutCancel(ctx), kvKey+":lock", tok) }()
	}
	if taker, ok := values.(kv.ValueTaker); ok {
		return taker.TakeValue(ctx, kvKey)
	}
	s.setupKeyMu.Lock()
	defer s.setupKeyMu.Unlock()
	raw, ok, err := values.GetValue(ctx, kvKey)
	if err != nil || !ok {
		return nil, false, err
	}
	if err := values.DeleteValue(ctx, kvKey); err != nil {
		return nil, false, err
	}
	return raw, true, nil
}

// peekSetupKey inspects a setup key without consuming it so validation (workspace membership,
// admin role, selected members, owner/scope match) can run before the atomic claim.
func (s *Server) peekSetupKey(ctx context.Context, key string) (setupKeyGrant, setupKeySource, error) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, setupKeyPrefix) {
		return setupKeyGrant{}, 0, errSetupKeyInvalid
	}
	hash := sha256Hex(key)
	now := s.setupKeyNow()

	if s.db != nil {
		row, err := s.db.GetDeviceSetupKeyByHash(ctx, hash)
		if err == nil {
			if row.Status != db.SetupKeyPending || !now.Before(row.ExpiresAt) {
				return setupKeyGrant{}, 0, errSetupKeyInvalid
			}
			return grantFromSetupKeyRow(row), setupKeySourceDB, nil
		}
		if !errors.Is(err, db.ErrNotFound) {
			return setupKeyGrant{}, 0, err
		}
	}

	// Legacy KV fallback (draining keys minted before DB migration or DB-less tests).
	values := s.kvValues()
	if values == nil {
		return setupKeyGrant{}, 0, errSetupKeyInvalid
	}
	raw, ok, err := values.GetValue(ctx, setupKeyKV+hash)
	if err != nil {
		return setupKeyGrant{}, 0, err
	}
	if !ok {
		return setupKeyGrant{}, 0, errSetupKeyInvalid
	}
	var grant setupKeyGrant
	if err := json.Unmarshal(raw, &grant); err != nil || grant.UserID == "" || grant.WorkspaceID == "" {
		_, _, _ = s.takeKVSetupKey(ctx, setupKeyKV+hash)
		return setupKeyGrant{}, 0, errSetupKeyInvalid
	}
	if grant.Selected {
		grant.Access = db.DeviceSelected
	}
	if !now.Before(grant.ExpiresAt) {
		_, _, _ = s.takeKVSetupKey(ctx, setupKeyKV+hash)
		return setupKeyGrant{}, 0, errSetupKeyInvalid
	}
	return grant, setupKeySourceKV, nil
}

// claimSetupKeyAtomic performs the single atomic claim for both fresh pairing and existing-device
// redemption (H1, M5). Only one concurrent consumer can win a live, unexpired key, and the DB
// path persists the resolution state atomically with the claim.
func (s *Server) claimSetupKeyAtomic(ctx context.Context, key string, source setupKeySource, nextStatus, nodeID string) (setupKeyGrant, error) {
	if s.setupKeyBeforeClaim != nil {
		s.setupKeyBeforeClaim(ctx)
	}
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, setupKeyPrefix) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	hash := sha256Hex(key)
	if source == setupKeySourceDB && s.db != nil {
		// Pass s.setupKeyClock (nil in production → DB evaluates clock_timestamp() strictly AFTER
		// acquiring FOR UPDATE so expiry is re-checked after any row-lock wait, M8).
		row, err := s.db.ClaimDeviceSetupKey(ctx, hash, nextStatus, nodeID, s.setupKeyClock)
		if errors.Is(err, db.ErrNotFound) {
			return setupKeyGrant{}, errSetupKeyInvalid
		}
		if err != nil {
			return setupKeyGrant{}, err
		}
		return grantFromSetupKeyRow(row), nil
	}

	raw, ok, err := s.takeKVSetupKey(ctx, setupKeyKV+hash)
	if err != nil {
		return setupKeyGrant{}, err
	}
	if !ok {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	now := s.setupKeyNow()
	var grant setupKeyGrant
	if err := json.Unmarshal(raw, &grant); err != nil || grant.UserID == "" || grant.WorkspaceID == "" {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	if grant.Selected {
		grant.Access = db.DeviceSelected
	}
	if !now.Before(grant.ExpiresAt) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	if nextStatus != setupKeyStatusClaiming {
		if err := s.recordKVSetupKeyResolution(ctx, grant, nextStatus, nodeID); err != nil {
			return setupKeyGrant{}, err
		}
	}
	return grant, nil
}

// configuredPublicURL returns the trimmed TON618_PUBLIC_URL when configured, else "".
func (s *Server) configuredPublicURL() string {
	return strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
}

// setOriginCacheHeaders sets publicCacheControl when URLs in the response come from the static
// configured PublicURL. When PublicURL is unset, responses depend on request headers (Host /
// X-Forwarded-Proto) and must never be cached by shared caches (TON-297).
func (s *Server) setOriginCacheHeaders(w http.ResponseWriter, publicCacheControl string) {
	if s.configuredPublicURL() != "" {
		w.Header().Set("Cache-Control", publicCacheControl)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "Host")
	w.Header().Add("Vary", "X-Forwarded-Proto")
}

// validRequestHost checks that raw is strictly a syntactically valid host or host:port with no
// scheme, path, userinfo, whitespace, quotes, or control characters.
func validRequestHost(raw string) (string, bool) {
	host := strings.TrimSpace(raw)
	if host == "" || host != raw {
		return "", false
	}
	if strings.ContainsAny(host, " \t\r\n/@\\?#'\"`") {
		return "", false
	}
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	hn := u.Hostname()
	if hn == "" {
		return "", false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", false
		}
	}
	return host, true
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func firstForwardedProto(v string) string {
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}

// serverURL is the URL devices reach this server at: the configured public URL, else the
// validated request origin (never trusting X-Forwarded-Proto from non-loopback peers, and
// checking AllowedOrigins when configured).
func (s *Server) serverURL(r *http.Request) string {
	if pub := s.configuredPublicURL(); pub != "" {
		return pub
	}
	host, ok := validRequestHost(r.Host)
	if !ok {
		return ""
	}
	scheme := "http"
	if r.TLS != nil || (isLoopbackRemoteAddr(r.RemoteAddr) && strings.EqualFold(firstForwardedProto(r.Header.Get("X-Forwarded-Proto")), "https")) {
		scheme = "https"
	}
	origin := scheme + "://" + host
	if strings.TrimSpace(s.cfg.AllowedOrigins) != "" {
		if !config.AllowedAppOrigin(origin, s.cfg.AllowedOrigins) && !strings.EqualFold(host, strings.TrimSpace(s.cfg.Addr)) {
			return ""
		}
	}
	return origin
}

// POST /api/devices/setup-keys {access?, memberUserIds?} → {id, key, expiresAt, serverUrl, access}
func (s *Server) handleCreateSetupKey(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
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
	admin := isWorkspaceAdmin(caller)
	wsID, userID := s.setupKeyCallerIdentity(r, caller)
	if userID == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "sign in to add a device")
		return
	}
	if !s.validateDeviceSharing(w, r, wsID, admin, access, in.MemberUserIDs) {
		return
	}
	grant := setupKeyGrant{
		ID:            uuid.NewString(),
		MemberUserIDs: in.MemberUserIDs,
		WorkspaceID:   wsID,
		UserID:        userID,
		Access:        access,
		Admin:         admin,
		ExpiresAt:     s.setupKeyNow().Add(setupKeyTTL),
	}
	key, err := s.mintSetupKey(r.Context(), grant)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to create setup key")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":        grant.ID,
		"key":       key,
		"access":    access,
		"expiresAt": grant.ExpiresAt.Format(time.RFC3339),
		"serverUrl": s.serverURL(r),
	})
}
