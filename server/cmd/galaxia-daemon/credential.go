package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// runCredential is a git credential helper (`git config credential.helper
// "/opt/ton618/bin/galaxia-daemon credential"`). `get` asks the running machine daemon over its
// unix socket, which forwards a node.credential frame to the server's grant broker; the
// machine itself never stores a GitHub token. `store` and `erase` are no-ops.
func runCredential(args []string) int {
	return credentialMain(args, os.Stdin, os.Stdout, os.Stderr, node.DaemonSocketPath(), os.Getenv("GALAXIA_THREAD_ID"))
}

func credentialMain(args []string, stdin io.Reader, stdout, stderr io.Writer, socketPath, threadID string) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: galaxia-daemon credential get|store|erase")
		return 2
	}
	switch args[0] {
	case "store", "erase":
		_, _ = io.Copy(io.Discard, stdin)
		return 0
	case "get":
	default:
		fmt.Fprintf(stderr, "galaxia-daemon credential: unknown operation %q\n", args[0])
		return 2
	}

	in, err := node.ParseGitCredential(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "galaxia: %v\n", err)
		return 1
	}
	if in.Protocol != "https" || in.Host == "" {
		// Only https remotes go through the broker; let git try other helpers.
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cred, err := node.RequestCredentialViaSocket(ctx, socketPath, node.CredentialRequestPayload{
		Protocol: in.Protocol,
		Host:     in.Host,
		Path:     in.Path,
		Purpose:  "git-credential",
		ThreadID: strings.TrimSpace(threadID),
		Action:   gitOperationAction("/proc", os.Getppid()),
	})
	if err != nil {
		fmt.Fprintf(stderr, "galaxia: no credential for %s/%s: %v\n", in.Host, in.Path, err)
		return 1
	}
	_, _ = io.WriteString(stdout, node.FormatGitCredential(cred))
	return 0
}
