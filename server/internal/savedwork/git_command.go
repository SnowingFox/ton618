package savedwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// errUnclear: Git gave a warning or failed, so its answer may not be all.
var errUnclear = errors.New("Git can't read all of it")

// gitCommand is git in dir without the person's settings, and without a program that a repository's settings name.
func gitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "log.showSignature=false",
		"-c", "core.quotePath=false", "-c", "safe.directory=*"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LC_ALL=C", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_TERMINAL_PROMPT=0"}
	return cmd
}

// gitAt is where Git reads. folder: dir is a .git folder itself. Git has to be told that, or it takes another one above it when
// this one is damaged.
type gitAt struct {
	dir    string
	folder bool
}

func (a gitAt) command(ctx context.Context, args ...string) *exec.Cmd {
	if a.folder {
		args = append([]string{"--git-dir=" + a.dir, "--work-tree=" + a.dir}, args...) // its settings can name a checkout that is gone
	}
	return gitCommand(ctx, a.dir, args...)
}

// git runs one command that only reads. found is false when it ends with 1 and says nothing: what it was asked for isn't
// there. Any warning is errUnclear, also when git ends well.
func git(ctx context.Context, dir string, args ...string) (out string, found bool, err error) {
	return runGit(ctx, gitCommand(ctx, dir, args...))
}

func runGit(ctx context.Context, cmd *exec.Cmd) (out string, found bool, err error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", false, ctx.Err()
	case err != nil && !errors.As(err, &exit):
		return "", false, fmt.Errorf("run git: %w", err)
	case stderr.Len() > 0:
		return "", false, errUnclear
	case err != nil && exit.ExitCode() == 1 && stdout.Len() == 0:
		return "", false, nil
	case err != nil:
		return "", false, errUnclear
	}
	return stdout.String(), true, nil
}

// gitWrite runs a command that changes a repository which a save brings back.
func gitWrite(ctx context.Context, dir string, stdin io.Reader, args ...string) error {
	cmd := gitCommand(ctx, dir, args...)
	cmd.Stdin = stdin
	cmd.Env = append(cmd.Env, "GIT_COMMITTER_NAME=ton618", "GIT_COMMITTER_EMAIL=noreply@ton618.dev")
	if err := cmd.Run(); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil {
		return fmt.Errorf("git %s: %w", args[0], errBadSave)
	}
	return nil
}

// fields splits a list that git ends with NUL.
func fields(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}
