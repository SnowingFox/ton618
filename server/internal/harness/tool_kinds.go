package harness

import "github.com/SnowingFox/ton618/server/internal/protocol"

// DescribeTool returns the harness-neutral description of a native tool name (see
// protocol.DescribeTool for the table every harness shares).
func DescribeTool(toolName string) protocol.ToolInfo { return protocol.DescribeTool(toolName) }

// NormalizeToolCategory maps a native tool name to its harness-neutral category.
func NormalizeToolCategory(toolName string) protocol.ToolCategory {
	return protocol.DescribeTool(toolName).Category
}

// StampToolEvent fills the tool description on a tool_call_* event.
func StampToolEvent(ev *protocol.StreamEvent) { protocol.StampToolEvent(ev) }

// StampToolBlock fills the tool description on a stored tool_call block.
func StampToolBlock(b *protocol.ChatBlock) { protocol.StampToolBlock(b) }
