package turn

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/textcut"
	"github.com/SnowingFox/ton618/server/internal/turnerror"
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
	// ErrorCodeRouteMismatch: the thread's harness can't run its model on its route (a Magpie
	// model id on Claude Code with no Magpie behind it, a Codex subscription on Claude Code, an
	// Official model the harness doesn't speak). Calm: the user picks another model (TON-144).
	ErrorCodeRouteMismatch = "route_mismatch"
	// ErrorCodeMagpieUnavailable: a Magpie model with no reachable Magpie gateway for the turn's
	// user (its device is offline or Magpie is stopped or turned off).
	ErrorCodeMagpieUnavailable = "magpie_unavailable"
)

// RouteMismatch builds the error for a (harness, route, model) that can't run together:
// "GPT-6.3 Astra isn't available on Claude Code here. Pick a model to continue."
func RouteMismatch(reason string) *RouteError {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "This model isn't available here"
	}
	return &RouteError{Code: ErrorCodeRouteMismatch, Message: reason + ". Pick a model to continue."}
}

// MagpieUnavailable builds the error for a Magpie model whose gateway isn't reachable.
func MagpieUnavailable(modelKey string) *RouteError {
	return &RouteError{
		Code:    ErrorCodeMagpieUnavailable,
		Message: provider.ModelDisplayName(modelKey) + " runs on Magpie on your computer, which can't be reached. Check that the computer is online and Magpie is running, or pick another model.",
	}
}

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
	ActorID     string
	Background  bool
	LaunchMeta  *harness.RouteMeta
	WorkspaceID string
	UserID      string
	// ThreadID is the thread the turn is for. CausedBy is who is confirmed to have caused it, "" = not known
	// (TurnRecord.CausedBy). It can be somebody else than UserID, whom the turn acts for.
	ThreadID string
	CausedBy string
	// Cause is CausedBy with how they were signed in, as of now.
	Cause    protocol.Cause
	Harness  protocol.HarnessID
	ModelKey string
	RouteID  string
	Route    RouteInfo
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

// routeUsable asks whether the turn's model can be used, and ends the turn when it can't. A turn on a cloud machine or in
// a sandbox asks before it wakes that, which costs time and money (TON-513), and again when it is awake: the answer can
// change meanwhile. inCloud: the turn has its sandbox already.
func (c *Coordinator) routeUsable(ctx context.Context, l turnLaunch, thread protocol.Thread, route *RouteInfo, inCloud bool, res *turnResources) bool {
	tgt, actor := l.tgtCfg, TurnActingUser(thread, l.input.UserID)
	rerr := c.preflightRoute(ctx, RoutePreflightInput{
		ActorID:       actor,
		Background:    computerBackground(thread, l.input),
		LaunchMeta:    &route.Meta,
		WorkspaceID:   thread.WorkspaceID,
		UserID:        actor,
		ThreadID:      thread.ID,
		CausedBy:      l.turnRecord.CausedBy,
		Cause:         l.m.causeNow(),
		Harness:       thread.Harness,
		ModelKey:      thread.ModelKey,
		RouteID:       thread.RouteID,
		Route:         *route,
		TargetIsLocal: !inCloud && thread.RunOn != "cloud" && tgt.Kind == protocol.TargetKindLocal && tgt.MachineID == "",
		NodeID:        tgt.NodeID,
		TargetName:    tgt.Name,
	})
	if rerr == nil {
		return true
	}
	res.addSpan("route.preflight", time.Now(), rerr, map[string]any{"code": rerr.Code, "routeId": thread.RouteID})
	c.failLaunch(l, rerr.Code, rerr)
	return false
}

// preflightRoute runs the installed availability check plus the structural checks the
// coordinator can do alone (a BYOK route with neither base URL nor key).
func (c *Coordinator) preflightRoute(ctx context.Context, in RoutePreflightInput) *RouteError {
	if in.Route.ForeignPersonal {
		return PersonalRouteNotYours()
	}
	if in.TargetIsLocal && in.NodeID == "" && in.Route.RouteKind == protocol.RouteKindSubscription {
		if rt, ok := c.resolveNode(""); ok && rt != nil {
			in.NodeID = rt.Info().ID
		}
	}
	if err := RouteCoherence(in.Harness, in.RouteID, in.ModelKey, in.Route); err != nil {
		return err
	}
	c.cfgMu.RLock()
	fn := c.routeAvailability
	c.cfgMu.RUnlock()
	if fn != nil {
		if err := fn(ctx, in); err != nil {
			return err
		}
	}
	if in.LaunchMeta != nil {
		if err := checkComputerPermit(*in.LaunchMeta); err != nil {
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

// RouteCoherence is the structural guard every turn passes before launch (main, aux and captain
// turns, TON-144): the static (harness, route, model) rules, and a Magpie route needs a base URL.
// Without it a Magpie model id runs on the harness's own login, which rejects or misroutes it.
func RouteCoherence(h protocol.HarnessID, routeID, modelKey string, route RouteInfo) *RouteError {
	if strings.TrimSpace(routeID) == "" {
		routeID = route.Meta.RouteID
	}
	if mm := provider.CheckCompatibility(h, routeID, modelKey); !mm.OK() {
		return RouteMismatch(mm.Reason)
	}
	if route.RouteKind == protocol.RouteKindMagpie && strings.TrimSpace(route.Meta.BaseURL) == "" {
		return MagpieUnavailable(modelKey)
	}
	// A Magpie id resolved to anything but a gateway route (subscription fallback, no route)
	// would reach the harness's own provider with a name it doesn't know.
	if strings.TrimSpace(routeID) == "magpie" && route.RouteKind != protocol.RouteKindMagpie &&
		route.RouteKind != protocol.RouteKindBYOK && route.RouteKind != protocol.RouteKindOfficial {
		return MagpieUnavailable(modelKey)
	}
	return nil
}

// routeFailureContext is what a failed turn knows about where and how it ran.
type routeFailureContext struct {
	// TargetName is the computer the turn ran on ("owner-mac"), for "signed out on …".
	TargetName string
	// WebSignIn: the turn carried the owner's web sign-in (not the computer's CLI login).
	WebSignIn bool
	// Kind is what the provider reported.
	Kind turnerror.Kind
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
	case ErrorCodeRouteMismatch, ErrorCodeMagpieUnavailable:
		return &RouteError{Code: lowCode, Message: strings.TrimSpace(msg)}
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
	case protocol.RouteKindMagpie:
		// The server gateway lost the computer Magpie runs on during the turn.
		if strings.Contains(low, "daemon_offline") || strings.Contains(low, "magpie relay is offline") {
			return MagpieUnavailable(meta.ProviderModelID)
		}
	case protocol.RouteKindSubscription:
		// A subscription runs on the owner's web sign-in or on the computer's own CLI login. The
		// provider's raw 401 (URLs, request ids) is logged server-side, never shown.
		label := SubscriptionLabel(h, meta.RouteID)
		notLoggedIn, rejected := isNotLoggedIn(low), rc.authRejected(low)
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
		if rc.authRejected(low) {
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

// authRejected: a refusal for another reason, such as a model that the plan doesn't include, is no reason
// to sign in again or to change the key.
func (rc routeFailureContext) authRejected(low string) bool {
	switch rc.Kind {
	case turnerror.Auth:
		return true
	case turnerror.ModelAccess, turnerror.AccessDenied:
		return false
	}
	return isAuthRejected(low)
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
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(hiddentoken.Hide(msg)), "\n", 2)[0])
	if line == "" {
		return ""
	}
	if len(line) > 200 {
		line = textcut.Start(line, 200) + "…"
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
