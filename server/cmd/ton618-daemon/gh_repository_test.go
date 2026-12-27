package main

import (
	"os/exec"
	"testing"
)

// The gh shim asks for a token for the repository of the checkout, also where git goes through another server (TON-572).
func TestTheGhShimKnowsTheRepositoryBehindARule(t *testing.T) {
	for name, c := range map[string]struct{ origin, from, to, want string }{
		"no rule":                {"https://github.com/acme/api.git", "https://none.example.com/", "https://other.example.com/", "acme/api"},
		"through another server": {"https://github.com/acme/api.git", "https://github.com/", "https://ton618.example.com/git/", "acme/api"},
		"a short form":           {"gh:acme/api", "gh:", "https://github.com/", "acme/api"},
		"another host":           {"https://code.example.com/acme/api.git", "https://code.example.com/", "https://ton618.example.com/git/", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", c.origin}} {
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
			}
			for k, v := range map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "url." + c.to + ".insteadOf", "GIT_CONFIG_VALUE_0": c.from} {
				t.Setenv(k, v)
			}
			if got := repoFromGitRemote(dir); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
