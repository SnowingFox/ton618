package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnerror"
)

func TestFailureKind(t *testing.T) {
	magpie := harness.RouteMeta{RouteID: "magpie"}
	denied := harness.APIFailure{Status: 403, Types: []string{"permission_error", "request_forbidden", "authentication_failed"}}
	const deniedText = `API Error: 403 model not allowed: model "demo-1" is not available for user "demo"`
	for _, tc := range []struct {
		name  string
		in    turnFailureInput
		code  string
		kind  turnerror.Kind
		inMsg string
	}{
		{"own gateway keeps its code and its words", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindMagpie, RouteMeta: magpie, Code: "rate_limited",
			Message: "API Error: Request rejected (429) · quota usage limit has been reached", Failure: harness.APIFailure{Status: 429}}, ErrorCodeUserGateway, turnerror.UsageLimit, "Your gateway (Magpie): API Error: Request rejected (429)"},
		{"a subscription that lacks the model is not signed out", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{RouteID: "subscription:claude"},
			Code: "gateway_auth_error", Message: deniedText, Failure: denied}, ErrorCodeUserGateway, turnerror.ModelAccess, "Your Claude subscription: "},
		{"a key that lacks the model needs no new key", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindBYOK, RouteMeta: harness.RouteMeta{RouteID: "p1", RouteLabel: "OpenRouter"},
			Code: "gateway_auth_error", Message: deniedText, Failure: denied}, ErrorCodeUserGateway, turnerror.ModelAccess, "Your gateway (OpenRouter): "},
		{"a subscription out of counted tokens is not signed out", turnFailureInput{Harness: protocol.HarnessCodex, RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{RouteID: "subscription:codex"},
			Code: "codex_turn_failed", Message: "unexpected status 403 Forbidden: token quota is not enough", Failure: harness.APIFailure{Status: 403, Types: []string{"httpConnectionFailed"}}}, ErrorCodeUserGateway, turnerror.AccessDenied, "token quota is not enough"},
		{"a rejected key", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindBYOK, RouteMeta: harness.RouteMeta{RouteID: "p1", RouteLabel: "OpenRouter"},
			Code: "gateway_auth_error", Message: "Invalid API key · Fix external API key", Failure: harness.APIFailure{Status: 401}}, ErrorCodeUpstreamAuth, turnerror.Auth, "OpenRouter rejected the API key"},
		{"a Codex plan that is used up, without a word the text rules know", turnFailureInput{Harness: protocol.HarnessCodex, RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{RouteID: "subscription:codex"},
			Code: "codex_turn_failed", Message: "You’ve hit your usage limit.", Failure: harness.APIFailure{Types: []string{"usageLimitExceeded"}, ResetsAt: "2999-01-01T00:00:00Z"}}, ErrorCodeUserGateway, turnerror.UsageLimit, "Your Codex subscription: "},
		{"unknown stays unknown", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindMagpie, RouteMeta: magpie, Code: "llm_error",
			Message: "API Error: 400 The selected model cannot continue this conversation."}, ErrorCodeUserGateway, turnerror.Unknown, "cannot continue"},
		{"a turn that failed for no model call", turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindMagpie, RouteMeta: magpie, Code: "error_during_execution",
			Message: "something broke"}, "error_during_execution", turnerror.Unknown, "something broke"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyTurnFailure(tc.in)
			if got.Code != tc.code || got.Kind != tc.kind || !strings.Contains(got.Message, tc.inMsg) {
				t.Fatalf("got %+v, want code %q, kind %q, message with %q", got, tc.code, tc.kind, tc.inMsg)
			}
			if want := tc.in.Failure.ResetsAt; got.ResetsAt != want {
				t.Fatalf("ResetsAt = %q, want %q", got.ResetsAt, want)
			}
		})
	}
}

// The kind and the reset time of a managed gateway would tell about its supply, so they stay out too.
func TestManagedGatewayKindTellsNothing(t *testing.T) {
	got := classifyTurnFailure(turnFailureInput{Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindOfficial, RouteMeta: harness.RouteMeta{RouteID: "official"}, Code: "rate_limited",
		Message: "API Error: 429 internal-supplier quota usage limit has been reached; available again at 12:20 UTC",
		Failure: harness.APIFailure{Status: 429, Types: []string{"rate_limit_error"}, ResetsAt: "2999-01-01T00:00:00Z"}})
	want := turnFailureResult{Code: ErrorCodeGatewayConnection, Message: ManagedGatewayErrorMessage, Sanitized: true, Kind: turnerror.ProviderUnavailable}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
