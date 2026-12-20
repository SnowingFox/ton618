package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func dialTestNodeWS(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/nodes"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", wsURL, err)
	}
	return conn
}

func registerFrame(nodeID, wsID, kind string) Frame {
	f, err := marshalFrame("reg-"+nodeID, FrameNodeRegister, RegisterPayload{
		NodeID:      nodeID,
		WorkspaceID: wsID,
		Name:        nodeID,
		Kind:        kind,
	}, "")
	if err != nil {
		panic(err)
	}
	return f
}

// TestHandleNodeWSEarlyDisconnectAndInvalidJSONNoPanicNoRace is part 1 of TON-260:
// closing the socket or sending invalid JSON immediately after node.register must never
// panic on nil remote, never race under -race, never leave a dead node registered in the hub,
// and always deliver node status transitions in online -> offline order.
func TestHandleNodeWSEarlyDisconnectAndInvalidJSONNoPanicNoRace(t *testing.T) {
	var (
		mu       sync.Mutex
		statuses = map[string][]protocol.NodeStatus{}
	)
	hub := NewNodeHub("ws-1", func(info protocol.NodeInfo) {
		mu.Lock()
		statuses[info.ID] = append(statuses[info.ID], info.Status)
		mu.Unlock()
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for i := 0; i < 40; i++ {
		nodeID := fmt.Sprintf("early-node-%d", i)
		conn := dialTestNodeWS(t, srv)
		if err := conn.WriteJSON(registerFrame(nodeID, "ws-1", "device")); err != nil {
			t.Fatalf("write register (%d): %v", i, err)
		}
		switch i % 3 {
		case 0:
			// Immediate hard TCP close right after register (no wait for ack).
			_ = conn.UnderlyingConn().Close()
		case 1:
			// Immediate invalid JSON pipelined right after register.
			_ = conn.WriteMessage(websocket.TextMessage, []byte("{not-valid-json"))
			_ = conn.Close()
		case 2:
			// Wait for ack then immediately send invalid JSON + close.
			var ack Frame
			_ = conn.ReadJSON(&ack)
			_ = conn.WriteMessage(websocket.TextMessage, []byte("<<<garbage>>>"))
			_ = conn.Close()
		}

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, ok := hub.GetNode(nodeID); !ok {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if _, ok := hub.GetNode(nodeID); ok {
			t.Fatalf("iteration %d: dead node %s still registered in hub", i, nodeID)
		}
	}

	// Give any trailing disconnect callbacks a moment to settle, then verify ordering.
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for id, seq := range statuses {
		if len(seq) == 0 {
			continue
		}
		if seq[0] != protocol.NodeStatusOnline {
			t.Fatalf("node %s saw %v, first event must be online", id, seq)
		}
		if seq[len(seq)-1] != protocol.NodeStatusOffline {
			t.Fatalf("node %s ended in %v, must end offline after disconnect", id, seq)
		}
	}
}

// TestHandleNodeWSImmediateBootReadyNeverDropped is part 2 of TON-260:
// an unsolicited node.event (e.g. boot.ready) sent immediately after node.register must never
// be dropped due to frameHandler being installed after readLoop starts.
func TestHandleNodeWSImmediateBootReadyNeverDropped(t *testing.T) {
	const trials = 30
	received := make(chan string, trials*2)

	hub := NewNodeHub("ws-1", nil)
	hub.SetFrameHandler(func(id NodeIdentity, f Frame) (any, error) {
		if f.Type == FrameNodeEvent {
			var ev map[string]any
			if json.Unmarshal(f.Payload, &ev) == nil && ev["event"] == "boot.ready" {
				received <- id.NodeID
			}
		}
		return nil, nil
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for i := 0; i < trials; i++ {
		nodeID := fmt.Sprintf("sandbox-boot-%d", i)
		conn := dialTestNodeWS(t, srv)
		if err := conn.WriteJSON(registerFrame(nodeID, "ws-1", "sandbox")); err != nil {
			t.Fatalf("register %s: %v", nodeID, err)
		}
		bootFrame, err := marshalFrame("ev-"+nodeID, FrameNodeEvent, map[string]any{"event": "boot.ready"}, "")
		if err != nil {
			t.Fatal(err)
		}
		// Pipeline boot.ready IMMEDIATELY without waiting for node.registered.
		if err := conn.WriteJSON(bootFrame); err != nil {
			t.Fatalf("write boot.ready %s: %v", nodeID, err)
		}
		select {
		case gotID := <-received:
			if gotID != nodeID {
				t.Fatalf("got boot.ready for %s, want %s", gotID, nodeID)
			}
		case <-time.After(3 * time.Second):
			_ = conn.Close()
			t.Fatalf("trial %d: immediate boot.ready frame for %s was dropped", i, nodeID)
		}
		_ = conn.Close()
	}
}

// TestHandleNodeWSReconnectDoesNotFireOfflineForLiveReplacement is part 3 of TON-260:
// when a daemon or sandbox reconnects with the same nodeID while the previous socket is still
// registered, closing the superseded socket must NEVER emit an offline status change (which
// would call cloudSvc.AgentDisconnected or flip the live device offline in DB). Only when the
// live replacement itself disconnects may offline fire.
func TestHandleNodeWSReconnectDoesNotFireOfflineForLiveReplacement(t *testing.T) {
	for _, kind := range []string{"device", "sandbox"} {
		t.Run(kind, func(t *testing.T) {
			var (
				mu     sync.Mutex
				events []protocol.NodeInfo
			)
			eventCh := make(chan protocol.NodeInfo, 16)
			hub := NewNodeHub("ws-1", func(info protocol.NodeInfo) {
				mu.Lock()
				events = append(events, info)
				mu.Unlock()
				eventCh <- info
			})
			mux := http.NewServeMux()
			mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
			srv := httptest.NewServer(mux)
			defer srv.Close()

			nodeID := kind + "-reconnect-1"
			conn1 := dialTestNodeWS(t, srv)
			defer conn1.Close()
			if err := conn1.WriteJSON(registerFrame(nodeID, "ws-1", kind)); err != nil {
				t.Fatal(err)
			}
			var ack1 Frame
			if err := conn1.ReadJSON(&ack1); err != nil || ack1.Type != FrameNodeRegistered {
				t.Fatalf("ack1: err=%v frame=%+v", err, ack1)
			}
			select {
			case ev := <-eventCh:
				if ev.Status != protocol.NodeStatusOnline {
					t.Fatalf("first event = %s, want online", ev.Status)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for first online event")
			}

			// Reconnect on conn2 with the SAME nodeID while conn1 is still open.
			conn2 := dialTestNodeWS(t, srv)
			defer conn2.Close()
			if err := conn2.WriteJSON(registerFrame(nodeID, "ws-1", kind)); err != nil {
				t.Fatal(err)
			}
			var ack2 Frame
			if err := conn2.ReadJSON(&ack2); err != nil || ack2.Type != FrameNodeRegistered {
				t.Fatalf("ack2: err=%v frame=%+v", err, ack2)
			}

			// Confirm conn1 is actually closed by the server replacement path.
			_ = conn1.SetReadDeadline(time.Now().Add(3 * time.Second))
			var dummy Frame
			if err := conn1.ReadJSON(&dummy); err == nil {
				t.Fatalf("expected replaced conn1 to be closed, but read %+v", dummy)
			}

			// Drain events and wait briefly for any spurious offline callback from conn1's Close().
			select {
			case ev := <-eventCh:
				if ev.Status != protocol.NodeStatusOnline {
					t.Fatalf("reconnect event = %s, want online (spurious offline from superseded socket!)", ev.Status)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for reconnect online event")
			}
			select {
			case extra := <-eventCh:
				t.Fatalf("unexpected extra event after reconnect: %+v (must not fire offline for superseded socket)", extra)
			case <-time.After(150 * time.Millisecond):
			}

			// Replacement conn2 must remain registered and functional for RPCs.
			rt, ok := hub.GetNode(nodeID)
			if !ok {
				t.Fatalf("live replacement node %s missing from hub", nodeID)
			}
			remote := rt.(*RemoteDaemonNode)
			// Respond to a ping RPC on conn2 to prove conn2 is the active runtime.
			go func() {
				var req Frame
				if err := conn2.ReadJSON(&req); err == nil && req.Type == FramePing {
					_ = conn2.WriteJSON(Frame{ID: req.ID, Type: FramePong})
				}
			}()
			callCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := remote.Call(callCtx, FramePing, nil); err != nil {
				t.Fatalf("RPC over live replacement failed: %v", err)
			}

			// Now close the live replacement conn2 -> exactly ONE offline event must fire.
			_ = conn2.Close()
			select {
			case ev := <-eventCh:
				if ev.Status != protocol.NodeStatusOffline {
					t.Fatalf("disconnect event = %s, want offline", ev.Status)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("timed out waiting for offline event after live replacement closed")
			}
			if _, ok := hub.GetNode(nodeID); ok {
				t.Fatalf("node %s still in hub after replacement disconnected", nodeID)
			}

			mu.Lock()
			gotStatuses := make([]protocol.NodeStatus, 0, len(events))
			for _, e := range events {
				gotStatuses = append(gotStatuses, e.Status)
			}
			mu.Unlock()
			want := []protocol.NodeStatus{protocol.NodeStatusOnline, protocol.NodeStatusOnline, protocol.NodeStatusOffline}
			if len(gotStatuses) != len(want) || gotStatuses[0] != want[0] || gotStatuses[1] != want[1] || gotStatuses[2] != want[2] {
				t.Fatalf("status sequence = %v, want %v", gotStatuses, want)
			}
		})
	}
}
