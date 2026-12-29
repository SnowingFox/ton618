// Package gatewayapi is the contract between ton618-server and ton618-gateway (TON-66).
//
// Official is OUR gateway: ton618 owns and maintains the supply (operator-owned accounts and
// API keys in a self-hosted magpie) and the relay. ton618-server authenticates the caller and
// forwards each Official request to ton618-gateway with:
//
//   - Authorization: Bearer <service token>   (TON618_GATEWAY_TOKEN, both directions), and
//   - X-Ton618-Principal: <payload>.<sig>      the caller, signed with a second key
//     (TON618_GATEWAY_PRINCIPAL_KEY): workspace, user, thread/turn, tier, request id, expiry.
//
// The gateway never sees users' credentials, and Official never uses them: no user
// subscription (web or CLI sign-in), no user BYOK key, no fallback to them. User subscriptions
// and BYOK stay on their own routes and serve only that user's own turns.
package gatewayapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Headers.
const (
	PrincipalHeader = "X-Ton618-Principal"
	RequestIDHeader = "X-Ton618-Request-Id"
	ErrorCodeHeader = "X-Ton618-Error-Code"
	// ServedByHeader names the supply that served a call (provider/account), for audit.
	ServedByHeader = "X-Ton618-Served-By"
)

// Tier selects which operator supply a caller may use.
//
//   - TierShared: every workspace. Operator API keys only (OpenRouter, ...).
//   - TierTeam:   members of the owner's workspace. Shared, plus operator subscription accounts
//     marked "team".
//   - TierOwner:  the owner. Everything the operator registered, including owner-only
//     subscription accounts.
type Tier string

const (
	TierShared Tier = "shared"
	TierTeam   Tier = "team"
	TierOwner  Tier = "owner"
)

// Valid reports whether t is a known tier.
func (t Tier) Valid() bool { return t == TierShared || t == TierTeam || t == TierOwner }

// Principal is who an Official request is for. Every field is set by ton618-server from the
// authenticated caller; the gateway trusts it only when the signature verifies.
type Principal struct {
	WorkspaceID string `json:"ws"`
	UserID      string `json:"user"`
	APIKeyID    string `json:"key,omitempty"`
	ThreadID    string `json:"thread,omitempty"`
	TurnID      string `json:"turn,omitempty"`
	Tier        Tier   `json:"tier"`
	RequestID   string `json:"req"`
	Expires     int64  `json:"exp"` // unix seconds
	// RateLimitRPM: the caller's own requests-per-minute cap (0 = gateway default).
	RateLimitRPM int `json:"rpm,omitempty"`
}

// PrincipalTTL is how long a signed principal is accepted.
const PrincipalTTL = 60 * time.Second

// Errors from VerifyPrincipal.
var (
	ErrPrincipalMissing = errors.New("gatewayapi: principal missing")
	ErrPrincipalInvalid = errors.New("gatewayapi: principal signature invalid")
	ErrPrincipalExpired = errors.New("gatewayapi: principal expired")
)

// SignPrincipal encodes p as base64url(JSON) "." base64url(HMAC-SHA256).
func SignPrincipal(p Principal, key []byte) (string, error) {
	if len(key) < 16 {
		return "", errors.New("gatewayapi: principal key too short")
	}
	if p.WorkspaceID == "" || p.RequestID == "" || !p.Tier.Valid() {
		return "", fmt.Errorf("gatewayapi: principal needs workspace, request id and tier (%q)", p.Tier)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac(payload, key)), nil
}

// VerifyPrincipal checks the signature and expiry and returns the principal.
func VerifyPrincipal(token string, key []byte, now time.Time) (Principal, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Principal{}, ErrPrincipalMissing
	}
	payload, sig, ok := strings.Cut(token, ".")
	if !ok || len(key) < 16 {
		return Principal{}, ErrPrincipalInvalid
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(payload, key)) {
		return Principal{}, ErrPrincipalInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Principal{}, ErrPrincipalInvalid
	}
	var p Principal
	if err := json.Unmarshal(raw, &p); err != nil {
		return Principal{}, ErrPrincipalInvalid
	}
	if p.WorkspaceID == "" || p.RequestID == "" || !p.Tier.Valid() {
		return Principal{}, ErrPrincipalInvalid
	}
	if now.Unix() > p.Expires {
		return Principal{}, ErrPrincipalExpired
	}
	return p, nil
}

func mac(payload string, key []byte) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte("ton618-gateway-principal-v1\n"))
	_, _ = h.Write([]byte(payload))
	return h.Sum(nil)
}

// Error codes the gateway returns (error.code in the body and X-Ton618-Error-Code). The
// run-time error UX keys off these only.
const (
	CodeOutOfCredits        = "out_of_credits"          // 402: the workspace's credits can't cover the call
	CodeMemberCap           = "member_cap"              // 402: the caller's own spending cap of the month is reached
	CodeOrganizationCap     = "organization_cap"        // 402: the workspace's
	CodeFreeModelsUsedUp    = "free_models_used_up"     // 402: the calls of this month cost what the service allows
	CodeFreeModelsTooLittle = "free_models_too_little"  // 402: the call costs more than what is left; a cheaper one may run
	CodeRateLimited         = "rate_limited"            // 429: the caller's own rate limit
	CodeSupplyExhausted     = "supply_exhausted"        // 429: every operator account for the model is used up
	CodeUpstreamBusy        = "upstream_busy"           // 429/529: provider rate limit or overload
	CodeContextLength       = "context_length_exceeded" // 400
	CodeModelNotAvailable   = "model_not_available"     // 404: no operator supply for this model and caller
	CodeOfficialUnavailable = "official_unavailable"    // 503: the gateway or magpie is down / unconfigured
	CodeUpstreamAuth        = "upstream_auth"           // 502: an operator key was rejected (operator alert)
	CodeUpstreamError       = "upstream_error"          // 502
	CodeUnauthorized        = "unauthorized"            // 401: service token or principal invalid
	CodeBillingUnavailable  = "billing_unavailable"     // 503
	CodeInvalidRequest      = "invalid_request"         // 400
)

// ReserveRequest asks ton618-server to hold credits for an Official request.
type ReserveRequest struct {
	WorkspaceID string `json:"workspaceId"`
	UserID      string `json:"userId"`
	RequestID   string `json:"requestId"`
	// TurnID is the turn that calls. One that began with credits may finish below zero.
	TurnID string `json:"turnId,omitempty"`
	Micros int64  `json:"micros"`
	// MinMicros is what the call costs at least: its prompt and a short answer.
	MinMicros int64 `json:"minMicros,omitempty"`
}

// ReserveResponse is the hold, or a refusal.
type ReserveResponse struct {
	Allowed bool   `json:"allowed"`
	Micros  int64  `json:"micros"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// MaxOutputTokens: the person's free allowance pays, so the answer is bounded and the whole call has to fit into the hold.
	MaxOutputTokens int64 `json:"maxOutputTokens,omitempty"`
}

// ExtendRequest grows a hold, or keeps it from expiring.
type ExtendRequest struct {
	WorkspaceID string `json:"workspaceId"`
	RequestID   string `json:"requestId"`
	Micros      int64  `json:"micros"`
}

// ExtendResponse is the new held amount (less than asked: the credits ran out).
type ExtendResponse struct {
	Micros int64 `json:"micros"`
}

// Usage kinds.
const (
	// UsageBilled: charged to the workspace's credits (settles the hold).
	UsageBilled = "billed"
	// UsageEstimate: an operator subscription served the owner (or team); never billed, recorded
	// as an estimated cost at list price.
	UsageEstimate = "estimate"
	// UsageRelease: the call surely cost nothing; the hold is given back.
	UsageRelease = "release"
	// UsageUnknown: nobody knows what the call cost. The person pays nothing, and the service counts the whole hold as spent.
	UsageUnknown = "unknown"
)

// UsageReport is what one Official request used. Idempotent on RequestID.
type UsageReport struct {
	Kind             string `json:"kind"`
	WorkspaceID      string `json:"workspaceId"`
	UserID           string `json:"userId"`
	APIKeyID         string `json:"apiKeyId,omitempty"`
	ThreadID         string `json:"threadId,omitempty"`
	TurnID           string `json:"turnId,omitempty"`
	RequestID        string `json:"requestId"`
	Tier             Tier   `json:"tier"`
	ModelKey         string `json:"modelKey"`
	Endpoint         string `json:"endpoint"`
	ServedBy         string `json:"servedBy,omitempty"` // provider/account from magpie
	Status           int    `json:"status"`
	ErrorCode        string `json:"errorCode,omitempty"`
	InputTokens      int64  `json:"inputTokens"`
	OutputTokens     int64  `json:"outputTokens"`
	CacheReadTokens  int64  `json:"cacheReadTokens"`
	CacheWriteTokens int64  `json:"cacheWriteTokens"`
	ListCostMicros   int64  `json:"listCostMicros"`
	// UpstreamMicros is what the provider says a billed call cost. Only an older gateway leaves it out.
	UpstreamMicros *int64    `json:"upstreamMicros,omitempty"`
	Stream         bool      `json:"stream"`
	LatencyMS      int64     `json:"latencyMs"`
	TTFBMS         int64     `json:"ttfbMs"`
	Started        time.Time `json:"started"`
}

// UsageResponse reports what was charged.
type UsageResponse struct {
	ChargedMicros int64 `json:"chargedMicros"`
}

// Status is GET /internal/status on the gateway.
type Status struct {
	OK     bool              `json:"ok"`
	Reason string            `json:"reason,omitempty"`
	Makers map[string]Makers `json:"makers"`
	// Models: catalog ids with supply, per tier.
	Models map[Tier][]string `json:"models"`
}

// Makers is one maker's availability per tier.
type Makers struct {
	Shared bool `json:"shared"`
	Team   bool `json:"team"`
	Owner  bool `json:"owner"`
}

// TierFor picks a caller's tier: the operator owner gets owner; members of the owner's
// workspace get team; everyone else gets shared. An unset owner means everyone is shared.
func TierFor(ctx context.Context, ownerUserID, ownerWorkspaceID, workspaceID, userID string, isMember func(ctx context.Context, workspaceID, userID string) bool) Tier {
	ownerUserID, userID = strings.TrimSpace(ownerUserID), strings.TrimSpace(userID)
	if ownerUserID == "" || userID == "" {
		return TierShared
	}
	if userID == ownerUserID {
		return TierOwner
	}
	if ownerWorkspaceID != "" && workspaceID == ownerWorkspaceID && isMember != nil && isMember(ctx, ownerWorkspaceID, userID) {
		return TierTeam
	}
	return TierShared
}
