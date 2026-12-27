package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// realGHEnv names the real gh binary for the shim (default: the first `gh` on PATH that is
// not the shim itself).
const realGHEnv = "TON618_REAL_GH"

func init() {
	registerCommand("gh-token", "Print a short-lived GitHub token for one repo (--repo owner/name [--write]); used by the gh shim", runGHToken)
	registerCommand("gh", "gh CLI shim: runs the real gh with a short-lived token for the current repo (never stored)", runGHShim)
}

// runGHToken prints a brokered token for one repository. It exists for scripts; the gh shim
// calls the daemon in-process instead, so the token never passes through a pipe.
func runGHToken(args []string) int {
	repo, write := "", false
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--write":
			write = true
		case a == "--repo" || a == "-R":
			if i+1 < len(args) {
				repo = args[i+1]
				i++
			}
		case strings.HasPrefix(a, "--repo="):
			repo = strings.TrimPrefix(a, "--repo=")
		}
	}
	if repo == "" {
		repo = repoFromGitRemote("")
	}
	ownerRepo := normalizeRepoArg(repo)
	if ownerRepo == "" {
		fmt.Fprintln(os.Stderr, "usage: ton618-daemon gh-token --repo owner/name [--write]   (or run inside a github.com checkout)")
		return 2
	}
	cred, err := brokerGitHubToken(ownerRepo, write)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ton618: no GitHub token for %s: %v\n", ownerRepo, err)
		return 1
	}
	fmt.Fprintln(os.Stdout, cred.Password)
	return 0
}

func brokerGitHubToken(ownerRepo string, write bool) (node.CredentialResultPayload, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	action := "read"
	if write {
		action = "write"
	}
	return node.RequestCredentialViaSocket(ctx, node.DaemonSocketPath(), node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: ownerRepo, Purpose: "gh-api",
		ThreadID: strings.TrimSpace(os.Getenv("TON618_THREAD_ID")), Action: action,
	})
}

// runGHShim execs the real gh with GH_TOKEN for the repository the command is about: -R/--repo
// when given, else the github.com `origin` of the current checkout. The token lives only in
// the exec'd process's environment. With no repository (e.g. `gh api user` outside a
// checkout) the shim uses $TON618_GH_DEFAULT_REPO, else runs gh without a token.
func runGHShim(args []string) int {
	real, err := findRealGH()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ton618 gh shim: %v\n", err)
		return 127
	}
	env := os.Environ()
	if !hasEnv(env, "GH_TOKEN") && !hasEnv(env, "GITHUB_TOKEN") && !ghNeedsNoToken(args) {
		repo := repoFromGHArgs(args)
		if repo == "" {
			repo = repoFromGitRemote("")
		}
		if repo == "" {
			repo = normalizeRepoArg(os.Getenv("TON618_GH_DEFAULT_REPO"))
		}
		if repo != "" {
			cred, err := brokerGitHubToken(repo, ghWrites(args))
			if err != nil {
				fmt.Fprintf(os.Stderr, "ton618: no GitHub token for %s: %v\n", repo, err)
			} else {
				env = append(env, "GH_TOKEN="+cred.Password, "GH_PROMPT_DISABLED=1")
			}
		}
	}
	if err := syscall.Exec(real, append([]string{"gh"}, args...), env); err != nil {
		fmt.Fprintf(os.Stderr, "ton618 gh shim: exec %s: %v\n", real, err)
		return 126
	}
	return 0
}

func hasEnv(env []string, key string) bool {
	for _, e := range env {
		if strings.HasPrefix(e, key+"=") && len(e) > len(key)+1 {
			return true
		}
	}
	return false
}

// ghNeedsNoToken: local-only subcommands (help, version, completion, auth status/logout).
func ghNeedsNoToken(args []string) bool {
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "help", "version", "--version", "-v", "--help", "-h", "completion", "alias", "config", "extension":
		return true
	case "auth":
		return len(args) < 2 || args[1] != "token"
	}
	return false
}

// ghWrites guesses whether a gh command changes GitHub (then the write token is asked for,
// attributed to the thread's creator when they signed in).
func ghWrites(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "api" {
		for i := 1; i < len(args); i++ {
			a := args[i]
			if a == "-X" || a == "--method" {
				if i+1 < len(args) && !strings.EqualFold(args[i+1], "GET") {
					return true
				}
			}
			if strings.HasPrefix(a, "--method=") && !strings.EqualFold(strings.TrimPrefix(a, "--method="), "GET") {
				return true
			}
			if a == "-f" || a == "-F" || a == "--field" || a == "--raw-field" || a == "--input" {
				return true
			}
		}
		return false
	}
	if len(args) < 2 {
		return false
	}
	switch args[1] {
	case "list", "view", "status", "diff", "checks", "browse", "download", "watch":
		return false
	}
	return true
}

// repoFromGHArgs returns owner/name from -R/--repo (or a `repos/owner/name/...` api path).
func repoFromGHArgs(args []string) string {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case (a == "-R" || a == "--repo") && i+1 < len(args):
			return normalizeRepoArg(args[i+1])
		case strings.HasPrefix(a, "--repo="):
			return normalizeRepoArg(strings.TrimPrefix(a, "--repo="))
		case strings.HasPrefix(a, "-R") && len(a) > 2:
			return normalizeRepoArg(a[2:])
		}
	}
	if len(args) > 1 && args[0] == "api" {
		for _, a := range args[1:] {
			p := strings.TrimPrefix(a, "/")
			if strings.HasPrefix(p, "repos/") {
				parts := strings.SplitN(strings.TrimPrefix(p, "repos/"), "/", 3)
				if len(parts) >= 2 {
					return normalizeRepoArg(parts[0] + "/" + parts[1])
				}
			}
		}
	}
	return ""
}

// normalizeRepoArg accepts owner/name, github.com/owner/name and GitHub URLs.
func normalizeRepoArg(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if r := node.RepoFromRemoteURL(s); r != "" {
		return r
	}
	s = strings.TrimPrefix(s, "github.com/")
	if strings.Count(s, "/") != 1 {
		return ""
	}
	return node.RepoFromCredentialPath(s)
}

// repoFromGitRemote returns owner/name of the github.com `origin` of the checkout at dir.
func repoFromGitRemote(dir string) string {
	cmd := exec.Command("sh", "-c", target.RemoteAddressShellFn+"remote_address . origin")
	cmd.Dir = dir
	cmd.Stderr = io.Discard
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return node.RepoFromRemoteURL(target.ParseRemoteAddress(string(out)))
}

// findRealGH locates the real gh: $TON618_REAL_GH, else the first gh on PATH that isn't this
// shim (or a symlink to it).
func findRealGH() (string, error) {
	if p := strings.TrimSpace(os.Getenv(realGHEnv)); p != "" {
		return p, nil
	}
	self, _ := os.Executable()
	selfReal, _ := filepath.EvalSymlinks(self)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		cand := filepath.Join(dir, "gh")
		st, err := os.Stat(cand)
		if err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			continue
		}
		if r, err := filepath.EvalSymlinks(cand); err == nil && (r == selfReal || r == self || isGHShim(r)) {
			continue
		}
		return cand, nil
	}
	return "", errors.New("the real gh CLI is not installed")
}

// gitOperationAction guesses read vs write for a git credential request from the git command
// that spawned the helper (helper ← git-remote-https ← git push|fetch|clone): "write" for
// push/send-pack, "read" for clone/fetch/pull/ls-remote, "" when unknown (the server then
// tries write, then read). Linux only (/proc); elsewhere "".
func gitOperationAction(procRoot string, pid int) string {
	for depth := 0; depth < 5 && pid > 1; depth++ {
		raw, err := os.ReadFile(filepath.Join(procRoot, fmt.Sprint(pid), "cmdline"))
		if err != nil {
			return ""
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if a := gitSubcommandAction(args); a != "" {
			return a
		}
		stat, err := os.ReadFile(filepath.Join(procRoot, fmt.Sprint(pid), "stat"))
		if err != nil {
			return ""
		}
		// stat: pid (comm) state ppid ...; comm may contain spaces, so parse after the last ')'.
		s := string(stat)
		i := strings.LastIndex(s, ")")
		if i < 0 {
			return ""
		}
		fields := strings.Fields(s[i+1:])
		if len(fields) < 2 {
			return ""
		}
		next := 0
		if _, err := fmt.Sscan(fields[1], &next); err != nil {
			return ""
		}
		pid = next
	}
	return ""
}

// gitSubcommandAction maps `git [opts] <sub>` (or git-<sub>) to read/write.
func gitSubcommandAction(args []string) string {
	if len(args) == 0 {
		return ""
	}
	base := filepath.Base(args[0])
	sub := ""
	switch {
	case base == "git":
		for i := 1; i < len(args); i++ {
			a := args[i]
			if a == "-C" || a == "-c" || a == "--git-dir" || a == "--work-tree" {
				i++
				continue
			}
			if strings.HasPrefix(a, "-") {
				continue
			}
			sub = a
			break
		}
	case strings.HasPrefix(base, "git-"):
		sub = strings.TrimPrefix(base, "git-")
	}
	switch sub {
	case "push", "send-pack":
		return "write"
	case "clone", "fetch", "pull", "ls-remote", "fetch-pack", "submodule":
		return "read"
	}
	return ""
}

// isGHShim reports whether path is the shim script (it execs `ton618-daemon gh`).
func isGHShim(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	return strings.HasPrefix(string(head[:n]), "#!") && strings.Contains(string(head[:n]), "ton618-daemon gh")
}
