package turn

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RewindTurn removes `turnID` and every subsequent turn (along with their blocks, events, tasks, and usage),
// optionally restores files on disk via harness checkpoints, prepares the harness session to resume/fork at
// the preceding turn, emits `thread_rewound`, and returns the rewound turn's userMessage for composer prefill.
func (c *Coordinator) RewindTurn(ctx context.Context, threadID, turnID string, restoreFiles bool) (protocol.RewindTurnResult, error) {
	if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return protocol.RewindTurnResult{}, ErrTurnAlreadyActive
	}
	// Atomically reserve the per-thread active slot so concurrent StartTurn / RewindTurn calls
	// cannot race with harness rewind RPCs or RewindTurnsFrom.
	rewindCtx, cancelRewind := context.WithCancel(ctx)
	placeholder := &managedTurn{
		threadID:  threadID,
		cancelCtx: cancelRewind,
		startedAt: time.Now(),
		done:      make(chan struct{}),
	}
	c.mu.Lock()
	if c.isRetiringLocked(threadID, "") {
		c.mu.Unlock()
		cancelRewind()
		return protocol.RewindTurnResult{}, ErrThreadRetiring
	}
	if _, exists := c.active[threadID]; exists {
		c.mu.Unlock()
		cancelRewind()
		return protocol.RewindTurnResult{}, ErrTurnAlreadyActive
	}
	c.active[threadID] = placeholder
	c.mu.Unlock()
	defer func() {
		cancelRewind()
		c.mu.Lock()
		if c.active[threadID] == placeholder {
			delete(c.active, threadID)
		}
		c.mu.Unlock()
		close(placeholder.done)
	}()

	thread, err := c.store.GetThread(rewindCtx, threadID)
	if err != nil {
		return protocol.RewindTurnResult{}, err
	}
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		c.mu.Lock()
		placeholder.parentThreadID = parentID
		retiring := c.isRetiringLocked(threadID, parentID)
		c.mu.Unlock()
		if retiring {
			return protocol.RewindTurnResult{}, ErrThreadRetiring
		}
	}
	if err := c.checkWorkstreamRewrite(rewindCtx, thread, turnID, SenderFrom(ctx)); err != nil {
		return protocol.RewindTurnResult{}, err
	}

	turns, err := c.store.ListTurns(rewindCtx, threadID)
	if err != nil {
		return protocol.RewindTurnResult{}, fmt.Errorf("list turns for rewind: %w", err)
	}
	targetIdx := -1
	for i := range turns {
		if turns[i].ID == turnID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return protocol.RewindTurnResult{}, ErrTurnNotFound
	}
	targetTurn := turns[targetIdx]
	removedCount := len(turns) - targetIdx
	if removedCount < 1 {
		removedCount = 1
	}
	fromTurnIndex := targetTurn.TurnIndex
	if fromTurnIndex <= 0 {
		fromTurnIndex = targetIdx + 1
	}

	// Find the last surviving turn before targetTurn (if any) to anchor session resume/fork.
	var prevTurn *protocol.TurnRecord
	if targetIdx > 0 {
		cp := turns[targetIdx-1]
		prevTurn = &cp
	}

	// Resolve target & route for optional harness rewind / file restoration.
	execTarget, effectiveCwd, turnReq := c.buildAuxTurnRequest(rewindCtx, thread)

	filesRestored := false
	nextSessionID := thread.HarnessSessionID
	nextResumeAt := ""

	switch thread.Harness {
	case protocol.HarnessClaudeCode:
		turnReq.ProviderSessionID = firstNonEmptyStr(targetTurn.HarnessSessionID, turnReq.ProviderSessionID) // the file that holds the turn
		if restoreFiles && execTarget != nil && thread.HarnessSessionID != "" && targetTurn.HarnessUserMessageID != "" {
			if ok, rwErr := harness.RewindClaudeFiles(rewindCtx, execTarget, turnReq, targetTurn.HarnessUserMessageID); rwErr == nil && ok {
				filesRestored = true
			}
		}
		if prevTurn == nil {
			// Rewinding to the very first turn starts a brand-new Claude session.
			nextSessionID = ""
			nextResumeAt = ""
		} else if prevTurn.HarnessAssistantMessageID != "" {
			// Next turn will pass `--resume <sid> --resume-session-at <asstUUID> --fork-session`
			// and persist the newly forked session ID.
			nextSessionID = firstNonEmptyStr(prevTurn.HarnessSessionID, thread.HarnessSessionID)
			nextResumeAt = prevTurn.HarnessAssistantMessageID
		} else if prevTurn.HarnessUserMessageID != "" {
			nextSessionID = firstNonEmptyStr(prevTurn.HarnessSessionID, thread.HarnessSessionID)
			nextResumeAt = prevTurn.HarnessUserMessageID
		} else {
			// Legacy turn without recorded message UUID: reset session so stale future context cannot leak.
			nextSessionID = ""
			nextResumeAt = ""
		}

	case protocol.HarnessCodex:
		if prevTurn == nil || execTarget == nil {
			if c.registry != nil && c.registry.Pool() != nil && thread.HarnessSessionID != "" {
				c.registry.Pool().Evict(harness.WarmSessionKey{
					Harness:   protocol.HarnessCodex,
					SessionID: thread.HarnessSessionID,
					TargetID:  thread.TargetID,
				})
			}
			nextSessionID = ""
		} else if thread.HarnessSessionID != "" {
			if newSID, ok := harness.RewindCodexThread(
				rewindCtx,
				c.registry.Pool(),
				execTarget,
				turnReq,
				targetTurn.HarnessUserMessageID,
				prevTurn.HarnessAssistantMessageID,
				removedCount,
			); ok {
				nextSessionID = newSID
			} else {
				// Unsupported on this Codex build: clear session so next turn starts fresh.
				nextSessionID = ""
			}
		}

	case protocol.HarnessOpenCode:
		if prevTurn == nil || execTarget == nil {
			if c.registry != nil && c.registry.Pool() != nil && thread.HarnessSessionID != "" {
				c.registry.Pool().Evict(harness.WarmSessionKey{
					Harness:   protocol.HarnessOpenCode,
					SessionID: thread.HarnessSessionID,
					TargetID:  thread.TargetID,
				})
			}
			nextSessionID = ""
		} else if thread.HarnessSessionID != "" {
			if !harness.RewindOpenCodeSession(rewindCtx, c.registry.Pool(), execTarget, turnReq) {
				nextSessionID = ""
			}
		}
	}
	_ = effectiveCwd

	removedIDs, err := c.store.RewindTurnsFrom(rewindCtx, threadID, fromTurnIndex, &nextSessionID, &nextResumeAt)
	if err != nil {
		return protocol.RewindTurnResult{}, fmt.Errorf("rewind turns from %d: %w", fromTurnIndex, err)
	}

	ev := protocol.StreamEvent{
		Type:           "thread_rewound",
		TurnID:         turnID,
		RemovedTurnIDs: removedIDs,
		FilesRestored:  &filesRestored,
		TS:             time.Now().UTC().Format(time.RFC3339Nano),
	}
	if rec, appErr := c.store.AppendEvent(ctx, threadID, "", ev.Type, ev); appErr == nil && c.broadcaster != nil {
		c.broadcaster.BroadcastThreadEvent(rec)
	}
	c.broadcastThreadSnapshot(ctx, threadID)

	c.cfgMu.RLock()
	onFin := c.onTurnFinished
	c.cfgMu.RUnlock()
	if onFin != nil {
		onFin(threadID)
	}

	var rewoundReplyTo *protocol.TurnReplyRef
	if targetTurn.ReplyTo != nil {
		removedSet := make(map[string]bool, len(removedIDs))
		for _, rid := range removedIDs {
			removedSet[rid] = true
		}
		if !removedSet[targetTurn.ReplyTo.TurnID] {
			rewoundReplyTo = cloneTurnReplyRef(targetTurn.ReplyTo)
		}
	}

	return protocol.RewindTurnResult{
		ThreadID:       threadID,
		TurnID:         turnID,
		RemovedTurnIDs: removedIDs,
		FilesRestored:  filesRestored,
		UserMessage:    targetTurn.UserMessage,
		Attachments:    RewoundAttachments(targetTurn.Attachments),
		PlanMode:       targetTurn.PlanMode,
		Intent:         targetTurn.Intent,
		ReplyTo:        rewoundReplyTo,
	}, nil
}

// RewoundAttachments returns a rewound message's attachments in the form the composer keeps and
// re-sends (TON-128). The turn row is gone after a rewind, so a compact
// /api/threads/{id}/attachments/{attId} URL no longer resolves: an uploaded image points at its
// blob (/api/attachments/{blobId}, still bound to the thread), an uploaded file keeps only its
// blobId, and an older inline image keeps its data URL. Skills are dropped: the composer finds
// them again in the text.
func RewoundAttachments(atts []protocol.TurnAttachment) []protocol.TurnAttachment {
	out := make([]protocol.TurnAttachment, 0, len(atts))
	for _, att := range atts {
		if strings.EqualFold(strings.TrimSpace(att.Kind), "skill") {
			continue
		}
		if blobID := strings.TrimSpace(att.BlobID); blobID != "" {
			if strings.EqualFold(strings.TrimSpace(att.Kind), "image") {
				att.DataURL = "/api/attachments/" + url.PathEscape(blobID)
			} else {
				att.DataURL = ""
			}
		}
		out = append(out, att)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// resolveEditAttachments hydrates attachment stubs (existing images/files kept from
// targetTurn without re-uploading their base64 payload) or preserves all prior attachments
// when the caller omitted the attachments field.
func resolveEditAttachments(
	prior []protocol.TurnAttachment,
	incoming []protocol.TurnAttachment,
	provided bool,
) []protocol.TurnAttachment {
	if !provided {
		if len(prior) == 0 {
			return nil
		}
		return append([]protocol.TurnAttachment(nil), prior...)
	}
	if len(incoming) == 0 {
		return nil
	}
	priorByID := make(map[string]protocol.TurnAttachment, len(prior))
	for _, p := range prior {
		if id := strings.TrimSpace(p.ID); id != "" {
			priorByID[id] = p
		}
	}
	resolved := make([]protocol.TurnAttachment, 0, len(incoming))
	for _, att := range incoming {
		// A kept attachment comes back as a stub (no bytes) or with the compact URL the
		// transcript showed: take its stored fields. The stored DataURL is inline base64 for
		// older turns, or the compact URL of an uploaded blob, which carries BlobID and is
		// hydrated from blobstore before the harness sees it (TON-87).
		keep := strings.TrimSpace(att.DataURL) == "" || harness.IsAttachmentURL(att.DataURL)
		if keep && strings.TrimSpace(att.ID) != "" {
			if prev, ok := priorByID[strings.TrimSpace(att.ID)]; ok {
				if att.Kind == "" {
					att.Kind = prev.Kind
				}
				if att.Name == "" {
					att.Name = prev.Name
				}
				if att.MimeType == "" {
					att.MimeType = prev.MimeType
				}
				if att.Path == "" {
					att.Path = prev.Path
				}
				if att.Size == nil && prev.Size != nil {
					sz := *prev.Size
					att.Size = &sz
				}
				if att.BlobID == "" {
					att.BlobID = prev.BlobID
				}
				att.DataURL = prev.DataURL
			}
		}
		resolved = append(resolved, att)
	}
	return resolved
}

// EditTurn rewinds a thread back to turnID (cancelling any active turn first),
// deletes turns/blocks/events from that turn's index onward, resets the session
// when editing the first turn (or notifies the resumed session for later turns),
// broadcasts thread.updated, and starts a new turn with newMessage.
func (c *Coordinator) EditTurn(
	ctx context.Context,
	threadID, turnID string,
	newMessage string,
	input StartTurnInput,
) (protocol.TurnRecord, error) {
	// 1. Validate the target turn and thread ownership before cancelling any active turn.
	targetTurn, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if targetTurn.ThreadID != threadID {
		return protocol.TurnRecord{}, ErrTurnNotFound
	}
	// Editing replaces the live turn: not another member's (TON-107).
	if err := c.checkTurnInput(threadID, input.UserID); err != nil {
		return protocol.TurnRecord{}, err
	}
	// A workstream's history is everyone's (TON-228): only your own latest messages.
	if th, err := c.store.GetThread(ctx, threadID); err == nil {
		if err := c.checkWorkstreamRewrite(ctx, th, turnID, input.UserID); err != nil {
			return protocol.TurnRecord{}, err
		}
	}

	// The Retry of an older page, and that of a failed checkout, send the same message through here. The new turn takes the
	// place of the old one, with what somebody added to it, or nothing happens (TON-551).
	sameAgain := input.sameAgain || !input.AttachmentsProvided && strings.TrimSpace(newMessage) == strings.TrimSpace(targetTurn.UserMessage)
	if sameAgain && canRunAgain(targetTurn) {
		input.Attachments = append([]protocol.TurnAttachment(nil), targetTurn.Attachments...)
		return c.retryByEdit(ctx, targetTurn, input)
	}

	resolvedAttachments := resolveEditAttachments(targetTurn.Attachments, input.Attachments, input.AttachmentsProvided)
	if strings.TrimSpace(newMessage) == "" && len(resolvedAttachments) == 0 {
		return protocol.TurnRecord{}, errors.New("message or attachments is required")
	}
	if err := harness.ValidateAttachments(resolvedAttachments); err != nil {
		return protocol.TurnRecord{}, err
	}
	input.Attachments = resolvedAttachments
	// The app's Retry sends the old message again through here, and what is left of it can come along in an edit too (TON-528).
	input = input.CausedAs(input.Cause().With(targetTurn.Cause()))

	// 2. Cancel any currently running turn and wait for it to settle cleanly.
	if c.IsTurnActive(threadID) {
		c.replacedByEdit(ctx, threadID)
		_ = c.CancelTurn(ctx, threadID)
		if err := c.WaitThreadIdle(ctx, threadID); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("wait for active turn cancel: %w", err)
		}
	}

	// 3. Delete turns, blocks, events, and usage from TurnIndex onward.
	fromIdx := targetTurn.TurnIndex
	if fromIdx <= 0 {
		fromIdx = 1
	}
	if err := c.store.DeleteTurnsFrom(ctx, threadID, fromIdx); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("delete turns from %d: %w", fromIdx, err)
	}

	// 4. Update session continuity: reset session on first turn, otherwise notify resumed session.
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if fromIdx <= 1 {
		thread.HarnessSessionID = ""
		if thread.Title == "" || thread.Title == "New Thread" || thread.Title == deriveThreadTitle(targetTurn.UserMessage) {
			thread.Title = deriveThreadTitle(newMessage)
		}
	} else if thread.HarnessSessionID != "" && input.PromptPrefix == "" {
		input.PromptPrefix = "[Edited previous message]\n\n"
	}
	thread.Status = protocol.ThreadStatusIdle
	if _, err := c.store.UpdateThread(ctx, thread); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("update thread before edited turn: %w", err)
	}

	// 5. Broadcast updated thread snapshot and launch the replacement turn.
	c.broadcastThreadSnapshot(ctx, threadID)

	if input.ReplyTo == nil && targetTurn.ReplyTo != nil {
		if ref, err := c.store.GetTurn(ctx, targetTurn.ReplyTo.TurnID); err == nil && ref.ThreadID == threadID {
			input.ReplyTo = cloneTurnReplyRef(targetTurn.ReplyTo)
		}
	}
	input.Message = newMessage
	res, err := c.StartOrHold(ctx, threadID, input)
	if err != nil || res.Turn == nil {
		return protocol.TurnRecord{}, err // stored: turns are held
	}
	return *res.Turn, nil
}
