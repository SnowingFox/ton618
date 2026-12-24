package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// RewindCodexThread calls `thread/revert` (or `thread/fork` with `lastTurnId`) on Codex app-server
// to truncate the session before `beforeTurnID`. Returns (newSessionID, ok).
// If unsupported or no session exists, returns ("", false) so the caller can fall back cleanly.
func RewindCodexThread(
	ctx context.Context,
	pool *WarmSessionPool,
	execTarget target.ExecutionTarget,
	req TurnRequest,
	beforeTurnID string,
	prevTurnID string,
	numTurns int,
) (string, bool) {
	sessionID := strings.TrimSpace(req.ProviderSessionID)
	if execTarget == nil || sessionID == "" {
		return "", false
	}

	key := WarmSessionKey{
		Harness:   protocol.HarnessCodex,
		SessionID: sessionID,
		TargetID:  req.TargetID,
	}
	if pool != nil {
		pool.Evict(key)
	}

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	appArgs := append([]string{"app-server", "--listen", "stdio://"}, codexConfigArgs(req)...)
	proc, err := execTarget.ExecStream(callCtx, target.ExecRequest{
		Command: codexCommand(req),
		Args:    appArgs,
		Cwd:     req.Cwd,
		Env:     codexEnv(req),
	})
	if err != nil {
		return "", false
	}
	conn := newJSONRPCConn(proc)
	defer func() { _ = conn.Close() }()

	if _, err := conn.Call(callCtx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "ton618", "title": "TON 618", "version": "0.2.1"},
		"capabilities": map[string]any{},
	}); err != nil {
		return "", false
	}
	_ = conn.Notify("initialized", map[string]any{})

	// Resume thread first so it is loaded in app-server.
	_, _ = conn.Call(callCtx, "thread/resume", map[string]any{
		"threadId":     sessionID,
		"cwd":          req.Cwd,
		"excludeTurns": true, // one line can't carry a long history (TON-381)
	})

	// 1. Prefer native `thread/revert` when we know the exact codex turn ID to drop.
	if strings.TrimSpace(beforeTurnID) != "" {
		if _, err := conn.Call(callCtx, "thread/revert", map[string]any{
			"threadId":     sessionID,
			"beforeTurnId": beforeTurnID,
		}); err == nil {
			return sessionID, true
		}
	}

	// 2. Fallback: `thread/fork` through `prevTurnID` (inclusive), returning the forked threadId.
	if strings.TrimSpace(prevTurnID) != "" {
		if raw, err := conn.Call(callCtx, "thread/fork", map[string]any{
			"threadId":     sessionID,
			"lastTurnId":   prevTurnID,
			"excludeTurns": true,
		}); err == nil {
			if newTID := extractCodexThreadID(raw); newTID != "" {
				return newTID, true
			}
		}
	}

	// 3. Fallback: try legacy `thread/rollback` if present on older Codex builds.
	rollbackTurns := numTurns
	if rollbackTurns < 1 {
		rollbackTurns = 1
	}
	if _, err := conn.Call(callCtx, "thread/rollback", map[string]any{
		"threadId": sessionID,
		"numTurns": rollbackTurns,
	}); err == nil {
		return sessionID, true
	}

	return "", false
}

// AskCodexSideQuestion answers a /btw question using an ephemeral forked Codex session (or read-only exec).
func AskCodexSideQuestion(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, question string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	prompt := "Answer this side question concisely from the conversation context. Do not edit files or run commands.\n\nQuestion: " + question
	imgPaths, cleanupImgs, err := WriteTempImageFilesOnTarget(ctx, execTarget, req.Attachments)
	if err != nil {
		return "", fmt.Errorf("prepare codex btw images: %w", err)
	}
	defer cleanupImgs()

	if req.computerProvider() == "chatgpt" {
		return askCodexAppServerSideQuestion(ctx, execTarget, req, req.ProviderSessionID, prompt, imgPaths)
	}

	// Try ephemeral `thread/fork` + read-only `turn/start` on app-server when we have a session ID.
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		if ans, err := askCodexAppServerSideQuestion(ctx, execTarget, req, sid, prompt, imgPaths); err == nil && strings.TrimSpace(ans) != "" {
			return strings.TrimSpace(ans), nil
		} else if ctx.Err() == nil {
			if err == nil {
				err = &agentCallError{method: "the answer", kind: "empty", err: errors.New("empty answer")}
			}
			logFallback(req, "codex exec for a side question, without the conversation", err)
		}
	}

	// Fallback: one-shot `codex exec --sandbox read-only --json`.
	args := []string{"exec", "--json", "--sandbox", "read-only"}
	args = append(args, codexConfigArgs(req)...)
	if model := codexEffectiveModelID(req); model != "" {
		args = append(args, "-m", model)
	}
	for _, fp := range imgPaths {
		args = append(args, "-i", fp)
	}
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		prompt = "<conversation_context>\n" + instr + "\n</conversation_context>\n\n" + prompt
	}
	var stdin []byte
	if len(prompt) > maxPromptArgBytes {
		args = append(args, "-")
		stdin = []byte(prompt)
	} else {
		args = append(args, prompt)
	}

	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: codexCommand(req),
		Args:    args,
		Cwd:     req.Cwd,
		Env:     codexEnv(req),
		Stdin:   stdin,
		Timeout: 110 * time.Second,
	})
	if err != nil {
		return "", fmt.Errorf("codex btw exec: %w", err)
	}
	var finalText strings.Builder
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Item *struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "item.completed" && ev.Item != nil && ev.Item.Type == "agent_message" {
			finalText.WriteString(ev.Item.Text)
		}
	}
	if ans := strings.TrimSpace(finalText.String()); ans != "" {
		return ans, nil
	}
	if strings.TrimSpace(res.Stderr) != "" {
		return "", errors.New(strings.TrimSpace(res.Stderr))
	}
	return "", errors.New("empty response from codex")
}

func askCodexAppServerSideQuestion(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, sessionID, prompt string, imgPaths []string) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	env, err := codexAppEnv(callCtx, req)
	if err != nil {
		return "", err
	}

	appArgs := append([]string{"app-server", "--listen", "stdio://"}, codexConfigArgs(req)...)
	proc, err := execTarget.ExecStream(callCtx, target.ExecRequest{
		Command: codexCommand(req),
		Args:    appArgs,
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return "", err
	}
	conn := newJSONRPCConn(proc)
	defer func() { _ = conn.Close() }()

	if _, err := conn.Call(callCtx, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "ton618", "version": "0.2.1"},
		"capabilities": map[string]any{},
	}); err != nil {
		return "", err
	}
	_ = conn.Notify("initialized", map[string]any{})

	method := "thread/start"
	params := map[string]any{"ephemeral": true, "cwd": req.Cwd, "sandbox": "read-only"}
	if sessionID != "" {
		method = "thread/fork"
		params["threadId"], params["excludeTurns"] = sessionID, true
	}
	if req.computerProvider() == "chatgpt" {
		params["modelProvider"], params["model"] = "openai_chatgpt_plan", codexEffectiveModelID(req)
		if sessionID == "" && req.SystemInstructions != "" {
			params["developerInstructions"] = req.SystemInstructions
		}
	}
	forkRaw, err := conn.Call(callCtx, method, params)
	if err != nil {
		return "", err
	}
	forkID := extractCodexThreadID(forkRaw)
	if forkID == "" {
		return "", &agentCallError{method: "thread/fork", kind: "no thread id", err: errors.New("codex thread/fork returned empty threadId")}
	}

	var buf strings.Builder
	done := make(chan struct{})
	conn.SetHandlers(func(method string, params json.RawMessage) {
		switch method {
		case "item/agentMessage/delta":
			var p struct {
				Delta string `json:"delta"`
				Text  string `json:"text"`
			}
			if json.Unmarshal(params, &p) == nil {
				if p.Delta != "" {
					buf.WriteString(p.Delta)
				} else {
					buf.WriteString(p.Text)
				}
			}
		case "item/completed":
			var p struct {
				Item struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"item"`
			}
			if json.Unmarshal(params, &p) == nil && p.Item.Type == "agentMessage" && buf.Len() == 0 && p.Item.Text != "" {
				buf.WriteString(p.Item.Text)
			}
		case "turn/completed":
			select {
			case <-done:
			default:
				close(done)
			}
		}
	}, func(id json.RawMessage, _ string, _ json.RawMessage) {
		_ = conn.Respond(id, map[string]any{"decision": "decline"}, nil)
	})

	input := []map[string]any{{"type": "text", "text": prompt}}
	for _, fp := range imgPaths {
		input = append(input, map[string]any{"type": "localImage", "path": fp})
	}
	turnParams := map[string]any{
		"threadId":       forkID,
		"input":          input,
		"cwd":            req.Cwd,
		"approvalPolicy": "on-request",
		"sandboxPolicy":  map[string]any{"type": "readOnly"},
	}
	if model := codexEffectiveModelID(req); model != "" {
		turnParams["model"] = model
	}
	if _, err := conn.Call(callCtx, "turn/start", turnParams); err != nil {
		return "", err
	}

	select {
	case <-done:
		return strings.TrimSpace(buf.String()), nil
	case <-conn.Done():
		if buf.Len() > 0 {
			return strings.TrimSpace(buf.String()), nil
		}
		return "", conn.callFailed("the answer", errors.New("codex side question connection closed"))
	case <-callCtx.Done():
		return "", conn.callFailed("the answer", callCtx.Err())
	}
}

// RewindOpenCodeSession attempts `session/revert` on OpenCode ACP if supported.
func RewindOpenCodeSession(
	ctx context.Context,
	pool *WarmSessionPool,
	execTarget target.ExecutionTarget,
	req TurnRequest,
) bool {
	sessionID := strings.TrimSpace(req.ProviderSessionID)
	if execTarget == nil || sessionID == "" {
		return false
	}
	if pool != nil {
		pool.Evict(WarmSessionKey{
			Harness:   protocol.HarnessOpenCode,
			SessionID: sessionID,
			TargetID:  req.TargetID,
		})
	}
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	proc, err := execTarget.ExecStream(callCtx, target.ExecRequest{
		Command: "opencode",
		Args:    []string{"acp"},
		Cwd:     req.Cwd,
		Env:     BuildRouteEnv(protocol.HarnessOpenCode, req),
	})
	if err != nil {
		return false
	}
	conn := newJSONRPCConn(proc)
	defer func() { _ = conn.Close() }()

	if _, err := conn.Call(callCtx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientInfo":         map[string]any{"name": "ton618", "version": "0.2.1"},
		"clientCapabilities": map[string]any{},
	}); err != nil {
		return false
	}
	_, _ = conn.Call(callCtx, "session/load", map[string]any{
		"sessionId":  sessionID,
		"cwd":        req.Cwd,
		"mcpServers": []any{},
	})
	_, err = conn.Call(callCtx, "session/revert", map[string]any{
		"sessionId": sessionID,
	})
	return err == nil
}

// AskOpenCodeSideQuestion answers a /btw question using an ephemeral forked OpenCode run (`--fork --archived --agent plan`).
func AskOpenCodeSideQuestion(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, question string) (string, error) {
	if err := req.checkComputer(protocol.HarnessOpenCode); err != nil {
		return "", err
	}
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	args := []string{"run", "--format", "json", "--agent", "plan", "--archived"}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--session", sid, "--fork")
	}
	imgPaths, cleanupImgs, err := WriteTempImageFilesOnTarget(ctx, execTarget, req.Attachments)
	if err != nil {
		return "", fmt.Errorf("prepare opencode btw images: %w", err)
	}
	defer cleanupImgs()
	for _, fp := range imgPaths {
		args = append(args, "-f", fp)
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	prompt := "Answer this side question concisely from the conversation context. Do not edit files or run commands.\n\nQuestion: " + question
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" && strings.TrimSpace(req.ProviderSessionID) == "" {
		prompt = "<conversation_context>\n" + instr + "\n</conversation_context>\n\n" + prompt
	}
	er := openCodeRunRequest(args, prompt)
	er.Cwd = req.Cwd
	er.Env = BuildRouteEnv(protocol.HarnessOpenCode, req)
	er.Timeout = 110 * time.Second
	res, err := execTarget.ExecOnce(ctx, er)
	if err != nil {
		return "", fmt.Errorf("opencode btw run: %w", err)
	}
	var out strings.Builder
	for _, line := range strings.Split(res.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Part *struct {
				Text string `json:"text"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Type == "text" && ev.Part != nil {
			out.WriteString(ev.Part.Text)
		}
	}
	if ans := strings.TrimSpace(out.String()); ans != "" {
		return ans, nil
	}
	if strings.TrimSpace(res.Stderr) != "" {
		return "", errors.New(strings.TrimSpace(res.Stderr))
	}
	return "", errors.New("empty response from opencode")
}
