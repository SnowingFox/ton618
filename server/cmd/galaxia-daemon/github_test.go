package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// fakeGitConfig is an in-memory `git config --global`.
type fakeGitConfig struct {
	vals  map[string]string
	calls []string
}

func (f *fakeGitConfig) run(_ context.Context, args ...string) (string, int, error) {
	f.calls = append(f.calls, strings.Join(args, " "))
	switch {
	case len(args) == 2 && args[0] == "--get":
		v, ok := f.vals[args[1]]
		if !ok {
			return "", 1, nil
		}
		return v + "\n", 0, nil
	case len(args) == 2 && args[0] == "--unset-all":
		if _, ok := f.vals[args[1]]; !ok {
			return "", 5, nil
		}
		delete(f.vals, args[1])
		return "", 0, nil
	case len(args) == 3 && args[0] == "--":
		f.vals[args[1]] = args[2]
		return "", 0, nil
	}
	return "", 2, nil
}

func TestApplyGitIdentity(t *testing.T) {
	ctx := context.Background()
	ident := node.GitIdentityPayload{Name: "SnowingFox", Email: "26035718+SnowingFox@users.noreply.github.com", Login: "SnowingFox", ID: 26035718, Source: "gh_cli"}

	g := &fakeGitConfig{vals: map[string]string{}}
	msg, err := applyGitIdentity(ctx, g.run, ident)
	if err != nil || g.vals["user.name"] != "SnowingFox" || g.vals["user.email"] != ident.Email || g.vals[identitySourceKey] != "github:SnowingFox" {
		t.Fatalf("set: %q %v %v", msg, err, g.vals)
	}
	// Re-applying a different account replaces galaxia's own values.
	if _, err := applyGitIdentity(ctx, g.run, node.GitIdentityPayload{Name: "octo", Email: "42+octo@users.noreply.github.com", Login: "octo"}); err != nil || g.vals["user.name"] != "octo" {
		t.Fatalf("replace: %v %v", err, g.vals)
	}
	// No identity: galaxia's values are removed, nothing else.
	g.vals["core.editor"] = "vim"
	msg, err = applyGitIdentity(ctx, g.run, node.GitIdentityPayload{Reason: "no connected account"})
	if err != nil || len(g.vals) != 1 || g.vals["core.editor"] != "vim" || !strings.Contains(msg, "removed") {
		t.Fatalf("unset: %q %v %v", msg, err, g.vals)
	}

	// A user's own identity (no marker) is never touched.
	own := &fakeGitConfig{vals: map[string]string{"user.name": "Me", "user.email": "me@example.com"}}
	if msg, err := applyGitIdentity(ctx, own.run, ident); err != nil || own.vals["user.name"] != "Me" || !strings.Contains(msg, "left as is") {
		t.Fatalf("own identity overwritten: %q %v %v", msg, err, own.vals)
	}
	if _, err := applyGitIdentity(ctx, own.run, node.GitIdentityPayload{}); err != nil || own.vals["user.email"] != "me@example.com" {
		t.Fatalf("own identity removed: %v %v", err, own.vals)
	}
}

func TestGHShimRepoAndWriteDetection(t *testing.T) {
	repoCases := map[string][]string{
		"SnowingFox/ton618": {"pr", "list", "-R", "SnowingFox/ton618", "--limit", "1"},
		"acme/api":          {"issue", "create", "--repo=https://github.com/acme/api.git"},
		"acme/web":          {"api", "repos/acme/web/pulls"},
		"o/n":               {"pr", "view", "-Ro/n"},
		"":                  {"api", "user"},
	}
	for want, args := range repoCases {
		if got := repoFromGHArgs(args); got != want {
			t.Errorf("repoFromGHArgs(%v) = %q, want %q", args, got, want)
		}
	}
	writes := map[bool][][]string{
		false: {{"pr", "list"}, {"api", "user"}, {"api", "repos/a/b", "-X", "GET"}, {"run", "view", "1"}, {"pr", "checks"}},
		true:  {{"pr", "create"}, {"pr", "merge", "1"}, {"api", "-X", "POST", "repos/a/b/issues"}, {"api", "repos/a/b/issues", "-f", "title=x"}, {"api", "--method=PATCH", "x"}},
	}
	for want, list := range writes {
		for _, args := range list {
			if got := ghWrites(args); got != want {
				t.Errorf("ghWrites(%v) = %v, want %v", args, got, want)
			}
		}
	}
	for _, args := range [][]string{{"--version"}, {"auth", "status"}, {}} {
		if !ghNeedsNoToken(args) {
			t.Errorf("%v needs no token", args)
		}
	}
	if ghNeedsNoToken([]string{"auth", "token"}) || ghNeedsNoToken([]string{"pr", "list"}) {
		t.Error("auth token and pr list need a token")
	}
	for raw, want := range map[string]string{
		"https://github.com/SnowingFox/ton618.git":         "SnowingFox/ton618",
		"https://x-access-token@github.com/a/b":            "a/b",
		"git@github.com:a/b.git":                           "a/b",
		"ssh://git@github.com:22/a/b.git":                  "a/b",
		"https://gitlab.com/a/b":                           "",
		"github.com/a/b":                                   "a/b",
		"a/b":                                              "a/b",
		"https://github.com/SnowingFox/ton618/tree/main/x": "SnowingFox/ton618",
	} {
		if got := normalizeRepoArg(raw); got != want {
			t.Errorf("normalizeRepoArg(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestGitOperationAction(t *testing.T) {
	root := t.TempDir()
	proc := func(pid int, ppid int, cmdline ...string) {
		dir := filepath.Join(root, itoa(pid))
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.Join(cmdline, "\x00")+"\x00"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "stat"), []byte(itoa(pid)+" (git remote) S "+itoa(ppid)+" 1 1"), 0o644)
	}
	// helper(30) ← git-remote-https(20) ← git push(10)
	proc(10, 1, "git", "-c", "x=y", "push", "-u", "origin", "b")
	proc(20, 10, "/usr/lib/git-core/git-remote-https", "origin", "https://github.com/a/b")
	proc(30, 20, "/bin/sh", "-c", "galaxia-daemon credential get")
	if got := gitOperationAction(root, 30); got != "write" {
		t.Fatalf("push = %q", got)
	}
	proc(11, 1, "git", "clone", "https://github.com/a/b")
	proc(21, 11, "git-remote-https", "origin")
	if got := gitOperationAction(root, 21); got != "read" {
		t.Fatalf("clone = %q", got)
	}
	proc(12, 1, "bash")
	if got := gitOperationAction(root, 12); got != "" {
		t.Fatalf("unknown = %q", got)
	}
	if got := gitOperationAction(filepath.Join(root, "missing"), 5); got != "" {
		t.Fatalf("no /proc = %q", got)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestGitIdentityOverSocket(t *testing.T) {
	sock := shortSocket(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	var gotThread string
	go func() {
		_ = node.ServeDaemonSocketHandlers(ctx, sock, node.DaemonSocketHandlers{
			GitIdentity: func(_ context.Context, req node.GitIdentityRequestPayload) (node.GitIdentityPayload, error) {
				gotThread = req.ThreadID
				return node.GitIdentityPayload{Name: "SnowingFox", Email: "26035718+SnowingFox@users.noreply.github.com", Login: "SnowingFox"}, nil
			},
		})
	}()
	for deadline := time.Now().Add(2 * time.Second); ; {
		if c, err := net.Dial("unix", sock); err == nil {
			_ = c.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}
	id, err := node.RequestGitIdentityViaSocket(context.Background(), sock, node.GitIdentityRequestPayload{ThreadID: "t1"})
	if err != nil || id.Login != "SnowingFox" || gotThread != "t1" {
		t.Fatalf("identity over socket: %+v %v (thread %q)", id, err, gotThread)
	}
	// The credential op on a daemon without a credential handler answers an error.
	if _, err := node.RequestCredentialViaSocket(context.Background(), sock, node.CredentialRequestPayload{Host: "github.com", Path: "a/b"}); err == nil {
		t.Fatal("want an error without a credential handler")
	}
}
