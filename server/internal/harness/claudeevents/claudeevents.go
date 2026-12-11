// Package claudeevents parses Claude Code stream-json frames that describe subagents and
// background tasks into typed structs. Every function here is pure (no I/O, no state) so
// the harness can stay focused on lifecycle bookkeeping and the parsing can be table-tested
// against frames captured from real sessions.
package claudeevents

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Usage is the token and tool accounting Claude Code reports for a subagent or background task.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	TotalTokens      int64
	ToolUses         int64
	DurationMS       int64
}

// IsZero reports whether no counter was reported.
func (u Usage) IsZero() bool {
	return u == Usage{}
}

// TurnUsage converts to the protocol shape (nil when nothing was reported). TotalTokens falls
// back to the sum of the token buckets when Claude did not send an explicit total.
func (u Usage) TurnUsage() *protocol.TurnUsage {
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0 && u.TotalTokens == 0 {
		return nil
	}
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	}
	return &protocol.TurnUsage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadTokens,
		CacheWriteTokens: u.CacheWriteTokens,
		TotalTokens:      total,
	}
}

// IsAgentTool reports whether toolName launches a Claude Code subagent (Agent, or the older Task).
func IsAgentTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "agent", "task":
		return true
	}
	return false
}

// AgentLaunch is the input of an Agent/Task tool_use.
type AgentLaunch struct {
	Description     string
	Prompt          string
	SubagentType    string
	Model           string
	Name            string
	RunInBackground bool
}

// ParseAgentToolInput extracts the subagent launch parameters from an Agent/Task tool input.
func ParseAgentToolInput(input map[string]any) AgentLaunch {
	return AgentLaunch{
		Description:     str(input, "description", "title"),
		Prompt:          rawStr(input, "prompt", "instruction", "message"),
		SubagentType:    str(input, "subagent_type", "subagentType", "agent_type", "agentType"),
		Model:           str(input, "model"),
		Name:            str(input, "name"),
		RunInBackground: boolean(input, "run_in_background", "runInBackground"),
	}
}

// AgentResult is what the Agent tool returned: `{status:"async_launched", agentId, ...}` for a
// background launch, or `{status:"completed", agentId, content, usage, totalTokens, ...}` for a
// synchronous subagent that already finished.
type AgentResult struct {
	AgentID string
	Status  string
	Async   bool
	Text    string
	Model   string
	Usage   Usage
}

// Completed reports whether the result carries the subagent's final answer.
func (r AgentResult) Completed() bool {
	return !r.Async && (r.Status == "" || r.Status == "completed")
}

var agentIDTextRe = regexp.MustCompile(`(?i)agentId:\s*([A-Za-z0-9_-]+)`)

// ParseAgentToolResult parses the Agent tool's structured `tool_use_result`, falling back to
// the plain tool_result text (`Async agent launched successfully. agentId: <id>`). ok is false
// when neither source identifies an agent result.
func ParseAgentToolResult(toolUseResult json.RawMessage, contentText string) (AgentResult, bool) {
	var res AgentResult
	var raw struct {
		Status            string          `json:"status"`
		IsAsync           bool            `json:"isAsync"`
		AgentID           string          `json:"agentId"`
		ResolvedModel     string          `json:"resolvedModel"`
		Content           json.RawMessage `json:"content"`
		TotalTokens       int64           `json:"totalTokens"`
		TotalDurationMS   int64           `json:"totalDurationMs"`
		TotalToolUseCount int64           `json:"totalToolUseCount"`
		Usage             *apiUsage       `json:"usage"`
	}
	if len(toolUseResult) > 0 && json.Unmarshal(toolUseResult, &raw) == nil {
		res.AgentID = strings.TrimSpace(raw.AgentID)
		res.Status = strings.ToLower(strings.TrimSpace(raw.Status))
		res.Async = raw.IsAsync || res.Status == "async_launched"
		res.Model = strings.TrimSpace(raw.ResolvedModel)
		res.Text = ContentText(raw.Content)
		if raw.Usage != nil {
			res.Usage = raw.Usage.usage()
		}
		res.Usage.TotalTokens = raw.TotalTokens
		res.Usage.DurationMS = raw.TotalDurationMS
		res.Usage.ToolUses = raw.TotalToolUseCount
	}
	if res.AgentID == "" {
		if m := agentIDTextRe.FindStringSubmatch(contentText); len(m) == 2 {
			res.AgentID = m[1]
			if strings.Contains(strings.ToLower(contentText), "async agent launched") {
				res.Async = true
				res.Status = "async_launched"
			}
		}
	}
	if res.AgentID == "" && res.Status == "" {
		return AgentResult{}, false
	}
	if res.Text == "" && res.Completed() {
		res.Text = strings.TrimSpace(contentText)
	}
	return res, true
}

// SendMessage is the input of a SendMessage tool_use (parent → subagent follow-up).
type SendMessage struct {
	To      string
	Message string
	Summary string
}

// ParseSendMessageInput parses a SendMessage tool input; ok is false for any other tool or a
// message without a recipient.
func ParseSendMessageInput(toolName string, input map[string]any) (SendMessage, bool) {
	if !strings.EqualFold(strings.TrimSpace(toolName), "SendMessage") {
		return SendMessage{}, false
	}
	msg := SendMessage{
		To:      str(input, "to", "recipient", "agent_id", "agentId"),
		Message: rawStr(input, "message", "content", "text"),
		Summary: str(input, "summary"),
	}
	if msg.To == "" {
		return SendMessage{}, false
	}
	return msg, true
}

// ParseSendMessageResult returns the agent id a SendMessage call resumed (`resumedAgentId`),
// empty when the call only queued a message for an agent that was still running.
func ParseSendMessageResult(toolUseResult json.RawMessage, contentText string) string {
	var raw struct {
		ResumedAgentID string `json:"resumedAgentId"`
	}
	if len(toolUseResult) > 0 && json.Unmarshal(toolUseResult, &raw) == nil && raw.ResumedAgentID != "" {
		return strings.TrimSpace(raw.ResumedAgentID)
	}
	if strings.Contains(contentText, "resumedAgentId") && json.Unmarshal([]byte(contentText), &raw) == nil {
		return strings.TrimSpace(raw.ResumedAgentID)
	}
	return ""
}

// EditResult is the diff Claude Code reports for an Edit/Write/MultiEdit tool call.
type EditResult struct {
	FilePath  string
	Created   bool
	Additions int
	Deletions int
	Patch     string
}

// ParseEditToolResult reads `filePath` + `structuredPatch` (Edit/MultiEdit) or `type:create`
// + `content` (Write) from a tool_use_result. ok is false when there is no file path.
func ParseEditToolResult(toolUseResult json.RawMessage) (EditResult, bool) {
	if len(toolUseResult) == 0 {
		return EditResult{}, false
	}
	var raw struct {
		Type            string `json:"type"`
		FilePath        string `json:"filePath"`
		FilePathSnake   string `json:"file_path"`
		Content         string `json:"content"`
		StructuredPatch []struct {
			OldStart int      `json:"oldStart"`
			OldLines int      `json:"oldLines"`
			NewStart int      `json:"newStart"`
			NewLines int      `json:"newLines"`
			Lines    []string `json:"lines"`
		} `json:"structuredPatch"`
	}
	if json.Unmarshal(toolUseResult, &raw) != nil {
		return EditResult{}, false
	}
	res := EditResult{FilePath: strings.TrimSpace(firstNonEmpty(raw.FilePath, raw.FilePathSnake))}
	if res.FilePath == "" {
		return EditResult{}, false
	}
	var patch strings.Builder
	if len(raw.StructuredPatch) > 0 {
		patch.WriteString("--- a/" + res.FilePath + "\n+++ b/" + res.FilePath + "\n")
		for _, h := range raw.StructuredPatch {
			patch.WriteString("@@ -" + strconv.Itoa(h.OldStart) + "," + strconv.Itoa(h.OldLines) +
				" +" + strconv.Itoa(h.NewStart) + "," + strconv.Itoa(h.NewLines) + " @@\n")
			for _, line := range h.Lines {
				switch {
				case strings.HasPrefix(line, "+"):
					res.Additions++
				case strings.HasPrefix(line, "-"):
					res.Deletions++
				}
				patch.WriteString(line + "\n")
			}
		}
	} else if strings.EqualFold(raw.Type, "create") {
		res.Created = true
		patch.WriteString("--- /dev/null\n+++ b/" + res.FilePath + "\n")
		if raw.Content != "" {
			lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(raw.Content, "\r\n", "\n"), "\n"), "\n")
			patch.WriteString("@@ -0,0 +1," + strconv.Itoa(len(lines)) + " @@\n")
			for _, line := range lines {
				patch.WriteString("+" + line + "\n")
				res.Additions++
			}
		}
	} else {
		return EditResult{}, false
	}
	res.Patch = patch.String()
	return res, true
}

// ContentText flattens a string or `[{type:"text", text}]` content payload into plain text.
func ContentText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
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
		texts := make([]string, 0, len(parts))
		for _, p := range parts {
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		return strings.Join(texts, "\n")
	}
	var obj struct {
		Content json.RawMessage `json:"content"`
		Text    string          `json:"text"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Text != "" {
			return obj.Text
		}
		return ContentText(obj.Content)
	}
	return ""
}

type apiUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	TotalTokens              int64 `json:"total_tokens"`
	ToolUses                 int64 `json:"tool_uses"`
	DurationMS               int64 `json:"duration_ms"`
}

func (a apiUsage) usage() Usage {
	return Usage{
		InputTokens:      a.InputTokens,
		OutputTokens:     a.OutputTokens,
		CacheReadTokens:  a.CacheReadInputTokens,
		CacheWriteTokens: a.CacheCreationInputTokens,
		TotalTokens:      a.TotalTokens,
		ToolUses:         a.ToolUses,
		DurationMS:       a.DurationMS,
	}
}

func str(m map[string]any, keys ...string) string {
	return strings.TrimSpace(rawStr(m, keys...))
}

// rawStr returns the first non-blank string value, untrimmed (prompts keep their formatting).
func rawStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func boolean(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		switch v := m[k].(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if strings.EqualFold(strings.TrimSpace(v), "true") {
				return true
			}
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
