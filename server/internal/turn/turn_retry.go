package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RetryLastTurn runs a failed turn again in its place: the same message, files and mode, and every message that was added to
// it, in order (TON-551). input says who asks and with which settings. Unlike EditTurn it stops nothing, and it does nothing
// (db.ErrNotLastTurn, ErrTurnAlreadyActive, db.ErrTurnsHeld) once a newer turn is there, also one from another server: the
// old turn is removed in the transaction that stores the new one.
//
// dropWork: a person has clicked Retry. Else a page asks by itself (TON-535), and then it also does nothing when a message
// waits, or when the agent has worked in the turn (db.ErrTurnHasMore).
func (c *Coordinator) RetryLastTurn(ctx context.Context, threadID, turnID string, input StartTurnInput, dropWork bool) (protocol.TurnRecord, error) {
	old, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if old.ThreadID != threadID {
		return protocol.TurnRecord{}, ErrTurnNotFound
	}
	if !old.Source.FromPerson() { // what an agent wrote never becomes a person's message
		return protocol.TurnRecord{}, db.ErrNotLastTurn
	}
	input.Attachments = append([]protocol.TurnAttachment(nil), old.Attachments...)
	input.Intent, input.PlanMode = old.Intent, &old.PlanMode
	if old.Intent == protocol.TurnIntentReadWaiting && !input.CausedDirectly { // only a person reads now (TON-541)
		input.Intent = ""
	}
	return c.runAgain(ctx, old, input, dropWork)
}

// canRunAgain: the turn failed, or the server ended it.
func canRunAgain(t protocol.TurnRecord) bool {
	return t.Status == protocol.TurnStatusFailed || t.Status == protocol.TurnStatusCancelled && t.ErrorCode == ServerRestartedCode
}

func (c *Coordinator) runAgain(ctx context.Context, old protocol.TurnRecord, input StartTurnInput, dropWork bool) (protocol.TurnRecord, error) {
	if !canRunAgain(old) {
		return protocol.TurnRecord{}, db.ErrNotLastTurn
	}
	thread, err := c.store.GetThread(ctx, old.ThreadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if err := c.checkWorkstreamRewrite(ctx, thread, old.ID, input.UserID); err != nil {
		return protocol.TurnRecord{}, err
	}
	input = asRetry(thread, old, input)
	input.dropWork = dropWork
	if c.ActiveTurnID(old.ThreadID) == old.ID { // it has failed and is about to leave
		if err := c.WaitThreadIdle(ctx, old.ThreadID); err != nil {
			return protocol.TurnRecord{}, err
		}
	}
	unlock, err := lockThreadQueue(ctx, old.ThreadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	defer unlock()
	return c.StartTurn(ctx, old.ThreadID, input)
}

// retryByEdit is a person's Retry that came as an edit. While turns are held the message waits in the queue instead of the
// failed turn, unless something was added to that: then the turn stays, and Retry is there after the hold.
func (c *Coordinator) retryByEdit(ctx context.Context, old protocol.TurnRecord, input StartTurnInput) (protocol.TurnRecord, error) {
	rec, err := c.runAgain(ctx, old, input, true)
	if errors.Is(err, ErrTurnAlreadyActive) { // something newer runs
		return protocol.TurnRecord{}, db.ErrNotLastTurn
	}
	if !errors.Is(err, db.ErrTurnsHeld) {
		return rec, err
	}
	qs, ok := c.queueStore()
	if !ok {
		return protocol.TurnRecord{}, err
	}
	thread, gerr := c.store.GetThread(ctx, old.ThreadID)
	if gerr != nil {
		return protocol.TurnRecord{}, gerr
	}
	if _, err := c.enqueue(ctx, qs, thread, asRetry(thread, old, input), err); err != nil {
		return protocol.TurnRecord{}, err
	}
	c.broadcastThreadSnapshot(ctx, old.ThreadID)
	return protocol.TurnRecord{}, nil // stored
}

// asRetry is input as old's message, sent again in its place.
func asRetry(thread protocol.Thread, old protocol.TurnRecord, input StartTurnInput) StartTurnInput {
	input.Message, input.ReplyTo, input.replaces = old.UserMessage, cloneTurnReplyRef(old.ReplyTo), &old
	if input.PlanMode == nil {
		input.PlanMode = &old.PlanMode
	}
	if old.TurnIndex > 1 && thread.HarnessSessionID != "" {
		input.PromptPrefix = "[Edited previous message]\n\n" // the agent may have read it already, as before an edit
	}
	return input.CausedAs(input.Cause().With(old.Cause()))
}

// addedStore is the optional Store extension (satisfied by *db.DB) that knows what was added to a turn.
type addedStore interface {
	AddedMessages(ctx context.Context, threadID, turnID string) ([]protocol.ChatBlock, error)
}

func (c *Coordinator) addedTo(ctx context.Context, t protocol.TurnRecord) ([]protocol.ChatBlock, error) {
	st, ok := c.store.(addedStore)
	if !ok {
		return nil, nil
	}
	return st.AddedMessages(ctx, t.ThreadID, t.ID)
}

// takeAdded reads the messages that a retried turn has from the one before it, and shows them in it. They are stored with the
// turn already: when it fails before its agent has them, the next retry finds them again.
func (c *Coordinator) takeAdded(ctx context.Context, l turnLaunch) ([]pendingSend, error) {
	if l.input.replaces == nil {
		return nil, nil
	}
	added, err := c.addedTo(ctx, l.turnRecord)
	if err != nil {
		return nil, fmt.Errorf("read the messages that were added: %w", err)
	}
	sends := make([]pendingSend, len(added))
	for i, b := range added {
		files := append([]protocol.TurnAttachment(nil), b.Attachments...)
		for j := range files {
			if strings.EqualFold(files[j].Kind, "file") && strings.TrimSpace(files[j].BlobID) != "" {
				files[j].Path = "" // the copy for the last agent is gone, this one gets its own
			}
		}
		text := b.SteerText
		if text == "" {
			text = b.Text
		}
		sends[i] = pendingSend{steerID: b.SteerID, text: harness.MessageText(text), attachments: files, source: b.Source, person: b.FromPerson, intent: b.Intent, replyTo: b.ReplyTo}
		l.m.rememberSteerSource(b.SteerID, b.Source)
		_, _ = l.norm.Emit(context.WithoutCancel(ctx), protocol.StreamEvent{
			Type: "turn_steered", TurnID: l.turnRecord.ID, SteerID: b.SteerID, MergedSteerIDs: b.MergedSteerIDs, Text: text, SteerText: text,
			Attachments: files, Source: b.Source, FromPerson: b.FromPerson, Intent: b.Intent, ReplyTo: b.ReplyTo, TS: time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	return sends, nil
}
