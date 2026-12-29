package turnerror

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The messages have the shape that Claude Code, Codex, OpenCode and gateways really send, with made-up names.
func TestOf(t *testing.T) {
	cases := []struct {
		name string
		in   Evidence
		want Kind
	}{
		// Fields decide.
		{"claude quota", Evidence{429, []string{"rate_limit_error", "", "rate_limit"}, "API Error: Request rejected (429) · upstream account quota usage limit has been reached; an account becomes available again at 12:20 UTC (in 25m)"}, UsageLimit},
		{"claude burst", Evidence{429, []string{"rate_limit_error"}, "API Error: Request rejected (429) · slow down"}, RateLimit},
		{"claude overloaded", Evidence{529, []string{"overloaded_error", "", "server_error"}, "API Error: 529 Overloaded. This is a server-side issue, usually temporary"}, ProviderUnavailable},
		{"claude no connection", Evidence{0, []string{"", "connection_failed", "server_error"}, "API Error: Connection refused — a firewall or proxy may be blocking it (ECONNREFUSED)"}, ProviderUnavailable},
		{"claude model refused", Evidence{403, []string{"permission_error", "request_forbidden", "authentication_failed"}, `API Error: 403 model not allowed: model "demo-1" is not available for user "demo" in tenant "acme"`}, ModelAccess},
		{"claude 403 without a reason we know", Evidence{403, []string{"permission_error", "request_forbidden", "authentication_failed"}, "API Error: 403 demo-gateway: This agent is disabled in your settings."}, AccessDenied},
		{"claude 403 about a token", Evidence{403, []string{"permission_error"}, "API Error: 403 OAuth token does not meet scope requirement"}, Auth},
		{"claude 403 about an expired key", Evidence{403, []string{"permission_error"}, "API Error: 403 The API key has expired"}, Auth},
		{"a 403 about counted tokens", Evidence{403, []string{"httpConnectionFailed"}, "unexpected status 403 Forbidden: token quota is not enough"}, AccessDenied},
		{"a 403 about a parameter", Evidence{403, []string{"permission_error"}, "API Error: 403 max_tokens above the limit of this group"}, AccessDenied},
		{"claude model missing", Evidence{404, []string{"not_found_error", "", "model_not_found"}, "There's an issue with the selected model (demo-1). It may not exist or you may not have access to it."}, ModelUnavailable},
		{"a gateway says 400 for a model it lacks", Evidence{400, nil, "API Error: 400 demo: requested model is not available (HTTP 400, model_not_found, request id r1)"}, ModelUnavailable},
		{"claude key", Evidence{401, []string{"authentication_error", "", "authentication_failed"}, "Invalid API key · Fix external API key"}, Auth},
		{"claude credit under a 400", Evidence{400, []string{"invalid_request_error", "", "billing_error"}, "Credit balance is too low"}, ProviderCredits},
		{"claude too long", Evidence{400, []string{"invalid_request_error"}, "API Error: 400 prompt is too long: 210000 tokens > 200000 maximum"}, ContextTooLong},
		{"codex plan", Evidence{0, []string{"usageLimitExceeded"}, "You’ve hit your usage limit. Upgrade to Pro or try again at Dec 30th, 2026 12:00 AM."}, UsageLimit},
		{"codex 429", Evidence{429, []string{"responseTooManyFailedAttempts"}, "exceeded retry limit, last status: 429 Too Many Requests"}, RateLimit},
		{"codex 529", Evidence{529, []string{"httpConnectionFailed"}, "unexpected status 529 <unknown status code>: Overloaded"}, ProviderUnavailable},
		{"codex key", Evidence{401, []string{"httpConnectionFailed"}, "unexpected status 401 Unauthorized: invalid x-api-key"}, Auth},
		{"codex model refused", Evidence{403, []string{"httpConnectionFailed"}, `unexpected status 403 Forbidden: model not allowed: model "demo-1" is not available for user "demo"`}, ModelAccess},
		{"codex model missing", Evidence{404, []string{"httpConnectionFailed"}, "unexpected status 404 Not Found: model: demo-1"}, ModelUnavailable},
		{"codex 404 for another reason", Evidence{404, []string{"other"}, "unexpected status 404 Not Found: no such page"}, Unknown},
		{"opencode", Evidence{429, []string{"provider.rate-limit"}, "please wait"}, RateLimit},
		{"the status wins over words", Evidence{500, nil, "internal error while checking the rate limit"}, ProviderUnavailable},

		// Only text: stored turns, older agent programs.
		{"stored quota", Evidence{Text: "Your gateway (Magpie): API Error: Request rejected (429) · demo: usage limit reached: You've reached your monthly usage limit (HTTP 429)"}, UsageLimit},
		{"stored 503", Evidence{Text: "Your gateway (Magpie): API Error: 503 demo: no eligible upstream account is currently available (HTTP 503, no_account)"}, ProviderUnavailable},
		{"stored timeout", Evidence{Text: `Your custom gateway: API Error: 502 demo: Post "https://api.example.com": dial tcp 192.0.2.1:443: i/o timeout`}, ProviderUnavailable},
		{"stored cut stream", Evidence{Text: "API Error: Server error mid-response. The response above may be incomplete."}, ProviderUnavailable},
		{"stored 403", Evidence{Text: `Your gateway (Magpie): API Error: 403 model not allowed: model "demo-1" is not available for user "demo"`}, ModelAccess},
		{"stored refusal", Evidence{Text: "API Error: demo-1's safeguards flagged this message. This sometimes happens with safe, normal conversations."}, Declined},

		// Never a guess.
		{"a 400 without a reason", Evidence{400, []string{"invalid_request_error", "", "unknown"}, "API Error: 400 The selected model cannot continue this conversation."}, Unknown},
		{"a 431", Evidence{Text: "API Error: 431 431 Request Header Fields Too Large"}, Unknown},
		{"the computer slept", Evidence{0, []string{"server_error"}, "API Error: Your computer went to sleep mid-response. The response above may be incomplete."}, Unknown},
		{"numbers that are no status", Evidence{Text: "Wrote 429 lines, then stopped at line 503"}, Unknown},
		{"nothing", Evidence{}, Unknown},
	}
	for _, tc := range cases {
		if got := Of(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestResetsAt(t *testing.T) {
	now := time.Date(2026, 12, 26, 11, 56, 0, 0, time.UTC)
	quota := "an account becomes available again at 15:20 UTC (in 3h24m)\ngateway: (reset after 59m43s)"
	for _, tc := range []struct {
		name           string
		kind           Kind
		reported, text string
		want           string
	}{
		{"the field first", UsageLimit, "2026-12-26T16:00:00Z", quota, "2026-12-26T16:00:00Z"},
		{"a field in the past is stale", UsageLimit, "2026-12-26T10:00:00Z", quota, "2026-12-26T15:20:00Z"},
		{"the later of two times: a gateway caps its own", UsageLimit, "", quota, "2026-12-26T15:20:00Z"},
		{"only a wait", RateLimit, "", "retry after 90s", "2026-12-26T11:57:30Z"},
		{"a local time without its zone is no answer", UsageLimit, "", "try again at Dec 30th, 2026 12:00 AM.", ""},
		{"CST is more than one zone", UsageLimit, "", "resets at 3pm CST", ""},
		{"Local is the server's own zone", UsageLimit, "", "resets at 3pm Local time", ""},
		{"a zone by its place", UsageLimit, "", "resets at 23:00 (Asia/Shanghai)", "2026-12-26T15:00:00Z"},
		{"a zone by its offset", UsageLimit, "", "resets at 23:00 UTC+8", "2026-12-26T15:00:00Z"},
		{"no time", UsageLimit, "", "You've hit your limit", ""},
		{"another kind has none", ProviderUnavailable, "2026-12-26T16:00:00Z", quota, ""},
	} {
		if got := ResetsAt(tc.kind, tc.reported, tc.text, now); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFillStored(t *testing.T) {
	at := "2026-12-26T11:56:00Z"
	for _, tc := range []struct{ code, message, kind, resets string }{
		{"user_gateway_error", "Your gateway (Magpie): API Error: Request rejected (429) · quota usage limit has been reached; available again at 12:20 UTC", "usage_limit", "2026-12-26T12:20:00Z"},
		{"user_gateway_error", "Your gateway (Magpie): something new", "unknown", ""},
		{"gateway_connection_error", "Couldn't connect to the AI gateway. Please try again.", "provider_unavailable", ""},
		{"context_length_exceeded", "prompt is too long", "context_too_long", ""},
		// Codes with their own words on the page, whatever their message mentions.
		{"device_offline", "demo-mac went offline: API Error: 429", "unknown", ""},
		{"out_of_credits", "Out of credits", "unknown", ""},
	} {
		b := protocol.ChatBlock{Kind: protocol.BlockKindError, Code: tc.code, Message: tc.message, CreatedAt: at}
		if FillStored(&b); b.ErrorKind != tc.kind || b.ResetsAt != tc.resets {
			t.Errorf("%s %q: got (%q, %q), want (%q, %q)", tc.code, tc.message, b.ErrorKind, b.ResetsAt, tc.kind, tc.resets)
		}
	}
	known := protocol.ChatBlock{Kind: protocol.BlockKindError, Code: "user_gateway_error", Message: "API Error: 429", ErrorKind: "auth"}
	if FillStored(&known); known.ErrorKind != "auth" {
		t.Errorf("a stored kind was changed to %q", known.ErrorKind)
	}
	// A turn that we stopped ourselves is stored without a kind, with the date of its limit.
	stopped := protocol.ChatBlock{Kind: protocol.BlockKindError, Code: "member_cap", Message: "A personal spending cap is reached", CreatedAt: at, ResetsAt: "2027-01-01T00:00:00Z"}
	if FillStored(&stopped); stopped.ResetsAt != "2027-01-01T00:00:00Z" || stopped.ErrorKind != "unknown" {
		t.Errorf("a stopped turn became (%q, %q)", stopped.ErrorKind, stopped.ResetsAt)
	}
	text := protocol.ChatBlock{Kind: protocol.BlockKindText, Content: "API Error: 429"}
	if FillStored(&text); text.ErrorKind != "" {
		t.Errorf("a text block got kind %q", text.ErrorKind)
	}
}
