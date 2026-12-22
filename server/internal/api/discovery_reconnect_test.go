package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// What was found while a device was away is not reused once it is back (TON-374).
func TestDiscoveryIsNotReusedAfterADeviceConnects(t *testing.T) {
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	s := NewServer(Dependencies{Config: cfg})
	s.aggregator = provider.NewAggregator("ws-1", nil)
	s.nodeHub = node.NewNodeHub("ws-1", nil)
	srv := httptest.NewServer(http.HandlerFunc(s.nodeHub.HandleNodeWS))
	defer srv.Close()

	ctx := context.Background()
	away := s.getOrDiscoverForCaller(ctx, "ws-1", "user-1", "", "", false)
	if again := s.getOrDiscoverForCaller(ctx, "ws-1", "user-1", "", "", false); again != away {
		t.Fatal("expected the cached discovery while nothing changed")
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.WriteJSON(map[string]any{"type": node.FrameNodeRegister, "payload": map[string]any{"nodeId": "device-1", "workspaceId": "ws-1"}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := s.nodeHub.GetNode("device-1"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the device is not online")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if back := s.getOrDiscoverForCaller(ctx, "ws-1", "user-1", "", "", false); back == away {
		t.Fatal("the discovery from before the device connected was reused")
	}
}
