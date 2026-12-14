package realtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// accessTestServer mounts hub behind a middleware that scopes every socket to (ws-a, user from
// X-Test-User), tags it with X-Test-Credential and gives it check as its Revalidator.
func accessTestServer(t *testing.T, hub *Hub, check Revalidator) *httptest.Server {
	t.Helper()
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			ctx := WithScope(req.Context(), "ws-a", req.Header.Get("X-Test-User"))
			ctx = WithCredential(ctx, req.Header.Get("X-Test-Credential"))
			if check != nil {
				ctx = WithRevalidator(ctx, check)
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

func dialAccess(t *testing.T, ts *httptest.Server, user, credential string) *websocket.Conn {
	t.Helper()
	h := http.Header{}
	h.Set("X-Test-User", user)
	h.Set("X-Test-Credential", credential)
	conn, _, err := dialWS(t, ts, "/ws/events", h)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	assertNoPriorEvent(t, conn, "ready")
	return conn
}

func closeCode(t *testing.T, conn *websocket.Conn) int {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				return ce.Code
			}
			t.Fatalf("socket not closed with a close frame: %v", err)
		}
	}
}

// TestDisconnectCredentialClosesOnlyThatCredential: revoking key k1 closes k1's sockets, not
// the same user's session socket.
func TestDisconnectCredentialClosesOnlyThatCredential(t *testing.T) {
	hub := NewHub(nil)
	ts := accessTestServer(t, hub, nil)
	k1 := dialAccess(t, ts, "u1", APIKeyCredential("k1"))
	sess := dialAccess(t, ts, "u1", SessionCredential("s1"))
	if n := hub.DisconnectCredential(APIKeyCredential("k1")); n != 1 {
		t.Fatalf("closed %d sockets, want 1", n)
	}
	if code := closeCode(t, k1); code != CloseAccessRevoked {
		t.Fatalf("close code %d, want %d", code, CloseAccessRevoked)
	}
	assertNoPriorEvent(t, sess, "session-open")
	if n := hub.DisconnectCredential(""); n != 0 {
		t.Fatalf("an empty credential matches nothing, closed %d", n)
	}
}

// TestRecheckRevokedClosesAndTransientErrorsTolerated: a Revalidator answering ErrAccessRevoked
// closes the socket on the next re-check; transient errors close it only after
// maxRecheckFailures in a row.
func TestRecheckRevokedClosesAndTransientErrorsTolerated(t *testing.T) {
	var state atomic.Int32 // 0 ok, 1 transient error, 2 revoked
	var calls atomic.Int32
	check := func(context.Context) error {
		calls.Add(1)
		switch state.Load() {
		case 1:
			return errors.New("db down")
		case 2:
			return ErrAccessRevoked
		}
		return nil
	}
	hub := NewHub(nil)
	hub.SetRecheckInterval(40 * time.Millisecond)
	ts := accessTestServer(t, hub, check)

	conn := dialAccess(t, ts, "u1", "")
	time.Sleep(150 * time.Millisecond)
	assertNoPriorEvent(t, conn, "still-open")
	if calls.Load() == 0 {
		t.Fatal("the socket was never re-checked")
	}

	state.Store(2)
	if code := closeCode(t, conn); code != CloseAccessRevoked {
		t.Fatalf("revoked: close code %d, want %d", code, CloseAccessRevoked)
	}

	state.Store(1)
	flaky := dialAccess(t, ts, "u2", "")
	if code := closeCode(t, flaky); code != websocket.CloseInternalServerErr {
		t.Fatalf("unverifiable: close code %d, want %d", code, websocket.CloseInternalServerErr)
	}
}

// TestEventScoperNarrowsAndDrops: the scoper may route an event to one user or drop it.
func TestEventScoperNarrowsAndDrops(t *testing.T) {
	hub := NewHub(nil)
	hub.SetEventScoper(func(ev *protocol.WorkspaceEvent) bool {
		switch ev.TargetID {
		case "personal":
			ev.OnlyUserID = "owner"
		case "unknown":
			return false
		}
		return true
	})
	ts := accessTestServer(t, hub, nil)
	owner := dialAccess(t, ts, "owner", "")
	other := dialAccess(t, ts, "other", "")

	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: "ws-a", Type: "target.status", TargetID: "personal"})
	hub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{WorkspaceID: "ws-a", Type: "target.status", TargetID: "unknown"})
	if ev := readWorkspaceEvent(t, owner); ev.TargetID != "personal" {
		t.Fatalf("owner got %+v", ev)
	}
	assertNoPriorEvent(t, owner, "owner-done")
	assertNoPriorEvent(t, other, "other-done")
}
