package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	claudeMCPTempPrefix = "ton618-mcp."
	claudeMCPFileName   = "mcp.json"
	claudeMCPPathMarker = "__TON618_MCP_PATH__:"
)

func buildClaudeMCPConfigJSON(servers []protocol.MCPServer) string {
	mcpMap := make(map[string]any)
	for _, s := range servers {
		if !s.Enabled || strings.TrimSpace(s.Name) == "" {
			continue
		}
		entry := map[string]any{}
		switch strings.ToLower(s.Transport) {
		case "http", "sse", "streamable_http":
			entry["type"] = s.Transport
			entry["url"] = s.URL
			if len(s.Headers) > 0 {
				entry["headers"] = s.Headers
			}
		default:
			entry["command"] = s.Command
			if len(s.Args) > 0 {
				entry["args"] = s.Args
			}
			if len(s.Env) > 0 {
				entry["env"] = s.Env
			}
		}
		mcpMap[s.Name] = entry
	}
	if len(mcpMap) == 0 {
		return ""
	}
	raw, err := json.Marshal(map[string]any{"mcpServers": mcpMap})
	if err != nil {
		return ""
	}
	return string(raw)
}

// writeClaudeMCPConfigFile writes the Claude Code MCP JSON config (which may contain secret
// headers and env vars) to a mode-0600 file inside a mode-0700 temp directory on execTarget
// so secrets never appear on claude's command line / ps / /proc/pid/cmdline.
// The returned cleanup function is idempotent and removes the temp directory on exit.
func writeClaudeMCPConfigFile(
	ctx context.Context,
	execTarget target.ExecutionTarget,
	servers []protocol.MCPServer,
) (string, func(), error) {
	noop := func() {}
	mcpJSON := buildClaudeMCPConfigJSON(servers)
	if mcpJSON == "" {
		return "", noop, nil
	}

	if _, isLocal := execTarget.(*target.LocalTarget); isLocal {
		dir, err := os.MkdirTemp("", claudeMCPTempPrefix+"*")
		if err != nil {
			return "", noop, fmt.Errorf("create temp mcp config dir: %w", err)
		}
		_ = os.Chmod(dir, 0o700)
		fp := filepath.Join(dir, claudeMCPFileName)
		if err := os.WriteFile(fp, []byte(mcpJSON), 0o600); err != nil {
			_ = os.RemoveAll(dir)
			return "", noop, fmt.Errorf("write temp mcp config: %w", err)
		}
		_ = os.Chmod(fp, 0o600)
		var once sync.Once
		return fp, func() {
			once.Do(func() { _ = os.RemoveAll(dir) })
		}, nil
	}

	// Remote targets (SSH, Docker, remote daemon/sandbox): stream JSON over stdin into a
	// mode-0600 file inside a mode-0700 temp directory so secrets never appear in remote argv.
	script := `umask 077 && d=$(mktemp -d "${TMPDIR:-/tmp}/` + claudeMCPTempPrefix + `XXXXXX") && { f="$d/` + claudeMCPFileName + `"; cat >"$f" && chmod 600 "$f" && printf '` + claudeMCPPathMarker + `%s\n' "$f" || { rm -rf -- "$d"; exit 1; }; }`
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := execTarget.ExecOnce(writeCtx, target.ExecRequest{
		Command: script,
		Shell:   true,
		Stdin:   []byte(mcpJSON),
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return "", noop, fmt.Errorf("stage remote mcp config: %w", err)
	}
	if res == nil || res.ExitCode != 0 {
		msg := ""
		if res != nil {
			msg = strings.TrimSpace(firstNonEmpty(res.Stderr, res.Stdout))
			if msg == "" {
				msg = fmt.Sprintf("exit status %d", res.ExitCode)
			}
		} else {
			msg = "empty result"
		}
		return "", noop, fmt.Errorf("stage remote mcp config: %s", msg)
	}
	remotePath := extractMarkedLine(res.Stdout, claudeMCPPathMarker)
	if remotePath == "" || strings.ContainsAny(remotePath, "\r\n\x00") {
		return "", noop, errors.New("stage remote mcp config: missing temp file path")
	}
	remoteDir := path.Dir(remotePath)
	if !strings.HasPrefix(path.Base(remoteDir), claudeMCPTempPrefix) || path.Base(remotePath) != claudeMCPFileName {
		return "", noop, fmt.Errorf("stage remote mcp config: unexpected temp path %q", remotePath)
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cleanCancel()
			_, _ = execTarget.ExecOnce(cleanCtx, target.ExecRequest{
				Command: "rm",
				Args:    []string{"-rf", "--", remoteDir},
				Timeout: 5 * time.Second,
			})
		})
	}
	return remotePath, cleanup, nil
}

func extractMarkedLine(stdout, marker string) string {
	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], marker) {
			return strings.TrimSpace(strings.TrimPrefix(lines[i], marker))
		}
	}
	return ""
}
