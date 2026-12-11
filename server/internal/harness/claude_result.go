// Turn boundary handling: `result` frames (usage, steer accounting, stdin close policy) and
// rate_limit_event quota windows.
package harness

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (t *claudeActiveTurn) handleRateLimitEvent(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var info struct {
		Status        string  `json:"status"`
		RateLimitType string  `json:"rateLimitType"`
		Utilization   float64 `json:"utilization"`
		ResetsAt      any     `json:"resetsAt"`
		Message       string  `json:"message"`
		RetryAfterMS  *int64  `json:"retryAfterMs"`
		Windows       []struct {
			Type        string  `json:"type"`
			Name        string  `json:"name"`
			Utilization float64 `json:"utilization"`
			UsedPercent float64 `json:"usedPercent"`
			ResetsAt    any     `json:"resetsAt"`
			Status      string  `json:"status"`
		} `json:"windows"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return
	}

	windows := make([]protocol.QuotaWindow, 0, 2)
	if len(info.Windows) > 0 {
		for _, w := range info.Windows {
			wid, label, mins := normalizeClaudeWindowType(firstNonEmpty(w.Type, w.Name))
			used := w.UsedPercent
			if used == 0 && w.Utilization > 0 {
				used = w.Utilization
				if used <= 1.0 {
					used *= 100.0
				}
			}
			used = clampPercent(used)
			windows = append(windows, protocol.QuotaWindow{
				ID:            wid,
				Label:         label,
				WindowMinutes: mins,
				UsedPercent:   used,
				LeftPercent:   clampPercent(100.0 - used),
				ResetsAt:      ParseResetTimestamp(w.ResetsAt),
				Status:        firstNonEmpty(w.Status, info.Status),
			})
		}
	} else if info.RateLimitType != "" || info.Utilization > 0 || info.Status != "" {
		wid, label, mins := normalizeClaudeWindowType(info.RateLimitType)
		used := info.Utilization
		if used > 0 && used <= 1.0 {
			used *= 100.0
		}
		used = clampPercent(used)
		windows = append(windows, protocol.QuotaWindow{
			ID:            wid,
			Label:         label,
			WindowMinutes: mins,
			UsedPercent:   used,
			LeftPercent:   clampPercent(100.0 - used),
			ResetsAt:      ParseResetTimestamp(info.ResetsAt),
			Status:        info.Status,
		})
	}

	if len(windows) == 0 && info.Message == "" {
		return
	}

	t.cb.emit(protocol.StreamEvent{
		Type:         "rate_limit_updated",
		TurnID:       t.req.TurnID,
		Provider:     "claude",
		TargetID:     t.req.TargetID,
		Windows:      windows,
		RetryAfterMS: info.RetryAfterMS,
		Message:      info.Message,
	})
}

func normalizeClaudeWindowType(raw string) (id, label string, mins *int) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "five") || lower == "5h" || strings.Contains(lower, "5_hour"):
		m := 300
		return "5h", "5h", &m
	case strings.Contains(lower, "seven") || lower == "7d" || strings.Contains(lower, "7_day") || strings.Contains(lower, "week"):
		m := 7 * 24 * 60
		return "7d", "7d", &m
	default:
		if lower == "" {
			m := 300
			return "5h", "5h", &m
		}
		return lower, raw, nil
	}
}

func (t *claudeActiveTurn) handleResult(
	subtype string,
	isError bool,
	resultField any,
	errs []string,
	totalCostUSD *float64,
	rawUsage json.RawMessage,
	rawModelUsage json.RawMessage,
	stopReason string,
	userMsgUUIDs []string,
	queuedTurnCount int,
) {
	usage := parseClaudeResultUsage(rawModelUsage, rawUsage, totalCostUSD)

	type consumedSteer struct {
		id          string
		mergedIDs   []string
		text        string
		attachments []protocol.TurnAttachment
	}
	var newlyConsumed []consumedSteer
	t.stateMu.Lock()
	if len(userMsgUUIDs) > 0 {
		for _, uid := range userMsgUUIDs {
			if st, ok := t.pendingSteers[uid]; ok && !st.cancelled {
				if !st.consumed {
					st.consumed = true
					var mids []string
					if len(st.mergedIDs) > 1 {
						mids = append([]string(nil), st.mergedIDs...)
					}
					if t.lastPendingSteerID == st.steerID {
						t.lastPendingSteerID = ""
					}
					newlyConsumed = append(newlyConsumed, consumedSteer{
						id:          st.steerID,
						mergedIDs:   mids,
						text:        st.text,
						attachments: st.attachments,
					})
				}
				st.completed = true
			}
		}
	} else {
		for _, st := range t.pendingSteers {
			if !st.cancelled && st.consumed {
				st.completed = true
			}
		}
	}
	hasUnconsumedSteer := queuedTurnCount > 0 || t.hasPendingSteerLocked()
	hasActiveTasks := t.hasActiveBackgroundTasksLocked()

	t.sawResult = true
	t.cancelIdleCloseLocked()
	if stopReason != "" {
		t.stopReason = stopReason
	} else if subtype != "" && t.stopReason == "" {
		t.stopReason = subtype
	}
	if usage != nil {
		if usage.ReasoningTokens == 0 && t.thinkingTokens > 0 {
			usage.ReasoningTokens = t.thinkingTokens
		}
		t.outcomeUsage = usage
	}
	if isError && t.mainInterrupted.Swap(false) {
		if hasActiveTasks {
			// Stopping the main turn while background subagents run emits an interrupted
			// intermediate result: keep the process, stdin, and subagents alive.
			isError = false
		} else {
			// User interrupted the turn and no background tasks remain: finish as a clean
			// cancellation rather than surfacing Claude's internal error_during_execution.
			t.cancelled.Store(true)
			isError = false
		}
	} else if !isError {
		t.mainInterrupted.Store(false)
		t.errCode = ""
		t.errMessage = ""
		t.syntheticAPIErrorCode = ""
		t.syntheticAPIErrorText = ""
	}
	if isError {
		switch {
		case len(errs) > 0:
			t.errMessage = strings.Join(errs, "; ")
		case resultField != nil && strings.TrimSpace(fmt.Sprint(resultField)) != "":
			t.errMessage = strings.TrimSpace(fmt.Sprint(resultField))
		case t.syntheticAPIErrorText != "":
			t.errMessage = t.syntheticAPIErrorText
		default:
			t.errMessage = "Claude turn failed"
		}
		t.errCode = classifyClaudeResultErrorCode(subtype, t.syntheticAPIErrorCode, t.errMessage)
	}
	t.stateMu.Unlock()

	for _, item := range newlyConsumed {
		t.cb.emit(protocol.StreamEvent{
			Type:           "turn_steered",
			TurnID:         t.req.TurnID,
			SteerID:        item.id,
			MergedSteerIDs: item.mergedIDs,
			Text:           item.text,
			SteerText:      item.text,
			Attachments:    item.attachments,
			TS:             nowRFC3339(),
		})
	}

	if usage != nil {
		t.cb.emit(protocol.StreamEvent{
			Type:               "turn_usage",
			TurnID:             t.req.TurnID,
			Usage:              usage,
			InputTokens:        &usage.InputTokens,
			OutputTokens:       &usage.OutputTokens,
			CacheReadTokens:    &usage.CacheReadTokens,
			CacheWriteTokens:   &usage.CacheWriteTokens,
			ReasoningTokens:    &usage.ReasoningTokens,
			TotalTokens:        &usage.TotalTokens,
			CostUSD:            &usage.CostUSD,
			ContextUsedPercent: usage.ContextUsedPercent,
			ContextWindow:      usage.ContextWindow,
		})
	}

	// Only close stdin after all queued steers AND background tasks have finished (or on error/cancel).
	// When Claude Code launches background subagents or shells, it emits an intermediate `result`
	// while waiting for `<task-notification>` wakeups; closing stdin early breaks all subsequent
	// mid-turn steers and control_responses (AskUserQuestion, approvals, ExitPlanMode).
	if (!hasUnconsumedSteer && !hasActiveTasks) || isError {
		t.closeStdin()
	}
	if hasActiveTasks && !isError {
		t.stateMu.Lock()
		n := t.countActiveBackgroundTasksLocked()
		t.waitingOn = n
		t.stateMu.Unlock()
		t.emitTurnWaiting(n)
	}
}

// classifyClaudeResultErrorCode derives a clean error code when Claude Code CLI emits a result
// with is_error=true. Claude CLI frequently sets subtype="success" even on API/auth errors
// (e.g. 401 unauthorized), so "success" and "" are never surfaced as error codes.
func classifyClaudeResultErrorCode(subtype, syntheticErrCode, errMessage string) string {
	if IsBypassPermissionsFailure(errMessage) {
		return BypassPermissionsErrorCode
	}
	sub := strings.TrimSpace(subtype)
	if sub != "" && !strings.EqualFold(sub, "success") {
		return sub
	}

	lowMsg := strings.ToLower(strings.TrimSpace(errMessage))
	if isContextLimitText(lowMsg) {
		return "context_length_exceeded"
	}

	switch synth := strings.ToLower(strings.TrimSpace(syntheticErrCode)); synth {
	case "authentication_failed", "authentication_error", "unauthorized":
		return "gateway_auth_error"
	case "billing_error":
		return "provider_billing_error"
	case "rate_limit", "rate_limit_error", "rate_limited":
		return "rate_limited"
	case "server_error", "overloaded_error", "api_error":
		return "provider_error"
	case "invalid_request", "invalid_request_error":
		return "llm_error"
	case "", "success", "unknown":
	default:
		return synth
	}

	switch {
	case isClaudeAuthErrorText(lowMsg):
		return "gateway_auth_error"
	case isClaudeRateLimitText(lowMsg):
		return "rate_limited"
	case isClaudeProviderErrorText(lowMsg):
		return "provider_error"
	default:
		return "llm_error"
	}
}

func isContextLimitText(low string) bool {
	return strings.Contains(low, "context_length_exceeded") ||
		strings.Contains(low, "context length exceeded") ||
		strings.Contains(low, "maximum context length") ||
		strings.Contains(low, "prompt is too long") ||
		strings.Contains(low, "input is too long") ||
		strings.Contains(low, "too many tokens") ||
		strings.Contains(low, "request_too_large") ||
		strings.Contains(low, "request too large")
}

func isClaudeAuthErrorText(low string) bool {
	return strings.Contains(low, "failed to authenticate") ||
		strings.Contains(low, "invalid api key") ||
		strings.Contains(low, "invalid_api_key") ||
		strings.Contains(low, "invalid x-api-key") ||
		strings.Contains(low, "missing api key") ||
		strings.Contains(low, "authentication_error") ||
		strings.Contains(low, "authentication failed") ||
		strings.Contains(low, "invalid or unknown token") ||
		strings.Contains(low, "oauth token") ||
		strings.Contains(low, "please run /login") ||
		strings.Contains(low, "401 unauthorized") ||
		strings.Contains(low, "api error: 401") ||
		strings.Contains(low, "status 401") ||
		strings.Contains(low, "status code 401") ||
		strings.Contains(low, "http 401") ||
		strings.Contains(low, "403 forbidden") ||
		strings.Contains(low, "api error: 403") ||
		strings.Contains(low, "status 403") ||
		strings.Contains(low, "status code 403") ||
		strings.Contains(low, "http 403") ||
		strings.Contains(low, "permission_error") ||
		strings.Contains(low, "unauthorized")
}

func isClaudeRateLimitText(low string) bool {
	return strings.Contains(low, "rate_limit") ||
		strings.Contains(low, "rate limit") ||
		strings.Contains(low, "too many requests") ||
		strings.Contains(low, "api error: 429") ||
		strings.Contains(low, "status 429") ||
		strings.Contains(low, "status code 429") ||
		strings.Contains(low, "http 429")
}

func isClaudeProviderErrorText(low string) bool {
	return strings.Contains(low, "api error:") ||
		strings.Contains(low, "overloaded") ||
		strings.Contains(low, "bad gateway") ||
		strings.Contains(low, "service unavailable") ||
		strings.Contains(low, "gateway timeout") ||
		strings.Contains(low, "internal server error") ||
		strings.Contains(low, "upstream_unavailable") ||
		strings.Contains(low, "upstream_error") ||
		strings.Contains(low, "route_unavailable") ||
		strings.Contains(low, "auth_unavailable") ||
		strings.Contains(low, "api error: 500") ||
		strings.Contains(low, "api error: 502") ||
		strings.Contains(low, "api error: 503") ||
		strings.Contains(low, "api error: 504") ||
		strings.Contains(low, "api error: 529") ||
		strings.Contains(low, "status 500") ||
		strings.Contains(low, "status 502") ||
		strings.Contains(low, "status 503") ||
		strings.Contains(low, "status 504") ||
		strings.Contains(low, "status 529") ||
		strings.Contains(low, "status code 500") ||
		strings.Contains(low, "status code 502") ||
		strings.Contains(low, "status code 503") ||
		strings.Contains(low, "status code 504") ||
		strings.Contains(low, "status code 529") ||
		strings.Contains(low, "connection error") ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "could not connect") ||
		strings.Contains(low, "unable to connect") ||
		strings.Contains(low, "econnrefused") ||
		strings.Contains(low, "econnreset") ||
		strings.Contains(low, "etimedout") ||
		strings.Contains(low, "dial tcp") ||
		strings.Contains(low, "fetch failed") ||
		strings.Contains(low, "request timed out") ||
		strings.Contains(low, "i/o timeout") ||
		strings.Contains(low, "socket hang up") ||
		strings.Contains(low, "network error") ||
		strings.Contains(low, "no such host")
}

// looksLikeDirectClaudeAPIError matches unmistakable non-streamed Claude CLI synthetic error
// templates (emitted immediately before a result frame with is_error=true).
func looksLikeDirectClaudeAPIError(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	return strings.HasPrefix(low, "failed to authenticate.") ||
		strings.HasPrefix(low, "failed to authenticate:") ||
		strings.HasPrefix(low, "api error:") ||
		strings.HasPrefix(low, "invalid api key") ||
		strings.HasPrefix(low, "credit balance is too low") ||
		strings.HasPrefix(low, "oauth token has expired")
}

// looksLikeClaudeAPIErrorText checks whether a synthetic `<synthetic>` assistant message
// represents an API/gateway/auth failure rather than a benign local CLI notice.
func looksLikeClaudeAPIErrorText(text string) bool {
	if looksLikeDirectClaudeAPIError(text) {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(text))
	return isClaudeAuthErrorText(low) ||
		isClaudeRateLimitText(low) ||
		isClaudeProviderErrorText(low) ||
		isContextLimitText(low) ||
		strings.Contains(low, "credit balance is too low") ||
		strings.Contains(low, "exceeded your current quota")
}

func parseClaudeResultUsage(rawModelUsage, rawUsage json.RawMessage, totalCostUSD *float64) *protocol.TurnUsage {
	var u protocol.TurnUsage
	hasAny := false

	if len(rawModelUsage) > 0 {
		var modelUsage map[string]struct {
			InputTokens              int64   `json:"inputTokens"`
			OutputTokens             int64   `json:"outputTokens"`
			CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
			CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
			CostUSD                  float64 `json:"costUSD"`
			ContextWindow            int     `json:"contextWindow"`
		}
		if json.Unmarshal(rawModelUsage, &modelUsage) == nil && len(modelUsage) > 0 {
			hasAny = true
			maxCtx := 0
			for _, mu := range modelUsage {
				u.InputTokens += mu.InputTokens
				u.OutputTokens += mu.OutputTokens
				u.CacheReadTokens += mu.CacheReadInputTokens
				u.CacheWriteTokens += mu.CacheCreationInputTokens
				u.CostUSD += mu.CostUSD
				if mu.ContextWindow > maxCtx {
					maxCtx = mu.ContextWindow
				}
			}
			if maxCtx > 0 {
				u.ContextWindow = &maxCtx
			}
		}
	}

	if len(rawUsage) > 0 {
		var flat struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			OutputTokensDetails      *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		}
		if json.Unmarshal(rawUsage, &flat) == nil {
			if !hasAny {
				hasAny = true
				u.InputTokens = flat.InputTokens
				u.OutputTokens = flat.OutputTokens
				u.CacheReadTokens = flat.CacheReadInputTokens
				u.CacheWriteTokens = flat.CacheCreationInputTokens
			}
			if flat.OutputTokensDetails != nil && flat.OutputTokensDetails.ThinkingTokens > 0 {
				hasAny = true
				u.ReasoningTokens = flat.OutputTokensDetails.ThinkingTokens
			}
		}
	}

	if totalCostUSD != nil && *totalCostUSD > 0 {
		hasAny = true
		u.CostUSD = *totalCostUSD
	}

	if !hasAny {
		return nil
	}

	u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	if u.ContextWindow != nil && *u.ContextWindow > 0 {
		ctxTokens := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
		pct := clampPercent(float64(ctxTokens) / float64(*u.ContextWindow) * 100.0)
		u.ContextUsedPercent = &pct
	}
	return &u
}
