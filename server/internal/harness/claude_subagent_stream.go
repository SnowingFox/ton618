// Subagent transcript routing: stream/assistant/user frames carrying parent_tool_use_id are
// folded into the owning task block as steps instead of the main transcript.
package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *claudeActiveTurn) handleSubagentStreamEvent(taskID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var ev struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		Message      struct {
			Model string `json:"model"`
		} `json:"message"`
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
		modelChanged := false
		t.stateMu.Lock()
		t.subBlocks[taskID] = make(map[int]*claudeBlockState)
		t.subStreamedText[taskID] = false
		t.subStreamedThink[taskID] = false
		if m := strings.TrimSpace(ev.Message.Model); m != "" {
			if task := t.activeTasks[taskID]; task != nil && task.Model != m {
				task.Model = m
				modelChanged = true
			}
		}
		t.stateMu.Unlock()
		if modelChanged {
			t.emitTaskSnapshot(taskID)
		}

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
			t.subToolOwner[callID] = taskID
			t.subToolMeta[callID] = &claudeToolMeta{toolName: toolName, input: input}
			t.stateMu.Unlock()

			childTitle := t.launchNestedSubagent(taskID, callID, toolName, input)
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
				Title:     childTitle,
				StartedAt: now,
				CreatedAt: now,
			}
			t.emitSubagentUpdate(taskID, claudeevents.ToolActivity(toolName, input), step)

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
				childTitle := t.launchNestedSubagent(taskID, callID, toolName, parsed)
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
					Title:    childTitle,
				}
				t.emitSubagentUpdate(taskID, claudeevents.ToolActivity(toolName, parsed), step)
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
		Model   string `json:"model"`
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

	modelChanged := false
	t.stateMu.Lock()
	alreadyText := t.subStreamedText[taskID]
	alreadyThink := t.subStreamedThink[taskID]
	if len(t.subBlocks[taskID]) == 0 {
		t.subStreamedText[taskID] = false
		t.subStreamedThink[taskID] = false
	}
	if m := strings.TrimSpace(msg.Model); m != "" {
		if task := t.activeTasks[taskID]; task != nil && task.Model != m {
			task.Model = m
			modelChanged = true
		}
	}
	t.stateMu.Unlock()
	if modelChanged {
		t.emitTaskSnapshot(taskID)
	}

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
			t.subToolOwner[callID] = taskID
			t.subToolMeta[callID] = &claudeToolMeta{toolName: block.Name, input: input}
			t.stateMu.Unlock()

			childTitle := t.launchNestedSubagent(taskID, callID, block.Name, input)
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
				Title:     childTitle,
				StartedAt: now,
				CreatedAt: now,
			}
			t.emitSubagentUpdate(taskID, claudeevents.ToolActivity(block.Name, input), step)
		}
	}
}

func (t *claudeActiveTurn) handleSubagentUserMessage(taskID string, raw, toolUseResult json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || len(msg.Content) == 0 {
		return
	}
	var plainText string
	if json.Unmarshal(msg.Content, &plainText) == nil {
		t.applyTrackedTaskNotifications(plainText)
		return
	}
	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Content   json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
		return
	}

	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			t.applyTrackedTaskNotifications(b.Text)
			continue
		}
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

		stepTitle, stepOutput := "", outputText
		if childID, childTitle, ok := t.nestedChildTask(taskID, b.ToolUseID); ok {
			// The child task carries the full result; the parent's launch step stays compact.
			t.applyNestedToolResult(childID, b.ToolUseID, b.IsError, outputText, b.Content, toolUseResult)
			stepTitle, stepOutput = childTitle, summarizeTaskOutput(outputText)
			if b.IsError {
				errText = stepOutput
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
			Title:       stepTitle,
			Input:       input,
			Output:      stepOutput,
			Error:       errText,
			CompletedAt: nowRFC3339(),
			Diff:        diffRaw,
		}
		// The tool is done, so its line ("Bash: go test …") is no longer what the subagent is
		// doing. It is thinking about the result until its next output or tool replaces this.
		t.emitSubagentUpdate(taskID, subagentBetweenStepsActivity, step)
	}
}

// subagentBetweenStepsActivity is a subagent's activity line after a tool result and before
// its next output or tool call.
const subagentBetweenStepsActivity = "Thinking"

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
