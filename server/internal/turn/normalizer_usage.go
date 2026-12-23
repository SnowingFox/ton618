package turn

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (n *Normalizer) persistUsage(ctx context.Context, ev protocol.StreamEvent) error {
	var u protocol.TurnUsage
	if ev.Usage != nil {
		u = *ev.Usage
	} else {
		if ev.InputTokens != nil {
			u.InputTokens = *ev.InputTokens
		}
		if ev.OutputTokens != nil {
			u.OutputTokens = *ev.OutputTokens
		}
		if ev.CacheReadTokens != nil {
			u.CacheReadTokens = *ev.CacheReadTokens
		}
		if ev.CacheWriteTokens != nil {
			u.CacheWriteTokens = *ev.CacheWriteTokens
		}
		if ev.ReasoningTokens != nil {
			u.ReasoningTokens = *ev.ReasoningTokens
		}
		if ev.TotalTokens != nil {
			u.TotalTokens = *ev.TotalTokens
		}
		if ev.CostUSD != nil {
			u.CostUSD = *ev.CostUSD
		}
		u.ContextUsedPercent = ev.ContextUsedPercent
		u.ContextUsedTokens = ev.ContextUsedTokens
		u.ContextWindow = ev.ContextWindow
	}
	u.TurnID = n.turnID
	u.ThreadID = n.threadID
	u.Provider = n.providerName()
	u.ModelKey = n.modelKey

	n.mu.Lock()
	uCopy := u
	n.lastUsage = &uCopy
	n.mu.Unlock()

	_, err := n.store.InsertTurnUsage(ctx, u)
	return err
}

func (n *Normalizer) persistUsageBaseline(ctx context.Context, snap *protocol.UsageSnapshot) {
	if snap == nil || strings.TrimSpace(snap.SessionID) == "" {
		return
	}
	bs, ok := n.store.(UsageBaselineStore)
	if !ok {
		return
	}
	n.mu.Lock()
	harnessID := n.harness
	n.mu.Unlock()
	if harnessID == "" {
		return
	}
	if err := bs.PutUsageBaseline(ctx, n.threadID, harnessID, snap.SessionID, *snap); err != nil {
		log.Printf("thread %s: persist usage baseline: %s", n.threadID, errkind.Of(err))
	}
}

func (n *Normalizer) persistLiveQuota(ctx context.Context, ev *protocol.StreamEvent) *protocol.QuotaStatus {
	if ev.Quota == nil && len(ev.Windows) == 0 {
		return nil
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var q protocol.QuotaStatus
	if ev.Quota != nil {
		q = *ev.Quota
	} else {
		prov := strings.TrimSpace(ev.Provider)
		if prov == "" {
			prov = n.providerName()
		}
		if prov == "" {
			prov = "unknown"
		}
		targetID := strings.TrimSpace(ev.TargetID)
		if targetID == "" {
			targetID = n.targetID
		}
		q = protocol.QuotaStatus{
			WorkspaceID:  n.workspaceID,
			TargetID:     targetID,
			NodeID:       n.nodeID,
			Provider:     prov,
			Source:       protocol.QuotaSourceLive,
			AuthState:    protocol.AuthStateSubscription,
			AccountLabel: "live",
			Windows:      ev.Windows,
			ProbedAt:     nowStr,
			UpdatedAt:    nowStr,
		}
	}
	if q.WorkspaceID == "" {
		q.WorkspaceID = n.workspaceID
	}
	if q.TargetID == "" {
		q.TargetID = n.targetID
	}
	if q.NodeID == "" {
		q.NodeID = n.nodeID
	}
	if q.Source == "" {
		q.Source = protocol.QuotaSourceLive
	}

	persisted, err := n.store.UpsertQuota(ctx, q)
	if err == nil {
		q = persisted
	}
	ev.Quota = &q
	if ev.Provider == "" {
		ev.Provider = q.Provider
	}
	if ev.TargetID == "" {
		ev.TargetID = q.TargetID
	}
	return &q
}
