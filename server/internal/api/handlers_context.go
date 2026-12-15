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
			if execTarget != nil {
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
	usage := s.estimateThreadContextUsage(ctx, thread)
	s.setCachedThreadContext(threadID, usage)
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) estimateThreadContextUsage(ctx context.Context, thread protocol.Thread) protocol.ThreadContextUsage {
	maxTokens := defaultContextLimit

	// Check catalog contextWindow for thread.ModelKey.
	if disc := s.getOrDiscover(ctx, "", "", false); disc != nil && thread.ModelKey != "" {
		for _, m := range disc.Models {
			if m.Key == thread.ModelKey && m.ContextWindow > 0 {
				maxTokens = int64(m.ContextWindow)
				break
			}
		}
	}

	var usedTokens int64
	if thread.LastUsage != nil {
		if thread.LastUsage.ContextWindow != nil && *thread.LastUsage.ContextWindow > 0 {
			maxTokens = int64(*thread.LastUsage.ContextWindow)
		}
		usedTokens = thread.LastUsage.InputTokens + thread.LastUsage.CacheReadTokens + thread.LastUsage.CacheWriteTokens
	} else {
		// Fall back to the latest turn_usage row if threads.last_usage isn't hydrated.
		if usages, err := s.db.ListTurnUsage(ctx, thread.ID); err == nil && len(usages) > 0 {
			last := usages[len(usages)-1]
			if last.ContextWindow != nil && *last.ContextWindow > 0 {
				maxTokens = int64(*last.ContextWindow)
			}
			usedTokens = last.InputTokens + last.CacheReadTokens + last.CacheWriteTokens
		}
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
	if maxTokens > 0 && usedTokens > 0 {
		pct = math.Round(float64(usedTokens)/float64(maxTokens)*10000) / 100
		if pct > 100 {
			pct = 100
		}
	}

	return protocol.ThreadContextUsage{
		ThreadID:   thread.ID,
		Harness:    thread.Harness,
		Source:     "estimate",
		UsedTokens: usedTokens,
		MaxTokens:  maxTokens,
		Percent:    pct,
		Categories: []protocol.ContextCategory{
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
		},
		Model:     thread.ModelKey,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
}
