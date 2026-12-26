package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Signing in with GitHub is a setting of its own (TON618_GITHUB_SIGNIN). A server with another code provider, or with none
// (TON-534), keeps it, with the App that it needs.

func (f *githubAuthFixture) worksWith(provider string, hosts ...githost.Host) {
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Provider: provider, GitHub: f.srv.github, Store: f.store, Hosts: hosts,
		Policy: githost.DialPolicy{AllowAllForTests: true}}))
}

func (f *githubAuthFixture) storedTokens(t *testing.T, login string) (n int) {
	t.Helper()
	if err := f.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM user_github_tokens t JOIN users u ON u.id = t.user_id WHERE u.github_login = $1`, login).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// No token is kept that nothing on the server uses, and one from before can be removed.
func TestSignInWithGitHubOnAServerWithAnotherProvider(t *testing.T) {
	for provider, kept := range map[string]int{"github": 1, "example": 0, "none": 0} {
		t.Run(provider, func(t *testing.T) {
			f := newGitHubAuthFixtureMode(t, "", "jwt")
			f.worksWith(provider, &madeUpHost{t: t})
			person := githubapp.GitHubUser{ID: int64(9_000_000 + len(provider)), Login: "signs-in-" + provider + "-" + f.ws[7:], Name: "Ada"}
			cookie, to := f.signIn(t, person, "/")
			if cookie == "" || to != "/" {
				t.Fatalf("sign-in: cookie %q, to %q", cookie, to)
			}
			if n := f.storedTokens(t, person.Login); n != kept {
				t.Errorf("%d tokens are stored, want %d", n, kept)
			}
			mustExecAPI(t, f.store, `INSERT INTO user_github_tokens (user_id, github_id, github_login, access_token_enc) SELECT id, 1, 'x', 'x' FROM users WHERE github_login = $1 ON CONFLICT DO NOTHING`, person.Login)
			req := httptest.NewRequest(http.MethodDelete, "/api/integrations/github/account", nil)
			req.RemoteAddr, req.Host = "127.0.0.1:50000", "localhost:5178"
			req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookie})
			rec := httptest.NewRecorder()
			f.router.ServeHTTP(rec, req)
			if n := f.storedTokens(t, person.Login); rec.Code != http.StatusOK || n != 0 {
				t.Errorf("a stored token can't be removed: %d %s, %d left", rec.Code, rec.Body, n)
			}
			if again, _ := f.signIn(t, person, "/"); again == "" {
				t.Error("the second sign-in failed")
			}
		})
	}
}

func TestTheAppForSignInOnAServerWithoutAProvider(t *testing.T) {
	f := newGitHubAuthFixture(t, "")
	f.registerApp(t)
	f.worksWith(githost.ProviderNone)
	if rec := f.do("GET", "/api/auth/providers", "", ""); !strings.Contains(rec.Body.String(), `"github":true`) {
		t.Fatalf("sign-in isn't offered: %s", rec.Body)
	}
	for _, c := range [][3]string{{"GET", "/api/github-app", ""}, {"DELETE", "/api/github-app", ""}, {"POST", "/api/github-app/manifest", `{"baseUrl":"http://localhost:5178"}`}} {
		if rec := f.do(c[0], c[1], c[2], ""); rec.Code != http.StatusOK {
			t.Errorf("%s %s: %d %s", c[0], c[1], rec.Code, rec.Body)
		}
	}
}

// Who left the workspace reads that, also about a repository that isn't on the provider.
func TestSomebodyWhoLeftReadsItAboutEveryHost(t *testing.T) {
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "open") && r.Header.Get("Authorization") == "" {
			gitRefsAnswer(w)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer host.Close()
	for _, provider := range []string{"github", "example", "none"} {
		f, _ := onServerAt(t, provider, host.URL)
		own := f.ownComputer(f.ada)
		mustExecAPI(t, f.store, `DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, f.ws, f.ada)
		for _, repo := range []string{"https://gitlab.example.com/team/open", "https://gitlab.example.com/team/app"} {
			for _, tgt := range []protocol.ExecutionTarget{inTheCloud, own} {
				if a, err := f.preflight(repo, tgt); err != nil || a.Token != "" || !strings.Contains(a.Left, "Ada is no longer in this workspace") {
					t.Errorf("%s, %s on %q: she reads %q, token %v, %v", provider, repo, tgt.Kind, a.Left, a.Token != "", err)
				}
			}
		}
	}
}
