package protocol

// Tool adapter layer: every harness names its tools its own way (Claude Code `Bash`, Codex
// `commandExecution`, OpenCode `bash`; Claude `ExitPlanMode`, Codex `plan` items). The UI must
// not care. DescribeTool maps a native tool name to one harness-neutral description: a
// category (grouping, icons, permission policy), a kind (what the action is), and how the
// transcript shows it. The turn normalizer stamps it on every tool_call event and the DB read
// path stamps it on stored blocks, so the client renders from Kind/Display alone.
//
// Adding a harness or a tool means adding rows here, not branches in the client.

import "strings"

// ToolInfo is the harness-neutral description of a native tool.
type ToolInfo struct {
	Category ToolCategory
	Kind     ToolKind
	Display  ToolDisplay
}

// toolKey compares tool names without case, `_` or `-` (Codex camelCase, OpenCode snake_case).
func toolKey(name string) string {
	return strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(strings.TrimSpace(name)))
}

var toolTable = func() map[string]ToolInfo {
	m := map[string]ToolInfo{}
	add := func(cat ToolCategory, kind ToolKind, display ToolDisplay, names ...string) {
		for _, n := range names {
			m[toolKey(n)] = ToolInfo{Category: cat, Kind: kind, Display: display}
		}
	}
	const (
		card   = ToolDisplayCard
		line   = ToolDisplayLine
		quiet  = ToolDisplayQuiet
		hidden = ToolDisplayHidden
	)
	add(ToolCategoryRead, ToolKindRead, line, "read", "read_file", "readfile", "view", "view_file", "cat", "file_read")
	add(ToolCategoryRead, ToolKindList, line, "ls", "list_dir", "list_directory")
	add(ToolCategorySearch, ToolKindSearch, line, "grep", "glob", "list_files", "search", "find", "find_files", "ripgrep", "rg", "codebase_search")
	add(ToolCategoryEdit, ToolKindEdit, card, "edit", "write", "write_file", "writefile", "multiedit", "multi_edit", "patch", "apply_patch",
		"notebookedit", "notebook_edit", "str_replace", "file_edit", "filechange", "file_change")
	add(ToolCategoryShell, ToolKindShell, card, "bash", "shell", "command", "exec", "execute", "terminal", "run_command",
		"commandexecution", "command_execution", "local_shell")
	add(ToolCategoryWeb, ToolKindWebFetch, line, "webfetch", "web_fetch", "fetch", "browser")
	add(ToolCategoryWeb, ToolKindWebSearch, line, "websearch", "web_search")
	add(ToolCategorySubagent, ToolKindSubagent, card, "task", "agent", "subagent", "dispatch",
		"collabtoolcall", "collab_tool_call", "agenttoolcall", "agent_tool_call")

	// Agent-to-agent and background-task tools: one quiet line naming the target.
	add(ToolCategoryOther, ToolKindPeerMessage, line, "sendmessage", "send_message")
	add(ToolCategoryOther, ToolKindPeerList, line, "listagents", "list_agents")
	add(ToolCategoryOther, ToolKindTaskStop, line, "taskstop", "task_stop", "stoptask", "killshell", "kill_shell")
	add(ToolCategoryOther, ToolKindTaskOutput, line, "taskoutput", "task_output", "bashoutput")

	// Calls that have their own card, or only steer the harness itself.
	add(ToolCategoryOther, ToolKindPlanExit, hidden, "exitplanmode", "exit_plan_mode")
	add(ToolCategoryOther, ToolKindQuestion, hidden, "askuserquestion", "ask_user_question", "request_user_input", "question")
	add(ToolCategoryOther, ToolKindToolSearch, hidden, "toolsearch", "tool_search")
	add(ToolCategoryOther, ToolKindTodo, hidden, "todowrite", "todo_write", "todoread", "todo_read", "update_plan")

	// Harness state changes and housekeeping: one muted line, never the CLI's raw output.
	add(ToolCategoryOther, ToolKindPlanEnter, quiet, "enterplanmode", "enter_plan_mode")
	add(ToolCategoryOther, ToolKindSkill, quiet, "skill")
	add(ToolCategoryOther, ToolKindCompaction, quiet, "contextcompaction", "context_compaction", "compact")
	add(ToolCategoryOther, ToolKindCarryover, quiet, CarryoverToolName)
	add(ToolCategoryOther, ToolKindRuntimeCLI, hidden, RuntimeCLIToolName)
	add(ToolCategoryOther, ToolKindImageView, quiet, "imageview", "image_view", "view_image")
	add(ToolCategoryOther, ToolKindSchedule, quiet, "schedulewakeup", "schedule_wakeup")
	add(ToolCategoryOther, ToolKindActionCard, card, ActionCardToolName)
	add(ToolCategoryOther, ToolKindCrewReply, hidden, CrewReplyToolName)
	add(ToolCategoryOther, ToolKindForOwner, hidden, ForOwnerToolName)
	return m
}()

// DescribeTool returns the harness-neutral description of a native tool name. Unknown tools are
// "other": one line with the tool's name, and their output only on expand.
func DescribeTool(toolName string) ToolInfo {
	trimmed := strings.TrimSpace(toolName)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "mcp__") || strings.HasPrefix(lower, "mcp_") {
		return ToolInfo{Category: ToolCategoryMCP, Kind: ToolKindMCP, Display: ToolDisplayLine}
	}
	if info, ok := toolTable[toolKey(trimmed)]; ok {
		return info
	}
	if strings.Contains(lower, "mcp") {
		return ToolInfo{Category: ToolCategoryMCP, Kind: ToolKindMCP, Display: ToolDisplayLine}
	}
	return ToolInfo{Category: ToolCategoryOther, Kind: ToolKindOther, Display: ToolDisplayLine}
}

// StampToolEvent fills the tool description on a tool_call_* event (harness adapters call emit
// with only the native name; this keeps every path consistent).
func StampToolEvent(ev *StreamEvent) {
	if ev == nil || ev.ToolName == "" {
		return
	}
	switch ev.Type {
	case "tool_call_started", "tool_call_delta", "tool_call_completed":
	default:
		return
	}
	info := DescribeTool(ev.ToolName)
	if ev.Category == "" {
		ev.Category = info.Category
	}
	ev.ToolKind = info.Kind
	ev.Display = info.Display
}

// StampToolBlock fills the tool description on a stored tool_call block, so blocks written
// before the adapter layer existed render the same as new ones.
func StampToolBlock(b *ChatBlock) {
	if b == nil || b.Kind != BlockKindToolCall || b.ToolName == "" {
		return
	}
	info := DescribeTool(b.ToolName)
	if b.Category == "" || b.Category == ToolCategoryOther {
		b.Category = info.Category
	}
	b.ToolKind = info.Kind
	b.Display = info.Display
}
