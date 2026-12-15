package protocol

import "testing"

func TestDescribeToolSameActionAcrossHarnesses(t *testing.T) {
	cases := []struct {
		names   []string
		kind    ToolKind
		display ToolDisplay
	}{
		{[]string{"Bash", "commandExecution", "command_execution", "bash", "shell"}, ToolKindShell, ToolDisplayCard},
		{[]string{"Edit", "Write", "fileChange", "file_change", "apply_patch", "edit"}, ToolKindEdit, ToolDisplayCard},
		{[]string{"Read", "read", "view"}, ToolKindRead, ToolDisplayLine},
		{[]string{"Agent", "Task", "collabToolCall"}, ToolKindSubagent, ToolDisplayCard},
		{[]string{"EnterPlanMode", "enter_plan_mode"}, ToolKindPlanEnter, ToolDisplayQuiet},
		{[]string{"ExitPlanMode", "AskUserQuestion", "ToolSearch", "TodoWrite"}, "", ToolDisplayHidden},
		{[]string{"Skill", "contextCompaction", "imageView", "ScheduleWakeup"}, "", ToolDisplayQuiet},
		{[]string{"SendMessage", "send_message"}, ToolKindPeerMessage, ToolDisplayLine},
		{[]string{"mcp__github__create_issue", "mcp_fs_read"}, ToolKindMCP, ToolDisplayLine},
	}
	for _, c := range cases {
		for _, n := range c.names {
			got := DescribeTool(n)
			if c.kind != "" && got.Kind != c.kind {
				t.Errorf("DescribeTool(%q).Kind = %q, want %q", n, got.Kind, c.kind)
			}
			if got.Display != c.display {
				t.Errorf("DescribeTool(%q).Display = %q, want %q", n, got.Display, c.display)
			}
		}
	}
	if got := DescribeTool("SomethingNew"); got.Kind != ToolKindOther || got.Display != ToolDisplayLine || got.Category != ToolCategoryOther {
		t.Errorf("unknown tool = %+v, want other/line", got)
	}
}

func TestStampToolBlockUpgradesStoredRows(t *testing.T) {
	// A block stored before the table existed: category "other", no kind or display.
	b := ChatBlock{Kind: BlockKindToolCall, ToolName: "EnterPlanMode", Category: ToolCategoryOther}
	StampToolBlock(&b)
	if b.ToolKind != ToolKindPlanEnter || b.Display != ToolDisplayQuiet {
		t.Fatalf("stamped = %+v", b)
	}
	ls := ChatBlock{Kind: BlockKindToolCall, ToolName: "LS", Category: ToolCategorySearch}
	StampToolBlock(&ls)
	if ls.Category != ToolCategorySearch {
		t.Fatalf("an explicit stored category must be kept, got %q", ls.Category)
	}
}
