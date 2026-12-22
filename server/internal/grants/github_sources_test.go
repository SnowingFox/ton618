package grants_test

import (
	"context"
	"errors"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// newThreadHarness is newHarness with a thread created by user u-<ws>.
func newThreadHarness(t *testing.T) (*harness, grants.PrincipalRef, string) {
	t.Helper()
	h := newHarness(t)
	userID, threadID := "u-"+h.ws, "t-"+h.ws
	mustExec(t, h.store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, 'Octo', 'member')`, userID, h.ws, userID+"@example.com")
	mustExec(t, h.store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'node')`, "n-"+h.ws, h.ws)
	mustExec(t, h.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'target', 'local')`, "tg-"+h.ws, h.ws, "n-"+h.ws)
	mustExec(t, h.store, `INSERT INTO threads (id, workspace_id, target_id, created_by_user_id) VALUES ($1, $2, $3, $4)`, threadID, h.ws, "tg-"+h.ws, userID)
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(&fakeNode{tgt: h.gh})
	h.broker.RegisterConnector(grants.NewGitHubConnector(grants.HostNodeResolver(hub, "")))
	if _, err := h.gstore.Discover(context.Background(), h.ws, grants.ConnectorGitHub); err != nil {
		t.Fatalf("Discover: %v", err)
	}
	return h, grants.PrincipalRef{Type: grants.PrincipalThread, ID: threadID}, userID
}

// The App's installations and people's connected accounts are listed as accounts, but the grant
// broker never mints from them: a person's access is their own (TON-371).
func TestBrokerNeverMintsFromTheAppOrAPerson(t *testing.T) {
	ctx := context.Background()
	h, thread, userID := newThreadHarness(t)
	for label, source := range map[string]string{"app:acme": grants.SourceGitHubApp, "user:octo": grants.SourceGitHubUser} {
		acct, err := h.gstore.UpsertAccount(ctx, grants.Account{WorkspaceID: h.ws, Connector: grants.ConnectorGitHub, AccountLabel: label, Source: source,
			Status: grants.AccountConnected, Scopes: []string{}, Metadata: map[string]any{"userId": userID}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.gstore.CreateGrant(ctx, h.ws, grants.CreateGrantInput{Connector: "github", PrincipalType: grants.PrincipalThread, PrincipalID: thread.ID,
			Resource: "repo:" + source + "/api", Actions: []grants.Action{grants.ActionRead, grants.ActionWrite}, AccountID: acct.ID}, "test", "t"); err != nil {
			t.Fatal(err)
		}
		if cred, err := h.broker.Credential(ctx, h.req(source+"/api", grants.ActionWrite, thread)); err == nil || cred.Secret != "" {
			t.Errorf("%s: minted a credential", label)
		}
	}
}

func TestBrokerIdentity(t *testing.T) {
	ctx := context.Background()
	h, thread, userID := newThreadHarness(t)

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
