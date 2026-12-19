package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	wsReadLimit      = 1 << 20 // 1 MiB
	wsReadDeadline   = 60 * time.Second
	wsWriteDeadline  = 15 * time.Second
	wsPingPeriod     = 25 * time.Second
	clientSendBuffer = 256
	replayPageLimit  = 1000

	// DefaultRecheckInterval is how often an open socket re-checks its credential and the
	// thread it watches (TON-124): a socket must not outlive the access it was opened with.
	DefaultRecheckInterval = 30 * time.Second
	recheckTimeout         = 10 * time.Second
	// maxRecheckFailures transient re-check errors in a row (database unreachable) close the
	// socket: access that cannot be verified for that long is not assumed.
	maxRecheckFailures = 3

	// CloseAccessRevoked is the WebSocket close code sent when the socket's access ended
	// (removed from the workspace, signed out, API key revoked or expired).
	CloseAccessRevoked = 4403
)

// ErrAccessRevoked is what a Revalidator returns when the socket's credential or workspace
// membership no longer holds; the hub then closes the socket. Any other error is treated as
// transient (see maxRecheckFailures).
var ErrAccessRevoked = errors.New("realtime: access revoked")

// Revalidator re-checks the credential a socket was opened with (TON-124): the token or
// session still resolves to the same caller and they are still a member of the socket's
// workspace. The API's WebSocket auth attaches one to each upgrade (WithRevalidator).
type Revalidator func(ctx context.Context) error

// EventScoper narrows a workspace event before it fans out, e.g. to the owner of the personal
// device it is about (TON-124). It may set ev.WorkspaceID and ev.OnlyUserID; returning false
// drops the event.
type EventScoper func(ev *protocol.WorkspaceEvent) bool

// EventStore abstracts thread event replay reads (satisfied by *db.DB).
type EventStore interface {
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
	ListEventsAfterSeq(ctx context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error)
}

// ClientActions connects incoming WS client commands on `/ws/threads/{id}` to the turn coordinator.
type ClientActions interface {
	ActiveTurnID(threadID string) string
	CancelTurn(ctx context.Context, threadID string) error
	SteerTurn(ctx context.Context, threadID, text string) error
	DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error
	AnswerQuestion(ctx context.Context, threadID, questionID string, answers protocol.QuestionAnswers, skipped bool) error
	DecidePlan(ctx context.Context, threadID, planID string, decision protocol.PlanDecision, editedMarkdown, feedback string) error
}

// ThreadAuthorizer reports whether a caller (workspaceID, userID) is authorized to access threadID.
// When configured via SetThreadAuthorizer, it is enforced on `/ws/threads/{id}` upgrades,
// in-band `subscribe` messages, and thread-targeted commands.
type ThreadAuthorizer func(ctx context.Context, workspaceID, userID, threadID string) bool

// ThreadWriteAuthorizer is a ThreadAuthorizer for the thread commands a client sends on a
// thread socket (cancel, steer, approvals, answers, plan decisions): the caller must be allowed
// to change the thread, not only to watch it (TON-116).
type ThreadWriteAuthorizer = ThreadAuthorizer

// Hub manages per-thread WebSocket subscribers (`/ws/threads/{id}`) and workspace-wide broadcasts (`/ws/events`).
type Hub struct {
	store    EventStore
	actions  ClientActions
	upgrader websocket.Upgrader
	// publicURL (string) is TON618_PUBLIC_URL, an allowed browser origin (SetPublicURL).
	publicURL atomic.Value

	mu               sync.RWMutex
	threadAuth       ThreadAuthorizer
	threadDeviceAuth ThreadAuthorizer      // TON-120: commands that run on the thread's device
	threadWrite      ThreadWriteAuthorizer // TON-116: thread commands need write access
	eventScoper      EventScoper
	recheckEvery     time.Duration
	threadClients    map[string]map[*wsClient]struct{}
	workspaceConns   map[string]map[*wsClient]struct{}
	// clients holds every open socket, including a thread socket between subscriptions (it is
	// in no threadClients bucket then), so DisconnectUser / DisconnectCredential reach it.
	clients map[*wsClient]struct{}
	closed  bool
}

// NewHub constructs a realtime WebSocket Hub.
func NewHub(store EventStore) *Hub {
	h := &Hub{
		store:          store,
		recheckEvery:   DefaultRecheckInterval,
		threadClients:  make(map[string]map[*wsClient]struct{}),
		workspaceConns: make(map[string]map[*wsClient]struct{}),
		clients:        make(map[*wsClient]struct{}),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
			// Browsers must come from an app origin; see SetPublicURL.
		},
	}
	h.upgrader.CheckOrigin = config.WebSocketOriginChecker(h.publicURLValue)
	return h
}

// SetPublicURL adds TON618_PUBLIC_URL's origin to the browser origins allowed to open
// sockets (besides localhost/127.0.0.1 on any port, app:// and file://; an empty Origin,
// i.e. a non-browser client, always passes).
func (h *Hub) SetPublicURL(publicURL string) { h.publicURL.Store(strings.TrimSpace(publicURL)) }

func (h *Hub) publicURLValue() string {
	v, _ := h.publicURL.Load().(string)
	return v
}

// SetActions binds turn-control callbacks used by incoming client WS messages.
func (h *Hub) SetActions(actions ClientActions) {
	h.mu.Lock()
	h.actions = actions
	h.mu.Unlock()
}

func (h *Hub) getActions() ClientActions {
	h.mu.RLock()
	a := h.actions
	h.mu.RUnlock()
	return a
}

// SetThreadAuthorizer configures the callback checked before upgrading `/ws/threads/{id}`
// and before handling in-band `subscribe` or thread-targeted client messages.
func (h *Hub) SetThreadAuthorizer(fn ThreadAuthorizer) {
	h.mu.Lock()
	h.threadAuth = fn
	h.mu.Unlock()
}

// SetThreadDeviceAuthorizer configures the extra check for WS commands that run on the
// thread's device (turn.steer, approvals, questions, plans): a thread on someone's personal
// device is driven only by its owner (TON-120). Nil allows everything thread-visible.
func (h *Hub) SetThreadDeviceAuthorizer(fn ThreadAuthorizer) {
	h.mu.Lock()
	h.threadDeviceAuth = fn
	h.mu.Unlock()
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

// SetThreadWriteAuthorizer configures the callback checked before handling a thread command
// (turn.cancel, turn.steer, approval.decide, question.answer, plan.decide). Without one, any
// caller that may watch the thread may also send commands.
func (h *Hub) SetThreadWriteAuthorizer(fn ThreadWriteAuthorizer) {
	h.mu.Lock()
	h.threadWrite = fn
	h.mu.Unlock()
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

// SetEventScoper configures the callback run on every workspace event before it fans out
// (BroadcastWorkspaceEvent). Events that already name OnlyUserID keep it.
func (h *Hub) SetEventScoper(fn EventScoper) {
	h.mu.Lock()
	h.eventScoper = fn
	h.mu.Unlock()
}

// SetRecheckInterval changes how often open sockets re-check their access (tests use a short
// one); d <= 0 restores DefaultRecheckInterval. It applies to sockets opened afterwards.
func (h *Hub) SetRecheckInterval(d time.Duration) {
	if d <= 0 {
		d = DefaultRecheckInterval
	}
	h.mu.Lock()
	h.recheckEvery = d
	h.mu.Unlock()
}

func (h *Hub) recheckInterval() time.Duration {
	h.mu.RLock()
	d := h.recheckEvery
	h.mu.RUnlock()
	return d
}

func (h *Hub) getThreadAuthorizer() ThreadAuthorizer {
	h.mu.RLock()
	fn := h.threadAuth
	h.mu.RUnlock()
	return fn
}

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

// Mount attaches `/ws/threads/{id}` and `/ws/events` onto a chi.Router. The hub does no
// authentication itself: mount it behind the caller's auth middleware (api.Server does).
func (h *Hub) Mount(r chi.Router) {
	r.HandleFunc("/ws/threads/{id}", h.HandleThreadWS)
	r.HandleFunc("/ws/events", h.HandleWorkspaceWS)
}

// BroadcastThreadEvent pushes a persisted seq-stamped StreamEvent to all subscribers of rec.ThreadID.
func (h *Hub) BroadcastThreadEvent(rec protocol.ThreadEventRecord) {
	seq := rec.Seq
	evCopy := rec.Event
	msg := protocol.WSServerMessage{
		Type:     "event",
		ThreadID: rec.ThreadID,
		Seq:      &seq,
		TS:       rec.TS,
		Event:    &evCopy,
	}
	payload, err := json.Marshal(msg)
	if err != nil {
		return
	}

	h.mu.RLock()
	subs := h.threadClients[rec.ThreadID]
	if len(subs) == 0 {
		h.mu.RUnlock()
		return
	}
	targets := make([]*wsClient, 0, len(subs))
	for c := range subs {
		targets = append(targets, c)
	}
	h.mu.RUnlock()

	for _, c := range targets {
		c.enqueue(payload, rec.Seq)
	}
}

// BroadcastWorkspaceEvent fans out a WorkspaceEvent to `/ws/events` clients in the event's
// target workspace (and, when OnlyUserID(s) is set or implied by a private thread, only to those users).
func (h *Hub) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	h.mu.RLock()
	scoper, listeners := h.eventScoper, len(h.workspaceConns)
	h.mu.RUnlock()
	if listeners == 0 {
		return
	}
	if scoper != nil && !scoper(&ev) {
		return
	}
	workspaceID := strings.TrimSpace(ev.WorkspaceID)
	if workspaceID == "" && ev.Thread != nil {
		workspaceID = strings.TrimSpace(ev.Thread.WorkspaceID)
	}
	if workspaceID == "" && ev.Target != nil {
		workspaceID = strings.TrimSpace(ev.Target.WorkspaceID)
	}
	if workspaceID == "" && ev.Node != nil {
		workspaceID = strings.TrimSpace(ev.Node.WorkspaceID)
	}
	if workspaceID == "" && ev.Quota != nil {
		workspaceID = strings.TrimSpace(ev.Quota.WorkspaceID)
	}

	// Delivery is restricted to OnlyUserID / OnlyUserIDs when set, else (a private thread) to the
	// thread's creator and editors (TON-116).
	var only map[string]bool
	addOnly := func(ids ...string) {
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				if only == nil {
					only = make(map[string]bool, len(ids))
				}
				only[id] = true
			}
		}
	}
	addOnly(ev.OnlyUserID)
	addOnly(ev.OnlyUserIDs...)
	if only == nil && ev.Thread != nil && ev.Thread.Visibility == "private" {
		addOnly(protocol.ThreadAudience(*ev.Thread)...)
		if only == nil {
			// Private thread with no identifiable owner: fail closed rather than broadcasting workspace-wide.
			return
		}
	}

	if ev.TS == "" {
		ev.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return
	}

	h.mu.RLock()
	if len(h.workspaceConns) == 0 {
		h.mu.RUnlock()
		return
	}
	var except map[string]bool
	for _, id := range ev.ExceptUserIDs {
		if id = strings.TrimSpace(id); id != "" {
			if except == nil {
				except = map[string]bool{}
			}
			except[id] = true
		}
	}
	var targets []*wsClient
	collect := func(bucket map[*wsClient]struct{}) {
		for c := range bucket {
			if only != nil && !only[c.userID] {
				continue
			}
			if except[c.userID] {
				continue
			}
			targets = append(targets, c)
		}
	}
	if workspaceID != "" {
		collect(h.workspaceConns[workspaceID])
	} else {
		// Untagged legacy events only reach the local "default" or unscoped "" buckets,
		// never arbitrary multi-tenant workspaces.
		collect(h.workspaceConns["default"])
		collect(h.workspaceConns[""])
	}
	h.mu.RUnlock()

	for _, c := range targets {
		c.enqueue(payload, 0)
	}
}

// Close disconnects all active WebSocket clients cleanly on server shutdown.
func (h *Hub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	var all []*wsClient
	for _, subs := range h.threadClients {
		for c := range subs {
			all = append(all, c)
		}
	}
	for _, conns := range h.workspaceConns {
		for c := range conns {
			all = append(all, c)
		}
	}
	for c := range h.clients {
		all = append(all, c)
	}
	h.threadClients = make(map[string]map[*wsClient]struct{})
	h.workspaceConns = make(map[string]map[*wsClient]struct{})
	h.clients = make(map[*wsClient]struct{})
	h.mu.Unlock()

	for _, c := range all {
		c.close()
	}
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

// HandleThreadWS upgrades `/ws/threads/{id}?after_seq=N`, replays missed events, and pumps live events & client commands.
func (h *Hub) HandleThreadWS(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if threadID == "" {
		http.Error(w, "missing thread id", http.StatusBadRequest)
		return
	}

	scope := scopeFromContext(r.Context())
	if authFn := h.getThreadAuthorizer(); authFn != nil {
		if !authFn(r.Context(), scope.workspaceID, scope.userID, threadID) {
			http.Error(w, "thread not found", http.StatusNotFound)
			return
		}
	}

	var afterSeq int64
	if raw := strings.TrimSpace(r.URL.Query().Get("after_seq")); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
			afterSeq = parsed
		}
	}

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := newWSClient(conn)
	client.viewOnly = isViewOnly(r.Context())
	client.workspaceID = scope.workspaceID
	client.userID = scope.userID
	h.attachAccess(r.Context(), client)
	defer client.close()
	if !h.trackClient(client) {
		return
	}
	defer h.untrackClient(client)

	go client.writePump()
	go h.watchAccess(client)

	// Send initial hello + replay and subscribe to the thread.
	h.subscribeAndReplay(r.Context(), client, threadID, afterSeq)
	defer h.unsubscribeThread(client)

	h.readThreadLoop(r.Context(), client)
}

// attachAccess records what an upgrade was authorized with, for the re-checks while the socket
// stays open. Called before the pumps start.
func (h *Hub) attachAccess(ctx context.Context, client *wsClient) {
	client.authCtx = ctx
	client.revalidate = revalidatorFromContext(ctx)
	client.credential = credentialFromContext(ctx)
}

func (h *Hub) subscribeAndReplay(ctx context.Context, client *wsClient, threadID string, afterSeq int64) {
	// Detach any previous subscription first if client switched threads via `subscribe` message.
	h.unsubscribeThread(client)

	// Buffer live broadcasts while replaying from PostgreSQL to prevent gaps or duplicates.
	client.beginReplay()
	h.registerThreadClient(threadID, client)

	var latestSeq int64
	if h.store != nil {
		if thr, err := h.store.GetThread(ctx, threadID); err == nil {
			latestSeq = thr.LastSeq
		}
	}
	activeTurnID := ""
	if actions := h.getActions(); actions != nil {
		activeTurnID = actions.ActiveTurnID(threadID)
	}

	latestCopy := latestSeq
	_ = client.sendJSON(protocol.WSServerMessage{
		Type:         "hello",
		ThreadID:     threadID,
		LatestSeq:    &latestCopy,
		ActiveTurnID: activeTurnID,
		ServerTime:   time.Now().UTC().Format(time.RFC3339Nano),
	})

	replayedUpTo := afterSeq
	if h.store != nil {
		var allEvents []protocol.ThreadEventRecord
		cursor := afterSeq
		for {
			batch, err := h.store.ListEventsAfterSeq(ctx, threadID, cursor, replayPageLimit)
			if err != nil || len(batch) == 0 {
				break
			}
			allEvents = append(allEvents, batch...)
			cursor = batch[len(batch)-1].Seq
			if len(batch) < replayPageLimit {
				break
			}
		}

		if len(allEvents) > 0 {
			fromSeq := allEvents[0].Seq
			toSeq := allEvents[len(allEvents)-1].Seq
			_ = client.sendJSON(protocol.WSServerMessage{
				Type:     "replay_start",
				ThreadID: threadID,
				FromSeq:  &fromSeq,
				ToSeq:    &toSeq,
			})
			for _, rec := range allEvents {
				seq := rec.Seq
				ev := rec.Event
				_ = client.sendJSON(protocol.WSServerMessage{
					Type:     "event",
					ThreadID: threadID,
					Seq:      &seq,
					TS:       rec.TS,
					Event:    &ev,
				})
				if rec.Seq > replayedUpTo {
					replayedUpTo = rec.Seq
				}
			}
			if toSeq > latestSeq {
				latestSeq = toSeq
			}
			endSeq := latestSeq
			_ = client.sendJSON(protocol.WSServerMessage{
				Type:      "replay_end",
				ThreadID:  threadID,
				LatestSeq: &endSeq,
			})
		}
	}

	client.endReplay(replayedUpTo)
}

func (h *Hub) registerThreadClient(threadID string, client *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	client.setThreadID(threadID)
	subs := h.threadClients[threadID]
	if subs == nil {
		subs = make(map[*wsClient]struct{})
		h.threadClients[threadID] = subs
	}
	subs[client] = struct{}{}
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

func (h *Hub) unsubscribeThread(client *wsClient) {
	tid := client.getThreadID()
	if tid == "" {
		return
	}
	h.mu.Lock()
	if subs, ok := h.threadClients[tid]; ok {
		delete(subs, client)
		if len(subs) == 0 {
			delete(h.threadClients, tid)
		}
	}
	h.mu.Unlock()
	client.setThreadID("")
}

func (h *Hub) readThreadLoop(ctx context.Context, client *wsClient) {
	conn := client.conn
	conn.SetReadLimit(wsReadLimit)
	_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))
		return nil
	})

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))

		var msg protocol.WSClientMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{
				Type:    "error",
				Code:    "invalid_json",
				Message: "malformed client message",
			})
			continue
		}

		h.handleThreadClientMessage(ctx, client, msg)
	}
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

func (h *Hub) handleThreadClientMessage(ctx context.Context, client *wsClient, msg protocol.WSClientMessage) {
	if ctx == nil {
		ctx = context.Background()
	}
	// Every subscribe and thread command re-checks the socket's credential first (TON-124): a
	// socket opened before its member was removed or signed out may not pick another thread
	// or steer one.
	if msg.Type != "ping" && !h.recheckCredential(client) {
		return
	}
	actions := h.getActions()
	threadID := strings.TrimSpace(msg.ThreadID)
	if threadID == "" {
		threadID = client.getThreadID()
	}
	if client.viewOnly && msg.Type != "ping" && msg.Type != "subscribe" {
		_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "forbidden", Message: "this connection is read-only (the API key lacks the threads scope)"})
		return
	}

	switch msg.Type {
	case "ping":
		ts := msg.TS
		if ts == "" {
			ts = time.Now().UTC().Format(time.RFC3339Nano)
		}
		_ = client.sendJSON(protocol.WSServerMessage{
			Type: "pong",
			TS:   ts,
		})

	case "subscribe":
		if threadID == "" {
			return
		}
		if !h.authorizeThread(ctx, client, threadID) {
			return
		}
		var afterSeq int64
		if msg.AfterSeq != nil && *msg.AfterSeq > 0 {
			afterSeq = *msg.AfterSeq
		}
		h.subscribeAndReplay(ctx, client, threadID, afterSeq)

	case "turn.cancel":
		if threadID == "" {
			return
		}
		if !h.authorizeThreadCommand(ctx, client, threadID) {
			return
		}
		if actions == nil {
			return
		}
		if err := actions.CancelTurn(ctx, threadID); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "cancel_failed", Message: err.Error()})
		}

	case "turn.steer":
		if threadID == "" || strings.TrimSpace(msg.Text) == "" {
			return
		}
		if !h.authorizeThreadCommand(ctx, client, threadID) {
			return
		}
		if !h.authorizeThreadDevice(ctx, client, threadID) {
			return
		}
		if actions == nil {
			return
		}
		if err := actions.SteerTurn(ctx, threadID, msg.Text); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "steer_failed", Message: err.Error()})
		}

	case "approval.decide":
		if threadID == "" || msg.ApprovalID == "" {
			return
		}
		if !h.authorizeThreadCommand(ctx, client, threadID) {
			return
		}
		if !h.authorizeThreadDevice(ctx, client, threadID) {
			return
		}
		if actions == nil {
			return
		}
		if err := actions.DecideApproval(ctx, threadID, msg.ApprovalID, protocol.ApprovalDecision(msg.Decision)); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "approval_failed", Message: err.Error()})
		}

	case "question.answer":
		if threadID == "" || msg.QuestionID == "" {
			return
		}
		if !h.authorizeThreadCommand(ctx, client, threadID) {
			return
		}
		if !h.authorizeThreadDevice(ctx, client, threadID) {
			return
		}
		if actions == nil {
			return
		}
		if err := actions.AnswerQuestion(ctx, threadID, msg.QuestionID, msg.Answers, msg.Skipped); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "question_failed", Message: err.Error()})
		}

	case "plan.decide":
		if threadID == "" || msg.PlanID == "" {
			return
		}
		if !h.authorizeThreadCommand(ctx, client, threadID) {
			return
		}
		if !h.authorizeThreadDevice(ctx, client, threadID) {
			return
		}
		if actions == nil {
			return
		}
		// A decision may first wait for the live planning turn to stop (TON-92): run it off the
		// socket's read loop so reads and pongs keep flowing meanwhile.
		planID, decision, markdown, feedback := msg.PlanID, protocol.PlanDecision(msg.Decision), msg.Markdown, msg.Feedback
		go func() {
			if err := actions.DecidePlan(context.WithoutCancel(ctx), threadID, planID, decision, markdown, feedback); err != nil {
				_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "plan_decide_failed", Message: err.Error()})
			}
		}()
	}
}

// HandleWorkspaceWS upgrades `/ws/events` for workspace-wide notifications.
func (h *Hub) HandleWorkspaceWS(w http.ResponseWriter, r *http.Request) {
	scope := scopeFromContext(r.Context())

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := newWSClient(conn)
	client.workspaceID = scope.workspaceID
	client.userID = scope.userID
	h.attachAccess(r.Context(), client)
	defer client.close()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.clients[client] = struct{}{}
	conns := h.workspaceConns[client.workspaceID]
	if conns == nil {
		conns = make(map[*wsClient]struct{})
		h.workspaceConns[client.workspaceID] = conns
	}
	conns[client] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.clients, client)
		if conns, ok := h.workspaceConns[client.workspaceID]; ok {
			delete(conns, client)
			if len(conns) == 0 {
				delete(h.workspaceConns, client.workspaceID)
			}
		}
		h.mu.Unlock()
	}()

	go client.writePump()
	go h.watchAccess(client)

	conn.SetReadLimit(wsReadLimit)
	_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))
		return nil
	})

	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))

		var msg struct {
			Type string `json:"type"`
			TS   string `json:"ts"`
		}
		if json.Unmarshal(data, &msg) == nil && msg.Type == "ping" {
			ts := msg.TS
			if ts == "" {
				ts = time.Now().UTC().Format(time.RFC3339Nano)
			}
			_ = client.sendJSON(protocol.WSServerMessage{Type: "pong", TS: ts})
		}
	}
}

type bufferedFrame struct {
	seq     int64
	payload []byte
}

type wsClient struct {
	conn   *websocket.Conn
	send   chan []byte
	done   chan struct{}
	closed sync.Once

	viewOnly    bool   // set before the pumps start; see WithViewOnly
	workspaceID string // set before the pumps start; see WithScope / auth.FromContext
	userID      string // set before the pumps start; see WithScope / auth.FromContext
	// Access re-checks (TON-124), set before the pumps start (attachAccess): the upgrade
	// request's context (its principal), the credential re-check and the credential's name.
	authCtx         context.Context
	revalidate      Revalidator
	credential      string
	recheckFailures atomic.Int32

	mu        sync.Mutex
	threadID  string
	replaying bool
	pending   []bufferedFrame
	isClosed  bool
}

func newWSClient(conn *websocket.Conn) *wsClient {
	return &wsClient{
		conn: conn,
		send: make(chan []byte, clientSendBuffer),
		done: make(chan struct{}),
	}
}

func (c *wsClient) setThreadID(id string) {
	c.mu.Lock()
	c.threadID = id
	c.mu.Unlock()
}

func (c *wsClient) getThreadID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.threadID
}

func (c *wsClient) beginReplay() {
	c.mu.Lock()
	c.replaying = true
	c.pending = nil
	c.mu.Unlock()
}

func (c *wsClient) endReplay(replayedUpTo int64) {
	c.mu.Lock()
	c.replaying = false
	buffered := c.pending
	c.pending = nil
	closed := c.isClosed
	c.mu.Unlock()

	if closed {
		return
	}
	for _, f := range buffered {
		if f.seq > 0 && f.seq <= replayedUpTo {
			continue
		}
		c.enqueueDirect(f.payload)
	}
}

func (c *wsClient) sendJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.enqueueDirect(payload)
	return nil
}

func (c *wsClient) enqueue(payload []byte, seq int64) {
	c.mu.Lock()
	if c.isClosed {
		c.mu.Unlock()
		return
	}
	if c.replaying {
		if len(c.pending) < clientSendBuffer*2 {
			c.pending = append(c.pending, bufferedFrame{seq: seq, payload: payload})
		}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.enqueueDirect(payload)
}

func (c *wsClient) enqueueDirect(payload []byte) {
	c.mu.Lock()
	if c.isClosed {
		c.mu.Unlock()
		return
	}
	select {
	case c.send <- payload:
		c.mu.Unlock()
	default:
		// Slow client: evict cleanly.
		c.mu.Unlock()
		c.close()
	}
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(wsPingPeriod)
	defer func() {
		ticker.Stop()
		c.close()
	}()

	for {
		select {
		case payload, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

// closeWithReason tells the peer why (a close frame with code and reason) and closes.
func (c *wsClient) closeWithReason(code int, reason string) {
	c.mu.Lock()
	closed := c.isClosed
	c.mu.Unlock()
	if !closed {
		// WriteControl may run concurrently with the write pump (gorilla/websocket).
		_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	}
	c.close()
}

func (c *wsClient) close() {
	c.closed.Do(func() {
		c.mu.Lock()
		c.isClosed = true
		c.pending = nil
		close(c.done)
		close(c.send)
		c.mu.Unlock()
		_ = c.conn.Close()
	})
}
