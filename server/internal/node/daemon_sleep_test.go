//go:build unix

package node

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// silentWire passes connections on. After lose, the open ones carry nothing any more, not even their end.
type silentWire struct {
	net.Listener
	mu   sync.Mutex
	made int
	lost int // connections up to this number are lost
}

func newSilentWire(t *testing.T, to string) *silentWire {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w := &silentWire{Listener: l}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			agent, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", to)
			if err != nil {
				_ = agent.Close()
				continue
			}
			w.mu.Lock()
			w.made++
			n := w.made
			w.mu.Unlock()
			for _, way := range [][2]net.Conn{{agent, server}, {server, agent}} {
				go func() {
					b := make([]byte, 32<<10)
					for {
						k, err := way[0].Read(b)
						if w.isLost(n) {
							_, _ = io.Copy(io.Discard, way[0])
							return
						}
						if k > 0 {
							_, _ = way[1].Write(b[:k])
						}
						if err != nil {
							_ = way[1].Close()
							return
						}
					}
				}()
			}
		}
	}()
	return w
}

func (w *silentWire) isLost(n int) bool { w.mu.Lock(); defer w.mu.Unlock(); return n <= w.lost }
func (w *silentWire) lose()             { w.mu.Lock(); defer w.mu.Unlock(); w.lost = w.made }
func (w *silentWire) count() int        { w.mu.Lock(); defer w.mu.Unlock(); return w.made }

const sleeperEnv = "TON618_TEST_SLEEPER"

// TestSleeperProcess is no test: it is the agent in a process of its own, which TestAnAgentNoticesItsSleep stops and continues.
func TestSleeperProcess(t *testing.T) {
	url := os.Getenv(sleeperEnv)
	if url == "" {
		t.Skip("only for TestAnAgentNoticesItsSleep")
	}
	c := NewDaemonClient(DaemonConfig{ServerWSURL: url, NodeID: "sandbox-sleeper", Kind: "sandbox", StreamGrace: time.Minute, SleepGap: 3 * time.Second, Logger: log.New(os.Stderr, "", 0)})
	_ = c.RunWithReconnect(context.Background())
}

// A pause stops the agent for a while, and the connection can die meanwhile without a word (TON-488).
func TestAnAgentNoticesItsSleep(t *testing.T) {
	for name, dies := range map[string]bool{"the connection died": true, "the connection is still there": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			hub := NewNodeHub("default", nil)
			srv := httptest.NewServer(http.HandlerFunc(hub.HandleNodeWS))
			t.Cleanup(srv.Close)
			t.Cleanup(hub.Shutdown)
			wire := newSilentWire(t, strings.TrimPrefix(srv.URL, "http://"))
			agent := exec.Command(os.Args[0], "-test.run=^TestSleeperProcess$")
			agent.Env = append(os.Environ(), sleeperEnv+"=ws://"+wire.Addr().String())
			agent.Stderr = os.Stderr
			if err := agent.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = agent.Process.Kill(); _ = agent.Wait() })
			waitFor(t, "the agent", 20*time.Second, func() bool { _, ok := hub.GetNode("sandbox-sleeper"); return ok })
			first, _ := hub.GetNode("sandbox-sleeper")

			if err := agent.Process.Signal(syscall.SIGSTOP); err != nil {
				t.Fatal(err)
			}
			if dies {
				wire.lose()
			}
			time.Sleep(5 * time.Second)
			if dies {
				hub.Drop("sandbox-sleeper", "its sandbox was paused") // what a wake does first
			}
			if err := agent.Process.Signal(syscall.SIGCONT); err != nil {
				t.Fatal(err)
			}
			begun := time.Now()
			if !dies {
				time.Sleep(6 * time.Second) // longer than it takes to look and to ask
				if now, ok := hub.GetNode("sandbox-sleeper"); !ok || now != first || wire.count() != 1 {
					t.Errorf("a good connection was given up: %d connections", wire.count())
				}
				return
			}
			waitFor(t, "the agent's new connection", 7*time.Second, func() bool { now, ok := hub.GetNode("sandbox-sleeper"); return ok && now != first })
			t.Logf("the agent was back after %s", time.Since(begun).Round(100*time.Millisecond))
		})
	}
}
