package turn

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RetryLastTurn runs a failed turn again in its place: the same message, files and mode, with the thread's settings. Unlike
// EditTurn it never takes anything else away. It stops nothing, and it does nothing (db.ErrNotLastTurn,
// ErrTurnAlreadyActive, db.ErrTurnsHeld) once a newer turn or a waiting message is there, also one from another server, nor
// when the turn itself holds more than its message (db.ErrTurnHasMore): the old turn is removed in the transaction that
// stores the new one. So a page may ask for it by itself (TON-535).
func (c *Coordinator) RetryLastTurn(ctx context.Context, threadID, turnID, userID string, cause protocol.Cause) (protocol.TurnRecord, error) {
	old, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if old.ThreadID != threadID {
		return protocol.TurnRecord{}, ErrTurnNotFound
	}
	if old.Status != protocol.TurnStatusFailed || !old.Source.FromPerson() { // what an agent wrote never becomes a person's message
		return protocol.TurnRecord{}, db.ErrNotLastTurn
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if err := c.checkWorkstreamRewrite(ctx, thread, turnID, userID); err != nil {
		return protocol.TurnRecord{}, err
	}
	planMode := old.PlanMode
	input := StartTurnInput{Message: old.UserMessage, Attachments: append([]protocol.TurnAttachment(nil), old.Attachments...), PlanMode: &planMode,
		UserID: userID, Intent: old.Intent, ReplyTo: cloneTurnReplyRef(old.ReplyTo), replaces: &old}
	if old.TurnIndex > 1 && thread.HarnessSessionID != "" {
		input.PromptPrefix = "[Edited previous message]\n\n" // the agent may have read it already, as before an edit
	}
	unlock, err := lockThreadQueue(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	defer unlock()
	return c.StartTurn(ctx, threadID, input.CausedAs(cause.With(old.Cause())))
}
