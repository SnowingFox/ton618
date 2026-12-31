package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync/atomic"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// --- Fallback transport: `codex exec --json` ---

func (r *CodexRunner) startExecFallbackTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	args := []string{"exec"}
	readOnly := req.Mode == "plan" || req.ReadOnly
	bypass := !readOnly && NormalizePermissionMode(req.PermissionMode) == "bypassPermissions"
	// --sandbox belongs to `exec`: after `resume` Codex refuses it and the turn fails (TON-435).
	if readOnly {
		args = append(args, "--sandbox", "read-only")
	} else if !bypass {
		args = append(args, "--sandbox", "workspace-write")
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "resume", sid)
	}
	args = append(args, "--json")
	args = append(args, codexConfigArgs(req)...)
	if bypass {
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	}
	// The project's other folders (TON-194) are writable too; `codex exec resume` has no
	// --add-dir, so a resumed exec turn gets them from the brief only.
	if strings.TrimSpace(req.ProviderSessionID) == "" {
		for _, dir := range req.ExtraDirs {
			if dir = strings.TrimSpace(dir); dir != "" {
				args = append(args, "--add-dir", dir)
			}
		}
	}
	if model := codexEffectiveModelID(req); model != "" {
		args = append(args, "-m", model)
	}
	if req.Effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+string(req.Effort))
	}
	imgPaths, cleanupImgs, imgErr := WriteTempImageFilesOnTarget(ctx, execTarget, req.Attachments)
	if imgErr != nil {
		return nil, fmt.Errorf("prepare codex exec images: %w", imgErr)
	}
	for _, fp := range imgPaths {
		args = append(args, "-i", fp)
	}
	prompt := FormatPromptWithFileAttachments(req.Prompt, req.Attachments)
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		prompt = "<system_instructions>\n" + instr + "\n</system_instructions>\n\n" + prompt
	}
	// Long prompts (a carried-over conversation, TON-141) go on stdin: one argument is capped
	// at 128 KiB on Linux.
	viaStdin := len(prompt) > maxPromptArgBytes
	if viaStdin {
		args = append(args, "-")
	} else {
		args = append(args, prompt)
	}

	turnCtx, cancelCtx := context.WithCancel(ctx)
	start := req.startAgentWithPrompt
	if viaStdin {
		start = req.startAgent
	}
	proc, err := start(turnCtx, execTarget, target.ExecRequest{
		Command: codexCommand(req),
		Args:    args,
		Cwd:     req.Cwd,
		Env:     codexEnv(req),
	})
	if err != nil {
		cancelCtx()
		cleanupImgs()
		return nil, fmt.Errorf("start codex exec fallback: %w", err)
	}
	if proc.Stdin != nil {
		if viaStdin {
			_, _ = io.WriteString(proc.Stdin, prompt)
		}
		_ = proc.Stdin.Close()
	}

	t := &codexExecTurn{
		req:         req,
		cb:          cb,
		proc:        proc,
		turnCtx:     turnCtx,
		cancelCtx:   cancelCtx,
		stderr:      newCappedBuffer(DefaultStderrCapBytes),
		doneCh:      make(chan struct{}),
		sessionID:   req.ProviderSessionID,
		started:     make(map[string]bool),
		items:       make(map[string]bool),
		cleanupImgs: cleanupImgs,
	}
	go func() {
		if proc.Stderr != nil {
			_, _ = io.Copy(t.stderr, proc.Stderr)
			_ = proc.Stderr.Close()
		}
	}()
	go t.run()
	return t, nil
}

type codexExecTurn struct {
	req       TurnRequest
	cb        Callbacks
	proc      *target.StreamProcess
	turnCtx   context.Context
	cancelCtx context.CancelFunc
	stderr    *cappedBuffer

	sessionID   string
	finalText   strings.Builder
	started     map[string]bool
	items       map[string]bool // every item of the turn: a request brings at least one
	usage       *protocol.TurnUsage
	errCode     string
	errMessage  string
	cancelled   atomic.Bool
	cleanupImgs func()

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *codexExecTurn) Steer(_ context.Context, _ string) error {
	return fmt.Errorf("%w: codex exec takes no messages while it works", ErrInputRefused)
}

func (t *codexExecTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	return t.proc.Cancel()
}

func (t *codexExecTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

func (t *codexExecTurn) run() {
	defer close(t.doneCh)
	defer t.cancelCtx()
	defer func() {
		if t.cleanupImgs != nil {
			t.cleanupImgs()
		}
	}()

	scanner := bufio.NewScanner(t.proc.Stdout)
	scanner.Buffer(make([]byte, InitialScannerBufferBytes), MaxScannerBufferBytes)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		t.cb.promptTaken()
		t.parseLine(line)
	}
	if t.proc.Stdout != nil {
		_ = t.proc.Stdout.Close()
	}

	procErr := t.proc.Wait()
	cancelled := t.cancelled.Load() || errors.Is(t.turnCtx.Err(), context.Canceled)

	out := &TurnOutcome{
		SessionID:    t.sessionID,
		StopReason:   "completed",
		FinalText:    t.finalText.String(),
		Usage:        t.usage,
		ErrorCode:    t.errCode,
		ErrorMessage: t.errMessage,
		Cancelled:    cancelled,
	}
	if !cancelled && out.ErrorMessage == "" && procErr != nil {
		out.ErrorCode = "codex_exec_error"
		if stderr := t.stderr.String(); stderr != "" {
			out.ErrorMessage = stderr
		} else {
			out.ErrorMessage = procErr.Error()
		}
	}
	if out.ErrorMessage != "" && IsBypassPermissionsFailure(out.ErrorMessage+"\n"+t.stderr.String()) {
		out.ErrorCode = BypassPermissionsErrorCode
	}
	t.outcome = out
}

func (t *codexExecTurn) parseLine(line string) {
	var ev struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Message  string `json:"message"`
		Error    *struct {
			Message string `json:"message"`
		} `json:"error"`
		Item *struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Command          string `json:"command"`
			AggregatedOutput string `json:"aggregated_output"`
			ExitCode         *int   `json:"exit_code"`
			Status           string `json:"status"`
			Changes          []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"changes"`
		} `json:"item"`
		Usage *struct {
			InputTokens           int64 `json:"input_tokens"`
			CachedInputTokens     int64 `json:"cached_input_tokens"`
			OutputTokens          int64 `json:"output_tokens"`
			ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return
	}

	if ev.Item != nil {
		t.items[ev.Item.ID] = true
	}
	switch ev.Type {
	case "thread.started":
		if ev.ThreadID != "" {
			t.sessionID = ev.ThreadID
			t.cb.sessionID(ev.ThreadID)
		}

	case "item.started":
		if ev.Item == nil || ev.Item.ID == "" {
			return
		}
		if ev.Item.Type == "command_execution" || ev.Item.Type == "file_change" || ev.Item.Type == "mcp_tool_call" {
			t.started[ev.Item.ID] = true
			toolName := "Tool"
			input := map[string]any{}
			switch ev.Item.Type {
			case "command_execution":
				toolName = "Bash"
				if ev.Item.Command != "" {
					input["command"] = ev.Item.Command
				}
			case "file_change":
				toolName = "Edit"
				if len(ev.Item.Changes) > 0 {
					input["changes"] = ev.Item.Changes
				}
			}
			t.cb.emit(protocol.StreamEvent{
				Type:      "tool_call_started",
				TurnID:    t.req.TurnID,
				BlockID:   "tool-" + ev.Item.ID,
				CallID:    ev.Item.ID,
				ToolName:  toolName,
				Category:  NormalizeToolCategory(toolName),
				Input:     input,
				StartedAt: nowRFC3339(),
			})
		}

	case "item.completed":
		if ev.Item == nil {
			return
		}
		switch ev.Item.Type {
		case "reasoning":
			if ev.Item.Text != "" {
				blkID := "thinking-" + t.req.TurnID + "-" + ev.Item.ID
				title := ExtractThinkingTitle(ev.Item.Text)
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   ev.Item.Text,
					Title:   title,
				})
				zero := int64(0)
				t.cb.emit(protocol.StreamEvent{
					Type:       "thinking_done",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					DurationMS: &zero,
					Title:      title,
				})
			}
		case "agent_message":
			if ev.Item.Text != "" {
				t.finalText.WriteString(ev.Item.Text)
				t.cb.emit(protocol.StreamEvent{
					Type:   "text_delta",
					TurnID: t.req.TurnID,
					Delta:  ev.Item.Text,
				})
			}
		case "command_execution", "file_change", "mcp_tool_call":
			if !t.started[ev.Item.ID] {
				toolName := "Bash"
				if ev.Item.Type == "file_change" {
					toolName = "Edit"
				}
				t.cb.emit(protocol.StreamEvent{
					Type:      "tool_call_started",
					TurnID:    t.req.TurnID,
					BlockID:   "tool-" + ev.Item.ID,
					CallID:    ev.Item.ID,
					ToolName:  toolName,
					Category:  NormalizeToolCategory(toolName),
					Input:     map[string]any{"command": ev.Item.Command},
					StartedAt: nowRFC3339(),
				})
			}
			status := string(protocol.ToolCallCompleted)
			if ev.Item.ExitCode != nil && *ev.Item.ExitCode != 0 {
				status = string(protocol.ToolCallError)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + ev.Item.ID,
				CallID:      ev.Item.ID,
				Status:      status,
				Output:      ev.Item.AggregatedOutput,
				CompletedAt: nowRFC3339(),
			})
		}

	case "turn.completed":
		if ev.Usage != nil {
			// The total of the whole Codex thread, also after a resume (TON-432). It is stored as such
			// in every case, so the next turn can be told apart.
			total := codexUsageCounters(ev.Usage.InputTokens, ev.Usage.CachedInputTokens, ev.Usage.OutputTokens, ev.Usage.ReasoningOutputTokens)
			own, known := codexExecCounters(t.req, t.sessionID, total)
			if !known {
				log.Printf("thread %s turn %s: codex usage not stored: the total before this turn is not known", t.req.ThreadID, t.req.TurnID)
				own = protocol.UsageCounters{}
			} else if !codexUsagePossible(own, int64(len(t.items))+1, 0) {
				logCodexUsageImpossible(t.req)
				own = protocol.UsageCounters{}
			}
			u := openAITurnUsage(own)
			applyListPricing(u, t.req.RouteMeta.Pricing)
			t.usage = u
			t.cb.emit(protocol.StreamEvent{
				Type:            "turn_usage",
				TurnID:          t.req.TurnID,
				Usage:           u,
				InputTokens:     &u.InputTokens,
				OutputTokens:    &u.OutputTokens,
				CacheReadTokens: &u.CacheReadTokens,
				ReasoningTokens: &u.ReasoningTokens,
				TotalTokens:     &u.TotalTokens,
				UsageSnapshot:   codexUsageSnapshot(t.sessionID, total),
			})
		}

	case "turn.failed", "error":
		t.errCode = "codex_exec_failed"
		if ev.Error != nil && ev.Error.Message != "" {
			t.errMessage = ev.Error.Message
		} else if ev.Message != "" {
			t.errMessage = ev.Message
		} else {
			t.errMessage = "Codex turn failed"
		}
	}
}
