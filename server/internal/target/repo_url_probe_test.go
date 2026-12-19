package target

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestGitURLProjectSources (TON-161 "Git URL"): non-GitHub https and ssh remotes are accepted,
// named after the repository, and cloned under the device workbench.
func TestGitURLProjectSources(t *testing.T) {
	for url, want := range map[string]string{
		"https://gitlab.com/acme/tools.git":           "~/.galaxia/workbench/acme/tools",
		"ssh://git@git.example.com:2222/acme/svc.git": "~/.galaxia/workbench/acme/svc",
		"git@bitbucket.org:team/app.git":              "~/.galaxia/workbench/team/app",
	} {
		if err := ValidateRepoURL(url); err != nil {
			t.Fatalf("ValidateRepoURL(%q): %v", url, err)
		}
		name := RepoNameFromURL(url)
		if got := protocol.WorkbenchPathForRepo(url, name); got != want {
			t.Fatalf("WorkbenchPathForRepo(%q) = %q, want %q", url, got, want)
		}
	}
}
