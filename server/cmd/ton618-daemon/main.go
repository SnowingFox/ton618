// Command ton618-daemon is the ton618 edge node: it dials a ton618-server's /ws/nodes and
// runs commands, streams and git operations there on the server's behalf.
//
//	ton618-daemon [flags]          desktop app edge node (daemon mode)
//	ton618-daemon machine          inside a cloud machine container (env-driven)
//	ton618-daemon pair --server …  pair a computer or pool host, install the background service
//	ton618-daemon status|start|stop|restart|uninstall|logs   manage that service
//	ton618-daemon run              run with the saved pairing in this terminal
//	ton618-daemon credential get   git credential helper (machine mode)
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// version is set at build time: -ldflags "-X main.version=<v>".
var version = "dev"

func versionString() string { return version }

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdout, os.Stderr))
}

func newLogger() *log.Logger {
	return log.New(os.Stderr, "[ton618-daemon] ", log.LstdFlags)
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// runDaemonMode is the original flag-only invocation used by the desktop app.
func runDaemonMode(args []string) int {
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

	fs := flag.NewFlagSet("ton618-daemon", flag.ContinueOnError)
	serverURL := fs.String("server", defaultServer, "WebSocket endpoint of ton618-server (/ws/nodes)")
	name := fs.String("name", defaultName, "Display name for this edge node")
	nodeID := fs.String("id", os.Getenv("TON618_NODE_ID"), "Stable node identifier (defaults to hostname-derived ID)")
	workspaceID := fs.String("workspace", envOrDefault("TON618_WORKSPACE_ID", "default"), "Workspace ID to register under")
	token := fs.String("token", os.Getenv("TON618_NODE_TOKEN"), "Node token (also TON618_NODE_TOKEN)")
	kindFlag := fs.String("kind", envOrDefault("TON618_NODE_KIND", "daemon"), "Node kind (daemon|device)")
	sshControlDir := fs.String("ssh-control-dir", config.DefaultSSHControlDir(), "Short directory for OpenSSH ControlMaster sockets")
	worktreeRoot := fs.String("worktree-root", config.ExpandHome("~/.ton618/worktrees"), "Root directory for git worktrees")
	showVersion := fs.Bool("version", false, "Print the version and exit")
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

	logger := newLogger()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL:   *serverURL,
		NodeID:        *nodeID,
		WorkspaceID:   *workspaceID,
		Name:          *name,
		SSHControlDir: *sshControlDir,
		WorktreeRoot:  *worktreeRoot,
		Logger:        logger,
		Token:         daemonToken(*token, *serverURL),
		Kind:          *kindFlag,
		Version:       version,
		RunsAs:        envOrDefault("TON618_RUNS_AS", "desktop"),
		UpdateMode:    string(modeDesktop), // the desktop app ships and updates this binary
		Metrics:       node.NewHostMetrics("", ""),
		StreamGrace:   deviceStreamGrace(logger),
		SleepGap:      5 * time.Second,
		ProbeInterval: 30 * time.Second,
	})

	ctx, stop := signalContext()
	defer stop()

	logger.Printf("starting edge daemon (name=%s server=%s)", *name, *serverURL)
	if err := client.RunWithReconnect(ctx); err != nil && ctx.Err() == nil {
		logger.Printf("daemon exited with error: %v", err)
		return 1
	}
	logger.Printf("daemon stopped cleanly")
	return 0
}

func envOrDefault(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

// daemonToken is the node token, else (the desktop app's daemon dialing a server on this
// computer) the local owner secret from TON618_LOCAL_SECRET_FILE / ~/.ton618/local-secret, so it
// registers when the server only trusts that secret (TON618_LOCAL_TRUST=secret).
func daemonToken(flagToken, serverURL string) string {
	if tok := strings.TrimSpace(flagToken); tok != "" {
		return tok
	}
	u, err := url.Parse(strings.TrimSpace(serverURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return "" // never send the owner secret off this computer
	}
	raw, err := os.ReadFile(config.DefaultLocalSecretFile(os.Getenv))
	if err != nil {
		return ""
	}
	if s := strings.TrimSpace(string(raw)); strings.HasPrefix(s, "ton_ls_") {
		return s
	}
	return ""
}
