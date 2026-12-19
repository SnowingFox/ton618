// Package auth resolves who is calling: the local owner (loopback in local mode), a user via
// API key, a machine/device/pool daemon via node token, or a turn via a turn-scoped gateway
// token. Handlers read the Principal from the request context.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Role is a workspace role.
type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
)

// AtLeast reports whether r grants at least min.
func (r Role) AtLeast(min Role) bool {
	rank := map[Role]int{RoleMember: 1, RoleAdmin: 2, RoleOwner: 3}
	return rank[r] >= rank[min]
}

// PrincipalKind is what kind of caller this is.
type PrincipalKind string

const (
	PrincipalLocalOwner PrincipalKind = "local_owner" // loopback, local mode
	PrincipalUser       PrincipalKind = "user"        // API key
	PrincipalNode       PrincipalKind = "node"        // daemon node token (machine/device/pool)
	PrincipalTurn       PrincipalKind = "turn"        // turn-scoped gateway token
	PrincipalAnonymous  PrincipalKind = "anonymous"
)

// Scope is an API key scope.
type Scope string

const (
	ScopeAll      Scope = "*"
	ScopeGateway  Scope = "gateway"  // /gateway/official/v1/*
	ScopeThreads  Scope = "threads"  // create/send/read threads
	ScopeMachines Scope = "machines" // machine lifecycle
	ScopeRead     Scope = "read"     // read-only API
	ScopeAdmin    Scope = "admin"    // /api/admin/*
)

// Principal is the resolved caller.
type Principal struct {
	Kind         PrincipalKind `json:"kind"`
	WorkspaceID  string        `json:"workspaceId"`
	UserID       string        `json:"userId,omitempty"`
	Role         Role          `json:"role,omitempty"`
	SessionID    string        `json:"-"` // sessions.id (for workspace switching)
	SessionSID   string        `json:"-"` // sessions.sid (stable CSRF binding across sliding renewals)
	ClientKind   string        `json:"-"` // web | desktop | cli
	APIKeyID     string        `json:"apiKeyId,omitempty"`
	Scopes       []Scope       `json:"scopes,omitempty"`
	NodeID       string        `json:"nodeId,omitempty"`
	NodeKind     string        `json:"nodeKind,omitempty"` // machine|device|pool
	MachineID    string        `json:"machineId,omitempty"`
	Generation   int64         `json:"generation,omitempty"`
	ThreadID     string        `json:"threadId,omitempty"` // turn tokens
	TurnID       string        `json:"turnId,omitempty"`
	RouteID      string        `json:"routeId,omitempty"`   // turn tokens: the model route they may use
	RouteKind    string        `json:"routeKind,omitempty"` // turn tokens: that route's kind (magpie|official|byok|…)
	RateLimitRPM int           `json:"rateLimitRpm,omitempty"`
	// IsMock marks a developer mock sign-in user (session or API key of a users.is_mock user).
	// Such principals only resolve while GALAXIA_DEV_AUTH is enabled (config.DevAuthEnabled).
	IsMock bool `json:"-"`
	// SessionRotate: the session's user had a role change; a cookie session gets a new token on
	// this request (TON-118).
	SessionRotate bool `json:"-"`
	// SessionSuperseded: the session token was rotated and only works for its grace period. It
	// may rotate again (its successor was never delivered) but never mints new credentials.
	SessionSuperseded bool `json:"-"`
}

// HasScope reports whether p may use scope s.
func (p Principal) HasScope(s Scope) bool {
	switch p.Kind {
	case PrincipalLocalOwner:
		return true
	case PrincipalUser:
		for _, have := range p.Scopes {
			if have == ScopeAll || have == s {
				return true
			}
		}
	}
	return false
}

// IsAdmin reports whether p may use /api/admin.
func (p Principal) IsAdmin() bool {
	if p.Kind == PrincipalLocalOwner {
		return true
	}
	return p.Kind == PrincipalUser && p.Role.AtLeast(RoleAdmin) && p.HasScope(ScopeAdmin)
}

type ctxKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal (Anonymous if none).
func FromContext(ctx context.Context) Principal {
	if p, ok := ctx.Value(ctxKey{}).(Principal); ok {
		return p
	}
	return Principal{Kind: PrincipalAnonymous}
}

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
	ErrRateLimited  = errors.New("rate limited")
)

// TokenPrefixes identify token kinds.
const (
	APIKeyPrefix    = "galaxia_sk_"
	NodeTokenPrefix = "galaxia_nt_"
	TurnTokenPrefix = "galaxia_tt_"
)

// Legacy token prefixes (TON-187): tokens minted before the rename keep working on read;
// every new token uses the galaxia_* prefix.
const (
	LegacyAPIKeyPrefix    = "ton_sk_"
	LegacyNodeTokenPrefix = "ton_nt_"
	LegacyTurnTokenPrefix = "ton_tt_"
)

// HasTokenPrefix reports whether token carries the token kind named by prefix, accepting the
// legacy (pre-rename) prefix for that kind as well.
func HasTokenPrefix(token, prefix string) bool {
	if strings.HasPrefix(token, prefix) {
		return true
	}
	switch prefix {
	case APIKeyPrefix:
		return strings.HasPrefix(token, LegacyAPIKeyPrefix)
	case NodeTokenPrefix:
		return strings.HasPrefix(token, LegacyNodeTokenPrefix)
	case TurnTokenPrefix:
		return strings.HasPrefix(token, LegacyTurnTokenPrefix)
	case SessionPrefix:
		return strings.HasPrefix(token, LegacySessionPrefix)
	case LocalSecretPrefix:
		return strings.HasPrefix(token, LegacyLocalSecretPrefix)
	}
	return false
}

// Authenticator resolves bearer tokens and issues node/turn tokens. Implemented in W4
// (internal/auth/service.go); NoopAuthenticator keeps everything as local owner.
type Authenticator interface {
	// Resolve returns the principal for an HTTP request (Authorization: Bearer ..., or
	// loopback local owner when no token and AuthMode=local).
	Resolve(r *http.Request) (Principal, error)
	// ResolveToken resolves a raw bearer token.
	ResolveToken(ctx context.Context, token string) (Principal, error)
	// IssueNodeToken mints a token that may only register as nodeID.
	IssueNodeToken(ctx context.Context, workspaceID, nodeID, kind, machineID string, generation int64, ttl time.Duration) (string, error)
	RevokeNodeTokens(ctx context.Context, nodeID string) error
	// IssueTurnToken mints a short-lived gateway token bound to a turn and a model route
	// (routeID and its kind; both empty for the `galaxia` CLI credential of route-less turns).
	IssueTurnToken(ctx context.Context, workspaceID, threadID, turnID, routeID, routeKind string, ttl time.Duration) (string, error)
	RevokeTurnToken(ctx context.Context, token string)
}

// NoopAuthenticator treats every caller as the local owner and issues opaque placeholder tokens.
type NoopAuthenticator struct{ WorkspaceID, UserID string }

func (n NoopAuthenticator) Resolve(*http.Request) (Principal, error) {
	return Principal{Kind: PrincipalLocalOwner, WorkspaceID: n.WorkspaceID, UserID: n.UserID, Role: RoleOwner}, nil
}
func (n NoopAuthenticator) ResolveToken(context.Context, string) (Principal, error) {
	return Principal{Kind: PrincipalLocalOwner, WorkspaceID: n.WorkspaceID, UserID: n.UserID, Role: RoleOwner}, nil
}
func (NoopAuthenticator) IssueNodeToken(context.Context, string, string, string, string, int64, time.Duration) (string, error) {
	return NodeTokenPrefix + "noop", nil
}
func (NoopAuthenticator) RevokeNodeTokens(context.Context, string) error { return nil }
func (NoopAuthenticator) IssueTurnToken(context.Context, string, string, string, string, string, time.Duration) (string, error) {
	return "", nil
}
func (NoopAuthenticator) RevokeTurnToken(context.Context, string) {}
