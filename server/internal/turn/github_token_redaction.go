package turn

import (
	"regexp"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GitHub token redaction (TON-348). Agent pushes get short-lived GitHub tokens through
// `ton git-credential`, which hands them to git on stdout only. Git never prints them, but an
// agent that runs `git credential fill` or the helper itself would see one in its tool output.
// Every event is scrubbed before it is persisted or broadcast, so a token never reaches the
// transcript, the event log or another client.
var gitHubTokenRe = regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{60,255}`)

// gitHubTokenRedacted replaces a GitHub token in transcripts.
const gitHubTokenRedacted = "[redacted GitHub token]"

// mayHoldGitHubToken is the cheap precheck (most deltas hold no token prefix at all).
func mayHoldGitHubToken(s string) bool {
	return strings.Contains(s, "github_pat_") || (strings.Contains(s, "gh") && (strings.Contains(s, "ghs_") ||
		strings.Contains(s, "ghu_") || strings.Contains(s, "gho_") || strings.Contains(s, "ghp_") || strings.Contains(s, "ghr_")))
}

func redactGitHubTokens(s string) string {
	if !mayHoldGitHubToken(s) {
		return s
	}
	return gitHubTokenRe.ReplaceAllString(s, gitHubTokenRedacted)
}

// redactGitHubTokensAny scrubs strings inside tool inputs/outputs (strings, maps, slices).
func redactGitHubTokensAny(v any) any {
	switch t := v.(type) {
	case string:
		return redactGitHubTokens(t)
	case map[string]any:
		for k, x := range t {
			t[k] = redactGitHubTokensAny(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = redactGitHubTokensAny(x)
		}
		return t
	}
	return v
}

// redactEventGitHubTokens scrubs the text-bearing fields of a stream event in place.
func redactEventGitHubTokens(ev *protocol.StreamEvent) {
	ev.Delta = redactGitHubTokens(ev.Delta)
	ev.InputDelta = redactGitHubTokens(ev.InputDelta)
	ev.OutputDelta = redactGitHubTokens(ev.OutputDelta)
	ev.Error = redactGitHubTokens(ev.Error)
	ev.Text = redactGitHubTokens(ev.Text)
	if ev.Output != nil {
		ev.Output = redactGitHubTokensAny(ev.Output)
	}
	if ev.Input != nil {
		for k, x := range ev.Input {
			ev.Input[k] = redactGitHubTokensAny(x)
		}
	}
}
