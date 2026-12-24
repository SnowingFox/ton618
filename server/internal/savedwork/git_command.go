package savedwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// git runs one command that only reads. found is false when it ends with 1 and says nothing: what it was asked for isn't
// there. Any warning is errUnclear, also when git ends well.
func git(ctx context.Context, dir string, args ...string) (out string, found bool, err error) {
	var stdout, stderr bytes.Buffer
	cmd := gitCommand(ctx, dir, args...)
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

// fields splits a list that git ends with NUL.
func fields(out string) []string {
	if out == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
}
