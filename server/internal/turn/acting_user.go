package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A turn acts as one user (TurnActingUser): its model route, gateway turn token and personal
// MCP servers are that user's. Input another user types into the live turn (a steer, a queued
// send, an answer, a /btw side question) would run with those credentials, so it is refused
// with ErrTurnOwnerOnly while the turn runs (TON-107). Input with no user (crew updates,
// wakes, scheduled work) is the system's and is always accepted.

type senderKey struct{}

// steerIntentKey carries a send's TurnIntent into SteerTurnFrom when SendOrSteer turns it
// into a steer (TON-176), the same way WithSender carries the sender.
type steerIntentKey struct{}

// WithSteerIntent records the intent a steer was sent with ("" leaves ctx unchanged).
func WithSteerIntent(ctx context.Context, intent protocol.TurnIntent) context.Context {
	if intent == "" {
		return ctx
	}
	return context.WithValue(ctx, steerIntentKey{}, intent)
}

// SteerIntentFrom returns the TurnIntent recorded in ctx by WithSteerIntent.
func SteerIntentFrom(ctx context.Context) protocol.TurnIntent {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(steerIntentKey{}).(protocol.TurnIntent)
	return v
}

// WithSender records which user is sending input to the coordinator, for paths without a
// StartTurnInput (steer, answer, /btw, plan decisions). Without it the request's auth
// principal decides; with neither, the input is the system's.
func WithSender(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, senderKey{}, strings.TrimSpace(userID))
}

// onBehalfOf is ctx for model calls beside m, whose record is rec, a summary for example: they act for the turn's person
// and carry who caused the turn. Each call has the cause of its own moment, because input can join m between two of them.
func (m *managedTurn) onBehalfOf(ctx context.Context, rec protocol.TurnRecord) context.Context {
	return auth.WithCauseNow(WithSender(ctx, rec.UserID), func() protocol.Cause { return m.causeNow().Follows() })
}

// SenderFrom is the user sending input in ctx: WithSender, else the authenticated principal's
// user, else "" (the system).
func SenderFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(senderKey{}).(string); ok {
		return v
	}
	if p := auth.FromContext(ctx); p.Kind != auth.PrincipalAnonymous {
		return strings.TrimSpace(p.UserID)
	}
	return ""
}

// inputAllowed reports whether sender may add input to a turn acting as actingUser: the same
// user, the system (no sender), or a turn with no known user (single-user local mode).
func inputAllowed(actingUser, sender string) bool {
	actingUser, sender = strings.TrimSpace(actingUser), strings.TrimSpace(sender)
	return sender == "" || actingUser == "" || sender == actingUser
}

// checkTurnInput refuses input from sender to threadID's live turn when that turn acts as
// another user. No live turn on this server means nothing to refuse (callers start one).
func (c *Coordinator) checkTurnInput(threadID, sender string) error {
	c.mu.RLock()
	m := c.active[threadID]
	acting := ""
	if m != nil {
		acting = m.actingUser
	}
	c.mu.RUnlock()
	if m == nil || inputAllowed(acting, sender) {
		return nil
	}
	return ErrTurnOwnerOnly
}

// evictWarmForOtherUser closes a pooled Codex/OpenCode process for the thread's session when
// the previous turn on it acted as another user: that process was started with the other
// user's route environment (base URL, key), and reusing it would run this turn on it.
func (c *Coordinator) evictWarmForOtherUser(thread protocol.Thread, actingUser string) {
	c.warmMu.Lock()
	if c.warmUsers == nil {
		c.warmUsers = make(map[string]string)
	}
	prev, seen := c.warmUsers[thread.ID]
	c.warmUsers[thread.ID] = actingUser
	c.warmMu.Unlock()
	if !seen || prev == actingUser || c.registry == nil || strings.TrimSpace(thread.HarnessSessionID) == "" {
		return
	}
	pool := c.registry.Pool()
	if pool == nil {
		return
	}
	for _, h := range []protocol.HarnessID{protocol.HarnessCodex, protocol.HarnessOpenCode} {
		pool.Evict(harness.WarmSessionKey{Harness: h, SessionID: thread.HarnessSessionID, TargetID: thread.TargetID})
	}
}
