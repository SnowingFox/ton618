package turn

// Pre-turn compaction (TON-329): before a Claude Code turn resumes a session, ask Claude Code
// how full the session is (its own count of the local transcript, independent of what the model
// route reports) and compact it first when it is at or above harness.PreTurnCompactPercent.
// Routes that under-report usage otherwise keep Claude Code's own auto-compaction from ever
// firing, and every request carries the whole transcript past the model's window.

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// preTurnCompactProbeTimeout bounds the fill check. Claude Code answers get_context_usage from
// the local transcript without calling the model (well under a second for a 600 MB session).
const preTurnCompactProbeTimeout = 30 * time.Second

// PreTurnCompactor checks a Claude Code session's fill and compacts it. Tests replace it.
type PreTurnCompactor struct {
	Usage   func(ctx context.Context, execTarget target.ExecutionTarget, req harness.TurnRequest) (*protocol.ThreadContextUsage, error)
	Compact func(ctx context.Context, execTarget target.ExecutionTarget, req harness.TurnRequest) (*harness.ClaudeCompactResult, error)
	// NewFile gives a long session another file to go on in, "" = none.
	NewFile func(ctx context.Context, execTarget target.ExecutionTarget, req harness.TurnRequest) (string, error)
}

var (
	preTurnCompactorMu sync.RWMutex
	preTurnCompactor   = PreTurnCompactor{
		Usage:   harness.QueryClaudeContextUsage,
		Compact: harness.CompactClaudeSession,
		NewFile: harness.GoOnInNewFile,
	}
)

// SetPreTurnCompactorForTest swaps the fill check and compaction, and returns the restore func.
func SetPreTurnCompactorForTest(p PreTurnCompactor) func() {
	preTurnCompactorMu.Lock()
	old := preTurnCompactor
	preTurnCompactor = p
	preTurnCompactorMu.Unlock()
	return func() {
		preTurnCompactorMu.Lock()
		preTurnCompactor = old
		preTurnCompactorMu.Unlock()
	}
}

// shortenSession lets a long session that was compacted go on in a new file, with what still counts. When that can't be, the turn
// goes on in the old one.
func (c *Coordinator) shortenSession(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req *harness.TurnRequest) {
	look := currentPreTurnCompactor().NewFile
	if look == nil || thread.Harness != protocol.HarnessClaudeCode || req.ReadOnly {
		return
	}
	next, err := look(ctx, execTarget, *req)
	if err != nil {
		log.Printf("thread %s: its session goes on in the old file: %s", thread.ID, errkind.Of(err))
	} else if next != "" {
		req.ForkSession, req.ForkInto = true, next
		log.Printf("thread %s: its session %s goes on in a new file as %s", thread.ID, req.ProviderSessionID, next)
	}
}

// nameOldSession: the turns up to now are in the old file. A rewind to one of them needs that.
func (c *Coordinator) nameOldSession(m *managedTurn, h protocol.HarnessID, sessionID string) {
	if s, ok := c.store.(longThreadStore); ok {
		c.keepTrying(m, "which file holds the turns before it", func(ctx context.Context) error { return s.NameSession(ctx, m.threadID, h, sessionID) })
	}
}

func currentPreTurnCompactor() PreTurnCompactor {
	preTurnCompactorMu.RLock()
	defer preTurnCompactorMu.RUnlock()
	return preTurnCompactor
}

// compactBeforeTurn compacts the session req resumes when Claude Code counts it at or above the
// threshold. The transcript shows a quiet "Compacting context" line while it runs. Any failure
// leaves the turn to start as before: this never blocks a turn.
func (c *Coordinator) compactBeforeTurn(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, turnID, message string, norm *Normalizer, res *turnResources) {
	if thread.Harness != protocol.HarnessClaudeCode || execTarget == nil {
		return
	}
	if strings.TrimSpace(req.ProviderSessionID) == "" || req.ForkSession || strings.TrimSpace(req.ResumeSessionAt) != "" {
		return
	}
	if harness.IsSlashCommand(message) {
		// The turn is itself a slash command (/compact from the menu, /clear): leave it alone.
		return
	}
	p := currentPreTurnCompactor()
	if p.Usage == nil || p.Compact == nil {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, preTurnCompactProbeTimeout)
	usage, err := p.Usage(probeCtx, execTarget, req)
	cancel()
	if err != nil || usage == nil || !harness.ShouldPreTurnCompact(usage.UsedTokens, usage.MaxTokens, usage.Percent) {
		return
	}

	callID := "precompact-" + turnID
	started := time.Now()
	emit := func(ev protocol.StreamEvent) {
		if norm != nil {
			_, _ = norm.Emit(context.Background(), ev)
		}
	}
	emit(protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID, ToolName: "compact",
		Input: map[string]any{
			"trigger":    "before_turn",
			"usedTokens": usage.UsedTokens,
			"maxTokens":  usage.MaxTokens,
		},
		StartedAt: started.UTC().Format(time.RFC3339Nano),
	})
	result, cerr := p.Compact(ctx, execTarget, req)
	done := protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID, ToolName: "compact",
		Status: string(protocol.ToolCallCompleted), CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	switch {
	case cerr != nil && ctx.Err() != nil:
		done.Status = string(protocol.ToolCallCancelled)
	case cerr != nil:
		done.Status = string(protocol.ToolCallError)
		done.Error = cerr.Error()
	case result != nil && result.PreTokens > 0:
		done.Output = map[string]any{"preTokens": result.PreTokens, "postTokens": result.PostTokens}
	}
	emit(done)
	attrs := map[string]any{"usedTokens": usage.UsedTokens, "maxTokens": usage.MaxTokens}
	if result != nil {
		attrs["preTokens"] = result.PreTokens
		attrs["postTokens"] = result.PostTokens
	}
	res.addSpan("harness.precompact", started, cerr, attrs)
}
