package target

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"sort"
	"strings"
	"sync"
)

// lockedBuffer is a concurrency-safe bytes.Buffer used by SSHTarget.ExecOnce so reading
// partial stdout/stderr after a bounded cancel timeout never races with x/crypto/ssh's
// background channel copy goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// buildSSHEnvExports formats valid environment entries as POSIX `export KEY='value'\n` lines
// sorted deterministically by key. Invalid identifiers are dropped and NUL bytes are stripped.
func buildSSHEnvExports(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if isValidEnvKey(k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		v := strings.ReplaceAll(env[k], "\x00", "")
		b.WriteString("export ")
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(ShellQuote(v))
		b.WriteByte('\n')
	}
	return b.String()
}

func newSSHEnvSentinel() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return "__TON618_ENV_END_" + hex.EncodeToString(raw[:]) + "__"
}

// prepareSSHRemoteCommand constructs the remote `sh -lc ...` command string and an optional
// stdin env prelude. Environment variables (which carry API keys, OAuth tokens, turn tokens,
// and bot secrets) are NEVER placed in the remote command string / argv visible in ps or
// /proc/pid/cmdline, nor in a file on the host: the shell reads them from stdin into a variable
// and evaluates it before the target command executes (TON-370).
func prepareSSHRemoteCommand(merged ExecRequest, extraPath string) (string, []byte) {
	if !merged.Shell {
		merged.Command = SanitizeRemoteCommand(merged.Command)
	}
	noEnv := merged
	noEnv.Env = nil

	exports := buildSSHEnvExports(merged.Env)
	if exports == "" {
		return "sh -lc " + ShellQuote(BuildShellCommand(noEnv, extraPath)), nil
	}

	sentinel := newSSHEnvSentinel()
	prelude := []byte(exports + sentinel + "\n")

	var script strings.Builder
	script.WriteString("_ton618_env=\n_ton618_ok=0\n")
	script.WriteString("while IFS= read -r _ton618_l; do\n")
	script.WriteString(`  if [ "$_ton618_l" = ` + ShellQuote(sentinel) + ` ]; then` + "\n")
	script.WriteString("    _ton618_ok=1\n")
	script.WriteString("    break\n")
	script.WriteString("  fi\n")
	script.WriteString("  _ton618_env=\"$_ton618_env$_ton618_l\n\"\n")
	script.WriteString("done\n")
	script.WriteString(`[ "$_ton618_ok" = 1 ] || exit 1` + "\n")

	if extraPath != "" {
		script.WriteString(`export PATH="` + extraPath + `:$PATH"` + "\n")
	}
	if merged.Cwd != "" {
		script.WriteString("cd " + ShellPathExpr(merged.Cwd) + " || exit $?\n")
	}
	script.WriteString(`eval "$_ton618_env" || exit $?` + "\n")
	script.WriteString("unset _ton618_env _ton618_l _ton618_ok\n")

	if merged.Shell {
		script.WriteString(merged.Command)
	} else {
		quoted := make([]string, 0, 1+len(merged.Args))
		quoted = append(quoted, ShellQuote(merged.Command))
		for _, a := range merged.Args {
			quoted = append(quoted, ShellQuote(a))
		}
		script.WriteString("exec ")
		script.WriteString(strings.Join(quoted, " "))
	}

	return "sh -lc " + ShellQuote(script.String()), prelude
}

// writeAllWithContext writes all bytes of data to w, invoking onCancel if ctx finishes first
// so a stalled remote channel cannot block ExecStream indefinitely.
func writeAllWithContext(ctx context.Context, w io.Writer, data []byte, onCancel func()) error {
	if len(data) == 0 {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.Write(data)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		if onCancel != nil {
			onCancel()
		}
		return ctx.Err()
	}
}
