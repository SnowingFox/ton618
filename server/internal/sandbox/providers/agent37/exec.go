package agent37

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

type execRequest struct {
	Command    string `json:"command"`
	User       string `json:"user,omitempty"`
	Background bool   `json:"background,omitempty"`
	Name       string `json:"name,omitempty"` // the same name again doesn't run it twice
	userEnv    bool   // root keeps the sandbox user's environment (ExecSpec.UserEnv)
}

type execReply struct {
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	PID      int    `json:"pid"`
}

// run sends every command there is, so root always has rootEnv, unless the caller says otherwise.
func (d *Driver) run(ctx context.Context, meta sandbox.CallMeta, op, ref string, r execRequest) (execReply, sandbox.CallResult, error) {
	r.Name = sandbox.NewRequestID()
	if r.User == "root" && !r.userEnv {
		r.Command = rootEnv + r.Command
	}
	var out execReply
	res, _, err := d.send(ctx, meta, call{op: op, method: http.MethodPost, url: d.exec + "/instances/" + url.PathEscape(ref) + "/exec", body: r, out: &out, onInstance: true}, 20*d.retryGap)
	if err == nil {
		d.mu.Lock()
		d.lastUsed[ref] = time.Now()
		d.mu.Unlock()
	}
	return out, res, err
}

// rootEnv gives root a home and a PATH of its own. Without it, root has those of the sandbox user.
const rootEnv = "export HOME=/root NPM_CONFIG_PREFIX=/usr/local PATH=" + systemPath + "\n"

// systemPath is also the PATH that a sandbox is created with: their own wrapper around a command uses that one. It can't
// be changed later. The agent adds the folders in the user's home for what it runs.
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// Exec implements sandbox.Driver. The command takes the place of the shell ("exec"), so the environment, which can hold
// the node token, doesn't stay in the list of processes.
func (d *Driver) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if len(spec.Cmd) == 0 {
		return sandbox.ExecResult{}, errors.New("exec: empty command")
	}
	if err := d.awake(ctx, meta, "exec", c.Ref); err != nil {
		return sandbox.ExecResult{}, err
	}
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout+10*time.Second)
		defer cancel()
	}
	user := ""
	if spec.User == "root" {
		user = "root"
	}
	script := exports(spec.Env)
	if spec.Cwd != "" {
		script += "cd " + quote(spec.Cwd) + " || exit 1\n"
	}
	words := make([]string, len(spec.Cmd))
	for i, w := range spec.Cmd {
		words[i] = quote(w)
	}
	cmd := strings.Join(words, " ")
	switch {
	case spec.Background:
		log := "/tmp/ton618-bg.log"
		if user == "root" {
			log = "/var/log/ton618-bg.log"
		}
		script += "exec " + cmd + " >" + log + " 2>&1 </dev/null"
	case spec.Timeout > 0: // when we stop waiting, the command would go on
		script += fmt.Sprintf("exec timeout -k 5 %d %s", int(spec.Timeout/time.Second)+1, cmd)
	default:
		script += "exec " + cmd
	}
	out, _, err := d.run(ctx, meta, "exec", c.Ref, execRequest{Command: script, User: user, Background: spec.Background, userEnv: spec.UserEnv})
	if err != nil {
		return sandbox.ExecResult{}, err
	}
	return sandbox.ExecResult{ExitCode: out.ExitCode, Stdout: out.Stdout, Stderr: out.Stderr, PID: out.PID}, nil
}

// filePart is how much of a packed file goes into one command: a request may have 1 MB.
const filePart = 700 << 10

// WriteFile implements sandbox.FileWriter. The file is packed, sent in parts, checked, and only then put in its place.
func (d *Driver) WriteFile(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, path string, data []byte, user string) error {
	if err := d.awake(ctx, meta, "write file", c.Ref); err != nil {
		return err
	}
	if user != "root" {
		user = ""
	}
	var packed bytes.Buffer
	z := gzip.NewWriter(&packed)
	_, _ = z.Write(data)
	_ = z.Close()
	tmp := quote(path + "." + sandbox.NewRequestID())
	step := func(command string) error {
		out, _, err := d.run(ctx, meta, "write file", c.Ref, execRequest{Command: command, User: user})
		if err == nil && out.ExitCode != 0 {
			err = fmt.Errorf("write file: exit %d", out.ExitCode)
		}
		return err
	}
	err := step("mkdir -p " + quote(filepath.Dir(path)) + " && : > " + tmp)
	for part := range slices.Chunk(packed.Bytes(), filePart) {
		if err == nil {
			err = step("printf %s '" + base64.StdEncoding.EncodeToString(part) + "' | base64 -d >> " + tmp)
		}
	}
	if err == nil {
		err = step(fmt.Sprintf(`gzip -dc %[1]s > %[1]s.x && [ "$(sha256sum < %[1]s.x | cut -c1-64)" = %[2]x ] && mv -f %[1]s.x %[3]s && rm -f %[1]s`, tmp, sha256.Sum256(data), quote(path)))
	}
	if err != nil {
		_ = step("rm -f " + tmp + " " + tmp + ".x")
	}
	return err
}

func exports(env map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(env)) {
		b.WriteString("export " + k + "=" + quote(env[k]) + "\n")
	}
	return b.String()
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'" }
