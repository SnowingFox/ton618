package target_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Outputs captured from the real CLIs (codex-cli 0.175, Claude Code 2.x) in each login state.
func TestParseCodexLoginStatus(t *testing.T) {
	cases := []struct {
		name           string
		stdout, stderr string
		want           protocol.QuotaAuthState
		tier           string
	}{
		{"signed out (stderr, exit 1)", "", "Not logged in\n", protocol.AuthStateSignedOut, ""},
		{"signed out (stdout)", "Not logged in\n", "", protocol.AuthStateSignedOut, ""},
		{"signed out uppercase", "NOT LOGGED IN", "", protocol.AuthStateSignedOut, ""},
		{"logged out", "Logged out\n", "", protocol.AuthStateSignedOut, ""},
		{"run codex login hint", "", "You are not signed in. Run `codex login`.", protocol.AuthStateSignedOut, ""},
		{"chatgpt", "Logged in using ChatGPT\n", "", protocol.AuthStateSubscription, "ChatGPT"},
		{"api key (current)", "API key configured - sk-proj-***e1234\nAuthentication is checked when you send a request.\n", "", protocol.AuthStateAPIKey, "API Key"},
		{"api key (older)", "Logged in using an API key - sk-proj-***ABCDE\n", "", protocol.AuthStateAPIKey, "API Key"},
		{"api key (short)", "Logged in using API key", "", protocol.AuthStateAPIKey, "API Key"},
		{"corrupt auth file", "", "Error checking login status: failed to deserialize CLI auth from file: key must be a string at line 1 column 2\n", protocol.AuthStateUnknown, ""},
		{"empty", "", "", protocol.AuthStateUnknown, ""},
		{"unrelated", "codex-cli 0.175.0", "", protocol.AuthStateUnknown, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, tier := target.ParseCodexLoginStatus(tc.stdout, tc.stderr)
			if got != tc.want || tier != tc.tier {
				t.Fatalf("ParseCodexLoginStatus(%q, %q) = (%s, %q), want (%s, %q)", tc.stdout, tc.stderr, got, tier, tc.want, tc.tier)
			}
		})
	}
}

func TestParseClaudeAuthStatus(t *testing.T) {
	cases := []struct {
		name           string
		stdout, stderr string
		want           protocol.QuotaAuthState
		tier           string
	}{
		{"json signed out", `{"loggedIn":false,"authMethod":"none","apiProvider":"firstParty","analyticsDisabled":false}`, "", protocol.AuthStateSignedOut, ""},
		{"json method none", `{"loggedIn":true,"authMethod":"none"}`, "", protocol.AuthStateSignedOut, ""},
		{"json oauth", `{"loggedIn":true,"authMethod":"oauth_token","apiProvider":"firstParty","loginExpiresAt":null}`, "", protocol.AuthStateSubscription, "Pro / Max"},
		{"json oauth with plan", `{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"max"}`, "", protocol.AuthStateSubscription, "max"},
		{"json api key", `{"loggedIn":true,"authMethod":"api_key","apiKeySource":"ANTHROPIC_API_KEY"}`, "", protocol.AuthStateAPIKey, "API Key"},
		{"text signed out", "Not logged in. Run claude auth login to authenticate.\n", "", protocol.AuthStateSignedOut, ""},
		{"text signed out on stderr", "", "Not logged in. Run claude auth login to authenticate.", protocol.AuthStateSignedOut, ""},
		{"text please run /login", "Invalid API key · Please run /login", "", protocol.AuthStateSignedOut, ""},
		{"text logged in", "Logged in as someone@example.com\n", "", protocol.AuthStateSubscription, ""},
		{"json without loggedIn", `{"authMethod":"oauth_token"}`, "", protocol.AuthStateUnknown, ""},
		{"unknown flag", "", "error: unknown option '--json'", protocol.AuthStateUnknown, ""},
		{"empty", "", "", protocol.AuthStateUnknown, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, tier := target.ParseClaudeAuthStatus(tc.stdout, tc.stderr)
			if got != tc.want || tier != tc.tier {
				t.Fatalf("ParseClaudeAuthStatus(%q, %q) = (%s, %q), want (%s, %q)", tc.stdout, tc.stderr, got, tier, tc.want, tc.tier)
			}
		})
	}
}
