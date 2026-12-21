package api

import (
	"context"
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
)

// Setup keys (TON-89) let the Add a device dialog hand out one command that connects a computer
// without an approval round trip:
//
//	ton618-daemon pair --server <url> --key ton_dk_…
//
// The dialog mints a key for the signed-in user with the scope they chose (Personal/Shared).
// pair/start with that key creates the pairing in the key's workspace and approves it at once
// as that user, so the daemon gets its node token on its first poll. Keys are single use and
// short-lived; only their sha256 is stored (in kv, so every server instance sees them).

const (
	setupKeyPrefix      = "ton_dk_"
	setupKeyTTL         = 15 * time.Minute
	setupKeyKV          = "device-setup-key:"
	setupKeyStatusKV    = "device-setup-key-status:"
	setupKeyResolvedTTL = 5 * time.Minute

	setupKeyStatusPending       = "pending"
	setupKeyStatusPaired        = "paired"
	setupKeyStatusAlreadyPaired = "already_paired"
	setupKeyStatusExpired       = "expired"
)

var (
	errSetupKeyInvalid  = errors.New("setup key is invalid, expired or already used")
	errSetupKeyMismatch = errors.New("setup key belongs to another workspace or user")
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

// mintSetupKey stores a fresh single-use key for grant and returns its plaintext.
func (s *Server) mintSetupKey(ctx context.Context, grant setupKeyGrant) (string, error) {
	secret, err := randomToken(24)
	if err != nil {
		return "", err
	}
	if grant.ID == "" {
		grant.ID = uuid.NewString()
	}
	key := setupKeyPrefix + secret
	// Old binaries do not understand invitation lists. They may consume
	// the same single-use key while draining, so give them a private grant.
	if grant.Access == "selected" {
		grant.Access = deviceAccessPrivate
		grant.Selected = true
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return "", err
	}
	ttl := time.Until(grant.ExpiresAt)
	if err := s.kvValues().SetValue(ctx, setupKeyKV+sha256Hex(key), raw, ttl); err != nil {
		return "", err
	}
	if err := s.writeSetupKeyStatus(ctx, setupKeyStatus{
		ID:          grant.ID,
		WorkspaceID: grant.WorkspaceID,
		UserID:      grant.UserID,
		Status:      setupKeyStatusPending,
		ExpiresAt:   grant.ExpiresAt,
	}, ttl); err != nil {
		_ = s.kvValues().DeleteValue(ctx, setupKeyKV+sha256Hex(key))
		return "", err
	}
	return key, nil
}

// withSetupKeyLock serializes read-validate-delete operations on one setup key across server
// instances (Redis TryLock) or within the process (setupKeyMu).
func (s *Server) withSetupKeyLock(ctx context.Context, kvKey string, fn func() error) error {
	if s.kv != nil {
		tok, err := s.kv.TryLock(ctx, kvKey+":lock", 10*time.Second)
		if err != nil {
			return errSetupKeyInvalid
		}
		defer func() { _ = s.kv.Unlock(context.WithoutCancel(ctx), kvKey+":lock", tok) }()
	} else {
		s.setupKeyMu.Lock()
		defer s.setupKeyMu.Unlock()
	}
	return fn()
}

// consumeSetupKey returns the grant of key and deletes it (single use). With a shared kv
// (Redis) a lock makes the read-and-delete atomic across server instances.
func (s *Server) consumeSetupKey(ctx context.Context, key string) (setupKeyGrant, error) {
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, setupKeyPrefix) {
		return setupKeyGrant{}, errSetupKeyInvalid
	}
	kvKey := setupKeyKV + sha256Hex(key)
	var grant setupKeyGrant
	err := s.withSetupKeyLock(ctx, kvKey, func() error {
		values := s.kvValues()
		raw, ok, err := values.GetValue(ctx, kvKey)
		if err != nil || !ok {
			return errSetupKeyInvalid
		}
		if err := values.DeleteValue(ctx, kvKey); err != nil {
			return errSetupKeyInvalid
		}
		if err := json.Unmarshal(raw, &grant); err != nil || grant.UserID == "" || grant.WorkspaceID == "" {
			return errSetupKeyInvalid
		}
		if !time.Now().Before(grant.ExpiresAt) {
			return errSetupKeyInvalid
		}
		return nil
	})
	if err != nil {
		return setupKeyGrant{}, err
	}
	if grant.Selected {
		grant.Access = "selected"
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

// POST /api/devices/setup-keys {access?} → {id, key, expiresAt, serverUrl, access}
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
		ExpiresAt:     time.Now().UTC().Add(setupKeyTTL),
	}
	key, err := s.mintSetupKey(r.Context(), grant)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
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
