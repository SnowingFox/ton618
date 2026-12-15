package turn

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Route error codes: the turn's model route can't run. Pickers list every model without
// connection state, so these are what the user sees instead: a clear error block in the
// thread with one sentence of why and a fix action (the client maps the code to the button).
const (
	// ErrorCodeSubscriptionNotConnected: a subscription route (Claude / Codex) with no web
	// sign-in and no CLI login on the target.
	ErrorCodeSubscriptionNotConnected = "subscription_not_connected"
	// ErrorCodeOfficialUnavailable: the Official gateway has no upstream for the model's maker
	// (not configured) or the upstream is unreachable.
	ErrorCodeOfficialUnavailable = "official_unavailable"
	// ErrorCodeMissingAPIKey: a BYOK route without a usable key, or a route that no longer exists.
	ErrorCodeMissingAPIKey = "missing_api_key"
	// ErrorCodeUpstreamAuth: the provider rejected the credential (401/403, expired login).
	ErrorCodeUpstreamAuth = "upstream_auth_failed"
	// ErrorCodePersonalRouteNotYours: the thread's model runs on another member's personal key
	// or login, which only serves that member's own turns (TON-107). The sender picks a model
	// of their own; the owner's key is never used for them.
	ErrorCodePersonalRouteNotYours = "personal_route_not_yours"
)

// PersonalRouteNotYoursMessage is the thread copy when a member's turn hits another member's
// personal route. Calm: nothing is broken, the sender just needs a model of their own.
const PersonalRouteNotYoursMessage = "This thread's model uses another member's personal API key, which only runs their own messages. Pick a model of your own to continue."

// PersonalRouteNotYours builds the error for a turn whose route is someone else's personal one.
func PersonalRouteNotYours() *RouteError {
	return &RouteError{Code: ErrorCodePersonalRouteNotYours, Message: PersonalRouteNotYoursMessage}
}

// ForeignPersonalRoute marks a RouteInfo the resolver withheld because the route is another
// user's personal provider: RouteKind BYOK and RouteID set, but no credentials. Resolvers
// return it instead of the owner's key so the coordinator can fail with a clear error.
func ForeignPersonalRoute(routeID string) RouteInfo {
	return RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: routeID}, ForeignPersonal: true}
}

// RouteError is a classified route failure with copy fit for the thread's error block.
type RouteError struct {
	Code    string
	Message string
}

func (e *RouteError) Error() string { return e.Message }

// RouteAvailability reports whether a resolved route can run for the turn's owner. It is
// wired by the API server (subscriptions, Official gateway status); nil means "assume yes".
// Return a *RouteError to fail the turn before the harness starts, nil to proceed.
type RouteAvailability func(ctx context.Context, in RoutePreflightInput) *RouteError

// RoutePreflightInput is what a RouteAvailability check sees.
type RoutePreflightInput struct {
	WorkspaceID string
	UserID      string
	Harness     protocol.HarnessID
	ModelKey    string
	RouteID     string
	Route       RouteInfo
	// TargetIsLocal: the turn runs on the owner's own paired computer, whose CLI login may
	// serve a subscription route even without a web sign-in.
	TargetIsLocal bool
	// NodeID and TargetName identify the computer the turn runs on (for "signed out on …").
	NodeID     string
	TargetName string
}

// SetRouteAvailability installs the pre-launch route check.
func (c *Coordinator) SetRouteAvailability(fn RouteAvailability) {
	c.cfgMu.Lock()
	c.routeAvailability = fn
	c.cfgMu.Unlock()
}

// SubscriptionLabel names a subscription route for copy ("Claude", "Codex").
func SubscriptionLabel(h protocol.HarnessID, routeID string) string {
	r := strings.ToLower(routeID)
	switch {
	case strings.Contains(r, "claude") || (r == "" && h == protocol.HarnessClaudeCode):
		return "Claude"
	case strings.Contains(r, "codex") || (r == "" && h == protocol.HarnessCodex):
		return "Codex"
	case h == protocol.HarnessClaudeCode:
		return "Claude"
	case h == protocol.HarnessCodex:
		return "Codex"
	}
	return "subscription"
}

// SubscriptionNotConnected builds the error for a subscription route with no sign-in.
func SubscriptionNotConnected(label string) *RouteError {
	return &RouteError{
		Code:    ErrorCodeSubscriptionNotConnected,
		Message: label + " subscription not connected. Connect it in Settings > Models to run this model.",
	}
}

// SubscriptionSignedOut builds the error for a subscription whose CLI is signed out on the
// computer the turn runs on (and the user has no web sign-in for it). The client shows the first
// sentence as the title and links "Sign in to <label>" to Settings > Models.
func SubscriptionSignedOut(label, device string) *RouteError {
	return &RouteError{
		Code:    ErrorCodeSubscriptionNotConnected,
		Message: label + " is signed out on " + DeviceLabel(device) + ". Run `" + loginCommand(label) + "` on that computer, or sign in to " + label + " in Settings > Models.",
	}
}

// DeviceLabel names a computer in copy: its device/target name, or "this computer".
func DeviceLabel(name string) string {
	n := strings.TrimSpace(name)
	if n == "" || strings.EqualFold(n, "Local Machine") || strings.EqualFold(n, "local") {
		return "this computer"
	}
	return n
}

func loginCommand(label string) string {
	if label == "Claude" {
		return "claude auth login"
	}
	return "codex login"
}

// OfficialUnavailableMessage is the thread copy when an Official model can't run (gateway
// unconfigured, unreachable or out of operator supply). Official is ton618's own gateway, so
// the fix is never the user's own subscription or key: they pick another model.
const OfficialUnavailableMessage = "Official models are temporarily unavailable. Pick another model."

// OfficialUnavailable builds the error for an Official model whose gateway can't serve it.
func OfficialUnavailable(string) *RouteError {
	return &RouteError{Code: ErrorCodeOfficialUnavailable, Message: OfficialUnavailableMessage}
}

// MissingAPIKey builds the error for a BYOK route without a usable key.
func MissingAPIKey(label string) *RouteError {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "this provider"
	}
	return &RouteError{
		Code:    ErrorCodeMissingAPIKey,
		Message: "No API key for " + label + ". Add one in Settings > Models to run this model.",
	}
}

// preflightRoute runs the installed availability check plus the structural checks the
// coordinator can do alone (a BYOK route with neither base URL nor key).
func (c *Coordinator) preflightRoute(ctx context.Context, in RoutePreflightInput) *RouteError {
	if in.Route.ForeignPersonal {
		return PersonalRouteNotYours()
	}
	c.cfgMu.RLock()
	fn := c.routeAvailability
	c.cfgMu.RUnlock()
	if fn != nil {
		if err := fn(ctx, in); err != nil {
			return err
		}
	}
	if in.Route.RouteKind == protocol.RouteKindBYOK &&
		strings.TrimSpace(in.Route.Meta.BaseURL) == "" && strings.TrimSpace(in.Route.Meta.APIKey) == "" {
		label := in.Route.Meta.RouteLabel
		if label == "" {
			label = in.Route.Meta.Provider
		}
		return MissingAPIKey(label)
	}
	return nil
}

// routeFailureContext is what a failed turn knows about where and how it ran.
type routeFailureContext struct {
	// TargetName is the computer the turn ran on ("owner-mac"), for "signed out on …".
	TargetName string
	// WebSignIn: the turn carried the owner's web sign-in (not the computer's CLI login).
	WebSignIn bool
}

// classifyRouteFailure turns a raw harness / gateway failure on a route into a RouteError when
// it is clearly a route problem the user can fix (not connected, auth rejected, gateway
// unconfigured). Returns nil for anything else, which the general error policy handles.
func classifyRouteFailure(h protocol.HarnessID, kind protocol.ModelRouteKind, meta harness.RouteMeta, code, msg string, rc routeFailureContext) *RouteError {
	low := strings.ToLower(strings.TrimSpace(msg))
	lowCode := strings.ToLower(strings.TrimSpace(code))
	switch lowCode {
	case ErrorCodeOfficialUnavailable:
		return OfficialUnavailable("")
	case ErrorCodePersonalRouteNotYours:
		return PersonalRouteNotYours()
	case ErrorCodeSubscriptionNotConnected, ErrorCodeMissingAPIKey, ErrorCodeUpstreamAuth:
		return &RouteError{Code: lowCode, Message: strings.TrimSpace(msg)}
	}
	switch kind {
	case protocol.RouteKindOfficial:
		// Official is ton618's gateway: its supply problems never send the user to their own
		// subscription or key.
		if strings.Contains(low, "has no upstream configured") || strings.Contains(low, "has no upstream for") ||
			strings.Contains(low, "official gateway not configured") || strings.Contains(low, "official gateway upstream is unreachable") ||
			strings.Contains(low, "official models are temporarily unavailable") || strings.Contains(low, "supply_exhausted") ||
			strings.Contains(low, "official_unavailable") || strings.Contains(low, "upstream_auth") {
			return OfficialUnavailable("")
		}
	case protocol.RouteKindSubscription:
		// A subscription runs on the owner's web sign-in or on the computer's own CLI login. The
		// provider's raw 401 (URLs, request ids) is logged server-side, never shown.
		label := SubscriptionLabel(h, meta.RouteID)
		notLoggedIn, rejected := isNotLoggedIn(low), isAuthRejected(low)
		switch {
		case (notLoggedIn || rejected) && !rc.WebSignIn && label != "subscription":
			return SubscriptionSignedOut(label, rc.TargetName)
		case notLoggedIn:
			return SubscriptionNotConnected(label)
		case rejected:
			return &RouteError{
				Code:    ErrorCodeUpstreamAuth,
				Message: label + " rejected the sign-in (expired or revoked). Reconnect it in Settings > Models.",
			}
		}
	case protocol.RouteKindBYOK, protocol.RouteKindBuiltin:
		if strings.Contains(low, "missing api key") || strings.Contains(low, "no api key") || strings.Contains(low, "api key is required") {
			label := cleanGatewayDisplayName(meta.RouteLabel, meta.Provider)
			return MissingAPIKey(label)
		}
		if isAuthRejected(low) {
			label := cleanGatewayDisplayName(meta.RouteLabel, meta.Provider)
			if label == "" {
				label = "Your provider"
			}
			return &RouteError{
				Code:    ErrorCodeUpstreamAuth,
				Message: label + " rejected the API key. Update the key in Settings > Models." + rawDetail(msg),
			}
		}
	}
	return nil
}

func isNotLoggedIn(low string) bool {
	return strings.Contains(low, "not logged in") ||
		strings.Contains(low, "please run /login") ||
		strings.Contains(low, "run `codex login`") ||
		strings.Contains(low, "run codex login") ||
		strings.Contains(low, "no credentials found") ||
		strings.Contains(low, "not signed in")
}

func isAuthRejected(low string) bool {
	return strings.Contains(low, "invalid api key") ||
		strings.Contains(low, "missing bearer") ||
		strings.Contains(low, "unexpected status 401") ||
		strings.Contains(low, "invalid x-api-key") ||
		strings.Contains(low, "invalid_api_key") ||
		strings.Contains(low, "authentication_error") ||
		strings.Contains(low, "failed to authenticate") ||
		strings.Contains(low, "oauth token has expired") ||
		strings.Contains(low, "token expired") ||
		strings.Contains(low, "refresh token") && strings.Contains(low, "invalid") ||
		strings.Contains(low, "api error: 401") ||
		strings.Contains(low, "api error: 403") ||
		strings.Contains(low, "status 401") ||
		strings.Contains(low, "status code 401") ||
		strings.Contains(low, "401 unauthorized")
}

// rawDetail keeps the provider's first error line (never a stack trace) for the user's own
// routes, so a key problem stays debuggable: "\n\nDetails: API Error: 401 invalid x-api-key".
func rawDetail(msg string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(msg), "\n", 2)[0])
	if line == "" {
		return ""
	}
	if len(line) > 200 {
		line = line[:200] + "…"
	}
	return "\n\nDetails: " + line
}

// asRouteError unwraps a *RouteError.
func asRouteError(err error) (*RouteError, bool) {
	var re *RouteError
	if errors.As(err, &re) {
		return re, true
	}
	return nil, false
}
