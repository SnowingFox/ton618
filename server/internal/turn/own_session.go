package turn

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// The conversation is in ton618's own log. The session of an agent is a cache of it that holds the thread up to one turn
// (TON-635). A thread that goes back to an agent goes on in that one's session and is told only the turns since, instead of
// starting anew with an abridged copy of everything.

// agentSessionStore is the optional Store extension (satisfied by *db.DB) that knows the session of each agent of a thread.
type agentSessionStore interface {
	AgentSession(ctx context.Context, threadID string, harness protocol.HarnessID) (*db.AgentSession, error)
	SessionCopied(ctx context.Context, threadID string, harness protocol.HarnessID, key string) error
	TurnsBetween(ctx context.Context, threadID string, after, before, limit int) ([]protocol.TurnRecord, error)
	ListBlocksForTurn(ctx context.Context, threadID, turnID string) ([]protocol.ChatBlock, error)
}

// maxMissedTurns: with more turns since, the thread starts a new session with the whole conversation.
const maxMissedTurns = 200

// goOnInOwnSession makes the turn resume the session that its agent has in the thread from before, and returns what the agent
// missed, for the start of its prompt. When there is none that can be resumed, req and thread stay as they are.
func (c *Coordinator) goOnInOwnSession(ctx context.Context, thread *protocol.Thread, execTarget target.ExecutionTarget, req *harness.TurnRequest, turnRecord protocol.TurnRecord, m *managedTurn, norm *Normalizer) string {
	st, ok := c.store.(agentSessionStore)
	if !ok || execTarget == nil {
		return ""
	}
	s, err := st.AgentSession(ctx, thread.ID, thread.Harness)
	if err != nil {
		log.Printf("thread %s: the session of its agent can't be looked up: %s", thread.ID, errkind.Of(err))
	}
	// Claude Code reports what the whole session has used. Without the total from before, all of it would count for this turn.
	if s == nil || thread.Harness == protocol.HarnessClaudeCode && (s.Usage == nil || s.Usage.SessionID != s.SessionID) {
		return ""
	}
	since, n, ok := c.missedSince(ctx, st, *thread, *s, turnRecord, req.RouteMeta.ContextWindow)
	if !ok || since != "" && harness.IsSlashCommand(turnRecord.UserMessage) { // a command stands alone in its prompt
		return ""
	}
	gone := m.newDisk && s.TargetID == thread.TargetID
	switch {
	case !gone && isHere(*thread, *s, *req) && c.newestFileHere(ctx, *thread, *s, execTarget, *req):
	case !gone && !isHere(*thread, *s, *req) && harness.SessionMoveSupported(thread.Harness) && c.moveSessionFile(ctx, *thread, s.SessionOrigin, execTarget, *req, turnRecord.ID, turnRecord.UserID, norm):
	case c.restoreCopy(ctx, *thread, *s, execTarget, *req):
	default:
		m.noSession = true
		return ""
	}
	thread.HarnessSessionID, thread.ResumeSessionAt = s.SessionID, ""
	req.ProviderSessionID, req.ResumeSessionAt, req.ForkSession = s.SessionID, "", false
	req.UsageBaseline = s.Usage
	if since != "" {
		emitCarryoverStatus(ctx, norm, turnRecord.ID, map[string]any{"mode": protocol.CarryoverModeCaughtUp, "turns": n, "tokens": estimateTokens(since)})
	}
	return since
}

// isHere: the turn's agent looks for sessions where it left s.
func isHere(thread protocol.Thread, s db.AgentSession, req harness.TurnRequest) bool {
	return s.TargetID == thread.TargetID && s.ConfigDir == harnessConfigDir(thread.Harness, req.ExtraEnv)
}

// newestFileHere: resuming s in req's folder, on the computer where it was last used, the agent gets all of it. In another folder
// it could find a file from an earlier time there.
func (c *Coordinator) newestFileHere(ctx context.Context, thread protocol.Thread, s db.AgentSession, execTarget target.ExecutionTarget, req harness.TurnRequest) bool {
	if s.Cwd == req.Cwd {
		return true
	}
	if !harness.SessionMoveSupported(thread.Harness) {
		return false
	}
	err := harness.OneSessionFile(ctx, execTarget, s.SessionOrigin)
	if err == nil || errors.Is(err, harness.ErrSessionFileNotFound) { // the agent says that it has none, and gets the conversation then
		return true
	}
	log.Printf("thread %s: its agent's session can't go on in another folder: %s", thread.ID, errkind.Of(err))
	return false
}

// checkOwnFile looks at the session that the thread is about to resume. Where the agent could find an older file of it, the thread
// gives it up and starts a new one with the conversation from the log.
func (c *Coordinator) checkOwnFile(ctx context.Context, thread *protocol.Thread, execTarget target.ExecutionTarget, req *harness.TurnRequest, m *managedTurn) {
	st, ok := c.store.(agentSessionStore)
	if !ok || execTarget == nil || m.newDisk || !harness.SessionMoveSupported(thread.Harness) {
		return
	}
	s, err := st.AgentSession(ctx, thread.ID, thread.Harness)
	if err != nil || s == nil || s.SessionID != strings.TrimSpace(thread.HarnessSessionID) || !isHere(*thread, *s, *req) || c.newestFileHere(ctx, *thread, *s, execTarget, *req) {
		return
	}
	thread.HarnessSessionID, thread.ResumeSessionAt = "", ""
	req.ProviderSessionID, req.ResumeSessionAt, req.ForkSession = "", "", false
	m.noSession = true
}

// missedSince renders the turns after the last one that the session holds. ok is false when the session can't go on with that:
// it is behind its own agent (an older server ran turns with it), or too much happened since.
func (c *Coordinator) missedSince(ctx context.Context, st agentSessionStore, thread protocol.Thread, s db.AgentSession, now protocol.TurnRecord, window int) (text string, n int, ok bool) {
	turns, err := st.TurnsBetween(ctx, thread.ID, s.LastTurnIndex, now.TurnIndex, maxMissedTurns+1)
	if err != nil || len(turns) > maxMissedTurns {
		return "", 0, false
	}
	turns = readTurns(turns, "")
	var blocks []protocol.ChatBlock
	for _, t := range turns {
		if t.Harness == thread.Harness {
			return "", 0, false
		}
		of, err := st.ListBlocksForTurn(ctx, thread.ID, t.ID)
		if err != nil {
			return "", 0, false
		}
		blocks = append(blocks, of...)
	}
	missed := renderCarryTurns(turns, blocks, now.ID)
	if len(missed) == 0 {
		return "", 0, true
	}
	tokens := 0
	var sb strings.Builder
	sb.WriteString("## Since your last turn here\n\nThis thread went on with another agent after your last turn. These turns are new to you, oldest first. " +
		"Tool results are abbreviated and attachments are listed by name: re-read files or re-run commands when you need the details, " +
		"and trust the current state of the workspace over this record when they differ.\n\n<missed_turns>\n")
	for _, t := range missed {
		tokens += t.tokens
		sb.WriteString(t.text + "\n")
	}
	if tokens > carryoverBudget(window) {
		return "", 0, false
	}
	sb.WriteString("</missed_turns>\n\nThe new message follows.\n\n")
	return sb.String(), len(missed), true
}
