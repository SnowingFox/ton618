package harness

import (
	"fmt"
	"path"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type taskToolInfo struct {
	IsTask       bool
	Kind         protocol.BackgroundTaskKind
	Title        string
	Role         string
	Model        string
	Command      string
	LiveActivity string
}

// isAlwaysTaskTool reports whether toolName alone identifies a subagent or monitor task
// even before streaming JSON arguments arrive.
func isAlwaysTaskTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "agent", "task", "subagent", "dispatch",
		"monitor",
		"collabtoolcall", "collab_tool_call",
		"agenttoolcall", "agent_tool_call":
		return true
	default:
		return false
	}
}

// extractTaskToolInfo inspects a tool invocation (including CallDynamicTool wrappers)
// to determine whether it represents a subagent, monitor, or background shell task.
func extractTaskToolInfo(toolName string, input map[string]any) taskToolInfo {
	effectiveName := strings.TrimSpace(toolName)
	args := input
	if args == nil {
		args = map[string]any{}
	}

	if strings.EqualFold(effectiveName, "CallDynamicTool") {
		if innerName := firstStringField(args, "toolName", "tool_name"); innerName != "" {
			effectiveName = innerName
			if innerArgs, ok := args["arguments"].(map[string]any); ok && innerArgs != nil {
				args = innerArgs
			}
		}
	}

	lower := strings.ToLower(effectiveName)
	switch lower {
	case "agent", "task", "subagent", "dispatch",
		"collabtoolcall", "collab_tool_call",
		"agenttoolcall", "agent_tool_call":
		role := firstStringField(args, "subagent_type", "subagentType", "role", "agent_type", "agentType", "agent")
		model := firstStringField(args, "model")
		title := firstStringField(args, "description", "title", "name", "task")
		if title == "" {
			if prompt := firstStringField(args, "prompt", "instruction", "message"); prompt != "" {
				title = truncateString(collapseSingleLine(prompt), 80)
			}
		}
		if title == "" {
			if role != "" {
				title = role
			} else {
				title = "Subagent"
			}
		}
		return taskToolInfo{
			IsTask:       true,
			Kind:         protocol.BackgroundTaskSubagent,
			Title:        title,
			Role:         role,
			Model:        model,
			LiveActivity: "Thinking",
		}

	case "monitor":
		cmd := extractCommandString(args)
		title := firstStringField(args, "description", "title", "name")
		if title == "" {
			if cmd != "" {
				title = truncateString(cmd, 72)
			} else {
				title = "Monitor"
			}
		}
		return taskToolInfo{
			IsTask:       true,
			Kind:         protocol.BackgroundTaskMonitor,
			Title:        title,
			Command:      cmd,
			LiveActivity: "Monitoring…",
		}
	}

	if NormalizeToolCategory(effectiveName) == protocol.ToolCategoryShell &&
		boolField(args, "run_in_background", "runInBackground", "background") {
		cmd := extractCommandString(args)
		title := firstStringField(args, "description", "title", "name")
		if title == "" {
			if cmd != "" {
				title = truncateString(cmd, 72)
			} else {
				title = "Background Shell"
			}
		}
		return taskToolInfo{
			IsTask:       true,
			Kind:         protocol.BackgroundTaskShell,
			Title:        title,
			Command:      cmd,
			LiveActivity: "Running in background…",
		}
	}

	return taskToolInfo{}
}

func extractCommandString(args map[string]any) string {
	if rawCmd, ok := args["command"]; ok && rawCmd != nil {
		if s := formatCommandValue(rawCmd); s != "" {
			return s
		}
	}
	if rawCmd, ok := args["cmd"]; ok && rawCmd != nil {
		if s := formatCommandValue(rawCmd); s != "" {
			return s
		}
	}
	return collapseSingleLine(firstStringField(args, "script"))
}

func boolField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			switch b := v.(type) {
			case bool:
				if b {
					return true
				}
			case string:
				if strings.EqualFold(strings.TrimSpace(b), "true") {
					return true
				}
			}
		}
	}
	return false
}

// mapSystemTaskKind normalizes native harness task types into canonical BackgroundTaskKind values.
func mapSystemTaskKind(raw string) protocol.BackgroundTaskKind {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "local_bash", "bash", "shell", "background_shell", "command", "terminal":
		return protocol.BackgroundTaskShell
	case "monitor", "monitor_ws", "watch", "watcher":
		return protocol.BackgroundTaskMonitor
	case "local_agent", "remote_agent", "subagent", "agent", "in_process_teammate", "teammate", "task":
		return protocol.BackgroundTaskSubagent
	default:
		switch {
		case strings.Contains(lower, "monitor"):
			return protocol.BackgroundTaskMonitor
		case strings.Contains(lower, "bash") || strings.Contains(lower, "shell"):
			return protocol.BackgroundTaskShell
		default:
			return protocol.BackgroundTaskSubagent
		}
	}
}

// mapBackgroundTaskStatus normalizes harness status labels into BackgroundTaskStatus.
func mapBackgroundTaskStatus(raw string, isError bool) protocol.BackgroundTaskStatus {
	if isError {
		return protocol.BackgroundTaskError
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "running", "in_progress", "started", "active", "async_launched":
		return protocol.BackgroundTaskRunning
	case "waiting", "pending", "queued", "paused":
		return protocol.BackgroundTaskWaiting
	case "completed", "done", "success", "succeeded", "finished":
		return protocol.BackgroundTaskCompleted
	case "error", "failed", "failure":
		return protocol.BackgroundTaskError
	case "stopped", "killed", "cancelled", "canceled", "interrupted", "aborted", "denied", "declined":
		return protocol.BackgroundTaskStopped
	default:
		return ""
	}
}

// summarizeToolActivity builds a crisp single-line activity label for subagent nested tool calls.
func summarizeToolActivity(toolName string, input map[string]any) string {
	effectiveName := strings.TrimSpace(toolName)
	args := input
	if strings.EqualFold(effectiveName, "CallDynamicTool") && len(args) > 0 {
		if innerName := firstStringField(args, "toolName", "tool_name"); innerName != "" {
			effectiveName = innerName
			if innerArgs, ok := args["arguments"].(map[string]any); ok {
				args = innerArgs
			}
		}
	}

	cat := NormalizeToolCategory(effectiveName)
	switch cat {
	case protocol.ToolCategoryRead:
		if fp := firstStringField(args, "file_path", "filePath", "path"); fp != "" {
			return "Reading " + shortFileLabel(fp)
		}
		return "Reading file"
	case protocol.ToolCategoryEdit:
		if fp := firstStringField(args, "file_path", "filePath", "path", "notebook_path"); fp != "" {
			return "Editing " + shortFileLabel(fp)
		}
		return "Editing file"
	case protocol.ToolCategorySearch:
		if pat := firstStringField(args, "pattern", "query", "glob", "path"); pat != "" {
			return "Searching " + truncateString(collapseSingleLine(pat), 48)
		}
		return "Searching files"
	case protocol.ToolCategoryShell:
		if cmd := extractCommandString(args); cmd != "" {
			return "Running " + truncateString(cmd, 48)
		}
		return "Running command"
	case protocol.ToolCategoryWeb:
		if target := firstStringField(args, "query", "url", "uri"); target != "" {
			return "Fetching " + truncateString(collapseSingleLine(target), 48)
		}
		return "Browsing web"
	default:
		if effectiveName != "" {
			return effectiveName
		}
		return "Working"
	}
}

func shortFileLabel(p string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if cleaned == "" {
		return ""
	}
	base := path.Base(cleaned)
	dir := path.Base(path.Dir(cleaned))
	if dir != "" && dir != "." && dir != "/" {
		return dir + "/" + base
	}
	return base
}

// summarizeTaskOutput extracts a concise summary (<= 200 chars) from task result text.
func summarizeTaskOutput(output string) string {
	cleaned := strings.TrimSpace(output)
	if cleaned == "" {
		return ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(cleaned, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		t = strings.TrimLeft(t, "#-* ")
		if t != "" {
			return truncateRunesWordBoundary(collapseSingleLine(t), 200)
		}
	}
	return truncateRunesWordBoundary(collapseSingleLine(cleaned), 200)
}

func stringifyTaskOutput(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func cloneBackgroundTask(t *protocol.BackgroundTask) *protocol.BackgroundTask {
	if t == nil {
		return nil
	}
	cp := *t
	if len(t.Steps) > 0 {
		cp.Steps = make([]protocol.ChatBlock, len(t.Steps))
		copy(cp.Steps, t.Steps)
	}
	return &cp
}
