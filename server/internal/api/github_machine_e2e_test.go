package api

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TestGitHubMachineE2E runs a real machine container (image $TON618_W14_IMAGE, default
// ton618/machine:w14) against this server stack with the host's gh login as the only GitHub
// account, then inside the container as `user`, with no token anywhere on the machine:
// git identity, clone, gh api user, gh pr list, and (TON618_GITHUB_E2E_PUSH=1) a commit
// pushed to a new test branch of SnowingFox/ton618 through the credential helper.
//
//	TON618_GITHUB_E2E=1 TON618_TEST_DATABASE_URL=…/ton618_test_x go test ./internal/api -run TestGitHubMachineE2E -v
func TestGitHubMachineE2E(t *testing.T) {
	if os.Getenv("TON618_GITHUB_E2E") != "1" {
		t.Skip("set TON618_GITHUB_E2E=1 (needs docker, the host's gh login and network)")
	}
	image := os.Getenv("TON618_W14_IMAGE")
	if image == "" {
		image = "ton618/machine:w14"
	}
	store := openAPITestDB(t)
	ctx := context.Background()

	cfg := config.Config{AuthMode: "local", Addr: "127.0.0.1:0"}
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	hub := realtime.NewHub(store)
	t.Cleanup(hub.Close)
	nodeHub := node.NewNodeHub(db.DefaultWorkspaceID, func(protocol.NodeInfo) {})
	nodeHub.SetAuthenticator(authSvc.NodeAuthenticator())
	// The embedded node is this computer: its gh login is the GitHub account.
	nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode("local-node-w14e2e", db.DefaultWorkspaceID, t.TempDir(), t.TempDir()))

	gstore := grants.NewStore(store, grants.StoreOptions{})
	broker := grants.NewBroker(gstore, grants.BrokerOptions{})
	conn := grants.NewGitHubConnector(grants.HostNodeResolver(nodeHub, ""))
	conn.SetGitHubApp(githubapp.BrokerSource{P: githubapp.New(githubapp.Options{DB: store})}) // no app registered: falls back
	broker.RegisterConnector(conn)

	ws := "w14e2e-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: ws, Slug: ws, Name: ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws) })
	accts, err := gstore.Discover(ctx, ws, grants.ConnectorGitHub)
	if err != nil {
		t.Fatalf("discover the host gh login: %v", err)
	}
	for _, a := range accts {
		t.Logf("github account %s (%s, %s) githubId=%v", a.AccountLabel, a.Source, a.Status, a.Metadata["githubId"])
	}

	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kv.NewMemory(), RealtimeHub: hub, NodeHub: nodeHub,
		Grants: broker, GrantStore: gstore})
	nodeHub.SetFrameHandler(srv.HandleNodeFrame)
	port := serveOnLoopback(t, srv.MachineHandler(srv.Router()))

	machineID := "w14e2e-" + uuid.NewString()[:8]
	nodeID := machines.NodeIDFor(machineID)
	tok, err := authSvc.IssueNodeToken(ctx, ws, nodeID, "machine", machineID, 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	name := "ton618-w14-e2e-" + uuid.NewString()[:6]
	out, err := exec.Command("docker", "run", "-d", "--name", name, "--label", "ton618.test=w14", "--memory", "512m",
		"--add-host", "host.docker.internal:host-gateway",
		"-e", fmt.Sprintf("TON618_SERVER_WS=ws://host.docker.internal:%d/ws/nodes", port),
		"-e", "TON618_NODE_TOKEN="+tok, "-e", "TON618_NODE_ID="+nodeID, "-e", "TON618_MACHINE_ID="+machineID,
		"-e", "TON618_WORKSPACE_ID="+ws, "-e", "TON618_MACHINE_GENERATION=1",
		image).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "30", name).CombinedOutput()
			t.Logf("container logs:\n%s", logs)
		}
		_ = exec.Command("docker", "rm", "-f", "-v", name).Run()
	})

	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, ok := nodeHub.Identity(nodeID); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the machine daemon never registered")
		}
		time.Sleep(500 * time.Millisecond)
	}

	// Commands run like an agent's: through the machine daemon (as `user`, login shell).
	rt, ok := nodeHub.GetNode(nodeID)
	if !ok {
		t.Fatal("machine node not found")
	}
	mtgt, err := rt.Target(protocol.ExecutionTarget{ID: "w14e2e", NodeID: nodeID, Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	sh := func(script string) string {
		t.Helper()
		res, err := mtgt.ExecOnce(ctx, target.ExecRequest{Command: "bash", Args: []string{"-lc", script}, Cwd: "/workspace", Timeout: 2 * time.Minute})
		if err != nil {
			t.Fatalf("%s: %v", script, err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("%s: exit %d\n%s%s", script, res.ExitCode, res.Stdout, res.Stderr)
		}
		return strings.TrimSpace(res.Stdout + res.Stderr)
	}
	// The identity is set on registration (OnConnected); give it a moment.
	var ident string
	for i := 0; i < 20; i++ {
		ident = sh(`echo "$(git config --global user.name) <$(git config --global user.email)> $(git config --global ton618.identity-source)"`)
		if !strings.HasPrefix(ident, " <") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Logf("identity after register: %s", ident)
	if ident != "SnowingFox <26035718+SnowingFox@users.noreply.github.com> github:SnowingFox" {
		t.Fatalf("identity = %q", ident)
	}
	t.Logf("git-identity command: %s", sh(`ton618-daemon git-identity`))

	t.Logf("clone: %s", sh(`git clone -q --depth 5 https://github.com/SnowingFox/ton618 && cd ton618 && git log -1 --format='HEAD %h %s' && git remote get-url origin`))
	t.Logf("ls-remote: %s", sh(`cd ton618 && git ls-remote origin HEAD`))
	t.Logf("gh api user: %s", sh(`cd ton618 && gh api user --jq .login`))
	t.Logf("gh pr list: %s", sh(`gh pr list -R SnowingFox/ton618 --limit 1 --state all`))
	leaks := sh(`env | grep -iE 'token|gh[pousr]_' || echo NONE; grep -rIlE 'gh[pousr]_[A-Za-z0-9]{20,}' ~ /workspace /tmp /var/lib/ton618 2>/dev/null || echo NO_FILES`)
	t.Logf("token scan (agent env + files): %s", leaks)
	if leaks != "NONE\nNO_FILES" {
		t.Fatalf("a token is visible to agents on the machine:\n%s", leaks)
	}
	// No GitHub token anywhere in the container's configured environment either.
	cfgEnv, _ := exec.Command("docker", "exec", name, "sh", "-c", `env | grep -E '^(GH_TOKEN|GITHUB_TOKEN)=|gh[pousr]_' || echo NONE`).CombinedOutput()
	t.Logf("GitHub token scan (container env): %s", strings.TrimSpace(string(cfgEnv)))
	if strings.TrimSpace(string(cfgEnv)) != "NONE" {
		t.Fatalf("a GitHub token is in the container env: %s", cfgEnv)
	}

	if os.Getenv("TON618_GITHUB_E2E_PUSH") != "1" {
		return
	}
	branch := "test/machines-identity-" + time.Now().UTC().Format("20060102-1504")
	push := sh(fmt.Sprintf(`cd ton618 && git switch -q -c %[1]s && mkdir -p docs/machines && printf '# Machine identity check\n\nCommitted from a ton618 cloud machine (W14) at %[2]s.\n' > docs/machines/identity-check.md && git add docs/machines/identity-check.md && git commit -q -m 'test(machines): identity check from a cloud machine' -m 'Co-Authored-By: Ton618 <noreply@ton618.dev>' && git push -q -u origin %[1]s 2>&1 && git log -1 --format='%%h %%an <%%ae>' && git remote get-url origin`, branch, time.Now().UTC().Format(time.RFC3339)))
	t.Logf("push %s: %s", branch, push)
	if strings.Contains(push, "@github.com") {
		t.Fatalf("credentials in the remote URL: %s", push)
	}
	t.Logf("BRANCH https://github.com/SnowingFox/ton618/tree/%s", branch)
	t.Logf("token scan after push: %s", sh(`env | grep -iE 'token|gh[pousr]_' || echo NONE; grep -rIlE 'gh[pousr]_[A-Za-z0-9]{20,}' ~ /workspace 2>/dev/null || echo NO_FILES`))
}
