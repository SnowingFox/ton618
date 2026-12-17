package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Token shape: prefix + 32 random bytes in base62 (43 chars). The display prefix is the first
// 17 characters ("galaxia_sk_" + 6), enough to tell keys apart without revealing them.
// (Keys minted before TON-187 show 13: "ton_sk_" + 6.)
const (
	secretBytes      = 32
	secretBase62Len  = 43
	DisplayPrefixLen = 17

	// MaxTurnTokenTTL caps turn tokens; the coordinator revokes them when the turn ends.
	MaxTurnTokenTTL = 8 * time.Hour
	// DefaultAPIRateLimitRPM applies when neither the key nor the workspace plan sets one.
	DefaultAPIRateLimitRPM = 60

	touchThrottle  = time.Minute
	turnTokenKVKey = "turntok:"
	// defaultKeyScope is what a key gets when created without scopes: model gateway only.
	defaultKeyScope = ScopeGateway
)

var (
	ErrInvalidToken = fmt.Errorf("%w: invalid or unknown token", ErrUnauthorized)
	ErrRevoked      = fmt.Errorf("%w: token revoked", ErrUnauthorized)
	ErrExpired      = fmt.Errorf("%w: token expired", ErrUnauthorized)
	// ErrMockDisabled rejects developer mock sign-in sessions and keys on a server without
	// GALAXIA_DEV_AUTH (a database that once held mock data never signs anyone in with it).
	ErrMockDisabled = fmt.Errorf("%w: developer mock sign-in is disabled on this server", ErrUnauthorized)
	// ErrNotMember rejects a user API key whose creator is no longer a member of the key's
	// workspace (removed, or the account is gone). TON-105.
	ErrNotMember = fmt.Errorf("%w: the key's owner is no longer a member of its workspace", ErrUnauthorized)
	// ErrInvalidInput rejects malformed admin requests (bad scope, empty name).
	ErrInvalidInput = errors.New("invalid input")
)

// Store is the persistence the service needs (satisfied by *db.DB).
type Store interface {
	CreateAPIKey(ctx context.Context, k db.APIKeyRow) (db.APIKeyRow, error)
	GetAPIKeyBySecretHash(ctx context.Context, secretHash string) (db.APIKeyRow, error)
	GetAPIKey(ctx context.Context, workspaceID, id string) (db.APIKeyRow, error)
	ListAPIKeys(ctx context.Context, workspaceID string) ([]db.APIKeyRow, error)
	RevokeAPIKey(ctx context.Context, workspaceID, id string, at time.Time) (db.APIKeyRow, error)
	TouchAPIKey(ctx context.Context, id string, at time.Time) error
	CreateNodeToken(ctx context.Context, t db.NodeTokenRow) (db.NodeTokenRow, error)
	GetNodeTokenBySecretHash(ctx context.Context, secretHash string) (db.NodeTokenRow, error)
	RevokeNodeTokens(ctx context.Context, nodeID string, at time.Time) (int64, error)
	TouchNodeToken(ctx context.Context, id string, at time.Time) error
}

// Options tunes NewService. Zero values use the local defaults.
type Options struct {
	// LocalWorkspaceID / LocalUserID name the loopback local owner (db.DefaultWorkspaceID /
	// db.DefaultUserID).
	LocalWorkspaceID string
	LocalUserID      string
	// Telemetry receives auth.denied audits for refused daemon registrations (optional).
	Telemetry telemetry.Sink
	// Now overrides the clock (tests).
	Now func() time.Time
	// LocalSecret is the local owner secret (LoadOrCreateLocalSecret; "" = none). Presented
	// as a galaxia_ls_ bearer token or the galaxia_ls cookie it is the local owner in local mode.
	LocalSecret string
	// CSRFSecret keys session-bound CSRF HMACs (defaults to SecretKey/random 32 bytes). The
	// server passes DeriveCSRFSecret(secret key file) so tokens survive restarts.
	CSRFSecret []byte
}

// Service implements Authenticator over Postgres (API keys, node tokens) and kv + memory (turn
// tokens), plus API key administration.
type Service struct {
	store       Store
	kv          kv.Store
	values      kv.ValueStore // nil when the kv store has no value capability
	authMode    string
	localTrust  string // config.LocalTrustSecret | config.LocalTrustLoopback
	localSecret string
	csrfSecret  []byte
	trusted     []*net.IPNet
	workspaceID string
	userID      string
	sink        telemetry.Sink
	now         func() time.Time

	turnMu sync.RWMutex
	turns  map[string]turnEntry // sha256(token) → principal
	// turnPeers resolves a turn token minted by a draining older server generation of this
	// same server (hot reload, TON-145): without a shared kv (Redis) the token lives only in
	// that process, and its turn keeps calling the gateway and `galaxia` CLI on this one.
	turnPeers TurnTokenPeers

	touchMu   sync.Mutex
	lastTouch map[string]time.Time

	sessions SessionStore // browser/desktop sessions (nil = off)

	// devAuth is config.DevAuthEnabled: mock sessions and mock users' keys resolve only then.
	devAuth bool
}

type turnEntry struct {
	p       Principal
	expires time.Time
}

// NewService returns the auth service. kvStore may be nil (turn tokens then live in memory
// only). cfg.AuthMode "local" trusts tokenless loopback callers as the local owner.
func NewService(store Store, kvStore kv.Store, cfg config.Config, opts Options) *Service {
	s := &Service{
		store:       store,
		kv:          kvStore,
		authMode:    cfg.AuthMode,
		localTrust:  cfg.LocalTrust,
		localSecret: strings.TrimSpace(opts.LocalSecret),
		workspaceID: firstNonEmpty(opts.LocalWorkspaceID, db.DefaultWorkspaceID),
		userID:      firstNonEmpty(opts.LocalUserID, db.DefaultUserID),
		sink:        opts.Telemetry,
		now:         opts.Now,
		turns:       map[string]turnEntry{},
		lastTouch:   map[string]time.Time{},
		devAuth:     cfg.DevAuthEnabled(),
	}
	if s.authMode == "" {
		s.authMode = config.DefaultAuthMode
	}
	if s.localTrust == "" {
		// Hand-built configs (tests, embedders) keep the loopback behaviour; config.Load
		// defaults to secret (TON-207: whatever else is enabled).
		s.localTrust = config.LocalTrustLoopback
	}
	s.trusted = ParseNetworks(cfg.AuthTrustedNetworks)
	if s.now == nil {
		s.now = func() time.Time { return time.Now().UTC() }
	}
	if s.sink == nil {
		s.sink = telemetry.NoopSink{}
	}
	if vs, ok := kvStore.(kv.ValueStore); ok {
		s.values = vs
	}
	if len(opts.CSRFSecret) >= 16 {
		s.csrfSecret = append([]byte(nil), opts.CSRFSecret...)
	} else if strings.TrimSpace(cfg.SecretKey) != "" {
		sum := sha256.Sum256([]byte("galaxia-csrf-secret:" + cfg.SecretKey))
		s.csrfSecret = sum[:]
	} else {
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		s.csrfSecret = buf
	}
	return s
}

// DeriveCSRFSecret derives the CSRF HMAC key from the server's persistent secret key (the
// GALAXIA_SECRET_KEY_FILE key), so CSRF tokens survive restarts and deploys. The secret key
// itself is never used as the HMAC key.
func DeriveCSRFSecret(secretKey []byte) []byte {
	if len(secretKey) == 0 {
		return nil
	}
	sum := sha256.Sum256(append([]byte("galaxia-csrf-secret-v1:"), secretKey...))
	return sum[:]
}

func (s *Service) csrfKey() []byte {
	if len(s.csrfSecret) > 0 {
		return s.csrfSecret
	}
	return []byte("galaxia-default-csrf-key")
}

var _ Authenticator = (*Service)(nil)

// LocalMode reports whether local callers (the local secret, TrustedPeer) are the local owner.
func (s *Service) LocalMode() bool { return s.authMode == config.DefaultAuthMode }

// LocalTrust is the local trust mode (config.LocalTrustSecret or config.LocalTrustLoopback).
func (s *Service) LocalTrust() string { return s.localTrust }

// DevAuth reports whether developer mock sign-in is enabled (config.DevAuthEnabled at start).
func (s *Service) DevAuth() bool { return s.devAuth }

// LocalOwner is the principal of a trusted local caller in local mode.
func (s *Service) LocalOwner() Principal {
	return Principal{Kind: PrincipalLocalOwner, WorkspaceID: s.workspaceID, UserID: s.userID, Role: RoleOwner, Scopes: []Scope{ScopeAll}}
}

// --- secrets ---

const base62Alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// NewSecret returns prefix + 32 random bytes encoded in fixed-width base62.
func NewSecret(prefix string) (string, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate secret: %w", err)
	}
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(62)
	mod := new(big.Int)
	out := make([]byte, secretBase62Len)
	for i := secretBase62Len - 1; i >= 0; i-- {
		n.DivMod(n, base, mod)
		out[i] = base62Alphabet[mod.Int64()]
	}
	return prefix + string(out), nil
}

// HashSecret returns the sha256 hex digest stored for a secret.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// DisplayPrefix is the part of a secret shown in lists ("ton_sk_ab12cd").
func DisplayPrefix(secret string) string {
	if len(secret) <= DisplayPrefixLen {
		return secret
	}
	return secret[:DisplayPrefixLen]
}

// BearerToken extracts the token from `Authorization: Bearer …` (or a bare token) and from
// `x-api-key` (Anthropic SDKs send the key there).
func BearerToken(r *http.Request) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			return strings.TrimSpace(h[7:])
		}
		if strings.EqualFold(h, "bearer") {
			return "" // `Bearer $EMPTY` (curl with an unset GALAXIA_TOKEN): no token
		}
		return h
	}
	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

// --- loopback detection ---

type peerCtxKey struct{}

// CapturePeer records the TCP peer address before any proxy-header middleware (chi RealIP)
// rewrites r.RemoteAddr from X-Forwarded-For. Mount it first.
func CapturePeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Value(peerCtxKey{}).(string); !ok {
			r = r.WithContext(context.WithValue(r.Context(), peerCtxKey{}, r.RemoteAddr))
		}
		next.ServeHTTP(w, r)
	})
}

// PeerAddr is the TCP peer of r: the address CapturePeer saved, else r.RemoteAddr (callers
// outside the API router, such as the /ws/nodes upgrade, see the raw address).
func PeerAddr(r *http.Request) string {
	if v, ok := r.Context().Value(peerCtxKey{}).(string); ok {
		return v
	}
	return r.RemoteAddr
}

// IsLoopback reports whether r arrived over a loopback TCP connection. Forwarding headers
// are ignored: they are client-controlled. A loopback peer is not proof of a local caller:
// Docker Desktop and Colima forward container traffic for host.docker.internal from
// 127.0.0.1, which is why TrustedPeer also checks the Host header (LocalHost).
func IsLoopback(r *http.Request) bool {
	addr := PeerAddr(r)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// ParseNetworks parses a comma-separated CIDR list (bare IPs become /32 or /128); invalid
// entries are skipped.
func ParseNetworks(list string) []*net.IPNet {
	var out []*net.IPNet
	for _, raw := range strings.Split(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if ip := net.ParseIP(raw); ip != nil {
				bits := 128
				if ip.To4() != nil {
					bits = 32
				}
				raw = fmt.Sprintf("%s/%d", raw, bits)
			}
		}
		if _, n, err := net.ParseCIDR(raw); err == nil {
			out = append(out, n)
		}
	}
	return out
}

// --- listeners and host checks ---

type untrustedListenerKey struct{}

// WithUntrustedListener marks ctx as served by the machine listener (GALAXIA_MACHINE_ADDR):
// there the local-owner shortcut is off, so tokenless callers are anonymous whatever their
// peer address, and tokenless daemons cannot register.
func WithUntrustedListener(ctx context.Context) context.Context {
	return context.WithValue(ctx, untrustedListenerKey{}, true)
}

// UntrustedListener is the middleware of the machine listener (see WithUntrustedListener).
func UntrustedListener(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(WithUntrustedListener(r.Context())))
	})
}

// OnUntrustedListener reports whether r arrived on the machine listener.
func OnUntrustedListener(r *http.Request) bool {
	v, _ := r.Context().Value(untrustedListenerKey{}).(bool)
	return v
}

// LocalHost reports whether r's Host header names this computer: localhost (and
// *.localhost), a loopback IP or the unspecified address, any port. Docker Desktop and
// Colima deliver container traffic to host.docker.internal (or the VM gateway IP) from a
// loopback peer, so a loopback peer alone does not prove a local caller; containers using
// those names fail this check. The header is client-controlled: it stops agents that use the
// address they were given, not one that deliberately sends `Host: 127.0.0.1` (see
// docs/machines/PLAN.md "Machine listener").
func LocalHost(r *http.Request) bool {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// TrustedPeer reports whether a tokenless r may act as the local owner (local mode only, see
// Resolve):
//   - never on the machine listener (OnUntrustedListener);
//   - a loopback peer only when its Host header names this computer (LocalHost): containers
//     reaching the host through host.docker.internal arrive from 127.0.0.1;
//   - a peer in GALAXIA_AUTH_TRUSTED_NETWORKS (explicit configuration, no Host check).
//
// The configured public host is deliberately not a local host: a reverse proxy or tunnel on
// this computer (cloudflared, Caddy) forwards every public caller from loopback with that
// Host, which would make the internet the local owner.
//
// With GALAXIA_LOCAL_TRUST=secret (the default) loopback peers are not
// trusted at all: the local owner must present the local secret (see LocalLoginHandler).
func (s *Service) TrustedPeer(r *http.Request) bool {
	if OnUntrustedListener(r) {
		return false
	}
	if IsLoopback(r) {
		return s.localTrust == config.LocalTrustLoopback && LocalHost(r)
	}
	if len(s.trusted) == 0 {
		return false
	}
	addr := PeerAddr(r)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	for _, n := range s.trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// --- Authenticator ---

// Resolve returns the principal for r: a bearer token's (the local secret `galaxia_ls_…` is the
// local owner), else the local owner for the galaxia_ls cookie or trusted tokenless callers in
// local mode (TrustedPeer: loopback with a local Host in loopback trust mode, or a trusted
// network; never on the machine listener), else Anonymous. A presented token that fails is
// an error (callers return 401); it never falls back to the local owner.
func (s *Service) Resolve(r *http.Request) (Principal, error) {
	if tok := BearerToken(r); tok != "" {
		if HasTokenPrefix(tok, LocalSecretPrefix) {
			if s.LocalMode() && !OnUntrustedListener(r) && s.validLocalSecret(tok) {
				return s.LocalOwner(), nil
			}
			return Principal{}, ErrInvalidToken
		}
		if HasTokenPrefix(tok, SessionPrefix) && OnUntrustedListener(r) {
			return Principal{}, ErrInvalidToken
		}
		return s.ResolveToken(r.Context(), tok)
	}
	// W14: a GitHub sign-in session (never on the machine listener). A presented session cookie
	// that is revoked, expired or backed by an unavailable DB is rejected rather than silently
	// falling back to the local owner.
	if !OnUntrustedListener(r) {
		p, err := s.resolveSession(r)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, ErrNoSession) {
			return Principal{}, err
		}
	}
	if s.LocalMode() && !OnUntrustedListener(r) && (s.localSecretCookie(r) || s.TrustedPeer(r)) {
		return s.LocalOwner(), nil
	}
	return Principal{Kind: PrincipalAnonymous}, nil
}

// AmbientLocalOwner reports whether r is the local owner without a bearer token (the galaxia_ls
// cookie, a trusted loopback peer or network): credentials a browser attaches on its own,
// so mutating requests need CSRF checks.
func AmbientLocalOwner(r *http.Request, p Principal) bool {
	return p.Kind == PrincipalLocalOwner && BearerToken(r) == ""
}

// ResolveToken resolves a raw bearer token (API key, session token, node token or turn token).
func (s *Service) ResolveToken(ctx context.Context, token string) (Principal, error) {
	token = strings.TrimSpace(token)
	switch {
	case HasTokenPrefix(token, APIKeyPrefix):
		return s.resolveAPIKey(ctx, token)
	case HasTokenPrefix(token, SessionPrefix):
		return s.resolveSessionToken(ctx, token)
	case HasTokenPrefix(token, TurnTokenPrefix):
		return s.resolveTurnToken(ctx, token)
	case HasTokenPrefix(token, NodeTokenPrefix):
		row, err := s.lookupNodeToken(ctx, token)
		if err != nil {
			return Principal{}, err
		}
		return Principal{Kind: PrincipalNode, WorkspaceID: row.WorkspaceID, NodeID: row.NodeID, NodeKind: row.Kind,
			MachineID: row.MachineID, Generation: row.Generation}, nil
	}
	return Principal{}, ErrInvalidToken
}

func (s *Service) resolveAPIKey(ctx context.Context, token string) (Principal, error) {
	if s.store == nil {
		return Principal{}, ErrInvalidToken
	}
	row, err := s.store.GetAPIKeyBySecretHash(ctx, HashSecret(token))
	if errors.Is(err, db.ErrNotFound) {
		return Principal{}, ErrInvalidToken
	}
	if err != nil {
		return Principal{}, fmt.Errorf("resolve api key: %w", err)
	}
	now := s.now()
	if row.RevokedAt != nil {
		return Principal{}, ErrRevoked
	}
	if row.ExpiresAt != nil && !now.Before(*row.ExpiresAt) {
		return Principal{}, ErrExpired
	}
	if row.UserIsMock && !s.devAuth {
		return Principal{}, ErrMockDisabled
	}
	role, err := s.apiKeyRole(row)
	if err != nil {
		return Principal{}, err
	}
	s.touch("k:"+row.ID, now, func(ctx context.Context) error { return s.store.TouchAPIKey(ctx, row.ID, now) })
	rpm := row.RateLimitRPM
	if rpm <= 0 {
		rpm = row.PlanRPM
	}
	if rpm <= 0 {
		rpm = DefaultAPIRateLimitRPM
	}
	scopes := make([]Scope, 0, len(row.Scopes))
	for _, sc := range row.Scopes {
		scopes = append(scopes, Scope(sc))
	}
	return Principal{Kind: PrincipalUser, WorkspaceID: row.WorkspaceID, UserID: row.UserID, Role: role,
		APIKeyID: row.ID, Scopes: scopes, RateLimitRPM: rpm, IsMock: row.UserIsMock}, nil
}

// apiKeyRole is the role a key acts with in its workspace, read on every use so it follows the
// membership (TON-105):
//   - a user key acts with its creator's current workspace_members role in the key's workspace,
//     never users.role (every sign-up is "owner" of their own personal workspace); a creator who
//     is no longer a member gets ErrNotMember, so a removed member's key stops working and a
//     demoted admin's key loses admin rights at once;
//   - a service key acts for the workspace, not a person: member rights unless scoped admin;
//   - in local auth mode the local owner's keys keep owner rights in every workspace, like the
//     local owner itself (it may act in workspaces it has no membership row in).
//
// Scopes still apply on top of the role (Principal.HasScope, IsAdmin).
func (s *Service) apiKeyRole(row db.APIKeyRow) (Role, error) {
	if row.Kind == "service" {
		if containsScope(row.Scopes, ScopeAdmin) || containsScope(row.Scopes, ScopeAll) {
			return RoleAdmin, nil
		}
		return RoleMember, nil
	}
	switch role := Role(row.MemberRole); role {
	case RoleOwner, RoleAdmin, RoleMember:
		return role, nil
	}
	if s.LocalMode() {
		switch strings.TrimSpace(row.UserID) {
		case s.userID:
			return RoleOwner, nil
		case "":
			return RoleMember, nil // legacy local keys without a creator
		}
	}
	return "", ErrNotMember
}

func (s *Service) lookupNodeToken(ctx context.Context, token string) (db.NodeTokenRow, error) {
	if s.store == nil {
		return db.NodeTokenRow{}, ErrInvalidToken
	}
	row, err := s.store.GetNodeTokenBySecretHash(ctx, HashSecret(token))
	if errors.Is(err, db.ErrNotFound) {
		return db.NodeTokenRow{}, ErrInvalidToken
	}
	if err != nil {
		return db.NodeTokenRow{}, fmt.Errorf("resolve node token: %w", err)
	}
	now := s.now()
	if row.RevokedAt != nil {
		return db.NodeTokenRow{}, ErrRevoked
	}
	if row.ExpiresAt != nil && !now.Before(*row.ExpiresAt) {
		return db.NodeTokenRow{}, ErrExpired
	}
	// Device and pool tokens slide (TON-123): each use pushes expires_at to now + NodeTokenIdleTTL
	// (the store does it with the last-used touch), so a computer that keeps connecting stays
	// paired and a token that sits unused (lost laptop, leaked daemon.json) dies on its own.
	s.touch("n:"+row.ID, now, func(ctx context.Context) error { return s.store.TouchNodeToken(ctx, row.ID, now) })
	return row, nil
}

// NodeTokenIdleTTL is how long a device or pool node token stays valid without being used
// (TON-123). Every daemon (re)registration renews it; db.TouchNodeToken applies it.
const NodeTokenIdleTTL = db.NodeTokenIdleTTL

// touch records last_used_at in the background, at most once a minute per token.
func (s *Service) touch(key string, now time.Time, fn func(ctx context.Context) error) {
	s.touchMu.Lock()
	if last, ok := s.lastTouch[key]; ok && now.Sub(last) < touchThrottle {
		s.touchMu.Unlock()
		return
	}
	s.lastTouch[key] = now
	s.touchMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = fn(ctx)
	}()
}

// IssueNodeToken mints a token that may only register as nodeID (machine tokens are also
// fenced to one instance generation). ttl <= 0 means no fixed expiry: machine tokens then never
// expire, device and pool tokens start with NodeTokenIdleTTL, renewed on every use (TON-123).
func (s *Service) IssueNodeToken(ctx context.Context, workspaceID, nodeID, kind, machineID string, generation int64, ttl time.Duration) (string, error) {
	if s.store == nil {
		return "", errors.New("auth: no token store")
	}
	nodeID, kind = strings.TrimSpace(nodeID), strings.TrimSpace(kind)
	if nodeID == "" {
		return "", fmt.Errorf("%w: node id is required", ErrInvalidInput)
	}
	switch kind {
	case "machine", "sandbox":
		// sandbox (TON-203): machineID carries the sandbox id, generation its execution seq;
		// the token may only register as sandbox-<id>.
		if strings.TrimSpace(machineID) == "" {
			return "", fmt.Errorf("%w: %s tokens need an id", ErrInvalidInput, kind)
		}
		if kind == "sandbox" && nodeID != "sandbox-"+strings.TrimSpace(machineID) {
			return "", fmt.Errorf("%w: a sandbox token is for node sandbox-<id>", ErrInvalidInput)
		}
	case "device", "pool":
		machineID, generation = "", 0
	default:
		return "", fmt.Errorf("%w: node token kind must be machine, sandbox, device or pool", ErrInvalidInput)
	}
	secret, err := NewSecret(NodeTokenPrefix)
	if err != nil {
		return "", err
	}
	now := s.now()
	row := db.NodeTokenRow{
		ID: uuid.NewString(), WorkspaceID: firstNonEmpty(workspaceID, s.workspaceID), NodeID: nodeID, Kind: kind,
		MachineID: strings.TrimSpace(machineID), Generation: generation, SecretHash: HashSecret(secret),
		Label: DisplayPrefix(secret), CreatedAt: now,
	}
	if ttl <= 0 && kind != "machine" {
		ttl = NodeTokenIdleTTL
	}
	if ttl > 0 {
		exp := now.Add(ttl)
		row.ExpiresAt = &exp
	}
	if _, err := s.store.CreateNodeToken(ctx, row); err != nil {
		return "", err
	}
	return secret, nil
}

// RevokeNodeTokens revokes every token of nodeID (a paired device removed, a machine's old
// generation). Connected daemons keep their socket until the caller disconnects them.
func (s *Service) RevokeNodeTokens(ctx context.Context, nodeID string) error {
	if s.store == nil {
		return nil
	}
	_, err := s.store.RevokeNodeTokens(ctx, strings.TrimSpace(nodeID), s.now())
	return err
}

// IssueTurnToken mints a gateway token bound to (workspace, thread, turn, route and its kind).
// ttl is capped at 8h; the coordinator revokes it when the turn ends.
func (s *Service) IssueTurnToken(ctx context.Context, workspaceID, threadID, turnID, routeID, routeKind string, ttl time.Duration) (string, error) {
	return s.IssueTurnTokenForUser(ctx, workspaceID, "", threadID, turnID, routeID, routeKind, ttl)
}

// IssueTurnTokenForUser mints a turn token that also carries the owning human UserID so
// owner-only routes (personal local Magpie, personal BYOK keys) strictly verify caller ownership.
func (s *Service) IssueTurnTokenForUser(ctx context.Context, workspaceID, userID, threadID, turnID, routeID, routeKind string, ttl time.Duration) (string, error) {
	if ttl <= 0 || ttl > MaxTurnTokenTTL {
		ttl = MaxTurnTokenTTL
	}
	secret, err := NewSecret(TurnTokenPrefix)
	if err != nil {
		return "", err
	}
	p := Principal{
		Kind:        PrincipalTurn,
		WorkspaceID: firstNonEmpty(workspaceID, s.workspaceID),
		UserID:      strings.TrimSpace(userID),
		ThreadID:    threadID,
		TurnID:      turnID,
		RouteID:     routeID,
		RouteKind:   routeKind,
	}
	expires := s.now().Add(ttl)
	hash := HashSecret(secret)
	s.turnMu.Lock()
	s.sweepTurnsLocked(s.now())
	s.turns[hash] = turnEntry{p: p, expires: expires}
	s.turnMu.Unlock()
	if s.values != nil {
		// Shared with other server instances (Redis). A kv failure is not fatal: this
		// instance still resolves the token from memory.
		raw, _ := json.Marshal(turnTokenRecord{Principal: p, ExpiresAt: expires})
		_ = s.values.SetValue(ctx, turnTokenKVKey+hash, raw, ttl)
	}
	return secret, nil
}

// TurnTokenPeers looks a turn token up in draining older server generations (by its sha256 hex
// hash). It returns the principal and its expiry, or ok=false when no peer knows it.
type TurnTokenPeers interface {
	LookupTurnToken(ctx context.Context, hash string) (p Principal, expires time.Time, ok bool)
}

// SetTurnTokenPeers installs the draining-peer lookup used for turn tokens this process did
// not mint (nil = off).
func (s *Service) SetTurnTokenPeers(p TurnTokenPeers) {
	s.turnMu.Lock()
	s.turnPeers = p
	s.turnMu.Unlock()
}

// LookupTurnTokenHash returns the live principal for a turn token minted by THIS process, by
// its sha256 hex hash (what a draining generation answers its successor). It never consults
// kv or peers.
func (s *Service) LookupTurnTokenHash(hash string) (Principal, time.Time, bool) {
	s.turnMu.RLock()
	e, ok := s.turns[strings.TrimSpace(hash)]
	s.turnMu.RUnlock()
	if !ok || !s.now().Before(e.expires) {
		return Principal{}, time.Time{}, false
	}
	return e.p, e.expires, true
}

type turnTokenRecord struct {
	Principal Principal `json:"principal"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// RevokeTurnToken forgets a turn token (turn ended).
func (s *Service) RevokeTurnToken(ctx context.Context, token string) {
	hash := HashSecret(strings.TrimSpace(token))
	s.turnMu.Lock()
	delete(s.turns, hash)
	s.turnMu.Unlock()
	if s.values != nil {
		_ = s.values.DeleteValue(ctx, turnTokenKVKey+hash)
	}
}

// RevokeUserTurnTokens forgets the live turn tokens this instance minted for userID in
// workspaceID (they were removed from it). Turns still running on their behalf lose their
// gateway and `galaxia` access; new turns mint fresh tokens. Tokens another server instance
// minted live in its memory and expire with their turn (at most MaxTurnTokenTTL).
func (s *Service) RevokeUserTurnTokens(ctx context.Context, workspaceID, userID string) int {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return 0
	}
	var hashes []string
	s.turnMu.Lock()
	for h, e := range s.turns {
		if e.p.WorkspaceID == workspaceID && e.p.UserID == userID {
			hashes = append(hashes, h)
			delete(s.turns, h)
		}
	}
	s.turnMu.Unlock()
	if s.values != nil {
		for _, h := range hashes {
			_ = s.values.DeleteValue(ctx, turnTokenKVKey+h)
		}
	}
	return len(hashes)
}

func (s *Service) resolveTurnToken(ctx context.Context, token string) (Principal, error) {
	hash := HashSecret(token)
	now := s.now()
	s.turnMu.RLock()
	e, ok := s.turns[hash]
	s.turnMu.RUnlock()
	if ok {
		if !now.Before(e.expires) {
			return Principal{}, ErrExpired
		}
		return e.p, nil
	}
	if s.values != nil {
		raw, found, err := s.values.GetValue(ctx, turnTokenKVKey+hash)
		if err != nil {
			return Principal{}, fmt.Errorf("resolve turn token: %w", err)
		}
		if found {
			var rec turnTokenRecord
			if json.Unmarshal(raw, &rec) == nil && rec.Principal.Kind == PrincipalTurn {
				if !now.Before(rec.ExpiresAt) {
					return Principal{}, ErrExpired
				}
				s.turnMu.Lock()
				s.turns[hash] = turnEntry{p: rec.Principal, expires: rec.ExpiresAt}
				s.turnMu.Unlock()
				return rec.Principal, nil
			}
		}
	}
	s.turnMu.RLock()
	peers := s.turnPeers
	s.turnMu.RUnlock()
	if peers != nil {
		// Not cached here: the draining process revokes it when its turn ends, and this
		// process must stop accepting it then too.
		if p, expires, ok := peers.LookupTurnToken(ctx, hash); ok && p.Kind == PrincipalTurn && now.Before(expires) {
			return p, nil
		}
	}
	return Principal{}, ErrInvalidToken
}

func (s *Service) sweepTurnsLocked(now time.Time) {
	for k, e := range s.turns {
		if !now.Before(e.expires) {
			delete(s.turns, k)
		}
	}
}

// --- node registration ---

// NodeAuthenticator returns the /ws/nodes registration check for node.NodeHub.SetAuthenticator.
//   - A token (Authorization header or register payload) must be a live node token: the node
//     id, workspace and kind come from the token row, never from the daemon's claims, and a
//     machine token only admits the generation it was minted for.
//   - Without a token, local mode admits TrustedPeer connections — the desktop app's daemon
//     on 127.0.0.1 — as kind "daemon" with the claimed id; anything else is refused,
//     including every tokenless daemon on the machine listener and containers dialing
//     host.docker.internal.
func (s *Service) NodeAuthenticator() node.NodeAuthenticator {
	return func(r *http.Request, reg node.RegisterPayload) (node.NodeIdentity, error) {
		id, err := s.authenticateNode(r, reg)
		if err != nil {
			s.sink.Audit(telemetry.AuditEntry{
				Time: s.now(), WorkspaceID: firstNonEmpty(reg.WorkspaceID, s.workspaceID), ActorKind: string(PrincipalNode),
				ActorID: strings.TrimSpace(reg.NodeID), Action: "auth.denied", Resource: "node:" + strings.TrimSpace(reg.NodeID),
				Outcome: "denied", Detail: map[string]any{"reason": err.Error(), "kind": reg.Kind, "peer": PeerAddr(r)},
			})
		}
		return id, err
	}
}

func (s *Service) authenticateNode(r *http.Request, reg node.RegisterPayload) (node.NodeIdentity, error) {
	tok := BearerToken(r)
	if tok == "" {
		tok = strings.TrimSpace(reg.Token)
	}
	localSecret := HasTokenPrefix(tok, LocalSecretPrefix)
	if localSecret {
		if !s.LocalMode() || OnUntrustedListener(r) || !s.validLocalSecret(tok) {
			return node.NodeIdentity{}, ErrInvalidToken
		}
	}
	if tok == "" || localSecret {
		// The desktop app's daemon: the local secret, or (loopback trust) a trusted peer.
		if s.LocalMode() && (localSecret || s.TrustedPeer(r)) {
			id := strings.TrimSpace(reg.NodeID)
			if id == "" {
				id = "daemon-" + uuid.NewString()[:8]
			}
			// Ids of token-bound kinds (machines, paired devices, pool hosts) can't be
			// claimed without their token, so a local process can't take one over.
			if reg.Kind == "machine" || reg.Kind == "sandbox" || reg.Kind == "device" || reg.Kind == "pool" || reservedNodeID(id) {
				return node.NodeIdentity{}, fmt.Errorf("%w: node %s needs a node token", ErrUnauthorized, id)
			}
			return node.NodeIdentity{NodeID: id, WorkspaceID: firstNonEmpty(strings.TrimSpace(reg.WorkspaceID), s.workspaceID), Kind: "daemon"}, nil
		}
		return node.NodeIdentity{}, fmt.Errorf("%w: a node token is required", ErrUnauthorized)
	}
	if !HasTokenPrefix(tok, NodeTokenPrefix) {
		return node.NodeIdentity{}, ErrInvalidToken
	}
	row, err := s.lookupNodeToken(r.Context(), tok)
	if err != nil {
		return node.NodeIdentity{}, err
	}
	if claimed := strings.TrimSpace(reg.NodeID); claimed != "" && claimed != row.NodeID {
		return node.NodeIdentity{}, fmt.Errorf("%w: token is for node %s, not %s", ErrUnauthorized, row.NodeID, claimed)
	}
	id := node.NodeIdentity{NodeID: row.NodeID, WorkspaceID: row.WorkspaceID, Kind: row.Kind}
	if row.Kind == "machine" {
		if reg.Generation != row.Generation {
			return node.NodeIdentity{}, fmt.Errorf("%w: stale machine generation %d (token is for %d)", ErrUnauthorized, reg.Generation, row.Generation)
		}
		if m := strings.TrimSpace(reg.MachineID); m != "" && m != row.MachineID {
			return node.NodeIdentity{}, fmt.Errorf("%w: token is for machine %s, not %s", ErrUnauthorized, row.MachineID, m)
		}
		id.MachineID, id.Generation = row.MachineID, row.Generation
	}
	if row.Kind == "sandbox" {
		// A sandbox token registers only as its own node; the execution seq is informational
		// (a resumed sandbox keeps its token).
		id.MachineID = row.MachineID
	}
	return id, nil
}

func reservedNodeID(id string) bool {
	for _, p := range []string{"machine-", "sandbox-", "device-", "pool-"} {
		if strings.HasPrefix(id, p) {
			return true
		}
	}
	return false
}

// --- API keys ---

// APIKey is the wire shape of a key (packages/core/protocol/auth.ts ApiKey).
type APIKey struct {
	ID           string  `json:"id"`
	WorkspaceID  string  `json:"workspaceId"`
	UserID       string  `json:"userId,omitempty"`
	Name         string  `json:"name"`
	Prefix       string  `json:"prefix"`
	Scopes       []Scope `json:"scopes"`
	Kind         string  `json:"kind"`
	RateLimitRPM int     `json:"rateLimitRpm"`
	LastUsedAt   string  `json:"lastUsedAt,omitempty"`
	ExpiresAt    string  `json:"expiresAt,omitempty"`
	RevokedAt    string  `json:"revokedAt,omitempty"`
	CreatedAt    string  `json:"createdAt"`
}

// CreateAPIKeyInput is POST /api/api-keys.
type CreateAPIKeyInput struct {
	Name          string  `json:"name"`
	Scopes        []Scope `json:"scopes,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	ExpiresInDays int     `json:"expiresInDays,omitempty"`
	RateLimitRPM  int     `json:"rateLimitRpm,omitempty"`
}

// CreatedAPIKey carries the secret, returned once.
type CreatedAPIKey struct {
	Key    APIKey `json:"key"`
	Secret string `json:"secret"`
}

// ValidScope reports whether s is a known scope.
func ValidScope(s Scope) bool {
	switch s {
	case ScopeAll, ScopeGateway, ScopeThreads, ScopeMachines, ScopeRead, ScopeAdmin:
		return true
	}
	return false
}

// CreateAPIKey mints a key for creator's workspace. The secret is returned once. A key never
// gets more than its creator: only admins may mint admin or full-access keys, and an API-key
// caller may only mint scopes it holds itself.
func (s *Service) CreateAPIKey(ctx context.Context, creator Principal, in CreateAPIKeyInput) (CreatedAPIKey, error) {
	if s.store == nil {
		return CreatedAPIKey{}, errors.New("auth: no token store")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return CreatedAPIKey{}, fmt.Errorf("%w: name is required (at most 120 characters)", ErrInvalidInput)
	}
	scopes := normalizeScopes(in.Scopes)
	if len(scopes) == 0 {
		scopes = []Scope{defaultKeyScope}
	}
	for _, sc := range scopes {
		if !ValidScope(sc) {
			return CreatedAPIKey{}, fmt.Errorf("%w: unknown scope %q", ErrInvalidInput, sc)
		}
		if (sc == ScopeAdmin || sc == ScopeAll) && !creator.IsAdmin() {
			return CreatedAPIKey{}, fmt.Errorf("%w: only workspace admins can create %q keys", ErrForbidden, sc)
		}
		if creator.Kind == PrincipalUser && !creator.HasScope(sc) {
			return CreatedAPIKey{}, fmt.Errorf("%w: your key cannot grant scope %q", ErrForbidden, sc)
		}
	}
	kind := strings.TrimSpace(in.Kind)
	switch kind {
	case "", "user":
		kind = "user"
	case "service":
		if !creator.IsAdmin() {
			return CreatedAPIKey{}, fmt.Errorf("%w: only workspace admins can create service keys", ErrForbidden)
		}
	default:
		return CreatedAPIKey{}, fmt.Errorf("%w: kind must be user or service", ErrInvalidInput)
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > 3650 {
		return CreatedAPIKey{}, fmt.Errorf("%w: expiresInDays must be between 0 and 3650", ErrInvalidInput)
	}
	if in.RateLimitRPM < 0 || in.RateLimitRPM > 100_000 {
		return CreatedAPIKey{}, fmt.Errorf("%w: rateLimitRpm must be between 0 and 100000", ErrInvalidInput)
	}
	secret, err := NewSecret(APIKeyPrefix)
	if err != nil {
		return CreatedAPIKey{}, err
	}
	now := s.now()
	row := db.APIKeyRow{
		ID: uuid.NewString(), WorkspaceID: firstNonEmpty(creator.WorkspaceID, s.workspaceID), Name: name,
		Prefix: DisplayPrefix(secret), SecretHash: HashSecret(secret), Kind: kind, RateLimitRPM: in.RateLimitRPM,
		CreatedAt: now,
	}
	if kind == "user" {
		row.UserID = creator.UserID
	}
	for _, sc := range scopes {
		row.Scopes = append(row.Scopes, string(sc))
	}
	if in.ExpiresInDays > 0 {
		exp := now.Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		row.ExpiresAt = &exp
	}
	saved, err := s.store.CreateAPIKey(ctx, row)
	if err != nil {
		return CreatedAPIKey{}, err
	}
	return CreatedAPIKey{Key: apiKeyView(saved), Secret: secret}, nil
}

// ListAPIKeys returns the keys caller may see: all of the workspace for admins, their own
// otherwise.
func (s *Service) ListAPIKeys(ctx context.Context, caller Principal) ([]APIKey, error) {
	if s.store == nil {
		return []APIKey{}, nil
	}
	rows, err := s.store.ListAPIKeys(ctx, firstNonEmpty(caller.WorkspaceID, s.workspaceID))
	if err != nil {
		return nil, err
	}
	out := make([]APIKey, 0, len(rows))
	for _, k := range rows {
		if canManageKey(caller, k) {
			out = append(out, apiKeyView(k))
		}
	}
	return out, nil
}

// RevokeAPIKey revokes a key of the caller's workspace (admins: any; members: their own).
func (s *Service) RevokeAPIKey(ctx context.Context, caller Principal, id string) (APIKey, error) {
	if s.store == nil {
		return APIKey{}, db.ErrNotFound
	}
	ws := firstNonEmpty(caller.WorkspaceID, s.workspaceID)
	k, err := s.store.GetAPIKey(ctx, ws, strings.TrimSpace(id))
	if err != nil {
		return APIKey{}, err
	}
	if !canManageKey(caller, k) {
		return APIKey{}, db.ErrNotFound
	}
	revoked, err := s.store.RevokeAPIKey(ctx, ws, k.ID, s.now())
	if err != nil {
		return APIKey{}, err
	}
	return apiKeyView(revoked), nil
}

func canManageKey(caller Principal, k db.APIKeyRow) bool {
	return caller.IsAdmin() || (caller.UserID != "" && k.UserID == caller.UserID) || (caller.APIKeyID != "" && k.ID == caller.APIKeyID)
}

func apiKeyView(k db.APIKeyRow) APIKey {
	v := APIKey{ID: k.ID, WorkspaceID: k.WorkspaceID, UserID: k.UserID, Name: k.Name, Prefix: k.Prefix,
		Kind: k.Kind, RateLimitRPM: k.RateLimitRPM, CreatedAt: k.CreatedAt.UTC().Format(time.RFC3339)}
	v.Scopes = make([]Scope, 0, len(k.Scopes))
	for _, sc := range k.Scopes {
		v.Scopes = append(v.Scopes, Scope(sc))
	}
	v.LastUsedAt, v.ExpiresAt, v.RevokedAt = rfc3339(k.LastUsedAt), rfc3339(k.ExpiresAt), rfc3339(k.RevokedAt)
	return v
}

func rfc3339(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// normalizeScopes dedupes; "*" stands alone.
func normalizeScopes(in []Scope) []Scope {
	seen := map[Scope]bool{}
	out := make([]Scope, 0, len(in))
	for _, sc := range in {
		sc = Scope(strings.TrimSpace(string(sc)))
		if sc == "" || seen[sc] {
			continue
		}
		seen[sc] = true
		out = append(out, sc)
	}
	if seen[ScopeAll] {
		return []Scope{ScopeAll}
	}
	return out
}

func containsScope(scopes []string, want Scope) bool {
	for _, s := range scopes {
		if Scope(s) == want {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// IssueSandboxNodeToken mints the scoped token a cloud sandbox's daemon registers with
// (sandbox.NodeTokens). ttl bounds it to the sandbox's longest life.
func (s *Service) IssueSandboxNodeToken(ctx context.Context, workspaceID, nodeID, sandboxID string, execution int64, ttl time.Duration) (string, error) {
	return s.IssueNodeToken(ctx, workspaceID, nodeID, "sandbox", sandboxID, execution, ttl)
}
