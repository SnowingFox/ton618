package sandbox

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// AgentDownloadPath is the server route a sandbox downloads the agent (ton618-daemon, linux)
// from when its template doesn't carry one: GET <server>/api/cloud/agent/ton618-daemon?arch=…
const AgentDownloadPath = "/api/cloud/agent/ton618-daemon"

// prepareScript runs as root before the agent starts (injection step 1, "Bootstrap agent"):
//   - /workspace exists and belongs to the sandbox user (E2B's base template has none);
//   - the agent is on PATH: kept when the template has it, else downloaded from this server
//     (checksum verified when the server sends one);
//   - git asks the agent for credentials (the server's grant broker), never a token on disk.
//
// It is idempotent: a resumed sandbox runs it again cheaply.
func prepareScript(serverBase string) string {
	q := func(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }
	return `set -eu
u=$(getent passwd 1000 | cut -d: -f1 || true); [ -n "$u" ] || u=user
mkdir -p /workspace /var/lib/ton618 /opt/ton618/bin
chown "$u:$u" /workspace /var/lib/ton618 2>/dev/null || true
if ! command -v ton618-daemon >/dev/null 2>&1 && [ ! -x /opt/ton618/bin/ton618-daemon ]; then
  base=` + q(serverBase) + `
  [ -n "$base" ] || { echo "the agent is not in this template and the server has no URL sandboxes can reach" >&2; exit 4; }
  case "$(uname -m)" in aarch64|arm64) arch=arm64 ;; *) arch=amd64 ;; esac
  tmp=$(mktemp)
  hdr=$(mktemp)
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 2 -D "$hdr" -o "$tmp" "$base` + AgentDownloadPath + `?arch=$arch"
  else
    wget -q -S -O "$tmp" "$base` + AgentDownloadPath + `?arch=$arch" 2>"$hdr"
  fi
  want=$(grep -i '^ *x-checksum-sha256:' "$hdr" | tail -n1 | awk '{print $2}' | tr -d '\r' || true)
  if [ -n "$want" ]; then
    got=$(sha256sum "$tmp" | awk '{print $1}')
    [ "$got" = "$want" ] || { echo "agent checksum mismatch" >&2; exit 5; }
  fi
  install -m 0755 "$tmp" /opt/ton618/bin/ton618-daemon
  rm -f "$tmp" "$hdr"
fi
command -v ton618-daemon >/dev/null 2>&1 || ln -sf /opt/ton618/bin/ton618-daemon /usr/local/bin/ton618-daemon
git config --system credential.helper "ton618-daemon credential" 2>/dev/null || true
git config --system credential.useHttpPath true 2>/dev/null || true
git config --system --add safe.directory '*' 2>/dev/null || true
echo ok`
}

// HarnessInstall maps a harness to the CLI it needs and how to install it globally (as root)
// when the template doesn't carry it.
var HarnessInstall = map[string][2]string{
	"claude-code": {"claude", "npm install -g --no-audit --no-fund @anthropic-ai/claude-code"},
	"codex":       {"codex", "npm install -g --no-audit --no-fund @openai/codex"},
	"opencode":    {"opencode", "npm install -g --no-audit --no-fund opencode-ai"},
}

// EnsureHarness installs the harness CLI in the sandbox when it is missing (root, global).
func (s *Service) EnsureHarness(ctx context.Context, st *Started, harness string) (installed bool, err error) {
	h, ok := HarnessInstall[harness]
	if !ok {
		return false, nil
	}
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil || e.driver.Capabilities().Isolation == IsolationNone {
		return false, nil
	}
	script := `if command -v ` + h[0] + ` >/dev/null 2>&1 || [ -x /usr/local/bin/` + h[0] + ` ]; then echo present; exit 0; fi
command -v npm >/dev/null 2>&1 || { echo "npm is not in this template" >&2; exit 4; }
` + h[1] + ` >/tmp/ton618-harness-install.log 2>&1 || { tail -n 5 /tmp/ton618-harness-install.log >&2; exit 5; }
echo installed`
	cctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", script}, User: "root", Cwd: "/", Timeout: 6 * time.Minute})
	if err != nil {
		return false, err
	}
	if res.ExitCode != 0 {
		return false, fmt.Errorf("install %s: exit %d: %s", h[0], res.ExitCode, lastLine(firstNonEmpty(res.Stderr, res.Stdout, "failed")))
	}
	return strings.Contains(res.Stdout, "installed"), nil
}

// prepare makes the sandbox ready for the agent (see prepareScript).
func (s *Service) prepare(ctx context.Context, st *Started, e *svcEntry) error {
	if s.noPrepare || e == nil || e.driver == nil || e.driver.Capabilities().Isolation == IsolationNone {
		// No isolation (the local fake): commands run on the server's own host as its user.
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", prepareScript(s.serverBase)}, User: "root", Cwd: "/", Timeout: 3 * time.Minute})
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		return fmt.Errorf("exit %d: %s", res.ExitCode, lastLine(msg))
	}
	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
