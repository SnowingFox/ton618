package node

import (
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDaemonLivenessProbeDropsSilentServerAndReconnects(t *testing.T) {
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var connections atomic.Int32
	reconnected := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var reg Frame
		if err := conn.ReadJSON(&reg); err != nil {
			return
		}
		ack, _ := marshalFrame(reg.ID, FrameNodeRegistered, RegisteredPayload{ServerID: "srv-1"}, "")
		if err := conn.WriteJSON(ack); err != nil {
			return
		}
		n := connections.Add(1)
		if n == 1 {
			// Simulate a half-open TCP socket: stop reading so gorilla/websocket never replies to Ping.
			<-r.Context().Done()
			return
		}
		select {
		case reconnected <- struct{}{}:
		default:
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	client := NewDaemonClient(DaemonConfig{
		ServerWSURL:   wsURL,
		NodeID:        "probe-node",
		Kind:          "device",
		ProbeInterval: 150 * time.Millisecond,
		ProbeTimeout:  150 * time.Millisecond,
		Logger:        log.New(os.Stderr, "", 0),
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = client.RunWithReconnect(ctx)
	}()

	select {
	case <-reconnected:
		cancel()
	case <-ctx.Done():
		t.Fatalf("daemon did not detect silent connection and reconnect in time (connections=%d)", connections.Load())
	}
	<-done
	if connections.Load() < 2 {
		t.Fatalf("expected at least 2 connections, got %d", connections.Load())
	}
}

func TestDaemonLivenessProbeKeepsHealthyServerAlive(t *testing.T) {
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var connections atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var reg Frame
		if err := conn.ReadJSON(&reg); err != nil {
			return
		}
		ack, _ := marshalFrame(reg.ID, FrameNodeRegistered, RegisteredPayload{ServerID: "srv-healthy"}, "")
		if err := conn.WriteJSON(ack); err != nil {
			return
		}
		connections.Add(1)
		// Healthy server keeps reading (so gorilla/websocket automatically answers Ping with Pong).
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()

	client := NewDaemonClient(DaemonConfig{
		ServerWSURL:   wsURL,
		NodeID:        "healthy-node",
		Kind:          "device",
		ProbeInterval: 100 * time.Millisecond,
		ProbeTimeout:  150 * time.Millisecond,
		Logger:        log.New(os.Stderr, "", 0),
	})

	_ = client.RunWithReconnect(ctx)
	if got := connections.Load(); got != 1 {
		t.Fatalf("expected healthy server to stay on 1 connection across probes, got %d", got)
	}
}
