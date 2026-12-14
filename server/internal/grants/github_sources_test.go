package grants_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
)

func TestPlanGitHubSources(t *testing.T) {
	user := grants.PrincipalRef{Type: grants.PrincipalUser, ID: "u1"}
	thread := grants.PrincipalRef{Type: grants.PrincipalThread, ID: "t1"}
	cases := []struct {
		name       string
		action     grants.Action
		principals []grants.PrincipalRef
		want       string
	}{
		{"push by a signed-in creator uses their token first", grants.ActionWrite, []grants.PrincipalRef{thread, user}, "github_user,github_app,gh_cli"},
		{"push without a creator: app, then host gh", grants.ActionWrite, []grants.PrincipalRef{thread}, "github_app,gh_cli"},
		{"admin counts as write", grants.ActionAdmin, []grants.PrincipalRef{user}, "github_user,github_app,gh_cli"},
		{"clone prefers the narrow app token", grants.ActionRead, []grants.PrincipalRef{thread, user}, "github_app,github_user,gh_cli"},
		{"clone without a creator", grants.ActionRead, nil, "github_app,gh_cli"},
		{"a wildcard user is no creator", grants.ActionWrite, []grants.PrincipalRef{{Type: grants.PrincipalUser, ID: "*"}}, "github_app,gh_cli"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := grants.PlanGitHubSources(tc.action, tc.principals)
			if got := strings.Join(plan.Sources, ","); got != tc.want {
				t.Fatalf("sources = %s, want %s", got, tc.want)
			}
		})
	}
}

// A machine's git push takes the installation token scoped to the one repository first; the
// creator's broad sign-in is the fallback. gh (gh-api) keeps the creator first for attribution.
func TestPlanGitHubSourcesForGitCredential(t *testing.T) {
	user := grants.PrincipalRef{Type: grants.PrincipalUser, ID: "u1"}
	thread := grants.PrincipalRef{Type: grants.PrincipalThread, ID: "t1"}
	push := grants.Request{Action: grants.ActionWrite, Principals: []grants.PrincipalRef{thread, user}, Purpose: grants.PurposeGitCredential}
	if got := strings.Join(grants.PlanGitHubSourcesFor(push).Sources, ","); got != "github_app,github_user,gh_cli" {
		t.Fatalf("git push sources = %s", got)
	}
	gh := push
	gh.Purpose = "gh-api"
	if got := strings.Join(grants.PlanGitHubSourcesFor(gh).Sources, ","); got != "github_user,github_app,gh_cli" {
		t.Fatalf("gh sources = %s", got)
	}
	noUser := grants.Request{Action: grants.ActionWrite, Principals: []grants.PrincipalRef{thread}, Purpose: grants.PurposeGitCredential}
	if got := strings.Join(grants.PlanGitHubSourcesFor(noUser).Sources, ","); got != "github_app,gh_cli" {
		t.Fatalf("no-creator sources = %s", got)
	}
}

// fakeApp is the platform GitHub App seen by the connector.
type fakeApp struct {
	mu         sync.Mutex
	installed  map[string]int64  // owner → installation id
	userTokens map[string]string // user id → token
	userLogins map[string]string
	repoCalls  []string
	userCalls  []string
	userErr    error
}

func (f *fakeApp) RepoToken(_ context.Context, _ string, ownerRepo string, write bool) (string, time.Time, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.repoCalls = append(f.repoCalls, fmt.Sprintf("%s:%v", ownerRepo, write))
	owner, _, _ := strings.Cut(ownerRepo, "/")
	inst, ok := f.installed[owner]
	if !ok {
		return "", time.Time{}, 0, fmt.Errorf("%w: no installation", grants.ErrNoAccount)
	}
	mode := "ro"
	if write {
		mode = "rw"
	}
	return fmt.Sprintf("ghs_%s_%s", strings.ReplaceAll(ownerRepo, "/", "_"), mode), time.Now().Add(time.Hour), inst, nil
}

func (f *fakeApp) UserToken(_ context.Context, _ string, userID string) (string, time.Time, int64, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.userCalls = append(f.userCalls, userID)
	if f.userErr != nil {
		return "", time.Time{}, 0, "", f.userErr
	}
	tok, ok := f.userTokens[userID]
	if !ok {
		return "", time.Time{}, 0, "", fmt.Errorf("%w: not signed in", grants.ErrNoAccount)
	}
	return tok, time.Now().Add(8 * time.Hour), 42, f.userLogins[userID], nil
}

// newAppHarness is newHarness with the fake app installed on acme and a thread created by
// user u-<ws> (signed in as octo).
func newAppHarness(t *testing.T) (*harness, *fakeApp, grants.PrincipalRef, string) {
	t.Helper()
	h := newHarness(t)
	ctx := context.Background()
	userID := "u-" + h.ws
	mustExec(t, h.store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Octo', 'member')`, userID, h.ws, userID+"@example.com")
	threadID := "t-" + h.ws
	mustExec(t, h.store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'node')`, "n-"+h.ws, h.ws)
	mustExec(t, h.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'target', 'local')`, "tg-"+h.ws, h.ws, "n-"+h.ws)
	mustExec(t, h.store, `INSERT INTO threads (id, workspace_id, target_id, created_by_user_id) VALUES ($1, $2, $3, $4)`, threadID, h.ws, "tg-"+h.ws, userID)
	app := &fakeApp{installed: map[string]int64{"acme": 7}, userTokens: map[string]string{userID: "ghu_octo"}, userLogins: map[string]string{userID: "octo"}}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(&fakeNode{tgt: h.gh})
	conn := grants.NewGitHubConnector(grants.HostNodeResolver(hub, ""))
	conn.SetGitHubApp(app)
	h.broker.RegisterConnector(conn)
	if _, err := h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	return h, app, grants.PrincipalRef{Type: grants.PrincipalThread, ID: threadID}, userID
}

func TestBrokerGitHubSourceSelection(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name       string
		resource   string
		action     grants.Action
		withThread bool
		signedOut  bool
		wantSecret string
		wantSource string
	}{
		{"clone of an installed repo: app token, read-only, one repo", "acme/api", grants.ActionRead, true, false, "ghs_acme_api_ro", "github_app:7"},
		{"git push by the signed-in creator: the repo-scoped app token first (TON-74)", "acme/api", grants.ActionWrite, true, false, "ghs_acme_api_rw", "github_app:7"},
		{"push with no creator: app token with write", "acme/api", grants.ActionWrite, false, false, "ghs_acme_api_rw", "github_app:7"},
		{"push when the creator signed out: app token", "acme/api", grants.ActionWrite, true, true, "ghs_acme_api_rw", "github_app:7"},
		{"clone of a repo without installation: creator token", "SnowingFox/ton618", grants.ActionRead, true, false, "ghu_octo", "github_user:octo"},
		{"clone without installation or creator: host gh login", "SnowingFox/ton618", grants.ActionRead, false, false, ghToken, ""},
		{"push without installation, creator signed out: host gh login", "SnowingFox/ton618", grants.ActionWrite, true, true, ghToken, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, app, thread, _ := newAppHarness(t)
			if tc.signedOut {
				app.userTokens = map[string]string{}
			}
			var principals []grants.PrincipalRef
			if tc.withThread {
				principals = append(principals, thread)
			}
			cred, err := h.broker.Credential(ctx, h.req(tc.resource, tc.action, principals...))
			if err != nil {
				t.Fatalf("Credential: %v", err)
			}
			if cred.Secret != tc.wantSecret || cred.Source != tc.wantSource || cred.Username != "x-access-token" {
				t.Fatalf("got secret=%q source=%q user=%q, want %q %q", cred.Secret, cred.Source, cred.Username, tc.wantSecret, tc.wantSource)
			}
			for _, a := range h.sink.all() {
				if strings.Contains(fmt.Sprint(a.Detail), cred.Secret) {
					t.Fatalf("audit leaks the secret: %+v", a)
				}
			}
		})
	}
}

// gh on a machine (gh-api) keeps the creator's own token first, so PRs opened there are theirs.
func TestBrokerGitHubGhAPIPrefersCreator(t *testing.T) {
	h, _, thread, _ := newAppHarness(t)
	req := h.req("acme/api", grants.ActionWrite, thread)
	req.Purpose = "gh-api"
	cred, err := h.broker.Credential(context.Background(), req)
	if err != nil || cred.Secret != "ghu_octo" || cred.Source != "github_user:octo" {
		t.Fatalf("gh-api credential: %+v %v", cred, err)
	}
}

func TestBrokerGitHubSourceErrorsAndBoundGrants(t *testing.T) {
	ctx := context.Background()
	h, app, thread, _ := newAppHarness(t)

	// A user-token failure that isn't "no account" doesn't hide the fallback.
	app.userErr = errors.New("github is down")
	cred, err := h.broker.Credential(ctx, h.req("acme/api", grants.ActionWrite, thread))
	if err != nil || cred.Source != "github_app:7" {
		t.Fatalf("want the app fallback, got %+v %v", cred, err)
	}
	app.userErr = nil

	// A grant bound to the host login keeps it: no app sources.
	accts, _ := h.gstore.Accounts(ctx, h.ws, grants.ConnectorGitHub)
	var bot string
	for _, a := range accts {
		if a.AccountLabel == "acme-bot" {
			bot = a.ID
		}
	}
	if _, err := h.gstore.CreateGrant(ctx, h.ws, grants.CreateGrantInput{Connector: "github", AccountID: bot, PrincipalType: "workspace",
		Resource: "repo:acme/*", Actions: []grants.Action{grants.ActionRead, grants.ActionWrite}}, "test", "t"); err != nil {
		t.Fatal(err)
	}
	h.broker.Forget(bot)
	cred, err = h.broker.Credential(ctx, h.req("acme/web", grants.ActionWrite, thread))
	if err != nil || cred.Secret != "gho_ACMEbotToken" || cred.Source != "" {
		t.Fatalf("bound grant: got %+v %v", cred, err)
	}
}

func TestBrokerIdentity(t *testing.T) {
	ctx := context.Background()
	h, _, thread, userID := newAppHarness(t)

	// No signed-in user account yet: the active host gh login (SnowingFox) with its id.
	id, err := h.broker.Identity(ctx, grants.IdentityRequest{WorkspaceID: h.ws, Principals: []grants.PrincipalRef{thread}})
	if err != nil {
		t.Fatalf("Identity: %v", err)
	}
	if id.Name != "SnowingFox" || id.Email != "26035718+SnowingFox@users.noreply.github.com" || id.Source != grants.SourceGHCLI {
		t.Fatalf("gh_cli identity = %+v", id)
	}

	// The creator signs in with GitHub: their account wins.
	if _, err := h.gstore.UpsertAccount(ctx, grants.Account{WorkspaceID: h.ws, Connector: grants.ConnectorGitHub, AccountLabel: "user:octo",
		Source: grants.SourceGitHubUser, Status: grants.AccountConnected, Scopes: []string{},
		Metadata: map[string]any{"userId": userID, "githubId": 42, "login": "octo"}}); err != nil {
		t.Fatal(err)
	}
	id, err = h.broker.Identity(ctx, grants.IdentityRequest{WorkspaceID: h.ws, Principals: []grants.PrincipalRef{thread}})
	if err != nil || id.Name != "octo" || id.Email != "42+octo@users.noreply.github.com" || id.Source != grants.SourceGitHubUser {
		t.Fatalf("user identity = %+v %v", id, err)
	}

	// Without the thread there is no creator: back to the host login.
	id, err = h.broker.Identity(ctx, grants.IdentityRequest{WorkspaceID: h.ws})
	if err != nil || id.Login != "SnowingFox" {
		t.Fatalf("workspace identity = %+v %v", id, err)
	}

	// Grants deny writes to the resource: no identity.
	if _, err := h.gstore.CreateGrant(ctx, h.ws, grants.CreateGrantInput{Connector: "github", PrincipalType: "workspace",
		Resource: "repo:acme/*", Actions: []grants.Action{grants.ActionRead}}, "test", "t"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.broker.Identity(ctx, grants.IdentityRequest{WorkspaceID: h.ws, Principals: []grants.PrincipalRef{thread}, Resource: "repo:acme/api"}); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("want ErrDenied, got %v", err)
	}

	// An empty workspace has no account: ErrNoAccount, never an invented identity.
	empty := newWorkspace(t, h.store)
	if _, err := h.broker.Identity(ctx, grants.IdentityRequest{WorkspaceID: empty}); !errors.Is(err, grants.ErrNoAccount) {
		t.Fatalf("want ErrNoAccount, got %v", err)
	}
	if _, err := (grants.NoopBroker{}).Identity(ctx, grants.IdentityRequest{}); !errors.Is(err, grants.ErrNoAccount) {
		t.Fatalf("NoopBroker identity: %v", err)
	}
}
