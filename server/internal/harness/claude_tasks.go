package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type toolUseResultBG struct {
	isBackgrounded bool
	bgTaskID       string
}

func parseToolUseResultBG(raw json.RawMessage) toolUseResultBG {
	if len(raw) == 0 {
		return toolUseResultBG{}
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return toolUseResultBG{}
	}
	return inspectBGMap(m)
}

func inspectBGMap(m map[string]any) toolUseResultBG {
	bgID := firstStringField(m, "backgroundTaskId", "background_task_id", "task_id", "taskId", "shell_id", "shellId", "agentId", "agent_id")
	status := strings.ToLower(firstStringField(m, "status"))
	isBG := boolField(m, "is_backgrounded", "isBackgrounded", "isAsync", "is_async", "backgrounded") ||
		status == "async_launched" || status == "backgrounded" || status == "running"
	return toolUseResultBG{
		isBackgrounded: isBG,
		bgTaskID:       bgID,
	}
}

func (t *claudeActiveTurn) lookupActiveTask(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", false
	}
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	if canon, ok := t.taskAliasToCanon[id]; ok {
		if _, exists := t.activeTasks[canon]; exists {
			return canon, true
		}
	}
	if _, exists := t.activeTasks[id]; exists {
		return id, true
	}
	return "", false
}

func (t *claudeActiveTurn) ensureTaskFromTool(callID, toolName string, input map[string]any) {
	info := extractTaskToolInfo(toolName, input)
	if !info.IsTask {
		return
	}

	now := nowRFC3339()
	t.stateMu.Lock()
	existing, exists := t.activeTasks[callID]
	if !exists {
		task := &protocol.BackgroundTask{
			ID:           callID,
			TaskID:       callID,
			ThreadID:     t.req.ThreadID,
			TurnID:       t.req.TurnID,
			CallID:       callID,
			Kind:         info.Kind,
			Title:        info.Title,
			Role:         info.Role,
			Model:        info.Model,
			Harness:      protocol.HarnessClaudeCode,
			Status:       protocol.BackgroundTaskRunning,
			LiveActivity: info.LiveActivity,
			Command:      info.Command,
			StartedAt:    now,
		}
		t.activeTasks[callID] = task
		t.taskAliasToCanon[callID] = callID
		snapshot := cloneBackgroundTask(task)
		t.stateMu.Unlock()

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
			LiveActivity: snapshot.LiveActivity,
			StartedAt:    now,
		})
		return
	}

	changed := false
	if info.Title != "" && (existing.Title == "" || isGenericTaskTitle(existing.Title)) && existing.Title != info.Title {
		existing.Title = info.Title
		changed = true
	}
	if info.Role != "" && existing.Role == "" {
		existing.Role = info.Role
		changed = true
	}
	if info.Model != "" && existing.Model == "" {
		existing.Model = info.Model
		changed = true
	}
	if info.Command != "" && existing.Command == "" {
		existing.Command = info.Command
		changed = true
	}
	if info.Kind != "" && existing.Kind == "" {
		existing.Kind = info.Kind
		changed = true
	}
	var snapshot *protocol.BackgroundTask
	if changed {
		snapshot = cloneBackgroundTask(existing)
	}
	t.stateMu.Unlock()

	if changed && snapshot != nil {
		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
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
			LiveActivity: snapshot.LiveActivity,
		})
	}
}

func isGenericTaskTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case "", "Subagent", "Monitor", "Background Shell", "Background Task", "Agent", "Task":
		return true
	default:
		return false
	}
}

func (t *claudeActiveTurn) handleTaskToolResult(
	taskID, callID string,
	isError bool,
	outputText string,
	rawContent json.RawMessage,
	bgMeta toolUseResultBG,
) {
	// Check raw content JSON for background indicators too.
	contentBG := parseToolUseResultBG(rawContent)
	stillBG := bgMeta.isBackgrounded || contentBG.isBackgrounded
	bgTaskID := firstNonEmpty(bgMeta.bgTaskID, contentBG.bgTaskID)

	t.stateMu.Lock()
	task := t.activeTasks[taskID]
	taskKind := protocol.BackgroundTaskSubagent
	if task != nil {
		taskKind = task.Kind
	}
	if !isError {
		textBG, textID := parseBackgroundTaskOutputHint(taskKind, outputText)
		if textBG {
			stillBG = true
		}
		if bgTaskID == "" && textID != "" {
			bgTaskID = textID
		}
	}

	var orphanToClose string
	if stillBG && !isError {
		if bgTaskID != "" {
			orphanToClose = t.bindNativeTaskAliasLocked(bgTaskID, taskID)
		}
		liveAct := "Running in background…"
		if taskKind == protocol.BackgroundTaskMonitor {
			liveAct = "Monitoring…"
		} else if taskKind == protocol.BackgroundTaskSubagent {
			liveAct = "Working in background…"
		}
		if task != nil {
			task.Status = protocol.BackgroundTaskRunning
			task.LiveActivity = liveAct
		}
		t.stateMu.Unlock()

		if orphanToClose != "" {
			t.emitOrphanTaskClosed(orphanToClose, callID)
		}

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + taskID,
			TaskID:       taskID,
			CallID:       callID,
			Status:       string(protocol.BackgroundTaskRunning),
			LiveActivity: liveAct,
			OutputDelta:  outputText,
		})
		return
	}

	finalStatus := protocol.BackgroundTaskCompleted
	errText := ""
	if isError {
		finalStatus = protocol.BackgroundTaskError
		errText = outputText
	}
	completedAt := nowRFC3339()
	if task != nil {
		task.Status = finalStatus
		task.LiveActivity = ""
		task.CompletedAt = completedAt
	}
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + taskID,
		TaskID:      taskID,
		CallID:      callID,
		Status:      string(finalStatus),
		Summary:     summarizeTaskOutput(outputText),
		Output:      outputText,
		Error:       errText,
		CompletedAt: completedAt,
	})
}

func parseBackgroundTaskOutputHint(kind protocol.BackgroundTaskKind, outputText string) (bool, string) {
	if strings.TrimSpace(outputText) == "" {
		return false, ""
	}
	low := strings.ToLower(outputText)
	switch kind {
	case protocol.BackgroundTaskMonitor:
		if strings.Contains(low, "monitor started") || strings.Contains(low, "running in background") || strings.Contains(low, "is_backgrounded") {
			return true, extractPrefixedToken(outputText, "(task ")
		}
	case protocol.BackgroundTaskShell:
		if strings.Contains(low, "running in background") || strings.Contains(low, "is_backgrounded") {
			return true, extractPrefixedToken(outputText, "with id:")
		}
	case protocol.BackgroundTaskSubagent:
		if strings.Contains(low, "async agent launched") {
			return true, extractPrefixedToken(outputText, "agentid:")
		}
	}
	return false, ""
}

// handleAuxiliaryTaskToolResult observes BashOutput, TaskOutput, KillShell, and TaskStop tool_results
// so tracked background tasks update their output or finalize promptly when polled or stopped.
func (t *claudeActiveTurn) handleAuxiliaryTaskToolResult(toolName string, input map[string]any, outputText string) {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	if input == nil {
		return
	}
	targetID := firstStringField(input, "shell_id", "shellId", "bash_id", "bashId", "task_id", "taskId", "id")
	if targetID == "" {
		return
	}
	canonID, ok := t.lookupActiveTask(targetID)
	if !ok {
		return
	}

	switch lower {
	case "killshell", "kill_shell", "taskstop", "task_stop":
		completedAt := nowRFC3339()
		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
			t.stateMu.Unlock()
			return
		}
		task.Status = protocol.BackgroundTaskStopped
		task.LiveActivity = ""
		task.CompletedAt = completedAt
		callID := task.CallID
		t.stateMu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      callID,
			Status:      string(protocol.BackgroundTaskStopped),
			Summary:     firstNonEmpty(summarizeTaskOutput(outputText), "Stopped"),
			Output:      outputText,
			CompletedAt: completedAt,
		})

	case "bashoutput", "bash_output", "taskoutput", "task_output":
		lowOut := strings.ToLower(outputText)
		if strings.Contains(lowOut, "status: completed") || strings.Contains(lowOut, "<status>completed</status>") ||
			strings.Contains(lowOut, "exited with code") || strings.Contains(lowOut, "status: failed") ||
			strings.Contains(lowOut, "<status>failed</status>") || strings.Contains(lowOut, "status: killed") ||
			strings.Contains(lowOut, "status: stopped") {
			finalStatus := protocol.BackgroundTaskCompleted
			if strings.Contains(lowOut, "status: failed") || strings.Contains(lowOut, "<status>failed</status>") {
				finalStatus = protocol.BackgroundTaskError
			} else if strings.Contains(lowOut, "status: killed") || strings.Contains(lowOut, "status: stopped") {
				finalStatus = protocol.BackgroundTaskStopped
			}
			completedAt := nowRFC3339()
			t.stateMu.Lock()
			task := t.activeTasks[canonID]
			if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
				t.stateMu.Unlock()
				return
			}
			task.Status = finalStatus
			task.LiveActivity = ""
			task.CompletedAt = completedAt
			callID := task.CallID
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				CallID:      callID,
				Status:      string(finalStatus),
				Summary:     summarizeTaskOutput(outputText),
				Output:      outputText,
				CompletedAt: completedAt,
			})
		} else if strings.TrimSpace(outputText) != "" {
			t.cb.emit(protocol.StreamEvent{
				Type:        "task_updated",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				OutputDelta: outputText,
			})
		}
	}
}

func extractPrefixedToken(text, prefix string) string {
	lowText := strings.ToLower(text)
	lowPrefix := strings.ToLower(prefix)
	idx := strings.Index(lowText, lowPrefix)
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(text[idx+len(prefix):])
	if rest == "" {
		return ""
	}
	end := strings.IndexFunc(rest, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-')
	})
	if end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}

// --- Subagent nested child routing (`parent_tool_use_id != ""`) ---

func (t *claudeActiveTurn) handleSubagentStreamEvent(taskID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var ev struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock struct {
			Type     string         `json:"type"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			Input    map[string]any `json:"input"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}

	tr := true
	fl := false

	switch ev.Type {
	case "message_start":
		t.stateMu.Lock()
		t.subBlocks[taskID] = make(map[int]*claudeBlockState)
		t.subStreamedText[taskID] = false
		t.subStreamedThink[taskID] = false
		t.stateMu.Unlock()

	case "content_block_start":
		t.stateMu.Lock()
		t.blockSeq++
		seq := t.blockSeq
		if t.subBlocks[taskID] == nil {
			t.subBlocks[taskID] = make(map[int]*claudeBlockState)
		}
		switch ev.ContentBlock.Type {
		case "thinking":
			blkID := fmt.Sprintf("sub-thinking-%s-%d", taskID, seq)
			blk := &claudeBlockState{
				kind:      "thinking",
				blockID:   blkID,
				startedAt: time.Now(),
			}
			initThinking := ev.ContentBlock.Thinking
			if initThinking != "" {
				blk.buf.WriteString(initThinking)
				blk.title = ExtractThinkingTitle(initThinking)
				t.subStreamedThink[taskID] = true
			}
			t.subBlocks[taskID][ev.Index] = blk
			title := blk.title
			t.stateMu.Unlock()

			liveAct := firstNonEmpty(title, "Thinking")
			var step *protocol.ChatBlock
			if initThinking != "" {
				step = &protocol.ChatBlock{
					ID:        blkID,
					ThreadID:  t.req.ThreadID,
					TurnID:    t.req.TurnID,
					Kind:      protocol.BlockKindThinking,
					Content:   initThinking,
					Title:     title,
					Streaming: &tr,
					CreatedAt: nowRFC3339(),
				}
			}
			t.emitSubagentUpdate(taskID, liveAct, step)

		case "text":
			blkID := fmt.Sprintf("sub-text-%s-%d", taskID, seq)
			blk := &claudeBlockState{
				kind:    "text",
				blockID: blkID,
			}
			initText := ev.ContentBlock.Text
			if initText != "" {
				blk.buf.WriteString(initText)
				t.subStreamedText[taskID] = true
			}
			t.subBlocks[taskID][ev.Index] = blk
			t.stateMu.Unlock()

			if initText != "" {
				step := &protocol.ChatBlock{
					ID:        blkID,
					ThreadID:  t.req.ThreadID,
					TurnID:    t.req.TurnID,
					Kind:      protocol.BlockKindText,
					Content:   initText,
					Streaming: &tr,
					CreatedAt: nowRFC3339(),
				}
				t.emitSubagentUpdate(taskID, "Responding", step)
			}

		case "tool_use":
			callID := ev.ContentBlock.ID
			if callID == "" {
				callID = fmt.Sprintf("sub-call-%s-%d", taskID, seq)
			}
			toolName := ev.ContentBlock.Name
			input := ev.ContentBlock.Input
			if input == nil {
				input = map[string]any{}
			}
			t.subBlocks[taskID][ev.Index] = &claudeBlockState{
				kind:     "tool_use",
				blockID:  "tool-" + callID,
				callID:   callID,
				toolName: toolName,
			}
			t.subStartedTools[callID] = true
			t.subToolMeta[callID] = &claudeToolMeta{toolName: toolName, input: input}
			t.stateMu.Unlock()

			now := nowRFC3339()
			step := &protocol.ChatBlock{
				ID:        "tool-" + callID,
				ThreadID:  t.req.ThreadID,
				TurnID:    t.req.TurnID,
				Kind:      protocol.BlockKindToolCall,
				CallID:    callID,
				ToolName:  toolName,
				Category:  NormalizeToolCategory(toolName),
				Status:    string(protocol.ToolCallRunning),
				Input:     input,
				StartedAt: now,
				CreatedAt: now,
			}
			t.emitSubagentUpdate(taskID, summarizeToolActivity(toolName, input), step)

		default:
			t.stateMu.Unlock()
		}

	case "content_block_delta":
		t.stateMu.Lock()
		blk := t.subBlocks[taskID][ev.Index]
		if blk == nil {
			t.stateMu.Unlock()
			return
		}
		switch ev.Delta.Type {
		case "thinking_delta":
			if ev.Delta.Thinking == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.Thinking)
			if blk.title == "" {
				blk.title = ExtractThinkingTitle(blk.buf.String())
			}
			t.subStreamedThink[taskID] = true
			blkID, title, content := blk.blockID, blk.title, blk.buf.String()
			t.stateMu.Unlock()

			step := &protocol.ChatBlock{
				ID:        blkID,
				ThreadID:  t.req.ThreadID,
				TurnID:    t.req.TurnID,
				Kind:      protocol.BlockKindThinking,
				Content:   content,
				Title:     title,
				Streaming: &tr,
			}
			t.emitSubagentUpdate(taskID, firstNonEmpty(title, "Thinking"), step)

		case "text_delta":
			if ev.Delta.Text == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.Text)
			t.subStreamedText[taskID] = true
			blkID, content := blk.blockID, blk.buf.String()
			t.stateMu.Unlock()

			step := &protocol.ChatBlock{
				ID:        blkID,
				ThreadID:  t.req.ThreadID,
				TurnID:    t.req.TurnID,
				Kind:      protocol.BlockKindText,
				Content:   content,
				Streaming: &tr,
			}
			t.emitSubagentUpdate(taskID, "Responding", step)

		case "input_json_delta":
			if ev.Delta.PartialJSON != "" {
				blk.buf.WriteString(ev.Delta.PartialJSON)
			}
			t.stateMu.Unlock()

		default:
			t.stateMu.Unlock()
		}

	case "content_block_stop":
		t.stateMu.Lock()
		blk := t.subBlocks[taskID][ev.Index]
		delete(t.subBlocks[taskID], ev.Index)
		if blk == nil {
			t.stateMu.Unlock()
			return
		}
		switch blk.kind {
		case "thinking":
			dur := time.Since(blk.startedAt).Milliseconds()
			content := blk.buf.String()
			title := blk.title
			if title == "" {
				title = ExtractThinkingTitle(content)
			}
			blkID := blk.blockID
			t.stateMu.Unlock()
			if content != "" {
				step := &protocol.ChatBlock{
					ID:         blkID,
					ThreadID:   t.req.ThreadID,
					TurnID:     t.req.TurnID,
					Kind:       protocol.BlockKindThinking,
					Content:    content,
					Title:      title,
					DurationMS: &dur,
					Streaming:  &fl,
				}
				t.emitSubagentUpdate(taskID, firstNonEmpty(title, "Thinking"), step)
			}

		case "text":
			content := blk.buf.String()
			blkID := blk.blockID
			t.stateMu.Unlock()
			if content != "" {
				step := &protocol.ChatBlock{
					ID:        blkID,
					ThreadID:  t.req.ThreadID,
					TurnID:    t.req.TurnID,
					Kind:      protocol.BlockKindText,
					Content:   content,
					Streaming: &fl,
				}
				t.emitSubagentUpdate(taskID, "Responding", step)
			}

		case "tool_use":
			rawJSON := strings.TrimSpace(blk.buf.String())
			callID, toolName := blk.callID, blk.toolName
			var parsed map[string]any
			if rawJSON != "" && json.Unmarshal([]byte(rawJSON), &parsed) == nil && len(parsed) > 0 {
				if meta, ok := t.subToolMeta[callID]; ok {
					meta.input = parsed
				}
			}
			t.stateMu.Unlock()
			if len(parsed) > 0 {
				step := &protocol.ChatBlock{
					ID:       "tool-" + callID,
					ThreadID: t.req.ThreadID,
					TurnID:   t.req.TurnID,
					Kind:     protocol.BlockKindToolCall,
					CallID:   callID,
					ToolName: toolName,
					Category: NormalizeToolCategory(toolName),
					Status:   string(protocol.ToolCallRunning),
					Input:    parsed,
				}
				t.emitSubagentUpdate(taskID, summarizeToolActivity(toolName, parsed), step)
			}

		default:
			t.stateMu.Unlock()
		}

	case "message_stop":
		t.stateMu.Lock()
		delete(t.subBlocks, taskID)
		t.subStreamedText[taskID] = false
		t.subStreamedThink[taskID] = false
		t.stateMu.Unlock()
	}
}

func (t *claudeActiveTurn) handleSubagentAssistantMessage(taskID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		Content []struct {
			Type     string         `json:"type"`
			Text     string         `json:"text"`
			Thinking string         `json:"thinking"`
			ID       string         `json:"id"`
			Name     string         `json:"name"`
			Input    map[string]any `json:"input"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}

	t.stateMu.Lock()
	alreadyText := t.subStreamedText[taskID]
	alreadyThink := t.subStreamedThink[taskID]
	if len(t.subBlocks[taskID]) == 0 {
		t.subStreamedText[taskID] = false
		t.subStreamedThink[taskID] = false
	}
	t.stateMu.Unlock()

	fl := false
	for _, block := range msg.Content {
		switch block.Type {
		case "thinking":
			if !alreadyThink && block.Thinking != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("sub-thinking-%s-%d", taskID, t.blockSeq)
				t.stateMu.Unlock()

				title := ExtractThinkingTitle(block.Thinking)
				step := &protocol.ChatBlock{
					ID:        blkID,
					ThreadID:  t.req.ThreadID,
					TurnID:    t.req.TurnID,
					Kind:      protocol.BlockKindThinking,
					Content:   block.Thinking,
					Title:     title,
					Streaming: &fl,
					CreatedAt: nowRFC3339(),
				}
				t.emitSubagentUpdate(taskID, firstNonEmpty(title, "Thinking"), step)
			}

		case "text":
			if !alreadyText && block.Text != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("sub-text-%s-%d", taskID, t.blockSeq)
				t.stateMu.Unlock()

				step := &protocol.ChatBlock{
					ID:        blkID,
					ThreadID:  t.req.ThreadID,
					TurnID:    t.req.TurnID,
					Kind:      protocol.BlockKindText,
					Content:   block.Text,
					Streaming: &fl,
					CreatedAt: nowRFC3339(),
				}
				t.emitSubagentUpdate(taskID, "Responding", step)
			}

		case "tool_use":
			callID := block.ID
			if callID == "" {
				continue
			}
			input := block.Input
			if input == nil {
				input = map[string]any{}
			}
			t.stateMu.Lock()
			t.subStartedTools[callID] = true
			t.subToolMeta[callID] = &claudeToolMeta{toolName: block.Name, input: input}
			t.stateMu.Unlock()

			now := nowRFC3339()
			step := &protocol.ChatBlock{
				ID:        "tool-" + callID,
				ThreadID:  t.req.ThreadID,
				TurnID:    t.req.TurnID,
				Kind:      protocol.BlockKindToolCall,
				CallID:    callID,
				ToolName:  block.Name,
				Category:  NormalizeToolCategory(block.Name),
				Status:    string(protocol.ToolCallRunning),
				Input:     input,
				StartedAt: now,
				CreatedAt: now,
			}
			t.emitSubagentUpdate(taskID, summarizeToolActivity(block.Name, input), step)
		}
	}
}

func (t *claudeActiveTurn) handleSubagentUserMessage(taskID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || len(msg.Content) == 0 {
		return
	}
	var blocks []struct {
		Type      string          `json:"type"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Content   json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
		return
	}

	for _, b := range blocks {
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		outputText := extractToolResultContent(b.Content)
		status := string(protocol.ToolCallCompleted)
		errText := ""
		if b.IsError {
			status = string(protocol.ToolCallError)
			errText = outputText
		}

		t.stateMu.Lock()
		meta := t.subToolMeta[b.ToolUseID]
		t.stateMu.Unlock()

		toolName := ""
		var input map[string]any
		var diffRaw json.RawMessage
		if meta != nil {
			toolName = meta.toolName
			input = meta.input
			if !b.IsError {
				diffRaw = BuildEditToolDiff(meta.toolName, meta.input)
			}
		}

		step := &protocol.ChatBlock{
			ID:          "tool-" + b.ToolUseID,
			ThreadID:    t.req.ThreadID,
			TurnID:      t.req.TurnID,
			Kind:        protocol.BlockKindToolCall,
			CallID:      b.ToolUseID,
			ToolName:    toolName,
			Category:    NormalizeToolCategory(toolName),
			Status:      status,
			Input:       input,
			Output:      outputText,
			Error:       errText,
			CompletedAt: nowRFC3339(),
			Diff:        diffRaw,
		}
		t.emitSubagentUpdate(taskID, "Thinking", step)
	}
}

func (t *claudeActiveTurn) emitSubagentUpdate(taskID, liveActivity string, step *protocol.ChatBlock) {
	t.stateMu.Lock()
	if task, ok := t.activeTasks[taskID]; ok && liveActivity != "" {
		task.LiveActivity = liveActivity
	}
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:         "task_updated",
		TurnID:       t.req.TurnID,
		BlockID:      "task-" + taskID,
		TaskID:       taskID,
		ParentCallID: taskID,
		LiveActivity: liveActivity,
		Step:         step,
	})
}

// --- Native Claude Code `type: "system"` task lifecycle frames ---

func (t *claudeActiveTurn) handleSystemTaskEvent(subtype string, rawLine []byte) {
	var frame struct {
		TaskID          string          `json:"task_id"`
		TaskIDCamel     string          `json:"taskId"`
		ID              string          `json:"id"`
		ToolUseID       string          `json:"tool_use_id"`
		ToolUseIDCamel  string          `json:"toolUseId"`
		CallID          string          `json:"call_id"`
		CallIDCamel     string          `json:"callId"`
		TaskType        string          `json:"task_type"`
		TaskTypeCamel   string          `json:"taskType"`
		Kind            string          `json:"kind"`
		Description     string          `json:"description"`
		Title           string          `json:"title"`
		Name            string          `json:"name"`
		Role            string          `json:"role"`
		SubagentType    string          `json:"subagent_type"`
		AgentType       string          `json:"agent_type"`
		Model           string          `json:"model"`
		Command         string          `json:"command"`
		Status          string          `json:"status"`
		IsError         bool            `json:"is_error"`
		IsBackgrounded  *bool           `json:"is_backgrounded"`
		Summary         string          `json:"summary"`
		Output          string          `json:"output"`
		OutputDelta     string          `json:"output_delta"`
		OutputDeltaCml  string          `json:"outputDelta"`
		Delta           string          `json:"delta"`
		Result          string          `json:"result"`
		Message         string          `json:"message"`
		LastToolName    string          `json:"last_tool_name"`
		LastToolNameCml string          `json:"lastToolName"`
		LiveActivity    string          `json:"live_activity"`
		LiveActivityCml string          `json:"liveActivity"`
		CurrentActivity string          `json:"current_activity"`
		Activity        string          `json:"activity"`
		Progress        json.RawMessage `json:"progress"`
		Patch           *struct {
			Status      string `json:"status"`
			Description string `json:"description"`
			Summary     string `json:"summary"`
			Activity    string `json:"activity"`
			Output      string `json:"output"`
			Error       string `json:"error"`
			EndTime     *int64 `json:"end_time"`
		} `json:"patch"`
		Tasks []struct {
			TaskID      string `json:"task_id"`
			ID          string `json:"id"`
			ToolUseID   string `json:"tool_use_id"`
			TaskType    string `json:"task_type"`
			Kind        string `json:"kind"`
			Description string `json:"description"`
			Title       string `json:"title"`
			Command     string `json:"command"`
			Status      string `json:"status"`
			Summary     string `json:"summary"`
			Output      string `json:"output"`
			Activity    string `json:"activity"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(rawLine, &frame); err != nil {
		return
	}

	rawTaskID := firstNonEmpty(frame.TaskID, frame.TaskIDCamel, frame.ID)
	callID := firstNonEmpty(frame.ToolUseID, frame.ToolUseIDCamel, frame.CallID, frame.CallIDCamel)
	kind := mapSystemTaskKind(firstNonEmpty(frame.TaskType, frame.TaskTypeCamel, frame.Kind))
	title := firstNonEmpty(frame.Description, frame.Title, frame.Name)
	role := firstNonEmpty(frame.SubagentType, frame.Role, frame.AgentType)
	liveAct := extractProgressActivity(
		firstNonEmpty(frame.LiveActivity, frame.LiveActivityCml, frame.CurrentActivity, frame.Activity),
		firstNonEmpty(frame.LastToolName, frame.LastToolNameCml),
		frame.Progress,
	)

	switch subtype {
	case "task_started":
		// Skip foreground local_bash task_started frames (normal Bash calls that already have a tool_call block).
		if kind == protocol.BackgroundTaskShell && frame.IsBackgrounded != nil && !*frame.IsBackgrounded {
			if _, exists := t.lookupActiveTask(callID); !exists {
				return
			}
		}
		t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, liveAct)

	case "task_updated", "task_progress":
		rawStatus := frame.Status
		summary := frame.Summary
		outDelta := firstNonEmptyPreserveWhitespace(frame.OutputDelta, frame.OutputDeltaCml, frame.Delta, frame.Output)
		errText := ""
		if frame.Patch != nil {
			if rawStatus == "" {
				rawStatus = frame.Patch.Status
			}
			if title == "" {
				title = frame.Patch.Description
			}
			if summary == "" {
				summary = frame.Patch.Summary
			}
			if liveAct == "" {
				liveAct = frame.Patch.Activity
			}
			if outDelta == "" {
				outDelta = frame.Patch.Output
			}
			if frame.Patch.Error != "" {
				errText = frame.Patch.Error
			}
		}
		mappedStatus := mapBackgroundTaskStatus(rawStatus, frame.IsError || errText != "")
		isTerminal := mappedStatus == protocol.BackgroundTaskCompleted || mappedStatus == protocol.BackgroundTaskError || mappedStatus == protocol.BackgroundTaskStopped

		// Avoid spawning a brand-new task block for a terminal task_updated of an untracked foreground Bash call.
		canonID, exists := t.lookupActiveTask(rawTaskID)
		if !exists && callID != "" {
			canonID, exists = t.lookupActiveTask(callID)
		}
		if !exists {
			if isTerminal {
				return
			}
			canonID = t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, liveAct)
		}

		if isTerminal {
			completedAt := nowRFC3339()
			t.stateMu.Lock()
			task := t.activeTasks[canonID]
			if task != nil && (task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError || task.Status == protocol.BackgroundTaskStopped) {
				t.stateMu.Unlock()
				return
			}
			if task != nil {
				task.Status = mappedStatus
				task.LiveActivity = ""
				task.CompletedAt = completedAt
				if summary != "" {
					task.Summary = summary
				}
			}
			resolvedCallID := callID
			if resolvedCallID == "" && task != nil {
				resolvedCallID = task.CallID
			}
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + canonID,
				TaskID:      canonID,
				CallID:      resolvedCallID,
				Status:      string(mappedStatus),
				Summary:     firstNonEmpty(summary, summarizeTaskOutput(outDelta)),
				Output:      outDelta,
				Error:       errText,
				CompletedAt: completedAt,
			})
			return
		}

		if liveAct == "" && title != "" {
			liveAct = title
		}

		t.stateMu.Lock()
		if task, ok := t.activeTasks[canonID]; ok {
			if liveAct != "" {
				task.LiveActivity = liveAct
			}
			if mappedStatus != "" {
				task.Status = mappedStatus
			}
			if summary != "" {
				task.Summary = summary
			}
		}
		t.stateMu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_updated",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + canonID,
			TaskID:       canonID,
			CallID:       callID,
			Status:       string(mappedStatus),
			LiveActivity: liveAct,
			Summary:      summary,
			OutputDelta:  outDelta,
		})

	case "task_notification":
		// If this notification belongs to an untracked foreground Bash tool call, do not spawn a ghost task block.
		canonID, exists := t.lookupActiveTask(rawTaskID)
		if !exists && callID != "" {
			canonID, exists = t.lookupActiveTask(callID)
		}
		if !exists {
			t.stateMu.Lock()
			wasEmittedAsRegularTool := callID != "" && t.emittedToolCalls[callID]
			t.stateMu.Unlock()
			if wasEmittedAsRegularTool {
				return
			}
			canonID = t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, frame.Model, frame.Command, "")
		}
		finalStatus := mapBackgroundTaskStatus(frame.Status, frame.IsError)
		if finalStatus == "" || finalStatus == protocol.BackgroundTaskRunning || finalStatus == protocol.BackgroundTaskWaiting {
			finalStatus = protocol.BackgroundTaskCompleted
		}
		output := firstNonEmptyPreserveWhitespace(frame.Output, frame.Result, frame.Message)
		summary := firstNonEmpty(frame.Summary, summarizeTaskOutput(output))
		errText := ""
		if finalStatus == protocol.BackgroundTaskError {
			errText = firstNonEmpty(summary, output, "Task failed")
		}
		completedAt := nowRFC3339()

		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		alreadyTerminal := task != nil && (task.Status == protocol.BackgroundTaskCompleted || task.Status == protocol.BackgroundTaskError || task.Status == protocol.BackgroundTaskStopped)
		if task != nil {
			task.Status = finalStatus
			task.LiveActivity = ""
			if task.CompletedAt == "" {
				task.CompletedAt = completedAt
			}
			if summary != "" {
				task.Summary = summary
			}
		}
		resolvedCallID := callID
		if resolvedCallID == "" && task != nil {
			resolvedCallID = task.CallID
		}
		t.scheduleCloseIfIdleLocked()
		t.stateMu.Unlock()

		// Even if task_updated already marked it terminal, emit task_completed if we have richer summary/output.
		if alreadyTerminal && summary == "" && output == "" {
			return
		}

		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      resolvedCallID,
			Status:      string(finalStatus),
			Summary:     summary,
			Output:      output,
			Error:       errText,
			CompletedAt: completedAt,
		})

	case "background_tasks_changed":
		presentCanon := make(map[string]bool, len(frame.Tasks))
		for _, item := range frame.Tasks {
			tid := firstNonEmpty(item.TaskID, item.ID)
			cid := item.ToolUseID
			if tid == "" && cid == "" {
				continue
			}
			k := mapSystemTaskKind(firstNonEmpty(item.TaskType, item.Kind))
			itemTitle := firstNonEmpty(item.Description, item.Title)
			st := mapBackgroundTaskStatus(item.Status, false)

			var canonID string
			var exists bool
			for _, cand := range []string{cid, tid} {
				if cand == "" {
					continue
				}
				if id, ok := t.lookupActiveTask(cand); ok {
					canonID = id
					exists = true
					break
				}
			}
			if !exists {
				canonID = t.upsertSystemTaskStart(tid, cid, k, itemTitle, "", "", item.Command, item.Activity)
				presentCanon[canonID] = true
				if st == protocol.BackgroundTaskCompleted || st == protocol.BackgroundTaskError || st == protocol.BackgroundTaskStopped {
					t.stateMu.Lock()
					if task, ok := t.activeTasks[canonID]; ok {
						task.Status = st
						task.LiveActivity = ""
						task.CompletedAt = nowRFC3339()
					}
					t.stateMu.Unlock()
					t.cb.emit(protocol.StreamEvent{
						Type:        "task_completed",
						TurnID:      t.req.TurnID,
						BlockID:     "task-" + canonID,
						TaskID:      canonID,
						CallID:      cid,
						Status:      string(st),
						Summary:     firstNonEmpty(item.Summary, summarizeTaskOutput(item.Output)),
						Output:      item.Output,
						CompletedAt: nowRFC3339(),
					})
				}
				continue
			}
			presentCanon[canonID] = true

			t.stateMu.Lock()
			var orphanToClose string
			if tid != "" {
				orphanToClose = t.bindNativeTaskAliasLocked(tid, canonID)
			}
			if cid != "" {
				t.taskAliasToCanon[cid] = canonID
			}
			prev := t.activeTasks[canonID]
			prevStatus := protocol.BackgroundTaskRunning
			if prev != nil {
				prevStatus = prev.Status
				if st != "" {
					prev.Status = st
				}
				if item.Activity != "" {
					prev.LiveActivity = item.Activity
				}
			}
			t.stateMu.Unlock()

			if orphanToClose != "" {
				t.emitOrphanTaskClosed(orphanToClose, cid)
			}

			if st != "" && st != prevStatus && (st == protocol.BackgroundTaskCompleted || st == protocol.BackgroundTaskError || st == protocol.BackgroundTaskStopped) {
				t.cb.emit(protocol.StreamEvent{
					Type:        "task_completed",
					TurnID:      t.req.TurnID,
					BlockID:     "task-" + canonID,
					TaskID:      canonID,
					CallID:      cid,
					Status:      string(st),
					Summary:     firstNonEmpty(item.Summary, summarizeTaskOutput(item.Output)),
					Output:      item.Output,
					CompletedAt: nowRFC3339(),
				})
			} else if st != prevStatus || item.Activity != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:         "task_updated",
					TurnID:       t.req.TurnID,
					BlockID:      "task-" + canonID,
					TaskID:       canonID,
					CallID:       cid,
					Status:       string(st),
					LiveActivity: item.Activity,
					Summary:      item.Summary,
				})
			}
		}

		// Any background shell/monitor task previously bound to a native Claude task_id
		// that disappeared from background_tasks_changed has already exited.
		var vanished []struct{ canonID, callID string }
		completedAt := nowRFC3339()
		t.stateMu.Lock()
		for canonID, task := range t.activeTasks {
			if task == nil || presentCanon[canonID] {
				continue
			}
			if task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting {
				continue
			}
			if task.Kind != protocol.BackgroundTaskShell && task.Kind != protocol.BackgroundTaskMonitor {
				continue
			}
			if t.canonToNativeTask[canonID] == "" {
				continue
			}
			task.Status = protocol.BackgroundTaskCompleted
			task.LiveActivity = ""
			task.CompletedAt = completedAt
			vanished = append(vanished, struct{ canonID, callID string }{canonID: canonID, callID: task.CallID})
		}
		t.scheduleCloseIfIdleLocked()
		t.stateMu.Unlock()
		for _, v := range vanished {
			t.cb.emit(protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "task-" + v.canonID,
				TaskID:      v.canonID,
				CallID:      v.callID,
				Status:      string(protocol.BackgroundTaskCompleted),
				CompletedAt: completedAt,
			})
		}
	}
}

// bindNativeTaskAliasLocked aliases rawTaskID -> canonID and, if a duplicate native-ID task entry
// was previously created before the tool_use_id link arrived, merges and removes the duplicate.
// Returns the orphaned task ID if an active duplicate block must be closed via emitOrphanTaskClosed.
func (t *claudeActiveTurn) bindNativeTaskAliasLocked(rawTaskID, canonID string) string {
	if rawTaskID == "" || canonID == "" {
		return ""
	}
	t.taskAliasToCanon[rawTaskID] = canonID
	t.canonToNativeTask[canonID] = rawTaskID
	if rawTaskID == canonID {
		return ""
	}
	orphan, exists := t.activeTasks[rawTaskID]
	if !exists {
		return ""
	}
	if canon, ok := t.activeTasks[canonID]; ok && canon != nil && orphan != nil {
		if canon.Title == "" || isGenericTaskTitle(canon.Title) {
			if orphan.Title != "" && !isGenericTaskTitle(orphan.Title) {
				canon.Title = orphan.Title
			}
		}
		if canon.Command == "" && orphan.Command != "" {
			canon.Command = orphan.Command
		}
		if canon.LiveActivity == "" && orphan.LiveActivity != "" {
			canon.LiveActivity = orphan.LiveActivity
		}
	}
	delete(t.activeTasks, rawTaskID)
	if orphan != nil && (orphan.Status == protocol.BackgroundTaskRunning || orphan.Status == protocol.BackgroundTaskWaiting) {
		return rawTaskID
	}
	return ""
}

func (t *claudeActiveTurn) emitOrphanTaskClosed(orphanTaskID, callID string) {
	if orphanTaskID == "" {
		return
	}
	t.cb.emit(protocol.StreamEvent{
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + orphanTaskID,
		TaskID:      orphanTaskID,
		CallID:      callID,
		Status:      string(protocol.BackgroundTaskCompleted),
		CompletedAt: nowRFC3339(),
	})
}

func compatibleTaskKinds(a, b protocol.BackgroundTaskKind) bool {
	if a == b || a == "" || b == "" {
		return true
	}
	// Claude Code's background_tasks_changed frame reports Monitor tasks as local_bash/shell.
	return (a == protocol.BackgroundTaskShell && b == protocol.BackgroundTaskMonitor) ||
		(a == protocol.BackgroundTaskMonitor && b == protocol.BackgroundTaskShell)
}

// matchUnboundToolTaskLocked finds a running tool_use-backed task that has not yet been bound
// to a native Claude task_id and matches the incoming native frame by command or non-generic title.
func (t *claudeActiveTurn) matchUnboundToolTaskLocked(kind protocol.BackgroundTaskKind, title, command string) string {
	normCmd := strings.TrimSpace(command)
	normTitle := strings.TrimSpace(title)
	hasTitle := normTitle != "" && !isGenericTaskTitle(normTitle)

	bestID := ""
	bestStarted := ""
	bestScore := 0

	for id, task := range t.activeTasks {
		if task == nil || task.CallID == "" {
			continue
		}
		if task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting {
			continue
		}
		if t.canonToNativeTask[id] != "" {
			continue
		}
		score := 0
		if normCmd != "" && strings.TrimSpace(task.Command) == normCmd {
			score = 2
		} else if hasTitle && compatibleTaskKinds(task.Kind, kind) && strings.EqualFold(strings.TrimSpace(task.Title), normTitle) {
			score = 1
		}
		if score == 0 {
			continue
		}
		if score > bestScore ||
			(score == bestScore && (bestID == "" || task.StartedAt < bestStarted || (task.StartedAt == bestStarted && id < bestID))) {
			bestScore = score
			bestID = id
			bestStarted = task.StartedAt
		}
	}
	return bestID
}

func (t *claudeActiveTurn) upsertSystemTaskStart(
	rawTaskID, callID string,
	kind protocol.BackgroundTaskKind,
	title, role, model, command, liveAct string,
) string {
	now := nowRFC3339()

	t.stateMu.Lock()
	// Check if an existing task already matches callID or rawTaskID.
	var canonID string
	for _, cand := range []string{callID, rawTaskID} {
		if cand == "" {
			continue
		}
		if mapped, ok := t.taskAliasToCanon[cand]; ok {
			canonID = mapped
			break
		}
		if _, ok := t.activeTasks[cand]; ok {
			canonID = cand
			break
		}
	}
	// If the native frame arrived without tool_use_id (e.g. background_tasks_changed before task_started),
	// bind to the matching unbound tool_use task instead of spawning a duplicate orphan block.
	if canonID == "" && callID == "" && rawTaskID != "" {
		canonID = t.matchUnboundToolTaskLocked(kind, title, command)
	}

	if canonID != "" {
		var orphanToClose string
		if rawTaskID != "" {
			orphanToClose = t.bindNativeTaskAliasLocked(rawTaskID, canonID)
		}
		if callID != "" {
			t.taskAliasToCanon[callID] = canonID
		}
		existing := t.activeTasks[canonID]
		if existing != nil {
			if title != "" && (existing.Title == "" || isGenericTaskTitle(existing.Title)) {
				existing.Title = title
			}
			if role != "" && existing.Role == "" {
				existing.Role = role
			}
			if model != "" && existing.Model == "" {
				existing.Model = model
			}
			if command != "" && existing.Command == "" {
				existing.Command = command
			}
			if liveAct != "" {
				existing.LiveActivity = liveAct
			}
			snapshot := cloneBackgroundTask(existing)
			t.stateMu.Unlock()

			if orphanToClose != "" {
				t.emitOrphanTaskClosed(orphanToClose, existing.CallID)
			}

			t.cb.emit(protocol.StreamEvent{
				Type:         "task_updated",
				TurnID:       t.req.TurnID,
				BlockID:      "task-" + canonID,
				TaskID:       canonID,
				CallID:       existing.CallID,
				Task:         snapshot,
				LiveActivity: snapshot.LiveActivity,
			})
			return canonID
		}
	}

	canonID = firstNonEmpty(callID, rawTaskID, uuid.NewString())
	if title == "" {
		switch kind {
		case protocol.BackgroundTaskShell:
			title = firstNonEmpty(truncateString(command, 72), "Background Shell")
		case protocol.BackgroundTaskMonitor:
			title = firstNonEmpty(truncateString(command, 72), "Monitor")
		default:
			title = firstNonEmpty(role, "Subagent")
		}
	}
	if liveAct == "" {
		switch kind {
		case protocol.BackgroundTaskShell:
			liveAct = "Running in background…"
		case protocol.BackgroundTaskMonitor:
			liveAct = "Monitoring…"
		default:
			liveAct = "Thinking"
		}
	}

	task := &protocol.BackgroundTask{
		ID:           canonID,
		TaskID:       canonID,
		ThreadID:     t.req.ThreadID,
		TurnID:       t.req.TurnID,
		CallID:       callID,
		Kind:         kind,
		Title:        title,
		Role:         role,
		Model:        model,
		Harness:      protocol.HarnessClaudeCode,
		Status:       protocol.BackgroundTaskRunning,
		LiveActivity: liveAct,
		Command:      command,
		StartedAt:    now,
	}
	t.activeTasks[canonID] = task
	t.taskAliasToCanon[canonID] = canonID
	if rawTaskID != "" {
		t.taskAliasToCanon[rawTaskID] = canonID
		t.canonToNativeTask[canonID] = rawTaskID
	}
	if callID != "" {
		t.taskAliasToCanon[callID] = canonID
	}
	snapshot := cloneBackgroundTask(task)
	t.stateMu.Unlock()

	t.cb.emit(protocol.StreamEvent{
		Type:         "task_started",
		TurnID:       t.req.TurnID,
		BlockID:      "task-" + canonID,
		TaskID:       canonID,
		CallID:       callID,
		Kind:         snapshot.Kind,
		Title:        snapshot.Title,
		Role:         snapshot.Role,
		Model:        snapshot.Model,
		Command:      snapshot.Command,
		Task:         snapshot,
		LiveActivity: liveAct,
		StartedAt:    now,
	})
	return canonID
}

// handleUserTaskNotifications parses Claude Code's plain-text `<task-notification>` user frames
// and completes any matching still-running task (idempotent if system/task_notification already fired).
func (t *claudeActiveTurn) handleUserTaskNotifications(text string) {
	if !strings.Contains(text, "<task-notification>") {
		return
	}
	rest := text
	for {
		start := strings.Index(rest, "<task-notification>")
		if start < 0 {
			return
		}
		rest = rest[start+len("<task-notification>"):]
		end := strings.Index(rest, "</task-notification>")
		block := rest
		if end >= 0 {
			block = rest[:end]
			rest = rest[end+len("</task-notification>"):]
		} else {
			rest = ""
		}

		rawTaskID := extractXMLTag(block, "task-id")
		callID := extractXMLTag(block, "tool-use-id")
		if rawTaskID == "" && callID == "" {
			continue
		}
		rawStatus := extractXMLTag(block, "status")
		summary := extractXMLTag(block, "summary")
		result := extractXMLTag(block, "result")

		var canonID string
		for _, cand := range []string{callID, rawTaskID} {
			if cand == "" {
				continue
			}
			if id, ok := t.lookupActiveTask(cand); ok {
				canonID = id
				break
			}
		}
		if canonID == "" {
			continue
		}

		finalStatus := mapBackgroundTaskStatus(rawStatus, false)
		if finalStatus == "" || finalStatus == protocol.BackgroundTaskRunning || finalStatus == protocol.BackgroundTaskWaiting {
			finalStatus = protocol.BackgroundTaskCompleted
		}
		completedAt := nowRFC3339()

		t.stateMu.Lock()
		task := t.activeTasks[canonID]
		if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
			t.stateMu.Unlock()
			continue
		}
		if rawTaskID != "" {
			t.taskAliasToCanon[rawTaskID] = canonID
			t.canonToNativeTask[canonID] = rawTaskID
		}
		task.Status = finalStatus
		task.LiveActivity = ""
		task.CompletedAt = completedAt
		if summary != "" {
			task.Summary = summary
		}
		resolvedCallID := firstNonEmpty(callID, task.CallID)
		t.stateMu.Unlock()

		errText := ""
		if finalStatus == protocol.BackgroundTaskError {
			errText = firstNonEmpty(summary, result, "Task failed")
		}
		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + canonID,
			TaskID:      canonID,
			CallID:      resolvedCallID,
			Status:      string(finalStatus),
			Summary:     firstNonEmpty(summary, summarizeTaskOutput(result)),
			Output:      result,
			Error:       errText,
			CompletedAt: completedAt,
		})
	}
}

func extractXMLTag(block, tag string) string {
	openTag := "<" + tag + ">"
	closeTag := "</" + tag + ">"
	s := strings.Index(block, openTag)
	if s < 0 {
		return ""
	}
	after := block[s+len(openTag):]
	e := strings.Index(after, closeTag)
	if e < 0 {
		return ""
	}
	return strings.TrimSpace(after[:e])
}

func (t *claudeActiveTurn) resolveOrCreateSystemTask(
	rawTaskID, callID string,
	kind protocol.BackgroundTaskKind,
	title, role, model, command, liveAct string,
) string {
	for _, cand := range []string{rawTaskID, callID} {
		if cand == "" {
			continue
		}
		if canon, ok := t.lookupActiveTask(cand); ok {
			return canon
		}
	}
	return t.upsertSystemTaskStart(rawTaskID, callID, kind, title, role, model, command, liveAct)
}

func firstNonEmptyPreserveWhitespace(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func extractProgressActivity(direct, lastTool string, rawProgress json.RawMessage) string {
	if direct != "" {
		return direct
	}
	if len(rawProgress) > 0 {
		var s string
		if json.Unmarshal(rawProgress, &s) == nil && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
		var obj struct {
			Message      string `json:"message"`
			Summary      string `json:"summary"`
			Activity     string `json:"activity"`
			LastToolName string `json:"last_tool_name"`
			LastTool     string `json:"lastToolName"`
		}
		if json.Unmarshal(rawProgress, &obj) == nil {
			if act := firstNonEmpty(obj.Activity, obj.Summary, obj.Message); act != "" {
				return act
			}
			if lt := firstNonEmpty(obj.LastToolName, obj.LastTool); lt != "" {
				return "Using " + lt
			}
		}
	}
	if lastTool != "" {
		return "Using " + lastTool
	}
	return ""
}
