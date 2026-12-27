package turn

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A push the Git host refuses gets the same answer the next time, so the sandbox keeps the work and
// the text says what to do. A failure that can pass by itself is not that.
func TestPushRefusalSaysWhatToDo(t *testing.T) {
	for name, c := range map[string]struct {
		stderr, says string
		refused      bool
		noAccess     bool // a person has to give the account the access: the sandbox gets its date
	}{
		"workflow file": {" ! [remote rejected] HEAD -> feat/x (refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission)", ".github/workflows/ci.yml", true, false},
		"disconnected":  {"ton618: no credential for github.com/acme/api: Ada has to connect GitHub to use acme/api: Settings → Account → Integrations → GitHub\nfatal: could not read Username for 'https://github.com'", "Ada has to connect GitHub", true, false}, // the text alone doesn't tell (pushProblem)
		"may only read": {"remote: Permission to acme/api.git denied to bob.\nfatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 403", "can't push to this repository", true, true},
		"signed out":    {"remote: Invalid username or token.\nfatal: Authentication failed for 'https://github.com/acme/api.git/'", "reconnect their account", true, true},
		"gone":          {"remote: Repository not found.\nfatal: repository 'https://github.com/acme/api.git/' not found", "doesn't exist any more", true, true},
		"gone, GitLab":  {"fatal: unable to access 'https://gitlab.com/acme/api.git/': The requested URL returned error: 404", "doesn't exist any more", true, true},
		"limited, 403":  {"remote: You have exceeded a secondary rate limit.\nfatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 403", "rate limit", false, false},
		"limited, 429":  {"fatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 429", "429", false, false},
		"server error":  {"fatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 503", "503", false, false},
		"network":       {"fatal: unable to access 'https://github.com/acme/api.git/': Could not resolve host: github.com", "Could not resolve host", false, false},
	} {
		got := pushRefusal(cloudsync.PushResult{}, fmt.Errorf("exit 128: %s", c.stderr))
		if got == nil || errors.Is(got, sandbox.ErrNotPushed) != c.refused || errors.Is(got, sandbox.ErrNoAccess) != c.noAccess || !strings.Contains(got.Error(), c.says) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if err := pushRefusal(cloudsync.PushResult{}, nil); err != nil {
		t.Errorf("a push that worked: %v", err)
	}
}

// Only a server that works with GitHub sends people to its app (TON-572).
func TestTheGitHubAppIsNamedOnlyWhereGitHubIsTheProvider(t *testing.T) {
	refused := errors.New("exit 128: remote: Permission to team/app.git denied to bob.\nfatal: unable to access 'https://code.example.com/team/app.git/': The requested URL returned error: 403")
	for provider, named := range map[string]bool{"": true, "github": true, "example": false, "none": false} {
		t.Setenv("TON618_CODE_PROVIDER", provider)
		got := pushRefusal(cloudsync.PushResult{}, refused)
		if !errors.Is(got, sandbox.ErrNoAccess) || !strings.Contains(got.Error(), "It needs write access there") || strings.Contains(got.Error(), "GitHub") != named || !strings.HasSuffix(got.Error(), onlyHere) {
			t.Errorf("%q: %v", provider, got)
		}
	}
}
