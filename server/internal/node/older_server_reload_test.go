package node

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// asOlderServer serves /ws/nodes like a server from before TON-374: it does not know the fields
// about continuing streams, neither in what the daemon says nor in its own answer.
func asOlderServer(t *testing.T, h http.Handler) http.Handler {
	t.Helper()
	behind := httptest.NewServer(h)
	t.Cleanup(behind.Close)
	up := websocket.Upgrader{}
	without := func(f Frame, fields ...string) Frame {
		var payload map[string]any
		_ = json.Unmarshal(f.Payload, &payload)
		for _, name := range fields {
			delete(payload, name)
		}
		f.Payload, _ = json.Marshal(payload)
		return f
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemon, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = daemon.Close() }()
		server, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(behind.URL, "http"), nil)
		if err != nil {
			return
		}
		defer func() { _ = server.Close() }()
		relay := func(from, to *websocket.Conn, first func(Frame) Frame) {
			defer func() { _ = to.Close() }()
			for {
				var f Frame
				if from.ReadJSON(&f) != nil {
					return
				}
				if first != nil {
					f, first = first(f), nil
				}
				if to.WriteJSON(f) != nil {
					return
				}
			}
		}
		go relay(server, daemon, func(f Frame) Frame { return without(f, "streamResume", "serverId", "streams") })
		relay(daemon, server, func(f Frame) Frame {
			return without(f, "streamResume", "streamGraceMs", "daemonInstance", "resumeServerId", "drops")
		})
	})
}

// reloadedServer is one port that moves from the first server process to the next.
type reloadedServer struct {
	first, next *NodeHub
	port        *switchableNodeServer
	client      *DaemonClient
}

func newReloadedServer(t *testing.T, firstIsOlder, nextIsOlder bool) *reloadedServer {
	t.Helper()
	s := &reloadedServer{first: NewNodeHub("default", nil), next: NewNodeHub("default", nil)}
	handler := func(h *NodeHub, older bool) http.Handler {
		if older {
			return asOlderServer(t, http.HandlerFunc(h.HandleNodeWS))
		}
		return http.HandlerFunc(h.HandleNodeWS)
	}
	first, next := handler(s.first, firstIsOlder), handler(s.next, nextIsOlder)
	s.port = &switchableNodeServer{hub: s.first}
	srv := newCuttableServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.port.mu.Lock()
		cur := s.port.hub
		s.port.mu.Unlock()
		if cur == s.first {
			first.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	}))
	s.client = NewDaemonClient(DaemonConfig{ServerWSURL: srv.wsURL(), NodeID: "device-o", Kind: "device", StreamGrace: time.Minute, Logger: log.New(io.Discard, "", 0)})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.client.RunWithReconnect(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "the device on the first process", 10*time.Second, func() bool { _, ok := s.first.GetNode("device-o"); return ok })
	return s
}

func (s *reloadedServer) reload(t *testing.T) {
	t.Helper()
	s.port.set(s.next)
	s.first.BeginDrain()
	s.first.ReleaseIdleDevices(func() map[string]bool { return map[string]bool{"device-o": true} }, 50*time.Millisecond)
	waitFor(t, "the device on the next process", 10*time.Second, func() bool { _, ok := s.next.GetNode("device-o"); return ok })
}

// A server from before TON-374 names no process, so its successor looks like the same server that
// gave the running process up. The daemon stopped the agent at every reload of such a server.
func TestReloadOfAnOlderServerKeepsTheRunningProcess(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		firstIsOlder, nextIsOlder bool
	}{
		{"older to older", true, true},
		{"older to current", true, false},
		{"current to older", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newReloadedServer(t, tc.firstIsOlder, tc.nextIsOlder)
			rig := &resumeRig{hub: s.first, nodeID: "device-o"}
			proc, lines := rig.stream(t, `i=0; while [ $i -lt 60 ]; do echo line-$i; i=$((i+1)); sleep 0.02; done`)
			for i := 0; i < 60; i++ {
				if i == 5 {
					s.reload(t)
				}
				select {
				case got, ok := <-lines:
					if !ok || got != fmt.Sprintf("line-%d", i) {
						t.Fatalf("line %d = %q (open=%v)", i, got, ok)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("no line %d: the process was stopped", i)
				}
			}
			if err := proc.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Going back to an older server by a reload, then losing the connection: that server can't pass the
// device on to the process that owns the agent, so the agent must not run on for hours by itself.
func TestDropAfterAReloadToAnOlderServerStopsTheProcess(t *testing.T) {
	s := newReloadedServer(t, false, true)
	rig := &resumeRig{hub: s.first, nodeID: "device-o"}
	_, lines := rig.stream(t, `echo up; sleep 60`)
	<-lines
	s.reload(t)
	node, _ := s.first.GetNode("device-o")
	_ = node.(*RemoteDaemonNode).conn.Close() // only the connection of the process that drains
	waitFor(t, "the process to be stopped", 10*time.Second, func() bool { return s.client.ActiveWork() == 0 })
}

// A failed write takes the stream off its connection before the connection ends. With an older
// server that is still the end of the process.
func TestFailedWriteToAnOlderServerStopsTheProcess(t *testing.T) {
	s := newReloadedServer(t, true, true)
	rig := &resumeRig{hub: s.first, nodeID: "device-o"}
	_, lines := rig.stream(t, `echo up; sleep 60`)
	<-lines
	s.client.sessMu.Lock()
	sess := s.client.sess
	s.client.sessMu.Unlock()
	for _, st := range s.client.streamsWhere(func(*daemonStream) bool { return true }) {
		st.link.detach()
	}
	sess.releaseStreams()
	if n := s.client.ActiveWork(); n != 0 {
		waitFor(t, "the process to be stopped", 5*time.Second, func() bool { return s.client.ActiveWork() == 0 })
	}
}
