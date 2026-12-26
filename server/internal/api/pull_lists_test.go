package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// An empty list says that there are no pull requests, so a host that gave no answer is named (TON-505), whichever it is.
func TestAListNamesTheHostThatGaveNoAnswer(t *testing.T) {
	f := newGitPeople(t)
	proj := f.project("https://gitlab.example.com/team/app.git")
	says := func(status int) string {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		t.Cleanup(host.Close)
		return host.URL
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(untrusted.Close)
	for name, c := range map[string]struct {
		url     string
		missing bool
	}{
		"no connection":     {closed.URL, true},
		"503":               {says(http.StatusServiceUnavailable), true},
		"asked too often":   {says(http.StatusTooManyRequests), true},
		"no access":         {says(http.StatusNotFound), false},
		"a bad certificate": {untrusted.URL, false}, // no other try changes that
	} {
		f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
			GitLabBaseURLOverride: func(string) string { return c.url }}))
		rec := f.call("GET", "/api/projects/"+proj+"/prs", f.session(f.ada), "")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"missing":["team/app"]`) != c.missing {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}
