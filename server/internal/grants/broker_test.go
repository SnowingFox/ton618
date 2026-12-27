package grants_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

const ghToken = "gho_FAKEtoken0123456789abcdef"

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping grants integration test (unreachable at %s): %v", dsn, err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return store
}

func newWorkspace(t *testing.T, store *db.DB) string {
	t.Helper()
	id := "grants-test-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(context.Background(), protocol.Workspace{ID: id, Slug: id, Name: id}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, id) })
	return id
}

// fakeGH is a target.ExecutionTarget that answers gh commands like a logged-in host.
type fakeGH struct {
	mu         sync.Mutex
	status     string
	statusCode int
	tokens     map[string]string // login → token
	calls      atomic.Int32      // gh auth token calls
}

func (f *fakeGH) Kind() string { return "local" }
func (f *fakeGH) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (f *fakeGH) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if req.Command != "gh" {
		return &target.ExecResult{ExitCode: 127, Stderr: "not found"}, nil
	}
	args := strings.Join(req.Args, " ")
	switch {
	case args == "auth status":
		return &target.ExecResult{Stdout: f.status, ExitCode: f.statusCode}, nil
	case strings.HasPrefix(args, "auth token"):
		user := ""
		for i, a := range req.Args {
			if a == "--user" && i+1 < len(req.Args) {
				user = req.Args[i+1]
			}
		}
		f.calls.Add(1)
		if tok, ok := f.tokens[user]; ok {
			return &target.ExecResult{Stdout: tok + "\n"}, nil
		}
		return &target.ExecResult{ExitCode: 1, Stderr: "no oauth token found for " + user}, nil
	case args == "api user --jq .login":
		return &target.ExecResult{Stdout: "fallback-user\n"}, nil
	case strings.HasPrefix(args, "api users/") && strings.HasSuffix(args, " --jq .id"):
		if strings.Contains(args, "users/SnowingFox ") {
			return &target.ExecResult{Stdout: "26035718\n"}, nil
		}
		return &target.ExecResult{ExitCode: 1, Stderr: "Not Found"}, nil
	}
	return &target.ExecResult{ExitCode: 1, Stderr: "unexpected: " + args}, nil
}
func (f *fakeGH) ExecStream(context.Context, target.ExecRequest) (*target.StreamProcess, error) {
	return nil, errors.New("not supported")
}
func (f *fakeGH) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (f *fakeGH) ListFiles(context.Context, string, string, int) ([]string, error) { return nil, nil }
func (f *fakeGH) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (f *fakeGH) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (f *fakeGH) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (f *fakeGH) EnsureWorktree(context.Context, string, string) (string, error) { return "", nil }

// fakeNode is a node.NodeRuntime whose local target is the fake gh.
type fakeNode struct{ tgt target.ExecutionTarget }

func (n *fakeNode) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "local-node", Status: protocol.NodeStatusOnline, Embedded: true}
}
func (n *fakeNode) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n *fakeNode) ReadFile(context.Context, string) ([]byte, error)          { return nil, nil }
func (n *fakeNode) HTTPGetLocal(context.Context, string) ([]byte, int, error) { return nil, 0, nil }
func (n *fakeNode) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return &node.ProxyHTTPResponse{StatusCode: 200}, nil
}
func (n *fakeNode) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}

type auditSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	audits []telemetry.AuditEntry
}

func (s *auditSink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.audits = append(s.audits, a)
	s.mu.Unlock()
}
func (s *auditSink) all() []telemetry.AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]telemetry.AuditEntry(nil), s.audits...)
}

const twoAccountStatus = `github.com
  ✓ Logged in to github.com account SnowingFox (keyring)
  - Active account: true
  - Git operations protocol: https
  - Token: gho_************************************
  - Token scopes: 'gist', 'read:org', 'repo', 'workflow'

  ✓ Logged in to github.com account acme-bot (keyring)
  - Active account: false
  - Git operations protocol: https
  - Token: gho_************************************
  - Token scopes: 'repo'

ghe.example.com
  ✓ Logged in to ghe.example.com account corp (keyring)
  - Token scopes: 'repo'
`

type harness struct {
	store  *db.DB
	ws     string
	gh     *fakeGH
	sink   *auditSink
	gstore *grants.Store
	broker *grants.CredentialBroker
	clock  *time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	store := openTestDB(t)
	gh := &fakeGH{status: twoAccountStatus, tokens: map[string]string{"SnowingFox": ghToken, "acme-bot": "gho_ACMEbotToken"}}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(&fakeNode{tgt: gh})
	now := time.Now().UTC()
	h := &harness{store: store, ws: newWorkspace(t, store), gh: gh, sink: &auditSink{}, clock: &now}
	clock := func() time.Time { return *h.clock }
	h.gstore = grants.NewStore(store, grants.StoreOptions{Telemetry: h.sink, Now: clock})
	h.broker = grants.NewBroker(h.gstore, grants.BrokerOptions{Now: clock})
	h.broker.RegisterConnector(grants.NewGitHubConnector(grants.HostNodeResolver(hub, "")))
	return h
}

func (h *harness) req(resource string, action grants.Action, principals ...grants.PrincipalRef) grants.Request {
	return grants.Request{WorkspaceID: h.ws, Connector: grants.ConnectorGitHub, Resource: resource, Action: action, Principals: principals, Purpose: "git-credential"}
}

func TestGitHubDiscover(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	accts, err := h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(accts) != 2 {
		t.Fatalf("want the two github.com accounts, got %+v", accts)
	}
	byLabel := map[string]grants.Account{}
	for _, a := range accts {
		byLabel[a.AccountLabel] = a
	}
	sf := byLabel["SnowingFox"]
	if sf.Source != grants.SourceGHCLI || sf.Status != grants.AccountConnected || strings.Join(sf.Scopes, ",") != "gist,read:org,repo,workflow" ||
		sf.LastCheckedAt == nil || sf.CreatedAt.IsZero() {
		t.Fatalf("SnowingFox account: %+v", sf)
	}

	// Rediscover keeps ids; a login that disappeared needs reconnecting; a failed one is flagged.
	h.gh.status = "github.com\n  ✓ Logged in to github.com account SnowingFox (keyring)\n  - Token scopes: 'repo'\n" +
		"  X Failed to log in to github.com account broken-user (keyring)\n"
	h.gh.statusCode = 1
	accts, err = h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub)
	if err != nil {
		t.Fatalf("rediscover: %v", err)
	}
	byLabel = map[string]grants.Account{}
	for _, a := range accts {
		byLabel[a.AccountLabel] = a
	}
	if byLabel["SnowingFox"].ID != sf.ID || strings.Join(byLabel["SnowingFox"].Scopes, ",") != "repo" {
		t.Fatalf("rediscovered SnowingFox: %+v (was %s)", byLabel["SnowingFox"], sf.ID)
	}
	if byLabel["acme-bot"].Status != grants.AccountNeedsReconnect || byLabel["broken-user"].Status != grants.AccountNeedsReconnect {
		t.Fatalf("statuses: %+v", byLabel)
	}

	// gh with no parsable account lines falls back to `gh api user`.
	h.gh.status, h.gh.statusCode = "github.com\n  Logged in (no details)\n", 0
	accts, err = h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub)
	if err != nil {
		t.Fatalf("fallback discover: %v", err)
	}
	found := false
	for _, a := range accts {
		found = found || (a.AccountLabel == "fallback-user" && a.Status == grants.AccountConnected)
	}
	if !found {
		t.Fatalf("fallback login missing: %+v", accts)
	}

	// Connector listing includes lark (no accounts) with its hint.
	infos, err := h.gstore.Connectors(ctx, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) < 2 || infos[0].ID != grants.ConnectorGitHub || infos[0].Name != "GitHub" || len(infos[0].Accounts) != 4 ||
		infos[1].ID != grants.ConnectorLark || len(infos[1].Accounts) != 0 || !strings.Contains(infos[1].ResourceHint, "chat:") {
		t.Fatalf("connectors: %+v", infos)
	}
	if _, err := h.gstore.Discover(ctx, h.ws, grants.ConnectorLark); !errors.Is(err, grants.ErrUnknownConnector) {
		t.Fatalf("lark discover: %v", err)
	}
	// Account JSON matches ConnectorAccount (metadata stays private).
	raw, _ := json.Marshal(infos[0].Accounts[0])
	if strings.Contains(string(raw), "metadata") || !strings.Contains(string(raw), `"accountLabel"`) || !strings.Contains(string(raw), `"createdAt"`) {
		t.Fatalf("account JSON: %s", raw)
	}
}

func TestBrokerImplicitDefaultMintCacheAndAudit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	// No accounts yet: allowed by the default, but nothing to mint with.
	_, err := h.broker.Credential(ctx, h.req("https://github.com/SnowingFox/ton618.git", grants.ActionWrite))
	if !errors.Is(err, grants.ErrNoAccount) {
		t.Fatalf("before discover: %v", err)
	}
	if _, err := h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub); err != nil {
		t.Fatal(err)
	}

	cred, err := h.broker.Credential(ctx, h.req("https://github.com/SnowingFox/ton618.git", grants.ActionWrite,
		grants.PrincipalRef{Type: grants.PrincipalMachine, ID: "m-unknown"}))
	if err != nil || cred.Username != "x-access-token" || cred.Secret != ghToken || cred.AccountID == "" {
		t.Fatalf("Credential: %+v %v", cred, err)
	}
	// The resource owner's account is picked when it is connected.
	cred2, err := h.broker.Credential(ctx, h.req("acme-bot/infra", grants.ActionRead))
	if err != nil || cred2.Secret != "gho_ACMEbotToken" {
		t.Fatalf("owner account: %+v %v", cred2, err)
	}
	// Cached for 60 s per account+resource+action.
	if _, err := h.broker.Credential(ctx, h.req("repo:SnowingFox/ton618", grants.ActionWrite)); err != nil {
		t.Fatal(err)
	}
	if n := h.gh.calls.Load(); n != 2 {
		t.Fatalf("gh auth token calls = %d, want 2 (third request cached)", n)
	}
	*h.clock = h.clock.Add(61 * time.Second)
	if _, err := h.broker.Credential(ctx, h.req("repo:SnowingFox/ton618", grants.ActionWrite)); err != nil {
		t.Fatal(err)
	}
	if n := h.gh.calls.Load(); n != 3 {
		t.Fatalf("gh auth token calls = %d, want 3 after expiry", n)
	}
	// The default has no admin.
	if _, err := h.broker.Credential(ctx, h.req("repo:SnowingFox/ton618", grants.ActionAdmin)); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("admin via default: %v", err)
	}
	// A non-GitHub resource is refused.
	if _, err := h.broker.Credential(ctx, h.req("https://gitlab.com/a/b", grants.ActionRead)); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("gitlab resource: %v", err)
	}

	audits := h.sink.all()
	var allowed, denied int
	for _, a := range audits {
		if a.Action != "credential.mint" {
			t.Fatalf("unexpected audit action %q", a.Action)
		}
		raw, _ := json.Marshal(a)
		if strings.Contains(string(raw), ghToken) || strings.Contains(string(raw), "gho_ACMEbotToken") {
			t.Fatalf("secret leaked into audit: %s", raw)
		}
		switch a.Outcome {
		case "allowed":
			allowed++
			if !strings.HasPrefix(a.Resource, "github:repo:") || a.Detail["purpose"] != "git-credential" || a.Detail["accountId"] == "" {
				t.Fatalf("allowed audit: %+v", a)
			}
		case "denied":
			denied++
		}
	}
	if allowed != 4 || denied < 3 {
		t.Fatalf("audits allowed=%d denied=%d: %+v", allowed, denied, audits)
	}
	first := audits[1] // the first successful mint (index 0 is the no-account denial)
	if first.ActorKind != "machine" || first.ActorID != "m-unknown" || first.Detail["implicit"] != true {
		t.Fatalf("mint audit principal: %+v", first)
	}
}

func TestBrokerExplicitGrantsAndPrincipals(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if _, err := h.gstore.Discover(ctx, h.ws, grants.ConnectorGitHub); err != nil {
		t.Fatal(err)
	}
	accts, _ := h.gstore.Accounts(ctx, h.ws, grants.ConnectorGitHub)
	var botID string
	for _, a := range accts {
		if a.AccountLabel == "acme-bot" {
			botID = a.ID
		}
	}

	// A project and a machine on it, with a thread running on the machine.
	projectID, machineID, threadID, targetID := "p-"+h.ws, "m-"+h.ws, "t-"+h.ws, "tg-"+h.ws
	mustExec(t, h.store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'node')`, "n-"+h.ws, h.ws)
	mustExec(t, h.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'machine target', 'local')`, targetID, h.ws, "n-"+h.ws)
	mustExec(t, h.store, `INSERT INTO projects (id, workspace_id, name, target_id, cwd) VALUES ($1, $2, 'proj', $3, '/workspace')`, projectID, h.ws, targetID)
	mustExec(t, h.store, `INSERT INTO machines (id, workspace_id, project_id, target_id, name, provider, owner_user_id) VALUES ($1, $2, $3, $4, 'mc', 'docker', 'owner-1')`,
		machineID, h.ws, projectID, targetID)
	mustExec(t, h.store, `INSERT INTO threads (id, workspace_id, project_id, target_id) VALUES ($1, $2, $3, $4)`, threadID, h.ws, projectID, targetID)

	admin := func(in grants.CreateGrantInput) grants.Grant {
		t.Helper()
		g, err := h.gstore.CreateGrant(ctx, h.ws, in, "local_owner", "admin")
		if err != nil {
			t.Fatalf("CreateGrant(%+v): %v", in, err)
		}
		return g
	}
	// Project may read acme/*, the machine may push only to acme/api using acme-bot.
	pg := admin(grants.CreateGrantInput{Connector: "github", PrincipalType: "project", PrincipalID: projectID, Resource: "repo:acme/*", Actions: []grants.Action{"read"}})
	mg := admin(grants.CreateGrantInput{Connector: "github", PrincipalType: "machine", PrincipalID: machineID, Resource: "https://github.com/acme/api.git",
		Actions: []grants.Action{"write"}, AccountID: botID, ExpiresInDays: 7})
	if mg.Resource != "repo:acme/api" || mg.ExpiresAt == nil || mg.AccountID != botID || mg.CreatedBy != "admin" {
		t.Fatalf("machine grant normalized: %+v", mg)
	}

	thread := grants.PrincipalRef{Type: grants.PrincipalThread, ID: threadID}
	// The thread expands to its machine → the machine grant decides: push to acme/api with acme-bot.
	cred, err := h.broker.Credential(ctx, h.req("acme/api", grants.ActionWrite, thread))
	if err != nil || cred.Secret != "gho_ACMEbotToken" {
		t.Fatalf("machine grant push: %+v %v", cred, err)
	}
	// The machine's grants narrow the project's: acme/web is not readable from this machine.
	d, err := h.broker.Explain(ctx, h.req("acme/web", grants.ActionRead, thread))
	if !errors.Is(err, grants.ErrDenied) || d.Principal == nil || d.Principal.Type != grants.PrincipalMachine {
		t.Fatalf("machine narrows: %+v %v", d, err)
	}
	// A thread not on a machine falls to the project grant.
	mustExec(t, h.store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'laptop', 'local')`, targetID+"-2", h.ws, "n-"+h.ws)
	mustExec(t, h.store, `INSERT INTO threads (id, workspace_id, project_id, target_id) VALUES ($1, $2, $3, $4)`, threadID+"-2", h.ws, projectID, targetID+"-2")
	d, err = h.broker.Explain(ctx, h.req("acme/web", grants.ActionRead, grants.PrincipalRef{Type: grants.PrincipalThread, ID: threadID + "-2"}))
	if err != nil || !d.Allowed || d.GrantID != pg.ID {
		t.Fatalf("project grant: %+v %v", d, err)
	}
	// Explicit grants replaced the default: the bare workspace can't reach anything.
	if err := h.broker.Check(ctx, h.req("SnowingFox/ton618", grants.ActionRead)); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("workspace after explicit grants: %v", err)
	}
	// A machine can't claim another machine's thread.
	d, err = h.broker.Explain(ctx, h.req("acme/api", grants.ActionWrite,
		grants.PrincipalRef{Type: grants.PrincipalMachine, ID: "m-other"}, thread))
	if !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("borrowed thread: %+v %v", d, err)
	}
	// Expiry: 8 days later the machine grant lapses and the project grant decides (read only).
	*h.clock = h.clock.Add(8 * 24 * time.Hour)
	if err := h.broker.Check(ctx, h.req("acme/api", grants.ActionWrite, thread)); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("expired machine grant still allows write: %v", err)
	}
	if err := h.broker.Check(ctx, h.req("acme/api", grants.ActionRead, thread)); err != nil {
		t.Fatalf("project read after machine grant expired: %v", err)
	}

	// GitCredential: the node.credential path asks write first, then read.
	res, err := h.broker.GitCredential(ctx, node.NodeIdentity{WorkspaceID: h.ws, MachineID: machineID, NodeID: "machine-" + machineID},
		node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "acme/api.git", ThreadID: threadID})
	if err != nil || res.Username != "x-access-token" || res.Password == "" {
		t.Fatalf("GitCredential read fallback: %+v %v", res, err)
	}
	if _, err := h.broker.GitCredential(ctx, node.NodeIdentity{WorkspaceID: h.ws, MachineID: machineID},
		node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "SnowingFox/ton618.git"}); !errors.Is(err, grants.ErrDenied) {
		t.Fatalf("GitCredential outside grants: %v", err)
	}

	// Validation.
	bad := []grants.CreateGrantInput{
		{Connector: "jira", PrincipalType: "workspace", Actions: []grants.Action{"read"}},
		{Connector: "github", PrincipalType: "robot", Actions: []grants.Action{"read"}},
		{Connector: "github", PrincipalType: "workspace", Actions: nil},
		{Connector: "github", PrincipalType: "workspace", Actions: []grants.Action{"delete"}},
		{Connector: "github", PrincipalType: "workspace", Resource: "https://gitlab.com/a/b", Actions: []grants.Action{"read"}},
		{Connector: "github", PrincipalType: "workspace", PrincipalID: "other-ws", Actions: []grants.Action{"read"}},
		{Connector: "github", PrincipalType: "workspace", AccountID: "nope", Actions: []grants.Action{"read"}},
		{Connector: "github", PrincipalType: "workspace", ExpiresInDays: -1, Actions: []grants.Action{"read"}},
	}
	for _, in := range bad {
		if _, err := h.gstore.CreateGrant(ctx, h.ws, in, "local_owner", "admin"); !errors.Is(err, grants.ErrInvalidGrant) {
			t.Errorf("CreateGrant(%+v) = %v, want ErrInvalidGrant", in, err)
		}
	}
	// Lark grants are accepted before its connector exists.
	lg := admin(grants.CreateGrantInput{Connector: "lark", PrincipalType: "workspace", Resource: "chat:oc_123", Actions: []grants.Action{"read"}})
	list, err := h.gstore.Grants(ctx, h.ws, "")
	if err != nil || len(list) != 3 {
		t.Fatalf("Grants: %d %v", len(list), err)
	}
	if err := h.gstore.DeleteGrant(ctx, h.ws, lg.ID, "local_owner", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := h.gstore.DeleteGrant(ctx, h.ws, lg.ID, "local_owner", "admin"); !errors.Is(err, grants.ErrGrantNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	var auditActions []string
	for _, a := range h.sink.all() {
		if strings.HasPrefix(a.Action, "grant.") {
			auditActions = append(auditActions, a.Action)
		}
	}
	if fmt.Sprint(auditActions) != "[grant.create grant.create grant.create grant.delete]" {
		t.Fatalf("grant audits: %v", auditActions)
	}
}

func TestStoredSecrets(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	ws := newWorkspace(t, store)
	box, err := grants.NewSecretBox([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	gs := grants.NewStore(store, grants.StoreOptions{Secrets: box})
	if without := grants.NewStore(store, grants.StoreOptions{Without: []grants.ConnectorID{grants.ConnectorGitHub}}); !gs.KnownConnector(grants.ConnectorGitHub) ||
		without.KnownConnector(grants.ConnectorGitHub) || !without.KnownConnector(grants.ConnectorLark) {
		t.Error("a server without GitHub still offers its connector, or no other one")
	}
	acct, err := gs.UpsertAccount(ctx, grants.Account{WorkspaceID: ws, Connector: grants.ConnectorLark, AccountLabel: "tenant-1", Source: "app", Status: "connected"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := gs.AccountSecret(ctx, ws, acct.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("no secret yet: %v", err)
	}
	if err := gs.SetAccountSecret(ctx, ws, acct.ID, []byte("app-secret-xyz")); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := store.Pool().QueryRow(ctx, `SELECT secret_enc FROM connector_accounts WHERE id = $1`, acct.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "app-secret-xyz") {
		t.Fatal("secret stored in plaintext")
	}
	got, err := gs.AccountSecret(ctx, ws, acct.ID)
	if err != nil || string(got) != "app-secret-xyz" {
		t.Fatalf("AccountSecret = %q, %v", got, err)
	}
	// Copied to another account's row, the value doesn't open (bound to the account id).
	other, _ := gs.UpsertAccount(ctx, grants.Account{WorkspaceID: ws, Connector: grants.ConnectorLark, AccountLabel: "tenant-2", Source: "app"})
	mustExec(t, store, `UPDATE connector_accounts SET secret_enc = $1 WHERE id = $2`, raw, other.ID)
	if _, err := gs.AccountSecret(ctx, ws, other.ID); !errors.Is(err, grants.ErrSecretCorrupt) {
		t.Fatalf("moved secret: %v", err)
	}
	if err := grants.NewStore(store, grants.StoreOptions{}).SetAccountSecret(ctx, ws, acct.ID, []byte("x")); err == nil {
		t.Fatal("storing without a key must fail")
	}
}

func mustExec(t *testing.T, store *db.DB, sql string, args ...any) {
	t.Helper()
	if _, err := store.Pool().Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// countingGH counts every command run on a fakeGH (auth status, api, token).
type countingGH struct {
	*fakeGH
	execs atomic.Int32
}

func (c *countingGH) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	c.execs.Add(1)
	return c.fakeGH.ExecOnce(ctx, req)
}

// fakeDaemon is a connected (non-embedded) daemon: someone's paired device.
type fakeDaemon struct {
	id  string
	tgt target.ExecutionTarget
}

func (n *fakeDaemon) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: n.id, Status: protocol.NodeStatusOnline}
}
func (n *fakeDaemon) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n *fakeDaemon) ReadFile(context.Context, string) ([]byte, error)          { return nil, nil }
func (n *fakeDaemon) HTTPGetLocal(context.Context, string) ([]byte, int, error) { return nil, 0, nil }
func (n *fakeDaemon) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return nil, nil
}
func (n *fakeDaemon) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}

// TestGitHubHostSourceNeverUsesAnotherTenantsDevice is the TON-119 regression: on a
// multi-tenant server (jwt: hub without a default node, NoHostGitHubResolver) a workspace that
// discovers GitHub accounts or asks for a git credential never reaches the gh login of a
// device that happens to be connected (another tenant's paired Mac): no account, no token,
// and gh never runs there.
func TestGitHubHostSourceNeverUsesAnotherTenantsDevice(t *testing.T) {
	ctx := context.Background()
	victimGH := &countingGH{fakeGH: &fakeGH{status: twoAccountStatus, tokens: map[string]string{"SnowingFox": ghToken, "acme-bot": "gho_ACMEbotToken"}}}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterRuntime(&fakeDaemon{id: "device-victim", tgt: victimGH})

	for _, tc := range []struct {
		name    string
		resolve grants.GitHubTargetResolver
	}{
		// What main.go wires in jwt mode.
		{"jwt resolver", grants.NoHostGitHubResolver},
		// Even the host resolver finds nothing once the hub has no default node.
		{"host resolver on a hub without default node", func() grants.GitHubTargetResolver {
			hub.SetNoDefaultNode(true)
			return grants.HostNodeResolver(hub, "")
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openTestDB(t)
			ws := newWorkspace(t, store)
			gstore := grants.NewStore(store, grants.StoreOptions{})
			broker := grants.NewBroker(gstore, grants.BrokerOptions{})
			broker.RegisterConnector(grants.NewGitHubConnector(tc.resolve))

			accts, err := gstore.Discover(ctx, ws, grants.ConnectorGitHub)
			if err == nil {
				for _, a := range accts {
					if a.Source == grants.SourceGHCLI && a.Status == grants.AccountConnected {
						t.Fatalf("discover found the victim's gh login %q", a.AccountLabel)
					}
				}
			}
			cred, err := broker.Credential(ctx, grants.Request{
				WorkspaceID: ws, Connector: grants.ConnectorGitHub, Resource: "repo:acme/private", Action: grants.ActionRead,
				Principals: []grants.PrincipalRef{{Type: "workspace", ID: ws}}, Purpose: "git-credential",
			})
			if err == nil || cred.Secret != "" {
				t.Fatalf("credential handed out: %+v err=%v", cred, err)
			}
			if n := victimGH.execs.Load(); n != 0 {
				t.Fatalf("gh ran %d times on the victim's device", n)
			}
		})
	}
}
