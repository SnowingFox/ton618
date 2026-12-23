package turn

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

// Normalizer turns raw harness StreamEvents into persisted, seq-stamped thread events,
// keeps the turn's ChatBlocks in memory and stores them with the event they reach (turnblocks),
// persists turn_usage & live subscription quotas, and broadcasts live frames via realtime.Hub.
type Normalizer struct {
	store       Store
	broadcaster Broadcaster
	threadID    string
	turnID      string
	targetID    string
	nodeID      string
	workspaceID string
	modelKey    string
	provider    string
	harness     string

	// emitMu keeps the turn's events in one order from the log to the blocks, the rows and the
	// subscribers. Held across database writes; take it before mu.
	emitMu    sync.Mutex
	lastSeq   int64
	unstored  int  // events since the blocks were last stored
	turnEnded bool // the turn's last event is in the blocks

	mu             sync.Mutex
	blocks         *turnblocks.State
	planProposed   bool
	waitingOnTasks int
	reconnecting   bool
	lastUsage      *protocol.TurnUsage
	finalText      strings.Builder
}

// NewNormalizer creates a per-turn Normalizer.
func NewNormalizer(
	store Store,
	broadcaster Broadcaster,
	thread protocol.Thread,
	turnID string,
	nodeID string,
	providerName string,
) *Normalizer {
	return &Normalizer{
		store:       store,
		broadcaster: broadcaster,
		threadID:    thread.ID,
		turnID:      turnID,
		targetID:    thread.TargetID,
		nodeID:      nodeID,
		workspaceID: thread.WorkspaceID,
		modelKey:    thread.ModelKey,
		provider:    providerName,
		harness:     string(thread.Harness),
		blocks:      turnblocks.New(thread.ID),
	}
}

// setProvider updates the provider name recorded on usage rows (known once the route resolves).
func (n *Normalizer) setProvider(provider string) {
	n.mu.Lock()
	n.provider = provider
	n.mu.Unlock()
}

func (n *Normalizer) providerName() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.provider
}

// WaitingOnTasks reports how many background tasks the idle main agent is currently waiting on.
func (n *Normalizer) WaitingOnTasks() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.waitingOnTasks
}

// Reconnecting reports whether the turn shows that it waits for its device.
func (n *Normalizer) Reconnecting() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.reconnecting
}

// HasVisibleOutput reports whether this turn has already emitted substantive assistant output
// (text, thinking, tool calls, tasks, or plans). Used to guard transparent fresh-session retries.
func (n *Normalizer) HasVisibleOutput() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	visible := false
	n.blocks.Each(func(blk *protocol.ChatBlock) bool {
		switch blk.Kind {
		case protocol.BlockKindToolCall:
			// Status lines are ton618's, not the harness's output (TON-141, TON-370).
			visible = blk.ToolName != protocol.CarryoverToolName && blk.ToolName != protocol.RuntimeCLIToolName
		case protocol.BlockKindText, protocol.BlockKindThinking,
			protocol.BlockKindTask, protocol.BlockKindPlan:
			visible = true
		}
		return !visible
	})
	return visible
}

// maxUnstoredEvents bounds how many events a thread read has to apply to a turn's stored blocks.
const maxUnstoredEvents = 256

// Emit persists ev in thread_events (assigning monotonic seq), updates the turn's blocks, stores
// them when one begins or ends, and broadcasts the event to thread WS subscribers.
func (n *Normalizer) Emit(ctx context.Context, ev protocol.StreamEvent) (protocol.ThreadEventRecord, error) {
	if ev.TurnID == "" {
		ev.TurnID = n.turnID
	}

	// Enrich rate_limit_updated before persisting & broadcasting so clients see full QuotaStatus.
	var updatedQuota *protocol.QuotaStatus
	if ev.Type == "rate_limit_updated" {
		updatedQuota = n.persistLiveQuota(ctx, &ev)
	}

	// Persist TurnUsage when a turn_usage event arrives. The cumulative session snapshot is
	// server-internal: store it as the next turn's baseline and drop it from the event.
	if ev.Type == "turn_usage" {
		n.persistUsage(ctx, ev)
		n.persistUsageBaseline(ctx, ev.UsageSnapshot)
	}
	ev.UsageSnapshot = nil
	// TON-348: a GitHub token in tool output never reaches the transcript or other clients.
	redactEventGitHubTokens(&ev)

	// Ensure plan_proposed always carries a normalized Overview for floating plan trays.
	if ev.Type == "plan_proposed" && ev.Overview == "" && ev.Markdown != "" {
		ev.Overview = harness.ExtractPlanOverview(ev.Markdown)
	}

	n.emitMu.Lock()
	defer n.emitMu.Unlock()
	n.mu.Lock()
	switch ev.Type {
	case "turn_waiting":
		if ev.Reconnecting != nil {
			// The same event type, so a tab with an older web build keeps working: it reads
			// waitingOn and ignores the rest.
			n.reconnecting = *ev.Reconnecting
			count := n.waitingOnTasks
			ev.WaitingOn = &count
			break
		}
		if ev.WaitingOn != nil && *ev.WaitingOn > 0 {
			n.waitingOnTasks = *ev.WaitingOn
		} else {
			n.waitingOnTasks = 0
		}
	case "text_delta", "thinking_delta", "tool_call_started", "turn_steered",
		"turn_completed", "turn_failed", "turn_cancelled":
		n.waitingOnTasks = 0
	}
	if ev.Type == "turn_completed" || ev.Type == "turn_failed" || ev.Type == "turn_cancelled" {
		n.reconnecting = false
	}
	ev = n.blocks.AssignBlockID(ev)
	n.mu.Unlock()

	rec, err := n.store.AppendEvent(ctx, n.threadID, ev.TurnID, ev.Type, ev)
	if err != nil {
		return protocol.ThreadEventRecord{}, err
	}

	n.mu.Lock()
	switch ev.Type {
	case "text_delta":
		n.finalText.WriteString(rec.Event.Delta)
	case "plan_proposed":
		if ev.Status != string(protocol.PlanProceeding) {
			n.planProposed = true
		}
	case "turn_completed", "turn_failed", "turn_cancelled":
		n.turnEnded = true
	}
	saveNow := n.blocks.Apply(rec)
	n.mu.Unlock()
	first := n.lastSeq == 0
	n.lastSeq = rec.Seq
	n.unstored++
	// The first event too: from then on a read knows where to start in a long thread's log.
	if first || saveNow || n.turnEnded || n.unstored >= maxUnstoredEvents {
		n.storeBlocks(ctx)
	}

	if n.broadcaster != nil {
		n.broadcaster.BroadcastThreadEvent(rec)
		if updatedQuota != nil {
			n.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "quota.updated",
				TargetID: updatedQuota.TargetID,
				Provider: updatedQuota.Provider,
				Quota:    updatedQuota,
			})
		}
	}

	return rec, nil
}

// FlushDirty ends the text and thinking that still stream and stores what is not stored yet
// (called at turn completion/cancellation).
func (n *Normalizer) FlushDirty(ctx context.Context) {
	n.emitMu.Lock()
	defer n.emitMu.Unlock()
	n.mu.Lock()
	n.blocks.EndStreaming(time.Now().UTC().Format(time.RFC3339Nano))
	n.mu.Unlock()
	n.storeBlocks(ctx)
}

// storeBlocks stores every changed block together with the last event they contain. What fails to
// store stays changed, so the rows keep their older state and the next call stores it. Callers hold
// emitMu.
func (n *Normalizer) storeBlocks(ctx context.Context) {
	n.mu.Lock()
	changed := n.blocks.Changed()
	n.mu.Unlock()
	if n.unstored == 0 && len(changed) == 0 {
		return
	}
	if err := n.store.StoreTurnBlocks(ctx, n.turnID, changed, n.lastSeq, n.turnEnded); err != nil {
		log.Printf("turn %s: store transcript blocks: %s", n.turnID, errkind.Of(err))
		return
	}
	n.mu.Lock()
	n.blocks.MarkStored()
	n.mu.Unlock()
	n.unstored = 0
}

// PlanProposed reports whether this turn proposed a plan that waits for a person's review (a
// plan the agent carried on with by itself, status "proceeding", does not count).
func (n *Normalizer) PlanProposed() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.planProposed
}

// LastUsage returns the most recent TurnUsage seen during this turn.
func (n *Normalizer) LastUsage() *protocol.TurnUsage {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.lastUsage == nil {
		return nil
	}
	cp := *n.lastUsage
	return &cp
}

// AccumulatedText returns all text streamed via text_delta during this turn.
func (n *Normalizer) AccumulatedText() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.finalText.String()
}
