package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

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
)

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

// Hub manages per-thread WebSocket subscribers (`/ws/threads/{id}`) and workspace-wide broadcasts (`/ws/events`).
type Hub struct {
	store    EventStore
	actions  ClientActions
	upgrader websocket.Upgrader
	// publicURL (string) is TON618_PUBLIC_URL, an allowed browser origin (SetPublicURL).
	publicURL atomic.Value

	mu             sync.RWMutex
	threadClients  map[string]map[*wsClient]struct{}
	workspaceConns map[*wsClient]struct{}
	closed         bool
}

// NewHub constructs a realtime WebSocket Hub.
func NewHub(store EventStore) *Hub {
	h := &Hub{
		store:          store,
		threadClients:  make(map[string]map[*wsClient]struct{}),
		workspaceConns: make(map[*wsClient]struct{}),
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

// BroadcastWorkspaceEvent fans out a WorkspaceEvent to all connected `/ws/events` clients.
func (h *Hub) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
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
	targets := make([]*wsClient, 0, len(h.workspaceConns))
	for c := range h.workspaceConns {
		targets = append(targets, c)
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
	for c := range h.workspaceConns {
		all = append(all, c)
	}
	h.threadClients = make(map[string]map[*wsClient]struct{})
	h.workspaceConns = make(map[*wsClient]struct{})
	h.mu.Unlock()

	for _, c := range all {
		c.close()
	}
}

// HandleThreadWS upgrades `/ws/threads/{id}?after_seq=N`, replays missed events, and pumps live events & client commands.
func (h *Hub) HandleThreadWS(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if threadID == "" {
		http.Error(w, "missing thread id", http.StatusBadRequest)
		return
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
	defer client.close()

	go client.writePump()

	// Send initial hello + replay and subscribe to the thread.
	h.subscribeAndReplay(r.Context(), client, threadID, afterSeq)
	defer h.unsubscribeThread(client)

	h.readThreadLoop(client)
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

func (h *Hub) readThreadLoop(client *wsClient) {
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

		h.handleThreadClientMessage(client, msg)
	}
}

func (h *Hub) handleThreadClientMessage(client *wsClient, msg protocol.WSClientMessage) {
	ctx := context.Background()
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
		var afterSeq int64
		if msg.AfterSeq != nil && *msg.AfterSeq > 0 {
			afterSeq = *msg.AfterSeq
		}
		h.subscribeAndReplay(ctx, client, threadID, afterSeq)

	case "turn.cancel":
		if actions == nil || threadID == "" {
			return
		}
		if err := actions.CancelTurn(ctx, threadID); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "cancel_failed", Message: err.Error()})
		}

	case "turn.steer":
		if actions == nil || threadID == "" || strings.TrimSpace(msg.Text) == "" {
			return
		}
		if err := actions.SteerTurn(ctx, threadID, msg.Text); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "steer_failed", Message: err.Error()})
		}

	case "approval.decide":
		if actions == nil || threadID == "" || msg.ApprovalID == "" {
			return
		}
		if err := actions.DecideApproval(ctx, threadID, msg.ApprovalID, protocol.ApprovalDecision(msg.Decision)); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "approval_failed", Message: err.Error()})
		}

	case "question.answer":
		if actions == nil || threadID == "" || msg.QuestionID == "" {
			return
		}
		if err := actions.AnswerQuestion(ctx, threadID, msg.QuestionID, msg.Answers, msg.Skipped); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "question_failed", Message: err.Error()})
		}

	case "plan.decide":
		if actions == nil || threadID == "" || msg.PlanID == "" {
			return
		}
		if err := actions.DecidePlan(ctx, threadID, msg.PlanID, protocol.PlanDecision(msg.Decision), msg.Markdown, msg.Feedback); err != nil {
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", Code: "plan_decide_failed", Message: err.Error()})
		}
	}
}

// HandleWorkspaceWS upgrades `/ws/events` for workspace-wide notifications.
func (h *Hub) HandleWorkspaceWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	client := newWSClient(conn)
	defer client.close()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.workspaceConns[client] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.workspaceConns, client)
		h.mu.Unlock()
	}()

	go client.writePump()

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

	viewOnly bool // set before the pumps start; see WithViewOnly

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
