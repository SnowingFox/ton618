package githubapp_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

// Somebody who hasn't connected GitHub can still use a public repository. That question needs only the
// start of the answer, however long the list of branches is (TON-411).
func TestWhetherARepositoryIsPublicNeedsOnlyTheStart(t *testing.T) {
	const list = "001e# service=git-upload-pack\n0000003d0123456789abcdef0123456789abcdef01234567 refs/heads/main\n"
	for name, c := range map[string]struct {
		status            int
		contentType, body string
		hangs             bool
		state             githubapp.RepoAccessState // "" = no answer
	}{
		"v2":                          {200, "application/x-git-upload-pack-advertisement", "001e# service=git-upload-pack\n0000000eversion 2\n0000", false, githubapp.AccessPublicOnly},
		"v1, a list that never ends":  {200, "application/x-git-upload-pack-advertisement", list, true, githubapp.AccessPublicOnly},
		"a sign-in page":              {200, "text/html", "<html>Sign in</html>", false, githubapp.AccessNotConnected},
		"401":                         {401, "text/plain", "", false, githubapp.AccessNotConnected},
		"404":                         {404, "text/plain", "", false, githubapp.AccessNotConnected},
		"limited":                     {429, "text/plain", "", false, ""},
		"limited, says only its text": {403, "application/json", `{"message":"You have exceeded a secondary rate limit"}`, false, ""},
		"403":                         {403, "text/plain", "Repository access blocked", false, githubapp.AccessNotConnected},
		"broken":                      {502, "text/plain", "", false, ""},
		"silent":                      {0, "", "", true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPersonalFixture(t)
			f.gh.SetRepo(githubstub.Repo{FullName: "open/tool"})
			f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/open/tool.git/info/refs" {
					return false
				}
				if r.Header.Get("Git-Protocol") != "version=2" || r.Header.Get("Authorization") != "" {
					t.Errorf("asked with Git-Protocol %q", r.Header.Get("Git-Protocol"))
				}
				if c.status != 0 {
					w.Header().Set("Content-Type", c.contentType)
					w.WriteHeader(c.status)
					_, _ = io.WriteString(w, c.body)
					w.(http.Flusher).Flush()
				}
				if c.hangs {
					<-r.Context().Done()
				}
				return true
			})
			limit := 5 * time.Second
			if c.status == 0 {
				limit = time.Second
			}
			ctx, cancel := context.WithTimeout(f.ctx, limit)
			defer cancel()
			a, err := f.server().CheckRepoAccess(ctx, f.ws, "nobody", "open/tool")
			if (err == nil) != (c.state != "") || (c.state != "" && a.State != c.state) {
				t.Errorf("state %q, %v; want %q", a.State, err, c.state)
			}
			if strings.HasPrefix(name, "limited") && !githubapp.IsLimited(err) {
				t.Errorf("a limit is reported as %v", err)
			}
		})
	}
}
