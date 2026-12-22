package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Two members with different access to one repository: a mention acts as the one who wrote it, and
// reaches only threads that member may message.
func TestGitHubMentionActsAsItsConnectedAuthor(t *testing.T) {
	f := newGitPeople(t)
	m := gitHubMentions{f.srv}
	author := func(id int64) string {
		t.Helper()
		got, err := m.MentionAuthor(f.ctx, f.ws, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if author(201) != f.ada || author(202) != f.bob || author(999) != "" || author(0) != "" {
		t.Errorf("authors: %q %q %q", author(201), author(202), author(999))
	}

	proj := f.project(gitHubPrivate)
	adas := f.liveTurn(proj, f.ada, f.ada, func(th *protocol.Thread) { th.Branch = "feat/ada" })
	private := f.liveTurn(proj, f.ada, f.ada, func(th *protocol.Thread) { th.Branch, th.Visibility = "feat/secret", "private" })
	f.liveTurn(proj, f.ada, f.ada, func(th *protocol.Thread) { th.Branch = "main" })
	for _, c := range []struct{ name, branch, person, want string }{
		{"her own branch", "feat/ada", f.ada, adas.thread},
		{"her private thread", "feat/secret", f.ada, private.thread},
		{"bob on ada's thread, which he only reads", "feat/ada", f.bob, ""},
		{"bob on a thread he can't see", "feat/secret", f.bob, ""},
		{"the default branch names no thread", "main", f.ada, ""},
	} {
		if got, err := m.PullRequestThread(f.ctx, f.ws, "Acme/API", c.branch, c.person); err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	for _, c := range []struct {
		person       string
		listed, want bool
	}{{f.ada, false, true}, {f.bob, false, false}, {f.bob, true, true}} {
		if ok, err := m.MayMessage(f.ctx, adas.thread, c.person, c.listed); err != nil || ok != c.want {
			t.Errorf("%s listed=%v: %v %v", c.person, c.listed, ok, err)
		}
	}

	// Leaving the workspace or disconnecting ends it, a list on the connection included.
	mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.bob)
	if ok, _ := m.MayMessage(f.ctx, adas.thread, f.bob, true); ok || author(202) != "" {
		t.Error("someone who left still counts")
	}
	f.gh.Revoke("ada-gh")
	if rec := f.call("GET", "/api/integrations/github", f.session(f.ada), ""); rec.Code != 200 || author(201) != "" {
		t.Errorf("a revoked account still counts (%d)", rec.Code)
	}
}
