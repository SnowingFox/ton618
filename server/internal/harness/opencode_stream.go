package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *openCodeACPTurn) handleNotification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			SessionUpdate string `json:"sessionUpdate"`
			Type          string `json:"type"`
			ToolCallID    string `json:"toolCallId"`
			Title         string `json:"title"`
			ToolName      string `json:"toolName"`
			Kind          string `json:"kind"`
			Status        string `json:"status"`
			Content       any    `json:"content"`
			Markdown      string `json:"markdown"`
			Plan          string `json:"plan"`
			RawInput      any    `json:"rawInput"`
			RawOutput     any    `json:"rawOutput"`
			Usage         *struct {
				InputTokens      int64   `json:"inputTokens"`
				OutputTokens     int64   `json:"outputTokens"`
				CacheReadTokens  int64   `json:"cacheReadTokens"`
				CacheWriteTokens int64   `json:"cacheWriteTokens"`
				ReasoningTokens  int64   `json:"reasoningTokens"`
				TotalTokens      int64   `json:"totalTokens"`
				CostUSD          float64 `json:"costUsd"`
			} `json:"usage"`
			// ACP usage_update: tokens in the context window after the latest step, and the
			// window size.
			Used *int64                     `json:"used"`
			Size *int64                     `json:"size"`
			Meta map[string]json.RawMessage `json:"_meta"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	kind := firstNonEmpty(p.Update.SessionUpdate, p.Update.Type)
	switch kind {
	case "session_info_update":
		t.handleRetry(p.SessionID, p.Update.Meta["opencode/retry"])

	case "agent_thought_chunk":
		text := extractACPContentText(p.Update.Content)
		if text == "" {
			return
		}
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.thinkingBuf.WriteString(text)
		if t.thinkingTitle == "" {
			t.thinkingTitle = ExtractThinkingTitle(t.thinkingBuf.String())
		}
		blkID, title := t.activeThinkingID, t.thinkingTitle
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:    "thinking_delta",
			TurnID:  t.req.TurnID,
			BlockID: blkID,
			Delta:   text,
			Title:   title,
		})

	case "agent_message_chunk":
		text := extractACPContentText(p.Update.Content)
		if text == "" {
			return
		}
		t.closeThinkingIfOpen()

		t.mu.Lock()
		t.finalText.WriteString(text)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:   "text_delta",
			TurnID: t.req.TurnID,
			Delta:  text,
		})

	case "tool_call":
		t.closeThinkingIfOpen()
		callID := p.Update.ToolCallID
		if callID == "" {
			callID = uuid.NewString()
		}
		toolName := firstNonEmpty(p.Update.ToolName, p.Update.Title, p.Update.Kind, "Tool")
		input := toMapAny(p.Update.RawInput)

		t.mu.Lock()
		t.started[callID] = true
		t.toolNames[callID] = toolName
		t.toolInputs[callID] = input
		t.mu.Unlock()

		taskInfo := extractTaskToolInfo(toolName, input)
		if !taskInfo.IsTask && p.Update.Kind != "" {
			taskInfo = extractTaskToolInfo(p.Update.Kind, input)
		}
		if taskInfo.IsTask {
			title := taskInfo.Title
			if p.Update.Title != "" && !strings.EqualFold(p.Update.Title, toolName) && (title == "" || isGenericTaskTitle(title)) {
				title = p.Update.Title
			}
			now := nowRFC3339()
			task := &protocol.BackgroundTask{
				ID:           callID,
				TaskID:       callID,
				ThreadID:     t.req.ThreadID,
				TurnID:       t.req.TurnID,
				CallID:       callID,
				Kind:         taskInfo.Kind,
				Title:        title,
				Role:         taskInfo.Role,
				Model:        taskInfo.Model,
				Harness:      protocol.HarnessOpenCode,
				Status:       protocol.BackgroundTaskRunning,
				LiveActivity: taskInfo.LiveActivity,
				Command:      taskInfo.Command,
				StartedAt:    now,
			}
			t.mu.Lock()
			t.activeTasks[callID] = task
			snapshot := cloneBackgroundTask(task)
			t.mu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:         "task_started",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + callID,
				TaskID:       callID,
				CallID:       callID,
				Kind:         snapshot.Kind,
				Title:        snapshot.Title,
				Role:         snapshot.Role,
				Model:        snapshot.Model,
				Command:      snapshot.Command,
				Task:         snapshot,
				LiveActivity: taskInfo.LiveActivity,
				StartedAt:    now,
			})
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

	case "tool_call_update":
		callID := p.Update.ToolCallID
		if callID == "" {
			return
		}
		t.mu.Lock()
		wasStarted := t.started[callID]
		toolName := t.toolNames[callID]
		if toolName == "" {
			toolName = firstNonEmpty(p.Update.ToolName, p.Update.Title, p.Update.Kind, "Tool")
			t.toolNames[callID] = toolName
		}
		input := toMapAny(p.Update.RawInput)
		if len(input) > 0 {
			t.toolInputs[callID] = input
		} else {
			input = t.toolInputs[callID]
		}
		t.started[callID] = true
		_, isTask := t.activeTasks[callID]
		t.mu.Unlock()

		if !wasStarted {
			taskInfo := extractTaskToolInfo(toolName, input)
			if !taskInfo.IsTask && p.Update.Kind != "" {
				taskInfo = extractTaskToolInfo(p.Update.Kind, input)
			}
			if taskInfo.IsTask {
				isTask = true
				now := nowRFC3339()
				task := &protocol.BackgroundTask{
					ID:           callID,
					TaskID:       callID,
					ThreadID:     t.req.ThreadID,
					TurnID:       t.req.TurnID,
					CallID:       callID,
					Kind:         taskInfo.Kind,
					Title:        firstNonEmpty(taskInfo.Title, p.Update.Title),
					Role:         taskInfo.Role,
					Model:        taskInfo.Model,
					Harness:      protocol.HarnessOpenCode,
					Status:       protocol.BackgroundTaskRunning,
					LiveActivity: taskInfo.LiveActivity,
					Command:      taskInfo.Command,
					StartedAt:    now,
				}
				t.mu.Lock()
				t.activeTasks[callID] = task
				snapshot := cloneBackgroundTask(task)
				t.mu.Unlock()

				t.cb.emit(protocol.StreamEvent{
					Type:         "task_started",
					TurnID:       t.req.TurnID,
					BlockID:      "task-" + callID,
					TaskID:       callID,
					CallID:       callID,
					Kind:         snapshot.Kind,
					Title:        snapshot.Title,
					Role:         snapshot.Role,
					Model:        snapshot.Model,
					Command:      snapshot.Command,
					Task:         snapshot,
					LiveActivity: taskInfo.LiveActivity,
					StartedAt:    now,
				})
			} else {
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
			}
		}

		status := strings.ToLower(strings.TrimSpace(p.Update.Status))
		output := p.Update.RawOutput
		if output == nil {
			if txt := extractACPContentText(p.Update.Content); txt != "" {
				output = txt
			}
		}

		if isTask {
			outStr := stringifyTaskOutput(output)
			switch status {
			case "completed", "done", "failed", "error", "denied", "cancelled", "stopped":
				t.mu.Lock()
				delete(t.activeTasks, callID)
				t.mu.Unlock()

				mapped := mapBackgroundTaskStatus(status, false)
				if mapped == "" {
					mapped = protocol.BackgroundTaskCompleted
				}
				errStr := ""
				if mapped == protocol.BackgroundTaskError {
					errStr = outStr
				}
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + callID,
					TaskID:      callID,
					CallID:      callID,
					Status:      string(mapped),
					Summary:     summarizeTaskOutput(outStr),
					Output:      outStr,
					Error:       errStr,
					CompletedAt: nowRFC3339(),
				})
			default:
				liveAct := ""
				if p.Update.Title != "" && !strings.EqualFold(p.Update.Title, toolName) {
					liveAct = p.Update.Title
				}
				if outStr != "" || liveAct != "" || status != "" {
					t.cb.emit(protocol.StreamEvent{
						Type:         "task_updated",
						TurnID:       t.req.TurnID,
						BlockID:      "task-" + callID,
						TaskID:       callID,
						CallID:       callID,
						Status:       string(mapBackgroundTaskStatus(status, false)),
						LiveActivity: liveAct,
						OutputDelta:  outStr,
					})
				}
			}
			return
		}

		switch status {
		case "completed", "done", "failed", "error", "denied", "cancelled":
			mapped := string(protocol.ToolCallCompleted)
			errStr := ""
			switch status {
			case "failed", "error":
				mapped = string(protocol.ToolCallError)
				if output != nil {
					errStr = fmt.Sprint(output)
				}
			case "denied":
				mapped = string(protocol.ToolCallDenied)
			case "cancelled":
				mapped = string(protocol.ToolCallCancelled)
			}
			var diffRaw json.RawMessage
			if mapped == string(protocol.ToolCallCompleted) {
				diffRaw = BuildEditToolDiff(toolName, input)
			}
			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + callID,
				CallID:      callID,
				Status:      mapped,
				Output:      output,
				Error:       errStr,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		default:
			if output != nil || len(input) > 0 {
				var outDelta string
				if s, ok := output.(string); ok {
					outDelta = s
				}
				t.cb.emit(protocol.StreamEvent{
					Type:        "tool_call_delta",
					TurnID:      t.req.TurnID,
					BlockID:     "tool-" + callID,
					CallID:      callID,
					Input:       input,
					OutputDelta: outDelta,
				})
			}
		}

	case "plan", "plan_proposed":
		t.closeThinkingIfOpen()
		md := firstNonEmpty(p.Update.Markdown, p.Update.Plan, extractACPContentText(p.Update.Content))
		if md != "" {
			planID := uuid.NewString()
			t.cb.emit(protocol.StreamEvent{
				Type:     "plan_proposed",
				TurnID:   t.req.TurnID,
				BlockID:  "plan-" + planID,
				PlanID:   planID,
				Title:    firstNonEmpty(p.Update.Title, ExtractPlanTitle(md)),
				Overview: ExtractPlanOverview(md),
				Markdown: md,
				Status:   planStatusFor(t.req),
			})
		}

	case "usage", "token_usage", "usage_update":
		if p.Update.Used != nil && p.Update.Size != nil {
			t.noteContextUsage(*p.Update.Used, int(*p.Update.Size))
		}
		if p.Update.Usage != nil {
			step := &protocol.TurnUsage{
				InputTokens:      p.Update.Usage.InputTokens,
				OutputTokens:     p.Update.Usage.OutputTokens,
				CacheReadTokens:  p.Update.Usage.CacheReadTokens,
				CacheWriteTokens: p.Update.Usage.CacheWriteTokens,
				ReasoningTokens:  p.Update.Usage.ReasoningTokens,
				TotalTokens:      p.Update.Usage.TotalTokens,
				CostUSD:          p.Update.Usage.CostUSD,
			}
			if step.TotalTokens == 0 {
				step.TotalTokens = step.InputTokens + step.OutputTokens + step.CacheReadTokens + step.CacheWriteTokens + step.ReasoningTokens
			}
			applyListPricing(step, t.req.RouteMeta.Pricing)
			t.mu.Lock()
			t.currentPromptUsage = step
			combined := addTurnUsage(t.completedPromptUsage, *step)
			t.withContextLocked(&combined)
			t.usage = &combined
			cp := combined
			t.mu.Unlock()
			t.emitUsage(&cp)
		}
	}
}

// noteContextUsage records how full the context window is after the latest step (ACP
// usage_update used/size) and re-emits the turn's usage with it, so the context estimate follows
// the latest prompt instead of the turn's summed counters (TON-159).
func (t *openCodeACPTurn) noteContextUsage(used int64, window int) {
	pct, tok := contextUsage(used, window)
	if pct == nil {
		return
	}
	t.mu.Lock()
	t.ctxPercent, t.ctxTokens, t.ctxWindow = pct, tok, window
	var u *protocol.TurnUsage
	if t.usage != nil {
		cp := *t.usage
		t.withContextLocked(&cp)
		t.usage = &cp
		u = &cp
	}
	t.mu.Unlock()
	if u != nil {
		t.emitUsage(u)
	}
}

// withContextLocked copies the latest context-window reading onto u (t.mu held).
func (t *openCodeACPTurn) withContextLocked(u *protocol.TurnUsage) {
	if t.ctxPercent == nil {
		return
	}
	pct, tok, w := *t.ctxPercent, *t.ctxTokens, t.ctxWindow
	u.ContextUsedPercent, u.ContextUsedTokens, u.ContextWindow = &pct, &tok, &w
}

func (t *openCodeACPTurn) emitUsage(u *protocol.TurnUsage) {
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

func extractACPContentText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case map[string]any:
		if txt, ok := c["text"].(string); ok {
			return txt
		}
	case []any:
		var sb strings.Builder
		for _, item := range c {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok {
					sb.WriteString(txt)
				}
			}
		}
		return sb.String()
	}
	return ""
}

func toMapAny(v any) map[string]any {
	if v == nil {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"value": v}
}
