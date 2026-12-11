package node

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Disconnect listeners hear about a daemon that went away, but not about a connection that a
// newer one of the same node replaced (the node is still online).
func TestDisconnectListenerFiresOnlyWhenNodeGoesAway(t *testing.T) {
	hub := NewNodeHub("default", nil)
	var mu sync.Mutex
	var heard []string
	hub.AddDisconnectListener(func(id string) {
		mu.Lock()
		heard = append(heard, id)
		mu.Unlock()
	})
	hub.AddDisconnectListener(nil) // ignored
	heardCopy := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, heard...)
	}
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleNodeWS))
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	connect := func() (context.CancelFunc, <-chan error) {
		ctx, cancel := context.WithCancel(context.Background())
		client := NewDaemonClient(DaemonConfig{ServerWSURL: url, NodeID: "machine-x", Kind: "machine", Logger: log.New(io.Discard, "", 0)})
		done := make(chan error, 1)
		go func() { done <- client.RunOnce(ctx) }()
		return cancel, done
	}

	cancel1, done1 := connect()
	defer cancel1()
	waitFor(t, "first registration", 5*time.Second, func() bool { _, ok := hub.GetNode("machine-x"); return ok })
	first, _ := hub.GetNode("machine-x")

	// A second connection of the same node replaces the first: no disconnect.
	cancel2, done2 := connect()
	defer cancel2()
	waitFor(t, "replacement", 5*time.Second, func() bool { rt, ok := hub.GetNode("machine-x"); return ok && rt != first })
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("replaced connection did not close")
	}
	time.Sleep(50 * time.Millisecond)
	if got := heardCopy(); len(got) != 0 {
		t.Fatalf("a replaced connection reported a disconnect: %v", got)
	}

	// The live connection drops: the listener hears it once.
	hub.Disconnect("machine-x")
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("RunOnce did not return after disconnect")
	}
	waitFor(t, "listener", 3*time.Second, func() bool { return len(heardCopy()) == 1 })
	if got := heardCopy(); got[0] != "machine-x" {
		t.Fatalf("heard %v", got)
	}
	if _, ok := hub.GetNode("machine-x"); ok {
		t.Fatal("node still registered")
	}
}
