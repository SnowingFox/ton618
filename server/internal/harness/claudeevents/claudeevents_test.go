package claudeevents

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParseTaskNotifications(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		want  []TaskNotification
		ended []bool
	}{
		{
			name: "restart replay with two task ids",
			text: "<task-notification>\n<task-id>a158df415d67ee954</task-id>\n<task-id>a9b35cf13ed3fe2fe</task-id>\n<status>stopped</status>\n" +
				"<summary>2 background agents didn't finish before the previous session ended: \"Explore git/worktree target flow\" (a158df415d67ee954), \"Explore Orca reference implementation\" (a9b35cf13ed3fe2fe).</summary>\n" +
				"<note>Resume any of them by sending a message to its id with SendMessage.</note>\n</task-notification>",
			want: []TaskNotification{{
				TaskIDs: []string{"a158df415d67ee954", "a9b35cf13ed3fe2fe"},
				Status:  "stopped",
				Summary: "2 background agents didn't finish before the previous session ended: \"Explore git/worktree target flow\" (a158df415d67ee954), \"Explore Orca reference implementation\" (a9b35cf13ed3fe2fe).",
				Titles: map[string]string{
					"a158df415d67ee954": "Explore git/worktree target flow",
					"a9b35cf13ed3fe2fe": "Explore Orca reference implementation",
				},
			}},
			ended: []bool{true},
		},
		{
			name: "single stopped agent after resume",
			text: "<task-notification>\n<task-id>a7e594d4710188539</task-id>\n<output-file>/tmp/a7e.output</output-file>\n<status>stopped</status>\n" +
				"<summary>Background agent \"Explore composer/btw/subagent UI\" didn't finish before the previous session ended</summary>\n</task-notification>",
			want: []TaskNotification{{
				TaskIDs:    []string{"a7e594d4710188539"},
				Status:     "stopped",
				OutputFile: "/tmp/a7e.output",
				Summary:    "Background agent \"Explore composer/btw/subagent UI\" didn't finish before the previous session ended",
				Titles:     map[string]string{"a7e594d4710188539": "Explore composer/btw/subagent UI"},
			}},
			ended: []bool{true},
		},
		{
			name: "completed agent with tool-use id and result",
			text: "<task-notification>\n<task-id>a198440a3c41516b2</task-id>\n<tool-use-id>toolu_01NK</tool-use-id>\n<status>completed</status>\n" +
				"<summary>Agent \"Explore CLI and captains\" finished</summary>\n<result>## Report\nAll good</result>\n" +
				"<usage><subagent_tokens>134583</subagent_tokens><tool_uses>39</tool_uses><duration_ms>263401</duration_ms></usage>\n</task-notification>",
			want: []TaskNotification{{
				TaskIDs:   []string{"a198440a3c41516b2"},
				ToolUseID: "toolu_01NK",
				Status:    "completed",
				Summary:   "Agent \"Explore CLI and captains\" finished",
				Result:    "## Report\nAll good",
				Titles:    map[string]string{"a198440a3c41516b2": "Explore CLI and captains"},
				Usage:     Usage{TotalTokens: 134583, ToolUses: 39, DurationMS: 263401},
			}},
			ended: []bool{false},
		},
		{
			name: "two blocks in one message, background shell",
			text: "<task-notification><task-id>bbdiq097y</task-id><status>completed</status><summary>Background command completed (exit code 0)</summary></task-notification>" +
				"text between<task-notification><task-id>x1</task-id><status>failed</status></task-notification>",
			want: []TaskNotification{
				{TaskIDs: []string{"bbdiq097y"}, Status: "completed", Summary: "Background command completed (exit code 0)"},
				{TaskIDs: []string{"x1"}, Status: "failed"},
			},
			ended: []bool{false, false},
		},
		{name: "no notification", text: "hello"},
		{name: "block without ids is skipped", text: "<task-notification><status>completed</status></task-notification>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseTaskNotifications(tc.text)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseTaskNotifications mismatch\n got: %#v\nwant: %#v", got, tc.want)
			}
			for i, n := range got {
				if n.PreviousSessionEnded() != tc.ended[i] {
					t.Fatalf("block %d PreviousSessionEnded=%v, want %v", i, n.PreviousSessionEnded(), tc.ended[i])
				}
			}
		})
	}
}

func TestParseAgentToolInput(t *testing.T) {
	got := ParseAgentToolInput(map[string]any{
		"description":       "Explore router",
		"prompt":            "  Read router.go\nand list endpoints",
		"subagent_type":     "Explore",
		"model":             "haiku",
		"run_in_background": true,
	})
	want := AgentLaunch{
		Description:     "Explore router",
		Prompt:          "  Read router.go\nand list endpoints",
		SubagentType:    "Explore",
		Model:           "haiku",
		RunInBackground: true,
	}
	if got != want {
		t.Fatalf("got %#v want %#v", got, want)
	}
	if (ParseAgentToolInput(map[string]any{}) != AgentLaunch{}) {
		t.Fatalf("empty input should parse to zero value")
	}
}

func TestParseAgentToolResult(t *testing.T) {
	cases := []struct {
		name          string
		toolUseResult string
		content       string
		want          AgentResult
		ok            bool
		completed     bool
	}{
		{
			name:          "background launch",
			toolUseResult: `{"isAsync":true,"status":"async_launched","agentId":"acb1c6d683045477b","description":"Onboarding","resolvedModel":"claude-opus-5-5","prompt":"You own ONLY..."}`,
			want:          AgentResult{AgentID: "acb1c6d683045477b", Status: "async_launched", Async: true, Model: "claude-opus-5-5"},
			ok:            true,
		},
		{
			name: "sync agent with usage",
			toolUseResult: `{"status":"completed","agentId":"ae33d91a3796f8c66","agentType":"general-purpose","content":[{"type":"text","text":"Removed presets."}],` +
				`"resolvedModel":"gemini","totalDurationMs":300948,"totalTokens":84401,"totalToolUseCount":42,` +
				`"usage":{"input_tokens":2302,"cache_creation_input_tokens":0,"cache_read_input_tokens":81073,"output_tokens":1026}}`,
			want: AgentResult{
				AgentID: "ae33d91a3796f8c66", Status: "completed", Text: "Removed presets.", Model: "gemini",
				Usage: Usage{InputTokens: 2302, OutputTokens: 1026, CacheReadTokens: 81073, TotalTokens: 84401, ToolUses: 42, DurationMS: 300948},
			},
			ok:        true,
			completed: true,
		},
		{
			name:    "text-only async launch",
			content: "Async agent launched successfully.\nagentId: a40f4f97f56f4633d (internal ID)",
			want:    AgentResult{AgentID: "a40f4f97f56f4633d", Status: "async_launched", Async: true},
			ok:      true,
		},
		{name: "plain text result is not an agent result", content: "Router analysis complete.", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseAgentToolResult(json.RawMessage(tc.toolUseResult), tc.content)
			if ok != tc.ok {
				t.Fatalf("ok=%v want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v\nwant %#v", got, tc.want)
			}
			if got.Completed() != tc.completed {
				t.Fatalf("Completed()=%v want %v", got.Completed(), tc.completed)
			}
		})
	}
	u := AgentResult{Usage: Usage{InputTokens: 10, OutputTokens: 5}}.Usage.TurnUsage()
	if u == nil || u.TotalTokens != 15 {
		t.Fatalf("TurnUsage should sum buckets when no explicit total: %+v", u)
	}
	if (Usage{ToolUses: 3}).TurnUsage() != nil {
		t.Fatalf("TurnUsage without tokens should be nil")
	}
}

func TestParseSendMessage(t *testing.T) {
	msg, ok := ParseSendMessageInput("SendMessage", map[string]any{"to": "a158df415d67ee954", "message": "Resume please", "summary": "Resume"})
	if !ok || msg != (SendMessage{To: "a158df415d67ee954", Message: "Resume please", Summary: "Resume"}) {
		t.Fatalf("unexpected SendMessage parse: %#v ok=%v", msg, ok)
	}
	if _, ok := ParseSendMessageInput("Bash", map[string]any{"to": "x"}); ok {
		t.Fatalf("non SendMessage tool must not parse")
	}
	if _, ok := ParseSendMessageInput("SendMessage", map[string]any{"message": "no recipient"}); ok {
		t.Fatalf("missing recipient must not parse")
	}
	if id := ParseSendMessageResult(nil, `{"success":true,"message":"Resuming agent a158df4","resumedAgentId":"a158df415d67ee954"}`); id != "a158df415d67ee954" {
		t.Fatalf("resumedAgentId from text: %q", id)
	}
	if id := ParseSendMessageResult(json.RawMessage(`{"resumedAgentId":"abc"}`), ""); id != "abc" {
		t.Fatalf("resumedAgentId from tool_use_result: %q", id)
	}
}

func TestParseSystemTaskEvent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want SystemTaskEvent
		ok   bool
	}{
		{
			name: "task_progress with usage",
			line: `{"type":"system","subtype":"task_progress","task_id":"a1","tool_use_id":"toolu_1","description":"Explore","subagent_type":"Explore","usage":{"total_tokens":1200,"tool_uses":7,"duration_ms":5300},"last_tool_name":"Grep","summary":"Searching"}`,
			want: SystemTaskEvent{Subtype: "task_progress", TaskID: "a1", ToolUseID: "toolu_1", Description: "Explore", SubagentType: "Explore",
				Summary: "Searching", LastToolName: "Grep", Usage: Usage{TotalTokens: 1200, ToolUses: 7, DurationMS: 5300}, HasUsage: true},
			ok: true,
		},
		{
			name: "task_started owned by subagent",
			line: `{"type":"system","subtype":"task_started","task_id":"b2","tool_use_id":"toolu_2","task_type":"local_bash","description":"Commit sidebar hover fix","owned_by_subagent":"a3010117dec381249","is_backgrounded":false}`,
			want: SystemTaskEvent{Subtype: "task_started", TaskID: "b2", ToolUseID: "toolu_2", TaskType: "local_bash", Description: "Commit sidebar hover fix",
				OwnedBySubagent: true, IsBackgrounded: boolPtr(false)},
			ok: true,
		},
		{
			name: "task_notification stopped",
			line: `{"type":"system","subtype":"task_notification","task_id":"a1","status":"stopped","summary":"x","usage":{"total_tokens":5,"tool_uses":1,"duration_ms":2}}`,
			want: SystemTaskEvent{Subtype: "task_notification", TaskID: "a1", Status: "stopped", Summary: "x", Usage: Usage{TotalTokens: 5, ToolUses: 1, DurationMS: 2}, HasUsage: true},
			ok:   true,
		},
		{name: "other subtype", line: `{"type":"system","subtype":"init"}`},
		{name: "garbage", line: `not json`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseSystemTaskEvent([]byte(tc.line))
			if ok != tc.ok {
				t.Fatalf("ok=%v want %v", ok, tc.ok)
			}
			if ok && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v\nwant %#v", got, tc.want)
			}
		})
	}
}

func TestParseEditToolResult(t *testing.T) {
	edit, ok := ParseEditToolResult(json.RawMessage(`{"filePath":"/repo/a.go","structuredPatch":[{"oldStart":3,"oldLines":2,"newStart":3,"newLines":3,"lines":[" ctx","-old","+new","+more"]}]}`))
	if !ok || edit.FilePath != "/repo/a.go" || edit.Additions != 2 || edit.Deletions != 1 || edit.Created {
		t.Fatalf("unexpected edit parse: %+v ok=%v", edit, ok)
	}
	if edit.Patch == "" {
		t.Fatalf("expected a unified patch")
	}
	write, ok := ParseEditToolResult(json.RawMessage(`{"type":"create","filePath":"/repo/new.go","content":"package x\n\nfunc A() {}\n"}`))
	if !ok || !write.Created || write.Additions != 3 || write.Deletions != 0 {
		t.Fatalf("unexpected write parse: %+v ok=%v", write, ok)
	}
	if _, ok := ParseEditToolResult(json.RawMessage(`{"stdout":"hi"}`)); ok {
		t.Fatalf("non-edit result must not parse")
	}
}

func TestToolActivity(t *testing.T) {
	cases := []struct {
		tool  string
		input map[string]any
		want  string
	}{
		{"Bash", map[string]any{"command": "grep -n foo server/x.go\nmore"}, "Bash: grep -n foo server/x.go …"},
		{"Read", map[string]any{"file_path": "/repo/server/internal/turn/coordinator.go"}, "Read: coordinator.go"},
		{"Edit", map[string]any{"file_path": "server/internal/turn/plan_mode.go"}, "Edit: plan_mode.go"},
		{"Grep", map[string]any{"pattern": "StartTurn", "path": "/repo/server"}, "Grep: StartTurn in server"},
		{"Agent", map[string]any{"description": "Build ton CLI"}, "Agent: Build ton CLI"},
		{"TodoWrite", map[string]any{"todos": []any{}}, "TodoWrite"},
		{"mcp__x__y", map[string]any{}, "mcp__x__y"},
		{"", nil, ""},
	}
	for _, tc := range cases {
		if got := ToolActivity(tc.tool, tc.input); got != tc.want {
			t.Errorf("ToolActivity(%q)=%q want %q", tc.tool, got, tc.want)
		}
	}
	long := ToolActivity("Bash", map[string]any{"command": string(make([]byte, 0)) + "echo " + repeat("x", 200)})
	if len([]rune(long)) != MaxActivityLen {
		t.Fatalf("expected activity capped at %d runes, got %d", MaxActivityLen, len([]rune(long)))
	}
}

func boolPtr(b bool) *bool { return &b }

func repeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
