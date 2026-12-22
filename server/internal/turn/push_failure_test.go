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
	}{
		"workflow file": {" ! [remote rejected] HEAD -> feat/x (refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission)", ".github/workflows/ci.yml", true},
		"disconnected":  {"ton618: no credential for github.com/acme/api: Ada has to connect GitHub to use acme/api: Settings → Account → Integrations → GitHub\nfatal: could not read Username for 'https://github.com'", "Ada has to connect GitHub", true},
		"may only read": {"remote: Permission to acme/api.git denied to bob.\nfatal: unable to access 'https://github.com/acme/api.git/': The requested URL returned error: 403", "can't push to this repository", true},
		"network":       {"fatal: unable to access 'https://github.com/acme/api.git/': Could not resolve host: github.com", "Could not resolve host", false},
	} {
		got := pushRefusal(cloudsync.PushResult{}, fmt.Errorf("exit 128: %s", c.stderr))
		if got == nil || errors.Is(got, sandbox.ErrNotPushed) != c.refused || !strings.Contains(got.Error(), c.says) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if err := pushRefusal(cloudsync.PushResult{}, nil); err != nil {
		t.Errorf("a push that worked: %v", err)
	}
}
