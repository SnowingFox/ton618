// Main-agent stream handling: Anthropic stream_event deltas, assistant snapshots, and user
// frames (tool_result / task-notification) for the top-level Claude Code session.
package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *claudeActiveTurn) handleStreamEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var ev struct {
		Type    string `json:"type"`
		Index   int    `json:"index"`
		Message *struct {
			Usage *struct {
				InputTokens              int64 `json:"input_tokens"`
				OutputTokens             int64 `json:"output_tokens"`
				CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
				CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			} `json:"usage"`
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
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			OutputTokensDetails      *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}

	switch ev.Type {
	case "message_start":
		t.stateMu.Lock()
		t.activeBlocks = make(map[int]*claudeBlockState)
		t.streamedText = false
		t.streamedThinking = false
		t.msgOutputTokens = 0
		t.msgInputTokens = 0
		t.msgCacheReadTokens = 0
		t.msgCacheWriteTokens = 0
		if ev.Message != nil && ev.Message.Usage != nil {
			u := ev.Message.Usage
			if u.InputTokens > 0 {
				t.msgInputTokens = u.InputTokens
				t.liveInputTokens += u.InputTokens
			}
			if u.CacheReadInputTokens > 0 {
				t.msgCacheReadTokens = u.CacheReadInputTokens
				t.liveCacheReadTokens += u.CacheReadInputTokens
			}
			if u.CacheCreationInputTokens > 0 {
				t.msgCacheWriteTokens = u.CacheCreationInputTokens
				t.liveCacheWriteTokens += u.CacheCreationInputTokens
			}
			if u.OutputTokens > 0 {
				t.msgOutputTokens = u.OutputTokens
				t.liveOutputTokens += u.OutputTokens
			}
			t.noteMainRequestUsageLocked(u.InputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens)
		}
		t.stateMu.Unlock()

	case "content_block_start":
		t.stateMu.Lock()
		t.blockSeq++
		seq := t.blockSeq
		switch ev.ContentBlock.Type {
		case "thinking":
			blkID := fmt.Sprintf("thinking-%s-%d", t.req.TurnID, seq)
			blk := &claudeBlockState{
				kind:      "thinking",
				blockID:   blkID,
				startedAt: time.Now(),
			}
			initThinking := ev.ContentBlock.Thinking
			if initThinking != "" {
				blk.buf.WriteString(initThinking)
				blk.title = ExtractThinkingTitle(initThinking)
				t.streamedThinking = true
			}
			t.activeBlocks[ev.Index] = blk
			title := blk.title
			t.stateMu.Unlock()
			if initThinking != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   initThinking,
					Title:   title,
				})
			}

		case "text":
			blkID := fmt.Sprintf("text-%s-%d", t.req.TurnID, seq)
			blk := &claudeBlockState{
				kind:    "text",
				blockID: blkID,
			}
			initText := ev.ContentBlock.Text
			if initText != "" {
				blk.buf.WriteString(initText)
				t.finalText.WriteString(initText)
				t.streamedText = true
			}
			t.activeBlocks[ev.Index] = blk
			t.stateMu.Unlock()
			if initText != "" {
				t.cb.emit(protocol.StreamEvent{
					Type:    "text_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   initText,
				})
			}

		case "tool_use":
			callID := ev.ContentBlock.ID
			if callID == "" {
				callID = fmt.Sprintf("call-%s-%d", t.req.TurnID, seq)
			}
			toolName := ev.ContentBlock.Name
			input := ev.ContentBlock.Input
			if input == nil {
				input = map[string]any{}
			}
			t.activeBlocks[ev.Index] = &claudeBlockState{
				kind:     "tool_use",
				blockID:  "tool-" + callID,
				callID:   callID,
				toolName: toolName,
			}
			alreadyStarted := t.startedToolCalls[callID]
			t.startedToolCalls[callID] = true
			t.toolMeta[callID] = &claudeToolMeta{toolName: toolName, input: input}
			taskInfo := extractTaskToolInfo(toolName, input)
			isTaskTool := taskInfo.IsTask || isAlwaysTaskTool(toolName)
			if !isTaskTool {
				t.emittedToolCalls[callID] = true
			}
			t.stateMu.Unlock()

			if isTaskTool {
				t.ensureTaskFromTool(callID, toolName, input)
			} else if !alreadyStarted {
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
		default:
			t.stateMu.Unlock()
		}

	case "content_block_delta":
		t.stateMu.Lock()
		blk := t.activeBlocks[ev.Index]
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
			t.streamedThinking = true
			blkID, title := blk.blockID, blk.title
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:    "thinking_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Delta.Thinking,
				Title:   title,
			})

		case "text_delta":
			if ev.Delta.Text == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.Text)
			t.finalText.WriteString(ev.Delta.Text)
			t.streamedText = true
			blkID := blk.blockID
			t.stateMu.Unlock()

			t.cb.emit(protocol.StreamEvent{
				Type:    "text_delta",
				TurnID:  t.req.TurnID,
				BlockID: blkID,
				Delta:   ev.Delta.Text,
			})

		case "input_json_delta":
			if ev.Delta.PartialJSON == "" {
				t.stateMu.Unlock()
				return
			}
			blk.buf.WriteString(ev.Delta.PartialJSON)
			blkID, callID := blk.blockID, blk.callID
			emitToolDelta := t.emittedToolCalls[callID]
			t.stateMu.Unlock()

			if emitToolDelta {
				t.cb.emit(protocol.StreamEvent{
					Type:       "tool_call_delta",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					CallID:     callID,
					InputDelta: ev.Delta.PartialJSON,
				})
			}
		default:
			t.stateMu.Unlock()
		}

	case "content_block_stop":
		t.stateMu.Lock()
		blk := t.activeBlocks[ev.Index]
		delete(t.activeBlocks, ev.Index)
		if blk == nil {
			t.stateMu.Unlock()
			return
		}

		switch blk.kind {
		case "thinking":
			dur := time.Since(blk.startedAt).Milliseconds()
			title := blk.title
			if title == "" {
				title = ExtractThinkingTitle(blk.buf.String())
			}
			blkID := blk.blockID
			hasContent := blk.buf.Len() > 0
			t.stateMu.Unlock()

			if hasContent {
				t.cb.emit(protocol.StreamEvent{
					Type:       "thinking_done",
					TurnID:     t.req.TurnID,
					BlockID:    blkID,
					DurationMS: &dur,
					Title:      title,
				})
			}

		case "tool_use":
			rawJSON := strings.TrimSpace(blk.buf.String())
			callID, blkID, toolName := blk.callID, blk.blockID, blk.toolName
			var parsed map[string]any
			if rawJSON != "" && json.Unmarshal([]byte(rawJSON), &parsed) == nil && len(parsed) > 0 {
				if meta, ok := t.toolMeta[callID]; ok {
					meta.input = parsed
				}
			}
			emitToolDelta := t.emittedToolCalls[callID]
			t.stateMu.Unlock()

			if len(parsed) > 0 {
				if info := extractTaskToolInfo(toolName, parsed); info.IsTask {
					t.ensureTaskFromTool(callID, toolName, parsed)
				}
				t.noteSendMessage(callID, toolName, parsed)
				if emitToolDelta {
					t.cb.emit(protocol.StreamEvent{
						Type:    "tool_call_delta",
						TurnID:  t.req.TurnID,
						BlockID: blkID,
						CallID:  callID,
						Input:   parsed,
					})
				}
			}
		default:
			t.stateMu.Unlock()
		}

	case "message_delta":
		var liveUsage *protocol.TurnUsage
		t.stateMu.Lock()
		if ev.Delta.StopReason != "" {
			t.stopReason = ev.Delta.StopReason
		}
		if ev.Usage != nil {
			if ev.Usage.OutputTokensDetails != nil && ev.Usage.OutputTokensDetails.ThinkingTokens > 0 {
				t.thinkingTokens += ev.Usage.OutputTokensDetails.ThinkingTokens
			}
			// Gateways may report the prompt tokens only on message_delta (message_start
			// carries zeros); count each request's input/cache once per message.
			if ev.Usage.InputTokens > t.msgInputTokens {
				t.liveInputTokens += ev.Usage.InputTokens - t.msgInputTokens
				t.msgInputTokens = ev.Usage.InputTokens
			}
			if ev.Usage.CacheReadInputTokens > t.msgCacheReadTokens {
				t.liveCacheReadTokens += ev.Usage.CacheReadInputTokens - t.msgCacheReadTokens
				t.msgCacheReadTokens = ev.Usage.CacheReadInputTokens
			}
			if ev.Usage.CacheCreationInputTokens > t.msgCacheWriteTokens {
				t.liveCacheWriteTokens += ev.Usage.CacheCreationInputTokens - t.msgCacheWriteTokens
				t.msgCacheWriteTokens = ev.Usage.CacheCreationInputTokens
			}
			if ev.Usage.OutputTokens > t.msgOutputTokens {
				t.liveOutputTokens += ev.Usage.OutputTokens - t.msgOutputTokens
				t.msgOutputTokens = ev.Usage.OutputTokens
			}
			// The same gateways leave message_start at zero, so this request's prompt size for
			// the context window is known only now (TON-159). Take the delta's own reading as a
			// whole: it can split the prompt differently from message_start (18010 input there,
			// 90 input + 768 cache read + 17152 cache write here), so mixing fields double counts.
			// A delta without prompt tokens keeps message_start's reading.
			t.noteMainRequestUsageLocked(ev.Usage.InputTokens, ev.Usage.CacheReadInputTokens, ev.Usage.CacheCreationInputTokens)
			if t.liveOutputTokens > 0 || t.liveInputTokens > 0 || t.liveCacheReadTokens > 0 || t.liveCacheWriteTokens > 0 {
				total := t.liveInputTokens + t.liveOutputTokens + t.liveCacheReadTokens + t.liveCacheWriteTokens
				liveUsage = &protocol.TurnUsage{
					InputTokens:      t.liveInputTokens,
					OutputTokens:     t.liveOutputTokens,
					CacheReadTokens:  t.liveCacheReadTokens,
					CacheWriteTokens: t.liveCacheWriteTokens,
					ReasoningTokens:  t.thinkingTokens,
					TotalTokens:      total,
				}
				// Mid-turn context reading: the latest request's prompt (the result frame
				// later re-measures it against the CLI's own window).
				if t.sawReqUsage {
					if w := t.req.RouteMeta.ContextWindow; w > 0 {
						liveUsage.ContextUsedPercent, liveUsage.ContextUsedTokens = contextUsage(t.lastReqContext, w)
						liveUsage.ContextWindow = &w
					} else {
						used := t.lastReqContext
						liveUsage.ContextUsedTokens = &used
					}
				}
			}
		}
		t.stateMu.Unlock()
		if liveUsage != nil {
			t.cb.emit(protocol.StreamEvent{
				Type:               "turn_usage",
				TurnID:             t.req.TurnID,
				Usage:              liveUsage,
				InputTokens:        &liveUsage.InputTokens,
				OutputTokens:       &liveUsage.OutputTokens,
				CacheReadTokens:    &liveUsage.CacheReadTokens,
				CacheWriteTokens:   &liveUsage.CacheWriteTokens,
				ReasoningTokens:    &liveUsage.ReasoningTokens,
				TotalTokens:        &liveUsage.TotalTokens,
				ContextUsedPercent: liveUsage.ContextUsedPercent,
				ContextUsedTokens:  liveUsage.ContextUsedTokens,
				ContextWindow:      liveUsage.ContextWindow,
			})
		}

	case "message_stop":
		t.stateMu.Lock()
		var openThinking []*claudeBlockState
		for _, blk := range t.activeBlocks {
			if blk.kind == "thinking" && blk.buf.Len() > 0 {
				openThinking = append(openThinking, blk)
			}
		}
		t.activeBlocks = make(map[int]*claudeBlockState)
		t.streamedText = false
		t.streamedThinking = false
		t.stateMu.Unlock()

		for _, blk := range openThinking {
			dur := time.Since(blk.startedAt).Milliseconds()
			title := blk.title
			if title == "" {
				title = ExtractThinkingTitle(blk.buf.String())
			}
			t.cb.emit(protocol.StreamEvent{
				Type:       "thinking_done",
				TurnID:     t.req.TurnID,
				BlockID:    blk.blockID,
				DurationMS: &dur,
				Title:      title,
			})
		}
	}
}

func (t *claudeActiveTurn) handleAssistantMessage(raw json.RawMessage, envError string, isAPIError bool) {
	if len(raw) == 0 {
		return
	}
	var msg struct {
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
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
	alreadyStreamedText := t.streamedText
	alreadyStreamedThinking := t.streamedThinking
	// Preserve activeBlocks when Claude emits `assistant` before `content_block_stop`;
	// reset streaming flags once all blocks in the current message have closed.
	if len(t.activeBlocks) == 0 {
		t.streamedText = false
		t.streamedThinking = false
	}
	if msg.StopReason != "" {
		t.stopReason = msg.StopReason
	}
	t.stateMu.Unlock()

	// Claude Code CLI emits a synthetic non-streamed `assistant` text frame immediately before
	// `result` (`is_error: true`) on API/auth/gateway failures (e.g. "Failed to authenticate.
	// API Error: 401 ..."). Suppress emitting it as an assistant text block so errors are not
	// displayed twice and managed-gateway internals never leak into the transcript.
	hasNonTextBlock := false
	var textParts []string
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			if trimmed := strings.TrimSpace(block.Text); trimmed != "" {
				textParts = append(textParts, trimmed)
			}
		case "thinking", "tool_use":
			hasNonTextBlock = true
		}
	}
	if !hasNonTextBlock && len(textParts) > 0 {
		combinedText := strings.Join(textParts, "\n")
		trimmedErr := strings.TrimSpace(envError)
		isSyntheticErr := isAPIError ||
			trimmedErr != "" ||
			(!alreadyStreamedText && strings.EqualFold(strings.TrimSpace(msg.Model), "<synthetic>") && looksLikeClaudeAPIErrorText(combinedText)) ||
			(!alreadyStreamedText && looksLikeDirectClaudeAPIError(combinedText))
		if isSyntheticErr {
			t.stateMu.Lock()
			t.syntheticAPIErrorCode = trimmedErr
			t.syntheticAPIErrorText = combinedText
			t.stateMu.Unlock()
			return
		}
	}

	for _, block := range msg.Content {
		switch block.Type {
		case "thinking":
			if !alreadyStreamedThinking && block.Thinking != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
				t.stateMu.Unlock()

				title := ExtractThinkingTitle(block.Thinking)
				t.cb.emit(protocol.StreamEvent{
					Type:    "thinking_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   block.Thinking,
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
			if !alreadyStreamedText && block.Text != "" {
				t.stateMu.Lock()
				t.blockSeq++
				blkID := fmt.Sprintf("text-%s-%d", t.req.TurnID, t.blockSeq)
				t.finalText.WriteString(block.Text)
				t.stateMu.Unlock()

				t.cb.emit(protocol.StreamEvent{
					Type:    "text_delta",
					TurnID:  t.req.TurnID,
					BlockID: blkID,
					Delta:   block.Text,
				})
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
			taskInfo := extractTaskToolInfo(block.Name, input)
			isTaskTool := taskInfo.IsTask || isAlwaysTaskTool(block.Name)
			t.noteSendMessage(callID, block.Name, input)

			t.stateMu.Lock()
			started := t.startedToolCalls[callID]
			t.startedToolCalls[callID] = true
			t.toolMeta[callID] = &claudeToolMeta{toolName: block.Name, input: input}
			emittedTool := t.emittedToolCalls[callID]
			if !isTaskTool {
				t.emittedToolCalls[callID] = true
			}
			t.stateMu.Unlock()

			if isTaskTool {
				t.ensureTaskFromTool(callID, block.Name, input)
				if emittedTool && len(input) > 0 {
					t.cb.emit(protocol.StreamEvent{
						Type:    "tool_call_delta",
						TurnID:  t.req.TurnID,
						BlockID: "tool-" + callID,
						CallID:  callID,
						Input:   input,
					})
				}
				continue
			}

			if !started {
				t.cb.emit(protocol.StreamEvent{
					Type:      "tool_call_started",
					TurnID:    t.req.TurnID,
					BlockID:   "tool-" + callID,
					CallID:    callID,
					ToolName:  block.Name,
					Category:  NormalizeToolCategory(block.Name),
					Input:     input,
					StartedAt: nowRFC3339(),
				})
			} else if len(input) > 0 {
				t.cb.emit(protocol.StreamEvent{
					Type:    "tool_call_delta",
					TurnID:  t.req.TurnID,
					BlockID: "tool-" + callID,
					CallID:  callID,
					Input:   input,
				})
			}
		}
	}
}

func (t *claudeActiveTurn) handleUserMessage(raw json.RawMessage, toolUseResultRaw json.RawMessage) {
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
		if plainText != "" {
			t.handleUserTaskNotifications(plainText)
		}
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

	bgMeta := parseToolUseResultBG(toolUseResultRaw)

	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			t.handleUserTaskNotifications(b.Text)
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
		meta := t.toolMeta[b.ToolUseID]
		emittedTool := t.emittedToolCalls[b.ToolUseID]
		t.stateMu.Unlock()

		taskID, isTask := t.lookupActiveTask(b.ToolUseID)
		if isTask && meta != nil && isSendMessageTool(meta.toolName) {
			// SendMessage returns its receipt ("Resuming agent …") at once; a subagent it resumed
			// under this tool_use id keeps running until its own task notification.
			isTask = false
		}
		if isTask {
			t.handleTaskToolResult(taskID, b.ToolUseID, b.IsError, outputText, b.Content, bgMeta, toolUseResultRaw)
		} else if meta != nil && !b.IsError {
			if isSendMessageTool(meta.toolName) {
				t.noteSendMessageResult(b.ToolUseID, outputText, toolUseResultRaw)
			}
			t.handleAuxiliaryTaskToolResult(meta.toolName, meta.input, outputText)
		}

		if emittedTool || !isTask {
			var diffRaw json.RawMessage
			if meta != nil && !b.IsError {
				diffRaw = BuildEditToolDiff(meta.toolName, meta.input)
			}

			t.cb.emit(protocol.StreamEvent{
				Type:        "tool_call_completed",
				TurnID:      t.req.TurnID,
				BlockID:     "tool-" + b.ToolUseID,
				CallID:      b.ToolUseID,
				Status:      status,
				Output:      outputText,
				Error:       errText,
				CompletedAt: nowRFC3339(),
				Diff:        diffRaw,
			})
		}
	}
}

func extractToolResultContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var sb strings.Builder
		for i, p := range parts {
			if p.Text == "" {
				continue
			}
			if i > 0 && sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(p.Text)
		}
		return sb.String()
	}
	return strings.TrimSpace(string(raw))
}

// isSendMessageTool reports whether toolName is Claude Code's agent-to-agent SendMessage tool.
func isSendMessageTool(toolName string) bool {
	return strings.EqualFold(strings.TrimSpace(toolName), "SendMessage")
}
