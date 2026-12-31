package harness

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *codexAppServerTurn) handleItemStarted(params json.RawMessage) {
	if t.noteSubagents("", params) {
		return
	}
	var p struct {
		Item struct {
			ID              string         `json:"id"`
			Type            string         `json:"type"`
			Command         any            `json:"command"`
			Cwd             string         `json:"cwd"`
			Server          string         `json:"server"`
			Tool            string         `json:"tool"`
			Arguments       map[string]any `json:"arguments"`
			Input           map[string]any `json:"input"`
			Query           string         `json:"query"`
			Changes         any            `json:"changes"`
			Title           string         `json:"title"`
			Name            string         `json:"name"`
			Description     string         `json:"description"`
			Prompt          string         `json:"prompt"`
			Role            string         `json:"role"`
			AgentType       string         `json:"agentType"`
			SubagentType    string         `json:"subagentType"`
			Model           string         `json:"model"`
			Background      bool           `json:"background"`
			RunInBackground bool           `json:"runInBackground"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil || p.Item.ID == "" {
		return
	}
	switch p.Item.Type {
	case "reasoning":
		t.mu.Lock()
		if t.activeThinkingID == "" {
			t.blockSeq++
			t.activeThinkingID = fmt.Sprintf("thinking-%s-%d", t.req.TurnID, t.blockSeq)
			t.thinkingStart = time.Now()
		}
		t.mu.Unlock()
		return
	case "userMessage":
		t.cb.promptTaken()
		return
	case "agentMessage":
		return
	}

	t.closeThinkingIfOpen()

	toolName, input := mapCodexToolItem(p.Item.Type, p.Item.Command, p.Item.Cwd, p.Item.Server, p.Item.Tool, p.Item.Arguments, p.Item.Input, p.Item.Query, p.Item.Changes)
	if p.Item.Description != "" && input["description"] == nil {
		input["description"] = p.Item.Description
	}
	if p.Item.Title != "" && input["title"] == nil {
		input["title"] = p.Item.Title
	}
	if p.Item.Name != "" && input["name"] == nil {
		input["name"] = p.Item.Name
	}
	if p.Item.Prompt != "" && input["prompt"] == nil {
		input["prompt"] = p.Item.Prompt
	}
	if p.Item.Role != "" && input["role"] == nil {
		input["role"] = p.Item.Role
	}
	if p.Item.AgentType != "" && input["agent_type"] == nil {
		input["agent_type"] = p.Item.AgentType
	}
	if p.Item.SubagentType != "" && input["subagent_type"] == nil {
		input["subagent_type"] = p.Item.SubagentType
	}
	if p.Item.Model != "" && input["model"] == nil {
		input["model"] = p.Item.Model
	}
	if p.Item.Background || p.Item.RunInBackground {
		input["run_in_background"] = true
	}

	t.mu.Lock()
	t.toolNames[p.Item.ID] = toolName
	t.toolInputs[p.Item.ID] = input
	t.mu.Unlock()

	if info := extractTaskToolInfo(toolName, input); info.IsTask {
		now := nowRFC3339()
		task := &protocol.BackgroundTask{
			ID:           p.Item.ID,
			TaskID:       p.Item.ID,
			ThreadID:     t.req.ThreadID,
			TurnID:       t.req.TurnID,
			CallID:       p.Item.ID,
			Kind:         info.Kind,
			Title:        info.Title,
			Role:         info.Role,
			Model:        info.Model,
			Harness:      protocol.HarnessCodex,
			Status:       protocol.BackgroundTaskRunning,
			LiveActivity: info.LiveActivity,
			Command:      info.Command,
			StartedAt:    now,
		}
		t.mu.Lock()
		t.activeTasks[p.Item.ID] = task
		snapshot := cloneBackgroundTask(task)
		t.mu.Unlock()

		t.cb.emit(protocol.StreamEvent{
			Type:         "task_started",
			TurnID:       t.req.TurnID,
			BlockID:      "task-" + p.Item.ID,
			TaskID:       p.Item.ID,
			CallID:       p.Item.ID,
			Kind:         snapshot.Kind,
			Title:        snapshot.Title,
			Role:         snapshot.Role,
			Model:        snapshot.Model,
			Command:      snapshot.Command,
			Task:         snapshot,
			LiveActivity: info.LiveActivity,
			StartedAt:    now,
		})
		return
	}

	t.cb.emit(protocol.StreamEvent{
		Type:      "tool_call_started",
		TurnID:    t.req.TurnID,
		BlockID:   "tool-" + p.Item.ID,
		CallID:    p.Item.ID,
		ToolName:  toolName,
		Category:  NormalizeToolCategory(toolName),
		Input:     input,
		StartedAt: nowRFC3339(),
	})
}

func (t *codexAppServerTurn) handleItemCompleted(params json.RawMessage) {
	if t.noteSubagents("", params) {
		return
	}
	var p struct {
		Item struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Status           string `json:"status"`
			AggregatedOutput string `json:"aggregatedOutput"`
			Output           any    `json:"output"`
			Result           any    `json:"result"`
			Error            any    `json:"error"`
			ExitCode         *int   `json:"exitCode"`
			Changes          []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
				Diff string `json:"diff"`
			} `json:"changes"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}

	switch p.Item.Type {
	case "reasoning":
		t.closeThinkingIfOpen()
		return
	case "agentMessage":
		t.closeThinkingIfOpen()
		t.mu.Lock()
		alreadyStreamed := t.streamedAgents[p.Item.ID]
		if !alreadyStreamed && p.Item.Text != "" {
			t.finalText.WriteString(p.Item.Text)
		}
		t.mu.Unlock()
		if !alreadyStreamed && p.Item.Text != "" {
			t.cb.emit(protocol.StreamEvent{
				Type:   "text_delta",
				TurnID: t.req.TurnID,
				Delta:  p.Item.Text,
			})
		}
		return
	case "plan":
		t.closeThinkingIfOpen()
		md := strings.TrimSpace(p.Item.Text)
		if md != "" {
			planID := uuid.NewString()
			t.cb.emit(protocol.StreamEvent{
				Type:     "plan_proposed",
				TurnID:   t.req.TurnID,
				BlockID:  "plan-" + planID,
				PlanID:   planID,
				Title:    ExtractPlanTitle(md),
				Overview: ExtractPlanOverview(md),
				Markdown: md,
				Status:   planStatusFor(t.req),
			})
		}
		return
	case "userMessage":
		return
	}

	if p.Item.ID == "" {
		return
	}

	status, errMsg := codexItemStatus(p.Item.Status, p.Item.ExitCode, p.Item.Error)

	var output any = p.Item.AggregatedOutput
	if output == "" && p.Item.Output != nil {
		output = p.Item.Output
	}
	if output == "" && p.Item.Result != nil {
		output = p.Item.Result
	}

	t.mu.Lock()
	_, isTask := t.activeTasks[p.Item.ID]
	if isTask {
		delete(t.activeTasks, p.Item.ID)
	}
	t.mu.Unlock()

	if isTask {
		taskStatus := protocol.BackgroundTaskCompleted
		switch status {
		case string(protocol.ToolCallError):
			taskStatus = protocol.BackgroundTaskError
		case string(protocol.ToolCallDenied), string(protocol.ToolCallCancelled):
			taskStatus = protocol.BackgroundTaskStopped
		}
		outStr := stringifyTaskOutput(output)
		t.cb.emit(protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      t.req.TurnID,
			BlockID:     "task-" + p.Item.ID,
			TaskID:      p.Item.ID,
			CallID:      p.Item.ID,
			Status:      string(taskStatus),
			Summary:     summarizeTaskOutput(outStr),
			Output:      outStr,
			Error:       errMsg,
			CompletedAt: nowRFC3339(),
		})
		return
	}

	var diffRaw json.RawMessage
	if len(p.Item.Changes) > 0 {
		summaries := make([]protocol.DiffFileSummary, 0, len(p.Item.Changes))
		for _, ch := range p.Item.Changes {
			st := protocol.DiffFileModified
			switch strings.ToLower(ch.Kind) {
			case "add", "added", "create":
				st = protocol.DiffFileAdded
			case "delete", "deleted", "remove":
				st = protocol.DiffFileDeleted
			}
			adds, dels := countPatchLines(ch.Diff)
			summaries = append(summaries, protocol.DiffFileSummary{
				Path:      ch.Path,
				Status:    st,
				Additions: adds,
				Deletions: dels,
				Patch:     ch.Diff,
			})
		}
		if len(summaries) == 1 {
			diffRaw, _ = json.Marshal(summaries[0])
		} else {
			diffRaw, _ = json.Marshal(summaries)
		}
	}

	t.cb.emit(protocol.StreamEvent{
		Type:        "tool_call_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "tool-" + p.Item.ID,
		CallID:      p.Item.ID,
		Status:      status,
		Output:      output,
		Error:       errMsg,
		CompletedAt: nowRFC3339(),
		Diff:        diffRaw,
	})
}

// codexItemStatus maps how a tool item ended to a tool call status and an error text.
func codexItemStatus(itemStatus string, exitCode *int, itemErr any) (status, errMsg string) {
	status = string(protocol.ToolCallCompleted)
	switch strings.ToLower(itemStatus) {
	case "failed", "error":
		status = string(protocol.ToolCallError)
	case "declined", "denied":
		status = string(protocol.ToolCallDenied)
	case "cancelled", "interrupted":
		status = string(protocol.ToolCallCancelled)
	}
	if exitCode != nil && *exitCode != 0 && status == string(protocol.ToolCallCompleted) {
		status = string(protocol.ToolCallError)
	}
	if itemErr != nil {
		errMsg = fmt.Sprint(itemErr)
		if status == string(protocol.ToolCallCompleted) {
			status = string(protocol.ToolCallError)
		}
	}
	return status, errMsg
}

func countPatchLines(patch string) (adds, dels int) {
	for _, line := range strings.Split(strings.ReplaceAll(patch, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			adds++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			dels++
		}
	}
	return adds, dels
}

func mapCodexToolItem(itemType string, command any, cwd, server, tool string, args, input map[string]any, query string, changes any) (string, map[string]any) {
	outInput := make(map[string]any)
	for k, v := range input {
		outInput[k] = v
	}
	for k, v := range args {
		outInput[k] = v
	}

	switch itemType {
	case "commandExecution", "command_execution":
		if command != nil {
			outInput["command"] = command
		}
		if cwd != "" {
			outInput["cwd"] = cwd
		}
		return "Bash", outInput
	case "fileChange", "file_change":
		if changes != nil {
			outInput["changes"] = changes
		}
		return "Edit", outInput
	case "mcpToolCall", "mcp_tool_call":
		name := tool
		if server != "" && tool != "" {
			name = "mcp__" + server + "__" + tool
		} else if name == "" {
			name = "mcp__tool"
		}
		return name, outInput
	case "webSearch", "web_search":
		if query != "" {
			outInput["query"] = query
		}
		return "WebSearch", outInput
	case "collabToolCall", "collab_tool_call", "agentToolCall", "agent_tool_call":
		if tool != "" && outInput["role"] == nil && outInput["agent_type"] == nil {
			outInput["role"] = tool
		}
		return "Agent", outInput
	default:
		if tool != "" {
			return tool, outInput
		}
		return itemType, outInput
	}
}
