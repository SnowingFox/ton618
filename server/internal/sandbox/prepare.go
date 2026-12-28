package sandbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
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
` + gitCredentialSetup + `git config --system --add safe.directory '*' 2>/dev/null || true
echo ok`
}

// gitCredentialSetup makes git ask the agent for credentials. git runs a helper as written only when it
// is an absolute path or starts with "!"; it looks for any other as "git credential-<helper>". The
// absolute path also works when a turn has a PATH of its own.
const gitCredentialSetup = `daemon=$(command -v ton618-daemon || echo /opt/ton618/bin/ton618-daemon)
git config --system credential.helper "$daemon credential" 2>/dev/null || true
git config --system credential.useHttpPath true 2>/dev/null || true
`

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

// EnsureHarness verifies that the harness CLI is runnable under the sandbox daemon's own execution
// identity (`User: ""` — matching lifecycle_resume.go:223 / envd default user) and installs it
// globally (as root, through the template's npm registry) only when missing, then re-verifies
// readiness under the daemon's execution identity (TON-209, L2).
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
	meta := CallMeta{RequestID: st.Row.RequestID}

	// Step 1: check readiness directly under the daemon's own execution identity (User: "").
	checkCtx, cancelCheck := context.WithTimeout(ctx, 30*time.Second)
	checkRes, checkErr := e.driver.Exec(checkCtx, meta, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", harnessReadinessScript(h[0])}, Cwd: "/workspace", Timeout: 30 * time.Second})
	cancelCheck()
	if checkErr == nil && checkRes.ExitCode == 0 && strings.Contains(checkRes.Stdout, "present") {
		return out, nil
	}

	// Step 2: link an existing global install or install globally as root.
	installCtx, cancelInstall := context.WithTimeout(ctx, 6*time.Minute)
	instRes, instErr := e.driver.Exec(installCtx, meta, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", harnessInstallScript(h[0], h[1])}, User: "root", Cwd: "/", Timeout: 6 * time.Minute})
	cancelInstall()
	if instErr != nil {
		return out, instErr
	}
	if instRes.ExitCode != 0 {
		return out, fmt.Errorf("install %s: exit %d: %s", h[0], instRes.ExitCode, lastLine(firstNonEmpty(instRes.Stderr, instRes.Stdout, "failed")))
	}
	out.Installed = strings.Contains(instRes.Stdout, "installed")

	// Step 3: re-verify readiness under the daemon's actual execution identity (User: "").
	verifyCtx, cancelVerify := context.WithTimeout(ctx, 30*time.Second)
	verifyRes, verifyErr := e.driver.Exec(verifyCtx, meta, st.Conn,
		ExecSpec{Cmd: []string{"/bin/bash", "-c", harnessReadinessScript(h[0])}, Cwd: "/workspace", Timeout: 30 * time.Second})
	cancelVerify()
	if verifyErr != nil {
		return out, fmt.Errorf("verify %s as sandbox agent user: %w", h[0], verifyErr)
	}
	if verifyRes.ExitCode != 0 || !strings.Contains(verifyRes.Stdout, "present") {
		return out, fmt.Errorf("%s is not runnable under sandbox agent execution user: %s", h[0], lastLine(firstNonEmpty(verifyRes.Stderr, verifyRes.Stdout, "not ready")))
	}
	return out, nil
}

// harnessReadinessScript runs under the daemon's own execution identity (User: "") and verifies
// bin is both discoverable and runnable (`--version`) with the agent's standard PATH.
func harnessReadinessScript(bin string) string {
	return `export PATH="$HOME/.local/bin:$HOME/.bun/bin:$HOME/.claude/local:$HOME/.npm-global/bin:/usr/local/bin:$PATH"
command -v ` + bin + ` >/dev/null 2>&1 && ` + bin + ` --version >/dev/null 2>&1 && echo present`
}

// harnessInstallScript runs as root ONLY when the agent-identity readiness check failed: links a
// global/npm install into /usr/local/bin when present, else installs globally via npm. Prints
// "linked" or "installed"; exit 4 = no npm, 5 = install failed, 6 = binary missing after install.
func harnessInstallScript(bin, install string) string {
	return `link_existing() {
  if [ -f /usr/local/bin/` + bin + ` ] && [ -x /usr/local/bin/` + bin + ` ]; then return 0; fi
  p=$(npm prefix -g 2>/dev/null) && [ -f "$p/bin/` + bin + `" ] && [ -x "$p/bin/` + bin + `" ] && {
    ln -sf "$p/bin/` + bin + `" /usr/local/bin/` + bin + ` && [ -f /usr/local/bin/` + bin + ` ] && [ -x /usr/local/bin/` + bin + ` ] && return 0
  }
  return 1
}
if link_existing; then echo linked; exit 0; fi
command -v npm >/dev/null 2>&1 || { echo "npm is not in this template" >&2; exit 4; }
log=$(mktemp)
` + install + ` >"$log" 2>&1 || { tail -n 5 "$log" >&2; rm -f "$log"; exit 5; }
rm -f "$log"
link_existing || command -v ` + bin + ` >/dev/null 2>&1 || { echo "` + bin + ` is not on PATH after the install" >&2; exit 6; }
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
	s.uploadAgent(cctx, st, e, meta)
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

// agentFileScript prints the architecture and what agent there is: its checksum where this server and the download put it,
// "template" for one somewhere else, or "none".
const agentFileScript = `uname -m
if [ -x ` + agentFile + ` ]; then sha256sum < ` + agentFile + ` | cut -c1-64
elif command -v ton618-daemon >/dev/null 2>&1; then echo template
else echo none; fi`

const agentFile = "/opt/ton618/bin/ton618-daemon"

// uploadAgent puts this server's build into a sandbox that has no agent (faster than the download, and without the
// sandbox's own network), or another one than it has to run (Options.AgentPinned). A running agent keeps its file.
// st.agentFile is set when the file is what it has to be: this build, or one of the template.
func (s *Service) uploadAgent(ctx context.Context, st *Started, e *svcEntry, meta CallMeta) {
	st.agentFile = ""
	version := ""
	if s.agentVersion != nil {
		version = s.agentVersion() // before the build is read: a build that is newer than this is only tried once more
	}
	fw, ok := e.driver.(FileWriter)
	if !ok || s.agentBinary == nil {
		return
	}
	probe, err := e.driver.Exec(ctx, meta, st.Conn, ExecSpec{Cmd: []string{"/bin/bash", "-c", agentFileScript}, User: "root", Cwd: "/", Timeout: 30 * time.Second})
	is := strings.Fields(probe.Stdout)
	if err != nil || probe.ExitCode != 0 || len(is) != 2 || (is[1] != "none" && is[1] != "template" && !s.agentPinned) {
		return
	}
	if is[1] == "template" {
		st.agentFile = version
		return
	}
	arch := "amd64"
	if is[0] == "aarch64" || is[0] == "arm64" {
		arch = "arm64"
	}
	bin, err := s.agentBinary(arch)
	if err != nil || len(bin) == 0 {
		return
	}
	if is[1] != fmt.Sprintf("%x", sha256.Sum256(bin)) {
		if err := fw.WriteFile(ctx, meta, st.Conn, agentFile, bin, "root"); err != nil {
			s.logSandbox(st.Row, "upload agent: %v (it runs the one that is there, or downloads it)", err)
			if errors.Is(err, ErrUnsupported) {
				st.agentFile = version // its service takes no files, so another start would change nothing
			}
			return
		}
	}
	st.agentFile = version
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

// startTestSandbox starts a sandbox for a connection test, in which nobody works. It takes its place at the service like any
// other, and its row ends it.
func (s *Service) startTestSandbox(ctx context.Context, e *svcEntry, reqID string) (*Started, error) {
	switch {
	case !s.keepsWork(ctx, e):
		return nil, ErrServiceDeletes
	case !s.hasDisk(e, createDiskFloor), !s.balanceFor(ctx, e, s.cfg.Person.Owner):
		return nil, ErrCloudFull
	}
	row := db.CloudSandboxRow{ID: NewSandboxID(), RequestID: reqID, Kind: string(protocol.CloudSandboxKindTest), Size: s.cfg.DefaultSize, StartedFrom: "template", RequestedAt: s.now()}
	ev := func(typ string) db.CloudEventRow {
		return db.CloudEventRow{Type: typ, ActorKind: protocol.CloudActorSystem}
	}
	outcome, err := s.db.AdmitCreateCloudSandbox(ctx, row, db.CloudLimits{ServiceKept: s.cfg.MaxKeptService}, s.serviceAdmissions([]*svcEntry{e}, row.Size),
		ev(protocol.CloudEventRequested), ev(protocol.CloudEventCreating))
	switch {
	case err != nil:
		return nil, heldStart(err, row)
	case outcome.RefusedCode != "":
		return nil, errors.New(outcome.Row.Error)
	}
	st, err := s.callCreate(ctx, StartRequest{Kind: protocol.CloudSandboxKindTest}, e, outcome.Row, nil, 1)
	if err != nil {
		err = fmt.Errorf("start a test sandbox: %w", err)
	}
	return st, err
}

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
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	st, err := s.startTestSandbox(cctx, e, reqID)
	if st != nil {
		defer s.discard(st.Row, protocol.CloudEndRequest, "the connection test is over")
	}
	if err != nil {
		step.Error = err.Error()
		return step
	}
	base := s.serverBase
	script := `set -u
code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 "$1/api/health" 2>/dev/null || wget -q -S -O /dev/null -T 15 "$1/api/health" 2>&1 | awk '/HTTP\//{c=$2} END{print c}')
[ "$code" = 200 ] || { echo "GET $1/api/health from a sandbox: ${code:-no answer}" >&2; exit 1; }
ws=$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dG9uNjE4dGVzdA==' "$1/ws/nodes" 2>/dev/null || echo 000)
case "$ws" in 101|400|401|403) ;; *) echo "/ws/nodes from a sandbox: $ws" >&2; exit 1 ;; esac
echo ok`
	res, err := e.driver.Exec(cctx, CallMeta{RequestID: reqID}, st.Conn, ExecSpec{Cmd: []string{"/bin/bash", "-c", script, "ton618-test", base}, Cwd: "/", Timeout: time.Minute})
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
