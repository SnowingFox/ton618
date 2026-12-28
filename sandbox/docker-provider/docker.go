package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// errNoSuch: Docker says that the container or image doesn't exist.
var errNoSuch = errors.New("no such container or image")

// docker runs the docker command line. Arguments never pass through a shell.
type docker struct{ bin string }

func (d docker) run(ctx context.Context, args ...string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, d.bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if strings.Contains(msg, "No such container") || strings.Contains(msg, "No such image") || strings.Contains(msg, "No such object") {
			return "", errNoSuch
		}
		return "", fmt.Errorf("docker %s: %s", args[0], firstOf(msg, err.Error()))
	}
	return strings.TrimSpace(out.String()), nil
}

func firstOf(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// container is what docker inspect says, as far as the provider needs it.
type container struct {
	Created string
	Config  struct {
		Labels map[string]string
		Image  string
	}
	State struct {
		Running    bool
		StartedAt  string
		FinishedAt string
	}
	HostConfig struct {
		NanoCpus int64
		Memory   int64
	}
}

func (d docker) inspect(ctx context.Context, name string) (container, error) {
	out, err := d.run(ctx, "container", "inspect", name)
	if err != nil {
		return container{}, err
	}
	var all []container
	if err := json.Unmarshal([]byte(out), &all); err != nil || len(all) != 1 {
		return container{}, errors.New("docker inspect: unreadable answer")
	}
	return all[0], nil
}

// image reads a snapshot.
func (d docker) image(ctx context.Context, ref string) (snapshotView, error) {
	out, err := d.run(ctx, "image", "inspect", ref)
	if err != nil {
		return snapshotView{}, err
	}
	var all []struct {
		Created string
		Size    int64
	}
	if err := json.Unmarshal([]byte(out), &all); err != nil || len(all) != 1 {
		return snapshotView{}, errors.New("docker image inspect: unreadable answer")
	}
	return snapshotView{ID: ref, SizeBytes: all[0].Size, CreatedAt: all[0].Created}, nil
}

// execResult is a finished command. Each stream is cut at maxOutput.
type execResult struct {
	exitCode       int
	stdout, stderr string
}

const maxOutput = 4 << 20

type capped struct {
	bytes.Buffer
}

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// exec runs a command in a container. env goes to docker through a pipe: it holds the agent's token, so it must not be in the list
// of processes, and none of its names may change what the docker command itself does.
func (d docker) exec(ctx context.Context, name string, r execRequest) (execResult, error) {
	user := "1000:1000"
	if r.User == "root" {
		user = "0:0"
	}
	var env strings.Builder
	if r.User != "root" || r.UserEnv {
		env.WriteString("HOME=/home/user\nUSER=user\n")
	}
	for k, v := range r.Env {
		env.WriteString(k + "=" + v + "\n") // checkEnv has refused line breaks
	}
	args := []string{"exec", "-u", user, "-w", firstOf(r.Cwd, "/"), "--env-file", "/dev/fd/3"}
	if r.Background {
		args = append(args, "-d")
	}
	args = append(args, name)
	if r.TimeoutSeconds > 0 {
		if !r.Background { // docker would leave it running
			args = append(args, "timeout", "-k", "5", strconv.FormatInt(r.TimeoutSeconds, 10))
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(r.TimeoutSeconds+10)*time.Second)
		defer cancel()
	}
	rd, wr, err := os.Pipe()
	if err != nil {
		return execResult{}, err
	}
	defer rd.Close()
	go func() {
		defer wr.Close()
		_, _ = io.WriteString(wr, env.String())
	}()
	var out, errOut capped
	cmd := exec.CommandContext(ctx, d.bin, append(args, r.Command...)...)
	cmd.ExtraFiles = []*os.File{rd}
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return execResult{}, errors.New("the command took too long")
	case errors.As(err, &exit):
		return execResult{exit.ExitCode(), out.String(), errOut.String()}, nil
	case err != nil:
		return execResult{}, err
	}
	return execResult{0, out.String(), errOut.String()}, nil
}

// writeScript writes its input beside $1 and moves it there when all of it has come.
const writeScript = `set -e
mkdir -p "$(dirname "$1")"
t=$(mktemp "$1.XXXXXX"); trap 'rm -f "$t"' EXIT
cat > "$t"; chmod 0644 "$t"; mv -f "$t" "$1"`

func (d docker) write(ctx context.Context, name, path, user string, body io.Reader) error {
	as := "1000:1000"
	if user == "root" {
		as = "0:0"
	}
	data, err := io.ReadAll(body) // all of it first: a request that breaks off must not leave half a file
	if err != nil {
		return &refusal{400, "invalid", "the file is too large, or didn't arrive as a whole"}
	}
	var errOut capped
	cmd := exec.CommandContext(ctx, d.bin, "exec", "-i", "-u", as, "-w", "/", name, "/bin/bash", "-c", writeScript, "write", path)
	cmd.Stdin, cmd.Stderr = bytes.NewReader(data), &errOut
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("write a file: %s", firstOf(strings.TrimSpace(errOut.String()), err.Error()))
	}
	return nil
}
