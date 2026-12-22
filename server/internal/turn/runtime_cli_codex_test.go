package turn

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Codex on someone's own computer: its commands get what the person's shell files export, below
// this turn's own values, and those files can't break the turn (TON-370).

// shellSecret is new in every run, so that nothing else on this machine contains it.
var shellSecret = "z" + uuid.NewString()

// codexComputer is a person's computer with a stand-in for Codex: `codex VAR=value… shell -c cmd`
// runs one command the way Codex does, with the values of its own shell policy.
type codexComputer struct {
	tgt   target.ExecutionTarget
	home  string
	shell string // the person's login shell
	seen  *[]string
}

// watchedTarget keeps everything the server gets back from the computer.
type watchedTarget struct {
	target.ExecutionTarget
	seen *[]string
}

func (w watchedTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	res, err := w.ExecutionTarget.ExecOnce(ctx, req)
	if res != nil {
		*w.seen = append(*w.seen, res.Stdout+res.Stderr)
	}
	return res, err
}

var computerKinds = []string{"device", "ssh", "local"}

func newCodexComputer(t *testing.T, kind, shellName string) codexComputer {
	t.Helper()
	shell, err := exec.LookPath(shellName)
	if err != nil {
		t.Skip(shellName + " not installed")
	}
	m, ownTon := newLaptop(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	writeBundle(t, filepath.Join(filepath.Dir(ownTon), "codex"), "#!/bin/sh\nexec env \"$@\"\n")
	if err := os.Symlink(node, filepath.Join(filepath.Dir(ownTon), "node")); err != nil {
		t.Fatal(err)
	}
	if shellName == "bash" {
		writeBundle(t, filepath.Join(m.home, ".profile"), "export FROM_PROFILE=p FROM_ENV=e\n")
	}
	pc := codexComputer{tgt: m, home: m.home, shell: shell, seen: &[]string{}}
	switch kind {
	case "ssh":
		writeBundle(t, filepath.Join(m.home, ".profile"), "export PATH="+filepath.Dir(ownTon)+":$PATH\nexport FROM_PROFILE=p FROM_ENV=e\n")
		key, cfg := startShellSSHServer(t, m.home)
		if pc.tgt, err = target.NewSSHTarget(cfg, key, m.home, nil); err != nil {
			t.Fatal(err)
		}
	case "local":
		t.Setenv("HOME", m.home)
		t.Setenv("ZDOTDIR", "")
		_ = os.Unsetenv("ZDOTDIR")
		pc.tgt = target.NewLocalTarget(m.home, filepath.Join(m.home, "wt"), nil)
	}
	pc.tgt = watchedTarget{pc.tgt, pc.seen}
	return pc
}

// run starts Codex the way a turn does and lets it run command. stdin is Codex's own.
func (pc codexComputer) run(t *testing.T, own map[string]string, command, stdin string) (string, time.Duration) {
	t.Helper()
	*pc.seen = nil
	cli, _, cerr := ensureCLI(t, serverWithCLI(t, testBundleV1), pc.tgt)
	if cerr != nil {
		t.Fatal(cerr)
	}
	for _, out := range *pc.seen {
		if strings.Contains(out, shellSecret) {
			t.Fatal("the server got a value of the person's shell files")
		}
	}
	tmp := filepath.Join(pc.home, "tmp")
	_ = os.MkdirAll(tmp, 0o755)
	env := map[string]string{"SHELL": pc.shell, "TMPDIR": tmp}
	names := []string{"SHELL", "TMPDIR"}
	for k, v := range own {
		env[k] = v
		names = append(names, k)
	}
	codex, policy := cli.apply(protocol.HarnessCodex, env)
	env["TON618_OWN_VARS"] = strings.Join(names, " ")
	var args []string
	for k, v := range policy {
		args = append(args, k+"="+v)
	}
	args = append(args, pc.shell, "-c", command)
	req := target.ExecRequest{Command: codex, Args: args, Cwd: pc.home, Env: env, Stdin: []byte(stdin), Timeout: 30 * time.Second}
	if w, ok := pc.tgt.(watchedTarget); ok {
		if _, fake := w.ExecutionTarget.(*fakeMachineTarget); fake { // it runs only shell commands
			quoted := []string{target.ShellQuote(codex)}
			for _, a := range args {
				quoted = append(quoted, target.ShellQuote(a))
			}
			req.Command, req.Args, req.Shell = strings.Join(quoted, " "), nil, true
		}
	}
	start := time.Now()
	res, err := pc.tgt.ExecOnce(context.Background(), req)
	if err != nil || res.ExitCode != 0 || res.Stderr != "" {
		t.Fatalf("codex: %+v %v", res, err)
	}
	return res.Stdout, time.Since(start)
}

// write puts the person's shell files in place, the ones of the last case removed.
func (pc codexComputer) write(t *testing.T, files map[string]string) {
	t.Helper()
	for _, name := range []string{".zshenv", ".zprofile", ".zshrc", ".bashrc"} {
		_ = os.Remove(filepath.Join(pc.home, name))
	}
	for name, body := range files {
		writeBundle(t, filepath.Join(pc.home, name), body)
	}
}

var shellRC = map[string]string{"zsh": ".zshrc", "bash": ".bashrc"}

func TestCodexGetsWhatTheShellFilesExport(t *testing.T) {
	export := "export FROM_RC='" + shellSecret + ` it'\''s "ok" $HOME'` + "\nalias ll='ls -l'\n"
	files := map[string]map[string]string{
		"zsh":  {".zshrc": export, ".zprofile": "export FROM_PROFILE=p\n", ".zshenv": "export FROM_ENV=e\n"},
		"bash": {".bashrc": export}, // .profile: newCodexComputer
	}
	theirs := `export HOME=/elsewhere TON618_TOKEN=theirs TON618_API_URL=theirs GIT_AUTHOR_NAME=theirs GIT_CONFIG_PARAMETERS=theirs OPENAI_BASE_URL=theirs OPENAI_API_KEY=theirs GH_TOKEN=theirs
export PATH="$REAL/.local/bin:$REAL/rcbin:$PATH"
`
	own := map[string]string{"TON618_TOKEN": "turn", "TON618_API_URL": "turn", "GIT_AUTHOR_NAME": "turn", "GIT_CONFIG_PARAMETERS": "turn", "OPENAI_BASE_URL": "turn", "OPENAI_API_KEY": "turn", "GH_TOKEN": ""}
	pattern := "[z]" + shellSecret[1:] // matches the value, not this command
	for _, kind := range computerKinds {
		for _, shell := range []string{"zsh", "bash"} {
			t.Run(kind+" "+shell, func(t *testing.T) {
				pc := newCodexComputer(t, kind, shell)

				pc.write(t, files[shell])
				out, _ := pc.run(t, nil, `printf '%s|' "$FROM_RC" "$FROM_PROFILE" "$FROM_ENV" "$TON618_SHELL_ENV"; ton
ps -axww -o command | grep -c '`+pattern+`'; grep -rl '`+pattern+`' "$HOME" | grep -v 'rc$' | wc -l | tr -d ' '`, "")
				if want := shellSecret + ` it's "ok" $HOME|p|e||ton v1` + "\n0\n0\n"; out != want {
					t.Fatalf("a command saw %q, want %q", out, want)
				}

				// The turn's own values win.
				pc.write(t, map[string]string{shellRC[shell]: "REAL=" + pc.home + "\n" + theirs})
				out, _ = pc.run(t, own, `echo "$TON618_TOKEN $TON618_API_URL $GIT_AUTHOR_NAME $GIT_CONFIG_PARAMETERS $OPENAI_BASE_URL $OPENAI_API_KEY [$GH_TOKEN]"; echo "$HOME"; ton; case $PATH in "$TON618_CLI_BIN":*/rcbin:*) echo path ok;; *) echo "$PATH";; esac`, "")
				if want := "turn turn turn turn turn turn []\n" + pc.home + "\nton v1\npath ok\n"; out != want {
					t.Fatalf("own values: got %q, want %q", out, want)
				}
			})
		}
	}
}

func TestShellFilesCannotBreakCodex(t *testing.T) {
	cases := []struct{ name, rc, m string }{ // m: what arrives of the export before the trouble
		{"prints", "echo NOISE; echo NOISE >&2; printf '{\"id\":1}\\n'; export M=ok\n", "ok"},
		{"asks for input", "export M=ok; read answer; echo \"got $answer\" > \"$HOME/answer\"; read -r other </dev/tty\n", "ok"},
		{"fails", "export M=ok; false; no-such-command; return 1\n", "ok"},
		{"exits", "export M=ok; exit 3\n", ""},
		{"syntax error", "export M=ok\nif then (\n", "any"},
		{"renames commands", "alias printf=false; alias export=false; M=ok; builtin export M\n", "ok"},
		{"hangs", "export M=ok; sleep 60\n", ""},
	}
	for _, shell := range []string{"zsh", "bash"} {
		t.Run(shell, func(t *testing.T) {
			pc := newCodexComputer(t, "device", shell)
			for _, c := range cases {
				pc.write(t, map[string]string{shellRC[shell]: c.rc})
				out, took := pc.run(t, nil, `read line; echo "stdin=$line M=$M"; ton`, "for codex\n")
				if c.m == "any" { // the two shells keep different parts of such a file
					out = strings.Replace(out, "M=ok", "M=", 1)
					c.m = ""
				}
				if want := "stdin=for codex M=" + c.m + "\nton v1\n"; out != want {
					t.Errorf("%s: got %q, want %q", c.name, out, want)
				}
				if took > 9*time.Second {
					t.Errorf("%s: started after %s", c.name, took)
				}
			}
			if b, err := os.ReadFile(filepath.Join(pc.home, "answer")); err != nil || string(b) != "got \n" {
				t.Errorf("a shell file read %q (%v), want nothing", b, err)
			}
		})
	}
}

func TestStartCodexSaysWhenCodexIsMissing(t *testing.T) {
	m, _ := newLaptop(t)
	cli, _, cerr := ensureCLI(t, serverWithCLI(t, testBundleV1), m)
	if cerr != nil {
		t.Fatal(cerr)
	}
	env := map[string]string{"PATH": "/usr/bin:/bin"}
	codex, _ := cli.apply(protocol.HarnessCodex, env)
	res, err := m.ExecOnce(context.Background(), target.ExecRequest{Command: target.ShellQuote(codex) + " app-server", Shell: true, Env: env})
	if err != nil || res.ExitCode != 127 || !strings.Contains(res.Stderr, "Codex CLI (codex) not found on this machine") {
		t.Fatalf("%+v %v", res, err)
	}
}
