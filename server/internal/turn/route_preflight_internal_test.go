package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestClassifyRouteFailure(t *testing.T) {
	cases := []struct {
		name     string
		h        protocol.HarnessID
		kind     protocol.ModelRouteKind
		meta     harness.RouteMeta
		code     string
		msg      string
		wantCode string // "" = not a route failure
		wantIn   string
		rc       routeFailureContext
	}{
		{"claude not logged in (CLI login)", protocol.HarnessClaudeCode, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:claude"},
			"claude_error", "Invalid API key · Please run /login", ErrorCodeSubscriptionNotConnected, "Claude is signed out on owner-mac. Run `claude auth login`", routeFailureContext{TargetName: "owner-mac"}},
		{"codex not logged in (CLI login)", protocol.HarnessCodex, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:codex"},
			"codex_error", "Not logged in. Run `codex login` first.", ErrorCodeSubscriptionNotConnected, "Codex is signed out on this computer.", routeFailureContext{TargetName: "Local Machine"}},
		{"codex 401 on a signed-out CLI", protocol.HarnessCodex, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:codex"},
			"codex_error", "unexpected status 401 Unauthorized: Missing bearer or basic authentication in header, url: https://api.openai.com/v1/responses, cf-ray: a69e5ff4a8eb8ace-NRT, request id: req_d953",
			ErrorCodeSubscriptionNotConnected, "Codex is signed out on owner-mac. Run `codex login` on that computer, or sign in to Codex in Settings > Models.", routeFailureContext{TargetName: "owner-mac"}},
		{"claude not logged in (web sign-in)", protocol.HarnessClaudeCode, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:claude"},
			"claude_error", "Invalid API key · Please run /login", ErrorCodeSubscriptionNotConnected, "Claude subscription not connected", routeFailureContext{WebSignIn: true}},
		{"web sign-in token expired", protocol.HarnessClaudeCode, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:claude"},
			"gateway_auth_error", "API Error: 401 OAuth token has expired", ErrorCodeUpstreamAuth, "Reconnect it in Settings > Models", routeFailureContext{WebSignIn: true}},
		{"official not configured", protocol.HarnessClaudeCode, protocol.RouteKindOfficial, harness.RouteMeta{RouteID: "official"},
			"llm_error", "API Error: 503 upstream_unavailable: the official gateway has no upstream configured", ErrorCodeOfficialUnavailable, "Official models are temporarily unavailable. Pick another model.", routeFailureContext{}},
		{"official maker missing", protocol.HarnessOpenCode, protocol.RouteKindOfficial, harness.RouteMeta{RouteID: "official"},
			"", "the official gateway has no upstream for qwen models", ErrorCodeOfficialUnavailable, "Pick another model", routeFailureContext{}},
		{"official unreachable", protocol.HarnessClaudeCode, protocol.RouteKindOfficial, harness.RouteMeta{RouteID: "official"},
			"", "API Error: 502 the official gateway upstream is unreachable", ErrorCodeOfficialUnavailable, "Official models are temporarily unavailable. Pick another model.", routeFailureContext{}},
		{"byok key rejected", protocol.HarnessClaudeCode, protocol.RouteKindBYOK, harness.RouteMeta{RouteID: "p1", RouteLabel: "OpenRouter", Provider: "openrouter"},
			"provider_error", "API Error: 401 invalid x-api-key", ErrorCodeUpstreamAuth, "OpenRouter rejected the API key. Update the key in Settings > Models.\n\nDetails: API Error: 401 invalid x-api-key", routeFailureContext{}},
		{"byok key missing", protocol.HarnessClaudeCode, protocol.RouteKindBYOK, harness.RouteMeta{RouteID: "p1", RouteLabel: "DeepSeek"},
			"", "missing api key for provider", ErrorCodeMissingAPIKey, "No API key for DeepSeek", routeFailureContext{}},
		{"preclassified code passes", protocol.HarnessCodex, protocol.RouteKindSubscription, harness.RouteMeta{},
			ErrorCodeSubscriptionNotConnected, "Codex subscription not connected.", ErrorCodeSubscriptionNotConnected, "Codex", routeFailureContext{}},
		{"official 5xx is not a route failure", protocol.HarnessClaudeCode, protocol.RouteKindOfficial, harness.RouteMeta{RouteID: "official"},
			"llm_error", "API Error: 500 internal server error", "", "", routeFailureContext{}},
		{"rate limit is not a route failure", protocol.HarnessClaudeCode, protocol.RouteKindSubscription, harness.RouteMeta{RouteID: "subscription:claude"},
			"rate_limited", "API Error: 429 rate limit", "", "", routeFailureContext{}},
		{"magpie auth stays a gateway error", protocol.HarnessClaudeCode, protocol.RouteKindMagpie, harness.RouteMeta{RouteID: "magpie"},
			"gateway_auth_error", "API Error: 401 invalid api key", "", "", routeFailureContext{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyRouteFailure(tc.h, tc.kind, tc.meta, tc.code, tc.msg, tc.rc)
			if got != nil && tc.kind == protocol.RouteKindSubscription &&
				(strings.Contains(got.Message, "api.openai.com") || strings.Contains(got.Message, "request id") || strings.Contains(got.Message, "Details:")) {
				t.Fatalf("subscription copy leaks the raw provider error: %q", got.Message)
			}
			if got != nil && got.Code == ErrorCodeOfficialUnavailable &&
				(strings.Contains(got.Message, "Settings") || strings.Contains(strings.ToLower(got.Message), "your own")) {
				t.Fatalf("Official copy points at the user's own key or subscription: %q", got.Message)
			}
			if tc.wantCode == "" {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
				return
			}
			if got == nil || got.Code != tc.wantCode || !strings.Contains(got.Message, tc.wantIn) {
				t.Fatalf("got %+v, want code %q containing %q", got, tc.wantCode, tc.wantIn)
			}
		})
	}
}

func TestClassifyTurnFailureRouteErrorsAreSanitizedAndActionable(t *testing.T) {
	res := classifyTurnFailure(turnFailureInput{
		Harness:   protocol.HarnessClaudeCode,
		RouteKind: protocol.RouteKindSubscription,
		RouteMeta: harness.RouteMeta{RouteID: "subscription:claude"},
		Code:      "claude_error",
		Message:   "Error: Invalid API key · Please run /login\n    at Object.<anonymous> (cli.js:12:3)",
	})
	if res.Code != ErrorCodeSubscriptionNotConnected || !res.Sanitized || strings.Contains(res.Message, "cli.js") {
		t.Fatalf("got %+v", res)
	}
	// Official upstream 503 with no upstream configured: classified, not masked behind the generic gateway notice.
	res = classifyTurnFailure(turnFailureInput{
		Harness: protocol.HarnessClaudeCode, RouteKind: protocol.RouteKindOfficial,
		RouteMeta: harness.RouteMeta{RouteID: "official"}, Code: "llm_error",
		Message: "API Error: 503 the official gateway has no upstream configured",
	})
	if res.Code != ErrorCodeOfficialUnavailable {
		t.Fatalf("official: got %+v", res)
	}
	// Billing still wins over route classification.
	res = classifyTurnFailure(turnFailureInput{
		RouteKind: protocol.RouteKindOfficial, Code: "out_of_credits", Message: "Out of credits",
	})
	if res.Code != "out_of_credits" {
		t.Fatalf("billing: got %+v", res)
	}
}

func TestSubscriptionLabel(t *testing.T) {
	for _, tc := range []struct {
		h     protocol.HarnessID
		route string
		want  string
	}{
		{protocol.HarnessClaudeCode, "subscription:claude", "Claude"},
		{protocol.HarnessCodex, "subscription:codex", "Codex"},
		{protocol.HarnessCodex, "", "Codex"},
		{protocol.HarnessOpenCode, "", "subscription"},
	} {
		if got := SubscriptionLabel(tc.h, tc.route); got != tc.want {
			t.Fatalf("SubscriptionLabel(%s,%q) = %q, want %q", tc.h, tc.route, got, tc.want)
		}
	}
}

// Official is ton618's gateway: when it can't serve, the copy never sends users to connect
// their own subscription or key.
func TestOfficialUnavailableCopyNeverPointsAtOwnCredentials(t *testing.T) {
	for _, reason := range []string{"", "Official gateway not configured", "Official gateway unreachable", "No Official supply for this model"} {
		e := OfficialUnavailable(reason)
		if e.Code != ErrorCodeOfficialUnavailable || e.Message != "Official models are temporarily unavailable. Pick another model." {
			t.Fatalf("OfficialUnavailable(%q) = %+v", reason, e)
		}
	}
	got := classifyRouteFailure(protocol.HarnessClaudeCode, protocol.RouteKindOfficial, harness.RouteMeta{RouteID: "official"},
		"official_unavailable", "The Official gateway isn't set up on this server yet. Pick another model or add your own key in Settings > Models.", routeFailureContext{})
	if got == nil || strings.Contains(got.Message, "own key") || strings.Contains(got.Message, "Settings") {
		t.Fatalf("a persisted old message passed through: %+v", got)
	}
}

func TestSubscriptionCredentialUserOnlyForTheOwner(t *testing.T) {
	cases := []struct{ owner, sender, want string }{
		{"u-owner", "u-owner", "u-owner"},
		{"u-owner", "", "u-owner"}, // automated turn (crew update, wake)
		{"u-owner", "u-other", ""}, // another member sent it
		{"u-owner", " u-owner ", "u-owner"},
	}
	for _, c := range cases {
		if got := SubscriptionCredentialUser(c.owner, c.sender); got != c.want {
			t.Fatalf("SubscriptionCredentialUser(%q, %q) = %q, want %q", c.owner, c.sender, got, c.want)
		}
	}
}
