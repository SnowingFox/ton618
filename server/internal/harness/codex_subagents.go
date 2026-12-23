// Sub-agents of Codex. Each one is a Codex thread of its own and reports on the connection of the turn
// that started it, with its own thread id (TON-435). It shows as one task of that turn. Only the main
// thread writes to the chat and ends the turn.
package harness

import (
	"encoding/json"
	"path"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type codexSubagent struct {
	title, model, prompt string
	parent               string // the Codex thread that started it, "" for the main one
	announced            bool   // its start was reported, so title, model and parent are known
	shown, running       bool
	answer               string // its last message
}

// subagentThread returns the Codex thread of an event that is not the main thread's, else "".
// Usage and rate limits are sorted out where they are counted.
func (t *codexAppServerTurn) subagentThread(method string, params json.RawMessage) string {
	if method == "thread/tokenUsage/updated" || strings.HasPrefix(method, "account/") {
		return ""
	}
	var p struct {
		ThreadID string `json:"threadId"`
	}
	if json.Unmarshal(params, &p) != nil || t.sessionID == "" || p.ThreadID == t.sessionID {
		return ""
	}
	return p.ThreadID
}

func (t *codexAppServerTurn) subagent(id string) *codexSubagent {
	s := t.subagents[id]
	if s == nil {
		s = &codexSubagent{}
		if t.subagents == nil {
			t.subagents = map[string]*codexSubagent{}
		}
		t.subagents[id] = s
	}
	return s
}

// subagentTaskID has the turn in it: a later turn that uses the sub-agent again gets a task of its own.
func (t *codexAppServerTurn) subagentTaskID(id string) string {
	if id == "" {
		return ""
	}
	return id + "-" + t.req.TurnID
}

// noteSubagents reads what an item of the thread from says about sub-agents. true means the item needs no
// row of its own, because the task shows it.
func (t *codexAppServerTurn) noteSubagents(from string, params json.RawMessage) bool {
	var p struct {
		Item struct {
			Type              string   `json:"type"`
			Tool              string   `json:"tool"`
			Status            string   `json:"status"`
			Prompt            string   `json:"prompt"`
			Model             string   `json:"model"`
			ReceiverThreadIDs []string `json:"receiverThreadIds"`
			AgentThreadID     string   `json:"agentThreadId"`
			AgentPath         string   `json:"agentPath"`
			Kind              string   `json:"kind"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	it := p.Item
	switch {
	case it.Type == "subAgentActivity":
		if it.AgentThreadID == "" || it.AgentThreadID == t.sessionID {
			return true
		}
		s := t.subagent(it.AgentThreadID)
		if it.AgentPath != "" {
			s.title = path.Base(it.AgentPath)
		}
		s.model = firstNonEmpty(it.Model, s.model)
		if it.Kind == "started" {
			t.announceSubagent(it.AgentThreadID, from)
		}
		return true
	case it.Type == "collabAgentToolCall" && it.Tool == "spawnAgent":
		for _, id := range it.ReceiverThreadIDs {
			s := t.subagent(id)
			s.prompt = firstNonEmpty(it.Prompt, s.prompt)
			s.model = firstNonEmpty(it.Model, s.model)
			t.announceSubagent(id, from)
		}
		// A start that failed has no thread, so it keeps its row.
		return it.Status == "inProgress" || len(it.ReceiverThreadIDs) > 0
	}
	return false
}

// announceSubagent shows a sub-agent that the thread from has started. One that has already worked, or
// even finished, gets its title, model and parent now.
func (t *codexAppServerTurn) announceSubagent(id, from string) {
	s := t.subagent(id)
	if s.announced {
		return
	}
	s.announced, s.parent = true, from
	if !s.shown {
		t.runSubagent(id)
		return
	}
	taskID := t.subagentTaskID(id)
	t.cb.emit(protocol.StreamEvent{
		Type:    "task_updated",
		TurnID:  t.req.TurnID,
		BlockID: "task-" + taskID,
		TaskID:  taskID,
		Title:   s.taskTitle(),
		Model:   s.model,
		Task:    &protocol.BackgroundTask{ID: taskID, Title: s.taskTitle(), Model: s.model, Prompt: s.prompt, ParentTaskID: t.subagentTaskID(from)},
	})
}

func (s *codexSubagent) taskTitle() string {
	return firstNonEmpty(s.title, truncateString(collapseSingleLine(s.prompt), 80), "Subagent")
}

// runSubagent shows the sub-agent's task as running. It can run again after it has answered.
func (t *codexAppServerTurn) runSubagent(id string) {
	s := t.subagent(id)
	if s.running {
		return
	}
	s.running = true
	taskID := t.subagentTaskID(id)
	ev := protocol.StreamEvent{TurnID: t.req.TurnID, BlockID: "task-" + taskID, TaskID: taskID, LiveActivity: "Thinking"}
	if s.shown {
		ev.Type, ev.Status = "task_updated", string(protocol.BackgroundTaskRunning)
		t.cb.emit(ev)
		return
	}
	s.shown = true
	title := s.taskTitle()
	ev.Type, ev.Kind, ev.Title, ev.Model, ev.StartedAt = "task_started", protocol.BackgroundTaskSubagent, title, s.model, nowRFC3339()
	ev.Task = &protocol.BackgroundTask{
		ID:           taskID,
		TaskID:       taskID,
		ThreadID:     t.req.ThreadID,
		TurnID:       t.req.TurnID,
		Kind:         protocol.BackgroundTaskSubagent,
		Title:        title,
		Model:        s.model,
		Prompt:       s.prompt,
		Harness:      protocol.HarnessCodex,
		Status:       protocol.BackgroundTaskRunning,
		LiveActivity: ev.LiveActivity,
		ParentTaskID: t.subagentTaskID(s.parent),
		StartedAt:    ev.StartedAt,
	}
	t.cb.emit(ev)
}

func (t *codexAppServerTurn) handleSubagentNotification(id, method string, params json.RawMessage) {
	t.mu.Lock()
	over := t.turnCompleted
	t.mu.Unlock()
	if over {
		return
	}
	switch method {
	case "turn/started":
		t.runSubagent(id)
	case "item/started", "item/completed":
		if !t.noteSubagents(id, params) {
			t.addSubagentStep(id, params, method == "item/completed")
		}
	case "turn/completed":
		t.endSubagent(id, params)
	}
}

func (t *codexAppServerTurn) addSubagentStep(id string, params json.RawMessage, done bool) {
	var p struct {
		Item struct {
			ID               string         `json:"id"`
			Type             string         `json:"type"`
			Text             string         `json:"text"`
			Command          any            `json:"command"`
			Cwd              string         `json:"cwd"`
			Server           string         `json:"server"`
			Tool             string         `json:"tool"`
			Arguments        map[string]any `json:"arguments"`
			Query            string         `json:"query"`
			Changes          any            `json:"changes"`
			Status           string         `json:"status"`
			AggregatedOutput string         `json:"aggregatedOutput"`
			Result           any            `json:"result"`
			Error            any            `json:"error"`
			ExitCode         *int           `json:"exitCode"`
		} `json:"item"`
	}
	if json.Unmarshal(params, &p) != nil || p.Item.ID == "" || p.Item.Type == "userMessage" {
		return
	}
	t.runSubagent(id)
	it := p.Item
	step := &protocol.ChatBlock{ThreadID: t.req.ThreadID, TurnID: t.req.TurnID}
	activity := "Thinking"
	switch it.Type {
	case "reasoning":
		step = nil
	case "agentMessage":
		if !done || it.Text == "" {
			step, activity = nil, "Responding"
			break
		}
		t.subagent(id).answer = it.Text
		step.ID, step.Kind, step.Content = "text-"+it.ID, protocol.BlockKindText, it.Text
	default:
		name, input := mapCodexToolItem(it.Type, it.Command, it.Cwd, it.Server, it.Tool, it.Arguments, nil, it.Query, it.Changes)
		step.ID, step.Kind, step.CallID = "tool-"+it.ID, protocol.BlockKindToolCall, it.ID
		step.ToolName, step.Category, step.Input = name, NormalizeToolCategory(name), input
		if !done {
			step.Status, step.StartedAt = string(protocol.ToolCallRunning), nowRFC3339()
			activity = "Using " + name
			break
		}
		step.Status, step.Error = codexItemStatus(it.Status, it.ExitCode, it.Error)
		step.CompletedAt = nowRFC3339()
		if it.AggregatedOutput != "" {
			step.Output = it.AggregatedOutput
		} else if it.Result != nil {
			step.Output = it.Result
		}
	}
	taskID := t.subagentTaskID(id)
	t.cb.emit(protocol.StreamEvent{
		Type:         "task_updated",
		TurnID:       t.req.TurnID,
		BlockID:      "task-" + taskID,
		TaskID:       taskID,
		LiveActivity: activity,
		Step:         step,
	})
}

func (t *codexAppServerTurn) endSubagent(id string, params json.RawMessage) {
	var p struct {
		Turn struct {
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
	}
	_ = json.Unmarshal(params, &p)
	t.runSubagent(id)
	s := t.subagent(id)
	s.running = false
	status, errMsg := protocol.BackgroundTaskCompleted, ""
	switch p.Turn.Status {
	case "interrupted":
		status = protocol.BackgroundTaskStopped
	case "failed":
		status, errMsg = protocol.BackgroundTaskError, "The sub-agent failed"
		if p.Turn.Error != nil && p.Turn.Error.Message != "" {
			errMsg = p.Turn.Error.Message
		}
	}
	taskID := t.subagentTaskID(id)
	t.cb.emit(protocol.StreamEvent{
		Type:        "task_completed",
		TurnID:      t.req.TurnID,
		BlockID:     "task-" + taskID,
		TaskID:      taskID,
		Status:      string(status),
		Summary:     summarizeTaskOutput(s.answer),
		Output:      s.answer,
		Error:       errMsg,
		CompletedAt: nowRFC3339(),
	})
}
