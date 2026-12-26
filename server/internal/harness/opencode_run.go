package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// --- Fallback transport: `opencode run --format json --thinking` ---

func (r *OpenCodeRunner) startRunFallbackTurn(ctx context.Context, execTarget target.ExecutionTarget, req TurnRequest, cb Callbacks) (ActiveTurn, error) {
	args := []string{"run", "--format", "json", "--thinking"}
	if req.Mode != "plan" && !req.ReadOnly && IsAutoApprovePermissionMode(req.PermissionMode) {
		args = append(args, "--auto")
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--session", sid)
	}
	if model := EffectiveModelID(req); model != "" {
		if req.Effort != "" && !strings.Contains(model, "#") {
			model = model + "#" + string(req.Effort)
		}
		args = append(args, "--model", model)
	}
	agent := "build"
	if req.Mode == "plan" || req.ReadOnly {
		agent = "plan"
	}
	imgPaths, cleanupImgs, imgErr := WriteTempImageFilesOnTarget(ctx, execTarget, req.Attachments)
	if imgErr != nil {
		return nil, fmt.Errorf("prepare opencode images: %w", imgErr)
	}
	for _, fp := range imgPaths {
		args = append(args, "-f", fp)
	}
	prompt := FormatPromptWithFileAttachments(req.Prompt, req.Attachments)
	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		prompt = "<system_instructions>\n" + instr + "\n</system_instructions>\n\n" + prompt
	}
	args = append(args, "--agent", agent)
	er := openCodeRunRequest(args, prompt)
	er.Cwd = req.Cwd
	er.Env = BuildRouteEnv(protocol.HarnessOpenCode, req)
	// Streams take stdin through proc.Stdin, written below.
	stdinData := er.Stdin
	er.Stdin = nil

	turnCtx, cancelCtx := context.WithCancel(ctx)
	start := req.startAgentWithPrompt
	if len(stdinData) > 0 {
		start = req.startAgent
	}
	proc, err := start(turnCtx, execTarget, er)
	if err != nil {
		cancelCtx()
		cleanupImgs()
		return nil, fmt.Errorf("start opencode run fallback: %w", err)
	}
	if proc.Stdin != nil {
		if len(stdinData) > 0 {
			_, _ = proc.Stdin.Write(stdinData)
		}
		_ = proc.Stdin.Close()
	}

	t := &openCodeRunTurn{
		req:         req,
		cb:          cb,
		proc:        proc,
		turnCtx:     turnCtx,
		cancelCtx:   cancelCtx,
		stderr:      newCappedBuffer(DefaultStderrCapBytes),
		doneCh:      make(chan struct{}),
		sessionID:   req.ProviderSessionID,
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

type openCodeRunTurn struct {
	req       TurnRequest
	cb        Callbacks
	proc      *target.StreamProcess
	turnCtx   context.Context
	cancelCtx context.CancelFunc
	stderr    *cappedBuffer

	sessionID   string
	finalText   strings.Builder
	usage       *protocol.TurnUsage
	errCode     string
	errMessage  string
	cancelled   atomic.Bool
	cleanupImgs func()

	doneCh  chan struct{}
	outcome *TurnOutcome
}

func (t *openCodeRunTurn) Steer(_ context.Context, _ string) error {
	return fmt.Errorf("%w: opencode run takes no messages while it works", ErrInputRefused)
}

func (t *openCodeRunTurn) Cancel(_ context.Context) error {
	t.cancelled.Store(true)
	t.cancelCtx()
	return t.proc.Cancel()
}

func (t *openCodeRunTurn) Wait() (*TurnOutcome, error) {
	<-t.doneCh
	return t.outcome, nil
}

func (t *openCodeRunTurn) run() {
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
		out.ErrorCode = "opencode_run_error"
		if stderr := t.stderr.String(); stderr != "" {
			out.ErrorMessage = stderr
		} else {
			out.ErrorMessage = procErr.Error()
		}
	}
	t.outcome = out
}

func (t *openCodeRunTurn) parseLine(line string) {
	var ev struct {
		Type      string `json:"type"`
		SessionID string `json:"sessionID"`
		Part      *struct {
			ID     string  `json:"id"`
			CallID string  `json:"callID"`
			Tool   string  `json:"tool"`
			Text   string  `json:"text"`
			Cost   float64 `json:"cost"`
			State  *struct {
				Status string         `json:"status"`
				Input  map[string]any `json:"input"`
				Output any            `json:"output"`
				Error  string         `json:"error"`
			} `json:"state"`
			Tokens *struct {
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     *struct {
					Read  int64 `json:"read"`
					Write int64 `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		} `json:"part"`
		Error *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(line), &ev) != nil {
		return
	}

	if ev.SessionID != "" && ev.SessionID != t.sessionID {
		t.sessionID = ev.SessionID
		t.cb.sessionID(ev.SessionID)
	}

	switch ev.Type {
	case "reasoning", "thinking":
		if ev.Part != nil && ev.Part.Text != "" {
			blkID := "thinking-" + t.req.TurnID + "-" + firstNonEmpty(ev.Part.ID, "1")
			title := ExtractThinkingTitle(ev.Part.Text)
			t.cb.emit(protocol.StreamEvent{
				Type:    "thinking_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Part.Text,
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

	case "text":
		if ev.Part != nil && ev.Part.Text != "" {
			t.finalText.WriteString(ev.Part.Text)
			t.cb.emit(protocol.StreamEvent{
				Type:   "text_delta",
				TurnID: t.req.TurnID,
				Delta:  ev.Part.Text,
			})
		}

	case "tool_use":
		if ev.Part == nil {
			return
		}
		callID := firstNonEmpty(ev.Part.CallID, ev.Part.ID, uuid.NewString())
		toolName := firstNonEmpty(ev.Part.Tool, "Tool")
		input := map[string]any{}
		if ev.Part.State != nil && ev.Part.State.Input != nil {
			input = ev.Part.State.Input
		}
		if taskInfo := extractTaskToolInfo(toolName, input); taskInfo.IsTask {
			now := nowRFC3339()
			task := &protocol.BackgroundTask{
				ID:           callID,
				TaskID:       callID,
				ThreadID:     t.req.ThreadID,
				TurnID:       t.req.TurnID,
				CallID:       callID,
				Kind:         taskInfo.Kind,
				Title:        taskInfo.Title,
				Role:         taskInfo.Role,
				Model:        taskInfo.Model,
				Harness:      protocol.HarnessOpenCode,
				Status:       protocol.BackgroundTaskRunning,
				LiveActivity: taskInfo.LiveActivity,
				Command:      taskInfo.Command,
				StartedAt:    now,
			}
			t.cb.emit(protocol.StreamEvent{
				Type:         "task_started",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Kind:         task.Kind,
				Title:        task.Title,
				Role:         task.Role,
				Model:        task.Model,
				Command:      task.Command,
				Task:         task,
				LiveActivity: taskInfo.LiveActivity,
				StartedAt:    now,
			})
			if ev.Part.State != nil && (ev.Part.State.Status == "completed" || ev.Part.State.Status == "error") {
				st := protocol.BackgroundTaskCompleted
				if ev.Part.State.Status == "error" || ev.Part.State.Error != "" {
					st = protocol.BackgroundTaskError
				}
				outStr := stringifyTaskOutput(ev.Part.State.Output)
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + callID,
					TaskID:      callID,
					CallID:      callID,
					Status:      string(st),
					Summary:     summarizeTaskOutput(outStr),
					Output:      outStr,
					Error:       ev.Part.State.Error,
					CompletedAt: nowRFC3339(),
				})
			}
			return
		}
		t.cb.emit(protocol.StreamEvent{
			Type:      "tool_call_started",
			TurnID:    t.req.TurnID,
			BlockID:   "tool-" + callID,
			CallID:    callID,
			ToolName:  toolName,
			Category:  NormalizeToolCategory(toolName),
			Input:     input,
			StartedAt: nowRFC3339(),
		})
		if ev.Part.State != nil && (ev.Part.State.Status == "completed" || ev.Part.State.Status == "error") {
			st := string(protocol.ToolCallCompleted)
			if ev.Part.State.Status == "error" || ev.Part.State.Error != "" {
				st = string(protocol.ToolCallError)
			}
			var diffRaw json.RawMessage
			if st == string(protocol.ToolCallCompleted) {
				diffRaw = BuildEditToolDiff(toolName, input)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + callID,
				CallID:      callID,
				Status:      st,
				Output:      ev.Part.State.Output,
				Error:       ev.Part.State.Error,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		}

	case "step_finish":
		if ev.Part != nil && ev.Part.Tokens != nil {
			// Each step_finish is one step's usage: price any unpriced step from the catalog
			// before accumulating over the turn (otherwise step 1 setting CostUSD > 0 would make
			// applyListPricing skip steps 2..N).
			step := protocol.TurnUsage{
				InputTokens:     ev.Part.Tokens.Input,
				OutputTokens:    ev.Part.Tokens.Output,
				ReasoningTokens: ev.Part.Tokens.Reasoning,
				CostUSD:         ev.Part.Cost,
			}
			// This step's prompt (OpenCode's input excludes cached input) is what is in the
			// context window now; the summed counters above are not (TON-159).
			prompt := ev.Part.Tokens.Input
			if ev.Part.Tokens.Cache != nil {
				step.CacheReadTokens = ev.Part.Tokens.Cache.Read
				step.CacheWriteTokens = ev.Part.Tokens.Cache.Write
				prompt += ev.Part.Tokens.Cache.Read + ev.Part.Tokens.Cache.Write
			}
			applyListPricing(&step, t.req.RouteMeta.Pricing)

			prev := protocol.TurnUsage{}
			if t.usage != nil {
				prev = *t.usage
			}
			u := &protocol.TurnUsage{
				InputTokens:      prev.InputTokens + step.InputTokens,
				OutputTokens:     prev.OutputTokens + step.OutputTokens,
				ReasoningTokens:  prev.ReasoningTokens + step.ReasoningTokens,
				CacheReadTokens:  prev.CacheReadTokens + step.CacheReadTokens,
				CacheWriteTokens: prev.CacheWriteTokens + step.CacheWriteTokens,
				CostUSD:          prev.CostUSD + step.CostUSD,
			}
			u.TotalTokens = u.InputTokens + u.OutputTokens + u.ReasoningTokens + u.CacheReadTokens + u.CacheWriteTokens
			if pct, tok := contextUsage(prompt, t.req.RouteMeta.ContextWindow); pct != nil {
				w := t.req.RouteMeta.ContextWindow
				u.ContextUsedPercent, u.ContextUsedTokens, u.ContextWindow = pct, tok, &w
			} else if prompt > 0 {
				u.ContextUsedTokens = &prompt
			}
			t.usage = u
			t.cb.emit(protocol.StreamEvent{
				Type:               "turn_usage",
				TurnID:             t.req.TurnID,
				Usage:              u,
				InputTokens:        &u.InputTokens,
				OutputTokens:       &u.OutputTokens,
				CacheReadTokens:    &u.CacheReadTokens,
				CacheWriteTokens:   &u.CacheWriteTokens,
				ReasoningTokens:    &u.ReasoningTokens,
				TotalTokens:        &u.TotalTokens,
				CostUSD:            &u.CostUSD,
				ContextUsedPercent: u.ContextUsedPercent,
				ContextUsedTokens:  u.ContextUsedTokens,
				ContextWindow:      u.ContextWindow,
			})
		}

	case "error":
		t.errCode = "opencode_error"
		if ev.Error != nil && ev.Error.Message != "" {
			t.errMessage = ev.Error.Message
		} else {
			t.errMessage = "OpenCode turn failed"
		}
	}
}
