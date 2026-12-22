package turn

import (
	"context"
	"os"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TestGitHubLive runs gitHubChecks against the real GitHub, with the App and the two accounts that
// people connected on the test server of scripts/github-live-check.sh. That script sets:
//
//	TON618_GITHUB_LIVE           check | revoked | request
//	TON618_GITHUB_LIVE_ORG       the organization made for the checks
//	TON618_GITHUB_LIVE_KEY_FILE  the test server's secret key
//	TON618_TEST_DATABASE_URL     the test server's database
func TestGitHubLive(t *testing.T) {
	step, org, keyFile := os.Getenv("TON618_GITHUB_LIVE"), os.Getenv("TON618_GITHUB_LIVE_ORG"), os.Getenv("TON618_GITHUB_LIVE_KEY_FILE")
	if step == "" || org == "" || keyFile == "" {
		t.Skip("run scripts/github-live-check.sh")
	}
	ctx := t.Context()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if _, err := os.Stat(keyFile); err != nil {
		t.Fatal(err) // LoadOrCreateSecretKey would make a new key, which opens nothing
	}
	key, err := grants.LoadOrCreateSecretKey("", keyFile)
	if err != nil {
		t.Fatal(err)
	}
	box, err := grants.NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	g := &gitHubChecks{t: t, store: store, web: githubapp.DefaultWebBaseURL, org: org, ws: "ws-mock-team",
		platform: func() *githubapp.Platform {
			return githubapp.New(githubapp.Options{DB: store, Secrets: box, MultiTenant: true})
		}}
	if !g.platform().Configured(ctx) {
		t.Fatal("CHECK NO   the GitHub App exists (create it on the test server first)")
	}
	g.ada, g.milo = g.person(ctx, "Ada", "team-admin@mock.ton618.test"), g.person(ctx, "Milo", "team-member@mock.ton618.test")
	switch step {
	case "check":
		g.run()
	case "revoked":
		g.revoked(ctx)
	case "request":
		g.requested(ctx)
	default:
		t.Fatalf("unknown step %q", step)
	}
}

func (g *gitHubChecks) person(ctx context.Context, name, email string) string {
	g.t.Helper()
	u, err := g.store.GetUserByEmailGlobal(ctx, email)
	if err != nil {
		g.t.Fatalf("CHECK NO   %s signed in on the test server (%s)", name, why(err))
	}
	conn, err := g.platform().UserConnectionStatus(ctx, g.ws, u.ID)
	if err != nil || conn == nil {
		g.t.Fatalf("CHECK NO   %s connected a GitHub account on the test server (%s)", name, why(err))
	}
	return u.ID
}
