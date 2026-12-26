package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// Side questions and summaries are answers from text alone. Codex has no single switch for that, and in its read-only sandbox
// it still runs commands. So the shell, apps and plugins go off as features, the person's MCP servers one by one, and nothing
// can be approved: with "on-request" a reviewer from the person's own settings could let a change through.

// codexAnswerArgs is codexConfigArgs for an answer from text alone. The MCP servers are not in it, see codexServers.
func codexAnswerArgs(req TurnRequest) []string {
	args := codexConfigArgs(req)
	for _, feature := range []string{"shell_tool", "unified_exec", "apps", "plugins", "image_generation"} {
		args = append(args, "-c", "features."+feature+"=false")
	}
	return append(args, "-c", `approval_policy="never"`)
}

// startCodexAnswer starts an app-server for one answer and returns the names of the MCP servers it would use.
func startCodexAnswer(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest) (*jsonRPCConn, []string, error) {
	env, err := codexAppEnv(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	proc, err := execTarget.ExecStream(ctx, target.ExecRequest{
		Command: codexCommand(req),
		Args:    append([]string{"app-server", "--listen", "stdio://"}, codexAnswerArgs(req)...),
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return nil, nil, err
	}
	conn := newJSONRPCConn(proc)
	servers, err := codexServers(ctx, conn, req.Cwd)
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, servers, nil
}

func codexServers(ctx context.Context, conn *jsonRPCConn, cwd string) ([]string, error) {
	if _, err := conn.Call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "ton618", "version": "0.2.1"},
		"capabilities": map[string]any{},
	}); err != nil {
		return nil, err
	}
	_ = conn.Notify("initialized", map[string]any{})
	raw, err := conn.Call(ctx, "config/read", map[string]any{"cwd": cwd})
	if err != nil {
		return nil, err
	}
	var read struct {
		Config *struct {
			Servers map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	if err := json.Unmarshal(raw, &read); err != nil {
		return nil, fmt.Errorf("codex config/read: %w", err)
	}
	if read.Config == nil { // which servers there are is not known
		return nil, errors.New("codex config/read: no config in the answer")
	}
	names := make([]string, 0, len(read.Config.Servers))
	for name := range read.Config.Servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// codexServersOff is the config of a thread that uses none of servers.
func codexServersOff(servers []string) map[string]any {
	off := make(map[string]any, len(servers))
	for _, name := range servers {
		off[name] = map[string]any{"enabled": false}
	}
	return map[string]any{"mcp_servers": off}
}

// codexExecAnswerArgs is codexAnswerArgs for `codex exec`, with the MCP servers off as well. Their names come from a short
// app-server: `codex mcp list` waits for each server.
func codexExecAnswerArgs(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest) ([]string, error) {
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second+shellFilesLimit(req))
	defer cancel()
	conn, servers, err := startCodexAnswer(readCtx, execTarget, req)
	if err != nil {
		return nil, fmt.Errorf("read codex settings: %w", err)
	}
	_ = conn.Close()
	args := codexAnswerArgs(req)
	if len(servers) == 0 {
		return args, nil
	}
	off := make([]string, 0, len(servers))
	for _, name := range servers {
		off = append(off, tomlString(name)+"={enabled=false}")
	}
	return append(args, "-c", "mcp_servers={"+strings.Join(off, ",")+"}"), nil
}
