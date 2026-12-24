package api

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const (
	contextCacheTTL     = 30 * time.Second
	defaultContextLimit = int64(200000)
)

type contextCacheEntry struct {
	usage     protocol.ThreadContextUsage
	fetchedAt time.Time
}

// InvalidateThreadContextCache removes any cached context usage snapshot for threadID
// (invoked when a turn completes or a thread is rewound).
func (s *Server) InvalidateThreadContextCache(threadID string) {
	if s == nil || threadID == "" {
		return
	}
	s.ctxCacheMu.Lock()
	delete(s.ctxCache, threadID)
	s.ctxCacheMu.Unlock()
}

func (s *Server) getCachedThreadContext(threadID string) (protocol.ThreadContextUsage, bool) {
	s.ctxCacheMu.RLock()
	entry, ok := s.ctxCache[threadID]
	s.ctxCacheMu.RUnlock()
	if !ok || time.Since(entry.fetchedAt) >= contextCacheTTL {
		return protocol.ThreadContextUsage{}, false
	}
	return entry.usage, true
}

func (s *Server) setCachedThreadContext(threadID string, usage protocol.ThreadContextUsage) {
	s.ctxCacheMu.Lock()
	if s.ctxCache == nil {
		s.ctxCache = make(map[string]contextCacheEntry)
	}
	s.ctxCache[threadID] = contextCacheEntry{
		usage:     usage,
		fetchedAt: time.Now(),
	}
	s.ctxCacheMu.Unlock()
}

func (s *Server) handleGetThreadContext(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := r.Context()

	thread, ok := s.loadAccessibleThread(w, r, threadID)
	if !ok {
		return
	}

	// Do not read a peer or cached probe for another member's personal route.
	if _, foreign := s.foreignPersonalRoute(ctx, thread.WorkspaceID, s.callerUserID(r), thread.RouteID); foreign {
		usage := s.estimateThreadContextUsage(ctx, thread, s.callerUserID(r))
		usage.Model = ""
		writeJSON(w, http.StatusOK, usage)
		return
	}

	// Check cloud route eligibility before consulting the shared per-thread cache so a refused
	// cloud route (subscription, missing route, or another member's personal key) never serves
	// another caller's cached live probe or poisons the cache with an estimate.
	if s.cloudContextProbeRefused(ctx, r, thread) {
		writeJSON(w, http.StatusOK, s.estimateThreadContextUsage(ctx, thread, s.callerUserID(r)))
		return
	}

	if cached, ok := s.getCachedThreadContext(threadID); ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}

	// Claude Code: try live active turn in-band control_request first, else short-lived --resume --no-session-persistence probe.
	// The probe runs Claude on the thread's device, so a teammate of a personal device's owner
	// only gets the estimate (TON-120).
	if thread.Harness == protocol.HarnessClaudeCode && s.coordinator != nil && s.threadDeviceUsableBy(ctx, auth.FromContext(ctx), thread) {
		if active := s.coordinator.ActiveHarnessTurn(threadID); active != nil {
			if prov, ok := active.(harness.ContextUsageProvider); ok {
				if usage, err := prov.GetContextUsage(ctx); err == nil && usage != nil {
					if usage.Model == "" {
						usage.Model = thread.ModelKey
					}
					s.setCachedThreadContext(threadID, *usage)
					writeJSON(w, http.StatusOK, usage)
					return
				}
			}
		} else if usage, err := s.coordinator.GetPeerContextUsage(ctx, threadID); err == nil && usage != nil {
			if usage.Model == "" {
				usage.Model = thread.ModelKey
			}
			s.setCachedThreadContext(threadID, *usage)
			writeJSON(w, http.StatusOK, usage)
			return
		}

		if strings.TrimSpace(thread.HarnessSessionID) != "" {
			execTarget, _, turnReq := s.coordinator.BuildAuxTurnRequest(ctx, thread)
			if execTarget != nil && !turn.LacksMagpie(turnReq) {
				if usage, err := harness.QueryClaudeContextUsage(ctx, execTarget, turnReq); err == nil && usage != nil {
					if usage.Model == "" {
						usage.Model = thread.ModelKey
					}
					s.setCachedThreadContext(threadID, *usage)
					writeJSON(w, http.StatusOK, usage)
					return
				}
			}
		}
	}

	// Codex / OpenCode / fallback: derive estimate from last turn usage + catalog contextWindow (default 200k).
	usage := s.estimateThreadContextUsage(ctx, thread, s.callerUserID(r))
	s.setCachedThreadContext(threadID, usage)
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) cloudContextProbeRefused(ctx context.Context, r *http.Request, thread protocol.Thread) bool {
	isCloud := isCloudTargetID(thread.TargetID)
	if !isCloud && s.db != nil && strings.TrimSpace(thread.TargetID) != "" {
		if tgt, err := s.db.GetTarget(ctx, thread.TargetID); err == nil && tgt.Kind == protocol.TargetKindCloud {
			isCloud = true
		}
	}
	if !isCloud {
		return false
	}
	if provider.IsSubscriptionRouteID(thread.RouteID) {
		return true
	}
	actor := turn.TurnActingUser(thread, s.callerUserID(r))
	ri := s.ResolveModelRouteForUser(ctx, thread.WorkspaceID, actor, thread.RouteID, thread.ModelKey)
	if ri.ForeignPersonal || provider.IsSubscriptionRouteID(ri.Meta.RouteID) {
		return true
	}
	switch ri.RouteKind {
	case protocol.RouteKindBYOK, protocol.RouteKindMagpie, protocol.RouteKindOfficial:
		return false
	default:
		return true
	}
}

func (s *Server) estimateThreadContextUsage(ctx context.Context, thread protocol.Thread, viewer string) protocol.ThreadContextUsage {
	maxTokens := defaultContextLimit

	// Check catalog contextWindow for thread.ModelKey.
	if disc := s.getOrDiscoverForCaller(ctx, thread.WorkspaceID, viewer, "", "", false); disc != nil && thread.ModelKey != "" {
		for _, m := range disc.Models {
			if m.Key == thread.ModelKey && m.ContextWindow > 0 {
				maxTokens = int64(m.ContextWindow)
				break
			}
		}
	}

	last := thread.LastUsage
	if last == nil {
		// Fall back to the latest turn_usage row if threads.last_usage isn't hydrated.
		if usages, err := s.db.ListTurnUsage(ctx, thread.ID); err == nil && len(usages) > 0 {
			last = &usages[len(usages)-1]
		}
	}
	usedTokens, known := int64(0), true
	if last != nil {
		if last.ContextWindow != nil && *last.ContextWindow > 0 {
			maxTokens = int64(*last.ContextWindow)
		}
		usedTokens, known = latestPromptTokens(last)
	}
	return contextEstimate(thread, usedTokens, maxTokens, known)
}

// latestPromptTokens is how many tokens were in the context window after the latest model request
// the usage row covers: the stored prompt size, else the stored percent × the window it was
// measured against (rows from before context_used_tokens existed). known is false when the row has
// neither (old Claude rows, Codex exec, OpenCode builds without usage_update).
//
// Never the row's input/cache counters (TON-159): they are summed over every request in the turn,
// and each request re-reads the whole conversation, so a long turn reports millions of tokens on a
// 258K window.
func latestPromptTokens(u *protocol.TurnUsage) (int64, bool) {
	if u.ContextUsedTokens != nil && *u.ContextUsedTokens > 0 {
		return *u.ContextUsedTokens, true
	}
	if u.ContextUsedPercent != nil && u.ContextWindow != nil && *u.ContextWindow > 0 {
		return int64(math.Round(*u.ContextUsedPercent / 100 * float64(*u.ContextWindow))), true
	}
	return 0, false
}

// contextEstimate builds the estimate payload. An unknown reading reports maxTokens 0, which the
// composer reads as "no context data" and hides the ring, rather than guessing a number.
func contextEstimate(thread protocol.Thread, usedTokens, maxTokens int64, known bool) protocol.ThreadContextUsage {
	out := protocol.ThreadContextUsage{
		ThreadID:   thread.ID,
		Harness:    thread.Harness,
		Source:     "estimate",
		Categories: []protocol.ContextCategory{},
		Model:      thread.ModelKey,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}
	if !known {
		return out
	}
	if maxTokens <= 0 {
		maxTokens = defaultContextLimit
	}
	if usedTokens < 0 {
		usedTokens = 0
	}
	freeTokens := maxTokens - usedTokens
	if freeTokens < 0 {
		freeTokens = 0
	}
	pct := 0.0
	if usedTokens > 0 {
		pct = math.Round(float64(usedTokens)/float64(maxTokens)*10000) / 100
		if pct > 100 {
			pct = 100
		}
	}
	out.UsedTokens = usedTokens
	out.MaxTokens = maxTokens
	out.Percent = pct
	out.Categories = []protocol.ContextCategory{
		{
			ID:     "messages",
			Label:  "Conversation",
			Tokens: usedTokens,
			Kind:   protocol.ContextCategoryUsed,
		},
		{
			ID:     "free_space",
			Label:  "Free space",
			Tokens: freeTokens,
			Kind:   protocol.ContextCategoryFree,
		},
	}
	return out
}
