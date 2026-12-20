package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func testSecretMCPServers() []protocol.MCPServer {
	return []protocol.MCPServer{
		{
			Name:      "secret-http-mcp",
			Enabled:   true,
			Transport: "http",
			URL:       "https://mcp.example.com/sse",
			Headers: map[string]string{
				"Authorization": "Bearer mcp-header-secret-xyz",
				"X-API-Key":     "mcp-x-api-key-999",
			},
		},
		{
			Name:      "secret-stdio-mcp",
			Enabled:   true,
			Transport: "stdio",
			Command:   "node",
			Args:      []string{"server.js"},
			Env: map[string]string{
				"MCP_DB_PASSWORD": "mcp-env-secret-password-123",
			},
		},
		{
			Name:      "disabled-mcp",
			Enabled:   false,
			Transport: "http",
			URL:       "https://disabled.example.com",
		},
	}
}

// TON-284: buildClaudeArgs must NEVER inline raw MCP JSON or MCP secrets into claude's argv.
func TestBuildClaudeArgsNeverInlinesMCPSecrets(t *testing.T) {
	args := buildClaudeArgs(TurnRequest{
		Cwd:        "/tmp",
		MCPServers: testSecretMCPServers(),
	})
	joined := strings.Join(args, " ")
	for _, forbidden := range []string{
		"mcp-header-secret-xyz",
		"mcp-x-api-key-999",
		"mcp-env-secret-password-123",
		"mcpServers",
		"--mcp-config",
	} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("buildClaudeArgs leaked %q into argv: %v", forbidden, args)
		}
	}
}

// writeStubClaudeBinary installs a stub `claude` executable in dir that records its argv,
// inspects the --mcp-config file path + permissions + JSON contents, writes a record file,
// and emits a valid Claude stream-json result frame.
func writeStubClaudeBinary(t *testing.T, binDir, recordPath string) {
	t.Helper()
	script := `#!/bin/sh
set -eu
out=` + target.ShellQuote(recordPath) + `
mcp_path=""
prev=""
printf 'ARGV:' >"$out"
for a in "$@"; do
  printf '%s\n' "$a" >>"$out"
  if [ "$prev" = "--mcp-config" ]; then
    mcp_path="$a"
  fi
  prev="$a"
done
printf 'MCP_PATH:%s\n' "$mcp_path" >>"$out"
if [ -n "$mcp_path" ] && [ -f "$mcp_path" ]; then
  if stat -f '%Lp' "$mcp_path" >/dev/null 2>&1; then
    mode=$(stat -f '%Lp' "$mcp_path")
    dirmode=$(stat -f '%Lp' "$(dirname "$mcp_path")")
  else
    mode=$(stat -c '%a' "$mcp_path")
    dirmode=$(stat -c '%a' "$(dirname "$mcp_path")")
  fi
  printf 'MCP_MODE:%s\n' "$mode" >>"$out"
  printf 'MCP_DIR_MODE:%s\n' "$dirmode" >>"$out"
  printf 'MCP_BODY:' >>"$out"
  cat "$mcp_path" >>"$out"
  printf '\n' >>"$out"
fi
# Read one stdin line (initialize) and emit a valid result frame.
IFS= read -r _ || true
printf '{"type":"result","subtype":"success","is_error":false,"result":"done","session_id":"sess-mcp-1"}\n'
`
	claudeBin := filepath.Join(binDir, "claude")
	if err := os.WriteFile(claudeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertMCPConfigRecordedAndCleaned(t *testing.T, recordPath string) {
	t.Helper()
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read stub claude record: %v", err)
	}
	text := string(raw)

	// Extract lines before MCP_PATH to verify argv had zero secrets.
	argvSection, rest, ok := strings.Cut(text, "MCP_PATH:")
	if !ok {
		t.Fatalf("missing MCP_PATH in record:\n%s", text)
	}
	for _, secret := range []string{"mcp-header-secret-xyz", "mcp-x-api-key-999", "mcp-env-secret-password-123", "mcpServers"} {
		if strings.Contains(argvSection, secret) {
			t.Fatalf("claude argv leaked %q:\n%s", secret, argvSection)
		}
	}

	var mcpPath, mcpMode, mcpDirMode, mcpBody string
	for _, line := range strings.Split("MCP_PATH:"+rest, "\n") {
		switch {
		case strings.HasPrefix(line, "MCP_PATH:"):
			mcpPath = strings.TrimPrefix(line, "MCP_PATH:")
		case strings.HasPrefix(line, "MCP_MODE:"):
			mcpMode = strings.TrimPrefix(line, "MCP_MODE:")
		case strings.HasPrefix(line, "MCP_DIR_MODE:"):
			mcpDirMode = strings.TrimPrefix(line, "MCP_DIR_MODE:")
		case strings.HasPrefix(line, "MCP_BODY:"):
			mcpBody = strings.TrimPrefix(line, "MCP_BODY:")
		}
	}

	if mcpPath == "" {
		t.Fatalf("claude did not receive --mcp-config file path; record:\n%s", text)
	}
	if mcpMode != "600" {
		t.Fatalf("mcp config file mode = %q, want 600", mcpMode)
	}
	if mcpDirMode != "700" {
		t.Fatalf("mcp config dir mode = %q, want 700", mcpDirMode)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(mcpBody), &parsed); err != nil {
		t.Fatalf("invalid MCP JSON body %q: %v", mcpBody, err)
	}
	servers, ok := parsed["mcpServers"].(map[string]any)
	if !ok || len(servers) != 2 {
		t.Fatalf("unexpected mcpServers map: %#v", parsed)
	}
	if !strings.Contains(mcpBody, "mcp-header-secret-xyz") || !strings.Contains(mcpBody, "mcp-env-secret-password-123") {
		t.Fatalf("expected MCP secrets inside temp config file, got: %s", mcpBody)
	}

	// After turn exit, the temp MCP config file and its parent directory MUST be cleaned up.
	if _, err := os.Stat(mcpPath); !os.IsNotExist(err) {
		t.Fatalf("temp MCP config file %q was not cleaned up (stat err=%v)", mcpPath, err)
	}
	if _, err := os.Stat(filepath.Dir(mcpPath)); !os.IsNotExist(err) {
		t.Fatalf("temp MCP config dir %q was not cleaned up (stat err=%v)", filepath.Dir(mcpPath), err)
	}
}

// TON-284: On LocalTarget, ClaudeRunner writes MCP config JSON to a 0600 temp file (not argv),
// passes its path to --mcp-config, and removes it when the turn finishes.
func TestClaudeRunnerLocalTargetMCPConfigTempFileAndCleanup(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	recordPath := filepath.Join(dir, "record.txt")
	writeStubClaudeBinary(t, binDir, recordPath)

	t.Setenv("HOME", dir)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	local := target.NewLocalTarget(dir, "", map[string]string{
		"PATH": binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	})
	runner := NewClaudeRunner(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	turn, err := runner.StartTurn(ctx, local, TurnRequest{
		TurnID:     "turn-mcp-local",
		Cwd:        dir,
		Prompt:     "hello",
		MCPServers: testSecretMCPServers(),
	}, Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn failed: %v", err)
	}
	out, err := turn.Wait()
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if out.ErrorMessage != "" {
		t.Fatalf("turn outcome error: %+v", out)
	}
	assertMCPConfigRecordedAndCleaned(t, recordPath)
}

// remoteShimTarget wraps a LocalTarget as a distinct (non-*target.LocalTarget) ExecutionTarget
// to exercise the remote target staging/cleanup path (used by SSHTarget, DockerTarget, and daemon
// remoteExecutionTarget) and record every ExecOnce/ExecStream command & argv.
type remoteShimTarget struct {
	inner       *target.LocalTarget
	mu          sync.Mutex
	onceReqs    []target.ExecRequest
	streamReqs  []target.ExecRequest
	failStream  bool
}

func (r *remoteShimTarget) Kind() string { return "ssh" }
func (r *remoteShimTarget) CheckHealth(ctx context.Context) target.HealthStatus {
	return r.inner.CheckHealth(ctx)
}
func (r *remoteShimTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	r.mu.Lock()
	r.onceReqs = append(r.onceReqs, req)
	r.mu.Unlock()
	return r.inner.ExecOnce(ctx, req)
}
func (r *remoteShimTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	r.mu.Lock()
	r.streamReqs = append(r.streamReqs, req)
	fail := r.failStream
	r.mu.Unlock()
	if fail {
		return nil, fmt.Errorf("simulated stream start failure")
	}
	return r.inner.ExecStream(ctx, req)
}
func (r *remoteShimTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return r.inner.ProbeHarnesses(ctx)
}
func (r *remoteShimTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	return r.inner.ListFiles(ctx, cwd, query, limit)
}
func (r *remoteShimTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return r.inner.ListDirs(ctx, query, limit)
}
func (r *remoteShimTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return r.inner.ListBranches(ctx, cwd)
}
func (r *remoteShimTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return r.inner.GitStatusAndDiff(ctx, cwd)
}
func (r *remoteShimTarget) EnsureWorktree(ctx context.Context, repoPath, branch string) (string, error) {
	return r.inner.EnsureWorktree(ctx, repoPath, branch)
}

// TON-284: On remote targets (SSH/Docker/daemon), ClaudeRunner stages MCP config JSON over stdin
// into a mode-0600 file inside a 0700 temp dir on the target, never puts MCP secrets in any
// Command or Args, and cleans up the remote temp file on exit AND on ExecStream start failure.
func TestClaudeRunnerRemoteTargetMCPConfigTempFileAndCleanup(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	remoteTmp := filepath.Join(dir, "remote-tmp")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(remoteTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	recordPath := filepath.Join(dir, "remote-record.txt")
	writeStubClaudeBinary(t, binDir, recordPath)

	t.Setenv("HOME", dir)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	inner := target.NewLocalTarget(dir, "", map[string]string{
		"PATH":   binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"TMPDIR": remoteTmp,
	})
	remote := &remoteShimTarget{inner: inner}
	runner := NewClaudeRunner(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	turn, err := runner.StartTurn(ctx, remote, TurnRequest{
		TurnID:     "turn-mcp-remote",
		Cwd:        dir,
		Prompt:     "hello remote",
		MCPServers: testSecretMCPServers(),
	}, Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn remote failed: %v", err)
	}
	out, err := turn.Wait()
	if err != nil {
		t.Fatalf("Wait remote failed: %v", err)
	}
	if out.ErrorMessage != "" {
		t.Fatalf("remote turn outcome error: %+v", out)
	}

	assertMCPConfigRecordedAndCleaned(t, recordPath)

	// Verify NO ExecOnce or ExecStream command/args ever contained MCP secrets.
	for _, req := range append(remote.onceReqs, remote.streamReqs...) {
		cmdline := req.Command + " " + strings.Join(req.Args, " ")
		for _, secret := range []string{"mcp-header-secret-xyz", "mcp-x-api-key-999", "mcp-env-secret-password-123"} {
			if strings.Contains(cmdline, secret) {
				t.Fatalf("remote exec leaked MCP secret %q in cmd/args: %s", secret, cmdline)
			}
		}
	}

	// Verify failed ExecStream still cleans up the staged remote temp dir.
	remote.failStream = true
	if _, err := runner.StartTurn(ctx, remote, TurnRequest{
		TurnID:     "turn-mcp-remote-fail",
		Cwd:        dir,
		Prompt:     "hello fail",
		MCPServers: testSecretMCPServers(),
	}, Callbacks{}); err == nil {
		t.Fatalf("expected error when ExecStream fails")
	}
	leftovers, _ := filepath.Glob(filepath.Join(remoteTmp, "ton618-mcp.*"))
	if len(leftovers) > 0 {
		t.Fatalf("staged remote MCP config dir leaked after ExecStream failure: %v", leftovers)
	}

	// Verify cancelling a live turn still cleans up the staged remote temp dir (using a fresh
	// cleanup context, not the already-cancelled turnCtx).
	remote.failStream = false
	slowScript := `#!/bin/sh
trap 'exit 0' TERM INT
while IFS= read -r _; do :; done
`
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(slowScript), 0o755); err != nil {
		t.Fatal(err)
	}
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	liveTurn, err := runner.StartTurn(turnCtx, remote, TurnRequest{
		TurnID:     "turn-mcp-remote-cancel",
		Cwd:        dir,
		Prompt:     "hold open",
		MCPServers: testSecretMCPServers(),
	}, Callbacks{})
	if err != nil {
		cancelTurn()
		t.Fatalf("StartTurn live remote failed: %v", err)
	}
	cancelTurn()
	_ = liveTurn.Cancel(context.Background())
	_, _ = liveTurn.Wait()
	leftovers, _ = filepath.Glob(filepath.Join(remoteTmp, "ton618-mcp.*"))
	if len(leftovers) > 0 {
		t.Fatalf("staged remote MCP config dir leaked after turn cancellation: %v", leftovers)
	}
}
