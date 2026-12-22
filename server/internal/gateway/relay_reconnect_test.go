package gateway_test

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// A Magpie check that failed on the old connection must not be reused after the reconnect
// (TON-374: two sends right after a 1 s drop failed with "Magpie isn't reachable").
func TestMagpieCheckIsNotReusedAfterAReconnect(t *testing.T) {
	var up atomic.Bool
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer magpie.Close()
	hub := node.NewNodeHub("default", nil)
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleNodeWS))
	defer srv.Close()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"), NodeID: "daemon-m", HomeDirOverride: t.TempDir(),
		StreamGrace: time.Minute, Logger: log.New(io.Discard, "", 0),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.RunWithReconnect(ctx) }()
	online := func(not node.NodeRuntime) node.NodeRuntime {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if rt, ok := hub.GetNode("daemon-m"); ok && rt != not {
				return rt
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the device is not online")
		return nil
	}
	first := online(nil)
	relay := gateway.NewRelay(gateway.Config{NodeHub: hub, LocalMode: true, MagpieURL: magpie.URL})
	if relay.MagpieOnNode(ctx, "daemon-m") {
		t.Fatal("Magpie is down")
	}
	up.Store(true)
	if relay.MagpieOnNode(ctx, "daemon-m") {
		t.Fatal("expected the remembered failure on the same connection")
	}
	hub.Disconnect("daemon-m")
	online(first)
	if !relay.MagpieOnNode(ctx, "daemon-m") {
		t.Fatal("a failure from before the reconnect was reused after it")
	}
}
