package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

func main() {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	defaultServer := os.Getenv("TON618_SERVER_WS")
	if defaultServer == "" {
		defaultServer = "ws://127.0.0.1:8618/ws/nodes"
	}
	defaultName := os.Getenv("TON618_NODE_NAME")
	if defaultName == "" {
		defaultName = hostname
	}
	defaultID := os.Getenv("TON618_NODE_ID")

	serverURL := flag.String("server", defaultServer, "WebSocket endpoint of ton618-server (/ws/nodes)")
	name := flag.String("name", defaultName, "Display name for this edge node")
	nodeID := flag.String("id", defaultID, "Stable node identifier (defaults to hostname-derived ID)")
	workspaceID := flag.String("workspace", "default", "Workspace ID to register under")
	sshControlDir := flag.String("ssh-control-dir", config.DefaultSSHControlDir(), "Short directory for OpenSSH ControlMaster sockets")
	worktreeRoot := flag.String("worktree-root", config.ExpandHome("~/.ton618/worktrees"), "Root directory for git worktrees")
	flag.Parse()

	logger := log.New(os.Stderr, "[ton618-daemon] ", log.LstdFlags)
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:   *serverURL,
		NodeID:        *nodeID,
		WorkspaceID:   *workspaceID,
		Name:          *name,
		SSHControlDir: *sshControlDir,
		WorktreeRoot:  *worktreeRoot,
		Logger:        logger,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Printf("starting edge daemon (name=%s server=%s)", *name, *serverURL)
	if err := client.RunWithReconnect(ctx); err != nil && ctx.Err() == nil {
		logger.Fatalf("daemon exited with error: %v", err)
	}
	logger.Printf("daemon stopped cleanly")
}
