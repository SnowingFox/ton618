package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// Sandbox mode (TON-203): the daemon inside a cloud sandbox. The server starts it after every
// create or resume (docs/cloud/CONTRACT.md "Injection", step 1) with a scoped node token bound
// to that sandbox. A sandbox is disposable and stateless: the daemon never self-updates (the
// template pins its binary) and keeps no pairing state on disk.

const (
	sandboxWorkspace    = "/workspace"
	sandboxWorktreeRoot = "/workspace/.ton618/worktrees"
	// sandboxStreamGrace keeps turn processes alive across a brief server disconnect (and the
	// few seconds a memory resume takes to reconnect).
	sandboxStreamGrace = 90 * time.Second
)

func init() {
	registerCommand("sandbox", "Run inside a cloud sandbox (configured from GALAXIA_* environment; never self-updates)", runSandboxMode)
}

// sandboxEnv is sandbox mode's configuration, set by the server through the provider's exec.
type sandboxEnv struct {
	ServerWS    string
	Token       string
	NodeID      string
	SandboxID   string
	RequestID   string
	WorkspaceID string
	Root        string // the sandbox's workspace root (/workspace; a temp dir for the local fake)
}

func loadSandboxEnv(getenv func(string) string) (sandboxEnv, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	env := sandboxEnv{
		ServerWS:    get("GALAXIA_SERVER_WS"),
		Token:       get("GALAXIA_NODE_TOKEN"),
		NodeID:      get("GALAXIA_NODE_ID"),
		SandboxID:   get("GALAXIA_SANDBOX_ID"),
		RequestID:   get("GALAXIA_REQUEST_ID"),
		WorkspaceID: get("GALAXIA_WORKSPACE_ID"),
		Root:        get("GALAXIA_SANDBOX_ROOT"),
	}
	if env.ServerWS == "" {
		return env, fmt.Errorf("GALAXIA_SERVER_WS is required")
	}
	if env.SandboxID == "" && strings.HasPrefix(env.NodeID, "sandbox-") {
		env.SandboxID = strings.TrimPrefix(env.NodeID, "sandbox-")
	}
	if env.NodeID == "" {
		if env.SandboxID == "" {
			return env, fmt.Errorf("GALAXIA_NODE_ID or GALAXIA_SANDBOX_ID is required")
		}
		env.NodeID = "sandbox-" + env.SandboxID
	}
	if !strings.HasPrefix(env.NodeID, "sandbox-") {
		return env, fmt.Errorf("GALAXIA_NODE_ID %q is not a sandbox node id (sandbox-<id>)", env.NodeID)
	}
	if env.Token == "" {
		return env, fmt.Errorf("GALAXIA_NODE_TOKEN is required (the server issues a scoped sandbox token)")
	}
	if env.WorkspaceID == "" {
		env.WorkspaceID = "default"
	}
	if env.Root == "" {
		env.Root = sandboxWorkspace
	}
	return env, nil
}

// sandboxSelfUpdates is always false: a sandbox daemon gets its binary from the template or the
// bootstrap, and a sandbox lives minutes to hours. TON-198's updater runs only for paired
// devices (pair/run), never here.
func sandboxSelfUpdates() bool { return false }

func runSandboxMode(args []string) int {
	fs := flag.NewFlagSet("galaxia-daemon sandbox", flag.ContinueOnError)
	showVersion := fs.Bool("version", false, "Print the version and exit")
	socketPath := fs.String("socket", node.DaemonSocketPath(), "Unix socket for local helpers (credential)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Println(versionString())
		return 0
	}
	env, err := loadSandboxEnv(os.Getenv)
	if err != nil {
		return fatalf("sandbox mode: %v", err)
	}
	// Agent processes inherit the daemon's environment: they must not see the node token (the
	// daemon keeps it in memory for reconnects) or the request id plumbing.
	_ = os.Unsetenv("GALAXIA_NODE_TOKEN")
	_ = os.Unsetenv("TON618_NODE_TOKEN") // the pre-rename name (TON-187) a server may still send
	// Belt and braces for TON-198: nothing in this process may start the self-updater.
	_ = os.Setenv(autoUpdateEnv, "0")
	logger := newLogger()
	root := env.Root
	var client *node.DaemonClient
	client = node.NewDaemonClient(node.DaemonConfig{
		OnConnected:     func(ctx context.Context) { refreshGitIdentity(client, logger.Printf)(ctx) },
		ServerWSURL:     env.ServerWS,
		NodeID:          env.NodeID,
		WorkspaceID:     env.WorkspaceID,
		Name:            "Cloud sandbox",
		SSHControlDir:   config.DefaultSSHControlDir(),
		WorktreeRoot:    strings.Replace(sandboxWorktreeRoot, sandboxWorkspace, root, 1),
		Logger:          logger,
		Token:           env.Token,
		Kind:            "sandbox",
		MachineID:       env.SandboxID,
		Version:         version,
		Capabilities:    []string{"local", "worktrees", "sandbox"},
		Metrics:         node.NewCgroupMetrics("", "", root),
		MetricsInterval: 10 * time.Second,
		ReadRoots:       []string{root},
		StreamGrace:     sandboxStreamGrace,
	})

	ctx, stop := signalContext()
	defer stop()
	go func() {
		if err := node.ServeDaemonSocketHandlers(ctx, *socketPath, node.DaemonSocketHandlers{
			Credential: client.RequestCredential, GitIdentity: client.RequestGitIdentity,
		}); err != nil {
			logger.Printf("credential socket disabled: %v", err)
		}
	}()
	logger.Printf("starting sandbox daemon %s (sandbox=%s request_id=%s server=%s)", version, env.SandboxID, env.RequestID, env.ServerWS)
	if err := client.RunWithReconnect(ctx); err != nil && ctx.Err() == nil {
		logger.Printf("sandbox daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("sandbox daemon stopped cleanly")
	return 0
}
