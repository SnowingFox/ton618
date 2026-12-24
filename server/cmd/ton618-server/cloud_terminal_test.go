//go:build unix

package main

import (
	"context"
	"io"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// A terminal goes through the hub to the agent of its own sandbox, and only to one that has a terminal.
func TestAgentTerminal(t *testing.T) {
	hub := node.NewNodeHub("ws", nil)
	r := chi.NewRouter()
	hub.Mount(r)
	ts := httptest.NewServer(r)
	t.Cleanup(ts.Close)
	home, nodes := t.TempDir(), cloudNodes{hub: hub}
	t.Setenv("SHELL", "/bin/sh")
	for id, caps := range map[string][]string{"sandbox-new": {"sandbox", node.CapabilityPTY}, "sandbox-old": {"sandbox"}} {
		c := node.NewDaemonClient(node.DaemonConfig{ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes", NodeID: id, WorkspaceID: "ws",
			Kind: "sandbox", Capabilities: caps, HomeDirOverride: home, Logger: log.New(io.Discard, "", 0)})
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); _ = c.RunOnce(ctx) }()
		t.Cleanup(func() { stop(); <-done })
	}
	for end := time.Now().Add(5 * time.Second); !nodes.Connected("sandbox-new") || !nodes.Connected("sandbox-old"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the agents didn't connect")
		}
	}
	if !nodes.HasTerminal("sandbox-new") || nodes.HasTerminal("sandbox-old") || nodes.HasTerminal("sandbox-none") {
		t.Error("the wrong agents have a terminal")
	}
	for _, id := range []string{"sandbox-old", "sandbox-none"} {
		if _, err := nodes.StartTerminal(t.Context(), id, sandbox.PTYSpec{}); err == nil {
			t.Errorf("%s opened a terminal", id)
		}
	}
	s, err := nodes.StartTerminal(t.Context(), "sandbox-new", sandbox.PTYSpec{Cwd: home, Cols: 1 << 20, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), []byte("echo O''UT; exit 3\n")); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	var end sandbox.PTYEvent
	for ev := range s.Events() {
		out.Write(ev.Data)
		if ev.Exited {
			end = ev
		}
	}
	if !strings.Contains(out.String(), "OUT") || !end.Exited || end.ExitCode != 3 || s.PID() == 0 {
		t.Errorf("%q, %+v", out.String(), end)
	}
}
