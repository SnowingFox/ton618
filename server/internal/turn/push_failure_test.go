package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestPushFailureExplainsWorkflowFiles(t *testing.T) {
	for _, stderr := range []string{
		"To https://github.com/acme/api.git\n ! [remote rejected] HEAD -> feat/x (refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission)\nerror: failed to push some refs",
		" ! [remote rejected] x -> x (refusing to allow an OAuth App to create or update workflow `.github/workflows/ci.yml` without `workflow` scope)",
	} {
		got := pushFailure(&target.ExecResult{ExitCode: 1, Stderr: stderr})
		if !strings.Contains(got, ".github/workflows/ci.yml") || !strings.Contains(got, "push that file yourself") || strings.Contains(got, "remote rejected") {
			t.Errorf("message = %q", got)
		}
	}
	if got := pushFailure(&target.ExecResult{ExitCode: 1, Stderr: "fatal: unable to access: Could not resolve host"}); !strings.Contains(got, "Could not resolve host") {
		t.Errorf("another failure lost its reason: %q", got)
	}
}
