package protocol

import "testing"

func TestWorkbenchCheckoutPath(t *testing.T) {
	for _, tc := range []struct {
		name, repo, want string
	}{
		{"web", "https://github.com/acme/web.git", "~/.galaxia/workbench/acme/web"},
		{"web", "git@github.com:acme/web.git", "~/.galaxia/workbench/acme/web"},
		{"web", "ssh://git@github.com/acme/web", "~/.galaxia/workbench/acme/web"},
		{"web", "https://x-access-token:t@github.com/Acme/Web/", "~/.galaxia/workbench/Acme/Web"},
		{"api", "https://gitlab.com/group/sub/api.git", "~/.galaxia/workbench/sub/api"},
		// No owner (local path / file URL): the sanitized project name.
		{"My App", "/srv/git/app.git", "~/.galaxia/workbench/my-app"},
		{"My App", "file:///srv/git/app.git", "~/.galaxia/workbench/my-app"},
		// Unsafe segments never escape the workbench.
		{"safe", "https://github.com/../etc.git", "~/.galaxia/workbench/safe"},
		{"x", "https://github.com/a b/c d.git", "~/.galaxia/workbench/a-b/c-d"},
	} {
		got := WorkbenchCheckoutPath(Project{ID: "p1", Name: tc.name, RepoURL: tc.repo})
		if got != tc.want {
			t.Errorf("WorkbenchCheckoutPath(%q, %q) = %q, want %q", tc.name, tc.repo, got, tc.want)
		}
	}
	if got := RepoDisplayName(Project{Name: "web", RepoURL: "git@github.com:acme/web.git"}); got != "acme/web" {
		t.Errorf("RepoDisplayName = %q", got)
	}
	if got := RepoDisplayName(Project{Name: "Local thing", RepoURL: "/srv/x.git"}); got != "Local thing" {
		t.Errorf("RepoDisplayName fallback = %q", got)
	}
}
