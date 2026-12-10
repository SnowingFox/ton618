// Nested subagents: a subagent that itself calls Agent/Task gets a real child BackgroundTask
// (ParentTaskID = the owning subagent). The child's own stream frames (parent_tool_use_id = the
// nested tool_use id) and system task frames then resolve to the child through the normal
// task lookup, so its steps, live usage/activity and final usage land on the child only. The
// parent keeps one compact launch step (toolName Agent, title = child title).
package harness

import (
	"encoding/json"

	"github.com/SnowingFox/ton618/server/internal/harness/claudeevents"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// launchNestedSubagent creates or enriches the child task for an Agent/Task tool_use made inside
// subagent ownerID and returns the child's title (empty when the tool is not a subagent launch).
func (t *claudeActiveTurn) launchNestedSubagent(ownerID, callID, toolName string, input map[string]any) string {
	if ownerID == "" || callID == "" || callID == ownerID || !claudeevents.IsAgentTool(toolName) {
		return ""
	}
	info := extractTaskToolInfo(toolName, input)
	if !info.IsTask || info.Kind != protocol.BackgroundTaskSubagent {
		return ""
	}
	t.ensureTaskFromToolWithParent(callID, toolName, input, ownerID)
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	if child := t.activeTasks[callID]; child != nil {
		return child.Title
	}
	return info.Title
}

// nestedChildTask returns the canonical id and title of the child task launched by ownerID's
// tool call callID, if that call launched one.
func (t *claudeActiveTurn) nestedChildTask(ownerID, callID string) (string, string, bool) {
	childID, ok := t.lookupActiveTask(callID)
	if !ok || childID == ownerID {
		return "", "", false
	}
	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	child := t.activeTasks[childID]
	if child == nil || child.ParentTaskID != ownerID {
		return "", "", false
	}
	return childID, child.Title, true
}

// applyNestedToolResult applies the owning subagent's tool_result for a nested Agent call to the
// child task (async launch → agent id; synchronous finish → completed with final usage).
func (t *claudeActiveTurn) applyNestedToolResult(childID, callID string, isError bool, outputText string, content, toolUseResult json.RawMessage) {
	t.handleTaskToolResult(childID, callID, isError, outputText, content, parseToolUseResultBG(toolUseResult), toolUseResult)
}

// applyTrackedTaskNotifications applies `<task-notification>` text delivered to a subagent (a
// nested child finished). Only tasks tracked by this turn are touched: notifications inside a
// subagent transcript never create rows or update tasks of other turns.
func (t *claudeActiveTurn) applyTrackedTaskNotifications(text string) {
	for _, n := range claudeevents.ParseTaskNotifications(text) {
		ids := n.TaskIDs
		if len(ids) == 0 {
			ids = []string{n.ToolUseID}
		}
		for _, rawTaskID := range ids {
			callID := ""
			if len(n.TaskIDs) <= 1 {
				callID = n.ToolUseID
			}
			if _, ok := t.lookupActiveTask(callID); !ok {
				if _, ok := t.lookupActiveTask(rawTaskID); !ok {
					continue
				}
			}
			t.applyTaskNotification(n, rawTaskID, callID)
		}
	}
}

// isWaitedOnTaskLocked reports whether the main agent waits on this open task: top-level tasks,
// and nested children whose parent already ended (otherwise the parent stands for them).
func (t *claudeActiveTurn) isWaitedOnTaskLocked(task *protocol.BackgroundTask) bool {
	if task == nil || (task.Status != protocol.BackgroundTaskRunning && task.Status != protocol.BackgroundTaskWaiting) {
		return false
	}
	if task.ParentTaskID == "" {
		return true
	}
	parent := t.activeTasks[task.ParentTaskID]
	return parent == nil || (parent.Status != protocol.BackgroundTaskRunning && parent.Status != protocol.BackgroundTaskWaiting)
}
