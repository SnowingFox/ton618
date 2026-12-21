package hotreload

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestWorkstreamIssueReaders(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := NewPeerHub(PeerHubConfig{Dir: dir})
	defer h.Close()
	ctx := context.Background()
	compatible, err := StartDrainServer(PeerSocketPath(dir, 10001), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer compatible.Close()
	h.DiscoverAndAttach(ctx)
	if h.PeerCount() != 1 || !h.workstreamIssueReadersReady(ctx) {
		t.Fatal("a compatible generation should not delay publication")
	}

	legacyPath := PeerSocketPath(dir, 10002)
	listener, err := net.Listen("unix", legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	legacy := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		// The old generation has no capability field, even when no turns are active.
		_, _ = w.Write([]byte(`{"pid":10002,"activeTurns":{}}`))
	})}
	go legacy.Serve(listener)
	defer legacy.Close()
	if h.workstreamIssueReadersReady(ctx) {
		t.Fatal("unknown legacy socket was ignored")
	}
	h.attachSocket(ctx, legacyPath)
	if h.PeerCount() != 2 || h.workstreamIssueReadersReady(ctx) {
		t.Fatal("idle legacy peer was ignored")
	}
	cancelled, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := h.WaitForWorkstreamIssueReaders(cancelled); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected cancellation before drain, got %v", err)
	}
	legacy.Close()
	deadline, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	if err := h.WaitForWorkstreamIssueReaders(deadline); err != nil {
		t.Fatalf("compatible peer still blocking after old reader exited: %v", err)
	}
}

func TestWorkstreamIssueReaderUnconfirmed(t *testing.T) {
	dir, err := os.MkdirTemp("", "ws-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	h := NewPeerHub(PeerHubConfig{Dir: dir})
	defer h.Close()
	listener, err := net.Listen("unix", PeerSocketPath(dir, 10003))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if h.workstreamIssueReadersReady(ctx) {
		t.Fatal("a timed-out probe does not establish compatibility")
	}
	listener.Close()
	if !h.workstreamIssueReadersReady(context.Background()) {
		t.Fatal("no readers remain")
	}
}
