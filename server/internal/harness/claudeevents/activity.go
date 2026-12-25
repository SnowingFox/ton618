package claudeevents

import (
	"path"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
)

// MaxActivityLen caps a live-activity line.
const MaxActivityLen = 80

// ToolActivity renders a short "Tool: detail" line for a tool call, e.g. `Bash: grep -n foo`,
// `Read: coordinator.go`, `Edit: plan_mode.go`. Returns just the tool name when no detail is known.
func ToolActivity(toolName string, input map[string]any) string {
	name := strings.TrimSpace(toolName)
	if name == "" {
		return ""
	}
	detail := ""
	switch strings.ToLower(name) {
	case "read", "edit", "write", "multiedit", "notebookedit":
		detail = baseName(str(input, "file_path", "filePath", "notebook_path", "path"))
	case "bash", "shell":
		detail = firstLine(str(input, "command", "cmd"))
	case "grep":
		detail = str(input, "pattern")
		if p := baseName(str(input, "path")); p != "" && detail != "" {
			detail += " in " + p
		}
	case "glob":
		detail = str(input, "pattern")
	case "webfetch":
		detail = str(input, "url")
	case "websearch":
		detail = str(input, "query")
	case "agent", "task":
		detail = str(input, "description")
	case "sendmessage":
		detail = str(input, "summary", "to")
	case "todowrite":
		detail = ""
	default:
		detail = str(input, "description", "file_path", "path", "pattern", "query", "command", "url")
		if strings.Contains(detail, "/") {
			detail = baseName(detail)
		}
	}
	detail = firstLine(detail)
	if detail == "" {
		return truncate(name, MaxActivityLen)
	}
	return truncate(name+": "+detail, MaxActivityLen)
}

func baseName(p string) string {
	p = strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if p == "" {
		return ""
	}
	return path.Base(p)
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i]) + " …"
	}
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, max int) string {
	s = hiddentoken.Hide(s) // half a token would have no format any more
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
