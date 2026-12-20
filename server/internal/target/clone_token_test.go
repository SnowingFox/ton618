package target

import (
	"context"
	"errors"
	"io"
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

type hostileStreamTarget struct {
	LocalTarget
	stderr    string
	streamErr error
	execErr   error
}

func (h *hostileStreamTarget) ExecStream(_ context.Context, _ ExecRequest) (*StreamProcess, error) {
	if h.streamErr != nil {
		return nil, h.streamErr
	}
	return NewStreamProcess(
		io.NopCloser(strings.NewReader("")),
		io.NopCloser(strings.NewReader(h.stderr)),
		nil,
		func() error { return errors.New("exit status 128") },
		nil,
	), nil
}

func (h *hostileStreamTarget) ExecOnce(_ context.Context, _ ExecRequest) (*ExecResult, error) {
	if h.execErr != nil {
		return nil, h.execErr
	}
	return &ExecResult{ExitCode: 128, Stderr: h.stderr}, nil
}

// Hostile Git HTTP servers receive the supplied token as Basic auth and can echo arbitrary
// `remote:` sideband lines on stderr. Neither buffered nor streaming credentialed clones may
// ever expose the token (or arbitrary remote stderr text) in returned errors or progress steps.
func TestCloneRepoWithCredentialSanitizesHostileStderrAndProgress(t *testing.T) {
	const secret = "SecretCanaryTokenValue"
	hostileStderr := strings.Join([]string{
		"remote: " + secret + ": 50%",
		"remote: HTTP Basic: Access denied for token " + secret,
		"fatal: Authentication failed for 'https://oauth2:" + secret + "@git.example.org/org/repo.git/'",
	}, "\n")

	// 1. Buffered CloneRepoWithCredential path.
	bufTarget := &hostileStreamTarget{stderr: hostileStderr}
	if _, err := CloneRepoWithCredential(context.Background(), bufTarget, "https://git.example.org/org/repo.git", "~/dev/r", "main", "oauth2", secret); err == nil {
		t.Fatal("expected buffered clone error")
	} else if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("buffered clone error unsafe or misclassified: %v", err)
	}

	// 2. Streaming CloneRepoWithProgress path: neither error nor progress callbacks may leak secret.
	var sawSteps []string
	_, err := CloneRepoWithProgress(context.Background(), bufTarget, CloneRequest{
		RepoURL:  "https://git.example.org/org/repo.git",
		Dest:     "~/dev/r",
		Branch:   "main",
		Username: "oauth2",
		Token:    secret,
	}, func(p CloneProgress) {
		sawSteps = append(sawSteps, p.Step)
	})
	if err == nil {
		t.Fatal("expected streaming clone error")
	}
	if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "authentication failed") {
		t.Fatalf("streaming clone error unsafe or misclassified: %v", err)
	}
	for _, st := range sawSteps {
		if strings.Contains(st, secret) {
			t.Fatalf("hostile remote progress line leaked secret into progress callback: %q", st)
		}
	}

	// 3. Buffered fallback of CloneRepoWithProgress (when ExecStream is unavailable).
	fallbackTarget := &hostileStreamTarget{
		streamErr: errors.New("streaming unsupported"),
		stderr:    "remote: branch missing with secret " + secret + "\nfatal: Remote branch feat not found in upstream origin",
	}
	if _, err := CloneRepoWithProgress(context.Background(), fallbackTarget, CloneRequest{
		RepoURL:  "https://git.example.org/org/repo.git",
		Dest:     "~/dev/r",
		Branch:   "feat",
		Username: "oauth2",
		Token:    secret,
	}, nil); err == nil {
		t.Fatal("expected buffered-fallback clone error")
	} else if strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "not found in upstream") {
		t.Fatalf("buffered-fallback clone error unsafe or lost upstream-branch classification: %v", err)
	}

	// 4. Transport/exec error wrapping must also redact the token.
	errTarget := &hostileStreamTarget{
		streamErr: errors.New("streaming unsupported"),
		execErr:   errors.New("exec failed carrying " + secret),
	}
	if _, err := CloneRepoWithProgress(context.Background(), errTarget, CloneRequest{
		RepoURL:  "https://git.example.org/org/repo.git",
		Dest:     "~/dev/r",
		Username: "oauth2",
		Token:    secret,
	}, nil); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("exec error leaked secret: %v", err)
	}

	// 5. Transient 503 / unknown hostile remote sideband preserves retryability and never leaks.
	if got := SafeGitRemoteError("remote: "+secret+"\nfatal: unable to access 'https://git.example.org/org/repo.git/': The requested URL returned error: 503", secret, 128); strings.Contains(got, secret) || got != "connection reset by peer" {
		t.Fatalf("503 classification unsafe or wrong: %q", got)
	}
	if got := SafeGitRemoteError("remote: arbitrary message echoing "+secret, secret, 128); strings.Contains(got, secret) || got != "git remote operation failed (exit code 128)" {
		t.Fatalf("fallback classification unsafe or wrong: %q", got)
	}
}
