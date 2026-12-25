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
	registerCommand("sandbox", "Run inside a cloud sandbox (configured from TON618_* environment; never self-updates)", runSandboxMode)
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
		ServerWS:    get("TON618_SERVER_WS"),
		Token:       get("TON618_NODE_TOKEN"),
		NodeID:      get("TON618_NODE_ID"),
		SandboxID:   get("TON618_SANDBOX_ID"),
		RequestID:   get("TON618_REQUEST_ID"),
		WorkspaceID: get("TON618_WORKSPACE_ID"),
		Root:        get("TON618_SANDBOX_ROOT"),
	}
	if env.ServerWS == "" {
		return env, fmt.Errorf("TON618_SERVER_WS is required")
	}
	if env.SandboxID == "" && strings.HasPrefix(env.NodeID, "sandbox-") {
		env.SandboxID = strings.TrimPrefix(env.NodeID, "sandbox-")
	}
	if env.NodeID == "" {
		if env.SandboxID == "" {
			return env, fmt.Errorf("TON618_NODE_ID or TON618_SANDBOX_ID is required")
		}
		env.NodeID = "sandbox-" + env.SandboxID
	}
	if !strings.HasPrefix(env.NodeID, "sandbox-") {
		return env, fmt.Errorf("TON618_NODE_ID %q is not a sandbox node id (sandbox-<id>)", env.NodeID)
	}
	if env.Token == "" {
		return env, fmt.Errorf("TON618_NODE_TOKEN is required (the server issues a scoped sandbox token)")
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
	fs := flag.NewFlagSet("ton618-daemon sandbox", flag.ContinueOnError)
	showVersion := fs.Bool("version", false, "Print the version and exit")
	socketPath := fs.String("socket", "", "Unix socket for local helpers (credential); default: in the home folder")
	var key sandboxKeyFlags
	key.register(fs)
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
	token, err := key.take()
	if err != nil {
		return fatalf("sandbox mode: %v", err)
	}
	logger := newLogger()
	if err := hideProcess(); err != nil { // also with a token from the environment
		logger.Printf("hide this process: %v", err)
	}
	if *socketPath == "" {
		*socketPath = node.DaemonSocketPath() // of the user it is now
	}
	env, err := loadSandboxEnv(func(k string) string {
		if k == "TON618_NODE_TOKEN" && token != "" {
			return token
		}
		return os.Getenv(k)
	})
	if err != nil {
		return fatalf("sandbox mode: %v", err)
	}
	// Agent processes inherit the daemon's environment: they must not see the node token (the
	// daemon keeps it in memory for reconnects) or the request id plumbing.
	_ = os.Unsetenv("TON618_NODE_TOKEN")
	// Belt and braces for TON-198: nothing in this process may start the self-updater.
	_ = os.Setenv(autoUpdateEnv, "0")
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
		Capabilities:    []string{"local", "worktrees", "sandbox", node.CapabilityPTY},
		Metrics:         node.NewCgroupMetrics("", "", root),
		MetricsInterval: 10 * time.Second,
		ReadRoots:       []string{root},
		StreamGrace:     sandboxStreamGrace,
		SleepGap:        3 * time.Second, // a pause; the connection of a shorter one is usually still there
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
