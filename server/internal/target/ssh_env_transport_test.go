package target

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The remote sh is held after the exports, before the line that ends them: a file it would use
// while reading is gone again once the command runs (TON-370).
func TestSSHVariablesAreInNoFileWhileTheyArrive(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	home, tmp := t.TempDir(), t.TempDir()
	vars := map[string]string{"APP_LABEL": "sample-only", "DATA_A": strings.Repeat("x", 90<<10), "DATA_B": strings.Repeat("y", 90<<10)}
	cmd, pre := prepareSSHRemoteCommand(ExecRequest{Command: "echo started", Shell: true, Env: vars}, "")
	end := bytes.LastIndexByte(pre[:len(pre)-1], '\n') + 1
	if end < 1 {
		t.Fatal("missing exports")
	}
	proc := exec.CommandContext(ctx, "/bin/sh", "-c", cmd)
	proc.Dir = home
	proc.Env = []string{"HOME=" + home, "TMPDIR=" + tmp, "PATH=/usr/bin:/bin"}
	var out bytes.Buffer
	proc.Stdout = &out
	in, err := proc.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = proc.Start(); err != nil {
		t.Fatal(err)
	}
	// More than a pipe buffer forces actual reading before observing the directory.
	_, sendErr := in.Write(pre[:end])
	entries, lsErr := os.ReadDir(tmp)
	_ = in.Close()
	waitErr := proc.Wait()
	if sendErr != nil || lsErr != nil || ctx.Err() != nil {
		t.Fatalf("send %v, list %v, context %v", sendErr, lsErr, ctx.Err())
	}
	if waitErr == nil || out.Len() != 0 {
		t.Fatal("incomplete environment still ran the command")
	}
	if len(entries) != 0 {
		t.Errorf("%d staging file(s) present before the final delimiter", len(entries))
	}
	after, err := os.ReadDir(tmp)
	if err != nil || len(after) != 0 {
		t.Fatalf("after EOF, %d files and error %v", len(after), err)
	}
}

func TestSSHVariablesAndInputArriveExactly(t *testing.T) {
	for _, shell := range []bool{true, false} {
		req := ExecRequest{Shell: shell, Command: "/bin/cat", Env: map[string]string{"APP_LABEL": "  snow 雪\r\n\n\tquotes ' and backslash \\\n\n", "APP_EMPTY": "", "APP_LONG": strings.Repeat("abc", 32768)}}
		script := `printf '%s:%s:%s|' "$APP_LABEL" "${APP_EMPTY+set}" "${#APP_LONG}"; cat`
		if shell {
			req.Command = script
		} else {
			req.Command = "/bin/sh"
			req.Args = []string{"-c", script}
		}
		cmd, pre := prepareSSHRemoteCommand(req, "")
		if strings.Contains(cmd, "snow") {
			t.Fatal("data in argv")
		}
		payload := []byte{0, 0xff, 'a', '\r', '\n', 0, 'b'}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		p := exec.CommandContext(ctx, "/bin/sh", "-c", cmd)
		p.Dir = t.TempDir()
		p.Env = []string{"HOME=" + p.Dir, "TMPDIR=" + p.Dir, "PATH=/usr/bin:/bin"}
		p.Stdin = bytes.NewReader(append(pre, payload...))
		out, err := p.Output()
		cancel()
		want := append([]byte(req.Env["APP_LABEL"]+":set:98304|"), payload...)
		if err != nil || !bytes.Equal(out, want) {
			t.Errorf("shell=%v, got %d bytes want %d, err=%v", shell, len(out), len(want), err)
		}
	}
}
