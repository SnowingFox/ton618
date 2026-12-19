package turn

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// ErrorCodeUserGateway identifies an LLM / gateway / auth / provider error originating from
	// the user's own gateway, subscription, Magpie instance, or custom BYOK provider. The raw
	// upstream error message is passed through verbatim.
	ErrorCodeUserGateway = "user_gateway_error"

	// ErrorCodeGatewayConnection identifies a sanitized connection, auth, or upstream failure on
	// Galaxia's managed / official gateway (or internal platform turn-token relay). Raw internal
	// details are logged server-side and never exposed to the client.
	ErrorCodeGatewayConnection = "gateway_connection_error"

	// ErrorCodeMachineError is the fallback code for unclassified cloud machine launch/runtime
	// failures so the UI always renders a friendly machine notice instead of a raw error box.
	ErrorCodeMachineError = "machine_error"

	// ManagedGatewayErrorMessage is the calm user-facing copy emitted when Galaxia's managed
	// gateway fails with an internal auth, relay, upstream, or connection error.
	ManagedGatewayErrorMessage = "Couldn't connect to the AI gateway. Please try again."
)

// ErrorCodeDeviceOffline: the device the turn ran on went offline mid-turn (TON-144).
const ErrorCodeDeviceOffline = "device_offline"

// DeviceOfflineMessage is the thread copy for a turn whose device dropped mid-turn.
func DeviceOfflineMessage(device string) string {
	return DeviceLabel(device) + " went offline during this turn, so the agent stopped. Send again once it's back online."
}

func isProcessExitCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "process_exit_error", "process_exited_unexpectedly", "stream_read_error", "wait_error":
		return true
	}
	return false
}

// claudeUnrecognizedModelPrefix is a warning Claude Code prints on stderr when it runs a model
// name it doesn't know (any gateway model id). It is telemetry, not an error: never the reason.
const claudeUnrecognizedModelPrefix = "[claude-code:unrecognized_model]"

// stripCLIWarnings drops known non-error stderr lines from a raw failure message.
func stripCLIWarnings(msg string) string {
	if !strings.Contains(msg, claudeUnrecognizedModelPrefix) {
		return msg
	}
	lines := strings.Split(msg, "\n")
	kept := lines[:0]
	for _, ln := range lines {
		if strings.HasPrefix(strings.TrimSpace(ln), claudeUnrecognizedModelPrefix) {
			continue
		}
		kept = append(kept, ln)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

type turnFailureInput struct {
	Harness           protocol.HarnessID
	RouteKind         protocol.ModelRouteKind
	RouteMeta         harness.RouteMeta
	IsCloudMachine    bool
	UsedPlatformRelay bool
	// TargetName / WebSignIn: where the turn ran and whether it carried a web sign-in.
	TargetName string
	WebSignIn  bool
	Code       string
	Message    string
}

type turnFailureResult struct {
	Code      string
	Message   string
	Sanitized bool
}

func (c *Coordinator) classifyErrorForTurn(
	ctx context.Context,
	thread protocol.Thread,
	turnID string,
	turnReq harness.TurnRequest,
	m *managedTurn,
	rawCode, rawMessage string,
) turnFailureResult {
	var isCloudMachine, usedPlatformRelay, webSignIn bool
	var targetName, nodeID string
	if m != nil {
		c.mu.RLock()
		isCloudMachine = m.isCloudMachine
		usedPlatformRelay = m.usedPlatformRelay
		targetName = m.targetName
		webSignIn = m.webSignIn
		nodeID = m.nodeID
		c.mu.RUnlock()
	}
	// The device dropped mid-turn (its daemon stopped, the computer slept): the agent process
	// died with it, and whatever it last printed (a stray CLI warning) is not the reason.
	if nodeID != "" && isProcessExitCode(rawCode) && c.nodes != nil {
		if _, online := c.nodes.GetNode(nodeID); !online {
			return turnFailureResult{Code: ErrorCodeDeviceOffline, Message: DeviceOfflineMessage(targetName), Sanitized: true}
		}
	}

	routeMeta := turnReq.RouteMeta
	if turnReq.RouteKind == protocol.RouteKindBYOK &&
		strings.TrimSpace(routeMeta.RouteLabel) == "" &&
		strings.TrimSpace(routeMeta.RouteID) != "" &&
		c.store != nil {
		if configs, err := c.store.ListProviderConfigs(ctx, thread.WorkspaceID); err == nil {
			for _, cfg := range configs {
				if cfg.ID == routeMeta.RouteID && strings.TrimSpace(cfg.Name) != "" {
					routeMeta.RouteLabel = cfg.Name
					break
				}
			}
		}
	}

	res := classifyTurnFailure(turnFailureInput{
		Harness:           thread.Harness,
		RouteKind:         turnReq.RouteKind,
		RouteMeta:         routeMeta,
		IsCloudMachine:    isCloudMachine,
		UsedPlatformRelay: usedPlatformRelay,
		TargetName:        targetName,
		WebSignIn:         webSignIn,
		Code:              rawCode,
		Message:           rawMessage,
	})
	if res.Sanitized {
		log.Printf(
			"turn %s (thread %s, route=%s/%s): sanitized turn error as %s (rawCode=%q): %s",
			turnID, thread.ID, turnReq.RouteKind, routeMeta.RouteID, res.Code, rawCode, rawMessage,
		)
	}
	return res
}

// classifyTurnFailure applies Galaxia's route-aware error policy to a failed turn or mid-turn
// error event:
//  1. Special codes (`bypass_permissions_disabled`, billing credit refusals, `machine_*`) are
//     preserved intact; unclassified cloud-machine runtime failures fall back to `machine_error`.
//  2. Genuine user-caused non-gateway errors (context length, turn/budget limits, content policy,
//     unsupported model) are preserved unmasked even on the managed official gateway.
//  3. LLM / gateway / auth / network errors are routed by ownership:
//     - Managed / official gateway (or internal platform relay auth error): masked behind
//     `gateway_connection_error` with a calm generic message (`Sanitized: true` so the caller
//     logs the full raw error server-side).
//     - User's own gateway / Magpie / subscription / BYOK: tagged `user_gateway_error` with a
//     clean source label and the FULL raw error message passed through verbatim.
func classifyTurnFailure(in turnFailureInput) turnFailureResult {
	code := strings.TrimSpace(in.Code)
	rawMsg := strings.TrimSpace(in.Message)
	msg := stripCLIWarnings(rawMsg)
	if msg == "" && rawMsg != "" {
		// Only Claude Code's unknown-model warning: the process ended without saying why. The
		// thread's model name isn't one Claude Code serves without a gateway behind it.
		return turnFailureResult{
			Code:      ErrorCodeRouteMismatch,
			Message:   "The agent stopped without an error. Its model may not be available on " + harnessLabel(in.Harness) + " here. Pick a model to continue.",
			Sanitized: true,
		}
	}

	// Never let "success" escape as an error code.
	if strings.EqualFold(code, "success") {
		code = ""
	}

	// 1. Preserve bypass-permissions recovery flow.
	if code == harness.BypassPermissionsErrorCode || harness.IsBypassPermissionsFailure(msg) {
		return turnFailureResult{
			Code:    harness.BypassPermissionsErrorCode,
			Message: msg,
		}
	}

	// 2. Preserve Galaxia billing / credit admission errors, but only where galaxia bills: the
	//    Official gateway, its platform relay and cloud machines. A user's own subscription or
	//    key is never out of galaxia credits (TON-92); a credits error there is its provider's own
	//    and falls through to the user-gateway pass-through below.
	managedRoute := isManagedGatewayRoute(in.RouteKind, in.RouteMeta)
	if isBillingErrorCode(code) && (managedRoute || in.IsCloudMachine || in.UsedPlatformRelay) {
		return turnFailureResult{
			Code:    code,
			Message: msg,
		}
	}
	if managedRoute && isOfficialBillingErrorText(msg) {
		outCode := code
		if outCode == "" || isGenericHarnessErrorCode(outCode) {
			outCode = "model_out_of_credits"
		}
		return turnFailureResult{
			Code:    outCode,
			Message: msg,
		}
	}

	// 3. Preserve machine_* errors and catch unclassified cloud-machine runtime failures.
	if strings.HasPrefix(strings.ToLower(code), "machine_") {
		return turnFailureResult{
			Code:    code,
			Message: msg,
		}
	}
	if in.IsCloudMachine && isMachineRuntimeFailure(code, msg) && !isLLMOrGatewayFailure(code, msg) {
		return turnFailureResult{
			Code:    classifyMachineRuntimeCode(msg),
			Message: msg,
		}
	}

	// 4. Preserve genuine user-caused non-gateway LLM errors (never mask on managed gateway).
	if isContextLengthFailure(code, msg) {
		outCode := code
		if outCode == "" || isGenericHarnessErrorCode(outCode) {
			outCode = "context_length_exceeded"
		}
		return turnFailureResult{
			Code:    outCode,
			Message: msg,
		}
	}
	if isPreservedNonGatewayCode(code) {
		return turnFailureResult{
			Code:    code,
			Message: msg,
		}
	}
	if isContentPolicyFailure(code, msg) {
		outCode := code
		if outCode == "" || isGenericHarnessErrorCode(outCode) {
			outCode = "content_policy_violation"
		}
		return turnFailureResult{
			Code:    outCode,
			Message: msg,
		}
	}
	if isModelNotFoundFailure(code, msg) {
		outCode := code
		if outCode == "" || isGenericHarnessErrorCode(outCode) {
			outCode = "model_not_found"
		}
		return turnFailureResult{
			Code:    outCode,
			Message: msg,
		}
	}

	// 5. Route problems the user can fix (subscription not connected, key rejected, Official
	//    gateway unconfigured) get a classified code and one actionable sentence; the raw error
	//    is logged server-side (Sanitized).
	if re := classifyRouteFailure(in.Harness, in.RouteKind, in.RouteMeta, code, msg, routeFailureContext{TargetName: in.TargetName, WebSignIn: in.WebSignIn}); re != nil {
		return turnFailureResult{Code: re.Code, Message: re.Message, Sanitized: re.Message != msg}
	}

	// 6. Route-aware LLM / gateway / auth / network classification.
	if isLLMOrGatewayFailure(code, msg) {
		if managedRoute || (in.UsedPlatformRelay && isInternalPlatformRelayError(msg)) {
			return turnFailureResult{
				Code:      ErrorCodeGatewayConnection,
				Message:   ManagedGatewayErrorMessage,
				Sanitized: true,
			}
		}
		prefix := formatUserGatewayPrefix(in.RouteKind, in.RouteMeta, in.Harness)
		return turnFailureResult{
			Code:    ErrorCodeUserGateway,
			Message: attachUserGatewayPrefix(prefix, msg),
		}
	}

	if code == "" {
		code = "turn_failed"
	}
	return turnFailureResult{
		Code:    code,
		Message: msg,
	}
}

// classifyLaunchFailure assigns a clean error code when async turn launch fails before the
// harness starts streaming, ensuring cloud machine launch/node/runtime errors always carry a
// `machine_*` code (while preserving local `start_turn_failed` and `bypass_permissions_disabled`).
func classifyLaunchFailure(isCloudMachine bool, defaultCode string, launchErr error) string {
	msg := ""
	if launchErr != nil {
		msg = launchErr.Error()
	}
	if harness.IsBypassPermissionsFailure(msg) {
		return harness.BypassPermissionsErrorCode
	}
	code := strings.TrimSpace(defaultCode)
	if strings.EqualFold(code, "success") {
		code = ""
	}
	if isBillingErrorCode(code) || strings.HasPrefix(strings.ToLower(code), "machine_") {
		return code
	}
	if isCloudMachine {
		return classifyMachineRuntimeCode(msg)
	}
	if code == "" {
		return "start_turn_failed"
	}
	return code
}

func isManagedGatewayRoute(routeKind protocol.ModelRouteKind, meta harness.RouteMeta) bool {
	if routeKind == protocol.RouteKindOfficial {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(meta.RouteID), "official") {
		return true
	}
	base := strings.ToLower(strings.TrimSpace(meta.BaseURL))
	return strings.Contains(base, "/gateway/official")
}

// isInternalPlatformRelayError matches errors generated by Galaxia's own ModelGateway turn-token
// authentication or relay plumbing (never by a user's external provider or local Magpie).
func isInternalPlatformRelayError(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	return strings.Contains(low, "invalid or unknown token") ||
		strings.Contains(low, "route gateways accept turn tokens only") ||
		strings.Contains(low, "this turn token is for another route") ||
		strings.Contains(low, "this token cannot use the official gateway") ||
		strings.Contains(low, "could not verify the token") ||
		strings.Contains(low, "authentication is not configured") ||
		strings.Contains(low, "auth_unavailable") ||
		strings.Contains(low, "model routes are not configured") ||
		strings.Contains(low, "missing api key: send authorization: bearer galaxia_sk_") ||
		strings.Contains(low, "missing api key: send authorization: bearer ton_sk_") || // pre-rename (TON-187) message
		strings.Contains(low, "galaxia_tt_") ||
		strings.Contains(low, "ton_tt_") // pre-rename (TON-187) token prefix
}

func isBillingErrorCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "out_of_credits", "model_out_of_credits", "insufficient_credits", "no_plan", "plan_size_locked":
		return true
	default:
		return false
	}
}

func isOfficialBillingErrorText(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(low, "out_of_credits") ||
		strings.Contains(low, "model_out_of_credits") ||
		strings.Contains(low, "insufficient_credits") ||
		strings.Contains(low, "out of credits") ||
		strings.Contains(low, "insufficient credits") ||
		strings.Contains(low, "api error: 402") ||
		strings.Contains(low, "status 402") ||
		strings.Contains(low, "status code 402") ||
		strings.Contains(low, "http 402") ||
		strings.Contains(low, "payment required")
}

func harnessLabel(h protocol.HarnessID) string {
	switch h {
	case protocol.HarnessCodex:
		return "Codex"
	case protocol.HarnessOpenCode:
		return "OpenCode"
	}
	return "Claude Code"
}

func isGenericHarnessErrorCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "", "success", "turn_failed", "error_during_execution",
		"claude_error", "llm_error", "provider_error", "gateway_auth_error",
		"codex_error", "codex_turn_failed", "codex_exec_error", "codex_exec_failed",
		"opencode_error", "opencode_run_error", "opencode_acp_error",
		"process_exit_error", "process_exited_unexpectedly", "wait_error":
		return true
	default:
		return false
	}
}

func isPreservedNonGatewayCode(code string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "error_max_turns", "error_max_budget_usd", "error_max_structured_output_retries",
		"server_restarted":
		return true
	default:
		return false
	}
}

func isContextLengthFailure(code, msg string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "context_length_exceeded", "prompt_too_long":
		return true
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(low, "context_length_exceeded") ||
		strings.Contains(low, "context length exceeded") ||
		strings.Contains(low, "maximum context length") ||
		strings.Contains(low, "prompt is too long") ||
		strings.Contains(low, "input is too long") ||
		strings.Contains(low, "too many tokens") ||
		strings.Contains(low, "request_too_large") ||
		strings.Contains(low, "request too large") ||
		strings.Contains(low, "payload too large") ||
		strings.Contains(low, "api error: 413") ||
		strings.Contains(low, "status 413")
}

func isContentPolicyFailure(code, msg string) bool {
	if strings.EqualFold(strings.TrimSpace(code), "content_policy_violation") {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(low, "content_policy") ||
		strings.Contains(low, "content policy") ||
		strings.Contains(low, "safety filter") ||
		strings.Contains(low, "output blocked by content filtering")
}

func isModelNotFoundFailure(code, msg string) bool {
	if strings.EqualFold(strings.TrimSpace(code), "model_not_found") {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	return strings.Contains(low, "is not available on the official gateway")
}

func isMachineRuntimeFailure(code, msg string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "stream_read_error", "process_exited_unexpectedly", "wait_error", "codex_disconnected":
		// On a cloud machine, check if the message points at node/container/machine transport failure.
		low := strings.ToLower(strings.TrimSpace(msg))
		if low == "" {
			return false
		}
		if strings.Contains(low, "node") || strings.Contains(low, "machine") ||
			strings.Contains(low, "container") || strings.Contains(low, "websocket") ||
			strings.Contains(low, "rpc") || strings.Contains(low, "disconnected") ||
			strings.Contains(low, "stream closed") {
			return true
		}
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	return (strings.Contains(low, "node ") && (strings.Contains(low, "offline") || strings.Contains(low, "not connected") || strings.Contains(low, "disconnected"))) ||
		strings.Contains(low, "no such container") ||
		strings.Contains(low, "container is not running") ||
		strings.Contains(low, "build execution target") ||
		strings.Contains(low, "machine node")
}

func classifyMachineRuntimeCode(msg string) string {
	low := strings.ToLower(strings.TrimSpace(msg))
	if strings.Contains(low, "disconnected") || strings.Contains(low, "websocket") || strings.Contains(low, "stream closed") {
		return "machine_disconnected"
	}
	if strings.Contains(low, "not connected") || strings.Contains(low, "offline") || strings.Contains(low, "unreachable") {
		return "machine_unavailable"
	}
	return ErrorCodeMachineError
}

func isLLMOrGatewayFailure(code, msg string) bool {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case ErrorCodeUserGateway, ErrorCodeGatewayConnection,
		"gateway_auth_error", "gateway_error",
		"llm_error", "provider_error", "provider_billing_error", "rate_limited",
		"upstream_error", "upstream_unavailable", "route_unavailable", "auth_unavailable",
		"unauthorized", "authentication_failed", "authentication_error", "invalid_api_key",
		"overloaded_error", "api_error", "server_error":
		return true
	}

	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}

	// Auth / API key / token failures.
	if strings.Contains(low, "failed to authenticate") ||
		strings.Contains(low, "invalid api key") ||
		strings.Contains(low, "invalid_api_key") ||
		strings.Contains(low, "invalid x-api-key") ||
		strings.Contains(low, "missing api key") ||
		strings.Contains(low, "authentication_error") ||
		strings.Contains(low, "authentication failed") ||
		strings.Contains(low, "invalid or unknown token") ||
		strings.Contains(low, "invalid token") ||
		strings.Contains(low, "expired token") ||
		strings.Contains(low, "token expired") ||
		strings.Contains(low, "oauth token") ||
		strings.Contains(low, "please run /login") ||
		strings.Contains(low, "401 unauthorized") ||
		strings.Contains(low, "403 forbidden") ||
		strings.Contains(low, "api error: 401") ||
		strings.Contains(low, "api error: 403") ||
		strings.Contains(low, "status 401") ||
		strings.Contains(low, "status 403") ||
		strings.Contains(low, "status code 401") ||
		strings.Contains(low, "status code 403") ||
		strings.Contains(low, "http 401") ||
		strings.Contains(low, "http 403") ||
		strings.Contains(low, "permission_error") ||
		strings.Contains(low, "unauthorized") {
		return true
	}

	// API / HTTP / upstream / rate-limit / provider billing failures.
	if strings.Contains(low, "api error:") ||
		strings.Contains(low, "api_error") ||
		strings.Contains(low, "overloaded_error") ||
		strings.Contains(low, "overloaded") ||
		strings.Contains(low, "rate_limit") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "api error: 429") ||
		strings.Contains(low, "status 429") ||
		strings.Contains(low, "status code 429") ||
		strings.Contains(low, "http 429") ||
		strings.Contains(low, "bad gateway") ||
		strings.Contains(low, "service unavailable") ||
		strings.Contains(low, "gateway timeout") ||
		strings.Contains(low, "internal server error") ||
		strings.Contains(low, "upstream_unavailable") ||
		strings.Contains(low, "upstream_error") ||
		strings.Contains(low, "route_unavailable") ||
		strings.Contains(low, "auth_unavailable") ||
		strings.Contains(low, "/gateway/official") ||
		strings.Contains(low, "/gateway/r/") ||
		strings.Contains(low, "api error: 500") ||
		strings.Contains(low, "api error: 502") ||
		strings.Contains(low, "api error: 503") ||
		strings.Contains(low, "api error: 504") ||
		strings.Contains(low, "api error: 529") ||
		strings.Contains(low, "status 500") ||
		strings.Contains(low, "status 502") ||
		strings.Contains(low, "status 503") ||
		strings.Contains(low, "status 504") ||
		strings.Contains(low, "status 529") ||
		strings.Contains(low, "status code 500") ||
		strings.Contains(low, "status code 502") ||
		strings.Contains(low, "status code 503") ||
		strings.Contains(low, "status code 504") ||
		strings.Contains(low, "status code 529") ||
		strings.Contains(low, "credit balance is too low") ||
		strings.Contains(low, "exceeded your current quota") ||
		strings.Contains(low, "insufficient_quota") ||
		strings.Contains(low, "billing_error") {
		return true
	}

	// Network / transport errors talking to an LLM gateway.
	if strings.Contains(low, "connection error") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "econnrefused") ||
		strings.Contains(low, "econnreset") ||
		strings.Contains(low, "etimedout") ||
		strings.Contains(low, "enotfound") ||
		strings.Contains(low, "ehostunreach") ||
		strings.Contains(low, "enetunreach") ||
		strings.Contains(low, "could not connect") ||
		strings.Contains(low, "unable to connect") ||
		strings.Contains(low, "failed to connect") ||
		strings.Contains(low, "fetch failed") ||
		strings.Contains(low, "network error") ||
		strings.Contains(low, "socket hang up") ||
		strings.Contains(low, "tls handshake") ||
		strings.Contains(low, "dial tcp") ||
		strings.Contains(low, "no such host") ||
		strings.Contains(low, "request timed out") ||
		strings.Contains(low, "i/o timeout") {
		return true
	}

	return isInternalPlatformRelayError(low)
}

func formatUserGatewayPrefix(routeKind protocol.ModelRouteKind, meta harness.RouteMeta, harnessID protocol.HarnessID) string {
	switch routeKind {
	case protocol.RouteKindMagpie:
		return "Your gateway (Magpie)"

	case protocol.RouteKindSubscription:
		switch harnessID {
		case protocol.HarnessClaudeCode:
			return "Your Claude subscription"
		case protocol.HarnessCodex:
			return "Your Codex subscription"
		case protocol.HarnessOpenCode:
			return "Your OpenCode subscription"
		default:
			return "Your subscription"
		}

	case protocol.RouteKindBYOK:
		if name := cleanGatewayDisplayName(meta.RouteLabel, meta.Provider); name != "" {
			return fmt.Sprintf("Your gateway (%s)", name)
		}
		return "Your custom gateway"

	case protocol.RouteKindBuiltin:
		if name := cleanGatewayDisplayName(meta.RouteLabel, meta.Provider); name != "" {
			return fmt.Sprintf("Your gateway (%s)", name)
		}
		if harnessID == protocol.HarnessOpenCode {
			return "Your gateway (OpenCode)"
		}
		return "Your custom gateway"

	default:
		if strings.TrimSpace(meta.BaseURL) != "" {
			if name := cleanGatewayDisplayName(meta.RouteLabel, meta.Provider); name != "" {
				return fmt.Sprintf("Your gateway (%s)", name)
			}
			return "Your custom gateway"
		}
		switch harnessID {
		case protocol.HarnessClaudeCode:
			return "Your Claude subscription"
		case protocol.HarnessCodex:
			return "Your Codex subscription"
		default:
			return "Your gateway"
		}
	}
}

func cleanGatewayDisplayName(routeLabel, provider string) string {
	if label := strings.TrimSpace(routeLabel); label != "" {
		low := strings.ToLower(label)
		if low != "custom" && low != "byok" && low != "default" && low != "official" {
			return label
		}
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "custom", "byok", "openai-compatible", "openai_compatible", "default", "official":
		return ""
	case "anthropic", "claude":
		return "Anthropic"
	case "openai":
		return "OpenAI"
	case "openrouter":
		return "OpenRouter"
	case "magpie":
		return "Magpie"
	case "google", "gemini":
		return "Google"
	case "deepseek":
		return "DeepSeek"
	case "xai":
		return "xAI"
	case "bedrock":
		return "AWS Bedrock"
	case "vertex":
		return "Vertex AI"
	default:
		p := strings.TrimSpace(provider)
		return strings.ToUpper(p[:1]) + p[1:]
	}
}

func attachUserGatewayPrefix(prefix, rawMsg string) string {
	prefix = strings.TrimSpace(prefix)
	rawMsg = strings.TrimSpace(rawMsg)
	if prefix == "" {
		return rawMsg
	}
	if rawMsg == "" {
		return prefix
	}
	if strings.HasPrefix(strings.ToLower(rawMsg), strings.ToLower(prefix)+":") {
		return rawMsg
	}
	return prefix + ": " + rawMsg
}

// isMissingProviderSessionError reports whether a harness failed because the resumed
// provider session file no longer exists on the runtime (e.g. after a cloud container
// recreate/snapshot restore, cwd change, or local CLI cleanup).
func isMissingProviderSessionError(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	return strings.Contains(low, "no conversation found with session id") ||
		strings.Contains(low, "conversation not found") ||
		strings.Contains(low, "session not found") ||
		strings.Contains(low, "could not find session") ||
		(strings.Contains(low, "session") && strings.Contains(low, "does not exist"))
}
