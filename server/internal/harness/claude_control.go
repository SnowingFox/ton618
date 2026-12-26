package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ParseClaudeContextUsageResponse maps Claude Code's `get_context_usage` control_response payload
// into the canonical protocol.ThreadContextUsage shape (dropping gridRows).
func ParseClaudeContextUsageResponse(threadID string, raw json.RawMessage) (*protocol.ThreadContextUsage, error) {
	if len(raw) == 0 {
		return nil, errors.New("empty context usage payload")
	}
	var payload struct {
		Categories []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Label      string `json:"label"`
			Tokens     int64  `json:"tokens"`
			Kind       string `json:"kind"`
			IsDeferred bool   `json:"isDeferred"`
		} `json:"categories"`
		TotalTokens int64   `json:"totalTokens"`
		MaxTokens   int64   `json:"maxTokens"`
		Percentage  float64 `json:"percentage"`
		Model       string  `json:"model"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse claude context usage: %w", err)
	}

	cats := make([]protocol.ContextCategory, 0, len(payload.Categories))
	for _, c := range payload.Categories {
		kind := protocol.ContextCategoryKind(strings.ToLower(strings.TrimSpace(c.Kind)))
		switch kind {
		case protocol.ContextCategoryUsed, protocol.ContextCategoryDeferred, protocol.ContextCategoryBuffer, protocol.ContextCategoryFree:
		default:
			if c.IsDeferred {
				kind = protocol.ContextCategoryDeferred
			} else if strings.Contains(strings.ToLower(c.ID), "free") {
				kind = protocol.ContextCategoryFree
			} else if strings.Contains(strings.ToLower(c.ID), "buffer") {
				kind = protocol.ContextCategoryBuffer
			} else {
				kind = protocol.ContextCategoryUsed
			}
		}
		label := strings.TrimSpace(c.Name)
		if label == "" {
			label = strings.TrimSpace(c.Label)
		}
		if label == "" {
			label = c.ID
		}
		cats = append(cats, protocol.ContextCategory{
			ID:     c.ID,
			Label:  label,
			Tokens: c.Tokens,
			Kind:   kind,
		})
	}

	pct := payload.Percentage
	if pct == 0 && payload.MaxTokens > 0 && payload.TotalTokens > 0 {
		pct = clampPercent(float64(payload.TotalTokens) / float64(payload.MaxTokens) * 100.0)
	}

	return &protocol.ThreadContextUsage{
		ThreadID:   threadID,
		Harness:    protocol.HarnessClaudeCode,
		Source:     "harness",
		UsedTokens: payload.TotalTokens,
		MaxTokens:  payload.MaxTokens,
		Percent:    clampPercent(pct),
		Categories: cats,
		Model:      strings.TrimSpace(payload.Model),
		UpdatedAt:  nowRFC3339(),
	}, nil
}

// runClaudeControlOnce spawns a short-lived `claude -p` stream-json process with `--no-session-persistence`
// (and optional `--resume <sessionID>`), sends `initialize` + `ctrlReq`, returns the control_response payload,
// and immediately kills the child without modifying the session's `.jsonl` file.
func runClaudeControlOnce(
	ctx context.Context,
	execTarget target.ExecutionTarget,
	req TurnRequest,
	ctrlReq map[string]any,
	timeout time.Duration,
) (json.RawMessage, error) {
	if execTarget == nil {
		return nil, errors.New("execution target is required")
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--no-session-persistence",
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--resume", sid)
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}

	env := BuildRouteEnv(protocol.HarnessClaudeCode, req)
	if env == nil {
		env = make(map[string]string)
	}
	if _, ok := env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"]; !ok {
		env["CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING"] = "1"
	}

	proc, err := execTarget.ExecStream(runCtx, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     env,
	})
	if err != nil {
		return nil, fmt.Errorf("spawn claude control session: %w", err)
	}
	defer func() {
		if proc.Stdin != nil {
			_ = proc.Stdin.Close()
		}
		_ = proc.Cancel()
		_ = proc.Wait()
	}()

	stderrBuf := newCappedBuffer(16 * 1024)
	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(stderrBuf, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()

	initID := "init-" + uuid.NewString()
	reqID := "ctrl-" + uuid.NewString()

	initBytes, _ := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": initID,
		"request":    map[string]any{"subtype": "initialize"},
	})
	reqBytes, _ := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    ctrlReq,
	})
	if proc.Stdin == nil {
		return nil, errors.New("claude stdin unavailable")
	}
	var wire []byte
	wire = append(wire, initBytes...)
	wire = append(wire, '\n')
	wire = append(wire, reqBytes...)
	wire = append(wire, '\n')
	if _, err := proc.Stdin.Write(wire); err != nil {
		return nil, fmt.Errorf("write claude control request: %w", err)
	}

	type readResult struct {
		payload json.RawMessage
		err     error
	}
	resCh := make(chan readResult, 1)
	go func() {
		scanner := bufio.NewScanner(proc.Stdout)
		scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var env struct {
				Type     string `json:"type"`
				Response struct {
					Subtype   string          `json:"subtype"`
					RequestID string          `json:"request_id"`
					Response  json.RawMessage `json:"response"`
					Error     string          `json:"error"`
				} `json:"response"`
			}
			if json.Unmarshal([]byte(line), &env) != nil || env.Type != "control_response" {
				continue
			}
			if env.Response.RequestID != reqID {
				continue
			}
			if env.Response.Subtype == "error" || env.Response.Error != "" {
				msg := env.Response.Error
				if msg == "" {
					msg = "claude control_request failed"
				}
				resCh <- readResult{err: errors.New(msg)}
				return
			}
			resCh <- readResult{payload: env.Response.Response}
			return
		}
		if err := scanner.Err(); err != nil {
			resCh <- readResult{err: err}
			return
		}
		if stderr := stderrBuf.String(); stderr != "" {
			resCh <- readResult{err: errors.New(stderr)}
			return
		}
		resCh <- readResult{err: errors.New("claude exited without returning control_response")}
	}()

	select {
	case res := <-resCh:
		return res.payload, res.err
	case <-runCtx.Done():
		return nil, runCtx.Err()
	}
}

// QueryClaudeContextUsage queries exact context breakdown for a Claude session without touching its .jsonl transcript.
func QueryClaudeContextUsage(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest) (*protocol.ThreadContextUsage, error) {
	raw, err := runClaudeControlOnce(ctx, execTarget, req, map[string]any{
		"subtype": "get_context_usage",
		"detail":  "summary",
	}, 20*time.Second)
	if err != nil {
		return nil, err
	}
	return ParseClaudeContextUsageResponse(req.ThreadID, raw)
}

// RewindClaudeFiles restores file checkpoints on a Claude session to before userMessageID using `rewind_files`.
func RewindClaudeFiles(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, userMessageID string) (bool, error) {
	if strings.TrimSpace(req.ProviderSessionID) == "" || strings.TrimSpace(userMessageID) == "" {
		return false, nil
	}
	raw, err := runClaudeControlOnce(ctx, execTarget, req, map[string]any{
		"subtype":         "rewind_files",
		"user_message_id": userMessageID,
	}, 20*time.Second)
	if err != nil {
		return false, err
	}
	var resp struct {
		CanRewind bool `json:"canRewind"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false, err
	}
	return resp.CanRewind, nil
}

// AskClaudeSideQuestion answers a /btw question on an existing Claude session via `side_question` control_request,
// falling back to an ephemeral `--resume <session> --fork-session --no-session-persistence --output-format json` call.
// Image attachments (req.Attachments) skip the text-only control_request and go in as a stream-json user frame.
func AskClaudeSideQuestion(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, question string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	images, err := ExtractImageAttachments(req.Attachments)
	if err != nil {
		return "", err
	}
	hasImages := len(images) > 0
	// First try the native in-band `side_question` control_request on a short-lived --no-session-persistence process.
	if strings.TrimSpace(req.ProviderSessionID) != "" && !hasImages {
		raw, err := runClaudeControlOnce(ctx, execTarget, req, map[string]any{
			"subtype":  "side_question",
			"question": question,
		}, 60*time.Second)
		if err == nil {
			var resp struct {
				Response string `json:"response"`
				Answer   string `json:"answer"`
				Text     string `json:"text"`
			}
			if json.Unmarshal(raw, &resp) == nil {
				if ans := strings.TrimSpace(firstNonEmpty(resp.Response, resp.Answer, resp.Text)); ans != "" {
					return ans, nil
				}
			}
		}
	}

	// Fallback: ephemeral forked one-shot `claude -p` with no tools & no session persistence.
	args := []string{"-p"}
	if hasImages {
		// Images need a structured user message, which `-p` only takes as stream-json on stdin.
		args = append(args, "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	} else {
		args = append(args, "--output-format", "json")
	}
	args = append(args,
		"--no-session-persistence",
		"--permission-mode", "plan",
		"--tools", "", "--strict-mcp-config", // no MCP server either
	)
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--resume", sid, "--fork-session")
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	prompt := "Answer the user's side question concisely using the conversation context. Do not make any file changes or run commands.\n\nQuestion: " + question
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" && strings.TrimSpace(req.ProviderSessionID) == "" {
		prompt = "<conversation_context>\n" + instr + "\n</conversation_context>\n\n" + prompt
	}
	var stdin []byte
	if hasImages {
		content, err := BuildClaudeUserContent(prompt, req.Attachments)
		if err != nil {
			return "", err
		}
		frame, err := json.Marshal(map[string]any{
			"type":    "user",
			"message": map[string]any{"role": "user", "content": content},
		})
		if err != nil {
			return "", err
		}
		stdin = append(frame, '\n')
	} else if len(prompt) > maxPromptArgBytes {
		// `claude -p` reads its prompt from stdin when none is given (a carried-over
		// conversation can exceed the 128 KiB argument limit).
		stdin = []byte(prompt)
	} else {
		args = append(args, prompt)
	}

	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     BuildRouteEnv(protocol.HarnessClaudeCode, req),
		Stdin:   stdin,
		Timeout: 110 * time.Second,
	})
	if err != nil {
		return "", fmt.Errorf("claude btw fallback: %w", err)
	}
	if res == nil {
		return "", errors.New("claude btw fallback returned nil result")
	}
	return extractClaudeJSONResult(res.Stdout, res.Stderr, res.ExitCode)
}

// GenerateClaudeTitleOnce generates a short thread title using Claude's `generate_session_title` control_request
// or falls back to a one-shot no-tool `claude -p --output-format json`.
func GenerateClaudeTitleOnce(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, userMessage string) (string, error) {
	if execTarget == nil {
		return "", errors.New("execution target is required")
	}
	raw, err := runClaudeControlOnce(ctx, execTarget, req, map[string]any{
		"subtype":     "generate_session_title",
		"description": userMessage,
		"persist":     false,
	}, 20*time.Second)
	if err == nil {
		var resp struct {
			Title string `json:"title"`
		}
		if json.Unmarshal(raw, &resp) == nil && strings.TrimSpace(resp.Title) != "" {
			return strings.TrimSpace(resp.Title), nil
		}
	}

	args := []string{
		"-p",
		"--output-format", "json",
		"--no-session-persistence",
		"--tools", "", "--strict-mcp-config",
		"--permission-mode", "plan",
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	prompt := "Generate a concise chat thread title summarizing the topic of the message below (at most 6 words, same language as the message, plain text with no quotes or trailing punctuation). Do NOT answer or reply to the message; output ONLY the title.\n\n<message>\n" + truncateString(userMessage, 600) + "\n</message>"
	args = append(args, prompt)

	res, err := execTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "claude",
		Args:    args,
		Cwd:     req.Cwd,
		Env:     BuildRouteEnv(protocol.HarnessClaudeCode, req),
		Timeout: 25 * time.Second,
	})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("claude title fallback returned nil result")
	}
	return extractClaudeJSONResult(res.Stdout, res.Stderr, res.ExitCode)
}

func extractClaudeJSONResult(stdout, stderr string, exitCode int) (string, error) {
	trimmed := strings.TrimSpace(stdout)
	if trimmed == "" {
		if strings.TrimSpace(stderr) != "" {
			return "", errors.New(strings.TrimSpace(stderr))
		}
		if exitCode != 0 {
			return "", fmt.Errorf("claude exited with status %d", exitCode)
		}
		return "", errors.New("empty response from claude")
	}
	var parsed struct {
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
		Error   string `json:"error"`
	}
	if json.Unmarshal([]byte(trimmed), &parsed) == nil {
		if parsed.IsError {
			return "", errors.New(firstNonEmpty(parsed.Result, parsed.Error, "claude returned error"))
		}
		if strings.TrimSpace(parsed.Result) != "" {
			return strings.TrimSpace(parsed.Result), nil
		}
	}
	// Try last JSON line if verbose output leaked onto stdout.
	lines := strings.Split(trimmed, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if json.Unmarshal([]byte(line), &parsed) == nil && strings.TrimSpace(parsed.Result) != "" {
			if parsed.IsError {
				return "", errors.New(parsed.Result)
			}
			return strings.TrimSpace(parsed.Result), nil
		}
	}
	if exitCode != 0 {
		msg := firstNonEmpty(strings.TrimSpace(stderr), trimmed)
		return "", fmt.Errorf("claude exited with status %d: %s", exitCode, msg)
	}
	// Never hand back raw stdout: when the CLI printed stream lines instead of one result object
	// (older/newer CLI, a wrapper, verbose output) that text became the thread title (TON-130 F4).
	return "", errors.New("claude title: no result in the CLI output")
}
