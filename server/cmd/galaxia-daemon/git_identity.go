package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// identitySourceKey marks git identity values galaxia wrote, so they are the only ones it
// ever removes.
const identitySourceKey = "ton618.identity-source"

func init() {
	registerCommand("git-identity", "Set git user.name/user.email to the GitHub account the server picks (--thread <id>)", runGitIdentity)
}

// runGitIdentity asks the running machine daemon (socket) for the commit identity and writes
// it to the global git config. Exit 0 also when no identity applies (it then removes only
// values an earlier run set).
func runGitIdentity(args []string) int {
	fs := flag.NewFlagSet("galaxia-daemon git-identity", flag.ContinueOnError)
	thread := fs.String("thread", os.Getenv("GALAXIA_THREAD_ID"), "thread whose creator the commits belong to")
	repo := fs.String("repo", "", "owner/name the identity is for (optional)")
	socket := fs.String("socket", node.DaemonSocketPath(), "machine daemon socket")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ident, err := node.RequestGitIdentityViaSocket(ctx, *socket, node.GitIdentityRequestPayload{ThreadID: strings.TrimSpace(*thread), Repo: *repo})
	if err != nil {
		fmt.Fprintf(os.Stderr, "galaxia: git identity: %v\n", err)
		return 1
	}
	msg, err := applyGitIdentity(ctx, execGitConfig, ident)
	if err != nil {
		fmt.Fprintf(os.Stderr, "galaxia: git identity: %v\n", err)
		return 1
	}
	fmt.Fprintln(os.Stdout, msg)
	return 0
}

// gitConfigFunc runs `git config --global <args>` and returns stdout and the exit code.
type gitConfigFunc func(ctx context.Context, args ...string) (string, int, error)

func execGitConfig(ctx context.Context, args ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"config", "--global"}, args...)...)
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode(), nil
	}
	if err != nil {
		return "", -1, err
	}
	return string(out), 0, nil
}

// applyGitIdentity writes user.name/user.email (and the galaxia marker) for ident, or, when
// ident is empty, unsets them only if the marker shows galaxia set them. A user's own git
// identity (no marker) is never overwritten or removed.
func applyGitIdentity(ctx context.Context, git gitConfigFunc, ident node.GitIdentityPayload) (string, error) {
	marker, _, err := git(ctx, "--get", identitySourceKey)
	if err != nil {
		return "", err
	}
	marker = strings.TrimSpace(marker)
	if ident.Name == "" || ident.Email == "" {
		if marker == "" {
			return "no GitHub identity (" + firstNonEmptyStr(ident.Reason, "none applies") + "); git config left as is", nil
		}
		for _, k := range []string{"user.name", "user.email", identitySourceKey} {
			if _, code, err := git(ctx, "--unset-all", k); err != nil {
				return "", err
			} else if code != 0 && code != 5 {
				return "", fmt.Errorf("git config --unset-all %s exited %d", k, code)
			}
		}
		return "no GitHub identity (" + firstNonEmptyStr(ident.Reason, "none applies") + "); removed the identity galaxia set earlier", nil
	}
	if marker == "" {
		if name, _, _ := git(ctx, "--get", "user.name"); strings.TrimSpace(name) != "" {
			return "git user.name is set by the user (" + strings.TrimSpace(name) + "); left as is", nil
		}
	}
	for _, kv := range [][2]string{{"user.name", ident.Name}, {"user.email", ident.Email}, {identitySourceKey, "github:" + ident.Login}} {
		// The values come from the server (a GitHub display name); one with a newline would add
		// a second config line, so it is refused. "--" keeps a value from being read as an option.
		if strings.ContainsAny(kv[1], "\r\n\x00") {
			return "", fmt.Errorf("git identity %s contains control characters", kv[0])
		}
		if _, code, err := git(ctx, "--", kv[0], kv[1]); err != nil {
			return "", err
		} else if code != 0 {
			return "", fmt.Errorf("git config %s exited %d", kv[0], code)
		}
	}
	return fmt.Sprintf("git identity: %s <%s> (%s)", ident.Name, ident.Email, firstNonEmptyStr(ident.Source, "github")), nil
}

// refreshGitIdentity is the machine daemon's OnConnected hook: set the identity for the
// machine (no thread) right after it registers. Best effort, never fatal.
func refreshGitIdentity(client *node.DaemonClient, logf func(string, ...any)) func(ctx context.Context) {
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		ident, err := client.RequestGitIdentity(ctx, node.GitIdentityRequestPayload{})
		if err != nil {
			logf("git identity: %v", err)
			return
		}
		msg, err := applyGitIdentity(ctx, execGitConfig, ident)
		if err != nil {
			logf("git identity: %v", err)
			return
		}
		logf("%s", msg)
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
