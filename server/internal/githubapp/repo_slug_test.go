package githubapp

import "testing"

func TestRepoSlugFromURL(t *testing.T) {
	for raw, want := range map[string]string{
		"acme/web": "acme/web", "acme/web.git": "acme/web", "https://github.com/acme/web.git": "acme/web", "https://www.github.com/acme/web/tree/main": "acme/web",
		"git@github.com:acme/web.git": "acme/web", "ssh://git@github.com/acme/web": "acme/web",
		// Other hosts, also in the short ssh form.
		"git@gitlab.example.com:team/app.git": "", "git@code.example.com:team/app": "", "gitlab.example.com:team/app": "", "https://gitlab.com/team/app.git": "",
		"ssh://git@git.example.com/team/app.git": "", "ssh://git@git.example.com:2222/team/app.git": "", "https://git.example.com:8443/team/app.git": "",
		"ada@git.example.com:team/app.git": "", "https://ada@git.example.com/team/app.git": "", "github.com:team/app": "",
		"git@github.com.example.com:team/app": "", "": "", "web": "", "/acme/web": "", "a b/c": "",
	} {
		if got := RepoSlugFromURL(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}
