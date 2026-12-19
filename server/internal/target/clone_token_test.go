package target

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The clone token reaches git only through stdin and an in-process credential helper: never in
// the command string, the environment passed to the target, or the clone's config.
func TestCloneRepoWithTokenKeepsTokenOutOfArgvAndConfig(t *testing.T) {
	var got ExecRequest
	fake := func(_ context.Context, req ExecRequest) (*ExecResult, error) {
		got = req
		return &ExecResult{Stdout: "/home/u/dev/api\n"}, nil
	}
	path, err := cloneRepoScript(context.Background(), fake, "https://github.com/acme/api.git", "~/dev/api", "main", "x-access-token", []byte("ghs_SECRET\n"))
	if err != nil || path != "/home/u/dev/api" {
		t.Fatalf("clone: %q %v", path, err)
	}
	if strings.Contains(got.Command, "ghs_SECRET") || len(got.Env) != 0 || strings.Join(got.Args, " ") != "" {
		t.Fatalf("token leaked into the request: %+v", got)
	}
	if string(got.Stdin) != "ghs_SECRET\n" || !strings.Contains(got.Command, "credential.helper= ") {
		t.Fatalf("stdin/helper reset missing: %q", got.Command)
	}
	if _, err := CloneRepoWithToken(context.Background(), nil, "u", "d", "", "x"); err == nil {
		t.Fatal("nil target must fail")
	}

	// GitLab / self-hosted hosts use username=oauth2 with token still stdin-only.
	if _, err := cloneRepoScript(context.Background(), fake, "https://gitlab.com/group/sub/repo.git", "~/dev/repo", "main", "oauth2", []byte("glpat_SECRET\n")); err != nil {
		t.Fatalf("gitlab clone: %v", err)
	}
	if !strings.Contains(got.Command, "'oauth2'") || strings.Contains(got.Command, "glpat_SECRET") {
		t.Fatalf("gitlab helper missing quoted oauth2 or leaked secret: %q", got.Command)
	}
	// Shell metacharacters in username must be rejected (command-injection defense).
	for _, badUser := range []string{"oauth2;id>/tmp/pwn", "u|cat", "u&true", "-flag", "$(id)"} {
		if _, err := cloneRepoScript(context.Background(), fake, "https://gitlab.com/g/r.git", "~/dev/r", "main", badUser, []byte("tok\n")); err == nil {
			t.Fatalf("expected shell-unsafe username %q to be rejected", badUser)
		}
	}
}

// End to end against a local bare repo: the script runs in sh, clones, and the token never
// lands in .git/config.
func TestCloneRepoWithTokenRealGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main", src)
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("-C", src, "add", ".")
	run("-C", src, "commit", "-qm", "init")
	dest := filepath.Join(dir, "out", "api")
	lt := &LocalTarget{}
	path, err := CloneRepoWithToken(context.Background(), lt, "file://"+src, dest, "main", "ghs_SECRET")
	if err != nil {
		t.Fatalf("clone: %v", err)
	}
	if !strings.HasSuffix(path, "/out/api") {
		t.Fatalf("path %q", path)
	}
	cfg, _ := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if strings.Contains(string(cfg), "ghs_SECRET") {
		t.Fatalf("token persisted in config: %s", cfg)
	}
}
