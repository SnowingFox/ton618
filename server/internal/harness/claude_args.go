package harness

import "strings"

func buildClaudeArgs(req TurnRequest) []string {
	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--input-format", "stream-json",
		"--verbose",
		"--include-partial-messages",
		"--replay-user-messages",
		"--permission-prompt-tool", "stdio",
	}
	if sid := strings.TrimSpace(req.ProviderSessionID); sid != "" {
		args = append(args, "--resume", sid)
		if at := strings.TrimSpace(req.ResumeSessionAt); at != "" {
			args = append(args, "--resume-session-at", at)
		}
		if req.ForkSession {
			args = append(args, "--fork-session")
			if id := strings.TrimSpace(req.ForkInto); id != "" {
				args = append(args, "--session-id", id)
			}
		}
	}
	if model := EffectiveModelID(req); model != "" {
		args = append(args, "--model", model)
	}
	if req.Effort != "" {
		args = append(args, "--effort", string(req.Effort))
	}

	permMode := resolveClaudePermissionMode(req)
	args = append(args, "--permission-mode", permMode)
	if permMode == "bypassPermissions" {
		args = append(args, "--dangerously-skip-permissions")
	}

	for _, dir := range req.ExtraDirs {
		if dir = strings.TrimSpace(dir); dir != "" {
			args = append(args, "--add-dir", dir)
		}
	}

	if instr := strings.TrimSpace(req.SystemInstructions); instr != "" {
		args = append(args, "--append-system-prompt", instr)
	}
	return args
}

func resolveClaudePermissionMode(req TurnRequest) string {
	permMode := NormalizePermissionMode(req.PermissionMode)
	if req.Mode == "plan" || req.ReadOnly {
		return "plan"
	}
	if permMode == "plan" {
		return "bypassPermissions"
	}
	return permMode
}
