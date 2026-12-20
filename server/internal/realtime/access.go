package realtime

import (
	"context"
	"errors"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type viewOnlyKey struct{}

// WithViewOnly marks a `/ws/threads` upgrade as read-only: the connection receives events but
// thread commands (cancel, steer, approvals, answers, plan decisions) are refused. The API's
// WebSocket auth sets it for API keys without the threads scope.
func WithViewOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, viewOnlyKey{}, true)
}

func isViewOnly(ctx context.Context) bool {
	v, _ := ctx.Value(viewOnlyKey{}).(bool)
	return v
}

// IsViewOnly reports whether the WebSocket upgrade context was marked read-only by auth middleware
// (e.g. an API key without the threads scope, or a turn token).
func IsViewOnly(ctx context.Context) bool { return isViewOnly(ctx) }

type scopeKey struct{}

type wsScope struct {
	workspaceID string
	userID      string
}

// WithScope attaches an explicit workspace and user scope to a WebSocket upgrade request context.
// When not set, the Hub falls back to auth.FromContext(ctx).
func WithScope(ctx context.Context, workspaceID, userID string) context.Context {
	return context.WithValue(ctx, scopeKey{}, wsScope{
		workspaceID: strings.TrimSpace(workspaceID),
		userID:      strings.TrimSpace(userID),
	})
}

func scopeFromContext(ctx context.Context) wsScope {
	if s, ok := ctx.Value(scopeKey{}).(wsScope); ok {
		return s
	}
	p := auth.FromContext(ctx)
	return wsScope{
		workspaceID: strings.TrimSpace(p.WorkspaceID),
		userID:      strings.TrimSpace(p.UserID),
	}
}

type revalidatorKey struct{}

// WithRevalidator attaches the credential re-check of a WebSocket upgrade (see Revalidator).
// Without one, only the thread a socket watches is re-checked.
func WithRevalidator(ctx context.Context, fn Revalidator) context.Context {
	return context.WithValue(ctx, revalidatorKey{}, fn)
}

func revalidatorFromContext(ctx context.Context) Revalidator {
	fn, _ := ctx.Value(revalidatorKey{}).(Revalidator)
	return fn
}

// RevalidatorFromContext returns the periodic credential re-check attached by wsAuthMiddleware, if any.
func RevalidatorFromContext(ctx context.Context) Revalidator { return revalidatorFromContext(ctx) }

type credentialKey struct{}

// WithCredential tags a WebSocket upgrade with the credential it was opened with
// (APIKeyCredential / SessionCredential), so DisconnectCredential can close it when that
// credential is revoked.
func WithCredential(ctx context.Context, credential string) context.Context {
	return context.WithValue(ctx, credentialKey{}, strings.TrimSpace(credential))
}

func credentialFromContext(ctx context.Context) string {
	v, _ := ctx.Value(credentialKey{}).(string)
	return v
}

// CredentialFromContext returns the credential tag (API key or session chain) attached to a
// WebSocket upgrade context by wsAuthMiddleware, if any.
func CredentialFromContext(ctx context.Context) string { return credentialFromContext(ctx) }

// APIKeyCredential names the sockets opened with API key id (see WithCredential).
func APIKeyCredential(id string) string { return credentialID("key:", id) }

// SessionCredential names the sockets opened with sign-in session chain id (sessions.sid,
// which a rotation keeps; sessions.id for a session without one).
func SessionCredential(id string) string { return credentialID(sessionCredentialPrefix, id) }

const sessionCredentialPrefix = "session:"

func credentialID(prefix, id string) string {
	if id = strings.TrimSpace(id); id == "" {
		return ""
	}
	return prefix + id
}

func (h *Hub) authorizeThreadDevice(ctx context.Context, client *wsClient, threadID string) bool {
	h.mu.RLock()
	fn := h.threadDeviceAuth
	h.mu.RUnlock()
	if fn == nil || fn(ctx, client.workspaceID, client.userID, threadID) {
		return true
	}
	_ = client.sendJSON(protocol.WSServerMessage{
		Type:     "error",
		ThreadID: threadID,
		Code:     "personal_device",
		Message:  "This thread runs on a teammate's personal device. Only its owner can run it.",
	})
	return false
}

// authorizeThreadCommand checks a thread command: the caller must see the thread (else
// "forbidden", as for subscribe) and be allowed to change it (else "read_only").
func (h *Hub) authorizeThreadCommand(ctx context.Context, client *wsClient, threadID string) bool {
	if !h.authorizeThread(ctx, client, threadID) {
		return false
	}
	h.mu.RLock()
	fn := h.threadWrite
	h.mu.RUnlock()
	if fn == nil || fn(ctx, client.workspaceID, client.userID, threadID) {
		return true
	}
	_ = client.sendJSON(protocol.WSServerMessage{
		Type:     "error",
		ThreadID: threadID,
		Code:     "read_only",
		Message:  "you can view this thread but not change it; ask its owner for edit access",
	})
	return false
}

func (h *Hub) authorizeThread(ctx context.Context, client *wsClient, threadID string) bool {
	authFn := h.getThreadAuthorizer()
	if authFn == nil {
		return true
	}
	if authFn(ctx, client.workspaceID, client.userID, threadID) {
		return true
	}
	_ = client.sendJSON(protocol.WSServerMessage{
		Type:     "error",
		ThreadID: threadID,
		Code:     "forbidden",
		Message:  "thread not found",
	})
	return false
}

// DisconnectUser closes every socket userID holds in workspaceID (thread and workspace sockets),
// for example when they are removed from the workspace or their role changes: a socket
// authenticated before must not keep streaming the workspace's events (clients reconnect and
// are authorized afresh). It returns how many it closed.
func (h *Hub) DisconnectUser(workspaceID, userID string) int {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return 0
	}
	return h.disconnect(func(c *wsClient) bool {
		return c.workspaceID == workspaceID && c.userID == userID
	}, "workspace access changed")
}

// DisconnectCredential closes every socket opened with credential (APIKeyCredential,
// SessionCredential), e.g. when that API key is revoked or that session signs out (TON-124).
// It returns how many it closed.
func (h *Hub) DisconnectCredential(credential string) int {
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return 0
	}
	return h.disconnect(func(c *wsClient) bool { return c.credential == credential }, "credential revoked")
}

// DisconnectUserSessions closes every socket userID opened with a sign-in session, in any
// workspace, except those of keepCredential (SessionCredential of the session that stays):
// "sign out everywhere else" (TON-118, TON-124). API key and turn sockets are left alone.
func (h *Hub) DisconnectUserSessions(userID, keepCredential string) int {
	userID, keepCredential = strings.TrimSpace(userID), strings.TrimSpace(keepCredential)
	if userID == "" {
		return 0
	}
	return h.disconnect(func(c *wsClient) bool {
		return c.userID == userID && strings.HasPrefix(c.credential, sessionCredentialPrefix) && c.credential != keepCredential
	}, "signed out")
}

// disconnect closes the open sockets match selects with CloseAccessRevoked; their read loops
// then fail and unregister them.
func (h *Hub) disconnect(match func(*wsClient) bool, reason string) int {
	var drop []*wsClient
	h.mu.RLock()
	for c := range h.clients {
		if match(c) {
			drop = append(drop, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range drop {
		c.closeWithReason(CloseAccessRevoked, reason)
	}
	return len(drop)
}

// trackClient registers an open socket (false once the hub is closed); untrackClient forgets it.
func (h *Hub) trackClient(c *wsClient) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.clients[c] = struct{}{}
	return true
}

func (h *Hub) untrackClient(c *wsClient) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// attachAccess records what an upgrade was authorized with, for the re-checks while the socket
// stays open. Called before the pumps start.
func (h *Hub) attachAccess(ctx context.Context, client *wsClient) {
	client.authCtx = ctx
	client.revalidate = revalidatorFromContext(ctx)
	client.credential = credentialFromContext(ctx)
}

// watchAccess re-checks client's access every recheck interval until it closes: its credential
// (Revalidator) and the thread it watches (ThreadAuthorizer). A thread socket used to be
// authorized only on upgrade and subscribe, a workspace socket only on upgrade, so a removed
// member, a revoked key or a signed-out session kept receiving live events (TON-124).
func (h *Hub) watchAccess(client *wsClient) {
	every := h.recheckInterval()
	t := time.NewTimer(jittered(every))
	defer t.Stop()
	for {
		select {
		case <-client.done:
			return
		case <-t.C:
			switch h.checkCredential(client) {
			case accessRevoked:
				return
			case accessVerified:
				// Only with the database answering: a failed thread lookup must not unsubscribe
				// a viewer during an outage.
				h.recheckThread(client)
			}
			t.Reset(jittered(every))
		}
	}
}

// jittered spreads re-checks over ±10% of d, so the sockets that reconnect together after a
// deploy do not all hit the database at the same moment.
func jittered(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	return d - d/10 + rand.N(d/5+1)
}

type accessCheck int

const (
	accessVerified accessCheck = iota // still allowed (or nothing to re-check)
	accessUnknown                     // transient failure; keep the socket for now
	accessRevoked                     // the socket was closed
)

// recheckCredential is checkCredential for callers that only need to know whether the socket
// may go on.
func (h *Hub) recheckCredential(client *wsClient) bool {
	return h.checkCredential(client) != accessRevoked
}

// checkCredential runs client's Revalidator; it closes the socket when the access was revoked,
// or could not be verified maxRecheckFailures times in a row.
func (h *Hub) checkCredential(client *wsClient) accessCheck {
	if client.revalidate == nil {
		return accessVerified
	}
	ctx, cancel := context.WithTimeout(context.Background(), recheckTimeout)
	err := client.revalidate(ctx)
	cancel()
	switch {
	case err == nil:
		client.recheckFailures.Store(0)
		return accessVerified
	case errors.Is(err, ErrAccessRevoked):
		client.closeWithReason(CloseAccessRevoked, "access revoked")
		return accessRevoked
	default:
		if client.recheckFailures.Add(1) >= maxRecheckFailures {
			client.closeWithReason(websocket.CloseInternalServerErr, "could not verify access")
			return accessRevoked
		}
		return accessUnknown
	}
}

// recheckThread re-runs the thread authorizer for the thread client watches; when it may no
// longer see it (made private, moved or deleted), the socket stops receiving its events and is
// told with a "forbidden" error. The connection stays open (it may subscribe elsewhere).
func (h *Hub) recheckThread(client *wsClient) {
	authFn := h.getThreadAuthorizer()
	threadID := client.getThreadID()
	if authFn == nil || threadID == "" {
		return
	}
	base := client.authCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), recheckTimeout)
	allowed := authFn(ctx, client.workspaceID, client.userID, threadID)
	cancel()
	if allowed || !h.unsubscribeThreadIf(client, threadID) {
		return
	}
	_ = client.sendJSON(protocol.WSServerMessage{Type: "error", ThreadID: threadID, Code: "forbidden", Message: "thread not found"})
}

// unsubscribeThreadIf unsubscribes client from threadID only if that is still the thread it
// watches (the read loop may have switched it to another thread meanwhile).
func (h *Hub) unsubscribeThreadIf(client *wsClient, threadID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if client.getThreadID() != threadID {
		return false
	}
	if subs, ok := h.threadClients[threadID]; ok {
		delete(subs, client)
		if len(subs) == 0 {
			delete(h.threadClients, threadID)
		}
	}
	client.setThreadID("")
	return true
}

// ReauthorizeThread re-checks, right away, every socket watching threadID (recheckThread, the
// TON-124 per-socket check) — after the thread's sharing changed (TON-116), so people who lost
// access stop receiving its events at once instead of at the next periodic re-check.
func (h *Hub) ReauthorizeThread(threadID string) {
	if strings.TrimSpace(threadID) == "" {
		return
	}
	h.mu.RLock()
	subs := make([]*wsClient, 0, len(h.threadClients[threadID]))
	for c := range h.threadClients[threadID] {
		subs = append(subs, c)
	}
	h.mu.RUnlock()
	for _, c := range subs {
		h.recheckThread(c)
	}
}
