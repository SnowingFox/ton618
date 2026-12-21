package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestRedactEventGitHubTokens(t *testing.T) {
	inst := "ghs_" + strings.Repeat("A1b2", 9)
	user := "ghu_" + strings.Repeat("z9", 18)
	pat := "github_pat_" + strings.Repeat("Ab_1", 20)
	ev := protocol.StreamEvent{
		Type:        "tool_call_output",
		OutputDelta: "username=x-access-token\npassword=" + inst + "\n",
		Delta:       "the token is " + user,
		Error:       "remote: https://x-access-token:" + inst + "@github.com/acme/api.git",
		Output:      map[string]any{"stdout": "password=" + inst, "lines": []any{pat, 3}},
		Input:       map[string]any{"command": "git push https://x:" + inst + "@github.com/acme/api"},
	}
	redactEventGitHubTokens(&ev)
	got := ev.OutputDelta + ev.Delta + ev.Error + ev.Output.(map[string]any)["stdout"].(string) +
		ev.Output.(map[string]any)["lines"].([]any)[0].(string) + ev.Input["command"].(string)
	for _, secret := range []string{inst, user, pat} {
		if strings.Contains(got, secret) {
			t.Fatalf("token survived redaction: %s", got)
		}
	}
	if strings.Count(got, gitHubTokenRedacted) != 6 || !strings.Contains(ev.OutputDelta, "username=x-access-token") {
		t.Fatalf("redaction = %q", got)
	}
	// Ordinary text and short look-alikes are left alone (test fixtures, prose about tokens).
	for _, s := range []string{"ghs_inst_42", "use ghs_ tokens", "github_pat_short", "plain text"} {
		if redactGitHubTokens(s) != s {
			t.Fatalf("%q must be unchanged", s)
		}
	}
}
