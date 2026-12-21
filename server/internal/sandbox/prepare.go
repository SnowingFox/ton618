package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// AgentDownloadPath is the server route a sandbox downloads the agent (ton618-daemon, linux)
// from when its template doesn't carry one: GET <server>/api/cloud/agent/ton618-daemon?arch=…
const AgentDownloadPath = "/api/cloud/agent/ton618-daemon"

// prepareScript runs as root before the agent starts (injection step 1, "Bootstrap agent"):
//   - sets a neutral hostname (e.g. "cloud") on microVM providers that boot with their own;
//   - /workspace exists and belongs to the sandbox user (E2B's base template has none);
//   - the agent is on PATH: kept when the template has it, else downloaded from this server
//     (checksum verified when the server sends one);
//   - git asks the agent for credentials (the server's grant broker), never a token on disk.
//
// It is idempotent: a resumed sandbox runs it again cheaply.
func prepareScript(agentURL, hostname string) string {
	q := func(v string) string { return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'" }
	host := strings.ToLower(strings.TrimSpace(hostname))
	if !ValidHostname(host) {
		host = DefaultSandboxHostname
	}
	return `set -eu
h=` + q(host) + `
if [ "$(hostname 2>/dev/null || true)" != "$h" ]; then
  hostname "$h" 2>/dev/null || true
  printf '%s\n' "$h" > /etc/hostname 2>/dev/null || true
  grep -Eq "(^|[[:space:]])${h}([[:space:]]|\$)" /etc/hosts 2>/dev/null || printf '127.0.0.1 %s\n' "$h" >> /etc/hosts 2>/dev/null || true
fi
u=$(getent passwd 1000 | cut -d: -f1 || true); [ -n "$u" ] || u=user
mkdir -p /workspace /var/lib/ton618 /opt/ton618/bin
chown "$u:$u" /workspace /var/lib/ton618 2>/dev/null || true
[ -s /opt/ton618/bin/ton618-daemon ] && chmod 0755 /opt/ton618/bin/ton618-daemon
if ! command -v ton618-daemon >/dev/null 2>&1 && [ ! -x /opt/ton618/bin/ton618-daemon ]; then
  url=` + q(agentURL) + `
  [ -n "$url" ] || { echo "the agent is not in this template and the server has no URL sandboxes can reach" >&2; exit 4; }
  case "$(uname -m)" in aarch64|arm64) arch=arm64 ;; *) arch=amd64 ;; esac
  url=$(printf '%s' "$url" | sed "s/{arch}/$arch/g")
  tmp=$(mktemp)
  hdr=$(mktemp)
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 2 -D "$hdr" -o "$tmp" "$url"
  else
    wget -q -S -O "$tmp" "$url" 2>"$hdr"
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

// HarnessResult says what EnsureHarness found: the CLI and whether it had to install it.
type HarnessResult struct {
	Binary    string // "opencode"
	Installed bool
}

// EnsureHarness checks that the harness CLI is in the sandbox and installs it (root, global,
// through the template's npm registry) when it is missing (TON-209: a missing CLI must fail the
// turn early with a clear line, never with "fork/exec …: no such file or directory").
func (s *Service) EnsureHarness(ctx context.Context, st *Started, harness string) (HarnessResult, error) {
	h, ok := HarnessInstall[harness]
	if !ok {
		return HarnessResult{}, nil
	}
	out := HarnessResult{Binary: h[0]}
	e := s.entry(st.Row.ServiceID)
	if e == nil || e.driver == nil || e.driver.Capabilities().Isolation == IsolationNone {
		return out, nil
	}
	script := harnessScript(h[0], h[1])
	cctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: st.Row.RequestID}, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", script}, User: "root", Cwd: "/", Timeout: 6 * time.Minute})
	if err != nil {
		return out, err
	}
	if res.ExitCode != 0 {
		return out, fmt.Errorf("install %s: exit %d: %s", h[0], res.ExitCode, lastLine(firstNonEmpty(res.Stderr, res.Stdout, "failed")))
	}
	out.Installed = strings.Contains(res.Stdout, "installed")
	return out, nil
}

// harnessScript finds bin and verifies it actually runs under the sandbox agent execution user
// (not merely root), else installs it globally and verifies execution under that user (L2).
// Prints "present" or "installed"; exit 4 = no npm, 5 = install failed, 6 = installed but not runnable.
func harnessScript(bin, install string) string {
	return `u=$(getent passwd 1000 | cut -d: -f1 || true); [ -n "$u" ] || u=user
run_as_agent() {
  if [ "$(id -u)" = "0" ] && id "$u" >/dev/null 2>&1; then
    su -s /bin/sh "$u" -c "$1" >/dev/null 2>&1
  else
    sh -c "$1" >/dev/null 2>&1
  fi
}
check_runnable() {
  run_as_agent 'PATH="$HOME/.local/bin:/usr/local/bin:$PATH"; command -v ` + bin + ` >/dev/null 2>&1 && ` + bin + ` --version >/dev/null 2>&1'
}
find_bin() {
  if check_runnable; then return 0; fi
  for cand in /usr/local/bin/` + bin + ` "$HOME/.local/bin/` + bin + `"; do
    if [ -f "$cand" ] && [ -x "$cand" ]; then
      if [ "$cand" != "/usr/local/bin/` + bin + `" ]; then
        ln -sf "$cand" /usr/local/bin/` + bin + ` || continue
      fi
      check_runnable && return 0
    fi
  done
  p=$(npm prefix -g 2>/dev/null) && [ -f "$p/bin/` + bin + `" ] && [ -x "$p/bin/` + bin + `" ] && {
    ln -sf "$p/bin/` + bin + `" /usr/local/bin/` + bin + ` && check_runnable && return 0
  }
  return 1
}
if find_bin; then echo present; exit 0; fi
command -v npm >/dev/null 2>&1 || { echo "npm is not in this template" >&2; exit 4; }
` + install + ` >/tmp/ton618-harness-install.log 2>&1 || { tail -n 5 /tmp/ton618-harness-install.log >&2; exit 5; }
find_bin || { echo "` + bin + ` is not runnable as $u after the install" >&2; exit 6; }
echo installed`
}

// prepare makes the sandbox ready for the agent (see prepareScript).
func (s *Service) prepare(ctx context.Context, st *Started, e *svcEntry) error {
	if s.noPrepare || e == nil || e.driver == nil || e.driver.Capabilities().Isolation == IsolationNone {
		// No isolation (the local fake): commands run on the server's own host as its user.
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	meta := CallMeta{RequestID: st.Row.RequestID}
	// Upload the agent when the template has none and this server has the build (faster and
	// independent of the sandbox's outbound network); else the script downloads it.
	if fw, ok := e.driver.(FileWriter); ok && s.agentBinary != nil {
		probe, perr := e.driver.Exec(cctx, meta, st.Conn, ExecSpec{Cmd: []string{"/bin/bash", "-c",
			`if command -v ton618-daemon >/dev/null 2>&1 || [ -x /opt/ton618/bin/ton618-daemon ]; then echo present; else uname -m; fi`}, User: "root", Cwd: "/", Timeout: 30 * time.Second})
		if perr == nil && probe.ExitCode == 0 && !strings.Contains(probe.Stdout, "present") {
			arch := "amd64"
			if m := strings.TrimSpace(probe.Stdout); m == "aarch64" || m == "arm64" {
				arch = "arm64"
			}
			if bin, berr := s.agentBinary(arch); berr == nil && len(bin) > 0 {
				if werr := fw.WriteFile(cctx, meta, st.Conn, "/opt/ton618/bin/ton618-daemon", bin, "root"); werr != nil {
					s.logSandbox(st.Row, "upload agent: %v (the sandbox downloads it)", werr)
				}
			}
		}
	}
	res, err := e.driver.Exec(cctx, meta, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", prepareScript(s.agentURL(), s.sandboxHostname())}, User: "root", Cwd: "/", Timeout: 3 * time.Minute})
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

// agentURL is where sandboxes download the agent from ("{arch}" placeholder).
func (s *Service) agentURL() string {
	if u := strings.TrimSpace(s.cfg.AgentURL); u != "" {
		return u
	}
	if s.serverBase == "" {
		return ""
	}
	return s.serverBase + AgentDownloadPath + "?arch={arch}"
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// ErrNoServerURL: sandboxes on a remote endpoint have no address to reach this server at.
var ErrNoServerURL = errors.New("TON618_CLOUD_SERVER_URL (or TON618_PUBLIC_URL) is not set: sandboxes can't reach this server")

// testServerReachable starts a short-lived sandbox on the service and checks, from inside it,
// that TON618_CLOUD_SERVER_URL answers /api/health and /ws/nodes upgrades (the admin "Test
// connection"; it costs a few seconds of sandbox time).
func (s *Service) testServerReachable(ctx context.Context, e *svcEntry, reqID string) protocol.CloudServiceTestStep {
	step := protocol.CloudServiceTestStep{Name: "server"}
	if e.driver.Capabilities().Isolation == IsolationNone {
		step.OK = true
		return step
	}
	if s.serverBase == "" {
		step.Error = ErrNoServerURL.Error()
		return step
	}
	t0 := s.now()
	size, _ := s.sizeFor(e, s.cfg.DefaultSize)
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	conn, _, _, err := e.driver.Create(cctx, CallMeta{RequestID: reqID}, CreateSpec{Key: "test-" + reqID, Template: firstNonEmpty(size.Template, s.serviceTemplate(e)),
		Hostname: s.sandboxHostname(), Size: size, Timeout: 2 * time.Minute, OnTimeout: OnTimeoutKill, Metadata: map[string]string{"ton618.scope": s.scope, "ton618.kind": "test", "ton618.request": reqID}})
	if err != nil {
		step.Error = "start a test sandbox: " + err.Error()
		return step
	}
	defer func() {
		kctx, kcancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer kcancel()
		_, _ = e.driver.Kill(kctx, CallMeta{RequestID: reqID}, conn.Ref)
	}()
	base := s.serverBase
	script := `set -u
code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "$1/api/health" 2>/dev/null || wget -q -S -O /dev/null -T 15 "$1/api/health" 2>&1 | awk '/HTTP\//{c=$2} END{print c}')
[ "$code" = 200 ] || { echo "GET $1/api/health from a sandbox: ${code:-no answer}" >&2; exit 1; }
ws=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dG9uNjE4dGVzdA==' "$1/ws/nodes" 2>/dev/null || echo 000)
case "$ws" in 101|400|401|403) ;; *) echo "/ws/nodes from a sandbox: $ws" >&2; exit 1 ;; esac
echo ok`
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: reqID}, conn, ExecSpec{Cmd: []string{"/bin/bash", "-c", script, "ton618-test", base}, Cwd: "/", Timeout: time.Minute})
	step.MS = s.now().Sub(t0).Milliseconds()
	switch {
	case err != nil:
		step.Error = "exec in the test sandbox: " + err.Error()
	case res.ExitCode != 0:
		step.Error = lastLine(firstNonEmpty(res.Stderr, res.Stdout, "unreachable"))
	default:
		step.OK = true
	}
	return step
}
