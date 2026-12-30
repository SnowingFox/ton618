package harness

import "strings"

// An agent has taken the turn's prompt once its own session holds it. Until then a Stop loses the message, so whoever sent
// it has to get it back (TON-635). Measured with Claude Code 2.1.355, stopped at each step: "queued" and "started" of
// command_lifecycle come before the message is in the session file, "requesting" comes after. Codex 0.175 has it once it starts
// the item of the message, OpenCode 2.5 as soon as it has read the request, also when the stop follows at once.

// promptTaken tells the coordinator, which counts only the first call.
func (c Callbacks) promptTaken() {
	if c.OnPromptTaken != nil {
		c.OnPromptTaken()
	}
}

// notePromptRequested: Claude Code asks the model with these messages in its session.
func (t *claudeActiveTurn) notePromptRequested(status string, userMsgUUIDs []string) {
	if !strings.EqualFold(strings.TrimSpace(status), "requesting") {
		return
	}
	for _, uid := range userMsgUUIDs {
		if strings.TrimSpace(uid) == t.userMsgUUID {
			t.cb.promptTaken()
			return
		}
	}
}
