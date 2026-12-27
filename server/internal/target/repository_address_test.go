package target_test

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// Which repository a checkout belongs to doesn't depend on where the computer's rules send git (TON-572).
func TestOriginAddressIsTheRepositorysOwn(t *testing.T) {
	const web = "https://github.com/acme/web.git"
	for name, c := range map[string]struct {
		addresses []string
		rules     map[string]string // from what an address begins with, to what git uses instead
		want      string
	}{
		"no rule":                      {addresses: []string{web}, want: web},
		"through another server":       {addresses: []string{"https://code.example.com/team/app.git"}, rules: map[string]string{"https://code.example.com/": "https://ton618.example.com/git/"}, want: "https://code.example.com/team/app.git"},
		"a short form":                 {addresses: []string{"gh:acme/web"}, rules: map[string]string{"gh:": "https://github.com/"}, want: "https://github.com/acme/web"},
		"a short form of ssh":          {addresses: []string{"work:acme/web.git"}, rules: map[string]string{"work:": "git@github.com:"}, want: "git@github.com:acme/web.git"},
		"an alias that looks like ssh": {addresses: []string{"git@work:acme/web.git"}, rules: map[string]string{"git@work:": "git@github.com:"}, want: "git@github.com:acme/web.git"},
		"an alias with a dot":          {addresses: []string{"git@my.work:acme/web.git"}, rules: map[string]string{"git@my.work:": "git@github.com:"}, want: "git@github.com:acme/web.git"},
		"an alias like a scheme":       {addresses: []string{"gh://acme/web"}, rules: map[string]string{"gh://": "https://github.com/"}, want: "https://github.com/acme/web"},
		"an unknown short form":        {addresses: []string{"gh:acme/web"}, want: "gh:acme/web"},
		"several addresses":            {addresses: []string{web, "https://mirror.example.com/acme/web.git"}, want: web},
		"several, through a server":    {addresses: []string{web, "https://mirror.example.com/acme/web.git"}, rules: map[string]string{"https://github.com/": "https://ton618.example.com/git/"}, want: web},
		"a new name on the same host":  {addresses: []string{"https://github.com/old/web.git"}, rules: map[string]string{"https://github.com/old/": "https://github.com/acme/"}, want: web},
		"a token in the rule":          {addresses: []string{web}, rules: map[string]string{"https://github.com/": "https://x:secret@github.com/"}, want: web},
		"https becomes ssh":            {addresses: []string{web}, rules: map[string]string{"https://github.com/": "git@github.com:"}, want: "git@github.com:acme/web.git"},
		"a token for a short form":     {addresses: []string{"gh:acme/web.git"}, rules: map[string]string{"gh:": "https://x:secret@github.com/"}, want: web},
		"a password for ssh":           {addresses: []string{"https://code.example.com/team/app.git"}, rules: map[string]string{"https://code.example.com/": "ssh://git:secret@code.example.com/"}, want: "ssh://git@code.example.com/team/app.git"},
		"git becomes https":            {addresses: []string{"git://github.com/acme/web.git"}, rules: map[string]string{"git://github.com/": "https://github.com/"}, want: web},
		"ssh with its port":            {addresses: []string{"ssh://git@github.com:22/acme/web.git"}, rules: map[string]string{"ssh://git@github.com:22/": "https://github.com/"}, want: web},
		"https with its port":          {addresses: []string{"https://github.com:443/acme/web.git"}, rules: map[string]string{"https://github.com:443/": "https://github.com/"}, want: web},
		"a number as host":             {addresses: []string{"ssh://git@[2001:db8::1]/team/app.git"}, rules: map[string]string{"ssh://git@[2001:db8::1]/": "https://ton618.example.com/git/"}, want: "ssh://git@[2001:db8::1]/team/app.git"},
		"an escaped letter":            {addresses: []string{"https://code.example.com/team/%41pp.git"}, rules: map[string]string{"https://code.example.com/team/%41": "https://code.example.com/team/A"}, want: "https://code.example.com/team/App.git"},
		"a second account through ssh": {addresses: []string{web}, rules: map[string]string{"https://github.com/": "git@github-work:"}, want: web},
		"a folder":                     {addresses: []string{"/srv/git/web.git"}, want: "/srv/git/web.git"},
		"no origin":                    {want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			_, repo, git := gitTestTarget(t)
			for i, address := range c.addresses {
				if i == 0 {
					git(repo, "remote", "add", "origin", address)
				} else {
					git(repo, "remote", "set-url", "--add", "origin", address)
				}
			}
			if got := target.OriginAddress(context.Background(), withRules(c.rules), repo); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	t.Run("an origin without an address", func(t *testing.T) {
		_, repo, git := gitTestTarget(t)
		git(repo, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
		if got := target.OriginAddress(context.Background(), withRules(nil), repo); got != "" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		if got := target.OriginAddress(context.Background(), withRules(nil), t.TempDir()); got != "" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("a folder in it, with a space", func(t *testing.T) {
		lt, repo, git := gitTestTarget(t)
		git(repo, "remote", "add", "origin", web)
		sub := filepath.Join(repo, "a folder")
		if _, err := lt.ExecOnce(context.Background(), target.ExecRequest{Command: "mkdir", Args: []string{sub}}); err != nil {
			t.Fatal(err)
		}
		if got := target.OriginAddress(context.Background(), lt, sub); got != web {
			t.Errorf("got %q", got)
		}
	})
}

// withRules is this computer with only these insteadOf rules.
func withRules(rules map[string]string) *target.LocalTarget {
	env := map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_COUNT": strconv.Itoa(len(rules))}
	i := 0
	for from, to := range rules {
		n := strconv.Itoa(i)
		env["GIT_CONFIG_KEY_"+n], env["GIT_CONFIG_VALUE_"+n] = "url."+to+".insteadOf", from
		i++
	}
	return target.NewLocalTarget("", "", env)
}
