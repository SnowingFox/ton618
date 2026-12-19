package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

const (
	machineWorkspace    = "/workspace"
	machineWorktreeRoot = "/workspace/.ton618/worktrees"
	// machineStreamGrace keeps a turn's processes alive across a brief server disconnect.
	machineStreamGrace = 60 * time.Second
)

// machineEnv is machine mode's configuration, read from the container environment the docker
// / cloudflare provider sets.
type machineEnv struct {
	ServerWS    string
	Token       string
	NodeID      string
	MachineID   string
	Generation  int64
	WorkspaceID string
	Name        string
}

func loadMachineEnv(getenv func(string) string) (machineEnv, error) {
	env := machineEnv{
		ServerWS:    strings.TrimSpace(getenv("GALAXIA_SERVER_WS")),
		Token:       strings.TrimSpace(getenv("GALAXIA_NODE_TOKEN")),
		NodeID:      strings.TrimSpace(getenv("GALAXIA_NODE_ID")),
		MachineID:   strings.TrimSpace(getenv("GALAXIA_MACHINE_ID")),
		WorkspaceID: strings.TrimSpace(getenv("GALAXIA_WORKSPACE_ID")),
		Name:        strings.TrimSpace(getenv("GALAXIA_NODE_NAME")),
	}
	if env.ServerWS == "" {
		return env, fmt.Errorf("GALAXIA_SERVER_WS is required (e.g. wss://galaxia.example.com/ws/nodes)")
	}
	if raw := strings.TrimSpace(getenv("GALAXIA_MACHINE_GENERATION")); raw != "" {
		g, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return env, fmt.Errorf("GALAXIA_MACHINE_GENERATION %q is not an integer", raw)
		}
		env.Generation = g
	}
	if env.MachineID == "" && strings.HasPrefix(env.NodeID, "machine-") {
		env.MachineID = strings.TrimPrefix(env.NodeID, "machine-")
	}
	if env.NodeID == "" {
		if env.MachineID == "" {
			return env, fmt.Errorf("GALAXIA_NODE_ID or GALAXIA_MACHINE_ID is required")
		}
		env.NodeID = "machine-" + env.MachineID
	}
	if env.WorkspaceID == "" {
		env.WorkspaceID = "default"
	}
	if env.Name == "" {
		env.Name = env.NodeID
	}
	return env, nil
}

// runMachineMode runs inside a cloud machine: it registers as node machine-<id> with its node
// token, reports cgroup metrics, serves read_file_abs under /workspace, keeps streams alive
// through short disconnects and answers the git credential helper on the daemon socket.
func runMachineMode(args []string) int {
	fs := flag.NewFlagSet("galaxia-daemon machine", flag.ContinueOnError)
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

	env, err := loadMachineEnv(os.Getenv)
	if err != nil {
		return fatalf("machine mode: %v", err)
	}
	// W14: agent processes the daemon starts inherit its environment; they must not see the
	// node token (the daemon keeps it in memory for reconnects).
	_ = os.Unsetenv("GALAXIA_NODE_TOKEN")
	_ = os.Unsetenv("TON618_NODE_TOKEN") // the pre-rename name (TON-187) a server may still send
	logger := newLogger()
	var client *node.DaemonClient
	client = node.NewDaemonClient(node.DaemonConfig{
		// W14: set the git commit identity on every (re)registration.
		OnConnected:     func(ctx context.Context) { refreshGitIdentity(client, logger.Printf)(ctx) },
		ServerWSURL:     env.ServerWS,
		NodeID:          env.NodeID,
		WorkspaceID:     env.WorkspaceID,
		Name:            env.Name,
		SSHControlDir:   config.DefaultSSHControlDir(),
		WorktreeRoot:    machineWorktreeRoot,
		Logger:          logger,
		Token:           env.Token,
		Kind:            "machine",
		MachineID:       env.MachineID,
		Generation:      env.Generation,
		Version:         version,
		Capabilities:    []string{"local", "worktrees", "machine"},
		Metrics:         node.NewCgroupMetrics("", "", machineWorkspace),
		MetricsInterval: 5 * time.Second,
		ReadRoots:       []string{machineWorkspace},
		StreamGrace:     machineStreamGrace,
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

	logger.Printf("starting machine daemon %s (machine=%s generation=%d server=%s)", version, env.MachineID, env.Generation, env.ServerWS)
	if err := client.RunWithReconnect(ctx); err != nil && ctx.Err() == nil {
		logger.Printf("machine daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("machine daemon stopped cleanly")
	return 0
}
