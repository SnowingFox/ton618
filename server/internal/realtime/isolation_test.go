package realtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// newScopedTestServer starts an httptest.Server mounting hub with headers translated into
// either WithScope (default) or auth.WithPrincipal (when X-Scope-Mode: auth).
func newScopedTestServer(t *testing.T, hub *Hub) *httptest.Server {
	t.Helper()
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			wsID := req.Header.Get("X-Test-Workspace")
			userID := req.Header.Get("X-Test-User")
			mode := req.Header.Get("X-Test-Scope-Mode")
			ctx := req.Context()
			switch mode {
			case "auth":
				ctx = auth.WithPrincipal(ctx, auth.Principal{
					Kind:        auth.PrincipalUser,
					WorkspaceID: wsID,
					UserID:      userID,
					Role:        auth.RoleMember,
				})
			case "none":
				// Unscoped legacy request.
			default:
				ctx = WithScope(ctx, wsID, userID)
			}
			next.ServeHTTP(w, req.WithContext(ctx))
		})
	})
	hub.Mount(r)
	ts := httptest.NewServer(r)
	t.Cleanup(func() {
		hub.Close()
		ts.Close()
	})
	return ts
}

func wsURL(ts *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(ts.URL, "http") + path
}

func dialWS(t *testing.T, ts *httptest.Server, path string, headers http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return websocket.DefaultDialer.Dial(wsURL(ts, path), headers)
}

func scopeHeaders(workspaceID, userID, mode string) http.Header {
	h := make(http.Header)
	if workspaceID != "" {
		h.Set("X-Test-Workspace", workspaceID)
	}
	if userID != "" {
		h.Set("X-Test-User", userID)
	}
	if mode != "" {
		h.Set("X-Test-Scope-Mode", mode)
	}
	return h
}

// syncWorkspaceClient dials `/ws/events` and completes a ping/pong roundtrip so the server
// is guaranteed to have registered the client in Hub.workspaceConns before returning.
func dialWorkspaceEvents(t *testing.T, ts *httptest.Server, workspaceID, userID, mode string) *websocket.Conn {
	t.Helper()
	conn, resp, err := dialWS(t, ts, "/ws/events", scopeHeaders(workspaceID, userID, mode))
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("dial /ws/events (ws=%q user=%q mode=%q) failed (status=%d): %v", workspaceID, userID, mode, status, err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Ping/pong barrier guarantees registration in workspaceConns has completed.
	if err := conn.WriteJSON(map[string]string{"type": "ping", "ts": "ready"}); err != nil {
		t.Fatalf("write ready ping: %v", err)
	}
	msg := readRawMessage(t, conn)
	if msg["type"] != "pong" || msg["ts"] != "ready" {
		t.Fatalf("expected ready pong, got %v", msg)
	}
	return conn
}

func readRawMessage(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ws message: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal ws message %q: %v", string(data), err)
	}
	return out
}

func readServerMessage(t *testing.T, conn *websocket.Conn) protocol.WSServerMessage {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read WSServerMessage: %v", err)
	}
	var msg protocol.WSServerMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal WSServerMessage %q: %v", string(data), err)
	}
	return msg
}

func readWorkspaceEvent(t *testing.T, conn *websocket.Conn) protocol.WorkspaceEvent {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read WorkspaceEvent: %v", err)
	}
	var ev protocol.WorkspaceEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		t.Fatalf("unmarshal WorkspaceEvent %q: %v", string(data), err)
	}
	return ev
}

// assertNoPriorEvent verifies via a ping/pong barrier that no unexpected event was
// enqueued on conn prior to calling assertNoPriorEvent.
func assertNoPriorEvent(t *testing.T, conn *websocket.Conn, tag string) {
	t.Helper()
	if err := conn.WriteJSON(map[string]string{"type": "ping", "ts": tag}); err != nil {
		t.Fatalf("write barrier ping %q: %v", tag, err)
	}
	msg := readRawMessage(t, conn)
	if msg["type"] != "pong" || msg["ts"] != tag {
		t.Fatalf("expected barrier pong %q (no leaked event), but received unexpected message: %v", tag, msg)
	}
}

func TestWorkspaceEventsIsolatedAcrossWorkspaces(t *testing.T) {
	hub := NewHub(nil)
	ts := newScopedTestServer(t, hub)

	connA := dialWorkspaceEvents(t, ts, "ws-a", "user-a", "scope")
	connB := dialWorkspaceEvents(t, ts, "ws-b", "user-b", "scope")
	connBAuth := dialWorkspaceEvents(t, ts, "ws-b", "user-b2", "auth")
	connDefault := dialWorkspaceEvents(t, ts, "default", "local-user", "scope")
	connUnscoped := dialWorkspaceEvents(t, ts, "", "", "none")

	// 1. Explicit WorkspaceID: only ws-a receives it.
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: "ws-a",
		Type:        "projects.updated",
		Status:      "explicit-a",
	})
	gotA := readWorkspaceEvent(t, connA)
	if gotA.Type != "projects.updated" || gotA.Status != "explicit-a" {
		t.Fatalf("ws-a got unexpected event: %+v", gotA)
	}
	assertNoPriorEvent(t, connB, "after-explicit-a-b")
	assertNoPriorEvent(t, connBAuth, "after-explicit-a-bauth")
	assertNoPriorEvent(t, connDefault, "after-explicit-a-default")
	assertNoPriorEvent(t, connUnscoped, "after-explicit-a-unscoped")

	// 2. Inferred WorkspaceID from Thread, Target, Node, Quota.
	inferredEvents := []protocol.WorkspaceEvent{
		{Type: "thread.updated", Thread: &protocol.Thread{ID: "th-b", WorkspaceID: "ws-b", Visibility: "workspace"}},
		{Type: "target.status", Target: &protocol.ExecutionTarget{ID: "tgt-b", WorkspaceID: "ws-b"}},
		{Type: "node.status", Node: &protocol.NodeInfo{ID: "node-b", WorkspaceID: "ws-b"}},
		{Type: "quota.updated", Quota: &protocol.QuotaStatus{ID: "q-b", WorkspaceID: "ws-b", Provider: "anthropic"}},
	}
	for _, ev := range inferredEvents {
		hub.BroadcastWorkspaceEvent(ev)
		gotB := readWorkspaceEvent(t, connB)
		gotBAuth := readWorkspaceEvent(t, connBAuth)
		if gotB.Type != ev.Type || gotBAuth.Type != ev.Type {
			t.Fatalf("expected %s on ws-b clients, got %+v and %+v", ev.Type, gotB, gotBAuth)
		}
	}
	assertNoPriorEvent(t, connA, "after-inferred-b-a")
	assertNoPriorEvent(t, connDefault, "after-inferred-b-default")
	assertNoPriorEvent(t, connUnscoped, "after-inferred-b-unscoped")

	// 3. Untagged event (empty WorkspaceID everywhere) reaches ONLY "default" and "",
	// NEVER arbitrary tenant workspaces ("ws-a", "ws-b").
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:   "providers.updated",
		Status: "untagged",
	})
	gotDef := readWorkspaceEvent(t, connDefault)
	gotUn := readWorkspaceEvent(t, connUnscoped)
	if gotDef.Status != "untagged" || gotUn.Status != "untagged" {
		t.Fatalf("expected untagged event on default/unscoped, got %+v and %+v", gotDef, gotUn)
	}
	assertNoPriorEvent(t, connA, "after-untagged-a")
	assertNoPriorEvent(t, connB, "after-untagged-b")
	assertNoPriorEvent(t, connBAuth, "after-untagged-bauth")
}

func TestPrivateThreadEventsIsolatedByUserWithinWorkspace(t *testing.T) {
	hub := NewHub(nil)
	ts := newScopedTestServer(t, hub)

	connUser1WsA := dialWorkspaceEvents(t, ts, "ws-a", "user-1", "scope")
	connUser2WsA := dialWorkspaceEvents(t, ts, "ws-a", "user-2", "scope")
	connUser1WsB := dialWorkspaceEvents(t, ts, "ws-b", "user-1", "auth")

	// 1. Explicit OnlyUserID = "user-1" in ws-a reaches only user-1 in ws-a.
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: "ws-a",
		OnlyUserID:  "user-1",
		Type:        "thread.deleted",
		ThreadID:    "t-priv-1",
	})
	got := readWorkspaceEvent(t, connUser1WsA)
	if got.Type != "thread.deleted" || got.ThreadID != "t-priv-1" {
		t.Fatalf("user-1 in ws-a got unexpected event: %+v", got)
	}
	assertNoPriorEvent(t, connUser2WsA, "after-only-user-1-u2")
	assertNoPriorEvent(t, connUser1WsB, "after-only-user-1-wsb")

	// 2. Thread.Visibility == "private" automatically sets OnlyUserID = CreatedByUserID
	// (and infers WorkspaceID from Thread.WorkspaceID).
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type: "thread.created",
		Thread: &protocol.Thread{
			ID:              "t-priv-2",
			WorkspaceID:     "ws-a",
			Visibility:      "private",
			CreatedByUserID: "user-1",
		},
	})
	got = readWorkspaceEvent(t, connUser1WsA)
	if got.Type != "thread.created" || got.Thread == nil || got.Thread.ID != "t-priv-2" {
		t.Fatalf("user-1 in ws-a expected private thread.created, got %+v", got)
	}
	assertNoPriorEvent(t, connUser2WsA, "after-private-thread-u2")
	assertNoPriorEvent(t, connUser1WsB, "after-private-thread-wsb")

	// 3. Private thread missing both OnlyUserID and CreatedByUserID fails closed (leaks to nobody).
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: "ws-a",
		Type:        "thread.updated",
		Thread: &protocol.Thread{
			ID:          "t-priv-ownerless",
			WorkspaceID: "ws-a",
			Visibility:  "private",
		},
	})
	assertNoPriorEvent(t, connUser1WsA, "after-ownerless-u1")
	assertNoPriorEvent(t, connUser2WsA, "after-ownerless-u2")
	assertNoPriorEvent(t, connUser1WsB, "after-ownerless-wsb")

	// 4. Workspace-visible thread reaches both user-1 and user-2 in ws-a, not ws-b.
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type: "thread.created",
		Thread: &protocol.Thread{
			ID:              "t-shared",
			WorkspaceID:     "ws-a",
			Visibility:      "workspace",
			CreatedByUserID: "user-1",
		},
	})
	got1 := readWorkspaceEvent(t, connUser1WsA)
	got2 := readWorkspaceEvent(t, connUser2WsA)
	if got1.Thread == nil || got1.Thread.ID != "t-shared" || got2.Thread == nil || got2.Thread.ID != "t-shared" {
		t.Fatalf("expected t-shared on both ws-a users, got %+v and %+v", got1, got2)
	}
	assertNoPriorEvent(t, connUser1WsB, "after-shared-wsb")
}

type stubActions struct {
	mu        sync.Mutex
	cancelled []string
}

func (s *stubActions) ActiveTurnID(string) string { return "" }
func (s *stubActions) CancelTurn(_ context.Context, threadID string) error {
	s.mu.Lock()
	s.cancelled = append(s.cancelled, threadID)
	s.mu.Unlock()
	return nil
}
func (s *stubActions) SteerTurn(context.Context, string, string) error { return nil }
func (s *stubActions) DecideApproval(context.Context, string, string, protocol.ApprovalDecision) error {
	return nil
}
func (s *stubActions) AnswerQuestion(context.Context, string, string, protocol.QuestionAnswers, bool) error {
	return nil
}
func (s *stubActions) DecidePlan(context.Context, string, string, protocol.PlanDecision, string, string) error {
	return nil
}

func (s *stubActions) cancelledIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.cancelled))
	copy(out, s.cancelled)
	return out
}

func TestThreadWSAuthorizerUpgradeAndInBandSubscribe(t *testing.T) {
	hub := NewHub(nil)
	actions := &stubActions{}
	hub.SetActions(actions)

	hub.SetThreadAuthorizer(func(_ context.Context, workspaceID, userID, threadID string) bool {
		if workspaceID == "ws-a" && userID == "user-1" {
			return threadID == "t1" || threadID == "t1-allowed"
		}
		if workspaceID == "ws-a" && userID == "user-2" {
			return threadID == "t2-private"
		}
		return false
	})

	ts := newScopedTestServer(t, hub)

	// 1. Unauthorized HTTP upgrade to /ws/threads/t2-private returns 404 (via WithScope).
	conn, resp, err := dialWS(t, ts, "/ws/threads/t2-private", scopeHeaders("ws-a", "user-1", "scope"))
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected upgrade to /ws/threads/t2-private to fail for user-1")
	}
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("expected HTTP 404 for unauthorized upgrade, got %d (err=%v)", status, err)
	}

	// 2. Unauthorized HTTP upgrade also rejected when scope comes from auth.FromContext fallback.
	conn, resp, err = dialWS(t, ts, "/ws/threads/t1", scopeHeaders("ws-b", "user-1", "auth"))
	if err == nil {
		_ = conn.Close()
		t.Fatalf("expected upgrade to /ws/threads/t1 from ws-b to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusNotFound {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("expected HTTP 404 for cross-workspace upgrade via auth context, got %d (err=%v)", status, err)
	}

	// 3. Authorized upgrade to /ws/threads/t1 succeeds and receives hello.
	t1Conn, _, err := dialWS(t, ts, "/ws/threads/t1", scopeHeaders("ws-a", "user-1", "scope"))
	if err != nil {
		t.Fatalf("authorized dial /ws/threads/t1 failed: %v", err)
	}
	t.Cleanup(func() { _ = t1Conn.Close() })

	hello := readServerMessage(t, t1Conn)
	if hello.Type != "hello" || hello.ThreadID != "t1" {
		t.Fatalf("expected hello for t1, got %+v", hello)
	}

	// 4. Attempt in-band subscription hopping to unauthorized t2-private.
	if err := t1Conn.WriteJSON(protocol.WSClientMessage{
		Type:     "subscribe",
		ThreadID: "t2-private",
	}); err != nil {
		t.Fatalf("write unauthorized subscribe: %v", err)
	}
	errMsg := readServerMessage(t, t1Conn)
	if errMsg.Type != "error" || errMsg.Code != "forbidden" || errMsg.ThreadID != "t2-private" {
		t.Fatalf("expected forbidden error for subscribe to t2-private, got %+v", errMsg)
	}

	// Broadcast to t2-private, then to t1: socket MUST NOT receive t2-private and MUST still receive t1.
	hub.BroadcastThreadEvent(protocol.ThreadEventRecord{
		ThreadID: "t2-private",
		Seq:      1,
		TS:       time.Now().UTC().Format(time.RFC3339Nano),
		Event:    protocol.StreamEvent{Type: "text_delta", Delta: "secret"},
	})
	hub.BroadcastThreadEvent(protocol.ThreadEventRecord{
		ThreadID: "t1",
		Seq:      1,
		TS:       time.Now().UTC().Format(time.RFC3339Nano),
		Event:    protocol.StreamEvent{Type: "text_delta", Delta: "allowed-t1"},
	})
	ev := readServerMessage(t, t1Conn)
	if ev.Type != "event" || ev.ThreadID != "t1" || ev.Event == nil || ev.Event.Delta != "allowed-t1" {
		t.Fatalf("expected t1 event (and zero t2-private events), got %+v", ev)
	}

	// 5. Cross-thread command targeting unauthorized t2-private is also refused.
	if err := t1Conn.WriteJSON(protocol.WSClientMessage{
		Type:     "turn.cancel",
		ThreadID: "t2-private",
	}); err != nil {
		t.Fatalf("write unauthorized turn.cancel: %v", err)
	}
	cmdErr := readServerMessage(t, t1Conn)
	if cmdErr.Type != "error" || cmdErr.Code != "forbidden" || cmdErr.ThreadID != "t2-private" {
		t.Fatalf("expected forbidden error for turn.cancel on t2-private, got %+v", cmdErr)
	}
	if ids := actions.cancelledIDs(); len(ids) != 0 {
		t.Fatalf("unauthorized turn.cancel should not invoke actions, got %v", ids)
	}

	// 6. Authorized in-band subscribe switch to t1-allowed succeeds and receives t1-allowed events.
	if err := t1Conn.WriteJSON(protocol.WSClientMessage{
		Type:     "subscribe",
		ThreadID: "t1-allowed",
	}); err != nil {
		t.Fatalf("write authorized subscribe: %v", err)
	}
	hello2 := readServerMessage(t, t1Conn)
	if hello2.Type != "hello" || hello2.ThreadID != "t1-allowed" {
		t.Fatalf("expected hello for t1-allowed, got %+v", hello2)
	}
	hub.BroadcastThreadEvent(protocol.ThreadEventRecord{
		ThreadID: "t1-allowed",
		Seq:      1,
		TS:       time.Now().UTC().Format(time.RFC3339Nano),
		Event:    protocol.StreamEvent{Type: "text_delta", Delta: "switched"},
	})
	ev2 := readServerMessage(t, t1Conn)
	if ev2.Type != "event" || ev2.ThreadID != "t1-allowed" || ev2.Event == nil || ev2.Event.Delta != "switched" {
		t.Fatalf("expected t1-allowed event after switch, got %+v", ev2)
	}

	// Authorized command on t1-allowed succeeds.
	if err := t1Conn.WriteJSON(protocol.WSClientMessage{
		Type:     "turn.cancel",
		ThreadID: "t1-allowed",
	}); err != nil {
		t.Fatalf("write authorized turn.cancel: %v", err)
	}
	// Ping barrier guarantees server processed turn.cancel before we inspect actions.
	if err := t1Conn.WriteJSON(protocol.WSClientMessage{Type: "ping", TS: "after-cancel"}); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	pong := readServerMessage(t, t1Conn)
	if pong.Type != "pong" || pong.TS != "after-cancel" {
		t.Fatalf("expected pong after-cancel, got %+v", pong)
	}
	if ids := actions.cancelledIDs(); len(ids) != 1 || ids[0] != "t1-allowed" {
		t.Fatalf("expected CancelTurn called once for t1-allowed, got %v", ids)
	}
}

func TestWorkspaceConnsCleanupOnDisconnect(t *testing.T) {
	hub := NewHub(nil)
	ts := newScopedTestServer(t, hub)

	conn := dialWorkspaceEvents(t, ts, "ws-ephemeral", "user-1", "scope")
	if err := conn.Close(); err != nil {
		t.Fatalf("close conn: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hub.mu.RLock()
		_, exists := hub.workspaceConns["ws-ephemeral"]
		hub.mu.RUnlock()
		if !exists {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected empty workspace bucket ws-ephemeral to be cleaned up on disconnect")
}
