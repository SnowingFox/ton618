package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// An agent has taken the turn's prompt once its own session holds it. Until then a Stop loses the message, so whoever sent
// it has to get it back (TON-635). Measured by stopping the real programs at each step:
//   - Claude Code 2.1.355: "queued" and "started" of command_lifecycle come before the message is in the session file,
//     "requesting" comes after.
//   - Codex 0.175 has it once it starts the item of the message.
//   - OpenCode 2.5 never says so. What it writes is a sign, and so is its answer to the prompt, also to one that was stopped or
//     that the model refused. A process that is ended right after the Stop has kept nothing.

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

// stopAnswerWait is how long a stopped OpenCode has to answer its prompt. It takes a few hundredths of a second.
const stopAnswerWait = 2 * time.Second

// askFirst sends the turn's prompt. After a Stop it still waits for the answer, which says that the session holds the prompt.
func (t *openCodeACPTurn) askFirst(prompt any) (json.RawMessage, error) {
	if err := t.turnCtx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.turnCtx))
	defer cancel()
	defer context.AfterFunc(t.turnCtx, func() { time.AfterFunc(stopAnswerWait, cancel) })()
	answer, err := t.conn.Call(ctx, "session/prompt", map[string]any{"sessionId": t.sessionID, "prompt": prompt})
	if err == nil || modelRefused(err) {
		t.cb.promptTaken()
	}
	return answer, err
}

// modelRefused: OpenCode 2.5 has kept the prompt and asked the model, which didn't take it or didn't know the key. A request that
// OpenCode itself can't use gets a code of JSON-RPC for that, and is not kept.
func modelRefused(err error) bool {
	var refused *rpcError
	if !errors.As(err, &refused) {
		return false
	}
	switch refused.Code {
	case -32700, -32600, -32601, -32602:
		return false
	}
	return true
}
