package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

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

func (h *Hub) subscribeAndReplay(ctx context.Context, client *wsClient, threadID string, afterSeq int64) {
	// Detach any previous subscription first if client switched threads via `subscribe` message.
	h.unsubscribeThread(client)

	shortened, err := h.logShortenedAfter(ctx, threadID, afterSeq)
	if err != nil {
		// Nobody knows whether events are missing. The page opens a new socket later and asks again.
		client.closeWithReason(websocket.CloseTryAgainLater, "the server can't read the thread right now")
		return
	}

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
		for !shortened {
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

		if !shortened {
			// Asked again: events that were taken out while these were read would be missing without a word.
			shortened, err = h.logShortenedAfter(ctx, threadID, afterSeq)
		}
		if shortened || err != nil { // Loading again is right in any case.
			allEvents = nil
			_ = client.sendJSON(protocol.WSServerMessage{Type: "error", ThreadID: threadID, Code: "events_shortened", Message: "load the thread again: its log no longer has every event since then"})
		}

		if len(allEvents) > 0 {
			h.replayRoutes(ctx, allEvents, client.userID)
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

// logShortenedAfter reports whether the thread's log lacks events after afterSeq, so nobody can catch up from there.
func (h *Hub) logShortenedAfter(ctx context.Context, threadID string, afterSeq int64) (bool, error) {
	st, ok := h.store.(interface {
		EventsShortenedThrough(ctx context.Context, threadID string) (int64, error)
	})
	if !ok {
		return false, nil
	}
	through, err := st.EventsShortenedThrough(ctx, threadID)
	return afterSeq < through, err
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
