package claudeevents

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// TaskNotification is one `<task-notification>` block Claude Code injects as a user message
// when background work finishes or (after `--resume`) when it finds tasks the previous process
// never completed. A single block can name several tasks:
//
//	<task-notification>
//	<task-id>a158df415d67ee954</task-id>
//	<task-id>a9b35cf13ed3fe2fe</task-id>
//	<status>stopped</status>
//	<summary>2 background agents didn't finish before the previous session ended:
//	  "Explore git/worktree target flow" (a158df415d67ee954), "Explore Orca …" (a9b35cf13ed3fe2fe).</summary>
//	</task-notification>
type TaskNotification struct {
	TaskIDs    []string
	ToolUseID  string
	Status     string
	Summary    string
	Result     string
	OutputFile string
	// Titles maps task id → title parsed from the summary (`"Title" (id)` pairs, or
	// `Agent "Title" finished` / `Background agent "Title" didn't finish` for a single task).
	Titles map[string]string
	// Usage is the `<usage><subagent_tokens>…<tool_uses>…<duration_ms>…</usage>` block.
	Usage Usage
}

// PreviousSessionEnded reports whether this notification is Claude Code's restart replay for
// tasks orphaned by an earlier process ("didn't finish before the previous session ended").
func (n TaskNotification) PreviousSessionEnded() bool {
	low := strings.ToLower(n.Summary)
	return strings.Contains(low, "previous session") || strings.Contains(low, "didn't finish") || strings.Contains(low, "did not finish")
}

const (
	notifOpen  = "<task-notification>"
	notifClose = "</task-notification>"
)

var (
	quotedTitleIDRe = regexp.MustCompile(`"([^"\n]{1,200})"\s*\(([A-Za-z0-9_-]{4,})\)`)
	singleTitleRe   = regexp.MustCompile(`(?i)\b(?:agent|task|command|monitor)\s+"([^"\n]{1,200})"`)
)

// ParseTaskNotifications extracts every `<task-notification>` block in text (nil when none).
func ParseTaskNotifications(text string) []TaskNotification {
	if !strings.Contains(text, notifOpen) {
		return nil
	}
	var out []TaskNotification
	rest := text
	for {
		start := strings.Index(rest, notifOpen)
		if start < 0 {
			break
		}
		rest = rest[start+len(notifOpen):]
		block := rest
		if end := strings.Index(rest, notifClose); end >= 0 {
			block = rest[:end]
			rest = rest[end+len(notifClose):]
		} else {
			rest = ""
		}
		n := TaskNotification{
			TaskIDs:    xmlTags(block, "task-id"),
			ToolUseID:  xmlTag(block, "tool-use-id"),
			Status:     strings.ToLower(xmlTag(block, "status")),
			Summary:    xmlTag(block, "summary"),
			Result:     xmlTag(block, "result"),
			OutputFile: xmlTag(block, "output-file"),
		}
		if len(n.TaskIDs) == 0 && n.ToolUseID == "" {
			continue
		}
		n.Titles = parseSummaryTitles(n.Summary, n.TaskIDs)
		if u := xmlTag(block, "usage"); u != "" {
			n.Usage = Usage{
				TotalTokens: atoi(firstNonEmpty(xmlTag(u, "subagent_tokens"), xmlTag(u, "total_tokens"))),
				ToolUses:    atoi(xmlTag(u, "tool_uses")),
				DurationMS:  atoi(xmlTag(u, "duration_ms")),
			}
		}
		out = append(out, n)
	}
	return out
}

func parseSummaryTitles(summary string, ids []string) map[string]string {
	titles := map[string]string{}
	for _, m := range quotedTitleIDRe.FindAllStringSubmatch(summary, -1) {
		titles[m[2]] = strings.TrimSpace(m[1])
	}
	if len(titles) == 0 && len(ids) == 1 {
		if m := singleTitleRe.FindStringSubmatch(summary); len(m) == 2 {
			titles[ids[0]] = strings.TrimSpace(m[1])
		}
	}
	if len(titles) == 0 {
		return nil
	}
	return titles
}

// xmlTags returns the trimmed contents of every <tag>…</tag> occurrence, de-duplicated in order.
func xmlTags(block, tag string) []string {
	open, close := "<"+tag+">", "</"+tag+">"
	var out []string
	seen := map[string]bool{}
	rest := block
	for {
		s := strings.Index(rest, open)
		if s < 0 {
			return out
		}
		rest = rest[s+len(open):]
		e := strings.Index(rest, close)
		if e < 0 {
			return out
		}
		if v := strings.TrimSpace(rest[:e]); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
		rest = rest[e+len(close):]
	}
}

func xmlTag(block, tag string) string {
	if vals := xmlTags(block, tag); len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// SystemTaskEvent is a `type:"system"` task lifecycle frame: task_started, task_progress,
// task_updated or task_notification.
type SystemTaskEvent struct {
	Subtype         string
	TaskID          string
	ToolUseID       string
	TaskType        string
	Description     string
	SubagentType    string
	Prompt          string
	Model           string
	Command         string
	Status          string
	IsError         bool
	IsBackgrounded  *bool
	OwnedBySubagent bool
	ParentTaskID    string
	Summary         string
	LastToolName    string
	Usage           Usage
	HasUsage        bool
}

// ParseSystemTaskEvent parses the subagent-relevant fields of a system task frame. ok is false
// for malformed JSON or non-task subtypes.
func ParseSystemTaskEvent(line []byte) (SystemTaskEvent, bool) {
	var raw struct {
		Type            string          `json:"type"`
		Subtype         string          `json:"subtype"`
		TaskID          string          `json:"task_id"`
		TaskIDCamel     string          `json:"taskId"`
		ToolUseID       string          `json:"tool_use_id"`
		ToolUseIDCamel  string          `json:"toolUseId"`
		TaskType        string          `json:"task_type"`
		Description     string          `json:"description"`
		SubagentType    string          `json:"subagent_type"`
		Prompt          string          `json:"prompt"`
		Model           string          `json:"model"`
		Command         string          `json:"command"`
		Status          string          `json:"status"`
		IsError         bool            `json:"is_error"`
		IsBackgrounded  *bool           `json:"is_backgrounded"`
		OwnedBySubagent json.RawMessage `json:"owned_by_subagent"`
		ParentTaskID    string          `json:"parent_task_id"`
		Summary         string          `json:"summary"`
		LastToolName    string          `json:"last_tool_name"`
		Usage           *apiUsage       `json:"usage"`
	}
	if json.Unmarshal(line, &raw) != nil {
		return SystemTaskEvent{}, false
	}
	switch raw.Subtype {
	case "task_started", "task_progress", "task_updated", "task_notification":
	default:
		return SystemTaskEvent{}, false
	}
	ev := SystemTaskEvent{
		Subtype:        raw.Subtype,
		TaskID:         strings.TrimSpace(firstNonEmpty(raw.TaskID, raw.TaskIDCamel)),
		ToolUseID:      strings.TrimSpace(firstNonEmpty(raw.ToolUseID, raw.ToolUseIDCamel)),
		TaskType:       strings.TrimSpace(raw.TaskType),
		Description:    strings.TrimSpace(raw.Description),
		SubagentType:   strings.TrimSpace(raw.SubagentType),
		Prompt:         raw.Prompt,
		Model:          strings.TrimSpace(raw.Model),
		Command:        strings.TrimSpace(raw.Command),
		Status:         strings.ToLower(strings.TrimSpace(raw.Status)),
		IsError:        raw.IsError,
		IsBackgrounded: raw.IsBackgrounded,
		ParentTaskID:   strings.TrimSpace(raw.ParentTaskID),
		Summary:        strings.TrimSpace(raw.Summary),
		LastToolName:   strings.TrimSpace(raw.LastToolName),
	}
	ev.OwnedBySubagent = ownedBySubagent(raw.OwnedBySubagent)
	if raw.Usage != nil {
		ev.Usage = raw.Usage.usage()
		ev.HasUsage = !ev.Usage.IsZero()
	}
	return ev, true
}

// ownedBySubagent accepts `true` or a non-empty agent id string.
func ownedBySubagent(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s) != ""
	}
	return false
}

func atoi(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}
