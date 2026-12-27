package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A repository with very many branches sends its list slowly. The check before a turn needs only its
// start, with a person's token and without one (TON-411).
func TestALongBranchListDoesNotHoldUpATurn(t *testing.T) {
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 5 * time.Second
	f := newGitPeople(t)
	host := f.onForge(func(w http.ResponseWriter, r *http.Request) {
		if _, _, signedIn := r.BasicAuth(); !signedIn && !strings.Contains(r.URL.Path, "/open.git") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		_, _ = io.WriteString(w, strings.TrimSuffix(smartInfoRefsWithHead("main"), "0000")) // the end never comes
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	if a, err := f.preflight("https://forge.example.com/team/app.git", inTheCloud); err != nil || !a.Usable || a.Token == "" {
		t.Errorf("with ada's token: usable %v, a token %v, %q, %v", a.Usable, a.Token != "", a.Message, err)
	}
	host.forget(f.ada)
	if a, err := f.preflight("https://forge.example.com/team/open.git", inTheCloud); err != nil || !a.Usable || a.Token != "" {
		t.Errorf("a public one, without a token: usable %v, %q, %v", a.Usable, a.Message, err)
	}
}

// A host that doesn't answer says nothing about access: the turn says so, and nobody has to connect.
func TestASilentHostIsNotMissingAccess(t *testing.T) {
	defer func(d time.Duration) { gitAccessTimeout = d }(gitAccessTimeout)
	gitAccessTimeout = 1500 * time.Millisecond
	f := newGitPeople(t)
	f.onForge(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	a, err := f.preflight("https://forge.example.com/team/app.git", inTheCloud)
	if err == nil || err.Error() != "forge.example.com didn't answer. Try again" || a.Message != "" || a.Fix != "" {
		t.Errorf("err = %v, message %q, fix %q", err, a.Message, a.Fix)
	}
}

// A host that was asked too often may say so with a 403. That is never missing access, with a token or
// without one.
func TestARequestLimitIsNotMissingAccess(t *testing.T) {
	f := newGitPeople(t)
	host := f.onForge(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded for 192.0.2.1."}`)
	})
	for _, with := range []string{"with ada's token", "without one"} {
		a, err := f.preflight("https://forge.example.com/team/app.git", inTheCloud)
		if err == nil || err.Error() != "forge.example.com is limiting requests right now. Try again in a few minutes" || a.Message != "" || a.Fix != "" {
			t.Errorf("%s: err = %v, message %q, fix %q", with, err, a.Message, a.Fix)
		}
		host.forget(f.ada)
	}
}
